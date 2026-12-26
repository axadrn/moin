package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const (
	BackupStorage      = 50 << 30
	TrialBackupStorage = 5 << 30
	KeepBackups        = 14 * 24 * time.Hour
	BackupGrace        = 30 * 24 * time.Hour
	every              = 50 * time.Minute
	perHour            = 100
)

var (
	ErrNotPaid        = errors.New("backups come with a paid plan of " + build.Name + " cloud")
	ErrFull           = errors.New("the storage for backups is full")
	ErrTooOften       = errors.New("wait 50 minutes between backups of the same database")
	ErrNotUploaded    = errors.New("the backup is not in the bucket: upload it first")
	ErrBackupNotFound = errors.New("no such backup")
	ErrNotABackup     = errors.New("not a backup")
)

type Backups struct {
	store  *Store
	bucket *Bucket
	mailer Mailer
	mu     sync.Mutex
}

func NewBackups(store *Store, bucket *Bucket, mailer Mailer) *Backups {
	return &Backups{store: store, bucket: bucket, mailer: mailer}
}

type BackupRequest struct {
	App      string    `json:"app"`
	Database string    `json:"database"`
	MadeAt   time.Time `json:"made_at"`
	Size     int64     `json:"size"`
}

type BackupUpload struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

func (c *Backups) Start(ctx context.Context, token string, r BackupRequest) (BackupUpload, error) {
	space, server, err := c.server(token)
	if err != nil {
		return BackupUpload{}, err
	}
	now := time.Now()
	if !space.AlertsOn(now) {
		return BackupUpload{}, ErrNotPaid
	}
	if err := r.check(now); err != nil {
		return BackupUpload{}, err
	}
	upload, full, err := c.reserve(ctx, space, server, r, now)
	if full {
		c.mailFull(ctx, space, now)
	}
	return upload, err
}

func (c *Backups) reserve(ctx context.Context, space model.Workspace, server string, r BackupRequest, now time.Time) (BackupUpload, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	near, err := c.store.BackupsMadeBetween(space.ID, server, r.App, r.Database, r.MadeAt.Add(-every), r.MadeAt.Add(every))
	if err != nil {
		return BackupUpload{}, false, err
	}
	all, err := c.store.BackupsSince(space.ID, now.Add(-time.Hour))
	if err != nil {
		return BackupUpload{}, false, err
	}
	if near > 0 || all >= perHour {
		return BackupUpload{}, false, ErrTooOften
	}
	used, err := c.store.Storage(space.ID)
	if err != nil {
		return BackupUpload{}, false, err
	}
	if used+r.Size > StorageLimit(space) {
		return BackupUpload{}, true, fmt.Errorf("%w, %s: old backups go after 14 days, then new ones fit", ErrFull, storageText(space))
	}
	backup, err := c.store.NewBackup(model.Backup{WorkspaceID: space.ID, Server: server, App: r.App, Database: r.Database, MadeAt: r.MadeAt, Size: r.Size})
	if err != nil {
		return BackupUpload{}, false, err
	}
	address, err := c.bucket.UploadURL(ctx, backup.Key(), r.Size)
	if err != nil {
		if delErr := c.store.DeleteBackup(backup.ID); delErr != nil {
			slog.Error("backup: delete failed upload", "backup", backup.ID, "error", delErr)
		}
		return BackupUpload{}, false, err
	}
	slog.Info("backup: upload starts", "workspace", space.ID, "server", server, "app", r.App, "backup", backup.ID, "size", r.Size)
	return BackupUpload{ID: backup.ID, URL: address}, false, nil
}

func StorageLimit(space model.Workspace) int64 {
	if space.Status == "trial" && space.TrialDays <= 30 {
		return TrialBackupStorage
	}
	return BackupStorage
}

func storageText(space model.Workspace) string {
	if StorageLimit(space) == TrialBackupStorage {
		return fmt.Sprintf("%d GB during the trial, %d GB with a subscription", TrialBackupStorage>>30, BackupStorage>>30)
	}
	return fmt.Sprintf("%d GB", BackupStorage>>30)
}

func (r BackupRequest) check(now time.Time) error {
	switch {
	case !protocol.ValidName(r.App):
		return fmt.Errorf("%w: %q is not an app", ErrNotABackup, r.App)
	case r.Database == "" || len(r.Database) > 200 || strings.ContainsFunc(r.Database, unicode.IsControl):
		return fmt.Errorf("%w: %q is not a database", ErrNotABackup, r.Database)
	case r.MadeAt.IsZero():
		return fmt.Errorf("%w: it needs the time it was made", ErrNotABackup)
	case r.MadeAt.After(now.Add(time.Hour)):
		return fmt.Errorf("%w: it was made at %s, in the future", ErrNotABackup, r.MadeAt.UTC().Format(time.RFC3339))
	case r.Size <= 0 || r.Size > BackupStorage:
		return fmt.Errorf("%w: %d bytes do not fit", ErrNotABackup, r.Size)
	}
	return nil
}

func (c *Backups) Done(ctx context.Context, token, id string) error {
	space, server, err := c.server(token)
	if err != nil {
		return err
	}
	backup, err := c.store.BackupOf(space.ID, id)
	if errors.Is(err, ErrNotFound) || err == nil && backup.Server != server {
		return ErrBackupNotFound
	}
	if err != nil || backup.State == "done" {
		return err
	}
	size, err := c.bucket.Size(ctx, backup.Key())
	if errors.Is(err, errMissing) {
		return ErrNotUploaded
	}
	if err != nil {
		return err
	}
	slog.Info("backup: done", "workspace", space.ID, "server", server, "backup", id, "size", size)
	return c.store.BackupDone(id, size)
}

func (c *Backups) server(token string) (model.Workspace, string, error) {
	id, server, err := c.store.ServerByToken(token)
	if errors.Is(err, ErrNotFound) {
		return model.Workspace{}, "", ErrUnknownToken
	}
	if err != nil {
		return model.Workspace{}, "", err
	}
	space, err := c.store.Workspace(id)
	return space, server, err
}

func (c *Backups) List(workspaceID, server, app string) ([]model.Backup, error) {
	return c.store.Backups(workspaceID, server, app)
}

func (c *Backups) DownloadURL(ctx context.Context, workspaceID, id string) (string, error) {
	backup, err := c.store.BackupOf(workspaceID, id)
	if errors.Is(err, ErrNotFound) || err == nil && backup.State != "done" {
		return "", ErrBackupNotFound
	}
	if err != nil {
		return "", err
	}
	return c.bucket.DownloadURL(ctx, backup.Key())
}

func (c *Backups) Prune(ctx context.Context, now time.Time) error {
	due, err := c.store.Due(now, KeepBackups, BackupGrace)
	if err != nil {
		return err
	}
	var errs []error
	for _, backup := range due {
		err := c.bucket.Delete(ctx, backup.Key())
		if errors.Is(err, errLocked) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("delete the backup %s: %w", backup.ID, err))
			continue
		}
		if err := c.store.DeleteBackup(backup.ID); err != nil {
			errs = append(errs, fmt.Errorf("remove the backup %s: %w", backup.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (c *Backups) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := c.Prune(ctx, time.Now()); err != nil {
			slog.Error("backup: prune", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *Backups) mailFull(ctx context.Context, space model.Workspace, now time.Time) {
	due, err := c.store.StorageMailDue(space.ID, now)
	if err != nil || !due {
		return
	}
	message := Mail{
		To:      space.Mail,
		Subject: "Your " + build.Name + " cloud storage for backups is full",
		Text: fmt.Sprintf("Your servers sent %s cloud all the backups it keeps for your workspace: %s. "+
			"No new backup goes in until old ones end, 14 days after they came. No old backup is deleted for it.\n\n"+
			"Your servers still back up to your own bucket.\n\nSee the backups: %s backup --app <app> --server <server>",
			build.Name, storageText(space), build.Name),
	}
	if err := c.mailer.Send(ctx, message); err != nil {
		slog.Error("mail not sent", "subject", message.Subject, "error", err)
	}
}

func (s *Store) NewBackup(c model.Backup) (model.Backup, error) {
	c.ID, c.State = newToken(), "uploading"
	_, err := s.db.Exec(`INSERT INTO backups (id, workspace_id, server, app, database, made_at, size, state, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.WorkspaceID, c.Server, c.App, c.Database, c.MadeAt.Unix(), c.Size, c.State, time.Now().Unix())
	return c, err
}

func (s *Store) BackupOf(workspaceID, id string) (model.Backup, error) {
	c, err := scanBackup(s.db.QueryRow(`SELECT `+backupColumns+` FROM backups WHERE workspace_id = ? AND id = ?`, workspaceID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

func (s *Store) BackupDone(id string, size int64) error {
	_, err := s.db.Exec(`UPDATE backups SET state = 'done', size = ? WHERE id = ?`, size, id)
	return err
}

func (s *Store) Backups(workspaceID, server, app string) ([]model.Backup, error) {
	rows, err := s.db.Query(`SELECT `+backupColumns+` FROM backups WHERE workspace_id = ? AND state = 'done'
		AND (? = '' OR server = ?) AND (? = '' OR app = ?) ORDER BY made_at DESC, id`,
		workspaceID, server, server, app, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	backups := []model.Backup{}
	for rows.Next() {
		c, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		backups = append(backups, c)
	}
	return backups, rows.Err()
}

func (s *Store) Storage(workspaceID string) (int64, error) {
	var used int64
	err := s.db.QueryRow(`SELECT coalesce(sum(size), 0) FROM backups WHERE workspace_id = ?`, workspaceID).Scan(&used)
	return used, err
}

func (s *Store) BackupsSince(workspaceID string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM backups WHERE workspace_id = ? AND created > ?`,
		workspaceID, since.Unix()).Scan(&n)
	return n, err
}

func (s *Store) BackupsMadeBetween(workspaceID, server, app, database string, from, to time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM backups WHERE workspace_id = ? AND server = ? AND app = ? AND database = ?
		AND made_at > ? AND made_at < ?`,
		workspaceID, server, app, database, from.Unix(), to.Unix()).Scan(&n)
	return n, err
}

func (s *Store) Due(now time.Time, keep, grace time.Duration) ([]model.Backup, error) {
	rows, err := s.db.Query(`SELECT `+backupColumns+` FROM backups
		LEFT JOIN subscriptions ON subscriptions.workspace_id = backups.workspace_id
		WHERE subscriptions.workspace_id IS NULL
		OR (subscriptions.status = 'ended' AND subscriptions.ended <= ?)
		OR (subscriptions.status = 'trial' AND subscriptions.trial_ends <= ?)
		OR (backups.state = 'uploading' AND backups.created <= ?)
		OR (backups.state = 'done' AND backups.created <= ? AND backups.id != (
			SELECT newest.id FROM backups AS newest
			WHERE newest.workspace_id = backups.workspace_id AND newest.server = backups.server
			AND newest.app = backups.app AND newest.database = backups.database AND newest.state = 'done'
			ORDER BY newest.made_at DESC, newest.id LIMIT 1))
		ORDER BY backups.created`,
		now.Add(-grace).Unix(), now.Add(-grace).Unix(), now.Add(-24*time.Hour).Unix(), now.Add(-keep).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	due := []model.Backup{}
	for rows.Next() {
		c, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		due = append(due, c)
	}
	return due, rows.Err()
}

func (s *Store) DeleteBackup(id string) error {
	_, err := s.db.Exec(`DELETE FROM backups WHERE id = ?`, id)
	return err
}

func (s *Store) StorageMailDue(workspaceID string, now time.Time) (bool, error) {
	result, err := s.db.Exec(`UPDATE workspaces SET storage_mail = ? WHERE id = ? AND storage_mail <= ?`,
		now.Unix(), workspaceID, now.Add(-24*time.Hour).Unix())
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

const backupColumns = `backups.id, backups.workspace_id, backups.server, backups.app, backups.database, backups.made_at, backups.size, backups.state`

func scanBackup(row interface{ Scan(...any) error }) (model.Backup, error) {
	var c model.Backup
	var madeAt int64
	err := row.Scan(&c.ID, &c.WorkspaceID, &c.Server, &c.App, &c.Database, &madeAt, &c.Size, &c.State)
	c.MadeAt = time.Unix(madeAt, 0).UTC()
	return c, err
}
