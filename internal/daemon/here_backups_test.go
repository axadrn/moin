package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/protocol"
)

// A restore names a copy by its ID or by a time; anything else is an
// error that says what it may be.
func TestCopyFor(t *testing.T) {
	b := newBackups(newApps(t.TempDir()))
	database := protocol.Database{Path: "/data/app.db"}
	if id, err := b.copyFor(context.Background(), "shop", database, "20261127T140000Z-482913"); err != nil || id != "20261127T140000Z-482913" {
		t.Fatalf("a copy ID: %q, %v", id, err)
	}
	for _, wrong := range []string{"yesterday", "../x", "v3"} {
		if _, err := b.copyFor(context.Background(), "shop", database, wrong); err == nil || !strings.Contains(err.Error(), "2026-11-27T14:07") {
			t.Errorf("%q: %v", wrong, err)
		}
	}
}

// An alert destination is kept only when a test alert reached it, listed
// without its secret, and removed by its number.
func TestAlertsHere(t *testing.T) {
	useConfig(t, "name: prod\n")
	hook := &webhook{}
	server := httptest.NewServer(hook)
	defer server.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	if err := AddAlertHere(context.Background(), alert.Destination{Kind: "webhook", URL: closed.URL}); err == nil {
		t.Fatal("kept a destination nothing reaches")
	}
	if err := AddAlertHere(context.Background(), alert.Destination{Kind: "webhook", URL: server.URL + "/secret-path"}); err != nil {
		t.Fatal(err)
	}
	if got := hook.titles(); got != "a test alert from prod" {
		t.Fatalf("test alert = %q", got)
	}
	names, err := AlertsHere()
	if err != nil || len(names) != 1 || strings.Contains(names[0], "secret-path") || !strings.HasPrefix(names[0], "webhook ") {
		t.Fatalf("names = %q, %v", names, err)
	}
	if err := SendTestAlertHere(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := RemoveAlertHere(2); err == nil {
		t.Fatal("removed an alert that is not there")
	}
	if err := RemoveAlertHere(1); err != nil {
		t.Fatal(err)
	}
	if names, _ := AlertsHere(); len(names) != 0 {
		t.Fatalf("names after rm = %q", names)
	}
}

// fakeWatcher is a watcher on this machine that takes the reports
// carrying one of tokens and answers 401 to the rest.
func fakeWatcher(t *testing.T, tokens ...string) string {
	watcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, token := range tokens {
			if r.URL.Path == "/report" && r.Header.Get("Authorization") == "Bearer "+token {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		http.Error(w, "unknown token", http.StatusUnauthorized)
	}))
	t.Cleanup(watcher.Close)
	return watcher.URL
}

// A watcher is added only when it took a first report, once per address,
// with its newest token, and removed by its address.
func TestWatchersHere(t *testing.T) {
	useConfig(t, "name: prod\n")
	dir := t.TempDir()
	address := fakeWatcher(t, "old", "new")
	for _, wrong := range []Watcher{{URL: "watcher.example.com", Token: "t"}, {URL: address}, {URL: address, Token: "wrong"}, {URL: "http://203.0.113.7:8080", Token: "old"}} {
		if err := ConnectWatcherHere(context.Background(), dir, wrong); err == nil {
			t.Errorf("took %+v", wrong)
		}
	}
	if addresses, _ := WatchersHere(); len(addresses) != 0 {
		t.Fatalf("saved a watcher that took no report: %q", addresses)
	}
	for _, token := range []string{"old", "new"} {
		if err := ConnectWatcherHere(context.Background(), dir, Watcher{URL: address, Token: token}); err != nil {
			t.Fatal(err)
		}
	}
	config, _ := LoadConfig()
	if len(config.Watchers) != 1 || config.Watchers[0].Token != "new" {
		t.Fatalf("watchers = %+v", config.Watchers)
	}
	if err := DisconnectWatcherHere("https://other.example.com"); err == nil {
		t.Fatal("removed a watcher that is not there")
	}
	if err := DisconnectWatcherHere(address); err != nil {
		t.Fatal(err)
	}
	if addresses, _ := WatchersHere(); len(addresses) != 0 {
		t.Fatalf("addresses = %q", addresses)
	}
}

// A server keeps the name of its first setup: its backups live under it.
func TestNameServer(t *testing.T) {
	useConfig(t, "")
	if err := nameServer("user@host"); err == nil {
		t.Fatal("took a name with @")
	}
	if err := nameServer("prod"); err != nil {
		t.Fatal(err)
	}
	if err := nameServer("other"); err != nil {
		t.Fatal(err)
	}
	if config, _ := LoadConfig(); config.Name != "prod" {
		t.Fatalf("name = %q", config.Name)
	}
}

// moin backups learns where the copies go: a server without a bucket whose
// watcher takes copies has them there. A watcher you run yourself,
// which answers 404, and one that is away take none.
func TestCheckBucketWithoutABucket(t *testing.T) {
	taking := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer taking.Close()
	own := httptest.NewServer(http.NotFoundHandler())
	defer own.Close()
	away := httptest.NewServer(http.NotFoundHandler())
	away.Close()
	useConfig(t, "name: prod\nwatchers:\n  - url: "+taking.URL+"\n    token: t\n  - url: "+own.URL+"\n    token: t\n  - url: "+away.URL+"\n    token: t\n")
	check, err := CheckBucketHere(t.Context(), t.TempDir())
	if err != nil || check.Bucket != nil || len(check.CopiesTo) != 1 || check.CopiesTo[0] != taking.URL {
		t.Fatalf("check = %+v, %v", check, err)
	}
}

// The last check of a server is the oldest newest good check of its
// databases with copies, and none while one failed or has none.
func TestLastChecked(t *testing.T) {
	early, late := time.Now().Add(-2*time.Hour), time.Now()
	good := func(at *time.Time) protocol.DatabaseBackup {
		return protocol.DatabaseBackup{CopiedAt: &late, CheckedAt: at}
	}
	if got := lastChecked(map[string][]protocol.DatabaseBackup{"shop": {good(&late), good(&early)}, "blog": {{}}}); got == nil || !got.Equal(early) {
		t.Fatalf("both checked: %v", got)
	}
	failed := good(&late)
	failed.CheckError = "did not restore"
	for _, statuses := range []map[string][]protocol.DatabaseBackup{nil, {"shop": {good(&late), failed}}, {"shop": {good(nil)}}} {
		if got := lastChecked(statuses); got != nil {
			t.Errorf("%v: %v", statuses, got)
		}
	}
}
