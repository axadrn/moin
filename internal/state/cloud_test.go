package state

import (
	"testing"
	"time"
)

func TestGroupCloudDomainsMergesWWWAndSurfacesFailure(t *testing.T) {
	domains := []CloudDomainView{
		{Name: "www.example.com", OK: true, StatusCode: 200, Checked: "10s ago"},
		{Name: "example.com", OK: true, StatusCode: 200, Checked: "12s ago"},
		{Name: "broken.example.com", OK: true, StatusCode: 200, Checked: "8s ago"},
		{Name: "www.broken.example.com", OK: false, StatusCode: 502, Checked: "5s ago"},
		{Name: "www.only.example.com", OK: true, StatusCode: 200, Checked: "15s ago"},
	}

	got := GroupCloudDomains(domains)
	if len(got) != 3 {
		t.Fatalf("len(got) = %d, want 3 (%+v)", len(got), got)
	}

	if got[0].Name != "example.com" || !got[0].HasWWW || !got[0].OK {
		t.Fatalf("got[0] = %+v, want example.com with HasWWW=true OK=true", got[0])
	}
	if got[1].Name != "broken.example.com" || !got[1].HasWWW || got[1].OK {
		t.Fatalf("got[1] = %+v, want broken.example.com with HasWWW=true OK=false", got[1])
	}
	if got[1].Note != "www: HTTP 502 · 5s ago" {
		t.Fatalf("got[1].Note = %q, want %q", got[1].Note, "www: HTTP 502 · 5s ago")
	}
	if got[2].Name != "www.only.example.com" || got[2].HasWWW || !got[2].OK {
		t.Fatalf("got[2] = %+v, want orphan www.only.example.com", got[2])
	}

	if summary := CloudDomainSummary(domains); summary != "1 down · 3 sites" {
		t.Fatalf("CloudDomainSummary = %q, want %q", summary, "1 down · 3 sites")
	}
}

func TestCountCloudBackupApps(t *testing.T) {
	backups := []CloudBackupView{
		{Server: "prod-01", App: "crm", Database: "postgres"},
		{Server: "prod-01", App: "crm", Database: "postgres"},
		{Server: "prod-01", App: "umami", Database: "postgres"},
		{Server: "prod-02", App: "crm", Database: "postgres"},
	}
	if got := CountCloudBackupApps(backups); got != 3 {
		t.Fatalf("CountCloudBackupApps = %d, want 3", got)
	}
}

func TestUptimeFormattingAndGrouping(t *testing.T) {
	if got := FormatUptime(nil); got != "" {
		t.Fatalf("FormatUptime(nil) = %q, want empty", got)
	}
	if got := FormatUptimeWindows(nil); got != "" {
		t.Fatalf("FormatUptimeWindows(nil) = %q, want empty", got)
	}
	u := &CloudUptimeView{H24: 100, D7: 99.98, D30: 99.95, D90: 99.90}
	if got := FormatUptime(u); got != "99.95%" {
		t.Fatalf("FormatUptime = %q, want 99.95%%", got)
	}
	wantWin := "24h 100.00% · 7d 99.98% · 30d 99.95% · 90d 99.90%"
	if got := FormatUptimeWindows(u); got != wantWin {
		t.Fatalf("FormatUptimeWindows = %q, want %q", got, wantWin)
	}

	grouped := GroupCloudDomains([]CloudDomainView{
		{Name: "shop.example.com", OK: true, Uptime: u},
		{Name: "www.shop.example.com", OK: true},
		{Name: "api.example.com", OK: true},
		{Name: "www.api.example.com", OK: true, Uptime: &CloudUptimeView{D30: 99.5}},
	})
	if len(grouped) != 2 {
		t.Fatalf("len(grouped) = %d, want 2", len(grouped))
	}
	if grouped[0].Uptime == nil || grouped[0].Uptime.D30 != 99.95 {
		t.Fatalf("grouped[0].Uptime = %+v, want 99.95", grouped[0].Uptime)
	}
	if grouped[1].Uptime == nil || grouped[1].Uptime.D30 != 99.5 {
		t.Fatalf("grouped[1].Uptime = %+v, want 99.5", grouped[1].Uptime)
	}
}

func TestHeartbeatState(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	if got := HeartbeatState(now, false); got != "ok" {
		t.Errorf("HeartbeatState(now, false) = %q, want ok", got)
	}
	if got := HeartbeatState(time.Time{}, false); got != "waiting" {
		t.Errorf("HeartbeatState(zero, false) = %q, want waiting", got)
	}
	if got := HeartbeatState(now, true); got != "overdue" {
		t.Errorf("HeartbeatState(now, true) = %q, want overdue", got)
	}
	if got := HeartbeatState(time.Time{}, true); got != "overdue" {
		t.Errorf("HeartbeatState(zero, true) = %q, want overdue", got)
	}
}

func TestOutageTime(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	started := now.Add(-2 * time.Hour)
	ended := now.Add(-90 * time.Minute)
	if got := OutageTime(time.Time{}, time.Time{}, now); got != "" {
		t.Errorf("OutageTime(zero) = %q, want empty", got)
	}
	if got := OutageTime(started, time.Time{}, now); got != "2h ago" {
		t.Errorf("OutageTime(active) = %q, want 2h ago", got)
	}
	if got := OutageTime(started, ended, now); got != "30m · 1h ago" {
		t.Errorf("OutageTime(resolved) = %q, want 30m · 1h ago", got)
	}
}

func TestCloudPlanLabelTrialDays(t *testing.T) {
	if got := CloudPlanLabel(CloudView{TrialDaysLeft: 1}); got != "Trial, 1 day left" {
		t.Errorf("CloudPlanLabel(1) = %q, want %q", got, "Trial, 1 day left")
	}
	if got := CloudPlanLabel(CloudView{TrialDaysLeft: 14}); got != "Trial, 14 days left" {
		t.Errorf("CloudPlanLabel(14) = %q, want %q", got, "Trial, 14 days left")
	}
}

func TestCloudDomainSummarySingularPlural(t *testing.T) {
	cases := []struct {
		name    string
		domains []CloudDomainView
		want    string
	}{
		{"empty", nil, "no sites"},
		{"one up", []CloudDomainView{{Name: "a.example.com", OK: true}}, "1 site up"},
		{"two up", []CloudDomainView{{Name: "a.example.com", OK: true}, {Name: "b.example.com", OK: true}}, "2 sites up"},
		{"one down of one", []CloudDomainView{{Name: "a.example.com", OK: false}}, "1 down · 1 site"},
		{"one down of two", []CloudDomainView{{Name: "a.example.com", OK: false}, {Name: "b.example.com", OK: true}}, "1 down · 2 sites"},
	}
	for _, tc := range cases {
		if got := CloudDomainSummary(tc.domains); got != tc.want {
			t.Errorf("%s: CloudDomainSummary = %q, want %q", tc.name, got, tc.want)
		}
	}
}
