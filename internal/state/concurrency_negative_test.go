package state

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
)

func seedStoreCaches(s *Store, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cloud = cached[CloudView]{
		at: now,
		value: CloudView{
			SignedIn: true,
			Mail:     "owner@example.com",
			Plan:     "Pro",
			Servers:  []CloudServerView{{Name: "prod", Cloud: true, OK: true}},
		},
	}
	s.serverTop["prod"] = cached[ServerTopView]{
		at: now,
		value: ServerTopView{
			Server: "prod",
			CPU:    14.5,
			CPUs:   4,
			Apps:   []AppTopView{{Name: "shop", Containers: 1, CPU: 2.5}},
		},
	}
	s.serverHistory["prod"] = cached[[]HistoryEntryView]{
		at: now,
		value: []HistoryEntryView{
			{ID: 1, Server: "prod", At: now, Ago: "just now", Who: "ada", App: "shop", Action: "deploy", OK: true},
		},
	}
	s.appSettings["prod/shop"] = cached[AppSettings]{
		at: now,
		value: AppSettings{
			Password: PasswordView{Enabled: true, User: "admin"},
			Follow:   FollowView{Repo: "org/shop", Branch: "main"},
			Preview: &PreviewView{
				Domain: "preview.example.com",
				Items:  []PreviewItemView{{App: "shop-pr-1", Branch: "feat", Running: true}},
			},
			Networks: []NetworkView{{Name: "shared"}},
			Errors:   []string{"minor warning"},
		},
	}
}

func TestStoreConcurrentReadsAndInvalidateAreRaceFree(t *testing.T) {
	now := time.Now()
	store := NewStore(Options{
		Servers: func() ([]string, error) { return []string{"prod"}, nil },
		Status: func(context.Context, string) (daemon.Status, error) {
			return daemon.Status{
				Name: "prod",
				Apps: []daemon.AppStatus{
					{Name: "shop", Deploy: 2, Running: true},
				},
			}, nil
		},
	})
	store.Overview(context.Background(), false, true)
	seedStoreCaches(store, now)

	const workers = 10
	const iterations = 40
	var wg sync.WaitGroup
	for id := range workers {
		wg.Go(func() {
			for step := range iterations {
				_, _ = store.CachedOverview(false)
				_, _ = store.CachedOverview(true)
				_, _ = store.CachedCloud()
				if top, ok := store.CachedServerTop("prod"); ok && len(top.Apps) > 0 {
					top.Apps[0].Name = "mutated"
				}
				if hist, ok := store.CachedServerHistory("prod"); ok && len(hist) > 0 {
					hist[0].Action = "mutated"
				}
				if settings, ok := store.CachedAppSettings("prod", "shop"); ok && settings.Preview != nil {
					settings.Preview.Domain = "mutated"
				}
				kind, clears := PendingChangeFor([]string{"env", "set"})
				if kind != "env" || clears {
					t.Errorf("PendingChangeFor(env set) = (%q, %v), want (env, false)", kind, clears)
				}
				kind, clears = PendingChangeFor([]string{"app", "restart"})
				if kind != "" || !clears {
					t.Errorf("PendingChangeFor(app restart) = (%q, %v), want (\"\", true)", kind, clears)
				}
				switch (id + step) % 4 {
				case 0:
					store.Invalidate()
				case 1:
					store.RecordPendingChange("prod", "shop", "env")
				case 2:
					store.ClearPendingChanges("prod", "shop")
				default:
					seedStoreCaches(store, now)
					store.Overview(context.Background(), false, true)
				}
			}
		})
	}
	wg.Wait()

	for _, tc := range []struct {
		words  []string
		kind   string
		clears bool
	}{
		{nil, "", false},
		{[]string{"env"}, "", false},
		{[]string{"domain", "add"}, "domains", false},
		{[]string{"password", "rm"}, "password", false},
		{[]string{"app", "rm"}, "", true},
		{[]string{"server", "status"}, "", false},
	} {
		kind, clears := PendingChangeFor(tc.words)
		if kind != tc.kind || clears != tc.clears {
			t.Errorf("PendingChangeFor(%v) = (%q, %v), want (%q, %v)", tc.words, kind, clears, tc.kind, tc.clears)
		}
	}
}

func TestParseCloudHandlesMalformedAndEmptyPayloadsSafely(t *testing.T) {
	ctx := context.Background()

	noBin := ParseCloud(ctx, "")
	if noBin.SignedIn || noBin.Error == "" {
		t.Fatalf("ParseCloud(\"\") = %+v, want signed out with error", noBin)
	}

	errorCases := []struct {
		name   string
		script string
	}{
		{"empty_stdout", `printf ''`},
		{"malformed_json", `printf '{broken'`},
		{"wrong_type", `printf '[]'`},
		{"nonzero_exit", `echo "boom" >&2; exit 1`},
	}
	for _, tc := range errorCases {
		bin := writeFakeBinary(t, tc.script)
		view := ParseCloud(ctx, bin)
		if view.SignedIn || view.Error == "" {
			t.Errorf("%s: got %+v, want signed out with error", tc.name, view)
		}
		if view.Outages == nil || view.Backups == nil || view.StatusPages == nil || view.Heartbeats == nil {
			t.Errorf("%s: expected non-nil default slices, got %+v", tc.name, view)
		}
	}

	signedOutBin := writeFakeBinary(t, `printf '{}'`)
	signedOut := ParseCloud(ctx, signedOutBin)
	if signedOut.SignedIn || signedOut.Error != "" || !strings.Contains(signedOut.Message, "Not signed in") {
		t.Fatalf("empty object = %+v, want clean signed-out view", signedOut)
	}

	nullFieldsBin := writeFakeBinary(t, `printf '{"servers":null,"cloud":null}'`)
	nullFields := ParseCloud(ctx, nullFieldsBin)
	if nullFields.SignedIn || nullFields.Error != "" || len(nullFields.Servers) != 0 {
		t.Fatalf("null fields = %+v, want clean signed-out view", nullFields)
	}

	emptyCloudBin := writeFakeBinary(t, `printf '{"cloud":{}}'`)
	emptyCloud := ParseCloud(ctx, emptyCloudBin)
	if !emptyCloud.SignedIn || emptyCloud.Error != "" {
		t.Fatalf("empty cloud = %+v, want signed in without error", emptyCloud)
	}
	if len(emptyCloud.Servers) != 0 || len(emptyCloud.Outages) != 0 || len(emptyCloud.StatusPages) != 0 || len(emptyCloud.Heartbeats) != 0 {
		t.Fatalf("empty cloud slices not empty: %+v", emptyCloud)
	}

	partialBin := writeFakeBinary(t, `cat <<'EOF'
{
  "servers": [{"server": "edge"}],
  "cloud": {
    "storage": 512,
    "storage_limit": 2048,
    "servers": [
      {
        "name": "prod",
        "domains": [{"name": "app.example.com"}]
      }
    ],
    "outages": [
      {"server": "prod", "started_at": "0001-01-01T00:00:00Z", "active": false},
      {"server": "prod", "domain": "app.example.com", "started_at": "0001-01-01T00:00:00Z", "active": true}
    ],
    "status_pages": [
      {"slug": "", "title": "", "enabled": false}
    ],
    "heartbeats": [
      {"name": "zero-ts", "every_seconds": 0, "grace_seconds": 0, "last_ping": "0001-01-01T00:00:00Z", "down_since": "0001-01-01T00:00:00Z", "down": false}
    ]
  }
}
EOF`)
	partial := ParseCloud(ctx, partialBin)
	if !partial.SignedIn || partial.Error != "" {
		t.Fatalf("partial payload = %+v", partial)
	}
	if partial.StorageBytes != 512 || partial.StorageLimitBytes != 2048 {
		t.Fatalf("storage fallback = (%d, %d), want (512, 2048)", partial.StorageBytes, partial.StorageLimitBytes)
	}
	if len(partial.Servers) != 2 || len(partial.Servers[1].Domains) != 1 || partial.Servers[1].Domains[0].Uptime != nil {
		t.Fatalf("partial servers = %+v", partial.Servers)
	}
	if len(partial.Outages) != 2 || !partial.Outages[0].Active || partial.Outages[1].Active {
		t.Fatalf("outages active-first ordering broken: %+v", partial.Outages)
	}
	if len(partial.StatusPages) != 1 || partial.StatusPages[0].URL != "" {
		t.Fatalf("empty slug status page = %+v, want empty URL", partial.StatusPages)
	}
	if len(partial.Heartbeats) != 1 || partial.Heartbeats[0].State != "waiting" || partial.Heartbeats[0].LastPing != nil || partial.Heartbeats[0].DownSince != nil {
		t.Fatalf("zero-timestamp heartbeat = %+v, want waiting with nil timestamps", partial.Heartbeats)
	}
}

func TestStateDisplayHelpersHandleEdgeCases(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		origin, catalog, version, want string
	}{
		{"", "", "", "laptop"},
		{"", "umami", "", "catalog · umami"},
		{"catalog", "umami", "2.15", "catalog · umami 2.15"},
		{"follows main", "umami", "2.15", "follows main"},
		{"laptop", "", "1.0", "laptop"},
	} {
		if got := AppSourceLabel(tc.origin, tc.catalog, tc.version); got != tc.want {
			t.Errorf("AppSourceLabel(%q, %q, %q) = %q, want %q", tc.origin, tc.catalog, tc.version, got, tc.want)
		}
	}

	for _, tc := range []struct {
		in   FollowView
		want string
	}{
		{FollowView{}, "off"},
		{FollowView{Path: "apps/web"}, "off"},
		{FollowView{Repo: "org/shop"}, "org/shop"},
		{FollowView{Repo: "org/shop", Branch: "main"}, "main · org/shop"},
		{FollowView{Repo: "org/shop", Branch: "main", Path: "apps/web"}, "main · org/shop (apps/web)"},
		{FollowView{Image: "ghcr.io/org/shop:v1", Repo: "org/shop", Branch: "main"}, "ghcr.io/org/shop:v1"},
		{FollowView{Image: "ghcr.io/org/shop:v1", Path: "apps/web"}, "ghcr.io/org/shop:v1 (apps/web)"},
	} {
		if got := FollowLabel(tc.in); got != tc.want {
			t.Errorf("FollowLabel(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	for _, tc := range []struct {
		in        CloudView
		wantLabel string
		wantShort string
	}{
		{CloudView{}, "active", "active"},
		{CloudView{Status: "paid"}, "paid", "active"},
		{CloudView{Plan: "Pro", Status: "paid"}, "Pro", "Pro"},
		{CloudView{TrialDaysLeft: 14, Plan: "Pro"}, "Trial, 14 days left", "14d trial"},
		{CloudView{TrialDaysLeft: -5}, "active", "active"},
	} {
		if got := CloudPlanLabel(tc.in); got != tc.wantLabel {
			t.Errorf("CloudPlanLabel(%+v) = %q, want %q", tc.in, got, tc.wantLabel)
		}
		if got := CloudPlanShort(tc.in); got != tc.wantShort {
			t.Errorf("CloudPlanShort(%+v) = %q, want %q", tc.in, got, tc.wantShort)
		}
	}

	for _, tc := range []struct {
		server, domain, want string
	}{
		{"", "", ""},
		{"prod", "", "prod"},
		{"prod", "shop.example.com", "shop.example.com (prod)"},
		{"", "shop.example.com", "shop.example.com ()"},
	} {
		if got := CloudOutageTarget(tc.server, tc.domain); got != tc.want {
			t.Errorf("CloudOutageTarget(%q, %q) = %q, want %q", tc.server, tc.domain, got, tc.want)
		}
	}

	if got := HeartbeatState(time.Time{}, false); got != "waiting" {
		t.Errorf("HeartbeatState(zero, false) = %q, want waiting", got)
	}
	if got := HeartbeatState(time.Time{}, true); got != "overdue" {
		t.Errorf("HeartbeatState(zero, true) = %q, want overdue", got)
	}
	if got := HeartbeatState(now, false); got != "ok" {
		t.Errorf("HeartbeatState(now, false) = %q, want ok", got)
	}
	if got := HeartbeatState(now, true); got != "overdue" {
		t.Errorf("HeartbeatState(now, true) = %q, want overdue", got)
	}

	if got := OutageTime(time.Time{}, time.Time{}, now); got != "" {
		t.Errorf("OutageTime(zero, zero) = %q, want empty", got)
	}
	if got := OutageTime(time.Time{}, now, now); got != "" {
		t.Errorf("OutageTime(zero, now) = %q, want empty", got)
	}
	if got := OutageTime(now.Add(10*time.Minute), time.Time{}, now); got != "just now" {
		t.Errorf("OutageTime(future, zero) = %q, want just now", got)
	}
	if got := OutageTime(now.Add(-time.Hour), now.Add(-2*time.Hour), now); got != "0ms · 2h ago" {
		t.Errorf("OutageTime(inverted) = %q, want 0ms · 2h ago", got)
	}
	if got := OutageTime(now.Add(-400*24*time.Hour), now.Add(-100*24*time.Hour), now); got == "" {
		t.Errorf("OutageTime(extreme) returned empty string")
	}

	if got := FormatUptime(nil); got != "" {
		t.Errorf("FormatUptime(nil) = %q, want empty", got)
	}
	if got := FormatUptime(&CloudUptimeView{}); got != "0.00%" {
		t.Errorf("FormatUptime(zero) = %q, want 0.00%%", got)
	}
	if got := FormatUptime(&CloudUptimeView{D30: 100}); got != "100.00%" {
		t.Errorf("FormatUptime(100) = %q, want 100.00%%", got)
	}
	if got := FormatUptimeWindows(nil); got != "" {
		t.Errorf("FormatUptimeWindows(nil) = %q, want empty", got)
	}
	wantZeroWin := "24h 0.00% · 7d 0.00% · 30d 0.00% · 90d 0.00%"
	if got := FormatUptimeWindows(&CloudUptimeView{}); got != wantZeroWin {
		t.Errorf("FormatUptimeWindows(zero) = %q, want %q", got, wantZeroWin)
	}
}
