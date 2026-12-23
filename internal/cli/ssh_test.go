package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/axadrn/moin/internal/build"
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

func testComputer(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{{"prod", "prod", ""}, {"my-server", "my-server", ""}, {"web-1", "web-1", ""}}); err != nil {
		t.Fatal(err)
	}
}

func fakeSSH(t *testing.T, out string) string {
	testComputer(t)
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	fake := "#!/bin/sh\necho \"$@\" >> " + runs + "\nprintf '%s' '" + out + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return runs
}

func TestHereLineChecksTheVersion(t *testing.T) {
	dir := t.TempDir()
	for _, test := range []struct {
		says string
		code int
	}{
		{build.Name + " " + build.Version, 0},
		{build.Name + " v0.0.1", otherVersionCode},
		{"", notFound},
	} {
		binary := filepath.Join(dir, "moin")
		os.Remove(binary)
		if test.says != "" {
			fake := "#!/bin/sh\nif [ \"$1\" = version ]; then echo '" + test.says + "'; else echo \"ran $*\"; fi\n"
			if err := os.WriteFile(binary, []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		line := strings.ReplaceAll(hereLine("apps", "it's"), remoteBinary, binary)
		out, err := exec.Command("sh", "-c", line).Output()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		if code != test.code {
			t.Errorf("%q: exit %d, want %d", test.says, code, test.code)
		}
		if test.code == 0 && string(out) != "ran here apps it's\n" {
			t.Errorf("%q: ran %q", test.says, out)
		}
	}
	err := sshError("web-1", hereLine("apps"), exec.Command("sh", "-c", "exit 95").Run())
	if !errors.As(err, new(otherVersion)) || !strings.Contains(err.Error(), "`"+build.Name+" update`") {
		t.Errorf("exit 95 of a here line says %v", err)
	}
	if err := sshError("web-1", "docker load", exec.Command("sh", "-c", "exit 95").Run()); err != exitCode(95) {
		t.Errorf("exit 95 of another line says %v", err)
	}
}

func TestSSHControlPath(t *testing.T) {
	runtimeDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	dir := sshControlPath()
	want := filepath.Join(runtimeDir, build.Name+"-ssh")
	if dir != want {
		t.Fatalf("got %q, want %q", dir, want)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Type() != os.ModeDir {
		t.Fatalf("mode type %v, want dir", info.Mode().Type())
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("perm %o, want 700", info.Mode().Perm())
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		t.Fatalf("uid mismatch: %+v", info.Sys())
	}

	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := sshControlPath(); got != "" {
		t.Fatalf("expected empty control path for 0755 dir, got %q", got)
	}

	symlinkBase := t.TempDir()
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(symlinkBase, build.Name+"-ssh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", symlinkBase)
	if got := sshControlPath(); got != "" {
		t.Fatalf("expected empty control path for symlink, got %q", got)
	}

	t.Setenv("XDG_RUNTIME_DIR", "")
	cacheBase := t.TempDir()
	if len(filepath.Join(cacheBase, build.Name+"-ssh")) < 70 {
		t.Setenv("XDG_CACHE_HOME", cacheBase)
		if got := sshControlPath(); got != filepath.Join(cacheBase, build.Name+"-ssh") {
			t.Fatalf("got cache fallback %q, want %q", got, filepath.Join(cacheBase, build.Name+"-ssh"))
		}
	}
}

func TestSSHCommandMultiplexFlags(t *testing.T) {
	testComputer(t)
	runtimeDir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	expectedControl := "ControlPath=" + filepath.Join(runtimeDir, build.Name+"-ssh", "%C")

	nonTTY := sshCommand(context.Background(), "prod", "echo hi", false)
	for _, want := range []string{"ControlMaster=auto", "ControlPersist=60", expectedControl} {
		if !slices.Contains(nonTTY.Args, want) {
			t.Errorf("non-tty ssh args %v missing %q", nonTTY.Args, want)
		}
	}

	tty := sshCommand(context.Background(), "prod", "echo hi", true)
	if !slices.Contains(tty.Args, "-t") {
		t.Errorf("tty ssh args %v missing -t", tty.Args)
	}
	for _, forbidden := range []string{"ControlMaster=auto", "ControlPersist=60", expectedControl} {
		if slices.Contains(tty.Args, forbidden) {
			t.Errorf("tty ssh args %v unexpectedly contains %q", tty.Args, forbidden)
		}
	}
}
