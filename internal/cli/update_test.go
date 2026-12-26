package cli

import (
	"context"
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
)

func fakeReleases(t *testing.T, url string) {
	old := build.Releases
	build.Releases = url
	t.Cleanup(func() { build.Releases = old })
}

func TestUpdateSelf(t *testing.T) {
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

func TestLatestReleaseWritesCheckedOnlyAfterAnswer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var hits atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/releases/tag/v1.2.3", http.StatusFound)
	}))
	defer github.Close()
	fakeReleases(t, github.URL+"/releases")

	now := time.Now()
	if got := latestRelease(context.Background(), now); got != "" {
		t.Fatalf("failed check returned %q", got)
	}
	file, err := checkFile()
	if err != nil {
		t.Fatal(err)
	}
	check := readCheck(file)
	if !check.Checked.IsZero() {
		t.Fatalf("failed check wrote Checked = %v", check.Checked)
	}
	if check.FailedAt.IsZero() {
		t.Fatal("failed check did not write FailedAt")
	}

	fail.Store(false)
	if got := latestRelease(context.Background(), now.Add(time.Second)); got != "" {
		t.Fatalf("check within failBackoff returned %q, want empty", got)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("check within failBackoff hit server: hits = %d, want 1", got)
	}
	if got := latestRelease(context.Background(), now.Add(failBackoff-time.Second)); got != "" {
		t.Fatalf("check before failBackoff elapsed returned %q, want empty", got)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("check before failBackoff elapsed hit server: hits = %d, want 1", got)
	}

	if got := latestRelease(context.Background(), now.Add(failBackoff)); got != "v1.2.3" {
		t.Fatalf("retry after failBackoff returned %q, want v1.2.3", got)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("hits = %d, want 2", got)
	}
	check = readCheck(file)
	if check.Checked.IsZero() || !check.FailedAt.IsZero() || check.Latest != "v1.2.3" {
		t.Fatalf("successful check saved %+v, want Checked set, FailedAt zero, Latest v1.2.3", check)
	}
	if got := latestRelease(context.Background(), now.Add(failBackoff+time.Second)); got != "v1.2.3" {
		t.Fatalf("cached check returned %q, want v1.2.3", got)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("cached check hit server again: hits = %d", got)
	}
}

func TestWarnNewerCapsWait(t *testing.T) {
	oldWait, oldVersion := warnWait, build.Version
	warnWait, build.Version = 10*time.Millisecond, "v1.0.0"
	t.Cleanup(func() { warnWait, build.Version = oldWait, oldVersion })

	var out strings.Builder
	warnNewer(&out, make(chan string))
	if out.Len() != 0 {
		t.Fatalf("slow check wrote %q", out.String())
	}

	ready := make(chan string, 1)
	ready <- "v1.2.0"
	warnNewer(&out, ready)
	if !strings.Contains(out.String(), "v1.2.0 is out") {
		t.Fatalf("ready check wrote %q, want update notice", out.String())
	}
}

func TestUpdateServerRepairsDaemonWhenVersionMatches(t *testing.T) {
	oldVersion := build.Version
	build.Version = "v1.2.3"
	t.Cleanup(func() { build.Version = oldVersion })
	testComputer(t)

	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	failMark := filepath.Join(dir, "fail-daemon")
	fake := "#!/bin/sh\n" +
		"echo \"$@\" >> '" + runs + "'\n" +
		"case \"$*\" in\n" +
		"*docker*version*) printf '28.0.0\\n' ;;\n" +
		"*systemctl*) [ ! -f '" + failMark + "' ] || exit 1 ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var out strings.Builder
	info := serverInfo{version: "v1.2.3", arch: "amd64"}
	if err := updateServer(t.Context(), "web-1", info, &out); err != nil {
		t.Fatalf("updateServer: %v", err)
	}
	if !strings.Contains(out.String(), "v1.2.3 already") {
		t.Fatalf("output = %q, want already message", out.String())
	}
	ran, _ := os.ReadFile(runs)
	if !strings.Contains(string(ran), "systemctl is-active") || !strings.Contains(string(ran), "systemctl restart") {
		t.Fatalf("ssh commands missing daemon check:\n%s", ran)
	}

	if err := os.WriteFile(failMark, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := updateServer(t.Context(), "web-1", info, &out); err == nil {
		t.Fatal("expected error when daemon check fails")
	}
}

func TestUpdateServerVerifiesDaemonAfterUpgrade(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(nil)
	oldKeys, oldVersion := build.ReleaseKeys, build.Version
	build.ReleaseKeys, build.Version = []string{base64.StdEncoding.EncodeToString(public)}, "v1.2.3"
	t.Cleanup(func() { build.ReleaseKeys, build.Version = oldKeys, oldVersion })
	testComputer(t)

	binary := []byte("#!/bin/sh\necho moin v1.2.3\n")
	sum := sha256.Sum256(binary)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + build.Name + "-linux-amd64\n")
	files := map[string][]byte{
		"/releases/download/v1.2.3/SHA256SUMS":                     sums,
		"/releases/download/v1.2.3/SHA256SUMS.sig":                 ed25519.Sign(private, sums),
		"/releases/download/v1.2.3/" + build.Name + "-linux-amd64": binary,
	}
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	defer github.Close()
	fakeReleases(t, github.URL+"/releases")

	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	failMark := filepath.Join(dir, "fail-daemon")
	fake := "#!/bin/sh\n" +
		"echo \"$@\" >> '" + runs + "'\n" +
		"case \"$*\" in\n" +
		"*docker*version*) printf '28.0.0\\n' ;;\n" +
		"*systemctl*) [ ! -f '" + failMark + "' ] || exit 1 ;;\n" +
		"*) cat >/dev/null ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	info := serverInfo{version: "v1.0.0-beta.53", arch: "amd64"}
	var out strings.Builder
	if err := updateServer(t.Context(), "web-1", info, &out); err != nil {
		t.Fatalf("updateServer: %v", err)
	}
	if !strings.Contains(out.String(), "web-1 runs "+build.Name+" v1.2.3") {
		t.Fatalf("output = %q, want updated message", out.String())
	}
	ran, _ := os.ReadFile(runs)
	if !strings.Contains(string(ran), "sha256sum") || !strings.Contains(string(ran), "systemctl reset-failed") || !strings.Contains(string(ran), "systemctl restart") {
		t.Fatalf("ssh commands missing install or daemon verification:\n%s", ran)
	}

	if err := os.WriteFile(failMark, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := updateServer(t.Context(), "web-1", info, &out); err == nil {
		t.Fatal("expected error when daemon stays failed after upgrade")
	}
	if strings.Contains(out.String(), "web-1 runs "+build.Name+" v1.2.3") {
		t.Fatalf("output reported success despite failed daemon: %q", out.String())
	}
}

func TestDaemonCheckScriptRestartsStoppedOrStaleDaemon(t *testing.T) {
	unit := build.Name + "-daemon"
	servicePath := "/etc/systemd/system/" + unit + ".service"

	cases := []struct {
		name        string
		restart     bool
		hasUnit     bool
		active      bool
		staysDead   bool
		exeSuffix   string
		wantRestart bool
		wantErr     bool
	}{
		{name: "no unit installed", hasUnit: false, active: false, wantRestart: false},
		{name: "stopped daemon", hasUnit: true, active: false, wantRestart: true},
		{name: "stale running binary", hasUnit: true, active: true, exeSuffix: " (deleted)", wantRestart: true},
		{name: "current running binary", hasUnit: true, active: true, exeSuffix: "", wantRestart: false},
		{name: "upgrade restarts current binary", restart: true, hasUnit: true, active: true, exeSuffix: "", wantRestart: true},
		{name: "upgrade recovers failed daemon", restart: true, hasUnit: true, active: false, wantRestart: true},
		{name: "upgrade fails on dead daemon", restart: true, hasUnit: true, active: false, staysDead: true, wantRestart: true, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			unitFile := filepath.Join(dir, unit+".service")
			binary := filepath.Join(dir, build.Name)
			if err := os.WriteFile(binary, []byte("bin"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.hasUnit {
				if err := os.WriteFile(unitFile, []byte("[Unit]\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.active {
				if err := os.WriteFile(filepath.Join(dir, "active"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "exe"), []byte(binary+tc.exeSuffix+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			bin := t.TempDir()
			restartAction := "touch '" + filepath.Join(dir, "active") + "'"
			if tc.staysDead {
				restartAction = "rm -f '" + filepath.Join(dir, "active") + "'"
			}
			systemctl := "#!/bin/sh\n" +
				"echo \"$*\" >> '" + filepath.Join(dir, "systemctl.log") + "'\n" +
				"case \"$1\" in\n" +
				"is-active) [ -f '" + filepath.Join(dir, "active") + "' ] ;;\n" +
				"show) echo 42 ;;\n" +
				"restart) " + restartAction + " ;;\n" +
				"reset-failed) exit 0 ;;\n" +
				"esac\n"
			readlink := "#!/bin/sh\nif [ \"$1\" = -f ]; then printf '%s\\n' \"$2\"; else cat '" + filepath.Join(dir, "exe") + "'; fi\n"
			sleep := "#!/bin/sh\nexit 0\n"
			for name, body := range map[string]string{"systemctl": systemctl, "readlink": readlink, "sleep": sleep} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			script := strings.ReplaceAll(daemonCheckScript(tc.restart), servicePath, unitFile)
			script = strings.ReplaceAll(script, remoteBinary, binary)
			cmd := exec.Command("sh", "-c", script)
			cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
			output, err := cmd.CombinedOutput()
			if (err != nil) != tc.wantErr {
				t.Fatalf("daemonCheckScript(%v) err = %v, wantErr %v\n%s", tc.restart, err, tc.wantErr, output)
			}

			log, _ := os.ReadFile(filepath.Join(dir, "systemctl.log"))
			restarted := strings.Contains(string(log), "restart "+unit)
			if restarted != tc.wantRestart {
				t.Fatalf("restarted = %v, want %v; log:\n%s", restarted, tc.wantRestart, log)
			}
		})
	}
}
