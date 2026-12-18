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
	ErrNotPaid        = errors.New("copies come with a paid plan of " + build.Name + " cloud")
	ErrFull           = errors.New("the storage for copies is full")
	ErrTooOften       = errors.New("another copy of this database was made within 50 minutes: one an hour per database")
	ErrNotUploaded    = errors.New("the copy is not in the bucket: upload it first")
	ErrBackupNotFound = errors.New("no such copy")
	ErrNotACopy       = errors.New("not a copy")
)

type Backups struct {
	store  *Store
	bucket *Bucket
	mailer Mailer
	appURL string
	mu     sync.Mutex
}

func NewBackups(store *Store, bucket *Bucket, mailer Mailer, appURL string) *Backups {
	return &Backups{store: store, bucket: bucket, mailer: mailer, appURL: strings.TrimRight(appURL, "/")}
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
	if !space.CopiesOn(now) {
		return BackupUpload{}, ErrNotPaid
	}
	if err := r.check(now); err != nil {
		return BackupUpload{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	near, err := c.store.CopiesMadeBetween(space.ID, server, r.App, r.Database, r.MadeAt.Add(-every), r.MadeAt.Add(every))
	if err != nil {
		return BackupUpload{}, err
	}
	all, err := c.store.CopiesSince(space.ID, now.Add(-time.Hour))
	if err != nil {
		return BackupUpload{}, err
	}
	if near > 0 || all >= perHour {
		return BackupUpload{}, ErrTooOften
	}
	used, err := c.store.Storage(space.ID)
	if err != nil {
		return BackupUpload{}, err
	}
	if used+r.Size > StorageLimit(space) {
		c.mailFull(ctx, space, now)
		return BackupUpload{}, fmt.Errorf("%w, %s: old copies go after 14 days, then new ones fit", ErrFull, storageText(space))
	}
	copy, err := c.store.NewCopy(model.Backup{WorkspaceID: space.ID, Server: server, App: r.App, Database: r.Database, MadeAt: r.MadeAt, Size: r.Size})
	if err != nil {
		return BackupUpload{}, err
	}
	address, err := c.bucket.UploadURL(ctx, copy.Key(), r.Size)
	if err != nil {
		return BackupUpload{}, err
	}
	slog.Info("copy: upload starts", "workspace", space.ID, "server", server, "app", r.App, "copy", copy.ID, "size", r.Size)
	return BackupUpload{ID: copy.ID, URL: address}, nil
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
	case !protocol.ValidAppName(r.App):
		return fmt.Errorf("%w: %q is not an app", ErrNotACopy, r.App)
	case r.Database == "" || len(r.Database) > 200 || strings.ContainsFunc(r.Database, unicode.IsControl):
		return fmt.Errorf("%w: %q is not a database", ErrNotACopy, r.Database)
	case r.MadeAt.IsZero():
		return fmt.Errorf("%w: it needs the time it was made", ErrNotACopy)
	case r.MadeAt.After(now.Add(time.Hour)):
		return fmt.Errorf("%w: it was made at %s, in the future", ErrNotACopy, r.MadeAt.UTC().Format(time.RFC3339))
	case r.Size <= 0 || r.Size > BackupStorage:
		return fmt.Errorf("%w: %d bytes do not fit", ErrNotACopy, r.Size)
	}
	return nil
}

func (c *Backups) Done(ctx context.Context, token, id string) error {
	space, server, err := c.server(token)
	if err != nil {
		return err
	}
	copy, err := c.store.CopyOf(space.ID, id)
	if errors.Is(err, ErrNotFound) || err == nil && copy.Server != server {
		return ErrBackupNotFound
	}
	if err != nil || copy.State == "done" {
		return err
	}
	size, err := c.bucket.Size(ctx, copy.Key())
	if errors.Is(err, errMissing) {
		return ErrNotUploaded
	}
	if err != nil {
		return err
	}
	slog.Info("copy: done", "workspace", space.ID, "server", server, "copy", id, "size", size)
	return c.store.CopyDone(id, size)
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
	return c.store.Copies(workspaceID, server, app)
}

func (c *Backups) DownloadURL(ctx context.Context, workspaceID, id string) (string, error) {
	copy, err := c.store.CopyOf(workspaceID, id)
	if errors.Is(err, ErrNotFound) || err == nil && copy.State != "done" {
		return "", ErrBackupNotFound
	}
	if err != nil {
		return "", err
	}
	return c.bucket.DownloadURL(ctx, copy.Key())
}

func (c *Backups) Prune(ctx context.Context, now time.Time) error {
	due, err := c.store.Due(now, KeepBackups, BackupGrace)
	if err != nil {
		return err
	}
	for _, copy := range due {
		err := c.bucket.Delete(ctx, copy.Key())
		if errors.Is(err, errLocked) {
			continue
		}
		if err != nil {
			return fmt.Errorf("delete the copy %s: %w", copy.ID, err)
		}
		if err := c.store.DeleteCopy(copy.ID); err != nil {
			return err
		}
	}
	return nil
}

func (c *Backups) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := c.Prune(ctx, time.Now()); err != nil {
			slog.Error("copy: prune", "error", err)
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
		Subject: "Your " + build.Name + " cloud storage for copies is full",
		Text: fmt.Sprintf("Your servers sent %s cloud all the copies it keeps for your workspace: %s. "+
			"No new copy goes in until old ones end, 14 days after they came. No old copy is deleted for it.\n\n"+
			"Your servers still copy to your own bucket.\n\nSee the copies: %s backups --app <app> --server <server>\n%s/cloud",
			build.Name, storageText(space), build.Name, c.appURL),
	}
	if err := c.mailer.Send(ctx, message); err != nil {
		slog.Error("mail not sent", "subject", message.Subject, "error", err)
	}
}

func (s *Store) NewCopy(c model.Backup) (model.Backup, error) {
	c.ID, c.State = newToken(), "uploading"
	_, err := s.db.Exec(`INSERT INTO copies (id, workspace_id, server, app, database, made_at, size, state, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.WorkspaceID, c.Server, c.App, c.Database, c.MadeAt.Unix(), c.Size, c.State, time.Now().Unix())
	return c, err
}

func (s *Store) CopyOf(workspaceID, id string) (model.Backup, error) {
	c, err := scanCopy(s.db.QueryRow(`SELECT `+copyColumns+` FROM copies WHERE workspace_id = ? AND id = ?`, workspaceID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

func (s *Store) CopyDone(id string, size int64) error {
	_, err := s.db.Exec(`UPDATE copies SET state = 'done', size = ? WHERE id = ?`, size, id)
	return err
}

func (s *Store) Copies(workspaceID, server, app string) ([]model.Backup, error) {
	rows, err := s.db.Query(`SELECT `+copyColumns+` FROM copies WHERE workspace_id = ? AND state = 'done'
		AND (? = '' OR server = ?) AND (? = '' OR app = ?) ORDER BY made_at DESC, id`,
		workspaceID, server, server, app, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	copies := []model.Backup{}
	for rows.Next() {
		c, err := scanCopy(rows)
		if err != nil {
			return nil, err
		}
		copies = append(copies, c)
	}
	return copies, rows.Err()
}

func (s *Store) Storage(workspaceID string) (int64, error) {
	var used int64
	err := s.db.QueryRow(`SELECT coalesce(sum(size), 0) FROM copies WHERE workspace_id = ?`, workspaceID).Scan(&used)
	return used, err
}

func (s *Store) CopiesSince(workspaceID string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM copies WHERE workspace_id = ? AND created > ?`,
		workspaceID, since.Unix()).Scan(&n)
	return n, err
}

func (s *Store) CopiesMadeBetween(workspaceID, server, app, database string, from, to time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM copies WHERE workspace_id = ? AND server = ? AND app = ? AND database = ?
		AND made_at > ? AND made_at < ?`,
		workspaceID, server, app, database, from.Unix(), to.Unix()).Scan(&n)
	return n, err
}

func (s *Store) Due(now time.Time, keep, grace time.Duration) ([]model.Backup, error) {
	rows, err := s.db.Query(`SELECT `+copyColumns+` FROM copies
		LEFT JOIN subscriptions ON subscriptions.workspace_id = copies.workspace_id
		WHERE subscriptions.workspace_id IS NULL
		OR (subscriptions.status = 'ended' AND subscriptions.ended <= ?)
		OR (subscriptions.status = 'trial' AND subscriptions.trial_ends <= ?)
		OR (copies.state = 'uploading' AND copies.created <= ?)
		OR (copies.state = 'done' AND copies.created <= ? AND copies.id != (
			SELECT newest.id FROM copies AS newest
			WHERE newest.workspace_id = copies.workspace_id AND newest.server = copies.server
			AND newest.app = copies.app AND newest.database = copies.database AND newest.state = 'done'
			ORDER BY newest.made_at DESC, newest.id LIMIT 1))
		ORDER BY copies.created`,
		now.Add(-grace).Unix(), now.Add(-grace).Unix(), now.Add(-24*time.Hour).Unix(), now.Add(-keep).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	due := []model.Backup{}
	for rows.Next() {
		c, err := scanCopy(rows)
		if err != nil {
			return nil, err
		}
		due = append(due, c)
	}
	return due, rows.Err()
}

func (s *Store) DeleteCopy(id string) error {
	_, err := s.db.Exec(`DELETE FROM copies WHERE id = ?`, id)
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

const copyColumns = `copies.id, copies.workspace_id, copies.server, copies.app, copies.database, copies.made_at, copies.size, copies.state`

func scanCopy(row interface{ Scan(...any) error }) (model.Backup, error) {
	var c model.Backup
	var madeAt int64
	err := row.Scan(&c.ID, &c.WorkspaceID, &c.Server, &c.App, &c.Database, &madeAt, &c.Size, &c.State)
	c.MadeAt = time.Unix(madeAt, 0).UTC()
	return c, err
}
