package terminal

import (
	"testing"
	"time"
)

// Each line has its one look.
func TestLines(t *testing.T) {
	for _, test := range []struct{ got, want string }{
		{Done("Removed it"), "✓ Removed it"},
		{Failed("web-1 does not answer"), "✗ web-1 does not answer"},
		{Warn("Not locked"), "! Not locked"},
		{Step("building"), "→ building"},
		{Step("deploy failed: no"), "✗ deploy failed: no"},
		{Hint("See them with", "moin backups"), "  See them with moin backups"},
		{Note("No env vars."), "  No env vars."},
		{Heading("shop", " on web-1"), "shop on web-1"},
		{Item("ghcr.io", "as ada"), "  ghcr.io  as ada"},
		{Item("API_KEY", ""), "  API_KEY"},
		{Row("web-1", true), "▌ web-1"},
		{Row("web-2", false), "  web-2"},
		{Keys(0, "↑↓", "move", "esc", "stop"), "↑↓ move · esc stop"},
		{Keys(10, "↑↓", "move", "esc", "stop"), "↑↓ move"},
		{State("running"), "● running"},
		{State("crashed"), "✗ crashed"},
		{State("stopped"), "○ stopped"},
		{Spinner(5), "◓"},
		{Busy(5, "asking"), "◓ asking"},
		{Badge(StatusOK, "checked"), "✓ checked"},
		{Badge(StatusWarn, "no copy yet"), "! no copy yet"},
		{Took(500 * time.Millisecond), ""},
		{Took(3 * time.Second), "  3s"},
	} {
		if plain(test.got) != test.want {
			t.Errorf("got %q, want %q", plain(test.got), test.want)
		}
	}
}
