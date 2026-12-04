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
	"github.com/axadrn/moin/internal/daemon"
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

// TestUpdateCheckOncePerHour asks GitHub once, keeps the answer for an
// hour, and asks again after it.
func TestUpdateCheckOncePerHour(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	asked := 0
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		http.Redirect(w, r, "/axadrn/moin/releases/tag/v1.2.3", http.StatusFound)
	}))
	defer github.Close()
	fakeReleases(t, github.URL+"/axadrn/moin/releases")

	now := time.Now()
	for _, at := range []time.Time{now, now.Add(time.Minute), now.Add(59 * time.Minute)} {
		if got := latestRelease(t.Context(), at); got != "v1.2.3" {
			t.Fatalf("latest = %q", got)
		}
	}
	if asked != 1 {
		t.Fatalf("asked GitHub %d times in an hour, want once", asked)
	}
	latestRelease(t.Context(), now.Add(61*time.Minute))
	if asked != 2 {
		t.Fatalf("asked GitHub %d times after an hour, want twice", asked)
	}
}

// TestUpdateCheckOffline keeps the last answer when GitHub does not
// answer, and waits an hour before it asks again.
func TestUpdateCheckOffline(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	file, _ := checkFile()
	now := time.Now()
	writeCheck(file, updateCheck{Checked: now.Add(-48 * time.Hour), Latest: "v1.0.0"})
	fakeReleases(t, "http://127.0.0.1:1/releases")
	if got := latestRelease(t.Context(), now); got != "v1.0.0" {
		t.Errorf("offline latest = %q, want the last answer", got)
	}
	if checkDue(readCheck(file), now.Add(30*time.Minute)) {
		t.Error("a failed check is due again within the hour")
	}
}

// TestUpdateCheckSwitch: with MOIN_NO_UPDATE_CHECK set, moin never asks.
func TestUpdateCheckSwitch(t *testing.T) {
	oldVersion := build.Version
	build.Version = "v1.0.0"
	t.Cleanup(func() { build.Version = oldVersion })
	t.Setenv(strings.ToUpper(build.Name)+"_NO_UPDATE_CHECK", "1")
	if askNewer(t.Context()) != nil {
		t.Error("asked for a newer release with the check turned off")
	}
}

// TestWarnNewer says so after the command when the answer is there, and
// says nothing when it is not.
func TestWarnNewer(t *testing.T) {
	oldVersion := build.Version
	build.Version = "v1.0.0"
	t.Cleanup(func() { build.Version = oldVersion })

	latest := make(chan string, 1)
	latest <- "v1.2.3"
	var out strings.Builder
	warnNewer(&out, latest)
	if !strings.Contains(out.String(), "v1.2.3 is out, you run v1.0.0") {
		t.Errorf("warning = %q", out.String())
	}

	out.Reset()
	start := time.Now()
	warnNewer(&out, make(chan string))
	if out.Len() > 0 || time.Since(start) > 2*answerWait {
		t.Errorf("no answer: printed %q after %s", out.String(), time.Since(start))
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
		if err := update(t.Context(), strings.Fields(word), nil, io.Discard); err == nil || err.Error() != want {
			t.Errorf("moin update %s:\n got %v\nwant %s", word, err, want)
		}
	}
}

// moin update --server updates that server: it asks for no app.
func TestUpdateServerAsksForNoApp(t *testing.T) {
	runs := fakeSSH(t, "")
	err := update(t.Context(), []string{"--server", "prod"}, nil, io.Discard)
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

// knownLatest is the newest release the check found, or this CLI's
// version when it is newer, as right after `moin update`. Nothing with
// the check turned off.
func TestKnownLatest(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MOIN_NO_UPDATE_CHECK", "")
	oldVersion := build.Version
	t.Cleanup(func() { build.Version = oldVersion })
	file, _ := checkFile()
	writeCheck(file, updateCheck{Checked: time.Now(), Latest: "v1.2.0"})

	for version, want := range map[string]string{"dev": "v1.2.0", "v1.1.0": "v1.2.0", "v1.3.0": "v1.3.0"} {
		build.Version = version
		if got := knownLatest(); got != want {
			t.Errorf("CLI %s: knownLatest = %q, want %q", version, got, want)
		}
	}
	t.Setenv("MOIN_NO_UPDATE_CHECK", "1")
	if got := knownLatest(); got != "" {
		t.Errorf("knownLatest = %q with the check turned off", got)
	}
}

// updateCommands update an older CLI first: `moin update --server <server>` puts
// the CLI's version on the server.
func TestUpdateCommands(t *testing.T) {
	oldVersion := build.Version
	t.Cleanup(func() { build.Version = oldVersion })
	build.Version = "v1.1.0"
	if got := strings.Join(updateCommands("server-1", "v1.2.0"), " && "); got != "moin update && moin update --server server-1" {
		t.Errorf("older CLI: %q", got)
	}
	build.Version = "v1.2.0"
	if got := strings.Join(updateCommands("server-1", "v1.2.0"), " && "); got != "moin update --server server-1" {
		t.Errorf("newest CLI: %q", got)
	}
}

// The backup key at an update: a server with a key of the old kind gets
// a new one, made on a terminal or given with --public-key, else the
// update stops before anything changes. A script that runs again with
// the same --public-key just updates.
func TestNewKeyFor(t *testing.T) {
	old := &daemon.BackupKey{Public: "age1qyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqszqgpqyqs3290gq"}
	pq := &daemon.BackupKey{Public: "age1pq1this"}
	for _, c := range []struct {
		name     string
		has      *daemon.BackupKey
		public   string
		terminal bool
		needs    bool
		stops    string
	}{
		{"old key, on a terminal", old, "", true, true, ""},
		{"old key, no terminal", old, "", false, false, "update --server prod --public-key <age1pq1…>"},
		{"old key, --public-key", old, "age1pq1this", false, true, ""},
		{"again, the same --public-key", pq, "age1pq1this", false, false, ""},
		{"again, another --public-key", pq, "age1pq1that", false, false, "backups set --server prod --public-key"},
		{"again, no --public-key", pq, "", false, false, ""},
		{"no key", nil, "", false, false, ""},
		{"no key, --public-key", nil, "age1pq1this", false, true, ""},
	} {
		needs, err := newKeyFor("prod", c.has, c.public, c.terminal)
		if needs != c.needs || (err == nil) != (c.stops == "") || err != nil && !strings.Contains(err.Error(), c.stops) {
			t.Errorf("%s: needs %v, %v", c.name, needs, err)
		}
	}
}
