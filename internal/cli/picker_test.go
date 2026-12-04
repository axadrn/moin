package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// press sends keys to a picker: a name like "down" or "enter", or text.
func press(p *picker, keys ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, key := range keys {
		msg := tea.KeyPressMsg{Text: key, Code: []rune(key)[0]}
		switch key {
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		}
		_, cmd = p.Update(msg)
	}
	return cmd
}

// soon is a context that ends a picker a test forgot to answer.
func soon(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func servers3() *picker {
	return &picker{question: "Which server?", choices: []choice{{"web-1", "3 apps"}, {"web-2", "1 app"}, {"db-1", "0 apps"}}}
}

// ↑↓ move, enter picks the row the cursor is on, and the picker ends.
func TestPickerMoves(t *testing.T) {
	p := servers3()
	if cmd := press(p, "down", "down", "down", "up", "enter"); cmd == nil || p.picked != "web-2" {
		t.Errorf("picked %q, want web-2 and the end", p.picked)
	}
	p = servers3()
	press(p, "up", "enter")
	if p.picked != "web-1" {
		t.Errorf("up at the top: picked %q, want web-1", p.picked)
	}
}

// Typing filters the list; enter picks from what is left.
func TestPickerFilters(t *testing.T) {
	p := servers3()
	press(p, "d", "b")
	if shown := p.shown(); len(shown) != 1 || shown[0].name != "db-1" {
		t.Errorf("db: shown %v", shown)
	}
	if !strings.Contains(p.View().Content, "db-1") || strings.Contains(p.View().Content, "web-1") {
		t.Errorf("the view shows what the filter left:\n%s", p.View().Content)
	}
	press(p, "backspace", "backspace", "w", "e", "b", "down", "enter")
	if p.picked != "web-2" {
		t.Errorf("web, down: picked %q, want web-2", p.picked)
	}
	p = servers3()
	if press(p, "x", "enter"); p.picked != "" || p.done {
		t.Errorf("enter on nothing: picked %q, done %v, want it to wait", p.picked, p.done)
	}
}

// esc stops: nothing is picked, and the question leaves nothing behind.
func TestPickerEsc(t *testing.T) {
	p := servers3()
	if cmd := press(p, "down", "esc"); cmd == nil || p.picked != "" || !p.done {
		t.Errorf("esc: picked %q, done %v", p.picked, p.done)
	}
	if view := p.View().Content; view != "" {
		t.Errorf("a stopped picker shows %q", view)
	}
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
	server, rest, err := serverFlags(withTerminal(soon(t), strings.NewReader("\r"), terminal(&out)), flags, 1)
	if err != nil || server != "web-1" || len(rest) != 1 {
		t.Fatalf("serverFlags = %q, %q, %v", server, rest, err)
	}
	// esc picks nothing: it asked, and took no server on its own.
	flags = newFlags("keys rm", "keys rm").withServer()
	_ = flags.parse([]string{"anna"})
	if _, _, err := serverFlags(withTerminal(soon(t), strings.NewReader("\x1b"), terminal(new(strings.Builder))), flags, 1); !errors.Is(err, errReported) {
		t.Errorf("one server, esc: %v, want nothing picked", err)
	}
	if want := "✓ Server  web-1\n→ `moin keys rm <name|fingerprint> --server web-1`\n"; !strings.HasSuffix(out.String(), want) {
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
	ctx := withTerminal(soon(t), strings.NewReader("\x1b"), terminal(&out))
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
	stdout := terminal(file)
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
	app, _, err := appFlags(withTerminal(soon(t), strings.NewReader("\r"), terminal(new(strings.Builder))), flags, 0)
	if err != nil || app != "shop" || flags.serverNamed() != "web-9" {
		t.Errorf("app %q on %q, %v; want shop on web-9", app, flags.serverNamed(), err)
	}
}

func deployApps() *picker {
	return &picker{question: "Which app?", newApp: true, suggest: "my-folder", choices: []choice{{"shop", ""}, {"blog", ""}}}
}

// A deploy's question starts with "+ New app". It asks for the name,
// with the suggestion typed in: enter takes it as a new app.
func TestPickerNewApp(t *testing.T) {
	p := deployApps()
	if shown := p.shown(); len(shown) != 3 || shown[0].name != newAppRow {
		t.Fatalf("shown %v, want + New app first", shown)
	}
	press(p, "enter")
	if !p.naming || p.name != "my-folder" || !strings.Contains(p.View().Content, "Name of the new app?") || !strings.Contains(p.View().Content, " my-folder") {
		t.Fatalf("naming %v, name %q:\n%s", p.naming, p.name, p.View().Content)
	}
	press(p, "backspace", "backspace", "backspace", "backspace", "backspace", "backspace", "a", "p", "p", "enter")
	if !p.done || p.picked != "my-app" || !p.isNew {
		t.Errorf("picked %q, new %v, want the new app my-app", p.picked, p.isNew)
	}
	// An app in the list is an update.
	p = deployApps()
	press(p, "down", "enter")
	if p.picked != "shop" || p.isNew {
		t.Errorf("picked %q, new %v, want an update of shop", p.picked, p.isNew)
	}
}

// A name that breaks the rule is said and asked again. A name of an app
// there already is said, and only a second enter updates it.
func TestPickerNewAppName(t *testing.T) {
	p := deployApps()
	press(p, "enter", "X", "enter")
	if p.done || !strings.Contains(p.View().Content, "is not an app name") {
		t.Errorf("a bad name: done %v\n%s", p.done, p.View().Content)
	}
	p = deployApps()
	press(p, "enter")
	p.name = "shop"
	press(p, "enter")
	if p.done || !strings.Contains(p.View().Content, "shop runs there already") {
		t.Fatalf("a taken name: done %v\n%s", p.done, p.View().Content)
	}
	press(p, "enter")
	if !p.done || p.picked != "shop" || p.isNew {
		t.Errorf("enter again: picked %q, new %v, want an update of shop", p.picked, p.isNew)
	}
	p = deployApps()
	if press(p, "enter", "esc"); !p.done || p.picked != "" {
		t.Errorf("esc while naming: picked %q", p.picked)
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
