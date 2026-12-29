package service

import (
	"context"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
)

type outbox []Mail

func (o *outbox) Send(_ context.Context, m Mail) error {
	*o = append(*o, m)
	return nil
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func TestReceiveAndMail(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")

	if err := cloud.Receive("wrong", report.Report{Server: "prod"}); !errors.Is(err, ErrUnknownToken) {
		t.Errorf("a wrong token: %v", err)
	}
	if err := cloud.Receive(token, report.Report{Server: "a b"}); err == nil {
		t.Error("took a report with an odd name")
	}
	if err := cloud.Receive(token, report.Report{Server: "prod", EverySeconds: 60}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Workspace(space.ID); got.TrialEnds.IsZero() {
		t.Error("the first report did not start the trial")
	}

	send := cloud.mail(space.ID, "ada@example.com")
	if err := send(t.Context(), alert.Destination{Kind: mailKind}, alert.Message{Title: "prod stopped reporting", Text: "No report since 10:00."}); err != nil {
		t.Fatal(err)
	}
	if len(*mails) != 1 || (*mails)[0].To != "ada@example.com" || (*mails)[0].Subject != "prod stopped reporting" || !strings.HasSuffix((*mails)[0].Text, "Run "+build.Name+" cloud or see https://"+build.Name+".run/docs/cloud") {
		t.Errorf("mails = %+v", *mails)
	}
	view, _ := cloud.View(space.ID)
	if len(view.Servers) != 1 || view.Servers[0].Name != "prod" {
		t.Errorf("view = %+v", view)
	}
}

func TestOldReportOnlyAlive(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	counts := NewCounts(database)
	cloud := NewCloud(store, counts, &outbox{})
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")
	shop := report.App{Name: "shop", Deploy: 3, Running: true, Domains: []string{"shop.example.com"}}

	old := report.Report{Server: "prod", Version: "v1.0.0-beta.48", EverySeconds: 60, Apps: []report.App{shop}, Problems: []string{"the disk is 93% full"}}
	if err := cloud.Receive(token, old); err != nil {
		t.Fatal(err)
	}
	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, _, _ := w.Last("prod")
	if len(got.Apps) != 0 || len(got.Problems) != 0 || len(got.Needs) != 1 || got.Needs[0].Command != "moin update" || got.Version != old.Version || got.EverySeconds != 60 {
		t.Errorf("kept from an old report: %+v", got)
	}
	view, _ := cloud.View(space.ID)
	if len(view.Servers) != 1 || view.Servers[0].Silent || len(view.Servers[0].Apps) != 0 {
		t.Errorf("view = %+v", view)
	}

	w.mu.Lock()
	w.state.Servers["prod"].Received = time.Now().Add(-time.Hour)
	w.mu.Unlock()
	current := old
	current.Version = oldestReport
	if err := cloud.Receive(token, current); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err := database.QueryRow(`SELECT coalesce(sum(n), 0) FROM counts WHERE name = ?`, Deploys).Scan(&n); err != nil || n != 0 {
		t.Errorf("the first full report counted %d deploys, %v", n, err)
	}
}

func TestTrialOver(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, _ := store.SignIn("ada@example.com")
	if err := store.StartTrial(space.ID, time.Now().Add(-26*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	cloud.mailTrials(t.Context())
	cloud.mailTrials(t.Context())
	if len(*mails) != 1 || !strings.Contains((*mails)[0].Subject, "ends in 5 days") || !strings.Contains((*mails)[0].Text, build.Name+" cloud billing") || strings.Contains((*mails)[0].Text, "/cloud") {
		t.Fatalf("mails = %+v", *mails)
	}
	if _, err := database.Exec(`UPDATE subscriptions SET trial_ends = ?`, time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	cloud.mailTrials(t.Context())
	cloud.mailTrials(t.Context())
	if len(*mails) != 2 || !strings.Contains((*mails)[1].Subject, "Alerts are off") || !strings.Contains((*mails)[1].Text, build.Name+" cloud billing") || strings.Contains((*mails)[1].Text, "/cloud") {
		t.Fatalf("mails = %+v", *mails)
	}
	send := cloud.mail(space.ID, "ada@example.com")
	if err := send(t.Context(), alert.Destination{Kind: mailKind}, alert.Message{Title: "prod stopped reporting"}); err != nil {
		t.Fatal(err)
	}
	if len(*mails) != 2 {
		t.Errorf("an alert went out after the trial: %+v", (*mails)[2])
	}
}

func TestPrivateWebhookRefused(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{})
	space, _ := store.SignIn("ada@example.com")
	if err := store.StartTrial(space.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	called := false
	inside := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer inside.Close()
	send := cloud.reported(space.ID)
	for _, address := range []string{inside.URL + "/hook", "https://10.0.0.5/hook", "https://[::1]/hook", "http://example.com/hook"} {
		for _, kind := range []string{"webhook", "slack", "discord"} {
			if err := send(t.Context(), alert.Destination{Kind: kind, URL: address}, alert.Message{Title: "prod stopped reporting"}); err == nil {
				t.Errorf("%s to %s went out", kind, address)
			}
		}
	}
	if called {
		t.Error("a webhook at a private address was called")
	}
}

func TestTailnetWebhookLeftOut(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{})
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")
	alerts := []report.Alert{
		{Kind: "webhook", URL: "http://100.101.102.103/hook"},
		{Kind: "webhook", URL: "https://100.101.102.103/hook"},
		{Kind: "slack", URL: "https://hooks.example.com/services/x"},
	}
	if err := cloud.Receive(token, report.Report{Server: "prod", EverySeconds: 60, Alerts: alerts}); err != nil {
		t.Fatal(err)
	}
	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	last, _, ok := w.Last("prod")
	if !ok || len(last.Alerts) != 1 || last.Alerts[0].URL != "https://hooks.example.com/services/x" {
		t.Errorf("in-memory alerts = %+v, ok=%v", last.Alerts, ok)
	}
	cloud.save()
	var saved string
	if err := database.QueryRow(`SELECT report FROM reports WHERE workspace_id = ? AND server = 'prod'`, space.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(saved, "100.101.102.103") || strings.Contains(saved, "hooks.example.com") {
		t.Errorf("saved report holds alert channels: %s", saved)
	}
}

func TestWorkspaceServerAndDomainCaps(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}

	for i := range maxWorkspaceServers {
		if _, err := store.ConnectServer(space.ID, fmt.Sprintf("srv-%03d", i)); err != nil {
			t.Fatalf("connect server %d: %v", i, err)
		}
	}
	if _, err := store.ConnectServer(space.ID, "srv-000"); err != nil {
		t.Fatalf("reconnecting existing server at cap failed: %v", err)
	}
	if _, err := store.ConnectServer(space.ID, "srv-overflow"); !errors.Is(err, ErrTooManyServers) {
		t.Fatalf("connecting server past cap: err = %v, want ErrTooManyServers", err)
	}

	names := make([]string, maxWorkspaceServers+1)
	for i := range names {
		names[i] = fmt.Sprintf("srv-%03d", i)
	}
	w, err := NewWorkspaceCloud(names, nil, database, space.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxWorkspaceServers {
		name := names[i]
		if err := w.Receive(name, report.Report{Server: name, Version: "v1.0.0", EverySeconds: 60}); err != nil {
			t.Fatalf("receive server %d: %v", i, err)
		}
	}
	overflow := names[maxWorkspaceServers]
	if err := w.Receive(overflow, report.Report{Server: overflow, Version: "v1.0.0", EverySeconds: 60}); !errors.Is(err, ErrBadReport) {
		t.Fatalf("receive server past cap: err = %v, want ErrBadReport", err)
	}

	apps := make([]report.App, 12)
	for i := range apps {
		domains := make([]string, maxDomains)
		for j := range domains {
			domains[j] = fmt.Sprintf("d-%02d-%02d.example.com", i, j)
		}
		apps[i] = report.App{Name: fmt.Sprintf("app-%02d", i), Deploy: 1, Running: true, Domains: domains}
	}
	if err := w.Receive("srv-000", report.Report{Server: "srv-000", Version: "v1.0.0", EverySeconds: 60, Apps: apps}); err != nil {
		t.Fatalf("receive many domains: %v", err)
	}
	targets, _ := w.domainTargets()
	if len(targets) != maxWorkspaceDomains {
		t.Fatalf("domainTargets = %d, want %d", len(targets), maxWorkspaceDomains)
	}
}

func TestCloudStartVisitNonOverlapping(t *testing.T) {
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	var visits atomic.Int32
	slow := tlsServer(t, func(w http.ResponseWriter, _ *http.Request) {
		visits.Add(1)
		started <- struct{}{}
		<-release
		w.WriteHeader(http.StatusOK)
	})
	roots := x509.NewCertPool()
	roots.AddCert(slow.Certificate())

	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{})
	cloud.visitor = testVisitor(roots)

	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectServer(space.ID, "prod"); err != nil {
		t.Fatal(err)
	}
	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	w.state.Servers["prod"] = &server{Report: report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60}, Received: time.Now()}
	w.state.Domains[host(slow)] = &domain{Server: "prod", App: "shop"}
	w.mu.Unlock()

	ctx := t.Context()
	if !cloud.startVisit(ctx) {
		t.Fatal("first startVisit returned false")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first visit did not start")
	}
	if cloud.startVisit(ctx) {
		t.Fatal("second overlapping startVisit returned true while first was still running")
	}

	cloud.tick(ctx)
	cloud.save()

	close(release)
	cloud.visitWait.Wait()

	if visits.Load() != 1 {
		t.Fatalf("visits = %d, want 1", visits.Load())
	}
	if !cloud.startVisit(ctx) {
		t.Fatal("startVisit after completion returned false")
	}
	cloud.visitWait.Wait()
	if visits.Load() != 2 {
		t.Fatalf("visits after second pass = %d, want 2", visits.Load())
	}
}

type stubMailer struct {
	send func(context.Context, Mail) error
}

func (s stubMailer) Send(ctx context.Context, m Mail) error {
	return s.send(ctx, m)
}

func TestBouncedAlertsAndTrialMailsStopRetrying(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	var sendErr error
	var calls atomic.Int32
	mailer := stubMailer{send: func(_ context.Context, _ Mail) error {
		calls.Add(1)
		return sendErr
	}}
	cloud := NewCloud(store, NewCounts(database), mailer)
	space, err := store.SignIn("bounced@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectServer(space.ID, "prod"); err != nil {
		t.Fatal(err)
	}
	if err := store.StartTrial(space.ID, time.Now().Add(-26*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}

	sendErr = errors.New("temporary 503")
	w.state.Unsent = append(w.state.Unsent, unsent{To: alert.Destination{Kind: mailKind}, Message: alert.Message{Event: "down", Title: "shop.example.com is down"}})
	w.Tick(t.Context())
	if len(w.state.Unsent) != 1 {
		t.Fatalf("transient error dropped alert: unsent=%d", len(w.state.Unsent))
	}
	cloud.mailTrials(t.Context())
	if calls.Load() != 2 {
		t.Fatalf("calls after transient failures = %d, want 2", calls.Load())
	}

	sendErr = fmt.Errorf("recipient rejected: %w", ErrBounced)
	w.Tick(t.Context())
	w.Tick(t.Context())
	if len(w.state.Unsent) != 0 {
		t.Fatalf("bounced alert stayed queued: %+v", w.state.Unsent)
	}
	cloud.mailTrials(t.Context())
	cloud.mailTrials(t.Context())
	if calls.Load() != 4 {
		t.Fatalf("bounced alert or trial mail retried: calls = %d, want 4", calls.Load())
	}
}

func TestAlertsOnReturnsDBErrorAndRetries(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectServer(space.ID, "prod"); err != nil {
		t.Fatal(err)
	}
	if err := store.StartTrial(space.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.state.Unsent = append(w.state.Unsent, unsent{To: alert.Destination{Kind: mailKind}, Message: alert.Message{Event: "down", Title: "prod stopped reporting"}})

	database.Close()

	if err := cloud.reported(space.ID)(t.Context(), alert.Destination{Kind: "slack", URL: "https://hooks.example.com/x"}, alert.Message{Title: "down"}); err == nil {
		t.Fatal("reported succeeded on closed DB, want error")
	}
	w.Tick(t.Context())
	if len(*mails) != 0 {
		t.Fatalf("mails sent on DB error = %+v, want 0", *mails)
	}
	if len(w.state.Unsent) != 1 {
		t.Fatalf("DB error dropped unsent alert: unsent=%d, want 1", len(w.state.Unsent))
	}
}

func TestCloudShutdownDrainsFinalAlertsBeforeSave(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.ConnectServer(space.ID, "prod")
	if err != nil {
		t.Fatal(err)
	}
	if err := cloud.Receive(token, report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60}); err != nil {
		t.Fatal(err)
	}
	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	w.state.Unsent = append(w.state.Unsent, unsent{To: alert.Destination{Kind: mailKind}, Message: alert.Message{Event: "silent", Title: "prod stopped reporting", Text: "No report."}})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		cloud.Run(ctx)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not exit on cancel")
	}
	if len(*mails) != 1 || (*mails)[0].Subject != "prod stopped reporting" {
		t.Fatalf("shutdown did not drain queued alert: mails = %+v", *mails)
	}
	var count int
	if err := database.QueryRow(`SELECT count(*) FROM reports WHERE workspace_id = ?`, space.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("shutdown did not save state: count=%d err=%v", count, err)
	}
}
