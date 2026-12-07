package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
)

// soon is a context that ends a picker a test forgot to answer.
func soon(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// Without a terminal, a missing --server stops as before: the picker is
// only for people at a terminal. So it does with the picker off.
func TestNoPickerWithoutTerminal(t *testing.T) {
	testLaptop(t)
	want := "moin keys rm needs --server. Type: `moin keys rm <name|fingerprint> --server <server>`. Yours: prod, my-server, web-1"
	var out strings.Builder
	if code := Run([]string{"keys", "rm", "anna"}, strings.NewReader(""), &out, &out); code != 1 || !strings.Contains(out.String(), want) {
		t.Errorf("no terminal: exit %d, %s", code, out.String())
	}
	if err := configCommand([]string{"set", "--picker", "off"}, &out); err != nil {
		t.Fatal(err)
	}
	ctx := withTerminal(t.Context(), strings.NewReader(""), &out)
	err := run(ctx, []string{"keys", "rm", "anna"}, strings.NewReader(""), &out)
	if err == nil || err.Error() != want {
		t.Errorf("picker off: %v", err)
	}
}

// Your only server is asked too, one row: moin never picks on its own.
// What enter picked is shown, and the whole command, to type the next
// time.
func TestPickerOneServerAsks(t *testing.T) {
	fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	if err := writeServers([]serverLine{{"web-1", "web-1", ""}}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	flags := newFlags("keys rm", "keys rm").withServer()
	if err := flags.parse([]string{"anna"}); err != nil {
		t.Fatal(err)
	}
	server, rest, err := serverFlags(withTerminal(soon(t), strings.NewReader("\r"), colors(&out)), flags, 1)
	if err != nil || server != "web-1" || len(rest) != 1 {
		t.Fatalf("serverFlags = %q, %q, %v", server, rest, err)
	}
	// esc picks nothing: it asked, and took no server on its own.
	flags = newFlags("keys rm", "keys rm").withServer()
	_ = flags.parse([]string{"anna"})
	if _, _, err := serverFlags(withTerminal(soon(t), strings.NewReader("\x1b"), colors(new(strings.Builder))), flags, 1); !errors.Is(err, errReported) {
		t.Errorf("one server, esc: %v, want nothing picked", err)
	}
	if want := "✓ Which server? web-1\n→ `moin keys rm <name|fingerprint> --server web-1`\n"; !strings.HasSuffix(out.String(), want) {
		t.Errorf("said %q, want it to end with %q", out.String(), want)
	}
}

// --yes skips only the question before a removal. It never picks: the
// server is still asked, and esc runs nothing.
func TestPickerYesStillAsks(t *testing.T) {
	runs := fakeSSH(t, `{"apps": [{"name": "shop"}]}`)
	if err := writeServers([]serverLine{{"web-1", "web-1", ""}}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	ctx := withTerminal(soon(t), strings.NewReader("\x1b"), colors(&out))
	err := run(ctx, []string{"apps", "rm", "--app", "shop", "--yes"}, strings.NewReader(""), &out)
	if !errors.Is(err, errReported) || !strings.Contains(out.String(), "Nothing picked. Nothing ran.") {
		t.Errorf("apps rm --yes: %v\n%s", err, out.String())
	}
	if ran := readFile(t, runs); strings.Contains(ran, "'rm'") {
		t.Errorf("it removed: ssh ran %q", ran)
	}
}

// `moin config set --picker` writes its one line, and keeps the others.
// A picker line that is not on or off stops, and names the file.
func TestConfigSet(t *testing.T) {
	testLaptop(t)
	file, _ := settingsFile()
	if err := os.WriteFile(file, []byte("# mine\ncolor never\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, value := range []string{"off", "on", "off"} {
		if err := configCommand([]string{"set", "--picker", value}, &out); err != nil {
			t.Fatal(err)
		}
	}
	if got := readFile(t, file); got != "# mine\ncolor never\npicker off\n" {
		t.Errorf("the file is %q", got)
	}
	for _, args := range [][]string{nil, {"set"}, {"set", "--picker", "maybe"}, {"get", "--picker", "on"}} {
		if err := configCommand(args, &out); err == nil {
			t.Errorf("moin config %q: want an error", args)
		}
	}
	ctx := withTerminal(t.Context(), strings.NewReader(""), &out)
	for _, line := range []string{"picker of\n", "picker\n", "picker off now\n"} {
		if err := os.WriteFile(file, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := asking(ctx); err == nil || !strings.Contains(err.Error(), file) {
			t.Errorf("%q: %v, want an error that names the file", line, err)
		}
	}
}

// The picker asks only when stdin and stdout are the terminal itself:
// CLICOLOR_FORCE makes colors, never a terminal of a file. CI never asks.
func TestCanAsk(t *testing.T) {
	testLaptop(t)
	t.Setenv("CLICOLOR_FORCE", "1")
	t.Setenv("CI", "")
	file, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	stdout := colors(file)
	if !isTTY(stdout) {
		t.Skip("colorprofile no longer says a forced file is a terminal")
	}
	if canAsk(os.Stdin, stdout) {
		t.Error("stdout is a file: the picker must not ask")
	}
	var out strings.Builder
	if code := Run([]string{"keys", "rm", "anna"}, os.Stdin, file, &out); code != 1 || !strings.Contains(out.String(), "needs --server") {
		t.Errorf("logs into a file: exit %d, %s", code, out.String())
	}
}

// A server that got a new name on another laptop answers with it. The
// command then runs on the new name, the one this laptop follows.
func TestPickerFollowsRename(t *testing.T) {
	fakeSSH(t, `{"name": "web-9", "apps": [{"name": "shop"}]}`)
	if err := writeServers([]serverLine{{"web-1", "web-1", ""}}); err != nil {
		t.Fatal(err)
	}
	flags := newFlags("logs", "logs").withApp()
	if err := flags.parse([]string{"--server", "web-1"}); err != nil {
		t.Fatal(err)
	}
	app, _, err := appFlags(withTerminal(soon(t), strings.NewReader("\r"), colors(new(strings.Builder))), flags, 0)
	if err != nil || app != "shop" || flags.serverNamed() != "web-9" {
		t.Errorf("app %q on %q, %v; want shop on web-9", app, flags.serverNamed(), err)
	}
}

// A deploy's question starts with "+ New app". It asks for the name,
// with the suggestion typed in: enter takes it as a new app. A name
// typed that matches no app is the suggestion then. An app in the list
// is an update.
func TestPickAppNew(t *testing.T) {
	apps := []daemon.AppStatus{{Name: "shop", Running: true}, {Name: "blog", Running: true}}
	suggest := "my-folder"
	for _, test := range []struct {
		typed []string
		want  string
	}{
		{[]string{"", ""}, "my-folder"},
		{[]string{"", "\x7f\x7f\x7f\x7f\x7f\x7fapp"}, "my-app"},
		{[]string{"shop"}, "shop"},
		{[]string{"blogx", ""}, "blogx"},
	} {
		got, err := pickApp(soon(t), on(test.typed...), apps, &suggest)
		if err != nil || got != test.want {
			t.Errorf("typed %q: %q, %v; want %q", test.typed, got, err, test.want)
		}
	}
}

// A name that breaks the rule is said and asked again. A name of an app
// there already asks whether to update it: no asks for another name.
func TestPickAppNewName(t *testing.T) {
	apps := []daemon.AppStatus{{Name: "shop", Running: true}}
	suggest := ""
	var out strings.Builder
	got, err := pickApp(soon(t), tty{typed("", "X", "\x7fshop", "n", "\x7f\x7f\x7f\x7fshop", "y"), colors(&out)}, apps, &suggest)
	if err != nil || got != "shop" {
		t.Fatalf("got %q, %v; want an update of shop", got, err)
	}
	if said := out.String(); !strings.Contains(said, "is not an app name") || !strings.Contains(said, "Nothing changed.") {
		t.Errorf("said %q", said)
	}
	if _, err := pickApp(soon(t), on("", "\x1b"), apps, &suggest); !errors.Is(err, errReported) {
		t.Errorf("esc while naming: %v", err)
	}
}

// The suggested name comes from the catalog app, the image or the
// folder, cleaned to the rule of app names.
func TestNewAppName(t *testing.T) {
	for image, want := range map[string]string{
		"ghcr.io/you/my-app:1.4":        "my-app",
		"registry.example.com:5000/Web": "web",
		"my_app@sha256:abc":             "my-app",
	} {
		if got := newAppName(image, ""); got != want {
			t.Errorf("newAppName(%q) = %q, want %q", image, got, want)
		}
	}
	if got := newAppName("", "umami"); got != "umami" {
		t.Errorf("catalog: %q", got)
	}
	t.Chdir(filepath.Join(t.TempDir()))
	if err := os.Mkdir("My Shop!", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("My Shop!")
	if got := newAppName("", ""); got != "my-shop" {
		t.Errorf("folder: %q, want my-shop", got)
	}
}
