package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/protocol"
)

const (
	maxApps       = 100
	maxDomains    = 50
	maxDatabases  = 20
	maxChecks     = 50
	maxAlerts     = 10
	maxAlertField = 2000
	maxError      = 200
	maxProblems   = 50
)

const oldestReport = "v1.0.0-beta.51"

type WorkspaceCloud struct {
	Send         func(context.Context, alert.Destination, alert.Message) error
	SendReported func(context.Context, alert.Destination, alert.Message) error

	servers   []string
	alerts    []alert.Destination
	started   time.Time
	db        *sql.DB
	workspace string

	mu     sync.Mutex
	state  *state
	latest string
	dirty  bool
}

func NewWorkspaceCloud(servers []string, alerts []alert.Destination, db *sql.DB, workspace string) (*WorkspaceCloud, error) {
	return newAt(servers, alerts, db, workspace, time.Now())
}

func newAt(servers []string, alerts []alert.Destination, db *sql.DB, workspace string, now time.Time) (*WorkspaceCloud, error) {
	s, err := loadState(db, workspace)
	if err != nil {
		return nil, fmt.Errorf("load the cloud state: %w", err)
	}
	s.forget(servers, alerts, now)
	return &WorkspaceCloud{
		Send:         alert.Send,
		SendReported: SendPublic,
		servers:      slices.Sorted(slices.Values(servers)),
		alerts:       slices.Clone(alerts),
		started:      now,
		db:           db,
		workspace:    workspace,
		state:        s,
	}, nil
}

func connectLine(server string) string {
	return build.Name + " cloud connect --server " + server
}

func tooOld(version string) bool {
	return build.NewerVersion(oldestReport, version)
}

func trimOld(r report.Report) report.Report {
	if !tooOld(r.Version) {
		return r
	}
	return report.Report{Server: r.Server, Version: r.Version, EverySeconds: r.EverySeconds, Needs: []report.Need{{Text: "Outdated", Command: build.Name + " update"}}}
}

func (w *WorkspaceCloud) SetServers(servers []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.servers = slices.Sorted(slices.Values(servers))
	w.state.forget(w.servers, w.alerts, time.Now())
	w.dirty = true
}

func (w *WorkspaceCloud) SetLatest(version string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.latest = version
}

func (w *WorkspaceCloud) Last(server string) (report.Report, time.Time, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	srv := w.state.Servers[server]
	if srv == nil {
		return report.Report{}, time.Time{}, false
	}
	return srv.Report, srv.Received, true
}

func (w *WorkspaceCloud) Receive(server string, r report.Report) error {
	if r.Server != server {
		return fmt.Errorf("this token is for server %s", server)
	}
	r = trimOld(r)
	if err := checkReport(&r); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.Contains(w.servers, server) {
		return fmt.Errorf("%s is not a server of this workspace", server)
	}
	w.state.receive(server, r, time.Now())
	w.state.forgetUnsent(w.alerts)
	w.dirty = true
	return nil
}

func (w *WorkspaceCloud) Tick(ctx context.Context) {
	w.mu.Lock()
	alerts := w.state.alerts(w.started, time.Now())
	for _, m := range alerts {
		slog.Info("alert", "server", m.Server, "app", m.App, "title", m.Title)
		for _, d := range w.state.destinations(m.Server, w.alerts) {
			w.state.Unsent = append(w.state.Unsent, unsent{To: d, Message: m})
		}
	}
	todo := w.state.Unsent
	w.state.Unsent = nil
	w.mu.Unlock()

	failed := w.sendAll(ctx, todo)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.state.Unsent = append(failed, w.state.Unsent...)
	w.state.Unsent = w.state.Unsent[max(0, len(w.state.Unsent)-kept):]
	w.dirty = w.dirty || len(alerts) > 0
}

func (w *WorkspaceCloud) sendAll(ctx context.Context, todo []unsent) []unsent {
	var destinations []alert.Destination
	alerts := map[alert.Destination][]unsent{}
	for _, u := range todo {
		if alerts[u.To] == nil {
			destinations = append(destinations, u.To)
		}
		alerts[u.To] = append(alerts[u.To], u)
	}
	failed := make([][]unsent, len(destinations))
	var wait sync.WaitGroup
	for i, to := range destinations {
		wait.Go(func() { failed[i] = w.sendInOrder(ctx, alerts[to]) })
	}
	wait.Wait()
	return slices.Concat(failed...)
}

func (w *WorkspaceCloud) sendInOrder(ctx context.Context, alerts []unsent) []unsent {
	for i, u := range alerts {
		if err := w.send(ctx, u); err != nil {
			slog.Error("alert not sent, trying again soon", "kind", u.To.Kind, "title", u.Message.Title, "error", err)
			return alerts[i:]
		}
	}
	return nil
}

func (w *WorkspaceCloud) send(ctx context.Context, u unsent) error {
	if slices.Contains(w.alerts, u.To) {
		return w.Send(ctx, u.To, u.Message)
	}
	return w.SendReported(ctx, u.To, u.Message)
}

var public = alert.NewSender(RefusePrivate)

func SendPublic(ctx context.Context, d alert.Destination, m alert.Message) error {
	if d.URL != "" && !strings.HasPrefix(d.URL, "https://") {
		return errors.New("the alert url must start with https://")
	}
	return public.Send(ctx, d, m)
}

func (w *WorkspaceCloud) Visit(ctx context.Context, visitor *Visitor) {
	w.mu.Lock()
	names := slices.Sorted(maps.Keys(w.state.Domains))
	servers := make([]string, len(names))
	for i, name := range names {
		servers[i] = w.state.Domains[name].Server
	}
	w.mu.Unlock()
	codes, reasons, statusCodes := make([]string, len(names)), make([]string, len(names)), make([]int, len(names))
	var wait sync.WaitGroup
	for i, name := range names {
		wait.Go(func() { codes[i], reasons[i], statusCodes[i] = visitor.Visit(ctx, name) })
	}
	wait.Wait()
	if ctx.Err() != nil {
		return
	}
	online := true
	if serverAllFailed(servers, codes, reasons) {
		online = visitor.Online(ctx)
		if ctx.Err() != nil {
			return
		}
		if !online {
			slog.Warn("skipping failed domain checks, outbound network unreachable")
		}
	}
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, name := range names {
		up := codes[i] == "" && reasons[i] == ""
		if !online && !up {
			continue
		}
		if d := w.state.Domains[name]; d != nil {
			d.visited(codes[i], reasons[i], statusCodes[i], now)
			w.dirty = true
		}
	}
}

func serverAllFailed(servers, codes, reasons []string) bool {
	seen := map[string]bool{}
	for i, srv := range servers {
		if codes[i] == "" && reasons[i] == "" {
			seen[srv] = true
		} else if !seen[srv] {
			seen[srv] = false
		}
	}
	for _, up := range seen {
		if !up {
			return true
		}
	}
	return false
}

func (w *WorkspaceCloud) Save() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.dirty {
		return nil
	}
	if err := saveState(w.db, w.workspace, w.state); err != nil {
		return err
	}
	w.dirty = false
	return nil
}

var hostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func checkReport(r *report.Report) error {
	if len(r.Apps) > maxApps {
		return fmt.Errorf("more than %d apps", maxApps)
	}
	if len(r.Alerts) > maxAlerts {
		return fmt.Errorf("more than %d alerts", maxAlerts)
	}
	if len(r.Problems) > maxProblems {
		return fmt.Errorf("more than %d problems", maxProblems)
	}
	for i, problem := range r.Problems {
		r.Problems[i] = clip(problem, maxError)
	}
	if len(r.Needs) > maxProblems {
		return fmt.Errorf("more than %d needs", maxProblems)
	}
	for i := range r.Needs {
		r.Needs[i].Text = clip(r.Needs[i].Text, maxError)
		r.Needs[i].Command = clip(r.Needs[i].Command, maxError)
	}
	for _, d := range r.Alerts {
		if len(d.Kind)+len(d.URL)+len(d.Token)+len(d.ChatID)+len(d.To)+len(d.SMTP)+len(d.User)+len(d.Password)+len(d.From)+len(d.Secret) > maxAlertField {
			return errors.New("an alert is too long")
		}
	}
	r.Alerts = slices.DeleteFunc(r.Alerts, func(d report.Alert) bool { return !sendable(d) })
	for i := range r.Apps {
		app := &r.Apps[i]
		if err := protocol.CheckName(app.Name); err != nil {
			return err
		}
		if len(app.Domains) > maxDomains || len(app.Databases) > maxDatabases {
			return fmt.Errorf("%s has more than %d domains or %d databases", app.Name, maxDomains, maxDatabases)
		}
		for _, d := range app.Domains {
			if len(d) > 253 || !hostname.MatchString(d) || net.ParseIP(d) != nil {
				return fmt.Errorf("%q of %s is not a plain domain name", d, app.Name)
			}
		}
		for j := range app.Databases {
			db := &app.Databases[j]
			if db.Name == "" || len(db.Name) > 200 || !utf8.ValidString(db.Name) || strings.ContainsFunc(db.Name, unicode.IsControl) {
				return fmt.Errorf("%q of %s is not a database name", db.Name, app.Name)
			}
			db.Error = clip(db.Error, maxError)
			if len(db.Checks) > maxChecks {
				return fmt.Errorf("%s of %s has more than %d checks", db.Name, app.Name, maxChecks)
			}
			for k := range db.Checks {
				db.Checks[k].Error = clip(db.Checks[k].Error, maxError)
			}
		}
	}
	return nil
}

func sendable(d report.Alert) bool {
	if alert.Check(d) != nil {
		return false
	}
	if d.Kind == "email" {
		host, _, _ := net.SplitHostPort(d.SMTP)
		return !privateAddress(host)
	}
	if d.URL == "" {
		return true
	}
	address, err := url.Parse(d.URL)
	return err == nil && address.Scheme == "https" && !privateAddress(address.Hostname())
}

func privateAddress(host string) bool {
	return net.ParseIP(host) != nil && RefusePrivate("tcp", net.JoinHostPort(host, "443"), nil) != nil
}

func clip(text string, n int) string {
	if len(text) <= n {
		return text
	}
	for n > 0 && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n] + "…"
}
