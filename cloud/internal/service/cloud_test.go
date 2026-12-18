package service

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/internal/alert"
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
	cloud := NewCloud(store, NewCounts(database), mails, "https://cloud.example.com/")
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
	if len(*mails) != 1 || (*mails)[0].To != "ada@example.com" || (*mails)[0].Subject != "prod stopped reporting" || !strings.HasSuffix((*mails)[0].Text, "https://cloud.example.com/cloud") {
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
	cloud := NewCloud(store, counts, &outbox{}, "https://cloud.example.com")
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")
	shop := report.App{Name: "shop", Release: 3, Running: true, Domains: []string{"shop.example.com"}}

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
	if n, err := counts.Sum(Deploys, time.Now().Add(-24*time.Hour), time.Now()); err != nil || n != 0 {
		t.Errorf("the first full report counted %d deploys, %v", n, err)
	}
}

func TestTrialOver(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	mails := &outbox{}
	cloud := NewCloud(store, NewCounts(database), mails, "https://cloud.example.com")
	space, _ := store.SignIn("ada@example.com")
	if err := store.StartTrial(space.ID, time.Now().Add(-26*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	cloud.mailTrials(t.Context())
	cloud.mailTrials(t.Context())
	if len(*mails) != 1 || !strings.Contains((*mails)[0].Subject, "ends in 5 days") {
		t.Fatalf("mails = %+v", *mails)
	}
	if _, err := database.Exec(`UPDATE subscriptions SET trial_ends = ?`, time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	cloud.mailTrials(t.Context())
	cloud.mailTrials(t.Context())
	if len(*mails) != 2 || !strings.Contains((*mails)[1].Subject, "Alerts are off") {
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

func TestStateSavedWithoutSecrets(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{}, "https://cloud.example.com")
	space, _ := store.SignIn("ada@example.com")
	token, _ := store.ConnectServer(space.ID, "prod")
	chat := report.Alert{Kind: "telegram", Token: "123:secret-bot-token", ChatID: "42"}
	if err := cloud.Receive(token, report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60, Alerts: []report.Alert{chat}}); err != nil {
		t.Fatal(err)
	}
	cloud.save()
	var saved string
	if err := database.QueryRow(`SELECT report FROM reports WHERE workspace_id = ? AND server = 'prod'`, space.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{`"alerts"`, "secret-bot-token", "telegram"} {
		if strings.Contains(saved, secret) {
			t.Fatalf("saved report contains %s: %s", secret, saved)
		}
	}

	again := NewCloud(store, NewCounts(database), &outbox{}, "https://cloud.example.com")
	if view, err := again.View(space.ID); err != nil || len(view.Servers) != 1 || view.Servers[0].Name != "prod" || view.Servers[0].Version != "v1.0.0" {
		t.Errorf("view = %+v, %v", view, err)
	}
}

func TestPrivateWebhookRefused(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{}, "https://cloud.example.com")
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
	cloud := NewCloud(store, NewCounts(database), &outbox{}, "https://cloud.example.com")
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
