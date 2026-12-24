package terminal

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestFillRowFullWidthAndNoLeftBar(t *testing.T) {
	text := "prod-01  " + Done("live")
	for _, state := range []RowState{RowIdle, RowHover, RowActive, RowFocused} {
		got := FillRow(text, 24, state)
		if w := lipgloss.Width(got); w != 24 {
			t.Errorf("state %d width = %d, want 24 (%q)", state, w, ansi.Strip(got))
		}
		if strings.Contains(got, "▌") {
			t.Errorf("state %d must not contain left bar: %q", state, got)
		}
	}
	if focused := FillRow(text, 24, RowFocused); !strings.Contains(focused, "\x1b[") {
		t.Errorf("RowFocused did not emit highlight ANSI styling: %q", focused)
	}
	if hover := FillRow(text, 24, RowHover); !strings.Contains(hover, "\x1b[") {
		t.Errorf("RowHover did not emit highlight ANSI styling: %q", hover)
	}
	if strings.Contains(Row("umami", true), "▌") {
		t.Errorf("Row must not contain left bar: %q", Row("umami", true))
	}
}
