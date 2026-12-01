package cli

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestAppFlags: --app and --server name the app, before or after the
// words.
func TestAppFlags(t *testing.T) {
	testLaptop(t)
	for _, args := range [][]string{{"shop.example.com", "--app", "shop", "--server", "prod"}, {"--server", "prod", "--app", "shop", "shop.example.com"}} {
		flags := newFlags("domains add", "domains add <domain>").withApp()
		if err := flags.parse(args); err != nil {
			t.Fatal(err)
		}
		app, rest, err := appFlags(t.Context(), flags, 1)
		if err != nil || app != "shop" || !slices.Equal(rest, []string{"shop.example.com"}) {
			t.Errorf("%q: %q, %q, %v", args, app, rest, err)
		}
	}
	flags := newFlags("logs", "logs").withApp()
	_ = flags.parse([]string{"--app", "Not_An_App", "--server", "prod"})
	if _, _, err := appFlags(t.Context(), flags, 0); err == nil {
		t.Error("a bad app name: want an error")
	}
}

// The app as a word, as moin took it before, never acts: it stops with
// the command to type now.
func TestAppAsAWord(t *testing.T) {
	runs := fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	for args, want := range map[string]string{
		"logs shop":                         "moin logs takes no word. The app is --app shop. Type: `moin logs --app shop --server <server>`",
		"logs shop --server prod --tail 5":  "moin logs takes no word. The app is --app shop. Type: `moin logs --app shop --server prod --tail 5`",
		"domains add shop shop.example.com": "moin domains add takes the app as --app shop, not as a word. Type: `moin domains add shop.example.com --app shop --server <server>`",
		"apps rm shop --yes":                "moin apps rm takes no word. The app is --app shop. Type: `moin apps rm --app shop --server <server> --yes`",
		"deploys shop v12":                  "moin deploys takes the app as --app shop, not as a word. Type: `moin deploys v12 --app shop --server <server>`",
		"exec shop -- ls -la":               "moin exec takes no word. The app is --app shop. Type: `moin exec --app shop --server <server> -- ls -la`",
		"update shop":                       "a catalog app is --app. Type: `moin update --server <server>` or `moin update --app shop --server <server>`",
		"deploy prod":                       "moin deploy takes no word. The server is --server prod. Type: `moin deploy --app <app> --server prod`",
	} {
		err := run(t.Context(), strings.Fields(args), strings.NewReader(""), new(strings.Builder))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("moin %s: %v\nwant %q", args, err, want)
		}
	}
	err := run(t.Context(), []string{"sql", "shop", "select 1", "--server", "prod"}, strings.NewReader(""), new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "Type: `moin sql 'select 1' --app shop --server prod`") {
		t.Errorf("moin sql shop 'select 1': %v", err)
	}
	if ran := readFile(t, runs); ran != "" {
		t.Errorf("an old form acted: ssh ran %q", ran)
	}
}

// A missing --app or --server stops with the command to type, filled in
// with what was given, and what to pick from. moin never picks, not even
// your only server.
func TestMissingAppOrServer(t *testing.T) {
	fakeSSH(t, `{"apps": [{"name": "shop"}, {"name": "blog"}]}`)
	for args, want := range map[string]string{
		"logs":                       "moin logs needs --app and --server. Type: `moin logs --app <app> --server <server>`. Your apps: shop on prod, blog on prod, shop on my-server",
		"logs --server prod":         "which app? Type: `moin logs --app <app> --server prod`. Apps on prod: shop, blog",
		"logs --app shop":            "which server? Type: `moin logs --app shop --server <server>`. shop runs on prod, my-server, web-1",
		"logs --app wiki":            "which server? Type: `moin logs --app wiki --server <server>`. Yours: prod, my-server, web-1",
		"env set API_KEY --app shop": "which server? Type: `moin env set API_KEY --app shop --server <server>`",
	} {
		err := run(t.Context(), strings.Fields(args), strings.NewReader(""), new(strings.Builder))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("moin %s: %v\nwant %q", args, err, want)
		}
	}
	// A server that does not answer is no server without apps.
	failingSSH(t, 255)
	err := run(t.Context(), []string{"logs", "--server", "prod"}, strings.NewReader(""), new(strings.Builder))
	if err == nil || !strings.HasSuffix(err.Error(), "Type: `moin logs --app <app> --server prod`. prod did not answer") {
		t.Errorf("a silent server: %v", err)
	}
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	err = run(t.Context(), []string{"logs", "--app", "shop"}, strings.NewReader(""), new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "no server yet. Add one: `moin servers add <user@host>`") {
		t.Errorf("no server: %v", err)
	}
}

// The command to type reads back in a shell as it was meant.
func TestLine(t *testing.T) {
	flags := newFlags("sql", "sql").withApp()
	flags.Bool("write", false, "")
	flags.Bool("tables", false, "")
	flags.String("db", "", "")
	flags.String("version", "", "")
	if err := flags.Parse([]string{"--write", "--tables=false", "--db", "my db", "--version", "true", "select 'a'"}); err != nil {
		t.Fatal(err)
	}
	want := `moin sql 'select '\''a'\''' --app shop --server <server> --db 'my db' --version true --write`
	if got := flags.line("shop", "<server>", flags.Args()); got != want {
		t.Errorf("line = %s", got)
	}
}

// TestOnAppNotThere: a server that does not run the app says which does.
func TestOnAppNotThere(t *testing.T) {
	fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	flags := newFlags("logs", "logs").withApp()
	if err := flags.parse([]string{"--app", "shop", "--server", "web-1"}); err != nil {
		t.Fatal(err)
	}
	runs := 0
	err := onApp(t.Context(), flags, "shop", func(string) error { runs++; return errNoApp })
	if runs != 1 || err == nil || !strings.Contains(err.Error(), "web-1 does not run shop. shop runs on prod, my-server. Type: `moin logs --app shop --server prod`") {
		t.Errorf("ran %d times, err %v", runs, err)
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

// TestOnlyKnownServers: --server takes only the names of the servers
// file. Nothing is guessed: my-server is not root@my-server.
func TestOnlyKnownServers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := saveServer(serverLine{"web-1", "root@my-server", ""}); err != nil {
		t.Fatal(err)
	}
	flags := newFlags("logs", "logs").withApp()
	if err := flags.parse([]string{"--app", "shop", "--server", "web-1"}); err != nil || flags.serverNamed() != "web-1" {
		t.Errorf("--server web-1: %q, %v", flags.serverNamed(), err)
	}
	want := "no server my-server on this laptop. Yours: web-1. Add it: `moin servers add <user@host>`"
	flags = newFlags("logs", "logs").withApp()
	if err := flags.parse([]string{"--app", "shop", "--server", "my-server"}); err == nil || err.Error() != want {
		t.Errorf("--server my-server: %v", err)
	}
	flags = newFlags("secure", "secure --server <server>").withServer()
	if err := flags.parse([]string{"--server", "my-server"}); err == nil || err.Error() != want {
		t.Errorf("secure --server my-server: %v", err)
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
	Run([]string{"logs", "--app", "shop", "--server", "root@203.0.113.7"}, strings.NewReader(""), new(strings.Builder), &stderr)
	if !strings.Contains(stderr.String(), "root@203.0.113.7 is 203.0.113.7 on this laptop. Type: `moin logs --app shop --server 203.0.113.7`") {
		t.Errorf("said %q", stderr.String())
	}
	// Only the server is changed, never a word of the same name.
	stderr.Reset()
	Run([]string{"logs", "prod", "--server", "prod"}, strings.NewReader(""), new(strings.Builder), &stderr)
	if !strings.Contains(stderr.String(), "Type: `moin logs prod --server web-1`") {
		t.Errorf("said %q", stderr.String())
	}
	// A secret is never printed back.
	stderr.Reset()
	Run([]string{"alerts", "add", "telegram", "--token", "secret-1", "--server", "prod"}, strings.NewReader(""), new(strings.Builder), &stderr)
	if !strings.Contains(stderr.String(), "prod is web-1 on this laptop. Type: `moin alerts add telegram --server web-1 --token <token>`") {
		t.Errorf("said %q", stderr.String())
	}
	stderr.Reset()
	Run([]string{"update", "root@203.0.113.7"}, strings.NewReader(""), new(strings.Builder), &stderr)
	if !strings.Contains(stderr.String(), "Type: `moin update --server 203.0.113.7`") {
		t.Errorf("update said %q", stderr.String())
	}
}
