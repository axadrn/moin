package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	for name, body := range files {
		err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = archive.Write([]byte(body))
	}
	archive.Close()
	compressed.Close()
	return out.Bytes()
}

func TestUnpackRefusesPathsOutsideTheSource(t *testing.T) {
	for _, name := range []string{"../evil", "a/../../evil", "/etc/evil"} {
		dir := t.TempDir()
		err := unpack(bytes.NewReader(tarball(t, map[string]string{name: "x"})), filepath.Join(dir, "src"))
		if name == "/etc/evil" {
			if _, statErr := os.Stat(filepath.Join(dir, "src", "etc", "evil")); err != nil || statErr != nil {
				t.Fatalf("%s: err = %v, stat = %v", name, err, statErr)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "leaves the source directory") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestCommitMessageIsOneCleanLine(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	start := protocol.DeployStart{App: "shop", Number: 1, SourceFile: filepath.Join(dir, "missing"), Message: "Add upload\x1b]0;owned\x07\r\nsecond line"}
	r, err := a.startRecord(start, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	r.end(nil)
	list, err := DeploysOnServer(dir, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if got := list[0].Message; got != "Add upload]0;owned" {
		t.Fatalf("message %q, want one line without control characters", got)
	}
}

func TestLockAppFailsClosedWhenFileLockFails(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	lockPath := a.lockFile("shop")
	if err := os.MkdirAll(lockPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := a.lockApp("shop"); err == nil {
		t.Fatal("lockApp succeeded when lock file is a directory")
	}
	if err := os.RemoveAll(lockPath); err != nil {
		t.Fatal(err)
	}
	unlock, err := a.lockApp("shop")
	if err != nil {
		t.Fatalf("lockApp after clearing blocker: %v", err)
	}
	unlock()
}

func TestCurrentDeployErrorsOnCorruptAppJSON(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if current, err := a.currentDeploy("missing"); err != nil || current != 0 {
		t.Fatalf("missing app = (%d, %v), want (0, nil)", current, err)
	}
	if err := os.MkdirAll(a.appDir("broken"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.appFile("broken"), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.currentDeploy("broken"); err == nil {
		t.Fatal("currentDeploy succeeded on corrupt app.json")
	}
}

func TestSaveJSONAtomicAndReturnsError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "base.json")
	if err := saveJSON(path, map[string]string{"ok": "yes"}); err != nil {
		t.Fatalf("saveJSON: %v", err)
	}
	body, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(body), `"ok":"yes"`) {
		t.Fatalf("saved body = %q, %v", body, err)
	}
	blockingDir := filepath.Join(dir, "as-dir")
	if err := os.MkdirAll(blockingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(blockingDir, map[string]string{"ok": "no"}); err == nil {
		t.Fatal("saveJSON succeeded when target is a directory")
	}
}

func TestStartPreviousAgainReportsRollbackFailure(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	v1 := a.deployDir("shop", 1)
	if err := os.MkdirAll(v1, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := saveJSON(filepath.Join(v1, "compose.json"), map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}); err != nil {
		t.Fatal(err)
	}
	fakeCommand(t, "docker", `echo "boom" >&2; exit 1`)
	d := &deployRun{
		start:       protocol.DeployStart{App: "shop", Number: 2},
		composeJSON: filepath.Join(a.deployDir("shop", 2), "compose.json"),
		logf:        func(string, ...any) {},
	}
	err := a.startPreviousAgain(t.Context(), d, 1, errors.New("v2 crashed"))
	if err == nil || !strings.Contains(err.Error(), "v2 crashed") || !strings.Contains(err.Error(), "v1 did not start again either") {
		t.Fatalf("startPreviousAgain err = %v, want both v2 crashed and v1 did not start again either", err)
	}
}
