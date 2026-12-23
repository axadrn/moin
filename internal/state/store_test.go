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
