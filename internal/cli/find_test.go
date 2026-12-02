package cli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
)

// TestAppArgs: the app comes first and may be left out in its folder.
func TestAppArgs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shop")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, test := range []struct {
		args   []string
		others int
		app    string
		rest   []string
	}{
		{[]string{}, 0, "shop", []string{}},
		{[]string{"blog"}, 0, "blog", []string{}},
		{[]string{"shop.example.com"}, 1, "shop", []string{"shop.example.com"}},
		{[]string{"blog", "blog.example.com"}, 1, "blog", []string{"blog.example.com"}},
	} {
		flags := newFlags("test", "test [app]").withServer()
		if err := flags.parse(test.args); err != nil {
			t.Fatal(err)
		}
		app, rest, err := appArgs(flags, test.others)
		if err != nil || app != test.app || !reflect.DeepEqual(rest, test.rest) {
			t.Errorf("appArgs(%q, %d) = %q, %q, %v; want %q, %q", test.args, test.others, app, rest, err, test.app, test.rest)
		}
	}
	flags := newFlags("test", "test [app]")
	_ = flags.parse([]string{"a", "b", "c"})
	if _, _, err := appArgs(flags, 0); err == nil {
		t.Error("three arguments for one app: want an error")
	}
	flags = newFlags("test", "test [app]")
	_ = flags.parse([]string{"Not_An_App"})
	if _, _, err := appArgs(flags, 0); err == nil {
		t.Error("a bad app name: want an error")
	}
}

// TestServerFlag: --server names the server, before or after
// the app.
func TestServerFlag(t *testing.T) {
	testLaptop(t)
	for _, args := range [][]string{{"shop", "--server", "prod"}, {"--server", "prod", "shop"}} {
		flags := newFlags("logs", "logs [app]").withServer()
		if err := flags.parse(args); err != nil {
			t.Fatal(err)
		}
		if *flags.serverFlag != "prod" || flags.Arg(0) != "shop" {
			t.Errorf("%q: server %q, app %q", args, *flags.serverFlag, flags.Arg(0))
		}
	}
}

// TestRememberApps keeps what each server that answered runs, and what is
// known of a server that did not answer.
func TestRememberApps(t *testing.T) {
	testLaptop(t)
	rememberApp("prod", "shop")
	rememberApp("prod", "blog")
	rememberApp("staging", "shop")
	rememberApp("prod", "shop")
	if err := saveServer(serverLine{"staging", "staging", ""}); err != nil {
		t.Fatal(err)
	}
	if got := knownServers("shop"); !reflect.DeepEqual(got, []string{"prod", "staging"}) {
		t.Fatalf("shop runs on %q", got)
	}
	rememberApps([]serverRow{
		{server: "prod", status: daemon.Status{Apps: []daemon.AppStatus{{Name: "blog"}, {Name: "wiki"}}}},
		{server: "staging", err: errNoApp},
	})
	apps := loadApps()
	if !reflect.DeepEqual(apps["shop"], []string{"staging"}) {
		t.Errorf("shop runs on %q, want only staging: prod no longer runs it, staging did not answer", apps["shop"])
	}
	if !reflect.DeepEqual(apps["wiki"], []string{"prod"}) || !reflect.DeepEqual(apps["blog"], []string{"prod"}) {
		t.Errorf("apps = %v", apps)
	}
}

// TestServersFile: a name, its target and its address per line. A line
// from before, the word ssh reached alone or with its address, has that
// word as target, and as name without its user.
func TestServersFile(t *testing.T) {
	got := parseServers("prod\n\n# old\nold 100.64.0.1\nroot@203.0.113.9\nweb-1 root@203.0.113.7 -\nweb-2 web-2 100.64.0.2\nprod\n")
	want := []serverLine{
		{"prod", "prod", ""},
		{"old", "old", "100.64.0.1"},
		{"203.0.113.9", "root@203.0.113.9", ""},
		{"web-1", "root@203.0.113.7", ""},
		{"web-2", "web-2", "100.64.0.2"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("parseServers = %q", got)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, line := range []serverLine{{"prod", "root@203.0.113.7", ""}, {"staging", "staging", ""}, {"prod", "root@203.0.113.7", ""}} {
		if err := saveServer(line); err != nil {
			t.Fatal(err)
		}
	}
	// The same target under a new name, as after a rename: one line.
	if err := saveServer(serverLine{"web-1", "root@203.0.113.7", ""}); err != nil {
		t.Fatal(err)
	}
	if err := setAddress("staging", "100.64.0.2"); err != nil {
		t.Fatal(err)
	}
	file, _ := serversFile()
	if body, _ := os.ReadFile(file); string(body) != "web-1 root@203.0.113.7 -\nstaging staging 100.64.0.2\n" {
		t.Errorf("servers file:\n%s", body)
	}
	if target, address := sshTarget("staging"); target != "staging" || address != "100.64.0.2" {
		t.Errorf("staging: ssh %s at %s", target, address)
	}
	if target, _ := sshTarget("root@new"); target != "root@new" {
		t.Errorf("a word no line names: ssh %s", target)
	}
}

// TestOnlyKnownServers: --server and a server word take only the names of
// the servers file. Nothing is guessed: my-server is not root@my-server.
func TestOnlyKnownServers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := saveServer(serverLine{"web-1", "root@my-server", ""}); err != nil {
		t.Fatal(err)
	}
	flags := newFlags("logs", "logs [app]").withServer()
	if err := flags.parse([]string{"shop", "--server", "web-1"}); err != nil || flags.serverNamed() != "web-1" {
		t.Errorf("--server web-1: %q, %v", flags.serverNamed(), err)
	}
	want := "no server my-server on this laptop. Yours: web-1. Add it: `moin servers add <user@host>`"
	flags = newFlags("logs", "logs [app]").withServer()
	if err := flags.parse([]string{"shop", "--server", "my-server"}); err == nil || err.Error() != want {
		t.Errorf("--server my-server: %v", err)
	}
	flags = newFlags("secure", "secure <server>")
	if err := flags.parse([]string{"my-server"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := flags.serverArgs(strings.NewReader(""), 0); err == nil || err.Error() != want {
		t.Errorf("secure my-server: %v", err)
	}
}

// A word that is how this laptop reaches a server, like root@203.0.113.7
// from before for 203.0.113.7, stops with the command as typed, with the
// server's name. It never acts.
func TestOldWordForAServer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{{"203.0.113.7", "root@203.0.113.7", ""}, {"web-1", "prod", ""}}); err != nil {
		t.Fatal(err)
	}
	for typed, name := range map[string]string{"root@203.0.113.7": "203.0.113.7", "prod": "web-1", "root@web-1": "web-1"} {
		_, err := knownServer(typed)
		var other calledOther
		if !errors.As(err, &other) || other.name != name {
			t.Errorf("%s: %v", typed, err)
		}
	}
	var stderr strings.Builder
	Run([]string{"logs", "shop", "--server", "root@203.0.113.7"}, strings.NewReader(""), new(strings.Builder), &stderr)
	if !strings.Contains(stderr.String(), "root@203.0.113.7 is 203.0.113.7 on this laptop. Type: `moin logs shop --server 203.0.113.7`") {
		t.Errorf("said %q", stderr.String())
	}
	// Only the server is changed, never an app of the same word.
	if got := (calledOther{typed: "shop", name: "web-1", flag: true}).line([]string{"logs", "shop", "--server", "shop"}); got != "moin logs shop --server web-1" {
		t.Errorf("flag: %q", got)
	}
	if got := (calledOther{typed: "prod", name: "web-1"}).line([]string{"keys", "rm", "prod", "prod"}); got != "moin keys rm web-1 prod" {
		t.Errorf("word: %q", got)
	}
	stderr.Reset()
	Run([]string{"update", "root@203.0.113.7"}, strings.NewReader(""), new(strings.Builder), &stderr)
	if !strings.Contains(stderr.String(), "Type: `moin update 203.0.113.7`") {
		t.Errorf("update said %q", stderr.String())
	}
}

// TestTwoServersNeedsS: moin never guesses between two servers.
func TestTwoServersNeedsS(t *testing.T) {
	fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	if err := saveServer(serverLine{"staging", "staging", ""}); err != nil {
		t.Fatal(err)
	}
	rememberApp("prod", "shop")
	rememberApp("staging", "shop")
	flags := newFlags("logs", "logs [app]").withServer()
	ran := ""
	err := onApp(t.Context(), flags, "shop", func(server string) error { ran = server; return nil })
	if err == nil || ran != "" {
		t.Fatalf("ran on %q, err %v: want an error that asks for --server", ran, err)
	}
	*flags.serverFlag = "staging"
	if err := onApp(t.Context(), flags, "shop", func(server string) error { ran = server; return nil }); err != nil || ran != "staging" {
		t.Errorf("with --server staging ran on %q, %v", ran, err)
	}
}

// TestOnAppRunsOnce: after the known server says no, moin asks the others
// and does not run the command there again.
func TestOnAppRunsOnce(t *testing.T) {
	failingSSH(t, 255)
	rememberApp("prod", "shop")
	runs := 0
	err := onApp(t.Context(), newFlags("logs", "logs [app]").withServer(), "shop", func(string) error { runs++; return errNoApp })
	if runs != 1 || err == nil || !strings.Contains(err.Error(), "none of your servers runs shop") {
		t.Errorf("ran %d times, err %v", runs, err)
	}
}
