package copies

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/axadrn/moin/cloud/internal/mailer"
	"github.com/axadrn/moin/cloud/internal/workspace"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const (
	Storage      = 50 << 30
	TrialStorage = 5 << 30
	Keep         = 14 * 24 * time.Hour
	Grace        = 30 * 24 * time.Hour
	every        = 50 * time.Minute
	perHour      = 100
)

var (
	ErrUnknownToken = errors.New("unknown token")
	ErrNotPaid      = errors.New("copies come with a paid plan of " + build.Name + " cloud")
	ErrFull         = errors.New("the storage for copies is full")
	ErrTooOften     = errors.New("another copy of this database was made within 50 minutes: one an hour per database")
	ErrNotUploaded  = errors.New("the copy is not in the bucket: upload it first")
	ErrNotFound     = errors.New("no such copy")
	ErrNotACopy     = errors.New("not a copy")
)

type Copies struct {
	store  *workspace.Store
	bucket *Bucket
	mailer mailer.Mailer
	appURL string
	mu     sync.Mutex
}

func New(store *workspace.Store, bucket *Bucket, mailer mailer.Mailer, appURL string) *Copies {
	return &Copies{store: store, bucket: bucket, mailer: mailer, appURL: strings.TrimRight(appURL, "/")}
}

type Request struct {
	App      string    `json:"app"`
	Database string    `json:"database"`
	MadeAt   time.Time `json:"made_at"`
	Size     int64     `json:"size"`
}

type Upload struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

func (c *Copies) Start(ctx context.Context, token string, r Request) (Upload, error) {
	space, server, err := c.server(token)
	if err != nil {
		return Upload{}, err
	}
	now := time.Now()
	if !space.CopiesOn(now) {
		return Upload{}, ErrNotPaid
	}
	if err := r.check(now); err != nil {
		return Upload{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	near, err := c.store.CopiesMadeBetween(space.ID, server, r.App, r.Database, r.MadeAt.Add(-every), r.MadeAt.Add(every))
	if err != nil {
		return Upload{}, err
	}
	all, err := c.store.CopiesSince(space.ID, now.Add(-time.Hour))
	if err != nil {
		return Upload{}, err
	}
	if near > 0 || all >= perHour {
		return Upload{}, ErrTooOften
	}
	used, err := c.store.Storage(space.ID)
	if err != nil {
		return Upload{}, err
	}
	if used+r.Size > StorageLimit(space) {
		c.mailFull(ctx, space, now)
		return Upload{}, fmt.Errorf("%w, %s: old copies go after 14 days, then new ones fit", ErrFull, storageText(space))
	}
	copy, err := c.store.NewCopy(workspace.Copy{WorkspaceID: space.ID, Server: server, App: r.App, Database: r.Database, MadeAt: r.MadeAt, Size: r.Size})
	if err != nil {
		return Upload{}, err
	}
	address, err := c.bucket.UploadURL(ctx, copy.Key(), r.Size)
	if err != nil {
		return Upload{}, err
	}
	slog.Info("copy: upload starts", "workspace", space.ID, "server", server, "app", r.App, "copy", copy.ID, "size", r.Size)
	return Upload{ID: copy.ID, URL: address}, nil
}

func StorageLimit(space workspace.Workspace) int64 {
	if space.Status == "trial" && space.TrialDays <= 30 {
		return TrialStorage
	}
	return Storage
}

func storageText(space workspace.Workspace) string {
	if StorageLimit(space) == TrialStorage {
		return fmt.Sprintf("%d GB during the trial, %d GB with a subscription", TrialStorage>>30, Storage>>30)
	}
	return fmt.Sprintf("%d GB", Storage>>30)
}

func (r Request) check(now time.Time) error {
	switch {
	case !protocol.ValidAppName(r.App):
		return fmt.Errorf("%w: %q is not an app", ErrNotACopy, r.App)
	case r.Database == "" || len(r.Database) > 200 || strings.ContainsFunc(r.Database, unicode.IsControl):
		return fmt.Errorf("%w: %q is not a database", ErrNotACopy, r.Database)
	case r.MadeAt.IsZero():
		return fmt.Errorf("%w: it needs the time it was made", ErrNotACopy)
	case r.MadeAt.After(now.Add(time.Hour)):
		return fmt.Errorf("%w: it was made at %s, in the future", ErrNotACopy, r.MadeAt.UTC().Format(time.RFC3339))
	case r.Size <= 0 || r.Size > Storage:
		return fmt.Errorf("%w: %d bytes do not fit", ErrNotACopy, r.Size)
	}
	return nil
}

func (c *Copies) Done(ctx context.Context, token, id string) error {
	space, server, err := c.server(token)
	if err != nil {
		return err
	}
	copy, err := c.store.CopyOf(space.ID, id)
	if errors.Is(err, workspace.ErrNotFound) || err == nil && copy.Server != server {
		return ErrNotFound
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

func (c *Copies) server(token string) (workspace.Workspace, string, error) {
	id, server, err := c.store.ServerByToken(token)
	if errors.Is(err, workspace.ErrNotFound) {
		return workspace.Workspace{}, "", ErrUnknownToken
	}
	if err != nil {
		return workspace.Workspace{}, "", err
	}
	space, err := c.store.Workspace(id)
	return space, server, err
}

func (c *Copies) List(workspaceID, server, app string) ([]workspace.Copy, error) {
	return c.store.Copies(workspaceID, server, app)
}

func (c *Copies) DownloadURL(ctx context.Context, workspaceID, id string) (string, error) {
	copy, err := c.store.CopyOf(workspaceID, id)
	if errors.Is(err, workspace.ErrNotFound) || err == nil && copy.State != "done" {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return c.bucket.DownloadURL(ctx, copy.Key())
}

func (c *Copies) Prune(ctx context.Context, now time.Time) error {
	due, err := c.store.Due(now, Keep, Grace)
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

func (c *Copies) Run(ctx context.Context) {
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

func (c *Copies) mailFull(ctx context.Context, space workspace.Workspace, now time.Time) {
	due, err := c.store.StorageMailDue(space.ID, now)
	if err != nil || !due {
		return
	}
	message := mailer.Message{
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
