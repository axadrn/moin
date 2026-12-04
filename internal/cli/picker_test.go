package cli

import (
	"context"
	"errors"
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
	if press(p, "x", "enter"); p.picked != "" || p.stopped {
		t.Errorf("enter on nothing: picked %q, stopped %v, want it to wait", p.picked, p.stopped)
	}
}

// esc stops: nothing is picked, and the question leaves nothing behind.
func TestPickerEsc(t *testing.T) {
	p := servers3()
	if cmd := press(p, "down", "esc"); cmd == nil || p.picked != "" || !p.stopped {
		t.Errorf("esc: picked %q, stopped %v", p.picked, p.stopped)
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

// `moin config set --picker` writes the one line, and keeps the others.
func TestConfigSet(t *testing.T) {
	testLaptop(t)
	var out strings.Builder
	for _, value := range []string{"off", "on", "off"} {
		if err := configCommand([]string{"set", "--picker", value}, &out); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := readSetting("picker"); got != "off" {
		t.Errorf("picker = %q, want off", got)
	}
	for _, args := range [][]string{nil, {"set"}, {"set", "--picker", "maybe"}, {"get", "--picker", "on"}} {
		if err := configCommand(args, &out); err == nil {
			t.Errorf("moin config %q: want an error", args)
		}
	}
}
