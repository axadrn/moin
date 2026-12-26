package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

const remoteBinary = "/usr/local/bin/" + build.Name

const noSudo = 97

const needsKeyCode = 96

const otherVersionCode = 95

const sshTimeout = "10"

var versionGuard = `[ -x "$1" ] || exit ` + strconv.Itoa(notFound) + `; [ "$("$1" version </dev/null 2>/dev/null | head -n 1)" = "$0" ] || exit ` + strconv.Itoa(otherVersionCode) + `; exec "$@"`

func onServerLine(args ...string) string {
	return shellJoin(append([]string{"sh", "-c", versionGuard, build.Name + " " + build.Version, remoteBinary, "on-server"}, args...))
}

func asRoot(line string) string {
	return `if [ "$(id -u)" = 0 ]; then ` + line + `; else sudo -n true 2>/dev/null || exit ` + strconv.Itoa(noSudo) + `; sudo -n ` + line + `; fi`
}

func shellJoin(words []string) string {
	quoted := make([]string, len(words))
	for i, word := range words {
		quoted[i] = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

const maxControlDir = 45

func sshControlDir() string {
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		if candidate := filepath.Join(runtimeDir, build.Name+"-ssh"); len(candidate) <= maxControlDir {
			return candidate
		}
	}
	if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		if candidate := filepath.Join(cacheDir, build.Name+"-ssh"); len(candidate) <= maxControlDir {
			return candidate
		}
	}
	if candidate := filepath.Join("/tmp", fmt.Sprintf("%s-ssh-%d", build.Name, os.Getuid())); len(candidate) <= maxControlDir {
		return candidate
	}
	return ""
}

func sshControlPath() string {
	dir := sshControlDir()
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	info, err := os.Lstat(dir)
	if err != nil || info.Mode().Type() != os.ModeDir || info.Mode().Perm() != 0o700 {
		return ""
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		return ""
	}
	return dir
}

func sshCommand(ctx context.Context, server, line string, tty bool) *exec.Cmd {
	target, address := sshTarget(server)
	args := []string{"-o", "ConnectTimeout=" + sshTimeout}
	if address != "" {
		args = append(args, "-o", "HostName="+address)
	}
	if !tty {
		if dir := sshControlPath(); dir != "" {
			args = append(args,
				"-o", "ControlMaster=auto",
				"-o", "ControlPersist=300",
				"-o", "ControlPath="+filepath.Join(dir, "%C"),
				"-o", "ServerAliveInterval=15",
				"-o", "ServerAliveCountMax=3",
			)
		}
	}
	if tty {
		args = append(args, "-t")
	}
	args = append(args, "--", target, line)
	return exec.CommandContext(ctx, "ssh", args...)
}

func sshTarget(server string) (target, address string) {
	if line, ok := findServer(server); ok {
		return line.target, line.address
	}
	return server, ""
}

func sshRun(ctx context.Context, server, line string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := sshCommand(ctx, server, asRoot(line), false)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return sshError(server, line, cmd.Run())
}

func sshOutput(ctx context.Context, server, line string, stdin io.Reader) ([]byte, error) {
	var out bytes.Buffer
	err := sshRun(ctx, server, line, stdin, &out, os.Stderr)
	return out.Bytes(), err
}

func sshLog(ctx context.Context, server, line string, stdin io.Reader, stdout io.Writer, first string) ([]byte, error) {
	reader, writer := io.Pipe()
	shown := make(chan struct{})
	progress := newProgress(stdout, first)
	failure := ""
	go func() {
		defer close(shown)
		scanner := bufio.NewScanner(reader)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			if message, ok := strings.CutPrefix(scanner.Text(), terminal.SymbolFailed+" "); ok {
				failure = message
				continue
			}
			progress.line(scanner.Text())
		}
		_, _ = io.Copy(io.Discard, reader)
	}()
	var out bytes.Buffer
	err := sshRun(ctx, server, line, stdin, &out, writer)
	writer.Close()
	<-shown
	progress.end(err != nil)
	var code exitCode
	if errors.As(err, &code) && failure != "" {
		return nil, errors.New(failure)
	}
	return out.Bytes(), err
}

const notFound = 127

type noMoin string

func (server noMoin) Error() string {
	target, _ := sshTarget(string(server))
	return fmt.Sprintf("%s has no %s yet. Set it up with `%s server add %s`", string(server), build.Name, build.Name, target)
}

type otherVersion string

func (server otherVersion) Error() string {
	return fmt.Sprintf("%s runs another %s version than this CLI. Run `%s update`", string(server), build.Name, build.Name)
}

func unreachable(err error) string {
	switch {
	case errors.As(err, new(noMoin)):
		return "no " + build.Name
	case errors.As(err, new(otherVersion)):
		return "other version"
	}
	return "unreachable"
}

func noSudoError(server string) error {
	return fmt.Errorf("%s runs as root on %s, and your user there may not use sudo without a password. Log in as root, or allow sudo for it", build.Name, server)
}

func sshError(server, line string, err error) error {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return err
	}
	if exit.ExitCode() == otherVersionCode && strings.HasPrefix(line, onServerLine()) {
		return otherVersion(server)
	}
	switch exit.ExitCode() {
	case 255:
		target, _ := sshTarget(server)
		return fmt.Errorf("cannot reach %s over SSH. Check that `ssh %s` works", server, target)
	case notFound:
		return noMoin(server)
	case noSudo:
		return noSudoError(server)
	case noAppCode:
		return errNoApp
	case needsKeyCode:
		return daemon.ErrNeedsYourKey
	}
	return exitCode(exit.ExitCode())
}

type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func sshJSON(ctx context.Context, server string, args []string, stdin io.Reader, value any) error {
	return sshAnswer(ctx, server, args, stdin, os.Stderr, value)
}

func quietJSON(ctx context.Context, server string, args []string, value any) error {
	line := onServerLine(args...)
	cmd := sshCommand(ctx, server, asRoot(line), false)
	cmd.Args = slices.Insert(cmd.Args, 1, "-o", "BatchMode=yes")
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 255 {
		return fmt.Errorf("%w. If your key has a passphrase, load it first with `ssh-add`", sshError(server, line, err))
	}
	if err != nil {
		return sshError(server, line, err)
	}
	return readAnswer(server, out, value)
}

func sshAnswer(ctx context.Context, server string, args []string, stdin io.Reader, stderr io.Writer, value any) error {
	var out bytes.Buffer
	if err := sshRun(ctx, server, onServerLine(args...), stdin, &out, stderr); err != nil {
		return err
	}
	return readAnswer(server, out.Bytes(), value)
}

func readAnswer(server string, out []byte, value any) error {
	if err := json.Unmarshal(out, value); err != nil {
		return fmt.Errorf("%s answered something %s cannot read: %w", server, build.Name, err)
	}
	return nil
}
