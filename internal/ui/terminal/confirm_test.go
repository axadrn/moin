package terminal

import "testing"

// y says yes; n and enter say no; esc stops; other keys wait.
func TestConfirm(t *testing.T) {
	for _, test := range []struct {
		keys         []string
		yes, stopped bool
		line         string
	}{
		{[]string{"y"}, true, false, "✓ Remove it? yes"},
		{[]string{"x", "Y"}, true, false, "✓ Remove it? yes"},
		{[]string{"n"}, false, false, "Nothing changed."},
		{[]string{"enter"}, false, false, "Nothing changed."},
		{[]string{"esc"}, false, true, "Nothing changed."},
	} {
		c := &Confirm{Question: "Remove it?"}
		press(c, test.keys...)
		if !c.Done() || c.Yes != test.yes || c.Stopped() != test.stopped || plain(c.Line()) != test.line {
			t.Errorf("%v: done %v, yes %v, stopped %v, line %q", test.keys, c.Done(), c.Yes, c.Stopped(), plain(c.Line()))
		}
	}
	c := &Confirm{Question: "Remove it?"}
	if press(c, "x"); c.Done() {
		t.Error("x answered the question")
	}
}
