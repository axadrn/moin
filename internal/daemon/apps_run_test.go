package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func TestStopServicesStartsSkippedContainer(t *testing.T) {
	a := newApps(t.TempDir())
	if err := os.MkdirAll(a.deployDir("shop", 1), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
printf '%s\n' "$*" >> "$dir/calls.log"
case "$1" in
ps)
	echo c-web-1
	;;
compose)
	exit 0
	;;
inspect)
	if [ -f "$dir/started" ]; then
		echo true
	else
		echo false
	fi
	;;
start)
	if [ "$2" = "c-web-1" ]; then
		: > "$dir/started"
	fi
	;;
esac
exit 0`)

	start, err := a.stopServices(t.Context(), "shop", "web")
	if err != nil {
		t.Fatalf("stopServices: %v", err)
	}
	if err := start(); err != nil {
		t.Fatalf("start after skipped compose start: %v", err)
	}
	logged, err := os.ReadFile(filepath.Join(bin, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(logged)
	if !strings.Contains(text, "label=com.docker.compose.oneoff=False") {
		t.Fatalf("docker calls missing oneoff=False filter:\n%s", text)
	}
	if !strings.Contains(text, "status=running") {
		t.Fatalf("docker calls missing status=running filter:\n%s", text)
	}
	if !strings.Contains(text, "\nstart c-web-1\n") {
		t.Fatalf("docker calls did not start skipped container:\n%s", text)
	}
}

func TestStopServicesFailsWhenContainerStaysDown(t *testing.T) {
	a := newApps(t.TempDir())
	if err := os.MkdirAll(a.deployDir("shop", 1), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	fakeCommand(t, "docker", `case "$1" in
ps)
	echo c-web-1
	;;
compose)
	exit 0
	;;
inspect)
	echo false
	;;
start)
	exit 0
	;;
esac
exit 0`)

	start, err := a.stopServices(t.Context(), "shop", "web")
	if err != nil {
		t.Fatalf("stopServices: %v", err)
	}
	err = start()
	if err == nil {
		t.Fatal("start succeeded when container stayed down")
	}
	if !strings.Contains(err.Error(), "c-web-1") || !strings.Contains(err.Error(), "stayed down") {
		t.Fatalf("start err = %v, want container stayed down error", err)
	}
}

func TestStartIfRunningStartsSkippedContainer(t *testing.T) {
	a := newApps(t.TempDir())
	deployDir := a.deployDir("shop", 1)
	if err := os.MkdirAll(deployDir, 0o700); err != nil {
		t.Fatal(err)
	}
	composeBody := `{"services":{"web":{"image":"nginx","restart":"unless-stopped"},"migrate":{"image":"nginx","restart":"no"}}}`
	if err := os.WriteFile(filepath.Join(deployDir, "compose.json"), []byte(composeBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
printf '%s\n' "$*" >> "$dir/calls.log"
case "$1" in
ps)
	case "$*" in
	*label=com.docker.compose.service=web*) echo c-web-1 ;;
	*label=com.docker.compose.service=migrate*) echo c-migrate-1 ;;
	esac
	;;
compose)
	exit 0
	;;
inspect)
	if [ "$4" = "c-web-1" ] && [ -f "$dir/started" ]; then
		echo true
	else
		echo false
	fi
	;;
start)
	if [ "$2" = "c-web-1" ]; then
		: > "$dir/started"
	fi
	;;
esac
exit 0`)

	b := newBackups(a)
	if err := b.startIfRunning(t.Context(), "shop"); err != nil {
		t.Fatalf("startIfRunning: %v", err)
	}
	logged, err := os.ReadFile(filepath.Join(bin, "calls.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(logged)
	if !strings.Contains(text, "\nstart c-web-1\n") {
		t.Fatalf("startIfRunning did not start skipped web container:\n%s", text)
	}
	if strings.Contains(text, "c-migrate-1") {
		t.Fatalf("startIfRunning touched one-shot migrate container:\n%s", text)
	}
}

func TestServiceContainerIgnoresOneOff(t *testing.T) {
	a := newApps(t.TempDir())
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
printf '%s\n' "$*" > "$dir/args.txt"
echo c-db-1`)

	got, err := a.serviceContainer(t.Context(), "shop", "db", "Postgres")
	if err != nil {
		t.Fatalf("serviceContainer: %v", err)
	}
	if got != "c-db-1" {
		t.Fatalf("container = %q, want c-db-1", got)
	}
	argsBody, err := os.ReadFile(filepath.Join(bin, "args.txt"))
	if err != nil {
		t.Fatal(err)
	}
	args := string(argsBody)
	for _, want := range []string{
		"--filter status=running",
		"--filter label=com.docker.compose.project=shop",
		"--filter label=com.docker.compose.service=db",
		"--filter label=com.docker.compose.oneoff=False",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("docker ps args = %q, missing %q", args, want)
		}
	}
}

func TestOverLiveRestoreFailsAndProtectsRecoveryWhenStateUnwritable(t *testing.T) {
	b, _, _, _ := setupFilesApp(t)
	ctx := t.Context()

	keepID := protocol.NewBackupID(time.Now().UTC())
	mem := &memoryLoaded{data: "before"}
	engine := overLive{b: b, app: "shop", database: filesDatabase(), db: mem, ending: ".dat"}

	statePath := filepath.Join(b.stateDir(), stateFile)
	_ = os.Remove(statePath)
	if err := os.MkdirAll(statePath, 0o700); err != nil {
		t.Fatal(err)
	}

	err := engine.Restore(ctx, source{backup: strings.NewReader("after")}, keepID)
	if err == nil || !strings.Contains(err.Error(), "could not save the restore state") {
		t.Fatalf("Restore with unwritable state.db = %v, want restore state error", err)
	}
	if err := b.finish(restoreMark{ID: "r-stuck", App: "shop", Database: protocol.DatabaseFiles}, nil); err == nil {
		t.Fatal("finish succeeded with unwritable state.db")
	}
	if mem.data != "after" {
		t.Fatalf("live data = %q, want after", mem.data)
	}
	if !exists(engine.switchedFile(keepID)) {
		t.Fatal("switched marker file was not written when state.db failed")
	}

	switched, err := engine.Recover(ctx, restoreMark{
		ID:       "r-stuck",
		App:      "shop",
		Database: protocol.DatabaseFiles,
		Undo:     keepID,
		State:    protocol.RestoreRunning,
	})
	if err != nil || !switched {
		t.Fatalf("Recover after switched marker = (%v, %v), want (true, nil)", switched, err)
	}
	if mem.data != "after" {
		t.Fatalf("Recover overwrote completed restore: data = %q, want after", mem.data)
	}
	if err := engine.Drop(ctx, keepID); err != nil {
		t.Fatalf("Drop: %v", err)
	}
	if exists(engine.switchedFile(keepID)) {
		t.Fatal("Drop left switched marker file behind")
	}
}

func TestIsOneShotRestart(t *testing.T) {
	cases := []struct {
		name      string
		restart   string
		condition string
		want      bool
	}{
		{"default empty", "", "", false},
		{"unless-stopped", "unless-stopped", "", false},
		{"always", "always", "", false},
		{"restart no", "no", "", true},
		{"restart on-failure", "on-failure", "", true},
		{"restart on-failure count", "on-failure:3", "", true},
		{"deploy condition none", "", "none", true},
		{"deploy condition no", "", "no", true},
		{"deploy condition on-failure", "", "on-failure", true},
		{"deploy condition any", "", "any", false},
		{"deploy any overrides restart no", "no", "any", false},
		{"deploy none overrides unless-stopped", "unless-stopped", "none", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isOneShotRestart(tc.restart, tc.condition); got != tc.want {
				t.Fatalf("isOneShotRestart(%q, %q) = %v, want %v", tc.restart, tc.condition, got, tc.want)
			}
		})
	}
}

func TestEntrypointDoneScriptHandlesInitAndArgs(t *testing.T) {
	cases := []struct {
		name     string
		cmdlines map[string]string
		wantDone bool
	}{
		{
			name: "docker-init wrapping finished mysqld",
			cmdlines: map[string]string{
				"1": "/sbin/docker-init\x00--\x00docker-entrypoint.sh\x00mysqld\x00",
				"7": "mysqld\x00",
			},
			wantDone: true,
		},
		{
			name: "tini wrapping finished clickhouse",
			cmdlines: map[string]string{
				"1": "/usr/bin/tini\x00--\x00/entrypoint.sh\x00",
				"7": "/usr/bin/clickhouse-server\x00",
			},
			wantDone: true,
		},
		{
			name: "running entrypoint with tini substring in arg still blocks",
			cmdlines: map[string]string{
				"1": "/sbin/docker-init\x00--\x00docker-entrypoint.sh\x00mysqld\x00",
				"7": "/bin/bash\x00/usr/local/bin/docker-entrypoint.sh\x00mysqld\x00--datadir=/data/martini\x00",
			},
			wantDone: false,
		},
		{
			name: "running entrypoint with slash tini arg still blocks",
			cmdlines: map[string]string{
				"1": "/sbin/docker-init\x00--\x00docker-entrypoint.sh\x00mysqld\x00",
				"7": "/bin/bash\x00/usr/local/bin/docker-entrypoint.sh\x00mysqld\x00--datadir=/data/tini\x00",
			},
			wantDone: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			proc := t.TempDir()
			for pid, cmdline := range tc.cmdlines {
				dir := filepath.Join(proc, pid)
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			script := strings.ReplaceAll(entrypointDoneScript, "/proc", proc)
			err := exec.CommandContext(t.Context(), "sh", "-c", script).Run()
			if gotDone := err == nil; gotDone != tc.wantDone {
				t.Fatalf("entrypointDone = %v (err=%v), want %v", gotDone, err, tc.wantDone)
			}
		})
	}
}
