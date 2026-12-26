package daemon

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMySQLAnswersChecksEntrypointAndOmitsDatabase(t *testing.T) {
	ctx := context.Background()
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
if [ "$2" != "-i" ]; then
  if [ -f "$dir/entrypoint-busy" ]; then
    exit 1
  fi
  printf 'entrypoint\n' >> "$dir/calls"
  exit 0
fi
printf 'query:' >> "$dir/calls"
for arg in "$@"; do
  printf ' [%s]' "$arg" >> "$dir/calls"
done
printf '\n' >> "$dir/calls"
exit 0
`)
	target := mysqlTarget{container: "shop-db-1", database: "my_unique_shop_db", host: "127.0.0.1"}

	busyFile := filepath.Join(bin, "entrypoint-busy")
	if err := os.WriteFile(busyFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if target.answers(ctx) {
		t.Fatal("answers = true while entrypoint still running, want false")
	}
	if _, err := os.Stat(filepath.Join(bin, "calls")); !os.IsNotExist(err) {
		t.Fatalf("SELECT 1 ran before entrypoint finished: %v", err)
	}

	if err := os.Remove(busyFile); err != nil {
		t.Fatal(err)
	}
	if !target.answers(ctx) {
		t.Fatal("answers = false when entrypoint done and server answers, want true")
	}
	calls, err := os.ReadFile(filepath.Join(bin, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(calls)
	if !strings.Contains(got, "entrypoint\n") {
		t.Fatalf("missing entrypoint check in calls: %q", got)
	}
	if !strings.Contains(got, "[-e] [SELECT 1;]") {
		t.Fatalf("missing SELECT 1; in calls: %q", got)
	}
	if strings.Contains(got, target.database) {
		t.Fatalf("answers passed target database %q: %q", target.database, got)
	}
}

func TestClickHouseSweepBackupsOnlyRemovesStaleArchives(t *testing.T) {
	ctx := context.Background()
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
if [ "$1" = "exec" ] && [ "$2" = "-i" ] && [ "$4" = "sh" ] && [ "$5" = "-c" ]; then
  printf '%s' "$6" > "$dir/script"
  exec sh -c "$6" "$7" "$8"
fi
exit 1
`)
	target := clickhouseTarget{container: "shop-ch-1"}

	missingDir := filepath.Join(t.TempDir(), "missing-backups")
	target.sweepBackups(ctx, missingDir)

	backupsDir := filepath.Join(t.TempDir(), "backups")
	if err := os.MkdirAll(backupsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(backupsDir, tempName("active.zip"))
	stale := filepath.Join(backupsDir, tempName("stale.zip"))
	other := filepath.Join(backupsDir, "user-backup.zip")
	for _, file := range []string{active, stale, other} {
		if err := os.WriteFile(file, []byte("zip"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, old, old); err != nil {
		t.Fatal(err)
	}

	target.sweepBackups(ctx, backupsDir)

	scriptBytes, err := os.ReadFile(filepath.Join(bin, "script"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(scriptBytes)
	if !strings.Contains(script, "-mmin +60") {
		t.Fatalf("sweepBackups script missing -mmin +60: %q", script)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("active backup archive was deleted: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale backup archive still exists: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unrelated archive was deleted: %v", err)
	}
}

func TestClickHouseLoadPreservesBackupDirPermissions(t *testing.T) {
	ctx := context.Background()
	diskDir := t.TempDir()
	bin := fakeCommand(t, "docker", `dir=$(dirname "$0")
case "$4" in
clickhouse-client)
  query=$(cat)
  case "$query" in
  *"SELECT path FROM system.disks"*)
    printf '%s\n' '`+diskDir+`'
    exit 0
    ;;
  *"RESTORE ALL FROM File"*)
    printf '%s\n' "$query" > "$dir/restore"
    exit 0
    ;;
  esac
  exit 1
  ;;
sh)
  printf '%s' "$6" > "$dir/script"
  exec sh -c "$6" "$7" "$8"
  ;;
rm)
  exec rm -f "$6"
  ;;
esac
exit 1
`)
	target := clickhouseTarget{container: "shop-ch-1"}
	if err := target.load(ctx, bytes.NewReader([]byte("zip-bytes")), false); err != nil {
		t.Fatalf("load = %v", err)
	}

	scriptBytes, err := os.ReadFile(filepath.Join(bin, "script"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(scriptBytes)
	if !strings.Contains(script, "chown clickhouse:clickhouse") || !strings.Contains(script, "chmod 1777") {
		t.Fatalf("load script does not set clickhouse dir writability: %q", script)
	}
	backupsDir := filepath.Join(diskDir, "backups")
	info, err := os.Stat(backupsDir)
	if err != nil {
		t.Fatalf("backups dir missing: %v", err)
	}
	if info.Mode().Perm() != 0o777 || info.Mode()&os.ModeSticky == 0 {
		t.Fatalf("created backups dir mode = %v, want sticky 0777 fallback when chown cannot run", info.Mode())
	}

	if err := os.Chmod(backupsDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := target.load(ctx, bytes.NewReader([]byte("zip-bytes-2")), true); err != nil {
		t.Fatalf("second load = %v", err)
	}
	info, err = os.Stat(backupsDir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o750 {
		t.Fatalf("existing backups dir mode = %o, want 0750 preserved", info.Mode().Perm())
	}
}

func TestMongoToolTrapsSignalsAndDeletesTempConfig(t *testing.T) {
	if !strings.Contains(mongoTool, `trap 'rm -f "$file"' EXIT INT TERM HUP`) {
		t.Fatalf("mongoTool missing signal trap: %q", mongoTool)
	}

	ctx := context.Background()
	toolPath := filepath.Join(t.TempDir(), "fake-mongo")
	script := `#!/bin/sh
cfg=""
while [ "$#" -gt 0 ]; do
  if [ "$1" = "--config" ]; then
    cfg=$2
    shift 2
    continue
  fi
  shift
done
if [ -z "$cfg" ] || [ ! -f "$cfg" ]; then
  exit 2
fi
printf '%s\n' "$cfg"
kill -TERM "$PPID"
exit 143
`
	if err := os.WriteFile(toolPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", mongoTool, "sh", toolPath)
	cmd.Env = append(os.Environ(), "MONGO_INITDB_ROOT_USERNAME=root", "MONGO_INITDB_ROOT_PASSWORD=s3cret")
	out, _ := cmd.Output()
	cfgPath := strings.TrimSpace(string(out))
	if cfgPath == "" {
		t.Fatal("fake mongo tool did not receive --config temp file")
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatalf("temp config file %q still exists after SIGTERM: %v", cfgPath, err)
	}
}
