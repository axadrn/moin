//go:build docker

package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

// TestRollbackAfterTheMoveDocker: two releases written as an older moin
// wrote them move into release.json, and a rollback to the first runs it
// again. The .env of the repo fills nothing.
func TestRollbackAfterTheMoveDocker(t *testing.T) {
	ctx := context.Background()
	defer func(stable, window time.Duration) { stableFor, startWindow = stable, window }(stableFor, startWindow)
	stableFor, startWindow = time.Second, 20*time.Second
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	app := "rbmove-" + hex.EncodeToString(suffix)
	t.Cleanup(func() {
		_ = exec.Command("docker", "compose", "-p", app, "down", "--volumes", "--remove-orphans").Run()
	})
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	dir := t.TempDir()
	a := newApps(dir)
	compose := func(version string) string {
		return "services:\n  web:\n    image: alpine:latest\n    command: [\"sleep\", \"3600\"]\n    environment:\n      VERSION: " + version + "\n      FROM_REPO: ${REPO_VAR:-unset}\n"
	}
	for number, version := range []string{"one", "two"} {
		start := protocol.DeployStart{DeployID: version, App: app, Number: number + 1, SourceFile: sourceFile(t, map[string]string{"compose.yml": compose(version), ".env": "REPO_VAR=from-the-repo\n"}), Source: "laptop"}
		if _, err := a.deployHere(ctx, start, os.Stderr); err != nil {
			t.Fatal(err)
		}
	}

	// Each release as an older moin left it: deploy.json, detected.json,
	// kind and a copy of the repo's .env, no release.json.
	for _, number := range []int{1, 2} {
		release := a.releaseDir(app, number)
		r, err := readRelease(release)
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]any{"deploy.json": r.Deploy, "detected.json": r.Detected} {
			body, _ := json.Marshal(value)
			writeOldRelease(t, a, app, number, map[string]string{name: string(body)})
		}
		writeOldRelease(t, a, app, number, map[string]string{"kind": r.Kind, ".env": "REPO_VAR=from-the-repo\n"})
		if err := os.Remove(filepath.Join(release, "release.json")); err != nil {
			t.Fatal(err)
		}
	}

	if err := MoveToAppJSON(dir); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	result, err := RollbackHere(ctx, dir, app, 1, &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if result.Release != 3 || a.current(app) != 3 {
		t.Fatalf("the rollback = %+v, current v%d", result, a.current(app))
	}
	env, err := exec.Command("docker", "exec", app+"-web-1", "env").CombinedOutput()
	if err != nil || !strings.Contains(string(env), "VERSION=one\n") || !strings.Contains(string(env), "FROM_REPO=unset\n") {
		t.Fatalf("the rollback does not run v1: %v\n%s", err, env)
	}
	if record := a.record(app, 3); record.Status != deployOK || record.From != 1 || record.Source != "rollback" {
		t.Errorf("the record of the rollback = %+v", record)
	}
	for _, name := range oldReleaseFiles {
		if exists(filepath.Join(a.releaseDir(app, 3), name)) {
			t.Errorf("the rollback wrote %s", name)
		}
	}
}
