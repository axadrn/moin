package cli

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
)

func TestShellJoin(t *testing.T) {
	words := []string{"psql", "-c", "select 'a'; drop table x", "$HOME", "it's"}
	out, err := exec.Command("sh", "-c", "printf '%s\\n' "+shellJoin(words)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := "psql\n-c\nselect 'a'; drop table x\n$HOME\nit's\n"; string(out) != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestGoArch(t *testing.T) {
	for machine, want := range map[string]string{"x86_64": "amd64", "aarch64\n": "arm64", "armv7l": ""} {
		if got := goArch(machine); got != want {
			t.Errorf("goArch(%q) = %q, want %q", machine, got, want)
		}
	}
}

func TestOldDaemon(t *testing.T) {
	for version, want := range map[string]bool{"v1.0.0-beta.37": true, "v1.0.0-beta.9": true, "v1.0.0-beta.38": false, "v1.0.0": false, "dev": false, "": false} {
		if got := oldDaemon(version); got != want {
			t.Errorf("oldDaemon(%q) = %v, want %v", version, got, want)
		}
	}
}

func TestReleaseNumber(t *testing.T) {
	for text, want := range map[string]int{"v3": 3, "12": 12} {
		if got, err := releaseNumber(text); err != nil || got != want {
			t.Errorf("releaseNumber(%q) = %d, %v", text, got, err)
		}
	}
	for _, text := range []string{"v0", "three", ""} {
		if _, err := releaseNumber(text); err == nil {
			t.Errorf("releaseNumber(%q): want an error", text)
		}
	}
}

func TestCatalog(t *testing.T) {
	entries, err := catalogEntries()
	if err != nil || len(entries) == 0 {
		t.Fatalf("catalog = %d apps, %v", len(entries), err)
	}
	for _, entry := range entries {
		if entry.Title == "" || entry.Pitch == "" {
			t.Errorf("%s has no name or pitch in its app.md", entry.Name)
		}
	}
}

func TestPickRelease(t *testing.T) {
	releases := []daemon.Release{
		{DeployRecord: daemon.DeployRecord{Number: 5, Live: true, Commit: "3f2a9c1e0b4d"}},
		{DeployRecord: daemon.DeployRecord{Number: 4, Image: "ghcr.io/ada/shop:main", ImageID: "9b1c2d3e4f5a"}},
		{DeployRecord: daemon.DeployRecord{Number: 3}, Before: true},
	}
	for answer, want := range map[string]int{"": 3, "v4": 4, "\x1b[A": 4} {
		got, err := pickRelease(t.Context(), on(answer), "shop", releases, time.Now())
		if err != nil || got != want {
			t.Errorf("answer %q: v%d, %v; want v%d", answer, got, err, want)
		}
	}
	if _, err := pickRelease(t.Context(), on(""), "shop", releases[:1], time.Now()); err == nil {
		t.Error("only the live release: want an error")
	}
}

func TestDeployNeedsTheApp(t *testing.T) {
	runs := fakeSSH(t, `{"apps": []}`)
	err := run(t.Context(), []string{"deploy", "--catalog", "umami", "--server", "prod"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "Type: `moin deploy --app <app> --server prod --catalog <name>`") {
		t.Errorf("deploy --catalog umami: %v", err)
	}
	if ran := readFile(t, runs); strings.Contains(ran, "deploy") {
		t.Errorf("it deployed: %q", ran)
	}
}

func testLaptop(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{{"prod", "prod", ""}, {"my-server", "my-server", ""}, {"web-1", "web-1", ""}}); err != nil {
		t.Fatal(err)
	}
}

func fakeSSH(t *testing.T, out string) string {
	testLaptop(t)
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nprintf '%s' '" + out + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return runs
}

func TestQuietJSONNeverAsks(t *testing.T) {
	runs := fakeSSH(t, `{"total": 3}`)
	var answer struct {
		Total int `json:"total"`
	}
	if err := quietJSON(context.Background(), "prod", []string{"knocks"}, &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Total != 3 {
		t.Errorf("total = %d, want 3", answer.Total)
	}
	args, err := os.ReadFile(runs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(args), "-o BatchMode=yes ") {
		t.Errorf("ssh ran with %q, want BatchMode first", args)
	}
}

func TestUpdateStopsOnAnOldDaemon(t *testing.T) {
	runs := fakeSSH(t, "x86_64\ndocker\n"+build.Name+" v1.0.0-beta.37\n")
	err := updateServer(context.Background(), "prod", "", nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "daemon uninstall") {
		t.Fatalf("err = %v, want the uninstall hint", err)
	}
	args, _ := os.ReadFile(runs)
	if n := strings.Count(string(args), "\n"); n != 1 {
		t.Errorf("ssh ran %d times, want only the look", n)
	}
}

func TestUpdateStopsOnAnOldDocker(t *testing.T) {
	runs := fakeSSH(t, "")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in *version*--format*) echo 27.5.1 ;; *) printf 'x86_64\\ndocker\\n" + build.Name + " dev\\n' ;; esac\n"
	if err := os.WriteFile(filepath.Join(filepath.Dir(runs), "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	err := updateServer(t.Context(), "prod", "", nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "Docker 27.5.1") {
		t.Fatalf("err = %v, want the Docker message", err)
	}
	if n := strings.Count(readFile(t, runs), "\n"); n != 2 {
		t.Errorf("ssh ran %d times, want the look and the Docker version only", n)
	}
}

func failingSSH(t *testing.T, code int) {
	testLaptop(t)
	dir := t.TempDir()
	fake := "#!/bin/sh\nexit " + strconv.Itoa(code) + "\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestSSHErrors(t *testing.T) {
	failingSSH(t, 127)
	var answer any
	err := sshJSON(t.Context(), "prod", []string{"bucket"}, nil, &answer)
	if err == nil || err.Error() != "prod has no moin yet. Set it up with `moin servers add prod`" || unreachable(err) != "no moin" {
		t.Errorf("127: %v", err)
	}
	failingSSH(t, 255)
	err = quietJSON(t.Context(), "prod", []string{"apps"}, &answer)
	if err == nil || !strings.Contains(err.Error(), "ssh-add") || unreachable(err) != "unreachable" {
		t.Errorf("255: %v", err)
	}
}

func TestHereUsageSaysUpdate(t *testing.T) {
	err := here(t.Context(), []string{"bucket", "what"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "moin update --server <server>") {
		t.Errorf("err = %v", err)
	}
}
