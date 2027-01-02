package state

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
)

func seedStoreCaches(s *Store, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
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

				if top, ok := store.CachedServerTop("prod"); ok && len(top.Apps) > 0 {
					top.Apps[0].Name = "mutated"
				}
				if hist, ok := store.CachedServerHistory("prod"); ok && len(hist) > 0 {
					hist[0].Action = "mutated"
				}
				if settings, ok := store.CachedAppSettings("prod", "shop"); ok && len(settings.Networks) > 0 {
					settings.Networks[0].Name = "mutated"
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
		{[]string{"domain", "add"}, "", false},
		{[]string{"app", "update"}, "", false},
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
