package daemon

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestUpgradeKeepsTheDeploysOfTheOldFolder(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	old := filepath.Join(a.appDir("shop"), "releases")
	for _, number := range []int{1, 2} {
		folder := filepath.Join(old, strconv.Itoa(number))
		n := strconv.Itoa(number)
		files := map[string]string{
			"release.json": `{"kind":"build","deploy":{"number":` + n + `,"at":"2026-12-01T10:00:00Z","status":"ok","commit":"c` + n + `"},"detected":{"service":"web"}}`,
			"compose.json": `{"services": {"web": {"image": "shop-web:` + n + `", "volumes": [{"type": "bind", "source": "` + folder + `/src/nginx.conf"}]}}}`,
			"base.json":    `{"services": {"web": {"build": {"context": "` + folder + `/src"}}}}`,
		}
		for name, body := range files {
			if err := os.MkdirAll(folder, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(folder, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writeState(a.appFile("shop"), App{Current: 2, Stopped: true}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := UpgradeHere(t.Context(), dir, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if exists(old) {
		t.Errorf("%s is still there", old)
	}
	history, err := DeploysHere(dir, "shop")
	if err != nil || len(history) != 2 || history[1].Commit != "c1" || !history[0].Live {
		t.Fatalf("history = %+v, %v, want v2 live and v1 with its commit", history, err)
	}
	choices, err := RollbackDeploysHere(dir, "shop")
	if err != nil || len(choices) != 2 || choices[1].Number != 1 || !choices[1].Before {
		t.Fatalf("rollback choices = %+v, %v, want v1 as the one before", choices, err)
	}
	for _, name := range []string{"compose.json", "base.json"} {
		body, _ := os.ReadFile(filepath.Join(a.deployDir("shop", 1), name))
		if strings.Contains(string(body), old) || !strings.Contains(string(body), a.deployDir("shop", 1)+"/src") {
			t.Errorf("%s still points at the old folder: %s", name, body)
		}
	}
}
