package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestMoveToReleaseJSON: deploy.json, detected.json and kind of each
// release become its release.json, the copy of the repo's .env goes, and
// the files a tool reads stay. A rollback finds the releases as before.
func TestMoveToReleaseJSON(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 2}); err != nil {
		t.Fatal(err)
	}
	writeOldRelease(t, a, "shop", 1, map[string]string{
		"deploy.json":   `{"number":1,"source":"laptop","at":"2026-11-01T10:00:00Z","status":"ok","commit":"3f2a9c1e0b4d"}`,
		"detected.json": `{"kind":"compose","service":"web","port":8080,"domains":["shop.example.com"]}`,
		"kind":          "build",
		".env":          "REPO_VAR=x\n",
		"base.json":     `{"services":{"web":{"image":"shop:1"}}}`,
		"compose.json":  `{"services":{"web":{"image":"shop:1"}}}`,
		"deploy.log":    "v1 is live\n",
	})
	writeOldRelease(t, a, "shop", 2, map[string]string{
		"deploy.json":   `{"number":2,"source":"apply","at":"2026-11-02T10:00:00Z","status":"ok","commit":"3f2a9c1e0b4d"}`,
		"detected.json": `{"kind":"compose","service":"web","port":8080,"domains":["shop.example.com"],"databases":[{"path":"/data/app.db"}]}`,
		"kind":          "apply",
		"compose.json":  `{"services":{"web":{"image":"shop:2"}}}`,
	})
	writeOldRelease(t, a, "shop", 3, map[string]string{
		"deploy.json": `{"number":3,"at":"2026-11-03T10:00:00Z","status":"failed","error":"build: exit status 1"}`,
		"kind":        "failed",
		"deploy.log":  "failed\n",
	})
	// A release from before deploys kept a record: only its kind.
	writeOldRelease(t, a, "shop", 4, map[string]string{"kind": "build", "compose.json": `{"services":{"web":{"image":"shop:4"}}}`})
	// A release with none of the old files gets no empty release.json: one
	// that is live would lose its routes.
	// Nor does one with only the copy of the repo's .env.
	writeOldRelease(t, a, "shop", 6, map[string]string{"compose.json": `{"services":{"web":{"image":"shop:6"}}}`, ".env": "X=1\n"})

	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}

	if a.hasOldReleaseFiles("shop") {
		t.Fatal("old files are left")
	}
	if exists(filepath.Join(a.releaseDir("shop", 6), "release.json")) || exists(filepath.Join(a.releaseDir("shop", 6), ".env")) {
		t.Error("a release with only a .env got a release.json, or kept the .env")
	}
	for _, name := range []string{"base.json", "compose.json", "deploy.log", "release.json"} {
		if !exists(filepath.Join(a.releaseDir("shop", 1), name)) {
			t.Errorf("v1 lost %s", name)
		}
	}
	one, err := readRelease(a.releaseDir("shop", 1))
	if err != nil || one.Kind != releaseBuild || one.Deploy == nil || one.Deploy.Commit != "3f2a9c1e0b4d" || one.Detected.Service != "web" || one.Detected.Port != 8080 {
		t.Errorf("v1 = %+v %v", one, err)
	}
	if record := a.record("shop", 1); record.Source != "laptop" || record.Status != deployOK || record.At.IsZero() {
		t.Errorf("the record of v1 = %+v", record)
	}
	if record := a.record("shop", 4); record.Status != "" || record.At.IsZero() {
		t.Errorf("a release from before records = %+v", record)
	}
	live := a.live("shop")
	if !slices.Equal(live.Domains, []string{"shop.example.com"}) || len(live.Databases) != 1 {
		t.Errorf("the live release = %+v", live)
	}
	// A rollback goes to v1 and never to the failed v3.
	if !a.canRunAgain("shop", 1) || a.canRunAgain("shop", 3) {
		t.Error("the kinds did not move")
	}
	if got := a.releasesText("shop"); got != "v1, v2, v4, v6" {
		t.Errorf("the releases a rollback can go to: %s", got)
	}

	// Twice changes nothing.
	before, _ := os.ReadFile(filepath.Join(a.releaseDir("shop", 1), "release.json"))
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(a.releaseDir("shop", 1), "release.json")); string(after) != string(before) {
		t.Errorf("the second move changed release.json: %s", after)
	}

	// Leftovers, like from a move that stopped halfway: release.json wins.
	writeOldRelease(t, a, "shop", 1, map[string]string{"detected.json": `{"service":"api"}`, "kind": "failed", ".env": "X=1\n"})
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(a.releaseDir("shop", 1), "release.json")); string(after) != string(before) || a.hasOldReleaseFiles("shop") {
		t.Errorf("after leftovers: %s", after)
	}

	// A broken file of an old release is left out and never stops the
	// server: no record, and no rollback goes to a release without what
	// moin found.
	writeOldRelease(t, a, "shop", 5, map[string]string{"deploy.json": "{", "detected.json": "{", "kind": "build", "compose.json": `{"services":{"web":{"image":"shop:5"}}}`})
	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	five, err := readRelease(a.releaseDir("shop", 5))
	if err != nil || five.Kind != releaseFailed || five.Deploy != nil || a.canRunAgain("shop", 5) || a.hasOldReleaseFiles("shop") {
		t.Errorf("a release with broken files = %+v %v", five, err)
	}
	if record := a.record("shop", 5); record.Status != "" || record.At.IsZero() {
		t.Errorf("the record of a release with a broken deploy.json = %+v", record)
	}

	// A broken detected.json of the live release stops the move, and
	// nothing is deleted: its domains would go.
	if err := writeState(a.appFile("blog"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	writeOldRelease(t, a, "blog", 1, map[string]string{"detected.json": "{", "kind": "build"})
	err = MoveToAppJSON(dir)
	if err == nil || !strings.Contains(err.Error(), "live release") {
		t.Errorf("a broken detected.json of the live release moved: %v", err)
	}
	if exists(filepath.Join(a.releaseDir("blog", 1), "release.json")) || !exists(filepath.Join(a.releaseDir("blog", 1), "detected.json")) {
		t.Error("a failed move wrote release.json or deleted the old files")
	}

	// So does a live release without detected.json.
	os.RemoveAll(a.releaseDir("blog", 1))
	writeOldRelease(t, a, "blog", 1, map[string]string{"deploy.json": `{"number":1,"at":"2026-11-01T10:00:00Z","status":"ok"}`, "kind": "build"})
	err = MoveToAppJSON(dir)
	if err == nil || !strings.Contains(err.Error(), "live release") {
		t.Errorf("a live release without detected.json moved: %v", err)
	}
	if exists(filepath.Join(a.releaseDir("blog", 1), "release.json")) || !exists(filepath.Join(a.releaseDir("blog", 1), "kind")) {
		t.Error("a failed move wrote release.json or deleted the old files")
	}
}

func writeOldRelease(t *testing.T, a *apps, app string, number int, files map[string]string) {
	t.Helper()
	dir := a.releaseDir(app, number)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// writeRelease writes release.json into the release folder dir.
func writeRelease(t *testing.T, dir string, release releaseJSON) {
	t.Helper()
	if err := writeState(filepath.Join(dir, "release.json"), release); err != nil {
		t.Fatal(err)
	}
}
