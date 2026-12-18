package daemon

import (
	"database/sql"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/alert"
)

func oldLayout(t *testing.T, a *apps, app string) string {
	t.Helper()
	old := a.oldDeploysDir(app)
	for _, number := range []int{1, 2} {
		folder := filepath.Join(old, strconv.Itoa(number))
		n := strconv.Itoa(number)
		files := map[string]string{
			"release.json": `{"kind":"build","deploy":{"number":` + n + `,"at":"2026-12-01T10:00:00Z","status":"ok","commit":"c` + n + `"},"detected":{"service":"web"}}`,
			"compose.json": `{"services": {"web": {"image": "shop-web:` + n + `", "volumes": [{"type": "bind", "source": "` + folder + `/src/nginx.conf"}]}}}`,
			"base.json":    `{"services": {"web": {"build": {"context": "` + folder + `/src"}}}}`,
		}
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, body := range files {
			if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writeState(a.appFile(app), App{Current: 2, Stopped: true}); err != nil {
		t.Fatal(err)
	}
	return old
}

func keepsBothDeploys(t *testing.T, dir string, a *apps, old string) {
	t.Helper()
	if exists(old) {
		t.Errorf("%s is still there", old)
	}
	history, err := DeploysHere(dir, "shop")
	if err != nil || len(history) != 2 || history[1].Commit != "c1" || !history[0].Live {
		t.Fatalf("history = %+v, %v, want v2 live and v1 with its commit", history, err)
	}
	choices, err := RollbackDeploysHere(dir, "shop")
	if err != nil || len(choices) != 2 || choices[1].Number != 1 || !choices[1].Before {
		t.Fatalf("rollback choices = %+v, %v, want v1 as the one before", choices, err)
	}
	for _, name := range []string{"compose.json", "base.json"} {
		body, _ := os.ReadFile(filepath.Join(a.deployDir("shop", 1), name))
		if strings.Contains(string(body), old) || !strings.Contains(string(body), a.deployDir("shop", 1)+"/src") {
			t.Errorf("%s still points at the old folder: %s", name, body)
		}
	}
}

func TestUpgradeKeepsTheDeploysOfTheOldFolder(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	old := oldLayout(t, a, "shop")
	for range 2 {
		if err := UpgradeHere(t.Context(), dir, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	keepsBothDeploys(t, dir, a, old)
}

func TestUpgradeRunsAgainAfterItFailed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	dir := t.TempDir()
	a := newApps(dir)
	old := oldLayout(t, a, "shop")
	stuck := filepath.Join(old, "2")
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := UpgradeHere(t.Context(), dir, io.Discard); err == nil {
		t.Fatal("the upgrade worked in a read-only folder")
	}
	if !exists(old) || exists(a.deploysDir("shop")) {
		t.Fatal("the folder moved before its files were done")
	}
	if err := os.Chmod(stuck, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := UpgradeHere(t.Context(), dir, io.Discard); err != nil {
		t.Fatal(err)
	}
	keepsBothDeploys(t, dir, a, old)
}

func TestUpgradeStopsWhenBothFoldersAreThere(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	old := oldLayout(t, a, "shop")
	if err := os.MkdirAll(a.deployDir("shop", 1), 0o700); err != nil {
		t.Fatal(err)
	}
	err := UpgradeHere(t.Context(), dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "both") || !strings.Contains(err.Error(), "server update") {
		t.Fatalf("err = %v, want both folders named with the next step", err)
	}
	if !exists(old) {
		t.Error("the old folder is gone")
	}
}

func TestMountsFromTheOldFolder(t *testing.T) {
	old := "/var/lib/moin/apps/shop/releases"
	for sources, want := range map[string]bool{
		"/var/lib/moin/apps/shop/releases/2/src/nginx.conf\n/var/lib/moin/apps/shop/volumes/data\n": true,
		"/var/lib/moin/apps/shop/deploys/2/src/nginx.conf\n":                                        false,
		"/var/lib/moin/apps/shop/releases-old/x\n":                                                  false,
		"": false,
	} {
		if got := mountsFrom(sources, old); got != want {
			t.Errorf("mountsFrom(%q) = %v, want %v", sources, got, want)
		}
	}
}

func TestUpgradeMovesTheOpenProblems(t *testing.T) {
	dir := t.TempDir()
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, stateFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE alerts (key TEXT PRIMARY KEY, event TEXT, server TEXT, app TEXT, title TEXT, text TEXT, ok INTEGER)`); err != nil {
		old.Close()
		t.Fatal(err)
	}
	_, err = old.Exec(`INSERT INTO alerts (key, event, server, app, title, text, ok) VALUES (?, ?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?, ?)`,
		"certificate/example.com", "certificate", "server-1", "shop", "the certificate of example.com runs out", "t", 0,
		"cloud-copy/shop//data/app.db", "cloud-copy", "server-1", "shop", "shop: moin cloud took no copy of /data/app.db for a day", "err", 0)
	if err != nil {
		old.Close()
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := UpgradeHere(t.Context(), dir, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	w := newWatch(newApps(dir), nil)
	got, ok := w.open["certificate/example.com"]
	if !ok || got.Title != "the certificate of example.com runs out" || got.App != "shop" {
		t.Fatalf("open = %+v, want the certificate problem for shop", w.open)
	}
	cloudProblem, ok := w.open["cloud-backup/shop//data/app.db"]
	if !ok || cloudProblem.Event != "cloud-backup" || cloudProblem.App != "shop" {
		t.Fatalf("open = %+v, want renamed cloud-backup problem", w.open)
	}
	if _, oldKey := w.open["cloud-copy/shop//data/app.db"]; oldKey {
		t.Fatalf("old cloud-copy key is still open: %+v", w.open)
	}
	db, err := openState(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var left int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'alerts'`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("alerts table is still there")
	}
}

func TestUpgradeRenamesBackupData(t *testing.T) {
	journal(t)
	dir := t.TempDir()
	a := newApps(dir)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, stateFile)+"?_time_format=sqlite")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE problems (key TEXT PRIMARY KEY, event TEXT, server TEXT, app TEXT, title TEXT, text TEXT, ok INTEGER);
		CREATE TABLE backups (database TEXT PRIMARY KEY, last_copy DATETIME, copy_error TEXT, bucket_down INTEGER, failing_since DATETIME, checked_at DATETIME, check_error TEXT, checked_copy TEXT, cloud_tried DATETIME, cloud_error TEXT, cloud_failing_since DATETIME);
		CREATE TABLE checks (database TEXT, at DATETIME, copy TEXT, error TEXT);
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO problems (key, event, server, app, title, text, ok) VALUES (?, ?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?, ?)`,
		"cloud-copy/shop//data/app.db", "cloud-copy", "prod", "shop", "shop: moin cloud took no copy of /data/app.db for a day", "bucket full", 0,
		"disk", "disk", "prod", "", "the disk is 95% full", "full", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO backups (database, last_copy, copy_error, bucket_down, failing_since, checked_at, check_error, checked_copy, cloud_tried, cloud_error, cloud_failing_since) VALUES (?, ?, ?, 0, ?, ?, '', ?, ?, '', ?)`,
		"shop\x00/data/app.db", at, "disk full", time.Time{}, at, "20261201T100000Z-111111", time.Time{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO checks (database, at, copy, error) VALUES (?, ?, ?, '')`,
		"shop\x00/data/app.db", at, "20261201T100000Z-111111"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	deployFolder := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deployFolder, "deploy.json"),
		[]byte(`{"kind":"build","deploy":{"number":1,"at":"2026-12-01T10:00:00Z","status":"ok","copies":["20261201T100000Z-111111"]},"detected":{"service":"web"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.appFile("shop"),
		[]byte(`{"current":1,"stopped":true,"before_sql":{"database":"/data/app.db","copy":"20261201T100000Z-222222"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := UpgradeHere(t.Context(), dir, io.Discard); err != nil {
			t.Fatal(err)
		}
	}

	states, err := readStates(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := states["shop\x00/data/app.db"]
	if got == nil || !got.LastBackup.Equal(at) || got.BackupError != "disk full" || got.CheckedBackup != "20261201T100000Z-111111" {
		t.Fatalf("state = %+v, want last_backup=%v backup_error=disk full checked_backup=20261201T100000Z-111111", got, at)
	}
	checks, err := readChecks(dir, "shop\x00/data/app.db")
	if err != nil || len(checks) != 1 || checks[0].Backup != "20261201T100000Z-111111" {
		t.Fatalf("checks = %+v, %v", checks, err)
	}
	history, err := DeploysHere(dir, "shop")
	if err != nil || len(history) != 1 || !slices.Equal(history[0].Backups, []string{"20261201T100000Z-111111"}) {
		t.Fatalf("history = %+v, %v", history, err)
	}
	database, backup, err := a.beforeSQLBackup("shop")
	if err != nil || database != "/data/app.db" || backup != "20261201T100000Z-222222" {
		t.Fatalf("beforeSQLBackup = %q, %q, %v", database, backup, err)
	}

	w := newWatch(a, nil)
	if got, ok := w.open["cloud-backup/shop//data/app.db"]; !ok || got.Event != "cloud-backup" {
		t.Fatalf("open = %+v, want renamed cloud-backup problem", w.open)
	}
	if _, ok := w.open["cloud-copy/shop//data/app.db"]; ok {
		t.Fatalf("old cloud-copy key is still open: %+v", w.open)
	}
	if _, ok := w.open["disk"]; !ok {
		t.Fatalf("unrelated problem lost: %+v", w.open)
	}
	hook := &webhook{}
	server := httptest.NewServer(hook)
	defer server.Close()
	config := Config{Name: "prod", Alerts: []alert.Destination{{Kind: "webhook", URL: server.URL}}}
	stillOpen := map[string]alert.Message{
		"cloud-backup/shop//data/app.db": {Server: "prod", App: "shop", Title: "shop: moin cloud took no backup of /data/app.db for a day", Text: "bucket full"},
		"disk":                           {Server: "prod", Title: "the disk is 95% full", Text: "full"},
	}
	w.alert(t.Context(), config, stillOpen)
	if len(hook.got) != 0 {
		t.Fatalf("false alerts after upgrade: %+v", hook.got)
	}
}
