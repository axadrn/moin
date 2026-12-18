package cli

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

func fakeReleases(t *testing.T, url string) {
	old := build.Releases
	build.Releases = url
	t.Cleanup(func() { build.Releases = old })
}

func TestUpdateSelf(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake release is a shell script")
	}
	public, private, _ := ed25519.GenerateKey(nil)
	oldKeys, oldVersion := build.ReleaseKeys, build.Version
	build.ReleaseKeys, build.Version = []string{base64.StdEncoding.EncodeToString(public)}, "v1.0.0"
	t.Cleanup(func() { build.ReleaseKeys, build.Version = oldKeys, oldVersion })

	binary := []byte("#!/bin/sh\necho moin v1.2.3\n")
	sum := sha256.Sum256(binary)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + build.Name + "-" + runtime.GOOS + "-" + runtime.GOARCH + "\n")
	files := map[string][]byte{
		"/releases/download/v1.2.3/SHA256SUMS":                                                sums,
		"/releases/download/v1.2.3/SHA256SUMS.sig":                                            ed25519.Sign(private, sums),
		"/releases/download/v1.2.3/" + build.Name + "-" + runtime.GOOS + "-" + runtime.GOARCH: binary,
	}
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases/latest" {
			http.Redirect(w, r, "/releases/tag/v1.2.3", http.StatusFound)
			return
		}
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	defer github.Close()
	fakeReleases(t, github.URL+"/releases")

	path := filepath.Join(t.TempDir(), build.Name)
	if err := os.WriteFile(path, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if installed, err := updateSelf(t.Context(), path, io.Discard); err != nil || !installed {
		t.Fatalf("update: installed %v, %v", installed, err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(binary) {
		t.Errorf("binary = %q, want the release", got)
	}
}

func TestEmptyFlagStops(t *testing.T) {
	runs := fakeSSH(t, "")
	for args, want := range map[string]string{
		`app update --app  --server web-1`:       "--app is empty. Type: `moin app update --app <app> --server web-1`",
		`server update --server `:                "--server is empty. Type: `moin server update --server <server>`",
		`app logs --app shop --server `:          "--server is empty. Type: `moin app logs --app shop --server <server>`",
		`app logs --app  --server hunter22`:      "--app is empty. Type: `moin app logs --app <app> --server <server>`",
		`app exec --app  --server web-1 -- ls`:   "--app is empty. Type: `moin app exec --app <app> --server web-1 -- <command>`",
		`app sql --tables --app  --server web-1`: "--app is empty. Type: `moin app sql --app <app> --server web-1 --tables`",
	} {
		words := strings.Split(args, " ")
		err := run(t.Context(), words, strings.NewReader(""), io.Discard)
		if err == nil || err.Error() != want {
			t.Errorf("moin %s:\n got %v\nwant %s", args, err, want)
		}
	}
	if ran := readFile(t, runs); ran != "" {
		t.Errorf("ssh ran %q, want nothing", ran)
	}
}

func TestUpdateStopsOnAnOldKey(t *testing.T) {
	dir := t.TempDir()
	config, key := filepath.Join(dir, "config.yml"), filepath.Join(dir, "backup.key")
	for _, test := range []struct{ config, key, want string }{
		{"", "", ""},
		{"backup_key:\n    public: age1pq1new\n", "AGE-SECRET-KEY-PQ-1NEW\n", ""},
		{"backup_key:\n    public: age1old\n", "AGE-SECRET-KEY-PQ-1NEW\n", "backup_key"},
		{"backup_key:\n    public: age1pq1new\n", "AGE-SECRET-KEY-1OLD\n", "server_key"},
	} {
		os.Remove(config)
		os.Remove(key)
		if test.config != "" {
			os.WriteFile(config, []byte(test.config), 0o600)
			os.WriteFile(key, []byte(test.key), 0o600)
		}
		out, err := exec.Command("sh", "-c", oldKeysLine(config, key)).Output()
		if got := strings.TrimSpace(string(out)); err != nil || got != test.want {
			t.Errorf("config %q, key %q: found %q %v, want %q", test.config, test.key, got, err, test.want)
		}
	}
	fakeSSH(t, "backup_key\n")
	if err := checkOldKeys(t.Context(), "web-1"); err == nil || !strings.Contains(err.Error(), "backup set --server web-1 --new-key") {
		t.Fatalf("an old backup key: %v", err)
	}
}
