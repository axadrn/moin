package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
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
			{Text: "shop: postgres has no backup yet.", Command: "moin backups set --bucket <name> --server prod"},
			{Text: "shop: the restore check failed. The last proven copy is from November 26.", Command: "moin backups shop"},
		},
	}}}
	var out strings.Builder
	printNeeds(colors(&out), rows, "")
	for _, want := range []string{
		"! prod: port 22 is open to the internet.\n  `moin secure --server prod`",
		"! shop: postgres has no backup yet.\n  `moin backups set --bucket <name> --server prod`",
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
// app. It needs a name, never one made from the IP. In a script both are
// flags, and without them nothing is installed or added.
func TestServersAddSetsUp(t *testing.T) {
	runs := fakeSSH(t, "x86_64\n")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	err := servers(t.Context(), []string{"add", "root@203.0.113.7"}, strings.NewReader(""), io.Discard)
	if err == nil || err.Error() != "the new server needs a name: `moin servers add root@203.0.113.7 --name <name>`" {
		t.Fatalf("err = %v", err)
	}
	err = servers(t.Context(), []string{"add", "root@203.0.113.7", "--name", "web-1"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "Set up moin on root@203.0.113.7? Answer it on a terminal, or add --yes") {
		t.Fatalf("err = %v", err)
	}
	body, _ := os.ReadFile(runs)
	if strings.Count(string(body), "\n") != 2 {
		t.Errorf("ssh ran more than the probes:\n%s", body)
	}
	if list, _ := loadServers(); len(list) != 0 {
		t.Errorf("servers = %v", list)
	}
}

// moin servers add of a server with moin takes the name it says. Another
// name stops, and so does a name this laptop has for another server.
func TestServersAddReadsTheName(t *testing.T) {
	dir := t.TempDir()
	fake := "#!/bin/sh\ncase \"$*\" in\n*here*apps*) printf '%s' '{\"name\": \"web-1\", \"version\": \"v1.0.0\", \"apps\": [{\"name\": \"shop\"}]}' ;;\n*) printf 'x86_64\\ndocker\\nmoin v1.0.0\\n' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out strings.Builder
	if err := servers(t.Context(), []string{"add", "root@203.0.113.7"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if line, ok := findServer("web-1"); !ok || line.target != "root@203.0.113.7" || !strings.Contains(out.String(), "This is web-1, with 1 app") {
		t.Errorf("web-1 = %+v, said %q", line, out.String())
	}
	// Added again by its target, it keeps its tailnet address.
	if err := setAddress("web-1", "100.64.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := servers(t.Context(), []string{"add", "root@203.0.113.7"}, strings.NewReader(""), io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, address := sshTarget("web-1"); address != "100.64.0.1" {
		t.Errorf("address after adding again: %q", address)
	}
	err := servers(t.Context(), []string{"add", "root@203.0.113.7", "--name", "web-2"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "this server is called web-1") {
		t.Errorf("--name web-2: %v", err)
	}
	err = servers(t.Context(), []string{"add", "root@198.51.100.4"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "you have a server named web-1 already, at root@203.0.113.7") {
		t.Errorf("a second web-1: %v", err)
	}
	// A name is no way to reach a server: ssh would go to the one of that
	// name here, maybe not the one meant.
	err = servers(t.Context(), []string{"add", "web-1"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "web-1 is the name of a server here, reached at root@203.0.113.7") {
		t.Errorf("servers add web-1: %v", err)
	}
}

// A server whose moin is too old to say its name is not named again: its
// name stays its own, and whoever has it updates it first.
func TestServersAddOfAnOldMoin(t *testing.T) {
	dir := t.TempDir()
	fake := "#!/bin/sh\ncase \"$*\" in\n*here*apps*) printf '%s' '{\"version\": \"v1.0.0-beta.47\", \"apps\": []}' ;;\n*) printf 'x86_64\\ndocker\\nmoin v1.0.0-beta.47\\n' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	err := servers(t.Context(), []string{"add", "root@203.0.113.7", "--name", "web-1", "--yes"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "does not say its name") {
		t.Errorf("err = %v", err)
	}
	if names, _ := loadServers(); len(names) != 0 {
		t.Errorf("servers = %q", names)
	}
}

// moin servers rename sends the new name to the server and this laptop
// follows, with its target and address. A name that breaks the rule, or
// one this laptop has, stops before the server.
func TestServersRename(t *testing.T) {
	runs := fakeSSH(t, `{"former_names": ["prod"]}`)
	if err := setAddress("prod", "100.64.0.1"); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"Web_2":  `"Web_2" cannot name a server: lowercase letters, digits and dashes`,
		"web-1":  "you have a server named web-1 already",
		"web-2.": "cannot name a server",
	} {
		err := servers(t.Context(), []string{"rename", name, "--server", "prod"}, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("rename to %q: got %v, want %s", name, err, want)
		}
	}
	if _, err := os.Stat(runs); err == nil {
		t.Error("a name that does not fit reached the server")
	}
	var out strings.Builder
	if err := servers(t.Context(), []string{"rename", "web-2", "--server", "prod"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if args, _ := os.ReadFile(runs); !strings.Contains(string(args), "'servers' 'rename' 'web-2'") {
		t.Errorf("ssh ran %q", args)
	}
	for _, want := range []string{"prod is called web-2 now, for your whole team", "in prod/ in the bucket, until they expire. New ones go to web-2/."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("printed no %q:\n%s", want, out.String())
		}
	}
	if line, ok := findServer("web-2"); !ok || line.target != "prod" || line.address != "100.64.0.1" {
		t.Errorf("web-2 = %+v", line)
	}
	if _, ok := findServer("prod"); ok {
		t.Error("this laptop still has prod")
	}
}

// A server that answers with another name than this laptop's, as after a
// rename on another laptop: the laptop follows, with one line.
func TestFollowName(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{{"web-1", "root@203.0.113.7", "100.64.0.1"}}); err != nil {
		t.Fatal(err)
	}
	var said strings.Builder
	for server, name := range map[string]string{"web-1": "bad name", "other": "web-b"} {
		if got := followName(server, daemon.Status{Name: name}, &said); got != server {
			t.Errorf("%s calls itself %q: followName = %q, want %q", server, name, got, server)
		}
	}
	if got := followName("web-1", daemon.Status{Name: "web-a"}, &said); got != "web-a" {
		t.Errorf("followName = %q, want web-a", got)
	}
	if line, ok := findServer("web-a"); !ok || line.target != "root@203.0.113.7" || line.address != "100.64.0.1" {
		t.Errorf("web-a = %+v", line)
	}
	if names, _ := loadServers(); len(names) != 1 {
		t.Errorf("servers = %q", names)
	}
	if !strings.Contains(said.String(), "web-1 is called web-a now. This laptop follows.") {
		t.Errorf("said %q", said.String())
	}
}

// A deploy goes only to a server with moin: servers add sets one up.
func TestDeployNeedsMoin(t *testing.T) {
	fakeSSH(t, "x86_64\n")
	err := checkServer(t.Context(), "prod", io.Discard)
	if err == nil || err.Error() != "prod has no moin yet. Set it up with `moin servers add prod`" {
		t.Errorf("err = %v", err)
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
	printNeeds(colors(&out), rows, "")
	for _, want := range []string{
		"blog is stopped. Start it with `moin start --app blog --server prod`",
		"! shop crashed. Its logs say why.\n  `moin logs --app shop --server prod`",
		"! prod reports to no watcher. Nobody notices when it is gone.\n  `moin watcher connect --server prod`\n  Or run your own: https://moin.run/docs/watcher",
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

// TestAppsNarrowed: moin apps is every app; --app and --server narrow it.
func TestAppsNarrowed(t *testing.T) {
	runs := fakeSSH(t, `{"apps": [{"name": "shop"}, {"name": "blog"}]}`)
	var out strings.Builder
	if err := run(t.Context(), []string{"apps", "--app", "blog", "--server", "prod", "--json"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "shop") || !strings.Contains(out.String(), "blog") {
		t.Errorf("--app blog shows:\n%s", out.String())
	}
	if ran := readFile(t, runs); strings.Count(ran, "\n") != 1 {
		t.Errorf("--server prod asked more than prod:\n%s", ran)
	}
	out.Reset()
	if err := run(t.Context(), []string{"apps", "--app", "wiki"}, strings.NewReader(""), &out); err != nil || out.String() != "No server of yours runs wiki.\n" {
		t.Errorf("--app wiki: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := run(t.Context(), []string{"apps", "--app", "wiki", "--server", "prod"}, strings.NewReader(""), &out); err != nil || out.String() != "prod does not run wiki.\n" {
		t.Errorf("--app wiki --server prod: %v\n%s", err, out.String())
	}
}

// A server that runs an older moin than the newest release the hourly
// check found is outdated: muted in `moin servers`, with the command
// that updates it, and `latest` and `outdated` in --json. With the check
// turned off, no server is.
func TestServersOutdated(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MOIN_NO_UPDATE_CHECK", "")
	fakeSSH(t, `{"version":"v1.0.0-beta.40","apps":[],"watchers":["https://watcher.example.com"]}`)
	if err := writeServers([]serverLine{{name: "server-1", target: "server-1"}}); err != nil {
		t.Fatal(err)
	}
	file, _ := checkFile()
	writeCheck(file, updateCheck{Checked: time.Now(), Latest: "v1.0.0-beta.47"})

	var out strings.Builder
	if err := servers(t.Context(), nil, strings.NewReader(""), colors(&out)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"moin v1.0.0-beta.40 · outdated", "server-1 is outdated, newest v1.0.0-beta.47. Update it with `moin update --server server-1`"} {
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
	if err := servers(t.Context(), nil, strings.NewReader(""), colors(&out)); err != nil {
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
	printNeeds(colors(&out), rows, "v1.0.0-beta.47")
	if !strings.Contains(out.String(), "server-1 is outdated, newest v1.0.0-beta.47. Update it with `moin update --server server-1`") || strings.Contains(out.String(), "server-2") {
		t.Errorf("printNeeds wrote\n%s", out.String())
	}
}

// With no servers, each list says so and how to add one.
func TestNoServers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, command := range []string{"keys", "servers", "alerts", "networks", "registry", "knocks", "watcher"} {
		var out strings.Builder
		if code := Run([]string{command}, strings.NewReader(""), &out, io.Discard); code != 0 || !strings.Contains(out.String(), "No servers yet.") {
			t.Errorf("%s: exit %d, said %q", command, code, out.String())
		}
	}
}
