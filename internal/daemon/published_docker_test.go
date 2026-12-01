//go:build docker

package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestPublished: a port a service publishes on every address is listed
// under its app and service; one on loopback only the server reaches.
func TestPublished(t *testing.T) {
	ctx := context.Background()
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	app := "pubtest-" + hex.EncodeToString(suffix)
	a := newApps(t.TempDir())
	if err := os.MkdirAll(a.appDir(app), 0o700); err != nil {
		t.Fatal(err)
	}
	for service, port := range map[string]string{"web": "0:80", "db": "127.0.0.1:0:5432"} {
		name := project(app) + "-" + service
		out, err := exec.CommandContext(ctx, "docker", "run", "-d", "--name", name, "--label", "com.docker.compose.project="+project(app), "--label", "com.docker.compose.service="+service, "-p", port, "alpine:latest", "sleep", "60").CombinedOutput()
		if err != nil {
			t.Fatalf("docker run: %v %s", err, out)
		}
		t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", name).Run() })
	}
	got := a.published(ctx)[app]
	if len(got) != 1 || got[0].Service != "web" {
		t.Fatalf("published = %+v", got)
	}
	// moin shows it as a need, with the server's own name in the command,
	// and without a config there is no name for one.
	os.MkdirAll(a.releaseDir(app, 1), 0o700)
	os.WriteFile(filepath.Join(a.appDir(app), "current"), []byte("1"), 0o600)
	state := filepath.Dir(a.dir)
	useConfig(t, "name: prod\n")
	if needs := needsText(StatusHere(ctx, state)); !strings.Contains(needs, app+": web publishes port") || !strings.Contains(needs, "moin secure --server prod") {
		t.Errorf("needs: %s", needs)
	}
	useConfig(t, "name: [broken\n")
	if needs := needsText(StatusHere(ctx, state)); strings.Contains(needs, "publishes") {
		t.Errorf("needs without a config: %s", needs)
	}
}

// needsText is every need of status on one line each, with its command.
func needsText(status Status) string {
	var lines []string
	for _, need := range status.Needs {
		lines = append(lines, need.Text+" "+need.Command)
	}
	return strings.Join(lines, "\n")
}
