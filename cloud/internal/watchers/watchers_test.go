package watchers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/counts"
	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/cloud/internal/mailer"
	"github.com/axadrn/moin/cloud/internal/workspace"
	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/internal/watcher"
)

type outbox []mailer.Message

func (o *outbox) Send(_ context.Context, m mailer.Message) error {
	*o = append(*o, m)
	return nil
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := watcher.MakeTables(database); err != nil {
		database.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func TestReceiveAndMail(t *testing.T) {
	database := testDB(t)
	store := workspace.NewStore(database)
	mails := &outbox{}
	ws := New(store, counts.New(database), mails, "https://cloud.example.com/")
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")

	if err := ws.Receive("wrong", report.Report{Server: "prod"}); !errors.Is(err, ErrUnknownToken) {
		t.Errorf("a wrong token: %v", err)
	}
	if err := ws.Receive(token, report.Report{Server: "a b"}); err == nil {
		t.Error("took a report with an odd name")
	}
	if err := ws.Receive(token, report.Report{Server: "prod", EverySeconds: 60}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.Workspace(space.ID); got.TrialEnds.IsZero() {
		t.Error("the first report did not start the trial")
	}

	send := ws.mail(space.ID, "ada@example.com")
	if err := send(t.Context(), alert.Destination{Kind: mailKind}, alert.Message{Title: "prod stopped reporting", Text: "No report since 10:00."}); err != nil {
		t.Fatal(err)
	}
	if len(*mails) != 1 || (*mails)[0].To != "ada@example.com" || (*mails)[0].Subject != "prod stopped reporting" || !strings.HasSuffix((*mails)[0].Text, "https://cloud.example.com/cloud") {
		t.Errorf("mails = %+v", *mails)
	}
	view, _ := ws.View(space.ID)
	if len(view.Servers) != 1 || view.Servers[0].Name != "prod" {
		t.Errorf("view = %+v", view)
	}
}

// A server reports with a new name after `moin servers rename`: moin
// cloud knows it by its token, and its row, its copies and its watcher
// follow. A name another server of the workspace has is refused.
func TestReceiveRenamed(t *testing.T) {
	database := testDB(t)
	store := workspace.NewStore(database)
	ws := New(store, counts.New(database), &outbox{}, "https://cloud.example.com/")
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")
	if _, err := store.ConnectServer(space.ID, "web-1"); err != nil {
		t.Fatal(err)
	}
	if err := ws.Receive(token, report.Report{Server: "prod", EverySeconds: 60}); err != nil {
		t.Fatal(err)
	}
	copy, err := store.NewCopy(workspace.Copy{WorkspaceID: space.ID, Server: "prod", App: "shop", Database: "main", MadeAt: time.Now(), Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CopyDone(copy.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := ws.Receive(token, report.Report{Server: "web-1", EverySeconds: 60}); err == nil || !strings.Contains(err.Error(), "another server of this workspace is called web-1") {
		t.Errorf("took the name of another server: %v", err)
	}
	if err := ws.Receive(token, report.Report{Server: "shop-1", EverySeconds: 60}); err != nil {
		t.Fatal(err)
	}
	if names, _ := store.ServerNames(space.ID); !slices.Equal(names, []string{"shop-1", "web-1"}) {
		t.Errorf("servers = %v", names)
	}
	if copies, _ := store.Copies(space.ID, "shop-1", ""); len(copies) != 1 {
		t.Errorf("copies of shop-1 = %+v", copies)
	}
	view, _ := ws.View(space.ID)
	if len(view.Servers) != 2 || view.Servers[0].Name != "shop-1" || view.Servers[0].Reported == "" {
		t.Errorf("view = %+v", view.Servers)
	}
}

// After the trial, unpaid, reports count but alerts are dropped; the
// trial mails go out once each.
func TestTrialOver(t *testing.T) {
	database := testDB(t)
	store := workspace.NewStore(database)
	mails := &outbox{}
	ws := New(store, counts.New(database), mails, "https://cloud.example.com")
	space, _ := store.SignIn("ada@example.com")
	if err := store.StartTrial(space.ID, time.Now().Add(-26*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	ws.mailTrials(t.Context())
	ws.mailTrials(t.Context())
	if len(*mails) != 1 || !strings.Contains((*mails)[0].Subject, "ends in 5 days") {
		t.Fatalf("mails = %+v", *mails)
	}
	if _, err := database.Exec(`UPDATE subscriptions SET trial_ends = ?`, time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	ws.mailTrials(t.Context())
	ws.mailTrials(t.Context())
	if len(*mails) != 2 || !strings.Contains((*mails)[1].Subject, "Alerts are off") {
		t.Fatalf("mails = %+v", *mails)
	}
	send := ws.mail(space.ID, "ada@example.com")
	if err := send(t.Context(), alert.Destination{Kind: mailKind}, alert.Message{Title: "prod stopped reporting"}); err != nil {
		t.Fatal(err)
	}
	if len(*mails) != 2 {
		t.Errorf("an alert went out after the trial: %+v", (*mails)[2])
	}
}

// Each watcher saves its reports, domains and outages in the database
// without alert channels, and loads them back on restart.
func TestStateSavedWithoutSecrets(t *testing.T) {
	database := testDB(t)
	store := workspace.NewStore(database)
	ws := New(store, counts.New(database), &outbox{}, "https://cloud.example.com")
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")
	chat := report.Alert{Kind: "telegram", Token: "123:secret-bot-token", ChatID: "42"}
	if err := ws.Receive(token, report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60, Alerts: []report.Alert{chat}}); err != nil {
		t.Fatal(err)
	}
	ws.save()
	var saved string
	if err := database.QueryRow(`SELECT report FROM reports WHERE workspace_id = ? AND server = 'prod'`, space.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{`"alerts"`, "secret-bot-token", "telegram"} {
		if strings.Contains(saved, secret) {
			t.Fatalf("saved report contains %s: %s", secret, saved)
		}
	}

	// After a restart the watcher knows its server.
	again := New(store, counts.New(database), &outbox{}, "https://cloud.example.com")
	if view, err := again.View(space.ID); err != nil || len(view.Servers) != 1 || view.Servers[0].Name != "prod" || view.Servers[0].Version != "v1.0.0" {
		t.Errorf("view = %+v, %v", view, err)
	}
}

// An alert of a report goes to public https addresses only: a webhook at
// a private address is refused before anything is sent, and so is http.
func TestPrivateWebhookRefused(t *testing.T) {
	database := testDB(t)
	store := workspace.NewStore(database)
	ws := New(store, counts.New(database), &outbox{}, "https://cloud.example.com")
	space, _ := store.SignIn("ada@example.com")
	if err := store.StartTrial(space.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	called := false
	inside := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer inside.Close()
	send := ws.reported(space.ID)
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

// together is a mailer where every mail waits for the other one: two
// mails go out only when both are sent at the same time.
type together struct {
	arrived sync.WaitGroup
}

func (m *together) Send(ctx context.Context, _ mailer.Message) error {
	m.arrived.Done()
	both := make(chan struct{})
	go func() { m.arrived.Wait(); close(both) }()
	select {
	case <-both:
		return nil
	case <-time.After(5 * time.Second):
		return errors.New("the other mail never started")
	}
}

// Every workspace is ticked at the same time: one whose alerts go out
// slowly does not hold up the alerts of the others.
func TestTickAtOnce(t *testing.T) {
	database := testDB(t)
	store := workspace.NewStore(database)
	mails := &together{}
	mails.arrived.Add(2)
	ws := New(store, counts.New(database), mails, "https://cloud.example.com")
	now := time.Now().Unix()
	for _, mail := range []string{"ada@example.com", "grace@example.com"} {
		space, _ := store.SignIn(mail)
		if _, err := store.ConnectServer(space.ID, "prod"); err != nil {
			t.Fatal(err)
		}
		if err := store.StartTrial(space.ID, time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(`INSERT INTO reports (workspace_id, server, report, received, silent)
			VALUES (?, 'prod', '{"server":"prod","every_seconds":60,"apps":[{"name":"shop","running":true,"domains":["shop.example.com"]}]}', ?, 0)`,
			space.ID, now); err != nil {
			t.Fatal(err)
		}
		if _, err := database.Exec(`INSERT INTO domains (workspace_id, domain, server, app, down, against, turning, since, reason, alerted, visited)
			VALUES (?, 'shop.example.com', 'prod', 'shop', 1, 0, ?, ?, 'connection refused', 0, ?)`,
			space.ID, now, now, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := ws.Load(); err != nil {
		t.Fatal(err)
	}
	ws.tick(t.Context())
	ws.save()
	var alerted int
	if err := database.QueryRow(`SELECT count(*) FROM domains WHERE alerted = 1`).Scan(&alerted); err != nil || alerted != 2 {
		t.Errorf("alerted domains = %d, %v", alerted, err)
	}
}

// A destination moin cloud never sends to is left out when the report
// comes in: a webhook for a watcher on the tailnet, valid for
// `moin alerts add`. So no alert to it is kept and tried again every few
// seconds, in the way of the ones that can go out.
func TestTailnetWebhookLeftOut(t *testing.T) {
	database := testDB(t)
	store := workspace.NewStore(database)
	ws := New(store, counts.New(database), &outbox{}, "https://cloud.example.com")
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")
	alerts := []report.Alert{
		{Kind: "webhook", URL: "http://100.101.102.103/hook"},
		{Kind: "webhook", URL: "https://100.101.102.103/hook"},
		{Kind: "slack", URL: "https://hooks.example.com/services/x"},
	}
	if err := ws.Receive(token, report.Report{Server: "prod", EverySeconds: 60, Alerts: alerts}); err != nil {
		t.Fatal(err)
	}
	w, err := ws.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	last, _, ok := w.Last("prod")
	if !ok || len(last.Alerts) != 1 || last.Alerts[0].URL != "https://hooks.example.com/services/x" {
		t.Errorf("in-memory alerts = %+v, ok=%v", last.Alerts, ok)
	}
	ws.save()
	var saved string
	if err := database.QueryRow(`SELECT report FROM reports WHERE workspace_id = ? AND server = 'prod'`, space.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(saved, "100.101.102.103") || strings.Contains(saved, "hooks.example.com") {
		t.Errorf("saved report holds alert channels: %s", saved)
	}
}

// moin cloud marks a server that runs an older moin than the newest
// release, which it knows from its own changelog.
func TestOutdated(t *testing.T) {
	database := testDB(t)
	store := workspace.NewStore(database)
	ws := New(store, counts.New(database), &outbox{}, "https://cloud.example.com")
	ws.Latest = "v1.2.0"
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")
	if err := ws.Receive(token, report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60}); err != nil {
		t.Fatal(err)
	}
	view, _ := ws.View(space.ID)
	if len(view.Servers) != 1 || !view.Servers[0].Outdated || view.Servers[0].Latest != "v1.2.0" {
		t.Errorf("view = %+v, want prod outdated", view)
	}
}
