package daemon

import (
	"bytes"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

func oldLayout(t *testing.T, a *apps, app string) string {
	t.Helper()
	useConfig(t, "")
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

func TestUpgradeMovesCloudConfig(t *testing.T) {
	t.Setenv(build.Env("CLOUD_URL"), "https://cloud.example.com")
	file := useConfig(t, strings.Join([]string{
		"# server config",
		"name: web-1",
		"former_names:",
		"  - old-web",
		"# cloud reporting",
		"watchers:",
		"  - url: https://other.example.com",
		"    token: secret-a",
		"  - url: https://cloud.example.com/",
		"    token: secret-b",
		"  - url: https://cloud.example.com",
		"    token: secret-c",
		"alerts:",
		"  - kind: telegram",
		"    token: bot-token",
		`    chat_id: "12345"`,
		"",
	}, "\n"))
	var out bytes.Buffer
	for range 2 {
		if err := UpgradeHere(t.Context(), t.TempDir(), &out); err != nil {
			t.Fatal(err)
		}
	}
	config, err := readConfig()
	if err != nil {
		t.Fatal(err)
	}
	want := Cloud{URL: "https://cloud.example.com/", Token: "secret-b"}
	if config.Name != "web-1" || config.Cloud == nil || *config.Cloud != want {
		t.Fatalf("config = %+v, want web-1 and %+v", config, want)
	}
	if len(config.Alerts) != 1 || config.Alerts[0].Kind != "telegram" || config.Alerts[0].Token != "bot-token" || config.Alerts[0].ChatID != "12345" {
		t.Fatalf("alerts = %+v, want the telegram alert kept", config.Alerts)
	}
	body, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "watchers") || strings.Contains(string(body), "former_names") || !strings.Contains(string(body), "# server config") || !strings.Contains(string(body), "# cloud reporting") {
		t.Fatalf("config.yml after upgrade:\n%s", body)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	wantLines := []string{
		"Removed watcher https://other.example.com from " + file + ": " + build.Name + " only reports to " + build.Name + " cloud now",
		"Removed watcher https://cloud.example.com from " + file + ": " + build.Name + " only reports to " + build.Name + " cloud now",
	}
	if strings.Join(lines, "\n") != strings.Join(wantLines, "\n") {
		t.Fatalf("output =\n%s\nwant:\n%s", out.String(), strings.Join(wantLines, "\n"))
	}
	for _, secret := range []string{"secret-a", "secret-b", "secret-c"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("output leaked %s:\n%s", secret, out.String())
		}
	}

	out.Reset()
	file = useConfig(t, "watchers:\n  - url: https://other.example.com\n    token: secret-only\n")
	if err := UpgradeHere(t.Context(), t.TempDir(), &out); err != nil {
		t.Fatal(err)
	}
	config, err = readConfig()
	if err != nil || config.Cloud != nil {
		t.Fatalf("other watcher left cloud = %+v, %v", config.Cloud, err)
	}
	wantLine := "Removed watcher https://other.example.com from " + file + ": " + build.Name + " only reports to " + build.Name + " cloud now\n"
	if out.String() != wantLine || strings.Contains(out.String(), "secret-only") {
		t.Fatalf("output = %q, want %q", out.String(), wantLine)
	}

	out.Reset()
	file = useConfig(t, strings.Join([]string{
		"cloud:",
		"  url: https://cloud.example.com",
		"  token: kept-token",
		"watchers:",
		"  - url: https://cloud.example.com/",
		"    token: extra-token",
		"  - url: https://other.example.com",
		"    token: other-token",
		"",
	}, "\n"))
	if err := UpgradeHere(t.Context(), t.TempDir(), &out); err != nil {
		t.Fatal(err)
	}
	config, err = readConfig()
	wantKept := Cloud{URL: "https://cloud.example.com", Token: "kept-token"}
	if err != nil || config.Cloud == nil || *config.Cloud != wantKept {
		t.Fatalf("config with existing cloud = %+v, %v", config, err)
	}
	wantLines = []string{
		"Removed watcher https://cloud.example.com/ from " + file + ": " + build.Name + " only reports to " + build.Name + " cloud now",
		"Removed watcher https://other.example.com from " + file + ": " + build.Name + " only reports to " + build.Name + " cloud now",
	}
	if strings.TrimSpace(out.String()) != strings.Join(wantLines, "\n") || strings.Contains(out.String(), "extra-token") || strings.Contains(out.String(), "other-token") {
		t.Fatalf("output =\n%s\nwant:\n%s", out.String(), strings.Join(wantLines, "\n"))
	}

	out.Reset()
	file = useConfig(t, strings.Join([]string{
		"# kept comment",
		"name: web-2",
		"former_names: [old-1, old-2]",
		"mounts:",
		"  - /srv/data",
		"",
	}, "\n"))
	if err := UpgradeHere(t.Context(), t.TempDir(), &out); err != nil {
		t.Fatal(err)
	}
	config, err = readConfig()
	if err != nil || config.Name != "web-2" || len(config.Mounts) != 1 || config.Mounts[0] != "/srv/data" {
		t.Fatalf("config after dropping former_names = %+v, %v", config, err)
	}
	body, err = os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "former_names") || !strings.Contains(string(body), "# kept comment") {
		t.Fatalf("config.yml after dropping former_names:\n%s", body)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected output = %q", out.String())
	}
}

func TestUpgradeMovesTheOpenProblems(t *testing.T) {
	useConfig(t, "")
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
		"watchers", "watchers", "server-1", "", "moin cloud is not reachable", "t", 0)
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
	if _, stale := w.open["watchers"]; stale {
		t.Fatalf("open still has watchers: %+v", w.open)
	}
	cloudProblem, ok := w.open["cloud"]
	if !ok || cloudProblem.Event != "cloud" || cloudProblem.Title != "moin cloud is not reachable" {
		t.Fatalf("open = %+v, want cloud problem renamed from watchers", w.open)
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

	if _, err := db.Exec(`INSERT INTO problems (key, event, server, app, title, text, ok) VALUES ('watchers', 'watchers', 'server-1', '', 'old', 't', 0)`); err != nil {
		t.Fatal(err)
	}
	if err := UpgradeHere(t.Context(), dir, io.Discard); err != nil {
		t.Fatal(err)
	}
	w = newWatch(newApps(dir), nil)
	if _, stale := w.open["watchers"]; stale || w.open["cloud"].Title != "moin cloud is not reachable" {
		t.Fatalf("open after duplicate watchers row = %+v", w.open)
	}
}
