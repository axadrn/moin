package daemon

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestEnvRefusesBadNames(t *testing.T) {
	dir := t.TempDir()
	if _, err := SetEnvVarOnServer(dir, "../etc", "A", "b"); err == nil {
		t.Error("app ../etc: want an error")
	}
	if _, err := SetEnvVarOnServer(dir, "shop", "MY-KEY", "b"); err == nil {
		t.Error("env name MY-KEY: want an error")
	}
	if _, err := SetEnvVarOnServer(dir, "shop", "GOOD", "ok"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetEnvVarOnServer(dir, "shop", "API_KEY", "bad\x00secret"); err == nil || strings.Contains(err.Error(), "bad") {
		t.Errorf("NUL value: got %v, want rejection without echoing value", err)
	}
	names, err := EnvNamesOnServer(dir, "shop")
	if err != nil || len(names) != 1 || names[0] != "GOOD" {
		t.Errorf("env after NUL rejection = %v, %v; want [GOOD]", names, err)
	}
	if _, err := EnvNamesOnServer(dir, "Shop"); err == nil {
		t.Error("app Shop: want an error")
	}
}

func TestSaveEnvTracksNeedsRestartOnLiveApp(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)

	saved, err := SetEnvVarOnServer(dir, "shop", "API_KEY", "one")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Live {
		t.Fatal("expected Live=false before first deploy")
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.NeedsRestart {
		t.Fatal("expected NeedsRestart=false before first deploy")
	}

	if err := a.change("shop", func(state *App) error {
		state.Current = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	saved, err = SetEnvVarOnServer(dir, "shop", "API_KEY", "one")
	if err != nil {
		t.Fatal(err)
	}
	if !saved.None() {
		t.Fatal("expected no change when saving identical value")
	}
	state, err = a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.NeedsRestart {
		t.Fatal("expected NeedsRestart=false when env did not change")
	}

	saved, err = SetEnvVarOnServer(dir, "shop", "API_KEY", "two")
	if err != nil {
		t.Fatal(err)
	}
	if !saved.Live || saved.None() {
		t.Fatalf("unexpected saved result: %+v", saved)
	}
	state, err = a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if !state.NeedsRestart || state.PendingCount != 1 || len(state.PendingChanges) != 1 || state.PendingChanges[0] != "env" {
		t.Fatalf("expected NeedsRestart=true, PendingCount=1, PendingChanges=[env], got %+v", state)
	}

	needs := (Status{
		Apps: []AppStatus{{Name: "shop", Deploy: 1, Running: true, NeedsRestart: true, PendingChanges: []string{"env"}, PendingCount: 1}},
	}).AllNeeds("prod")
	if len(needs) != 1 || !needs[0].Soft || !strings.Contains(needs[0].Text, "1 pending change (env)") || !strings.Contains(needs[0].Command, "app restart --app shop --server prod") {
		t.Fatalf("unexpected needs: %+v", needs)
	}

	multiNeeds := (Status{
		Apps: []AppStatus{{Name: "shop", Deploy: 1, Running: true, NeedsRestart: true, PendingChanges: []string{"env", "domains", "password"}, PendingCount: 3}},
	}).AllNeeds("prod")
	if len(multiNeeds) != 1 || !multiNeeds[0].Soft || !strings.Contains(multiNeeds[0].Text, "3 pending changes (env, domains, password)") {
		t.Fatalf("unexpected multi needs: %+v", multiNeeds)
	}

	if err := a.change("shop", func(state *App) error {
		state.Current = 2
		state.NeedsRestart = false
		state.PendingChanges = nil
		state.PendingCount = 0
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	state, err = a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.NeedsRestart || state.PendingCount != 0 || len(state.PendingChanges) != 0 {
		t.Fatalf("expected pending state cleared after deploy, got %+v", state)
	}
}

func TestUpdateAppFailureDoesNotMarkPendingAndRestoresEnv(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := a.change("shop", func(state *App) error {
		state.Current = 1
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	deploy := a.deployDir("shop", 1)
	if err := os.MkdirAll(deploy, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDeploy(t, deploy, deployJSON{Deploy: &DeployRecord{Catalog: "missing-catalog"}})
	if err := writeEnv(a.envFile("shop"), map[string]string{"MOIN_VERSION": "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := UpdateAppOnServer(context.Background(), dir, "shop", "2.0.0", &strings.Builder{}); err == nil {
		t.Fatal("expected UpdateAppOnServer to fail for missing catalog")
	}
	env, err := a.env("shop")
	if err != nil {
		t.Fatal(err)
	}
	if env["MOIN_VERSION"] != "1.0.0" {
		t.Fatalf("MOIN_VERSION = %q, want 1.0.0 after rollback", env["MOIN_VERSION"])
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.NeedsRestart || len(state.PendingChanges) != 0 || state.PendingCount != 0 {
		t.Fatalf("UpdateAppOnServer falsely flagged pending state: %+v", state)
	}
}
