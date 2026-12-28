package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/docsurl"
	"github.com/axadrn/moin/internal/report"
)

const (
	tickEvery    = 5 * time.Second
	visitEvery   = time.Minute
	visitsAtOnce = 32
)

var ErrUnknownToken = errors.New("unknown token")

const mailKind = "mail"

type Cloud struct {
	store   *Store
	counts  *Counts
	mailer  Mailer
	visitor *Visitor

	mu          sync.Mutex
	byWorkspace map[string]*WorkspaceCloud
	names       sync.Mutex
	visiting    atomic.Bool
	visitWait   sync.WaitGroup
}

func NewCloud(store *Store, counts *Counts, mailer Mailer) *Cloud {
	return &Cloud{
		store:       store,
		counts:      counts,
		mailer:      mailer,
		visitor:     NewVisitor(visitsAtOnce),
		byWorkspace: map[string]*WorkspaceCloud{},
	}
}

func (c *Cloud) Load() error {
	ids, err := c.store.CloudWorkspaces()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := c.of(id); err != nil {
			return err
		}
	}
	return nil
}

func (c *Cloud) of(id string) (*WorkspaceCloud, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if w := c.byWorkspace[id]; w != nil {
		return w, nil
	}
	space, err := c.store.Workspace(id)
	if err != nil {
		return nil, err
	}
	servers, err := c.store.ServerNames(id)
	if err != nil {
		return nil, err
	}
	w, err := NewWorkspaceCloud(servers, []alert.Destination{{Kind: mailKind}}, c.store.DB(), id)
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", id, err)
	}
	w.Send = c.mail(id, space.Mail)
	w.SendReported = c.reported(id)
	c.byWorkspace[id] = w
	return w, nil
}

func (c *Cloud) mail(id, to string) func(context.Context, alert.Destination, alert.Message) error {
	return func(ctx context.Context, _ alert.Destination, m alert.Message) error {
		on, err := c.alertsOn(id, m)
		if err != nil {
			return err
		}
		if !on {
			return nil
		}
		text := m.Text
		if text != "" {
			text += "\n\n"
		}
		return c.mailer.Send(ctx, Mail{To: to, Subject: m.Title, Text: text + fmt.Sprintf("Run %s cloud or see %s", build.Name, docsurl.URL("cloud"))})
	}
}

func (c *Cloud) reported(id string) func(context.Context, alert.Destination, alert.Message) error {
	return func(ctx context.Context, d alert.Destination, m alert.Message) error {
		on, err := c.alertsOn(id, m)
		if err != nil {
			return err
		}
		if !on {
			return nil
		}
		return SendPublic(ctx, d, m)
	}
}

func (c *Cloud) alertsOn(id string, m alert.Message) (bool, error) {
	space, err := c.store.Workspace(id)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		slog.Error("alert not sent", "workspace", id, "title", m.Title, "error", err)
		return false, err
	}
	if !space.AlertsOn(time.Now()) {
		slog.Info("alert not sent, the trial is over", "workspace", id, "title", m.Title)
		return false, nil
	}
	return true, nil
}

func (c *Cloud) Receive(token string, r report.Report) error {
	id, name, err := c.store.ServerByToken(token)
	if errors.Is(err, ErrNotFound) {
		return ErrUnknownToken
	}
	if err != nil {
		return err
	}
	w, err := c.of(id)
	if err != nil {
		return err
	}
	if r.Server != name {
		return fmt.Errorf("%w: this token is for server %s, not %s", ErrBadReport, name, r.Server)
	}
	before, at, hadOne := w.Last(name)
	if err := w.Receive(name, r); err != nil {
		return err
	}
	var prev *report.Report
	if hadOne && !tooOld(before.Version) {
		prev = &before
	}
	now := time.Now()
	if err := c.counts.Report(prev, at, r, now); err != nil {
		slog.Error("count a report", "error", err)
	}
	return c.store.StartTrial(id, now)
}

func (c *Cloud) Changed(id string) error {
	c.names.Lock()
	defer c.names.Unlock()
	w, err := c.of(id)
	if err != nil {
		return err
	}
	servers, err := c.store.ServerNames(id)
	if err != nil {
		return err
	}
	w.SetServers(servers)
	return nil
}

func (c *Cloud) View(id string) (model.CloudView, error) {
	w, err := c.of(id)
	if err != nil {
		return model.CloudView{}, err
	}
	return w.View(), nil
}

func (c *Cloud) Run(ctx context.Context) {
	ticks := time.NewTicker(tickEvery)
	visits := time.NewTicker(visitEvery)
	defer ticks.Stop()
	defer visits.Stop()
	for {
		select {
		case <-ctx.Done():
			c.visitWait.Wait()
			drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendPassTimeout)
			c.tick(drainCtx)
			cancel()
			c.save()
			return
		case <-ticks.C:
			c.tick(ctx)
		case <-visits.C:
			c.startVisit(ctx)
			c.tick(ctx)
			c.mailTrials(ctx)
		}
		c.save()
	}
}

func (c *Cloud) startVisit(ctx context.Context) bool {
	if !c.visiting.CompareAndSwap(false, true) {
		slog.Warn("skipping domain visits, previous pass still running")
		return false
	}
	c.visitWait.Go(func() {
		defer c.visiting.Store(false)
		c.visit(ctx)
	})
	return true
}

func (c *Cloud) all() map[string]*WorkspaceCloud {
	c.mu.Lock()
	defer c.mu.Unlock()
	all := make(map[string]*WorkspaceCloud, len(c.byWorkspace))
	for id, w := range c.byWorkspace {
		all[id] = w
	}
	return all
}

func (c *Cloud) tick(ctx context.Context) {
	var wait sync.WaitGroup
	for _, w := range c.all() {
		wait.Go(func() { w.Tick(ctx) })
	}
	wait.Wait()
}

func (c *Cloud) visit(ctx context.Context) {
	var wait sync.WaitGroup
	for _, w := range c.all() {
		wait.Go(func() { w.Visit(ctx, c.visitor) })
	}
	wait.Wait()
}

func (c *Cloud) save() {
	for id, w := range c.all() {
		if err := w.Save(); err != nil {
			slog.Error("save the cloud state", "workspace", id, "error", err)
		}
	}
}
