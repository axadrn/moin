package daemon

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestDomainsSaveWithoutDeployAndTrackPending(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := a.change("shop", func(state *App) error {
		state.Current = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := AddDomainHere(ctx, dir, "shop", "shop.example.com", "", &strings.Builder{}); err != nil {
		t.Fatalf("AddDomainHere err = %v, want nil without deploy", err)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Domains) != 1 || state.Domains[0].Domain != "shop.example.com" {
		t.Fatalf("domains = %+v", state.Domains)
	}
	if !state.NeedsRestart || state.PendingCount != 1 || len(state.PendingChanges) != 1 || state.PendingChanges[0] != "domains" {
		t.Fatalf("pending = (%v, %d, %v), want (true, 1, [domains])", state.NeedsRestart, state.PendingCount, state.PendingChanges)
	}
	if _, err := RemoveDomainHere(ctx, dir, "shop", "shop.example.com", &strings.Builder{}); err != nil {
		t.Fatalf("RemoveDomainHere err = %v, want nil without deploy", err)
	}
	state, err = a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Domains) != 0 {
		t.Fatalf("domains after rm = %+v, want empty", state.Domains)
	}
	if !state.NeedsRestart || state.PendingCount != 2 || len(state.PendingChanges) != 1 || state.PendingChanges[0] != "domains" {
		t.Fatalf("pending after rm = (%v, %d, %v), want (true, 2, [domains])", state.NeedsRestart, state.PendingCount, state.PendingChanges)
	}
}

func TestRestoreEnvFileDoesNotCreateEmptyFile(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeEnv(a.envFile("shop"), map[string]string{"A": "1"}); err != nil {
		t.Fatal(err)
	}
	a.restoreEnvFile("shop", nil, false)
	if _, err := os.Stat(a.envFile("shop")); !os.IsNotExist(err) {
		t.Fatalf("expected app.env to be removed on rollback, stat err = %v", err)
	}
}
