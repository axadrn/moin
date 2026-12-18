package human

import (
	"testing"
	"time"
)

func TestDates(t *testing.T) {
	berlin := time.FixedZone("CET", 3600)
	now := time.Date(2026, 11, 30, 9, 13, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, got, want string
	}{
		{"date", Date(now), "Nov 30, 2026, 09:13 UTC"},
		{"date in another zone", Date(now.In(berlin)), "Nov 30, 2026, 09:13 UTC"},
		{"day", Day(now), "Nov 30, 2026"},
		{"day across midnight", Day(time.Date(2026, 12, 1, 0, 30, 0, 0, berlin)), "Nov 30, 2026"},
		{"single digit day", Day(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)), "Dec 3, 2026"},
		{"recent", Ago(now.Add(-2*time.Minute), now), "2m ago"},
		{"long ago", Ago(now.AddDate(0, -3, 0), now), "Aug 30, 2026"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
