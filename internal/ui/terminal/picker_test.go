package terminal

import (
	"strings"
	"testing"
)

func TestConfirmEnterDefaultsNoAndEscStops(t *testing.T) {
	enter := Confirm{Question: "Remove it?"}
	press(&enter, "enter")
	if !enter.Done() || enter.Stopped() || enter.Yes {
		t.Errorf("enter on Confirm: done=%v stopped=%v yes=%v", enter.Done(), enter.Stopped(), enter.Yes)
	}

	esc := Confirm{Question: "Remove it?"}
	press(&esc, "esc")
	if !esc.Done() || !esc.Stopped() || esc.Yes {
		t.Errorf("esc on Confirm: done=%v stopped=%v yes=%v", esc.Done(), esc.Stopped(), esc.Yes)
	}

	yes := Confirm{Question: "Remove it?"}
	press(&yes, "y")
	if !yes.Done() || yes.Stopped() || !yes.Yes {
		t.Errorf("y on Confirm: done=%v stopped=%v yes=%v", yes.Done(), yes.Stopped(), yes.Yes)
	}
}

func TestPickerRejectsBadIndex(t *testing.T) {
	for _, bad := range []int{0, -1, 99} {
		p := Picker{
			Question: "Which one?",
			Choices:  []Choice{{Name: "first"}, {Name: "second"}},
		}
		p.Take(Answer{Picked: bad})
		if p.Picked() != -1 || p.Done() {
			t.Errorf("Picked=%d: got index=%d done=%v, want -1 and false", bad, p.Picked(), p.Done())
		}
		if line := p.Line(); !strings.Contains(line, "Nothing picked") {
			t.Errorf("Picked=%d: Line() = %q", bad, line)
		}
	}

	stopped := Picker{
		Question: "Which one?",
		Choices:  []Choice{{Name: "first"}},
	}
	stopped.Take(Answer{Stopped: true, Picked: 99})
	if !stopped.Stopped() || stopped.Picked() != -1 || !strings.Contains(stopped.Line(), "Nothing picked") {
		t.Errorf("Stopped with bad Picked: stopped=%v picked=%d line=%q", stopped.Stopped(), stopped.Picked(), stopped.Line())
	}

	ok := Picker{
		Question: "Which one?",
		Choices:  []Choice{{Name: "first"}, {Name: "second"}},
	}
	ok.Take(Answer{Picked: 2})
	if !ok.Done() || ok.Picked() != 1 || !strings.Contains(ok.Line(), "second") {
		t.Errorf("Picked=2: done=%v picked=%d line=%q", ok.Done(), ok.Picked(), ok.Line())
	}
}
