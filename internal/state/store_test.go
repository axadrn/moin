package state

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/protocol"
)

func TestPendingChangesRecordMergeAndClear(t *testing.T) {
	store := NewStore(Options{
		Servers: func() ([]string, error) { return []string{"prod"}, nil },
		Status: func(context.Context, string) (daemon.Status, error) {
			return daemon.Status{
				Name: "prod",
				Apps: []daemon.AppStatus{
					{Name: "shop", Deploy: 3, Running: true},
				},
			}, nil
		},
	})

	store.RecordPendingChange("prod", "shop", "env")
	store.RecordPendingChange("prod", "shop", "env")
	store.RecordPendingChange("prod", "shop", "domains")
	store.RecordPendingChange("prod", "shop", "password")

	ov := store.Overview(context.Background(), false, true)
	if len(ov.Apps) != 1 {
		t.Fatalf("apps = %d, want 1", len(ov.Apps))
	}
	app := ov.Apps[0]
	if !app.NeedsRestart || app.PendingCount != 4 {
		t.Fatalf("pending = (%v, %d), want (true, 4)", app.NeedsRestart, app.PendingCount)
	}
	if got := app.PendingSummary(); got != "4 pending changes (env, domains, password)" {
		t.Fatalf("summary = %q, want %q", got, "4 pending changes (env, domains, password)")
	}

	store.ClearPendingChanges("prod", "shop")
	ov = store.Overview(context.Background(), false, true)
	if ov.Apps[0].NeedsRestart || ov.Apps[0].PendingCount != 0 || ov.Apps[0].PendingSummary() != "" {
		t.Fatalf("expected cleared pending state, got %+v", ov.Apps[0])
	}
}

func TestPendingSummaryFallbackForLegacyNeedsRestart(t *testing.T) {
	app := AppView{NeedsRestart: true}
	if got := app.PendingSummary(); got != "1 pending change (env)" {
		t.Fatalf("summary = %q, want %q", got, "1 pending change (env)")
	}
}

func TestServerBucketCacheAndInvalidate(t *testing.T) {
	calls := 0
	store := NewStore(Options{
		Bucket: func(context.Context, string) (daemon.BucketCheck, *daemon.BackupKey, error) {
			calls++
			return daemon.BucketCheck{
				Cloud: true,
				Bucket: &daemon.Bucket{
					Bucket:   "my-bucket",
					Endpoint: "https://s3.example.com",
					Locked:   true,
				},
			}, &daemon.BackupKey{Public: "pub-key", Confirmed: true}, nil
		},
	})

	if _, ok := store.CachedServerBucket("prod"); ok {
		t.Fatal("expected cold cache before first fetch")
	}
	bv, err := store.ServerBucket(context.Background(), "prod", false)
	if err != nil {
		t.Fatalf("ServerBucket error: %v", err)
	}
	if bv.Name != "my-bucket" || !bv.Cloud || !bv.Locked || !bv.KeyConfirmed || bv.KeyPublic != "pub-key" {
		t.Fatalf("unexpected bucket view: %+v", bv)
	}
	if _, ok := store.CachedServerBucket("prod"); !ok {
		t.Fatal("expected warm cache after fetch")
	}
	if _, err := store.ServerBucket(context.Background(), "prod", false); err != nil {
		t.Fatalf("cached ServerBucket error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	store.Invalidate()
	if _, ok := store.CachedServerBucket("prod"); ok {
		t.Fatal("expected cold cache after Invalidate")
	}
}

func TestPendingChangesAutoClearsWhenDeployAdvances(t *testing.T) {
	deploy := 3
	store := NewStore(Options{
		Servers: func() ([]string, error) { return []string{"prod"}, nil },
		Status: func(context.Context, string) (daemon.Status, error) {
			return daemon.Status{
				Name: "prod",
				Apps: []daemon.AppStatus{
					{Name: "shop", Deploy: deploy, Running: true},
				},
			}, nil
		},
	})

	ov := store.Overview(context.Background(), false, true)
	if len(ov.Apps) != 1 || ov.Apps[0].Deploy != 3 {
		t.Fatalf("initial overview = %+v", ov.Apps)
	}

	store.Invalidate()
	store.RecordPendingChange("prod", "shop", "env")

	ov = store.Overview(context.Background(), false, true)
	if !ov.Apps[0].NeedsRestart || ov.Apps[0].PendingCount != 1 {
		t.Fatalf("expected pending before deploy advances, got %+v", ov.Apps[0])
	}

	deploy = 4
	ov = store.Overview(context.Background(), false, true)
	if ov.Apps[0].NeedsRestart || ov.Apps[0].PendingCount != 0 || ov.Apps[0].PendingSummary() != "" {
		t.Fatalf("expected pendingChanges to auto-clear when deploy advances to 4, got %+v", ov.Apps[0])
	}
}

func TestAppViewFromStatusOriginAndPreviewOf(t *testing.T) {
	v := AppViewFromStatus("prod", daemon.AppStatus{
		Name:      "shop-feat-a",
		Deploy:    2,
		Running:   true,
		Origin:    "github.com/org/shop",
		PreviewOf: "shop",
	})
	if v.Origin != "github.com/org/shop" || v.PreviewOf != "shop" {
		t.Fatalf("AppView = %+v", v)
	}
}

func writeFakeBinary(t *testing.T, script string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-cli")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestParseCloudUptimeStatusPagesAndHeartbeats(t *testing.T) {
	pingAt := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	downAt := time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)
	bin := writeFakeBinary(t, `cat <<'EOF'
{
  "servers": [{"server": "prod", "cloud": true}],
  "cloud": {
    "mail": "ada@example.com",
    "status": "paid",
    "plan": "Paid",
    "servers": [
      {
        "name": "prod",
        "ok": true,
        "domains": [
          {
            "name": "shop.example.com",
            "state": "up",
            "ok": true,
            "status_code": 200,
            "uptime": {"24h": 100, "7d": 99.98, "30d": 99.95, "90d": 99.90}
          }
        ]
      }
    ],
    "outages": [],
    "backups": [],
    "status_pages": [
      {"slug": "shop-status", "title": "Shop Status", "domains": ["shop.example.com"], "enabled": true}
    ],
    "heartbeats": [
      {"name": "nightly", "every_seconds": 86400, "grace_seconds": 300, "last_ping": "2026-12-25T10:00:00Z", "down": false},
      {"name": "hourly", "every_seconds": 3600, "grace_seconds": 300, "down": false},
      {"name": "billing", "every_seconds": 3600, "grace_seconds": 300, "last_ping": "2026-12-25T10:00:00Z", "down": true, "down_since": "2026-12-25T11:00:00Z"}
    ]
  }
}
EOF`)

	view := ParseCloud(context.Background(), bin)
	if !view.SignedIn || view.Error != "" {
		t.Fatalf("ParseCloud failed: %+v", view)
	}
	if len(view.Servers) != 1 || len(view.Servers[0].Domains) != 1 || view.Servers[0].Domains[0].Uptime == nil {
		t.Fatalf("domains = %+v", view.Servers)
	}
	u := view.Servers[0].Domains[0].Uptime
	if u.H24 != 100 || u.D7 != 99.98 || u.D30 != 99.95 || u.D90 != 99.90 {
		t.Fatalf("uptime = %+v", u)
	}
	if len(view.StatusPages) != 1 {
		t.Fatalf("status_pages = %+v", view.StatusPages)
	}
	sp := view.StatusPages[0]
	if sp.Slug != "shop-status" || sp.Title != "Shop Status" || !sp.Enabled || len(sp.Domains) != 1 {
		t.Fatalf("status_page = %+v", sp)
	}
	if sp.URL != "https://status."+build.Name+".run/shop-status" {
		t.Fatalf("status_page URL = %q", sp.URL)
	}
	if len(view.Heartbeats) != 3 {
		t.Fatalf("heartbeats = %+v", view.Heartbeats)
	}
	if view.Heartbeats[0].State != "ok" || view.Heartbeats[0].LastPing == nil || !view.Heartbeats[0].LastPing.Equal(pingAt) || view.Heartbeats[0].DownSince != nil {
		t.Fatalf("hb[0] = %+v", view.Heartbeats[0])
	}
	if view.Heartbeats[1].State != "waiting" || view.Heartbeats[1].LastPing != nil {
		t.Fatalf("hb[1] = %+v", view.Heartbeats[1])
	}
	if view.Heartbeats[2].State != "overdue" || view.Heartbeats[2].DownSince == nil || !view.Heartbeats[2].DownSince.Equal(downAt) {
		t.Fatalf("hb[2] = %+v", view.Heartbeats[2])
	}
}

func TestStoreTopHistorySettingsAndBackups(t *testing.T) {
	bin := writeFakeBinary(t, `case "$1" in
  top)
    printf '[{"server":"prod","at":"2026-12-25T12:00:00Z","cpu":12.5,"cpus":4,"load1":0.4,"mem_used":1024,"mem_total":4096,"mem_percent":25,"disk_used":2048,"disk_total":8192,"disk_percent":25,"apps":[{"name":"shop","containers":2,"cpu":5.5,"mem_used":512,"mem_limit":4096,"mem_percent":12.5,"disk_used":1024}]}]'
    ;;
  history)
    printf '[{"server":"prod","id":7,"at":"2026-12-25T11:55:00Z","who":"ada","app":"shop","action":"deploy","detail":"v4","ok":true}]'
    ;;
  password)
    printf '[{"password":false}]'
    ;;
  follow)
    printf '[{"repo":"git@github.com:org/shop.git","branch":"main","path":"apps/web"}]'
    ;;
  preview)
    printf '[{"server":"prod","app":"shop","repo":"git@github.com:org/shop.git","domain":"preview.example.com","base":"main","previews":[{"app":"shop-feat-a","branch":"feat/a","domain":"shop-feat-a.preview.example.com","commit":"abc1234","running":true}]}]'
    ;;
  network)
    printf '[{"server":"prod","networks":[]}]'
    ;;
  backup)
    printf '{"servers":[],"apps":[{"schedule":{"app":"shop","every":"1h","keep":"7d","files":true},"databases":[]}]}'
    ;;
esac`)

	store := NewStore(Options{Binary: bin})

	if _, ok := store.CachedServerTop("prod"); ok {
		t.Fatal("expected cold ServerTop cache")
	}
	top, err := store.ServerTop(context.Background(), "prod", false)
	if err != nil {
		t.Fatalf("ServerTop error: %v", err)
	}
	if top.Server != "prod" || top.CPU != 12.5 || len(top.Apps) != 1 || top.Apps[0].Name != "shop" {
		t.Fatalf("ServerTop = %+v", top)
	}
	if _, ok := store.CachedServerTop("prod"); !ok {
		t.Fatal("expected warm ServerTop cache")
	}

	if _, ok := store.CachedServerHistory("prod"); ok {
		t.Fatal("expected cold ServerHistory cache")
	}
	hist, err := store.ServerHistory(context.Background(), "prod", false)
	if err != nil {
		t.Fatalf("ServerHistory error: %v", err)
	}
	if len(hist) != 1 || hist[0].ID != 7 || hist[0].Who != "ada" || hist[0].Action != "deploy" || hist[0].Ago == "" {
		t.Fatalf("ServerHistory = %+v", hist)
	}
	if _, ok := store.CachedServerHistory("prod"); !ok {
		t.Fatal("expected warm ServerHistory cache")
	}

	settings, err := store.AppSettings(context.Background(), "prod", "shop", true)
	if err != nil {
		t.Fatalf("AppSettings error: %v", err)
	}
	if settings.Follow.Path != "apps/web" {
		t.Fatalf("Follow = %+v", settings.Follow)
	}
	if settings.Preview == nil || settings.Preview.Domain != "preview.example.com" || len(settings.Preview.Items) != 1 || settings.Preview.Items[0].Branch != "feat/a" {
		t.Fatalf("Preview = %+v", settings.Preview)
	}

	backups := store.AppBackups(context.Background(), "prod", "shop", true)
	if backups.Error != "" || !backups.Files || backups.Every != "1h" || backups.Keep != "7d" {
		t.Fatalf("AppBackups = %+v", backups)
	}

	store.Invalidate()
	if _, ok := store.CachedServerTop("prod"); ok {
		t.Fatal("expected cold ServerTop cache after Invalidate")
	}
	if _, ok := store.CachedServerHistory("prod"); ok {
		t.Fatal("expected cold ServerHistory cache after Invalidate")
	}
}

func TestReadJSONTimeoutKillsGrandchildProcessGroup(t *testing.T) {
	bin := writeFakeBinary(t, "(sleep 60) &\nsleep 60")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	var out any
	err := ReadJSON(ctx, bin, &out, "status")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error from ReadJSON")
	}
	if elapsed > 3*time.Second {
		t.Fatalf("ReadJSON waited %s past timeout for grandchild holding stdio", elapsed)
	}
}

func TestOverviewCanceledContextDoesNotCache(t *testing.T) {
	var cancelNext atomic.Bool
	var cancelFn context.CancelFunc

	store := NewStore(Options{
		Servers: func() ([]string, error) { return []string{"prod"}, nil },
		Status: func(ctx context.Context, name string) (daemon.Status, error) {
			if cancelNext.Swap(false) {
				cancelFn()
				return daemon.Status{}, ctx.Err()
			}
			return daemon.Status{
				Name: name,
				Apps: []daemon.AppStatus{{Name: "shop", Deploy: 1, Running: true}},
			}, nil
		},
		Backups: func(ctx context.Context, server, app string, said io.Writer) ([]protocol.DatabaseBackup, error) {
			if cancelFn != nil {
				cancelFn()
				return nil, ctx.Err()
			}
			return nil, nil
		},
	})

	preCanceled, stop := context.WithCancel(context.Background())
	stop()
	ov := store.Overview(preCanceled, false, true)
	if ov.Error == "" {
		t.Fatal("expected error for pre-canceled Overview")
	}
	if _, ok := store.CachedOverview(false); ok {
		t.Fatal("pre-canceled Overview must not populate cache")
	}

	midCtx, midCancel := context.WithCancel(context.Background())
	cancelFn = midCancel
	cancelNext.Store(true)
	ov = store.Overview(midCtx, false, true)
	if ov.Error == "" {
		t.Fatal("expected error for mid-flight canceled Overview")
	}
	if _, ok := store.CachedOverview(false); ok {
		t.Fatal("mid-flight canceled Overview must not populate cache")
	}

	bCtx, bCancel := context.WithCancel(context.Background())
	cancelFn = bCancel
	ov = store.Overview(bCtx, true, true)
	if ov.Error == "" {
		t.Fatal("expected error for backup-canceled Overview")
	}
	if _, ok := store.CachedOverview(true); ok {
		t.Fatal("canceled backups Overview must not populate cache")
	}

	cancelFn = nil
	ov = store.Overview(context.Background(), false, false)
	if ov.Error != "" || len(ov.Servers) != 1 || !ov.Servers[0].Online {
		t.Fatalf("healthy Overview after cancel = %+v", ov)
	}
	if _, ok := store.CachedOverview(false); !ok {
		t.Fatal("expected warm overview cache after healthy fetch")
	}
}

func TestStoreCanceledContextDoesNotCacheBackupsCloudSettingsOrAccess(t *testing.T) {
	bin := writeFakeBinary(t, "sleep 30")
	store := NewStore(Options{Binary: bin})

	preCanceled, stop := context.WithCancel(context.Background())
	stop()

	ab := store.AppBackups(preCanceled, "prod", "shop", true)
	if ab.Error == "" {
		t.Fatal("pre-canceled AppBackups must return an error, not an empty success")
	}
	if _, ok := store.CachedAppBackups("prod", "shop"); ok {
		t.Fatal("pre-canceled AppBackups must not populate cache")
	}

	cv := store.Cloud(preCanceled, true)
	if cv.Error == "" {
		t.Fatal("pre-canceled Cloud must return an error")
	}
	if _, ok := store.CachedCloud(); ok {
		t.Fatal("pre-canceled Cloud must not populate cache")
	}

	if _, err := store.AppSettings(preCanceled, "prod", "shop", true); !errors.Is(err, context.Canceled) {
		t.Fatalf("AppSettings err = %v, want context.Canceled", err)
	}
	if _, ok := store.CachedAppSettings("prod", "shop"); ok {
		t.Fatal("pre-canceled AppSettings must not populate cache")
	}

	if _, err := store.ServerAccess(preCanceled, "prod", true); !errors.Is(err, context.Canceled) {
		t.Fatalf("ServerAccess err = %v, want context.Canceled", err)
	}
	if _, ok := store.CachedServerAccess("prod"); ok {
		t.Fatal("pre-canceled ServerAccess must not populate cache")
	}

	shortCtx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	ab = store.AppBackups(shortCtx, "prod", "shop", true)
	if ab.Error == "" {
		t.Fatal("timed-out AppBackups must return an error")
	}
	if _, ok := store.CachedAppBackups("prod", "shop"); ok {
		t.Fatal("timed-out AppBackups must not populate cache")
	}

	shortCloudCtx, cancelCloud := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancelCloud()
	cv = store.Cloud(shortCloudCtx, true)
	if cv.Error == "" {
		t.Fatal("timed-out Cloud must return an error")
	}
	if _, ok := store.CachedCloud(); ok {
		t.Fatal("timed-out Cloud must not populate cache")
	}
}

func TestBackupsBoundsPerServerConcurrency(t *testing.T) {
	const totalApps = 12
	var inFlight atomic.Int32
	var peak atomic.Int32
	var entered atomic.Int32
	var calls atomic.Int32
	release := make(chan struct{})

	apps := make([]daemon.AppStatus, totalApps)
	for i := range totalApps {
		apps[i] = daemon.AppStatus{Name: fmt.Sprintf("app-%02d", i), Deploy: 1, Running: true}
	}

	store := NewStore(Options{
		Servers: func() ([]string, error) { return []string{"prod"}, nil },
		Status: func(context.Context, string) (daemon.Status, error) {
			return daemon.Status{Name: "prod", Apps: apps}, nil
		},
		Backups: func(ctx context.Context, server, app string, said io.Writer) ([]protocol.DatabaseBackup, error) {
			cur := inFlight.Add(1)
			defer inFlight.Add(-1)
			for {
				prev := peak.Load()
				if cur <= prev || peak.CompareAndSwap(prev, cur) {
					break
				}
			}
			n := entered.Add(1)
			if n < maxServerBackupLookups {
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			} else if n == maxServerBackupLookups {
				close(release)
			}
			calls.Add(1)
			return nil, nil
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ov := store.Overview(ctx, true, true)
	if ov.Error != "" {
		t.Fatalf("Overview error: %s", ov.Error)
	}
	if got := calls.Load(); got != totalApps {
		t.Fatalf("backup calls = %d, want %d", got, totalApps)
	}
	if got := peak.Load(); got > maxServerBackupLookups {
		t.Fatalf("peak concurrent backup lookups = %d, want <= %d", got, maxServerBackupLookups)
	}
	if got := peak.Load(); got < 2 {
		t.Fatalf("peak concurrent backup lookups = %d, expected parallel lookups up to %d", got, maxServerBackupLookups)
	}
}

func TestBackgroundRefreshSlowServerDoesNotDiscardHealthy(t *testing.T) {
	if refreshTimeout <= statusTimeout {
		t.Fatalf("refreshTimeout (%s) must exceed statusTimeout (%s)", refreshTimeout, statusTimeout)
	}
	prevStatus, prevRefresh := statusTimeout, refreshTimeout
	statusTimeout = 60 * time.Millisecond
	refreshTimeout = 400 * time.Millisecond
	defer func() {
		statusTimeout = prevStatus
		refreshTimeout = prevRefresh
	}()

	var slowDown atomic.Bool
	store := NewStore(Options{
		Servers: func() ([]string, error) { return []string{"good", "slow"}, nil },
		Status: func(ctx context.Context, name string) (daemon.Status, error) {
			if name == "slow" && slowDown.Load() {
				<-ctx.Done()
				return daemon.Status{}, ctx.Err()
			}
			deploy := 1
			if slowDown.Load() {
				deploy = 2
			}
			return daemon.Status{
				Name: name,
				Apps: []daemon.AppStatus{{Name: "shop", Deploy: deploy, Running: true}},
			}, nil
		},
	})

	initial := store.Overview(context.Background(), false, true)
	if initial.Error != "" || len(initial.Servers) != 2 {
		t.Fatalf("initial Overview = %+v", initial)
	}

	store.mu.Lock()
	store.overview.at = time.Now().Add(-cacheTTL - time.Second)
	store.mu.Unlock()

	slowDown.Store(true)
	stale := store.Overview(context.Background(), false, false)
	if stale.Error != "" || len(stale.Apps) != 2 || stale.Apps[0].Deploy != 1 {
		t.Fatalf("stale Overview = %+v", stale)
	}

	store.mu.Lock()
	done := store.refreshing["overview"]
	store.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("background refresh did not finish before deadline")
		}
	}
	store.mu.Lock()
	stillBusy := len(store.refreshing) > 0
	store.mu.Unlock()
	if stillBusy {
		t.Fatal("background refresh did not clear refreshing state")
	}

	got, ok := store.CachedOverview(false)
	if !ok {
		t.Fatal("expected cached overview after background refresh")
	}
	if got.Error != "" {
		t.Fatalf("cached overview error = %q, want empty", got.Error)
	}
	if len(got.Servers) != 2 {
		t.Fatalf("servers = %d, want 2", len(got.Servers))
	}
	if !got.Servers[0].Online || len(got.Servers[0].Apps) != 1 || got.Servers[0].Apps[0].Deploy != 2 {
		t.Fatalf("healthy server not refreshed: %+v", got.Servers[0])
	}
	if got.Servers[1].Online || got.Servers[1].Error == "" {
		t.Fatalf("slow server should have per-server error: %+v", got.Servers[1])
	}
}
