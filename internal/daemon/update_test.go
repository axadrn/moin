package daemon

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

type releaseFixture struct {
	version   string
	asset     string
	binary    []byte
	sums      []byte
	signature []byte
	target    string
	oldBody   []byte
}

func newReleaseFixture(t *testing.T, version string, body []byte) (*releaseFixture, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	origKeys := build.ReleaseKeys
	build.ReleaseKeys = []string{base64.StdEncoding.EncodeToString(pub)}
	t.Cleanup(func() { build.ReleaseKeys = origKeys })

	asset := build.Name + "-" + runtime.GOOS + "-" + runtime.GOARCH
	sum := sha256.Sum256(body)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + asset + "\n")
	sig := ed25519.Sign(priv, sums)

	dir := t.TempDir()
	target := filepath.Join(dir, build.Name)
	oldBody := []byte("#!/bin/sh\nprintf '%s\\n' '" + build.Name + " v1.0.0'\n")
	if err := os.WriteFile(target, oldBody, 0o755); err != nil {
		t.Fatal(err)
	}
	return &releaseFixture{
		version:   version,
		asset:     asset,
		binary:    body,
		sums:      sums,
		signature: sig,
		target:    target,
		oldBody:   oldBody,
	}, priv
}

func (f *releaseFixture) serve(t *testing.T) {
	t.Helper()
	prefix := "/download/" + f.version + "/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case prefix + "SHA256SUMS":
			_, _ = w.Write(f.sums)
		case prefix + "SHA256SUMS.sig":
			_, _ = w.Write(f.signature)
		case prefix + f.asset:
			_, _ = w.Write(f.binary)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	origReleases := build.Releases
	build.Releases = server.URL
	t.Cleanup(func() { build.Releases = origReleases })
}

func (f *releaseFixture) assertOldBinaryUntouched(t *testing.T) {
	t.Helper()
	got, err := os.ReadFile(f.target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(f.oldBody) {
		t.Fatalf("old binary was modified: got %q, want %q", got, f.oldBody)
	}
	entries, err := os.ReadDir(filepath.Dir(f.target))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != build.Name {
		t.Fatalf("leftover files after failed update: %v", entries)
	}
}

func fakeVersionScript(version string) []byte {
	return []byte(fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' '%s %s'\n", build.Name, version))
}

func TestInstallReleaseReplacesBinary(t *testing.T) {
	body := fakeVersionScript("v1.2.3")
	f, _ := newReleaseFixture(t, "v1.2.3", body)
	f.serve(t)
	if err := InstallRelease(context.Background(), f.version, f.target); err != nil {
		t.Fatalf("InstallRelease err = %v", err)
	}
	got, err := os.ReadFile(f.target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) {
		t.Fatalf("installed binary = %q, want %q", got, body)
	}
}

func TestInstallReleaseRejectsBadSignature(t *testing.T) {
	f, _ := newReleaseFixture(t, "v1.2.3", fakeVersionScript("v1.2.3"))
	f.signature[0] ^= 0xff
	f.serve(t)
	err := InstallRelease(context.Background(), f.version, f.target)
	if err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("InstallRelease err = %v, want signature error", err)
	}
	f.assertOldBinaryUntouched(t)
}

func TestInstallReleaseRejectsWrongChecksum(t *testing.T) {
	f, _ := newReleaseFixture(t, "v1.2.3", fakeVersionScript("v1.2.3"))
	f.binary = append(append([]byte{}, f.binary...), []byte("# tampered\n")...)
	f.serve(t)
	err := InstallRelease(context.Background(), f.version, f.target)
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("InstallRelease err = %v, want SHA-256 mismatch error", err)
	}
	f.assertOldBinaryUntouched(t)
}

func TestInstallReleaseRejectsOversizedDownload(t *testing.T) {
	origMax := maxBinarySize
	maxBinarySize = 64
	t.Cleanup(func() { maxBinarySize = origMax })

	body := append(fakeVersionScript("v1.2.3"), []byte(strings.Repeat("x", 128))...)
	f, _ := newReleaseFixture(t, "v1.2.3", body)
	f.serve(t)
	err := InstallRelease(context.Background(), f.version, f.target)
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("InstallRelease err = %v, want oversized download error", err)
	}
	f.assertOldBinaryUntouched(t)
}

func TestInstallReleaseRejectsWrongVersion(t *testing.T) {
	f, _ := newReleaseFixture(t, "v1.2.3", fakeVersionScript("v9.9.9"))
	f.serve(t)
	err := InstallRelease(context.Background(), f.version, f.target)
	if err == nil || !strings.Contains(err.Error(), "v9.9.9") {
		t.Fatalf("InstallRelease err = %v, want wrong version error", err)
	}
	f.assertOldBinaryUntouched(t)
}
