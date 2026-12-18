package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var updateThing = Thing{Name: "update", Does: "Update this CLI, then every server", Actions: []Action{
	{Does: "Update this CLI to the newest release, then every server", Run: update},
}}

var versionThing = Thing{Name: "version", Does: "Show the version", Actions: []Action{
	{Reads: true, Does: "Show the version", Flags: []Flag{flagJSON}, Run: version},
}}

const checkEvery = time.Hour

const answerWait = time.Second

type updateCheck struct {
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest"`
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
	var version string
	select {
	case version = <-latest:
	case <-time.After(answerWait):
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
	if !checkDue(last, now) {
		return last.Latest
	}
	writeCheck(file, updateCheck{Checked: now, Latest: last.Latest})
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	latest, err := build.AskLatest(ctx)
	if err != nil {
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

func checkDue(last updateCheck, now time.Time) bool {
	return now.Sub(last.Checked) >= checkEvery || last.Checked.After(now)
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
		return updateServers(ctx, c.Stdin, c.Stdout)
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

func updateServers(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	servers, err := loadServers()
	if err != nil {
		return err
	}
	var left []string
	why := map[string]error{}
	for _, server := range servers {
		info, err := probe(ctx, server)
		if err == nil {
			err = updateServer(ctx, server, info, stdin, stdout)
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
		fmt.Fprintln(stdout, "  "+terminal.Bold.Render(server)+": "+commands(stdout, explain(why[server])))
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
	return updateServer(ctx, server, info, c.Stdin, c.Stdout)
}

func updateAppCommand(ctx context.Context, c *Call) error {
	app := c.App()
	return updateApp(ctx, c, app, c.Flag("version"), c.Stdout)
}

func updateApp(ctx context.Context, c *Call, app, version string, stdout io.Writer) error {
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

const oldestServer = "v1.0.0-beta.48"

func updateServer(ctx context.Context, server string, info serverInfo, stdin io.Reader, stdout io.Writer) error {
	if build.IsRelease(info.version) && build.NewerVersion(oldestServer, info.version) {
		return fmt.Errorf("%s runs %s %s, too old to update from here. Download %s %s from %s/tag/%s, run its `update --server %s`, then run `%s server update --server %s` again with this CLI. Do not uninstall %s or add the server again", server, build.Name, info.version, build.Name, oldestServer, build.Releases, oldestServer, server, build.Name, server, build.Name)
	}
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
		if err := sshRun(ctx, server, shellJoin([]string{"sh", "-c", upgradeScript()}), nil, io.Discard, os.Stderr); err != nil {
			return fmt.Errorf("%s runs %s %s, but the upgrade failed: the lines above say why", server, build.Name, build.Version)
		}
		done(stdout, "%s runs %s %s already", server, build.Name, build.Version)
		return nil
	}
	oldKey, err := checkOldKeys(ctx, server)
	if err != nil {
		return err
	}
	if oldKey {
		if err := replaceOldKey(ctx, server, info.version, stdin, stdout); err != nil {
			return err
		}
	}
	step(stdout, "putting %s %s on %s, it runs %s now", build.Name, build.Version, server, info.version)
	if err := installMoin(ctx, server, info.arch); err != nil {
		if oldKey {
			hint(stdout, "Your new backup key is in use already. Once "+server+" is updated, confirm it with", build.Name+" backup confirm --server "+server)
		}
		return err
	}
	done(stdout, "%s runs %s %s", server, build.Name, build.Version)
	if !oldKey {
		return nil
	}
	if err := confirmNewKey(ctx, server, stdin, stdout); err != nil {
		if ctx.Err() == nil && !errors.Is(err, errReported) {
			warn(stdout, explain(err))
		}
		hint(stdout, "Confirm your new backup key later with", build.Name+" backup confirm --server "+server)
	}
	return nil
}

func replaceOldKey(ctx context.Context, server, version string, stdin io.Reader, stdout io.Writer) error {
	if !shows(ctx, stdin, stdout) {
		return fmt.Errorf("%s has a backup key of the old kind in %s, and %s %s refuses that line. Update it on a terminal: `%s server update --server %s` makes a new key and shows it once", server, daemon.DefaultConfigFile, build.Name, build.Version, build.Name, server)
	}
	warn(stdout, fmt.Sprintf("%s has a backup key of the old kind in %s. %s %s refuses that line.", server, daemon.DefaultConfigFile, build.Name, build.Version))
	err := confirm(ctx, false, fmt.Sprintf("Your old backup key has not been used since %s. Backups since then open only with the server's own key. Make a new key now?", oldestServer))
	if errors.Is(err, errReported) {
		return fmt.Errorf("%s keeps %s %s. Until it is updated, this CLI cannot run commands on %s. Update it later: `%s server update --server %s`", server, build.Name, version, server, build.Name, server)
	}
	if err != nil {
		return err
	}
	public, err := makeBackupKey(server, stdout)
	if err != nil {
		return err
	}
	body, err := json.Marshal(daemon.BackupKey{Public: public})
	if err != nil {
		return err
	}
	if err := sshRun(ctx, server, shellJoin([]string{remoteBinary, "here", "bucket", "key", "set"}), bytes.NewReader(body), io.Discard, os.Stderr); err != nil {
		return fmt.Errorf("%w. The key shown above is not in use: throw it away", err)
	}
	return nil
}

var serverKeyFile = path.Join(path.Dir(daemon.DefaultConfigFile), "backup.key")

func oldKeysLine(config, serverKey string) string {
	return shellJoin([]string{"sh", "-c", "grep -s 'public:.*age1' " + shellJoin([]string{config}) + " | grep -qv age1pq1 && echo backup_key; grep -qs '^AGE-SECRET-KEY-1' " + shellJoin([]string{serverKey}) + " && echo server_key; true"})
}

func checkOldKeys(ctx context.Context, server string) (bool, error) {
	out, err := sshOutput(ctx, server, oldKeysLine(daemon.DefaultConfigFile, serverKeyFile), nil)
	if err != nil {
		return false, err
	}
	found := strings.Fields(string(out))
	if slices.Contains(found, "server_key") {
		return false, fmt.Errorf("%s still has a server backup key of the old kind in %s. It opens only backups from before %s. Move it away on the server, like `sudo mv %s /root/backup.key.old`, then update again. The next backup makes a new one", server, serverKeyFile, oldestServer, serverKeyFile)
	}
	return slices.Contains(found, "backup_key"), nil
}
