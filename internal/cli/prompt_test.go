package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/daemon"
)

// TestReadLineStopsOnCtrlC: Ctrl-C ends a question that waits for its
// answer, without Enter.
func TestReadLineStopsOnCtrlC(t *testing.T) {
	// The test catches Ctrl-C too, so a signal that comes before readLine
	// listens does not end the test.
	caught := make(chan os.Signal, 1)
	signal.Notify(caught, os.Interrupt)
	defer signal.Stop(caught)
	never, typed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer never.Close()
	defer typed.Close()
	got := make(chan error, 1)
	go func() {
		_, err := readLine(never)
		got <- err
	}()
	deadline := time.After(5 * time.Second)
	for {
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-got:
			if !errors.Is(err, errStopped) {
				t.Fatalf("err = %v, want errStopped", err)
			}
			return
		case <-deadline:
			t.Fatal("readLine still waits after Ctrl-C")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// TestReadLineReadsTheAnswer: without Ctrl-C, readLine gives the line.
func TestReadLineReadsTheAnswer(t *testing.T) {
	answer, typed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Close()
	if _, err := typed.WriteString("  yes \n"); err != nil {
		t.Fatal(err)
	}
	typed.Close()
	if line, err := readLine(answer); err != nil || line != "yes" {
		t.Fatalf("readLine = %q, %v", line, err)
	}
}

// typed is what a person types into the questions of a terminal, one
// answer per question, each ended with enter. Each read gives the next
// answer, then the end, which ends that question's input, so no question
// reads the answer of the next.
func typed(answers ...string) io.Reader {
	return &turns{answers: answers}
}

type turns struct {
	answers []string
	ended   bool
}

func (t *turns) Read(b []byte) (int, error) {
	if t.ended || len(t.answers) == 0 {
		t.ended = false
		return 0, io.EOF
	}
	n := copy(b, t.answers[0]+"\r")
	t.answers, t.ended = t.answers[1:], true
	return n, nil
}

// on is a terminal where typed is typed.
func on(answers ...string) tty {
	return tty{typed(answers...), io.Discard}
}

// TestChooseDatabase: on a terminal the database is picked from the
// list; without one, moin names --db.
func TestChooseDatabase(t *testing.T) {
	ctx := withTerminal(t.Context(), typed("audit"), io.Discard)
	if got, err := chooseDatabase(ctx, "shop", []string{"main", "audit"}); err != nil || got != "audit" {
		t.Errorf("chooseDatabase = %q, %v, want audit", got, err)
	}
	if _, err := chooseDatabase(t.Context(), "shop", []string{"main", "audit"}); err == nil || !strings.Contains(err.Error(), "--db main") {
		t.Errorf("no terminal: %v, want the flag to pass", err)
	}
}

// TestServerFlags: a command for one server names it with --server. Left
// out without a terminal, moin stops with the command to type and your
// servers. It never picks one and never acts.
func TestServerFlags(t *testing.T) {
	testLaptop(t)
	for typed, want := range map[string]string{
		"keys add anna.pub":        "moin keys add needs --server. Type: `moin keys add <file.pub> --server <server>`. Yours: prod, my-server, web-1",
		"keys rm":                  "moin keys rm needs --server. Type: `moin keys rm <name|fingerprint> --server <server>`. Yours: prod, my-server, web-1",
		"servers rm --server prod": "this forgets prod on this laptop. Without a terminal, add --yes. Type: `moin servers rm --server prod --yes`",
		"registry set ghcr.io you": "moin registry set needs --server. Type: `moin registry set <registry> <user> --server <server>`. Yours: prod, my-server, web-1",
		"watcher connect https://w.example.com secret-1": "moin watcher connect needs --server. Type: `moin watcher connect <url> <token> --server <server>`. Yours: prod, my-server, web-1",
	} {
		err := run(t.Context(), strings.Fields(typed), strings.NewReader(""), new(strings.Builder))
		if err == nil || err.Error() != want {
			t.Errorf("moin %s:\n got %v\nwant %s", typed, err, want)
		}
	}
	flags := newFlags("keys add", "keys add <file.pub> --name <person> --server <server>").withServer()
	if err := flags.parse([]string{"anna.pub", "--server", "my-server"}); err != nil {
		t.Fatal(err)
	}
	if server, rest, err := serverFlags(t.Context(), flags, 1); err != nil || server != "my-server" || len(rest) != 1 || rest[0] != "anna.pub" {
		t.Errorf("serverFlags = %q, %q, %v", server, rest, err)
	}
}

// TestMissingWithoutTerminal: what a command needs and you left out is an
// error that says what to pass, when there is no terminal to ask on.
func TestMissingWithoutTerminal(t *testing.T) {
	fakeSSH(t, "")
	ctx := context.Background()
	cases := []struct {
		name string
		run  func() error
		want string
	}{
		{"keys add", func() error { return addKey(ctx, []string{"--server", "my-server"}, strings.NewReader(""), io.Discard) }, "<file.pub>"},
		{"alerts test", func() error { return testAlerts(ctx, nil, strings.NewReader(""), io.Discard) }, "alerts test --server <server>"},
		{"registry set", func() error {
			return setRegistry(ctx, []string{"ghcr.io", "--server", "my-server"}, strings.NewReader(""), io.Discard)
		}, "<registry> <user>"},
		{"alerts add", func() error {
			return addAlert(ctx, []string{"--server", "my-server"}, strings.NewReader(""), io.Discard)
		}, "telegram, slack"},
		{"alerts add slack", func() error {
			return addAlert(ctx, []string{"slack", "--server", "my-server"}, strings.NewReader(""), io.Discard)
		}, "--url"},
		{"alerts add email", func() error {
			return addAlert(ctx, []string{"email", "--server", "my-server", "--to", "ada@example.com"}, strings.NewReader(""), io.Discard)
		}, "--smtp"},
		{"domains add", func() error {
			return changeDomain(ctx, "add", []string{"--app", "my-app", "--server", "my-server"}, strings.NewReader(""), io.Discard)
		}, "<domain>"},
		{"watcher connect", func() error {
			return watcherConnect(ctx, []string{"https://watcher.example.com", "--server", "my-server"}, strings.NewReader(""), io.Discard)
		}, "no token"},
		{"servers rm", func() error { return removeServerCommand(ctx, nil, strings.NewReader(""), io.Discard) }, "servers rm --server <server>"},
	}
	for _, c := range cases {
		if err := c.run(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s = %v, want an error with %q", c.name, err, c.want)
		}
	}
}

// TestAskAlert: on a terminal, moin asks where alerts go and the values
// the flags left out. Who an email is from is a question Enter skips.
func TestAskAlert(t *testing.T) {
	var telegram alert.Destination
	if err := askAlert(t.Context(), on("telegram", "123:abc", "-42"), &telegram); err != nil {
		t.Fatal(err)
	}
	if want := (alert.Destination{Kind: "telegram", Token: "123:abc", ChatID: "-42"}); telegram != want {
		t.Errorf("telegram = %+v, want %+v", telegram, want)
	}
	email := alert.Destination{Kind: "email", To: "ada@example.com"}
	if err := askAlert(t.Context(), on("smtp.example.com:587", "ada", ""), &email); err != nil {
		t.Fatal(err)
	}
	if want := (alert.Destination{Kind: "email", To: "ada@example.com", SMTP: "smtp.example.com:587", User: "ada"}); email != want {
		t.Errorf("email = %+v, want %+v", email, want)
	}
	email = alert.Destination{Kind: "email", To: "ada@example.com", SMTP: "smtp.example.com:587", User: "ada"}
	if err := askAlert(t.Context(), on("alerts@example.com"), &email); err != nil || email.From != "alerts@example.com" {
		t.Errorf("from = %q, %v", email.From, err)
	}
	if err := askAlert(t.Context(), on(), &alert.Destination{Kind: "pager"}); err == nil {
		t.Error("an unknown kind: want an error")
	}
	if err := askAlert(t.Context(), on(""), &alert.Destination{Kind: "slack"}); err == nil {
		t.Error("no url: want an error")
	}
}

// TestAskLogin: the registry is asked, Enter takes ghcr.io, then the user.
func TestAskLogin(t *testing.T) {
	if got, err := askLogin(t.Context(), on("", "ada"), nil); err != nil || got != (daemon.Registry{Registry: "ghcr.io", User: "ada"}) {
		t.Errorf("askLogin = %+v, %v", got, err)
	}
	if got, err := askLogin(t.Context(), on("ada"), []string{"registry.example.com"}); err != nil || got != (daemon.Registry{Registry: "registry.example.com", User: "ada"}) {
		t.Errorf("askLogin with the registry = %+v, %v", got, err)
	}
	if _, err := askLogin(t.Context(), on("", ""), nil); err == nil {
		t.Error("no user: want an error")
	}
}

// TestAskKeyFile: Enter takes ~/.ssh/id_ed25519.pub when it is there, and
// a path with ~/ is in your home folder.
func TestAskKeyFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if _, err := askKeyFile(t.Context(), on("")); err == nil {
		t.Error("Enter without a key: want an error")
	}
	if got, err := askKeyFile(t.Context(), on("~/anna.pub")); err != nil || got != filepath.Join(home, "anna.pub") {
		t.Errorf("~/anna.pub = %q, %v", got, err)
	}
	key := filepath.Join(home, ".ssh", "id_ed25519.pub")
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, []byte("ssh-ed25519 AAAA ada@example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := askKeyFile(t.Context(), on("")); err != nil || got != key {
		t.Errorf("Enter = %q, %v, want %q", got, err, key)
	}
}

// TestWatcherConnectReadsTheToken: a token left out comes from stdin and
// goes to the server on ssh's stdin, never as an argument.
func TestWatcherConnectReadsTheToken(t *testing.T) {
	dir := t.TempDir()
	sent, runs := filepath.Join(dir, "sent"), filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nread -r line\nprintf '%s' \"$line\" > " + sent + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	testLaptop(t)
	args := []string{"https://watcher.example.com", "--server", "my-server"}
	if err := watcherConnect(context.Background(), args, strings.NewReader("secret-token\n"), io.Discard); err != nil {
		t.Fatal(err)
	}
	var got daemon.Watcher
	data, _ := os.ReadFile(sent)
	if err := json.Unmarshal(data, &got); err != nil || got.URL != args[0] || got.Token != "secret-token" {
		t.Errorf("the server got %q: %v", data, err)
	}
	if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), "secret-token") {
		t.Errorf("ssh ran with %q", ran)
	}
	if servers, _ := loadServers(); !slices.Contains(servers, "my-server") {
		t.Errorf("the laptop knows %q, not my-server", servers)
	}
}

// TestServerListsShowEveryServer: keys, registry and alerts without
// --server show every server, each under its name. --server narrows it.
func TestServerListsShowEveryServer(t *testing.T) {
	fakeSSH(t, `["telegram 42"]`)
	var out strings.Builder
	if err := alerts(t.Context(), []string{"--json"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	var list []serverAlerts
	if err := json.Unmarshal([]byte(out.String()), &list); err != nil || len(list) != 3 || list[0].Server != "prod" || list[2].Alerts[0] != "telegram 42" {
		t.Errorf("moin alerts --json = %s, %v", out.String(), err)
	}
	out.Reset()
	if err := alerts(t.Context(), []string{"--server", "web-1", "--json"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out.String()), &list); err != nil || len(list) != 1 || list[0].Server != "web-1" {
		t.Errorf("moin alerts --server web-1 --json = %s, %v", out.String(), err)
	}
}
