package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var updateThing = Thing{Name: "update", Does: "Update this CLI and all your servers to the latest release", Actions: []Action{
	{Does: "Update this CLI and all your servers to the latest release", Run: update},
}}

var versionThing = Thing{Name: "version", Does: "Show the version", Actions: []Action{
	{Reads: true, Does: "Show the version", Flags: []Flag{flagJSON}, Run: version},
}}

const (
	checkEvery   = time.Hour
	failBackoff  = 5 * time.Minute
	checkTimeout = 3 * time.Second
)

var warnWait = 200 * time.Millisecond

type updateCheck struct {
	Checked  time.Time `json:"checked"`
	FailedAt time.Time `json:"failed_at,omitempty"`
	Latest   string    `json:"latest"`
}

func version(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	if len(c.Args) > 0 {
		return c.wrong()
	}
	if c.JSON() {
		return printJSON(stdout, struct {
			Version string `json:"version"`
		}{build.Version})
	}
	fmt.Fprintln(stdout, build.Name, build.Version)
	return nil
}

func askNewer(ctx context.Context) <-chan string {
	if !build.IsRelease(build.Version) || build.Getenv("NO_UPDATE_CHECK") != "" {
		return nil
	}
	latest := make(chan string, 1)
	go func() { latest <- latestRelease(ctx, time.Now()) }()
	return latest
}

func warnNewer(stderr io.Writer, latest <-chan string) {
	if latest == nil {
		return
	}
	timer := time.NewTimer(warnWait)
	defer timer.Stop()
	var version string
	select {
	case version = <-latest:
	case <-timer.C:
		return
	}
	if !build.NewerVersion(version, build.Version) {
		return
	}
	fmt.Fprintln(stderr)
	warn(stderr, fmt.Sprintf("%s %s is out, you run %s.", build.Name, version, build.Version))
	note(stderr, "What is new: "+releasePage(version))
	hint(stderr, "Update this CLI and your servers with", build.Name+" update")
}

func releasePage(version string) string {
	return build.Releases + "/tag/" + version
}

func latestRelease(ctx context.Context, now time.Time) string {
	file, err := checkFile()
	if err != nil {
		return ""
	}
	last := readCheck(file)
	if !last.Checked.IsZero() && now.Sub(last.Checked) < checkEvery {
		return last.Latest
	}
	if !last.FailedAt.IsZero() && now.Sub(last.FailedAt) < failBackoff {
		return last.Latest
	}
	askCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	latest, err := build.AskLatest(askCtx)
	if err != nil {
		if ctx.Err() == nil {
			last.FailedAt = now
			writeCheck(file, last)
		}
		return last.Latest
	}
	writeCheck(file, updateCheck{Checked: now, Latest: latest})
	return latest
}

func knownLatest() string {
	if build.Getenv("NO_UPDATE_CHECK") != "" {
		return ""
	}
	latest := ""
	if file, err := checkFile(); err == nil {
		latest = readCheck(file).Latest
	}
	if build.IsRelease(build.Version) && !build.NewerVersion(latest, build.Version) {
		return build.Version
	}
	return latest
}

func checkFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "update-check.json"), nil
}

func readCheck(file string) updateCheck {
	var check updateCheck
	body, err := os.ReadFile(file)
	if err == nil {
		_ = json.Unmarshal(body, &check)
	}
	return check
}

func writeCheck(file string, check updateCheck) {
	body, _ := json.Marshal(check)
	if os.MkdirAll(filepath.Dir(file), 0o700) == nil {
		_ = os.WriteFile(file, body, 0o600)
	}
}

func update(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	path, err := os.Executable()
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return err
	}
	installed, err := updateSelf(ctx, path, c.Stdout)
	if err != nil {
		return err
	}
	if !installed {
		return updateServers(ctx, c.Stdout)
	}
	next := exec.CommandContext(ctx, path, "update")
	next.Stdin, next.Stdout, next.Stderr = os.Stdin, os.Stdout, os.Stderr
	if on, _ := onTerminal(ctx); on.wire != nil {
		on.wire.pass(next)
	}
	err = next.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exitCode(exit.ExitCode())
	}
	return err
}

func updateServers(ctx context.Context, stdout io.Writer) error {
	servers, err := loadServers()
	if err != nil {
		return err
	}
	var left []string
	why := map[string]error{}
	for _, server := range servers {
		info, err := probe(ctx, server)
		if err == nil {
			err = updateServer(ctx, server, info, stdout)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			left = append(left, server)
			why[server] = err
		}
	}
	if len(left) == 0 {
		return nil
	}
	fmt.Fprintln(stdout)
	warn(stdout, "Not updated: "+strings.Join(left, ", ")+".")
	for _, server := range left {
		fmt.Fprintln(stdout, "  "+terminal.Bold.Render(server)+": "+commands(stdout, why[server].Error()))
		fmt.Fprintln(stdout, "  "+command(stdout, build.Name+" server update --server "+server))
	}
	return errReported
}

func updateServerCommand(ctx context.Context, c *Call) error {
	server := c.Server()
	info, err := probe(ctx, server)
	if err != nil {
		return err
	}
	return updateServer(ctx, server, info, c.Stdout)
}

func updateApp(ctx context.Context, c *Call) error {
	app, version, stdout := c.App(), c.Flag("version"), c.Stdout
	command := []string{"update-app", app}
	if version != "" {
		command = append(command, "--version", version)
	}
	return onApp(ctx, c, app, func(server string) error {
		result, err := streamDeploy(ctx, server, command, nil, stdout, "updating "+app)
		if err != nil {
			return err
		}
		done(stdout, "%s runs v%d", app, result.Deploy)
		return nil
	})
}

func updateSelf(ctx context.Context, path string, stdout io.Writer) (bool, error) {
	asking, cancel := context.WithTimeout(ctx, 10*time.Second)
	latest, err := build.AskLatest(asking)
	cancel()
	if err != nil {
		return false, fmt.Errorf("cannot tell the newest release: %w. See %s", err, build.Releases+"/latest")
	}
	if !build.NewerVersion(latest, build.Version) {
		done(stdout, "%s %s is the newest release", build.Name, build.Version)
		return false, nil
	}
	step(stdout, "downloading %s %s", build.Name, latest)
	if err := daemon.InstallRelease(ctx, latest, path); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return false, fmt.Errorf("cannot write %s: run `sudo %s update`, then `%s update` for your servers", path, build.Name, build.Name)
		}
		return false, err
	}
	done(stdout, "%s %s is installed. What is new: %s", build.Name, latest, releasePage(latest))
	return true, nil
}

func updateServer(ctx context.Context, server string, info serverInfo, stdout io.Writer) error {
	if info.version == "" {
		return noMoin(server)
	}
	if build.NewerVersion(info.version, build.Version) {
		return fmt.Errorf("%s runs %s, newer than this CLI. Update the CLI first with `%s update`", server, info.version, build.Name)
	}
	docker, err := sshOutput(ctx, server, shellJoin([]string{"docker", "version", "--format", "{{.Server.Version}}"}), nil)
	if err != nil {
		return err
	}
	if err := daemon.CheckDockerVersion(strings.TrimSpace(string(docker))); err != nil {
		return err
	}
	if build.IsRelease(build.Version) && info.version == build.Version {
		if err := ensureDaemonRunning(ctx, server, false); err != nil {
			return err
		}
		done(stdout, "%s runs %s %s already", server, build.Name, build.Version)
		return nil
	}
	step(stdout, "putting %s %s on %s, it runs %s now", build.Name, build.Version, server, info.version)
	if err := installMoin(ctx, server, info.arch); err != nil {
		return err
	}
	if err := ensureDaemonRunning(ctx, server, true); err != nil {
		return err
	}
	done(stdout, "%s runs %s %s", server, build.Name, build.Version)
	return nil
}

func ensureDaemonRunning(ctx context.Context, server string, restart bool) error {
	if err := sshRun(ctx, server, shellJoin([]string{"sh", "-c", daemonCheckScript(restart)}), nil, io.Discard, os.Stderr); err != nil {
		return fmt.Errorf("check the %s daemon on %s: %w", build.Name, server, err)
	}
	return nil
}

func daemonCheckScript(restart bool) string {
	unit := build.Name + "-daemon"
	unitQuoted := shellJoin([]string{unit})
	serviceFile := shellJoin([]string{"/etc/systemd/system/" + unit + ".service"})
	lines := []string{
		"set -e",
		"if [ ! -f " + serviceFile + " ]; then exit 0; fi",
	}
	if !restart {
		binary := shellJoin([]string{remoteBinary})
		lines = append(lines,
			"if systemctl is-active --quiet "+unitQuoted+"; then",
			"\tpid=$(systemctl show -p MainPID --value "+unitQuoted+" 2>/dev/null || true)",
			"\texe=$(readlink \"/proc/$pid/exe\" 2>/dev/null || true)",
			"\twant=$(readlink -f "+binary+" 2>/dev/null || printf '%s' "+binary+")",
			"\tif [ -n \"$pid\" ] && [ \"$pid\" != 0 ] && [ \"$exe\" = \"$want\" ]; then exit 0; fi",
			"fi",
		)
	}
	lines = append(lines,
		"systemctl reset-failed "+unitQuoted+" 2>/dev/null || true",
		"systemctl restart "+unitQuoted+` || { echo "the daemon did not start: run systemctl restart `+unit+`" >&2; exit 1; }`,
		"for i in 1 2 3; do sleep 1; systemctl is-active --quiet "+unitQuoted+` || { echo "the daemon stops right after it starts. See why: journalctl -u `+unit+`" >&2; exit 1; }; done`,
	)
	return strings.Join(lines, "\n") + "\n"
}
