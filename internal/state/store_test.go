package state

import (
	"context"
	"testing"

	"github.com/axadrn/moin/internal/daemon"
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
