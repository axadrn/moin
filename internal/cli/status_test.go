package cli

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
)

func TestPrintNeedsShowsWhatTheServerSaid(t *testing.T) {
	rows := []serverRow{{server: "prod", status: daemon.Status{
		PublicSSH: true,
		Watchers:  []string{"https://watcher.example.com"},
		Needs: []daemon.Need{
			{Text: "shop: postgres has no backup yet.", Command: "moin bucket set prod"},
			{Text: "shop: the restore check failed. The last proven copy is from November 26.", Command: "moin backups shop"},
		},
	}}}
	var out strings.Builder
	printNeeds(terminal(&out), rows, "")
	for _, want := range []string{
		"! prod: port 22 is open to the internet.\n  `moin secure prod`",
		"! shop: postgres has no backup yet.\n  `moin bucket set prod`",
		"The last proven copy is from November 26.\n  `moin backups shop`",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("printNeeds wrote\n%s\nwant %q", out.String(), want)
		}
	}
}

// A catalog app shows which app of the catalog it runs, at which version.
func TestPrintAppsShowsTheCatalogVersion(t *testing.T) {
	var out strings.Builder
	printApps(&out, []serverRow{{server: "prod", status: daemon.Status{Apps: []daemon.AppStatus{
		{Name: "stats", Release: 3, Running: true, Catalog: "umami", Version: "latest"},
		{Name: "shop", Release: 7, Running: true},
	}}}})
	if !strings.Contains(out.String(), "umami latest") || strings.Count(out.String(), "latest") != 1 {
		t.Errorf("apps:\n%s", out.String())
	}
}

// moin servers add sets up a server without moin, after a yes, with no
// app: in a script that needs --yes, and nothing is installed or added.
func TestServersAddSetsUp(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	runs := fakeSSH(t, "x86_64\n")
	err := servers(t.Context(), []string{"add", "prod"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "Set up moin on prod? Answer it on a terminal, or add --yes") {
		t.Fatalf("err = %v", err)
	}
	body, _ := os.ReadFile(runs)
	if strings.Count(string(body), "\n") != 1 {
		t.Errorf("ssh ran more than the probe:\n%s", body)
	}
	if list, _ := loadServers(); len(list) != 0 {
		t.Errorf("servers = %v", list)
	}
}

// An app you stopped is a muted note with how to start it; one that does
// not run without that crashed. A server without a watcher names the
// command anyone can run.
func TestPrintNeedsStoppedCrashedWatcher(t *testing.T) {
	rows := []serverRow{{server: "prod", status: daemon.Status{Apps: []daemon.AppStatus{
		{Name: "blog", Release: 2, Stopped: true},
		{Name: "shop", Release: 7},
	}}}}
	var out strings.Builder
	printNeeds(terminal(&out), rows, "")
	for _, want := range []string{
		"blog is stopped. Start it with `moin start blog`",
		"! shop crashed. Its logs say why.\n  `moin logs shop`",
		"! prod reports to no watcher. Nobody notices when it is gone.\n  `moin watcher connect prod`\n  Or run your own: https://moin.run/docs/watcher",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("printNeeds wrote\n%s\nwant %q", out.String(), want)
		}
	}
	if strings.Contains(out.String(), "! blog") {
		t.Errorf("a stopped app needs you:\n%s", out.String())
	}
	var table strings.Builder
	printApps(&table, rows)
	if !strings.Contains(table.String(), "stopped") || !strings.Contains(table.String(), "crashed") {
		t.Errorf("apps:\n%s", table.String())
	}
}

// A server that runs an older moin than the newest release the hourly
// check found is outdated: a warning in `moin servers` with the command
// that updates it, and `latest` and `outdated` in --json. With the check
// turned off, no server is.
func TestServersOutdated(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MOIN_NO_UPDATE_CHECK", "")
	fakeSSH(t, `{"version":"v1.0.0-beta.40","apps":[],"watchers":["https://watcher.example.com"]}`)
	if err := saveServers([]string{"server-1"}); err != nil {
		t.Fatal(err)
	}
	file, _ := checkFile()
	writeCheck(file, updateCheck{Checked: time.Now(), Latest: "v1.0.0-beta.47"})

	var out strings.Builder
	if err := servers(t.Context(), nil, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"moin v1.0.0-beta.40 · outdated", "server-1 is outdated, newest v1.0.0-beta.47. Update it with `moin update server-1`"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("moin servers wrote\n%s\nwant %q", out.String(), want)
		}
	}

	var list []serverJSON
	out.Reset()
	if err := servers(t.Context(), []string{"--json"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out.String()), &list); err != nil || len(list) != 1 || list[0].Latest != "v1.0.0-beta.47" || !list[0].Outdated {
		t.Errorf("--json = %s, %v", out.String(), err)
	}

	t.Setenv("MOIN_NO_UPDATE_CHECK", "1")
	out.Reset()
	if err := servers(t.Context(), nil, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "outdated") {
		t.Errorf("outdated with the check turned off:\n%s", out.String())
	}
}

// `moin` says under its table which server is outdated, quietly, with
// the command that updates it. One that runs the newest is not.
func TestPrintNeedsOutdated(t *testing.T) {
	rows := []serverRow{
		{server: "server-1", status: daemon.Status{Version: "v1.0.0-beta.40", Watchers: []string{"https://watcher.example.com"}}},
		{server: "server-2", status: daemon.Status{Version: "v1.0.0-beta.47", Watchers: []string{"https://watcher.example.com"}}},
	}
	var out strings.Builder
	printNeeds(terminal(&out), rows, "v1.0.0-beta.47")
	if !strings.Contains(out.String(), "server-1 is outdated, newest v1.0.0-beta.47. Update it with `moin update server-1`") || strings.Contains(out.String(), "server-2") {
		t.Errorf("printNeeds wrote\n%s", out.String())
	}
}
