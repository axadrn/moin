package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzSafeArchivePath(f *testing.F) {
	seeds := []string{
		"bind/data/file.txt",
		"bind/data/",
		"volume/media/logo.png",
		"../",
		"../etc/passwd",
		"/etc/passwd",
		"bind/data/../../x",
		"bind/data/\x00evil",
		"bind/data/file\x00.txt",
		`bind/data\..\x`,
		`bind\..\etc\passwd`,
		".",
		"..",
		"",
		"/",
		"bind",
		"volume",
		"bind/",
		"bind//data/a",
		"bind/./data/a",
		"bind/data/.",
		"bind/data/..",
		"bind/data/sub//file",
		"bind/data/file//",
		"other/data/file.txt",
		"volume/media/../other",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		got, err := safeArchivePath(raw)
		if err != nil {
			return
		}
		if got == "" {
			t.Fatalf("safeArchivePath(%q) accepted empty path", raw)
		}
		if strings.HasPrefix(raw, "/") || strings.HasPrefix(got, "/") || filepath.IsAbs(got) {
			t.Fatalf("safeArchivePath(%q) = %q, want strictly relative path", raw, got)
		}
		if strings.ContainsRune(raw, '\x00') || strings.ContainsRune(got, '\x00') {
			t.Fatalf("safeArchivePath(%q) = %q, contains NUL byte", raw, got)
		}
		if got != path.Clean(got) {
			t.Fatalf("safeArchivePath(%q) = %q, not clean (clean=%q)", raw, got, path.Clean(got))
		}
		if !filepath.IsLocal(filepath.FromSlash(got)) {
			t.Fatalf("safeArchivePath(%q) = %q, not local", raw, got)
		}
		parts := strings.Split(got, "/")
		if len(parts) < 2 || (parts[0] != "bind" && parts[0] != "volume") {
			t.Fatalf("safeArchivePath(%q) = %q, unexpected root prefix", raw, got)
		}
		for _, part := range parts {
			if part == "" || part == "." || part == ".." {
				t.Fatalf("safeArchivePath(%q) = %q, contains unsafe segment %q", raw, got, part)
			}
		}
	})
}

func FuzzSafeSymlink(f *testing.F) {
	seeds := []struct {
		rel    string
		target string
	}{
		{"link", "file.txt"},
		{"sub/link", "../file.txt"},
		{"sub/deep/link", "../../a/b"},
		{"link", ".."},
		{"link", "../outside"},
		{"sub/link", "../../outside"},
		{"sub/link", "/etc/passwd"},
		{"link", "/etc/shadow"},
		{"link", ""},
		{".", "file.txt"},
		{"link", "a\x00b"},
		{"sub/link", "a/../../.."},
		{"a/b/c", "../../../.."},
		{"a/b/c", "../../.."},
		{"link", "./sub/../ok.txt"},
		{"link", "sub/../../escape"},
	}
	for _, s := range seeds {
		f.Add(s.rel, s.target)
	}

	f.Fuzz(func(t *testing.T, rel, target string) {
		if rel != "." {
			cleanRel, err := safeArchivePath("bind/data/" + rel)
			if err != nil {
				return
			}
			var ok bool
			rel, ok = strings.CutPrefix(cleanRel, "bind/data/")
			if !ok {
				return
			}
		}
		if err := safeSymlink(rel, target); err != nil {
			return
		}
		if rel == "." {
			t.Fatalf("safeSymlink(%q, %q) accepted volume root symlink", rel, target)
		}
		if target == "" || strings.HasPrefix(target, "/") || filepath.IsAbs(target) || strings.ContainsRune(target, '\x00') {
			t.Fatalf("safeSymlink(%q, %q) accepted unsafe target", rel, target)
		}
		dest := path.Clean(path.Join(path.Dir(rel), target))
		if dest == ".." || strings.HasPrefix(dest, "../") || strings.HasPrefix(dest, "/") {
			t.Fatalf("safeSymlink(%q, %q) resolved to %q outside root", rel, target, dest)
		}
		const fakeRoot = "/volume-root"
		fullDest := filepath.Join(fakeRoot, filepath.FromSlash(dest))
		if !within(fakeRoot, fullDest) {
			t.Fatalf("safeSymlink(%q, %q) resolved to %q outside %q", rel, target, fullDest, fakeRoot)
		}
	})
}

type backupTarSpec struct {
	name     string
	kind     byte
	body     string
	link     string
	devmajor int64
	devminor int64
}

func buildFilesBackupTarGz(t *testing.T, entries []backupTarSpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: e.kind,
			Mode:     0o644,
			Size:     int64(len(e.body)),
			Linkname: e.link,
			Devmajor: e.devmajor,
			Devminor: e.devminor,
		}
		if e.kind == tar.TypeDir {
			hdr.Mode = 0o755
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if len(e.body) > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func assertFilesBackupIntact(t *testing.T, label, outsideSentinel, escapedFile, sqlitePath, sqliteWal string) {
	t.Helper()
	if got, err := os.ReadFile(outsideSentinel); err != nil || string(got) != "do-not-touch" {
		t.Fatalf("%s: outside sentinel = %q, %v; want do-not-touch", label, got, err)
	}
	if _, err := os.Lstat(escapedFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s: unexpected file outside target at %s: %v", label, escapedFile, err)
	}
	if got, err := os.ReadFile(sqlitePath); err != nil || string(got) != "sqlite-protected-bytes" {
		t.Fatalf("%s: app.db = %q, %v; want sqlite-protected-bytes", label, got, err)
	}
	if got, err := os.ReadFile(sqliteWal); err != nil || string(got) != "wal-protected-bytes" {
		t.Fatalf("%s: app.db-wal = %q, %v; want wal-protected-bytes", label, got, err)
	}
}

func TestBackupFilesRejectsSymlinkChainAndHardlinksAndDevices(t *testing.T) {
	b, bindData, _, _ := setupFilesApp(t)
	ctx := context.Background()
	engine := newFilesEngine(b, "shop", filesDatabase())

	outsideDir := filepath.Dir(bindData)
	outsideSentinel := filepath.Join(outsideDir, "outside-sentinel.txt")
	escapedFile := filepath.Join(outsideDir, "escaped.txt")
	sqlitePath := filepath.Join(bindData, "app.db")
	sqliteWal := filepath.Join(bindData, "app.db-wal")

	if err := os.WriteFile(outsideSentinel, []byte("do-not-touch"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sqlitePath, []byte("sqlite-protected-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sqliteWal, []byte("wal-protected-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	rejectedCases := []struct {
		label   string
		entries []backupTarSpec
	}{
		{
			label: "multi-hop symlink chain escaping root",
			entries: []backupTarSpec{
				{name: "bind/data/a", kind: tar.TypeSymlink, link: "b"},
				{name: "bind/data/b", kind: tar.TypeSymlink, link: ".."},
				{name: "bind/data/a/outside-sentinel.txt", kind: tar.TypeReg, body: "pwned"},
			},
		},
		{
			label: "nested multi-hop symlink chain escaping root",
			entries: []backupTarSpec{
				{name: "bind/data/sub", kind: tar.TypeDir},
				{name: "bind/data/sub/a", kind: tar.TypeSymlink, link: "b"},
				{name: "bind/data/sub/b", kind: tar.TypeSymlink, link: "../.."},
				{name: "bind/data/sub/a/escaped.txt", kind: tar.TypeReg, body: "pwned"},
			},
		},
		{
			label: "symlink chain targeting protected sqlite file",
			entries: []backupTarSpec{
				{name: "bind/data/a", kind: tar.TypeSymlink, link: "b"},
				{name: "bind/data/b", kind: tar.TypeSymlink, link: "."},
				{name: "bind/data/a/app.db", kind: tar.TypeReg, body: "corrupted-sqlite"},
			},
		},
		{
			label: "hardlink to sqlite file",
			entries: []backupTarSpec{
				{name: "bind/data/hardlink", kind: tar.TypeLink, link: "bind/data/app.db"},
			},
		},
		{
			label: "absolute symlink to /etc/shadow",
			entries: []backupTarSpec{
				{name: "bind/data/shadow", kind: tar.TypeSymlink, link: "/etc/shadow"},
			},
		},
		{
			label: "symlink over directory",
			entries: []backupTarSpec{
				{name: "bind/data/sub", kind: tar.TypeSymlink, link: "."},
				{name: "bind/data/sub", kind: tar.TypeDir},
			},
		},
	}

	for _, tc := range rejectedCases {
		archive := buildFilesBackupTarGz(t, tc.entries)
		if err := engine.Check(ctx, source{backup: bytes.NewReader(archive)}); err == nil {
			t.Errorf("%s: Check accepted unsafe archive", tc.label)
		}
		if err := engine.replace(ctx, bytes.NewReader(archive)); err == nil {
			t.Errorf("%s: replace accepted unsafe archive", tc.label)
		}
		assertFilesBackupIntact(t, tc.label, outsideSentinel, escapedFile, sqlitePath, sqliteWal)
	}

	deviceCases := []struct {
		label   string
		relName string
		entries []backupTarSpec
	}{
		{
			label:   "character device",
			relName: "null-dev",
			entries: []backupTarSpec{
				{name: "bind/data/null-dev", kind: tar.TypeChar, devmajor: 1, devminor: 3},
			},
		},
		{
			label:   "block device",
			relName: "disk-dev",
			entries: []backupTarSpec{
				{name: "bind/data/disk-dev", kind: tar.TypeBlock, devmajor: 8, devminor: 0},
			},
		},
		{
			label:   "fifo pipe",
			relName: "pipe-dev",
			entries: []backupTarSpec{
				{name: "bind/data/pipe-dev", kind: tar.TypeFifo},
			},
		},
	}

	for _, tc := range deviceCases {
		archive := buildFilesBackupTarGz(t, tc.entries)
		_ = engine.Check(ctx, source{backup: bytes.NewReader(archive)})
		_ = engine.replace(ctx, bytes.NewReader(archive))
		devPath := filepath.Join(bindData, tc.relName)
		if _, err := os.Lstat(devPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: device or special node was created at %s: %v", tc.label, devPath, err)
		}
		assertFilesBackupIntact(t, tc.label, outsideSentinel, escapedFile, sqlitePath, sqliteWal)
	}
}
