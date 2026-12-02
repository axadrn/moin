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
	"time"

	"github.com/axadrn/moin/protocol"
)

// TestEnvNeverReachesDocker: an app's env fills its compose file, but never
// becomes docker's own environment. Docker reads DOCKER_CONFIG itself, and
// one pointing at the source would run a program from there, as root.
func TestEnvNeverReachesDocker(t *testing.T) {
	a := newApps(t.TempDir())
	src := filepath.Join(a.appDir("web"), "releases", "1", "src")
	plugins := filepath.Join(src, ".docker", "cli-plugins")
	if err := os.MkdirAll(plugins, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "ran")
	fake := "#!/bin/sh\ntouch " + marker + "\n"
	if err := os.WriteFile(filepath.Join(plugins, "docker-compose"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	compose := "services:\n  web:\n    image: nginx:1\n    environment:\n      GREETING: ${GREETING}\n"
	if err := os.WriteFile(filepath.Join(src, "compose.yml"), []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DOCKER_CONFIG": filepath.Join(src, ".docker"), "GREETING": "it's $5\nnow"}
	if _, err := a.setEnv(protocol.EnvSet{App: "web", Set: env}); err != nil {
		t.Fatal(err)
	}
	_, filled, err := a.readComposeConfig(context.Background(), "web", src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("docker ran the program the app's env pointed at")
	}
	got := filled["services"].(map[string]any)["web"].(map[string]any)["environment"].(map[string]any)["GREETING"]
	if got != "it's $$5\nnow" {
		t.Fatalf("GREETING = %q", got)
	}
}

// TestEnvPerServiceDocker: a service of your own compose.yml gets the env
// it names, as `KEY: ${KEY}` or as `- KEY`, and env_file: .env of the repo
// gives it that file, like plain Docker Compose. The app's env wins over
// the repo's .env for ${NAME}. The one service of a compose file moin made
// gets the whole env.
func TestEnvPerServiceDocker(t *testing.T) {
	ctx := context.Background()
	defer func(stable, window time.Duration) { stableFor, startWindow = stable, window }(stableFor, startWindow)
	stableFor, startWindow = time.Second, 60*time.Second
	suffix := make([]byte, 3)
	_, _ = rand.Read(suffix)
	own, made := "envown-"+hex.EncodeToString(suffix), "envmade-"+hex.EncodeToString(suffix)
	t.Cleanup(func() {
		for _, app := range []string{own, made} {
			_ = exec.Command("docker", "compose", "-p", app, "down", "--volumes", "--remove-orphans", "--rmi", "local").Run()
		}
	})
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	a := newApps(t.TempDir())
	env := func(app, service string) string {
		t.Helper()
		out, err := exec.Command("docker", "exec", app+"-"+service+"-1", "env").CombinedOutput()
		if err != nil {
			t.Fatalf("env of %s: %v %s", service, err, out)
		}
		return string(out)
	}
	check := func(app, service string, want, not []string) {
		t.Helper()
		got := "\n" + env(app, service)
		for _, line := range want {
			if !strings.Contains(got, "\n"+line+"\n") {
				t.Errorf("%s lacks %s:\n%s", service, line, got)
			}
		}
		for _, name := range not {
			if strings.Contains(got, "\n"+name+"=") {
				t.Errorf("%s has %s:\n%s", service, name, got)
			}
		}
	}
	appEnv := map[string]string{"KEY": "from-moin", "OTHER": "other", "PORT": "3000"}

	sleep := "    image: alpine:latest\n    command: [\"sleep\", \"3600\"]\n"
	compose := "services:\n" +
		"  web:\n" + sleep + "    environment:\n      KEY: ${KEY}\n      FROM_REPO: ${REPO_VAR}\n" +
		"  worker:\n" + sleep + "    environment:\n      - KEY\n" +
		"  side:\n" + sleep + "    env_file: .env\n" +
		"  db:\n" + sleep
	if _, err := a.setEnv(protocol.EnvSet{App: own, Set: appEnv}); err != nil {
		t.Fatal(err)
	}
	start := protocol.DeployStart{DeployID: "1", App: own, Number: 1, Source: "laptop", SourceFile: sourceFile(t, map[string]string{
		"compose.yml": compose,
		".env":        "REPO_VAR=from-the-repo\nKEY=from-the-repo\n",
	})}
	if _, err := a.deployHere(ctx, start, os.Stderr); err != nil {
		t.Fatal(err)
	}
	check(own, "web", []string{"KEY=from-moin", "FROM_REPO=from-the-repo"}, []string{"OTHER", "PORT"})
	check(own, "worker", []string{"KEY=from-moin"}, []string{"OTHER", "PORT", "REPO_VAR"})
	check(own, "side", []string{"REPO_VAR=from-the-repo", "KEY=from-the-repo"}, []string{"OTHER", "PORT"})
	check(own, "db", nil, []string{"KEY", "OTHER", "PORT", "REPO_VAR"})

	if _, err := a.setEnv(protocol.EnvSet{App: made, Set: appEnv}); err != nil {
		t.Fatal(err)
	}
	start = protocol.DeployStart{DeployID: "1", App: made, Number: 1, Source: "laptop", SourceFile: sourceFile(t, map[string]string{
		"Dockerfile": "FROM alpine:latest\nCMD [\"sleep\", \"3600\"]\n",
	})}
	if _, err := a.deployHere(ctx, start, os.Stderr); err != nil {
		t.Fatal(err)
	}
	check(made, "web", []string{"KEY=from-moin", "OTHER=other", "PORT=8080", "DATA_DIR=/data"}, nil)
}
