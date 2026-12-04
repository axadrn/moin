package cli

import (
	"strings"
	"testing"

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

// Your only server is taken without a question, and the whole command
// is shown, to type the next time.
func TestPickerOnlyServer(t *testing.T) {
	testLaptop(t)
	if err := writeServers([]serverLine{{"web-1", "web-1", ""}}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	flags := newFlags("keys rm", "keys rm").withServer()
	if err := flags.parse([]string{"anna"}); err != nil {
		t.Fatal(err)
	}
	server, rest, err := serverFlags(withTerminal(t.Context(), strings.NewReader(""), terminal(&out)), flags, 1)
	if err != nil || server != "web-1" || len(rest) != 1 {
		t.Fatalf("serverFlags = %q, %q, %v", server, rest, err)
	}
	if want := "✓ Server  web-1\n→ `moin keys rm <name|fingerprint> --server web-1`\n"; out.String() != want {
		t.Errorf("said %q, want %q", out.String(), want)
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
