package terminal

import (
	"strings"
	"testing"
)

// ↑↓ move, typing filters, enter picks from what is left, esc stops.
func TestPicker(t *testing.T) {
	servers := []Choice{{"web-1", "3 apps"}, {"web-2", "1 app"}, {"db-1", "0 apps"}}
	for _, test := range []struct {
		keys   []string
		cursor int
		picked int
		line   string
	}{
		{[]string{"down", "down", "down", "up", "enter"}, 0, 1, "✓ Which server? web-2"},
		{[]string{"up", "enter"}, 0, 0, "✓ Which server? web-1"},
		{[]string{"enter"}, 2, 2, "✓ Which server? db-1"},
		{[]string{"d", "b", "enter"}, 0, 2, "✓ Which server? db-1"},
		{[]string{"x", "backspace", "W", "e", "b", "down", "enter"}, 0, 1, "✓ Which server? web-2"},
		{[]string{"x", "enter"}, 0, -1, ""},
		{[]string{"down", "esc"}, 0, -1, "Nothing picked. Nothing ran."},
	} {
		p := &Picker{Question: "Which server?", Choices: servers, Cursor: test.cursor}
		press(p, test.keys...)
		if p.Picked() != test.picked {
			t.Errorf("%v: picked %d, want %d", test.keys, p.Picked(), test.picked)
		}
		if test.line != "" && plain(p.Line()) != test.line {
			t.Errorf("%v: line %q, want %q", test.keys, plain(p.Line()), test.line)
		}
	}
	p := &Picker{Question: "Which server?", Choices: servers}
	press(p, "d", "b")
	if view := plain(p.View().Content); !strings.Contains(view, "▌ db-1") || strings.Contains(view, "web-1") {
		t.Errorf("the view shows what the filter left:\n%s", view)
	}
}
