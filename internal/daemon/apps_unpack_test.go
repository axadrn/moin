package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

type tarEntry struct {
	name string
	body []byte
	mode int64
}

func makeUnpackTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		mode := entry.mode
		if mode == 0 {
			mode = 0o644
		}
		if err := tw.WriteHeader(&tar.Header{
			Name:     entry.name,
			Mode:     mode,
			Size:     int64(len(entry.body)),
			Typeflag: tar.TypeReg,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.body); err != nil {
			t.Fatal(err)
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

func TestUnpackSizeLimit(t *testing.T) {
	withinLimit := makeUnpackTarGz(t, []tarEntry{
		{name: "a.txt", body: bytes.Repeat([]byte("a"), 500)},
		{name: "b.txt", body: bytes.Repeat([]byte("b"), 500)},
	})
	dir := t.TempDir()
	if err := unpackLimited(bytes.NewReader(withinLimit), dir, 1000); err != nil {
		t.Fatalf("exact limit failed: %v", err)
	}

	cumulative := makeUnpackTarGz(t, []tarEntry{
		{name: "a.txt", body: bytes.Repeat([]byte("a"), 600)},
		{name: "b.txt", body: bytes.Repeat([]byte("b"), 600)},
	})
	if err := unpackLimited(bytes.NewReader(cumulative), t.TempDir(), 1000); err == nil || !strings.Contains(err.Error(), "too big once unpacked") {
		t.Fatalf("cumulative overflow err = %v, want unpacked size error", err)
	}

	single := makeUnpackTarGz(t, []tarEntry{
		{name: "big.bin", body: bytes.Repeat([]byte("x"), 1001)},
	})
	if err := unpackLimited(bytes.NewReader(single), t.TempDir(), 1000); err == nil || !strings.Contains(err.Error(), "too big once unpacked") {
		t.Fatalf("single file overflow err = %v, want unpacked size error", err)
	}
}

func TestUnpackStripsWorldWritableBits(t *testing.T) {
	oldUmask := syscall.Umask(0)
	defer syscall.Umask(oldUmask)

	archive := makeUnpackTarGz(t, []tarEntry{
		{name: "all.sh", body: []byte("#!/bin/sh\n"), mode: 0o777},
		{name: "world.txt", body: []byte("hi"), mode: 0o666},
		{name: "exec.sh", body: []byte("#!/bin/sh\n"), mode: 0o755},
		{name: "plain.txt", body: []byte("ok"), mode: 0o644},
		{name: "private.txt", body: []byte("no"), mode: 0o400},
	})
	dir := t.TempDir()
	if err := unpack(bytes.NewReader(archive), dir); err != nil {
		t.Fatal(err)
	}

	want := map[string]fs.FileMode{
		"all.sh":      0o755,
		"world.txt":   0o644,
		"exec.sh":     0o755,
		"plain.txt":   0o644,
		"private.txt": 0o600,
	}
	for name, expected := range want {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != expected {
			t.Errorf("%s mode = %04o, want %04o", name, got, expected)
		}
		if info.Mode().Perm()&0o022 != 0 {
			t.Errorf("%s is group/world writable: %04o", name, info.Mode().Perm())
		}
	}
}
