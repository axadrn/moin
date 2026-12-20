package daemon

import (
	"bytes"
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
	_, err = old.Exec(`INSERT INTO alerts (key, event, server, app, title, text, ok) VALUES (?, ?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?, ?), (?, ?, ?, ?, ?, ?, ?)`,
		"certificate/example.com", "certificate", "server-1", "shop", "the certificate of example.com runs out", "t", 0,
		"watchers", "watchers", "server-1", "", "moin cloud is not reachable", "t", 0,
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
	if _, stale := w.open["watchers"]; stale {
		t.Fatalf("open still has watchers: %+v", w.open)
	}
	cloudProblem, ok := w.open["cloud"]
	if !ok || cloudProblem.Event != "cloud" || cloudProblem.Title != "moin cloud is not reachable" {
		t.Fatalf("open = %+v, want cloud problem renamed from watchers", w.open)
	}
	backupProblem, ok := w.open["cloud-backup/shop//data/app.db"]
	if !ok || backupProblem.Event != "cloud-backup" || backupProblem.App != "shop" {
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

func TestUpgradeRenamesBackupData(t *testing.T) {
	journal(t)
	useConfig(t, "")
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

func oldPrefixedApp(t *testing.T, dir string) *apps {
	t.Helper()
	useConfig(t, "")
	a := newApps(dir)
	for _, d := range []struct {
		number int
		image  string
		detImg string
	}{
		{1, "moin-shop-web:1", "moin-shop:3f2a9c1e0b4d"},
		{2, "moin-shop-web:2", ""},
	} {
		folder := a.deployDir("shop", d.number)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		compose := `{"services":{"web":{"image":"` + d.image + `","build":{"args":{"cache-key":"moin-shop"}}},"db":{"image":"moin-shop:3f2a9c1e0b4d"}},"volumes":{"data":{"name":"moin-shop_data"},"shared":{"name":"custom_shared"}},"networks":{"default":{"name":"moin-shop_default"}}}`
		base := `{"services":{"web":{"build":{"args":{"cache-key":"moin-shop"}}},"db":{"image":"postgres:17"}},"volumes":{"data":{"name":"moin-shop_data"}},"networks":{"default":{"name":"moin-shop_default"}}}`
		deploy := `{"kind":"build","deploy":{"number":` + strconv.Itoa(d.number) + `,"at":"2026-12-01T10:00:00Z","status":"ok"},"detected":{"service":"web","port":8080,"domains":["shop.example.com"],"image":"` + d.detImg + `","databases":[{"path":"/data/shop.db","host_path":"/var/lib/docker/volumes/moin-shop_data/_data/shop.db","host_folder":"/var/lib/docker/volumes/moin-shop_data/_data"}]}}`
		for name, body := range map[string]string{"compose.json": compose, "base.json": base, "deploy.json": deploy} {
			if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	appBody := `{"current":2,"volumes":{"data":"moin-shop_data"},"images":["moin-shop-web:1","moin-shop-web:2","moin-shop:3f2a9c1e0b4d","postgres:17"]}`
	if err := os.WriteFile(a.appFile("shop"), []byte(appBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.routesDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.routesFile("shop"), []byte("http:\n  routers:\n    moin-shop:\n      service: moin-shop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestUpgradeDropsAppPrefix(t *testing.T) {
	dir := t.TempDir()
	a := oldPrefixedApp(t, dir)
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/log"
case "$1 $2" in
"image ls") printf "moin-shop-web:1\nmoin-shop-web:2\nmoin-shop:3f2a9c1e0b4d\npostgres:17\n" ;;
"volume ls") printf "moin-shop_data\ncustom_shared\n" ;;
"inspect -f") exit 1 ;;
esac
`)
	var out bytes.Buffer
	if err := UpgradeHere(t.Context(), dir, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "Moving shop to the new names\n" {
		t.Fatalf("output = %q, want one plain line", got)
	}
	log := readFile(filepath.Join(bin, "log"))
	for _, want := range []string{
		"tag -- moin-shop-web:1 shop-web:1",
		"tag -- moin-shop-web:2 shop-web:2",
		"tag -- moin-shop:3f2a9c1e0b4d shop:3f2a9c1e0b4d",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("docker log lacks %q:\n%s", want, log)
		}
	}
	ordered := []string{
		"image inspect --format {{.Id}} -- alpine:3",
		"stop",
		"volume create --label com.docker.compose.project=shop --label com.docker.compose.volume=data --label moin.app=shop shop_data",
		"run --rm --network none -v moin-shop_data:/from:ro -v shop_data:/to alpine:3 sh -c",
		"up -d --remove-orphans",
		"volume rm moin-shop_data",
		"image rm moin-shop-web:1",
	}
	at := 0
	for _, want := range ordered {
		i := strings.Index(log[at:], want)
		if i < 0 {
			t.Errorf("docker log lacks %q in order:\n%s", want, log)
			continue
		}
		at += i + len(want)
	}
	for _, n := range []int{1, 2} {
		body := readFile(filepath.Join(a.deployDir("shop", n), "compose.json"))
		if strings.Contains(body, "moin-shop") || !strings.Contains(body, "shop_data") || !strings.Contains(body, "custom_shared") || !strings.Contains(body, "shop-web:"+strconv.Itoa(n)) || !strings.Contains(body, "shop:3f2a9c1e0b4d") {
			t.Errorf("v%d compose.json = %s", n, body)
		}
		base := readFile(filepath.Join(a.deployDir("shop", n), "base.json"))
		if strings.Contains(base, "moin-shop") || !strings.Contains(base, `"cache-key":"shop"`) || !strings.Contains(base, `"name":"shop_default"`) || !strings.Contains(base, `"name":"shop_data"`) {
			t.Errorf("v%d base.json = %s", n, base)
		}
	}
	if body := readFile(filepath.Join(a.deployDir("shop", 1), "compose.json")); !strings.Contains(body, `"name":"shop_default"`) || strings.Contains(body, "moin-shop_default") {
		t.Errorf("v1 compose.json network = %s", body)
	}
	saved, err := readDeploy(a.deployDir("shop", 1))
	if err != nil || saved.Detected.Image != "shop:3f2a9c1e0b4d" {
		t.Fatalf("v1 detected.image = %q, %v", saved.Detected.Image, err)
	}
	if got := saved.Detected.Databases[0]; got.HostFolder != "/var/lib/docker/volumes/shop_data/_data" || got.HostPath != "/var/lib/docker/volumes/shop_data/_data/shop.db" {
		t.Errorf("v1 sqlite paths = %q, %q", got.HostFolder, got.HostPath)
	}
	appRaw := readFile(a.appFile("shop"))
	if strings.Contains(appRaw, "volumes") || strings.Contains(appRaw, "moin-shop") {
		t.Errorf("app.json still has old fields: %s", appRaw)
	}
	state, err := a.load("shop")
	wantImages := []string{"postgres:17", "shop-web:1", "shop-web:2", "shop:3f2a9c1e0b4d"}
	if err != nil || !slices.Equal(state.Images, wantImages) {
		t.Fatalf("images = %v, %v, want %v", state.Images, err, wantImages)
	}
	routes := readFile(a.routesFile("shop"))
	if strings.Contains(routes, "moin-shop") || !strings.Contains(routes, "shop:") {
		t.Errorf("routes = %s", routes)
	}

	out.Reset()
	if err := os.WriteFile(filepath.Join(bin, "log"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UpgradeHere(t.Context(), dir, &out); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("second run output = %q", out.String())
	}
	if log := strings.TrimSpace(readFile(filepath.Join(bin, "log"))); log != "ps -a -q --filter label=com.docker.compose.project=shop" {
		t.Errorf("second run docker log = %q, want only startFromDeploys ps check", log)
	}
}

func TestUpgradeKeepsOldVolumeWhenCopyFails(t *testing.T) {
	dir := t.TempDir()
	a := oldPrefixedApp(t, dir)
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/log"
case "$1 $2" in
"image ls") printf "moin-shop-web:1\nmoin-shop-web:2\nmoin-shop:3f2a9c1e0b4d\n" ;;
"volume ls") printf "moin-shop_data\n" ;;
"run --rm") echo "no space left on device" >&2; exit 1 ;;
esac
`)
	err := UpgradeHere(t.Context(), dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "copy volume moin-shop_data to shop_data") {
		t.Fatalf("err = %v, want copy failure", err)
	}
	log := readFile(filepath.Join(bin, "log"))
	if strings.Contains(log, "volume rm moin-shop_data") || strings.Contains(log, "volume rm -f moin-shop_data") {
		t.Fatalf("removed old volume after copy failed:\n%s", log)
	}
	if !strings.Contains(log, "volume rm -f shop_data") {
		t.Errorf("did not clean up partial new volume:\n%s", log)
	}
	if !strings.Contains(log, " start") {
		t.Errorf("did not restart app after copy failed:\n%s", log)
	}
	if body := readFile(a.composeJSON("shop")); !strings.Contains(body, "moin-shop_data") {
		t.Errorf("compose.json changed despite copy failure: %s", body)
	}
	if body := readFile(a.appFile("shop")); !strings.Contains(body, "moin-shop_data") {
		t.Errorf("app.json changed despite copy failure: %s", body)
	}
}

func TestUpgradeStopsWhenNewVolumeHasNoLabel(t *testing.T) {
	dir := t.TempDir()
	a := oldPrefixedApp(t, dir)
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
echo "$*" >> "$dir/log"
case "$1 $2" in
"image ls") printf "moin-shop-web:1\nmoin-shop-web:2\nmoin-shop:3f2a9c1e0b4d\n" ;;
"volume ls") printf "moin-shop_data\nshop_data\n" ;;
"volume inspect") printf "\n" ;;
esac
`)
	err := UpgradeHere(t.Context(), dir, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "shop_data") || !strings.Contains(err.Error(), labelApp+"=shop") {
		t.Fatalf("err = %v, want stop for existing unlabeled shop_data", err)
	}
	log := readFile(filepath.Join(bin, "log"))
	for _, forbidden := range []string{" stop", "run --rm", "volume create", "volume rm"} {
		if strings.Contains(log, forbidden) {
			t.Errorf("touched volume or stopped app (%q):\n%s", forbidden, log)
		}
	}
	if body := readFile(a.composeJSON("shop")); !strings.Contains(body, "moin-shop_data") {
		t.Errorf("compose.json changed despite unlabeled volume: %s", body)
	}
	if body := readFile(a.appFile("shop")); !strings.Contains(body, "moin-shop_data") {
		t.Errorf("app.json changed despite unlabeled volume: %s", body)
	}
}

func TestUpgradeRefusesDeployWhileOldVolumesRemain(t *testing.T) {
	dir := t.TempDir()
	a := oldPrefixedApp(t, dir)
	_, err := ApplyHere(t.Context(), dir, "shop", io.Discard)
	want := "shop's data still has its old volume names: run `moin server update --server <server>` first"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if exists(a.deployDir("shop", 3)) {
		t.Errorf("created deploy v3 despite old volume names")
	}
}

func TestUpgradeMovesBucketBackups(t *testing.T) {
	bucket := &fakeBucket{objects: map[string][]byte{
		"moin/prod/shop/postgres-db/copies/20261201T100000Z-111111.dump.age":    []byte("pg"),
		"moin/prod/shop/data~a%25b.db/copies/20261201T100000Z-222222.db.gz.age": []byte("sq"),
		"moin/prod/shop/postgres-db/copies/20261201T100000Z-333333.dump.age":    []byte("old"),
		"moin/prod/shop/postgres-db/backups/20261201T100000Z-333333.dump.age":   []byte("already"),
		"moin/prod/moin-lock-check": []byte("lock"),
		"moin/other/shop/postgres-db/copies/20261201T100000Z-444444.dump.age": []byte("other"),
	}}
	server := httptest.NewServer(bucket)
	defer server.Close()
	useConfig(t, strings.Join([]string{
		"name: prod",
		"bucket:",
		"  endpoint: " + server.URL,
		"  bucket: b",
		"  path: moin",
		"  access_key: k",
		"  secret_key: s",
		"",
	}, "\n"))
	var out bytes.Buffer
	for range 2 {
		if err := UpgradeHere(t.Context(), t.TempDir(), &out); err != nil {
			t.Fatal(err)
		}
	}
	if out.Len() != 0 {
		t.Fatalf("output = %q, want empty", out.String())
	}
	wantCopied := []string{
		"moin/prod/shop/data~a%25b.db/backups/20261201T100000Z-222222.db.gz.age",
		"moin/prod/shop/postgres-db/backups/20261201T100000Z-111111.dump.age",
	}
	if !slices.Equal(bucket.copied, wantCopied) {
		t.Fatalf("copied = %v, want %v", bucket.copied, wantCopied)
	}
	if string(bucket.objects["moin/prod/shop/postgres-db/backups/20261201T100000Z-111111.dump.age"]) != "pg" {
		t.Fatalf("pg backup missing: %v", bucket.objects)
	}
	if string(bucket.objects["moin/prod/shop/data~a%25b.db/backups/20261201T100000Z-222222.db.gz.age"]) != "sq" {
		t.Fatalf("sqlite backup missing: %v", bucket.objects)
	}
	if string(bucket.objects["moin/prod/shop/postgres-db/backups/20261201T100000Z-333333.dump.age"]) != "already" {
		t.Fatalf("existing backup was overwritten: %q", bucket.objects["moin/prod/shop/postgres-db/backups/20261201T100000Z-333333.dump.age"])
	}
	for _, gone := range []string{
		"moin/prod/shop/postgres-db/copies/20261201T100000Z-111111.dump.age",
		"moin/prod/shop/data~a%25b.db/copies/20261201T100000Z-222222.db.gz.age",
		"moin/prod/shop/postgres-db/copies/20261201T100000Z-333333.dump.age",
	} {
		if _, left := bucket.objects[gone]; left {
			t.Errorf("old key stayed: %s", gone)
		}
	}
	if _, ok := bucket.objects["moin/prod/moin-lock-check"]; !ok {
		t.Error("lock-check file disappeared")
	}
	if _, ok := bucket.objects["moin/other/shop/postgres-db/copies/20261201T100000Z-444444.dump.age"]; !ok {
		t.Error("other server's backup moved")
	}

	bucket.locked = true
	bucket.copied = nil
	bucket.objects["moin/prod/shop/postgres-db/copies/20261201T110000Z-555555.dump.age"] = []byte("l1")
	bucket.objects["moin/prod/shop/postgres-db/copies/20261201T120000Z-666666.dump.age"] = []byte("l2")
	for range 2 {
		out.Reset()
		if err := UpgradeHere(t.Context(), t.TempDir(), &out); err != nil {
			t.Fatal(err)
		}
		if out.String() != "2 old backups could not be deleted, locked or not allowed by the key. They are in backups/ too. Delete the copies/ folders under moin/prod/ once you can\n" {
			t.Fatalf("locked output = %q", out.String())
		}
	}
	if len(bucket.copied) != 2 {
		t.Fatalf("locked run copied %d times, want 2: %v", len(bucket.copied), bucket.copied)
	}
	if string(bucket.objects["moin/prod/shop/postgres-db/backups/20261201T110000Z-555555.dump.age"]) != "l1" ||
		string(bucket.objects["moin/prod/shop/postgres-db/copies/20261201T110000Z-555555.dump.age"]) != "l1" {
		t.Fatalf("locked object state = %v", bucket.objects)
	}

	bucket.locked = false
	bucket.failDelete = true
	if err := UpgradeHere(t.Context(), t.TempDir(), io.Discard); err == nil || !strings.Contains(err.Error(), "move the backups in the bucket") {
		t.Fatalf("delete error = %v, want bucket move error", err)
	}
	bucket.failDelete = false
	bucket.failCopy = true
	bucket.objects["moin/prod/shop/postgres-db/copies/20261201T130000Z-777777.dump.age"] = []byte("l3")
	if err := UpgradeHere(t.Context(), t.TempDir(), io.Discard); err == nil || !strings.Contains(err.Error(), "move the backups in the bucket") {
		t.Fatalf("copy error = %v, want bucket move error", err)
	}
}
