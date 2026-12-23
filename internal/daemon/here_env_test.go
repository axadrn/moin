package daemon

import (
	"strings"
	"testing"
)

func TestEnvRefusesBadNames(t *testing.T) {
	dir := t.TempDir()
	if _, err := SetEnvVarHere(dir, "../etc", "A", "b"); err == nil {
		t.Error("app ../etc: want an error")
	}
	if _, err := SetEnvVarHere(dir, "shop", "MY-KEY", "b"); err == nil {
		t.Error("env name MY-KEY: want an error")
	}
	if _, err := EnvNamesHere(dir, "Shop"); err == nil {
		t.Error("app Shop: want an error")
	}
}

func TestSaveEnvTracksNeedsRestartOnLiveApp(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)

	saved, err := SetEnvVarHere(dir, "shop", "API_KEY", "one")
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

	saved, err = SetEnvVarHere(dir, "shop", "API_KEY", "one")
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

	saved, err = SetEnvVarHere(dir, "shop", "API_KEY", "two")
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
	if !state.NeedsRestart {
		t.Fatal("expected NeedsRestart=true after env change on live app")
	}

	needs := (Status{
		Apps: []AppStatus{{Name: "shop", Deploy: 1, Running: true, NeedsRestart: true}},
	}).AllNeeds("prod")
	if len(needs) != 1 || !needs[0].Soft || !strings.Contains(needs[0].Text, "pending env changes") || !strings.Contains(needs[0].Command, "app restart --app shop --server prod") {
		t.Fatalf("unexpected needs: %+v", needs)
	}

	if err := a.change("shop", func(state *App) error {
		state.Current = 2
		state.NeedsRestart = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	state, err = a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.NeedsRestart {
		t.Fatal("expected NeedsRestart=false after deploy clears it")
	}
}
