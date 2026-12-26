package human

import (
	"testing"
	"time"
)

func TestAgo(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		t    time.Time
		want string
	}{
		{now.Add(-10 * time.Second), "just now"},
		{now.Add(-59 * time.Second), "just now"},
		{now.Add(-time.Minute), "1m ago"},
		{now.Add(-45 * time.Minute), "45m ago"},
		{now.Add(-time.Hour), "1h ago"},
		{now.Add(-47 * time.Hour), "47h ago"},
		{now.Add(-48 * time.Hour), "2d ago"},
		{now.Add(-59 * 24 * time.Hour), "59d ago"},
		{now.Add(-60 * 24 * time.Hour), "Apr 16, 2026"},
	}
	for _, tc := range cases {
		if got := Ago(tc.t, now); got != tc.want {
			t.Errorf("Ago(%v, %v) = %q, want %q", tc.t, now, got, tc.want)
		}
	}
}

func TestDateAndDay(t *testing.T) {
	loc := time.FixedZone("UTC+2", 2*3600)
	ts := time.Date(2026, 3, 5, 16, 30, 0, 0, loc)
	if got := Date(ts); got != "Mar 5, 2026, 14:30 UTC" {
		t.Errorf("Date() = %q, want %q", got, "Mar 5, 2026, 14:30 UTC")
	}
	if got := Day(ts); got != "Mar 5, 2026" {
		t.Errorf("Day() = %q, want %q", got, "Mar 5, 2026")
	}
}

func TestSize(t *testing.T) {
	cases := []struct {
		bytes float64
		want  string
	}{
		{0, "0 B"},
		{512, "512 B"},
		{1024, "1.0 KB"},
		{1536, "1.5 KB"},
		{10 * 1024, "10 KB"},
		{2.5 * 1024 * 1024, "2.5 MB"},
		{12 * 1024 * 1024 * 1024, "12 GB"},
		{1024 * 1024 * 1024 * 1024, "1.0 TB"},
		{2 * 1024 * 1024 * 1024 * 1024 * 1024, "2.0 PB"},
	}
	for _, tc := range cases {
		if got := Size(tc.bytes); got != tc.want {
			t.Errorf("Size(%v) = %q, want %q", tc.bytes, got, tc.want)
		}
	}
}

func TestDiskSize(t *testing.T) {
	cases := []struct {
		bytes int64
		want  string
	}{
		{-100, "–"},
		{0, "–"},
		{512, "512 B"},
		{1024, "1.0 KB"},
		{2 << 20, "2.0 MB"},
	}
	for _, tc := range cases {
		if got := DiskSize(tc.bytes); got != tc.want {
			t.Errorf("DiskSize(%d) = %q, want %q", tc.bytes, got, tc.want)
		}
	}
}

func TestUsageLevel(t *testing.T) {
	cases := []struct {
		pct  float64
		want int
	}{
		{-1, 0},
		{0, 0},
		{74.9, 0},
		{75, 1},
		{89.9, 1},
		{90, 2},
		{100, 2},
	}
	for _, tc := range cases {
		if got := UsageLevel(tc.pct); got != tc.want {
			t.Errorf("UsageLevel(%v) = %d, want %d", tc.pct, got, tc.want)
		}
	}
}

func TestDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-5 * time.Second, "0ms"},
		{0, "0ms"},
		{250 * time.Millisecond, "250ms"},
		{time.Second, "1s"},
		{45 * time.Second, "45s"},
		{time.Minute, "1m"},
		{90 * time.Second, "1m 30s"},
		{time.Hour, "1h"},
		{90 * time.Minute, "1h 30m"},
		{47 * time.Hour, "47h"},
		{48 * time.Hour, "2d"},
		{50 * time.Hour, "2d 2h"},
	}
	for _, tc := range cases {
		if got := Duration(tc.d); got != tc.want {
			t.Errorf("Duration(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestEvery(t *testing.T) {
	cases := []struct {
		seconds int
		want    string
	}{
		{-10, ""},
		{0, ""},
		{1, "1s"},
		{45, "45s"},
		{60, "1m"},
		{90, "1m30s"},
		{300, "5m"},
		{3600, "1h"},
		{3660, "1h1m"},
		{3661, "1h1m1s"},
		{86400, "1d"},
		{90000, "1d1h"},
		{172800, "2d"},
	}
	for _, tc := range cases {
		if got := Every(tc.seconds); got != tc.want {
			t.Errorf("Every(%d) = %q, want %q", tc.seconds, got, tc.want)
		}
	}
}

func TestHeartbeatSchedule(t *testing.T) {
	cases := []struct {
		every int
		grace int
		want  string
	}{
		{3600, 300, "1h (+5m)"},
		{86400, 0, "1d"},
		{86400, -5, "1d"},
		{90, 30, "1m30s (+30s)"},
		{0, 300, ""},
		{0, 0, ""},
	}
	for _, tc := range cases {
		if got := HeartbeatSchedule(tc.every, tc.grace); got != tc.want {
			t.Errorf("HeartbeatSchedule(%d, %d) = %q, want %q", tc.every, tc.grace, got, tc.want)
		}
	}
}

func TestPercentAndUptime(t *testing.T) {
	percentCases := []struct {
		v    float64
		want string
	}{
		{0, "0.0%"},
		{12.34, "12.3%"},
		{99.96, "100.0%"},
		{100, "100.0%"},
	}
	for _, tc := range percentCases {
		if got := Percent(tc.v); got != tc.want {
			t.Errorf("Percent(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}

	uptimeCases := []struct {
		v    float64
		want string
	}{
		{0, "0.00%"},
		{99.98, "99.98%"},
		{99.984, "99.98%"},
		{100, "100.00%"},
	}
	for _, tc := range uptimeCases {
		if got := Uptime(tc.v); got != tc.want {
			t.Errorf("Uptime(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestLoad(t *testing.T) {
	cases := []struct {
		load1 float64
		cpus  int
		want  string
	}{
		{0, 0, "0.00"},
		{0, 2, "0.00 / 2"},
		{0.42, 4, "0.42 / 4"},
		{0.42, 0, "0.42"},
		{1.5, -1, "1.50"},
	}
	for _, tc := range cases {
		if got := Load(tc.load1, tc.cpus); got != tc.want {
			t.Errorf("Load(%v, %d) = %q, want %q", tc.load1, tc.cpus, got, tc.want)
		}
	}
}

func TestUsage(t *testing.T) {
	cases := []struct {
		used  int64
		total int64
		pct   float64
		want  string
	}{
		{0, 0, 0, "-"},
		{100, -1, 0, "-"},
		{2 << 30, 8 << 30, 25.0, "2.0 GB / 8.0 GB (25.0%)"},
		{1 << 30, 4 << 30, 25.4, "1.0 GB / 4.0 GB (25.4%)"},
	}
	for _, tc := range cases {
		if got := Usage(tc.used, tc.total, tc.pct); got != tc.want {
			t.Errorf("Usage(%d, %d, %v) = %q, want %q", tc.used, tc.total, tc.pct, got, tc.want)
		}
	}
}

func TestAppMem(t *testing.T) {
	cases := []struct {
		used  int64
		limit int64
		pct   float64
		want  string
	}{
		{0, 0, 0, "-"},
		{-5, 0, 0, "-"},
		{256 << 20, 0, 0, "256 MB"},
		{128 << 20, 1 << 30, 12.5, "128 MB / 1.0 GB (12.5%)"},
	}
	for _, tc := range cases {
		if got := AppMem(tc.used, tc.limit, tc.pct); got != tc.want {
			t.Errorf("AppMem(%d, %d, %v) = %q, want %q", tc.used, tc.limit, tc.pct, got, tc.want)
		}
	}
}

func TestCount(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0"},
		{42, "42"},
		{999, "999"},
		{1000, "1,000"},
		{1234567, "1,234,567"},
		{-1000, "-1,000"},
		{-1234567, "-1,234,567"},
	}
	for _, tc := range cases {
		if got := Count(tc.n); got != tc.want {
			t.Errorf("Count(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestCounted(t *testing.T) {
	if got := Counted(0, "app", "apps"); got != "0 apps" {
		t.Errorf("Counted(0) = %q, want %q", got, "0 apps")
	}
	if got := Counted(1, "app", "apps"); got != "1 app" {
		t.Errorf("Counted(1) = %q, want %q", got, "1 app")
	}
	if got := Counted(int64(3), "server", "servers"); got != "3 servers" {
		t.Errorf("Counted(3) = %q, want %q", got, "3 servers")
	}
}

func TestSentenceAndPeriod(t *testing.T) {
	sentenceCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"hello world", "Hello world."},
		{"already done.", "Already done."},
		{"ready?", "Ready?"},
		{"alert!", "Alert!"},
	}
	for _, tc := range sentenceCases {
		if got := Sentence(tc.in); got != tc.want {
			t.Errorf("Sentence(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	periodCases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"  hello  ", "hello."},
		{"done.", "done."},
		{"why?", "why?"},
		{"stop!", "stop!"},
	}
	for _, tc := range periodCases {
		if got := Period(tc.in); got != tc.want {
			t.Errorf("Period(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
