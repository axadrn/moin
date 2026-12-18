package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
	list, err := DeploysHere(dir, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if got := list[0].Message; got != "Add upload]0;owned" {
		t.Fatalf("message %q, want one line without control characters", got)
	}
}
