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
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
)

// fakeReleases points build.Releases at url for one test.
func fakeReleases(t *testing.T, url string) {
	old := build.Releases
	build.Releases = url
	t.Cleanup(func() { build.Releases = old })
}

// TestUpdateSelf installs a newer signed release over the CLI: the short
// timeout of the question to GitHub must not end the download.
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
	if err := updateSelf(t.Context(), path, io.Discard); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(binary) {
		t.Errorf("binary = %q, want the release", got)
	}
}

// TestUpdateCheckOncePerDay asks GitHub once, keeps the answer for a day,
// and asks again after it.
func TestUpdateCheckOncePerDay(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	asked := 0
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		http.Redirect(w, r, "/axadrn/moin/releases/tag/v1.2.3", http.StatusFound)
	}))
	defer github.Close()
	fakeReleases(t, github.URL+"/axadrn/moin/releases")

	now := time.Now()
	for _, at := range []time.Time{now, now.Add(time.Hour), now.Add(23 * time.Hour)} {
		if got := latestRelease(t.Context(), at); got != "v1.2.3" {
			t.Fatalf("latest = %q", got)
		}
	}
	if asked != 1 {
		t.Fatalf("asked GitHub %d times in a day, want once", asked)
	}
	latestRelease(t.Context(), now.Add(25*time.Hour))
	if asked != 2 {
		t.Fatalf("asked GitHub %d times after a day, want twice", asked)
	}
}

// TestUpdateCheckOffline keeps the last answer when GitHub does not
// answer, and waits a day before it asks again.
func TestUpdateCheckOffline(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	file, _ := checkFile()
	now := time.Now()
	writeCheck(file, updateCheck{Checked: now.Add(-48 * time.Hour), Latest: "v1.0.0"})
	fakeReleases(t, "http://127.0.0.1:1/releases")
	if got := latestRelease(t.Context(), now); got != "v1.0.0" {
		t.Errorf("offline latest = %q, want the last answer", got)
	}
	if checkDue(readCheck(file), now.Add(time.Hour)) {
		t.Error("a failed check is due again within the hour, want a day")
	}
}

// moin update with a word, as it took a server or a catalog app before,
// says the new form. It never acts on it.
func TestUpdateWord(t *testing.T) {
	testLaptop(t)
	for word, want := range map[string]string{
		"prod":                  "moin update takes no word. The server is --server prod. Type: `moin update --server prod`",
		"umami":                 "moin update takes no word. A server is --server, a catalog app is --app. Type: `moin update --server <server>` or `moin update --app <app> --server <server>`",
		"umami --server prod":   "moin update takes no word. The app is a flag. Type: `moin update --app <app> --server prod`",
		"prod --version 2.15.1": "moin update takes no word. The app is a flag. Type: `moin update --app <app> --server <server> --version <version>`",
		"203.0.113.7":           "moin update takes no word. The server is a flag. Type: `moin update --server <server>`",
	} {
		if err := update(t.Context(), strings.Fields(word), io.Discard); err == nil || err.Error() != want {
			t.Errorf("moin update %s:\n got %v\nwant %s", word, err, want)
		}
	}
}

// moin update --server updates that server: it asks for no app.
func TestUpdateServerAsksForNoApp(t *testing.T) {
	runs := fakeSSH(t, "")
	err := update(t.Context(), []string{"--server", "prod"}, io.Discard)
	if err != nil && strings.Contains(err.Error(), "app") {
		t.Errorf("err = %v, want no question for an app", err)
	}
	if ran := readFile(t, runs); !strings.Contains(ran, "prod") {
		t.Errorf("ssh ran %q, want it to reach prod", ran)
	}
}

// An empty --app or --server, like a script's empty $SERVER, stops. It is
// never read as left out: update would update something else.
func TestEmptyFlagStops(t *testing.T) {
	runs := fakeSSH(t, "")
	for args, want := range map[string]string{
		`update --app  --server web-1`:       "--app is empty. Type: `moin update --app <app> --server web-1`",
		`update --server `:                   "--server is empty. Type: `moin update --server <server>`",
		`logs --app shop --server `:          "--server is empty. Type: `moin logs --app shop --server <server>`",
		`logs --app  --server hunter22`:      "--app is empty. Type: `moin logs --app <app> --server <server>`",
		`exec --app  --server web-1 -- ls`:   "--app is empty. Type: `moin exec --app <app> --server web-1 -- <command>`",
		`sql --tables --app  --server web-1`: "--app is empty. Type: `moin sql --app <app> --server web-1 --tables`",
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
