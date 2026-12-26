package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/alert"
)

func TestAlertsOnServer(t *testing.T) {
	useConfig(t, "name: prod\n")
	hook := &webhook{}
	server := httptest.NewServer(hook)
	defer server.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()

	if err := AddAlertOnServer(context.Background(), alert.Destination{Kind: "webhook", URL: closed.URL}); err == nil {
		t.Fatal("kept a destination nothing reaches")
	}
	if err := AddAlertOnServer(context.Background(), alert.Destination{Kind: "webhook", URL: server.URL + "/secret-path"}); err != nil {
		t.Fatal(err)
	}
	if got := hook.titles(); got != "a test alert from prod" {
		t.Fatalf("test alert = %q", got)
	}
	names, err := AlertsOnServer()
	if err != nil || len(names) != 1 || strings.Contains(names[0], "secret-path") || !strings.HasPrefix(names[0], "webhook ") {
		t.Fatalf("names = %q, %v", names, err)
	}
	if err := RemoveAlertOnServer(2); err == nil {
		t.Fatal("removed an alert that is not there")
	}
	if err := RemoveAlertOnServer(1); err != nil {
		t.Fatal(err)
	}
	if names, _ := AlertsOnServer(); len(names) != 0 {
		t.Fatalf("names after rm = %q", names)
	}
}

func TestBackupOnServerValidatesNames(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := a.change("shop", func(state *App) error {
		state.Current = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := BackupsOnServer(context.Background(), dir, "shop", "../other"); err == nil {
		t.Error("BackupsOnServer accepted invalid --from")
	}
	if _, err := RestoreOnServer(context.Background(), dir, Restore{App: "shop", From: "../other", To: "20261223T120000Z-123456"}, &strings.Builder{}); err == nil {
		t.Error("RestoreOnServer accepted invalid --from")
	}
	if err := SendBackupOnServer(context.Background(), dir, KeyBackup{App: "../etc", Database: "app.db"}, &strings.Builder{}); err == nil {
		t.Error("SendBackupOnServer accepted invalid app name")
	}
	if err := SendBackupOnServer(context.Background(), dir, KeyBackup{App: "missing", Database: "app.db"}, &strings.Builder{}); err == nil {
		t.Error("SendBackupOnServer accepted missing app")
	}
}

func TestSetBucketOnServerStoresExactSettings(t *testing.T) {
	useConfig(t, "name: prod\n")
	store := &lockBucket{locked: true}
	server := httptest.NewServer(store)
	defer server.Close()

	initial := Bucket{
		Bucket:    "my-backups",
		Endpoint:  server.URL,
		Region:    "eu-central-1",
		Path:      "prod",
		AccessKey: "old-ak",
		SecretKey: "old-sk",
	}
	if _, err := SetBucketOnServer(context.Background(), initial); err != nil {
		t.Fatalf("initial SetBucketOnServer: %v", err)
	}

	cleared, err := SetBucketOnServer(context.Background(), Bucket{
		Bucket:    "my-backups",
		Endpoint:  server.URL,
		AccessKey: "new-ak",
		SecretKey: "new-sk",
	})
	if err != nil {
		t.Fatalf("cleared SetBucketOnServer: %v", err)
	}
	if cleared.Endpoint != server.URL || cleared.Region != "" || cleared.Path != "" {
		t.Fatalf("cleared bucket kept old region/path: %+v", cleared)
	}
	if cleared.AccessKey != "new-ak" {
		t.Fatalf("cleared AccessKey = %q, want new-ak", cleared.AccessKey)
	}

	stored, err := readConfig()
	if err != nil || stored.Bucket == nil {
		t.Fatalf("readConfig: %v, %+v", err, stored.Bucket)
	}
	if stored.Bucket.Endpoint != server.URL || stored.Bucket.Region != "" || stored.Bucket.Path != "" || stored.Bucket.SecretKey != "new-sk" {
		t.Fatalf("stored bucket = %+v", stored.Bucket)
	}
}
