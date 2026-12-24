package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/alert"
)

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

func TestBackupHereValidatesNames(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := a.change("shop", func(state *App) error {
		state.Current = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupsHere(context.Background(), dir, "shop", "../other"); err == nil {
		t.Error("BackupsHere accepted invalid --from")
	}
	if _, err := RestoreHere(context.Background(), dir, Restore{App: "shop", From: "../other", To: "20261223T120000Z-123456"}, &strings.Builder{}); err == nil {
		t.Error("RestoreHere accepted invalid --from")
	}
	if err := SendBackupHere(context.Background(), dir, KeyBackup{App: "../etc", Database: "app.db"}, &strings.Builder{}); err == nil {
		t.Error("SendBackupHere accepted invalid app name")
	}
	if err := SendBackupHere(context.Background(), dir, KeyBackup{App: "missing", Database: "app.db"}, &strings.Builder{}); err == nil {
		t.Error("SendBackupHere accepted missing app")
	}
}
