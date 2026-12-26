package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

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

func TestOnServerLineChecksTheVersion(t *testing.T) {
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
		line := strings.ReplaceAll(onServerLine("apps", "it's"), remoteBinary, binary)
		out, err := exec.Command("sh", "-c", line).Output()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		}
		if code != test.code {
			t.Errorf("%q: exit %d, want %d", test.says, code, test.code)
		}
		if test.code == 0 && string(out) != "ran on-server apps it's\n" {
			t.Errorf("%q: ran %q", test.says, out)
		}
	}
	err := sshError("web-1", onServerLine("apps"), exec.Command("sh", "-c", "exit 95").Run())
	if !errors.As(err, new(otherVersion)) || !strings.Contains(err.Error(), "`"+build.Name+" update`") {
		t.Errorf("exit 95 of an on-server line says %v", err)
	}
	if err := sshError("web-1", "docker load", exec.Command("sh", "-c", "exit 95").Run()); err != exitCode(95) {
		t.Errorf("exit 95 of another line says %v", err)
	}
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "m-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestSSHControlPath(t *testing.T) {
	runtimeDir := shortTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	dir := sshControlPath()
	want := filepath.Join(runtimeDir, build.Name+"-ssh")
	if dir != want {
		t.Fatalf("got %q, want %q", dir, want)
	}
	if len(dir) > maxControlDir {
		t.Fatalf("control path %q exceeds %d bytes", dir, maxControlDir)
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

	symlinkBase := shortTempDir(t)
	target := shortTempDir(t)
	if err := os.Symlink(target, filepath.Join(symlinkBase, build.Name+"-ssh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", symlinkBase)
	if got := sshControlPath(); got != "" {
		t.Fatalf("expected empty control path for symlink, got %q", got)
	}

	longDir := filepath.Join(t.TempDir(), strings.Repeat("a", 40))
	cacheBase := shortTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", longDir)
	t.Setenv("XDG_CACHE_HOME", cacheBase)
	wantCache := filepath.Join(cacheBase, build.Name+"-ssh")
	if got := sshControlPath(); got != wantCache {
		t.Fatalf("got cache fallback %q, want %q", got, wantCache)
	}

	t.Setenv("XDG_CACHE_HOME", longDir)
	if got := sshControlPath(); got == "" || len(got) > maxControlDir || !strings.HasPrefix(got, "/tmp/") {
		t.Fatalf("got tmp fallback %q, want short /tmp path <= %d", got, maxControlDir)
	}
}

func TestSSHCommandMultiplexFlags(t *testing.T) {
	testComputer(t)
	runtimeDir := shortTempDir(t)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	expectedControl := "ControlPath=" + filepath.Join(runtimeDir, build.Name+"-ssh", "%C")

	nonTTY := sshCommand(context.Background(), "prod", "echo hi", false)
	for _, want := range []string{
		"ControlMaster=auto",
		"ControlPersist=300",
		expectedControl,
		"ServerAliveInterval=15",
		"ServerAliveCountMax=3",
	} {
		if !slices.Contains(nonTTY.Args, want) {
			t.Errorf("non-tty ssh args %v missing %q", nonTTY.Args, want)
		}
	}

	tty := sshCommand(context.Background(), "prod", "echo hi", true)
	if !slices.Contains(tty.Args, "-t") {
		t.Errorf("tty ssh args %v missing -t", tty.Args)
	}
	for _, forbidden := range []string{
		"ControlMaster=auto",
		"ControlPersist=300",
		expectedControl,
		"ServerAliveInterval=15",
		"ServerAliveCountMax=3",
	} {
		if slices.Contains(tty.Args, forbidden) {
			t.Errorf("tty ssh args %v unexpectedly contains %q", tty.Args, forbidden)
		}
	}
}

func TestWriteServersAtomicAndRejectsWhitespaceTarget(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{{name: "prod", target: "root@1.2.3.4"}}); err != nil {
		t.Fatal(err)
	}
	file, err := serversFile()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("servers file mode = %v, err = %v", info.Mode(), err)
	}
	if err := writeServers([]serverLine{{name: "bad", target: "root@1.2.3.4 extra"}}); err == nil {
		t.Fatal("expected whitespace target to be rejected by writeServers")
	}
	var out strings.Builder
	if err := run(context.Background(), []string{"server", "add", "root@1.2.3.4 evil"}, strings.NewReader(""), &out); err == nil {
		t.Fatal("expected whitespace target to be rejected by addServer")
	}
}

func TestSSHLogDrainsOverlongStderrLine(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	bigLine := filepath.Join(dir, "big.txt")
	if err := os.WriteFile(bigLine, []byte(strings.Repeat("x", 1200*1024)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := "#!/bin/sh\ncat '" + bigLine + "' >&2\nprintf 'done'\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := sshLog(ctx, "prod", "deploy", nil, io.Discard, "deploying")
	if err != nil {
		t.Fatalf("sshLog failed on >1 MiB stderr line: %v", err)
	}
	if string(out) != "done" {
		t.Fatalf("sshLog stdout = %q, want %q", string(out), "done")
	}
}

func TestAppExecExitErrors(t *testing.T) {
	testComputer(t)
	for _, test := range []struct {
		name     string
		script   string
		wantCode exitCode
		wantErr  string
	}{
		{
			name: "missing remote binary on exit 127",
			script: "#!/bin/sh\ncase \"$*\" in\n" +
				"*uname*) printf 'x86_64\\ndocker\\n' ;;\n" +
				"*) exit 127 ;;\nesac\n",
			wantErr: "server add",
		},
		{
			name: "container exit 127 passes through when remote binary exists",
			script: "#!/bin/sh\ncase \"$*\" in\n" +
				"*uname*) printf 'x86_64\\ndocker\\n" + build.Name + " " + build.Version + "\\n' ;;\n" +
				"*) exit 127 ;;\nesac\n",
			wantCode: 127,
		},
		{
			name:    "missing passwordless sudo on exit 97",
			script:  "#!/bin/sh\nexit 97\n",
			wantErr: "sudo without a password",
		},
		{
			name: "container exit 97 passes through when sudo works",
			script: "#!/bin/sh\ncase \"$*\" in\n" +
				"*on-server*) exit 97 ;;\n" +
				"*) exit 0 ;;\nesac\n",
			wantCode: 97,
		},
		{
			name: "other version on exit 95",
			script: "#!/bin/sh\ncase \"$*\" in\n" +
				"*uname*) printf 'x86_64\\ndocker\\n" + build.Name + " v0.0.1\\n' ;;\n" +
				"*) exit 95 ;;\nesac\n",
			wantErr: "`" + build.Name + " update`",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(test.script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			err := run(t.Context(), []string{"app", "exec", "--app", "shop", "--server", "web-1", "--", "ls"}, strings.NewReader(""), io.Discard)
			if test.wantErr != "" {
				var code exitCode
				if err == nil || errors.As(err, &code) || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("err = %v, want plain error containing %q", err, test.wantErr)
				}
				return
			}
			var code exitCode
			if !errors.As(err, &code) || code != test.wantCode {
				t.Fatalf("err = %v, want exitCode(%d)", err, test.wantCode)
			}
		})
	}
}
