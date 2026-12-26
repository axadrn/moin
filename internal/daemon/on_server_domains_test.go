package daemon

import (
	"errors"
	"os"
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
	if _, err := AddDomainOnServer(dir, "shop", "shop.example.com", ""); err != nil {
		t.Fatalf("AddDomainOnServer err = %v, want nil without deploy", err)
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
	if _, err := RemoveDomainOnServer(dir, "shop", "shop.example.com"); err != nil {
		t.Fatalf("RemoveDomainOnServer err = %v, want nil without deploy", err)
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
	if err := a.restoreEnvFile("shop", nil, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.envFile("shop")); !os.IsNotExist(err) {
		t.Fatalf("expected app.env to be removed on rollback, stat err = %v", err)
	}
}

func TestApplyDomainsJoinsFailedUndo(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := os.MkdirAll(a.envFile("shop"), 0o700); err != nil {
		t.Fatal(err)
	}
	undoErr := errors.New("undo failed")
	_, err := a.applyDomains("shop", func() error { return undoErr })
	if err == nil {
		t.Fatal("expected error when app.env cannot be read")
	}
	if !errors.Is(err, undoErr) {
		t.Fatalf("error %v does not wrap undo error %v", err, undoErr)
	}
}

func TestCorruptAppJSONReturnsError(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := a.change("shop", func(state *App) error {
		state.Current = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.appDir("broken"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.appFile("broken"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := a.mustHave("broken")
	if err == nil {
		t.Fatal("mustHave returned nil for corrupt app.json")
	}
	if errors.Is(err, ErrNoApp) {
		t.Fatalf("mustHave returned ErrNoApp for corrupt app.json: %v", err)
	}
	if _, err := AddDomainOnServer(dir, "shop", "shop.example.com", ""); err == nil {
		t.Fatal("AddDomainOnServer ignored corrupt app.json in another app")
	}
}
