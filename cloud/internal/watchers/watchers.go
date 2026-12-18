package watchers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/cloud/internal/counts"
	"github.com/axadrn/moin/cloud/internal/mailer"
	"github.com/axadrn/moin/cloud/internal/workspace"
	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/internal/watcher"
)

const (
	tickEvery    = 5 * time.Second
	visitEvery   = time.Minute
	visitsAtOnce = 32
)

var ErrUnknownToken = errors.New("unknown token")

const mailKind = "mail"

type Watchers struct {
	Latest string

	store   *workspace.Store
	counts  *counts.Counts
	mailer  mailer.Mailer
	visitor *watcher.Visitor
	appURL  string

	mu          sync.Mutex
	byWorkspace map[string]*watcher.Watcher
	names       sync.Mutex
}

func New(store *workspace.Store, counts *counts.Counts, mailer mailer.Mailer, appURL string) *Watchers {
	return &Watchers{
		store:       store,
		counts:      counts,
		mailer:      mailer,
		visitor:     watcher.NewVisitor(visitsAtOnce),
		appURL:      strings.TrimRight(appURL, "/"),
		byWorkspace: map[string]*watcher.Watcher{},
	}
}

func (ws *Watchers) Counts() *counts.Counts {
	return ws.counts
}

func (ws *Watchers) Load() error {
	ids, err := ws.store.WatchedWorkspaces()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := ws.of(id); err != nil {
			return err
		}
	}
	return nil
}

func (ws *Watchers) of(id string) (*watcher.Watcher, error) {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	if w := ws.byWorkspace[id]; w != nil {
		return w, nil
	}
	space, err := ws.store.Workspace(id)
	if err != nil {
		return nil, err
	}
	servers, err := ws.store.ServerNames(id)
	if err != nil {
		return nil, err
	}
	w, err := watcher.New(servers, []alert.Destination{{Kind: mailKind}}, ws.store.DB(), id)
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", id, err)
	}
	w.Send = ws.mail(id, space.Mail)
	w.SendReported = ws.reported(id)
	w.Connect = func(server string) string { return build.Name + " watcher connect --server " + server }
	w.SetLatest(ws.Latest)
	ws.byWorkspace[id] = w
	return w, nil
}

func (ws *Watchers) mail(id, to string) func(context.Context, alert.Destination, alert.Message) error {
	return func(ctx context.Context, _ alert.Destination, m alert.Message) error {
		if !ws.alertsOn(id, m) {
			return nil
		}
		text := m.Text
		if text != "" {
			text += "\n\n"
		}
		return ws.mailer.Send(ctx, mailer.Message{To: to, Subject: m.Title, Text: text + ws.appURL + "/cloud"})
	}
}

func (ws *Watchers) reported(id string) func(context.Context, alert.Destination, alert.Message) error {
	return func(ctx context.Context, d alert.Destination, m alert.Message) error {
		if !ws.alertsOn(id, m) {
			return nil
		}
		return watcher.SendPublic(ctx, d, m)
	}
}

func (ws *Watchers) alertsOn(id string, m alert.Message) bool {
	space, err := ws.store.Workspace(id)
	if err != nil {
		slog.Error("alert not sent", "workspace", id, "title", m.Title, "error", err)
		return false
	}
	if !space.AlertsOn(time.Now()) {
		slog.Info("alert not sent, the trial is over", "workspace", id, "title", m.Title)
		return false
	}
	return true
}

func (ws *Watchers) Receive(token string, r report.Report) error {
	id, name, err := ws.store.ServerByToken(token)
	if errors.Is(err, workspace.ErrNotFound) {
		return ErrUnknownToken
	}
	if err != nil {
		return err
	}
	w, err := ws.of(id)
	if err != nil {
		return err
	}
	if r.Server != name {
		if err := ws.rename(w, id, token, r.Server); err != nil {
			return err
		}
		name = r.Server
	}
	before, at, hadOne := w.Last(name)
	if err := w.Receive(name, r); err != nil {
		return err
	}
	var prev *report.Report
	if hadOne {
		prev = &before
	}
	now := time.Now()
	if err := ws.counts.Report(prev, at, r, now); err != nil {
		slog.Error("count a report", "error", err)
	}
	return ws.store.StartTrial(id, now)
}

func (ws *Watchers) rename(w *watcher.Watcher, id, token, name string) error {
	if err := watcher.CheckName(name); err != nil {
		return err
	}
	ws.names.Lock()
	defer ws.names.Unlock()
	old, err := ws.store.RenameServer(token, name)
	switch {
	case errors.Is(err, workspace.ErrNotFound):
		return ErrUnknownToken
	case errors.Is(err, workspace.ErrNameTaken):
		return fmt.Errorf("this token is for server %s, and another server of this workspace is called %s", old, name)
	case err != nil || old == name:
		return err
	}
	w.Rename(old, name)
	slog.Info("a server has a new name", "workspace", id, "server", old, "name", name)
	return nil
}

func (ws *Watchers) Changed(id string) error {
	ws.names.Lock()
	defer ws.names.Unlock()
	w, err := ws.of(id)
	if err != nil {
		return err
	}
	servers, err := ws.store.ServerNames(id)
	if err != nil {
		return err
	}
	w.SetServers(servers)
	return nil
}

func (ws *Watchers) Forget(id string) {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	delete(ws.byWorkspace, id)
}

func (ws *Watchers) View(id string) (watcher.View, error) {
	w, err := ws.of(id)
	if err != nil {
		return watcher.View{}, err
	}
	return w.View(), nil
}

func (ws *Watchers) Run(ctx context.Context) {
	ticks := time.NewTicker(tickEvery)
	visits := time.NewTicker(visitEvery)
	defer ticks.Stop()
	defer visits.Stop()
	for {
		select {
		case <-ctx.Done():
			ws.save()
			return
		case <-ticks.C:
			ws.tick(ctx)
		case <-visits.C:
			ws.visit(ctx)
			ws.tick(ctx)
			ws.mailTrials(ctx)
		}
		ws.save()
	}
}

func (ws *Watchers) all() map[string]*watcher.Watcher {
	ws.mu.Lock()
	defer ws.mu.Unlock()
	all := make(map[string]*watcher.Watcher, len(ws.byWorkspace))
	for id, w := range ws.byWorkspace {
		all[id] = w
	}
	return all
}

func (ws *Watchers) tick(ctx context.Context) {
	var wait sync.WaitGroup
	for _, w := range ws.all() {
		wait.Go(func() { w.Tick(ctx) })
	}
	wait.Wait()
}

func (ws *Watchers) visit(ctx context.Context) {
	var wait sync.WaitGroup
	for _, w := range ws.all() {
		wait.Go(func() { w.Visit(ctx, ws.visitor) })
	}
	wait.Wait()
}

func (ws *Watchers) save() {
	for id, w := range ws.all() {
		if err := w.Save(); err != nil {
			slog.Error("save watcher state", "workspace", id, "error", err)
		}
	}
}
