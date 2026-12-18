package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var updateThing = Thing{Name: "update", Does: "Update this CLI, a server or a catalog app", Actions: []Action{
	{Does: "Update this CLI to the newest release. --server <server> a server to this CLI's version. --app <app> a catalog app to its newest images, --version 2.15.1 picks one", Flags: []Flag{
		{"version", "<version>", "the catalog app's new version, like 2.15.1; left out, the newest images of the one it has"},
		{"public-key", "<age1pq1…>", "the public half of a post-quantum backup key you have, for a server with none or one of the old kind"},
		flagApp, flagServer,
	}, Run: update},
}}

var versionThing = Thing{Name: "version", Does: "Show the version", Actions: []Action{
	{Does: "Show the version", Flags: []Flag{flagJSON}, Run: version},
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
	hint(stderr, "Update this CLI with", build.Name+" update")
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
	stdin, stdout := c.Stdin, c.Stdout
	version := c.Flag("version")
	public := c.Flag("public-key")
	if len(c.Args) > 0 {
		return c.wrong()
	}
	if public != "" && (c.Server() == "" || c.App() != "") {
		return c.wrong()
	}
	switch {
	case c.App() != "" || version != "":
		app, _, err := appFlags(ctx, c, 0)
		if err != nil {
			return err
		}
		return updateApp(ctx, c, app, version, stdout)
	case c.Server() != "":
		return updateServer(ctx, c.Server(), public, stdin, stdout)
	}
	path, err := os.Executable()
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return err
	}
	return updateSelf(ctx, path, stdout)
}

func updateApp(ctx context.Context, c *Call, app, version string, stdout io.Writer) error {
	command := []string{"update-app", app}
	if version != "" {
		command = append(command, "--version", version)
	}
	return onApp(ctx, c, app, func(server string) error {
		result, err := runRelease(ctx, server, command, nil, stdout, "updating "+app)
		if err != nil {
			return err
		}
		done(stdout, "%s runs v%d", app, result.Release)
		return nil
	})
}

func updateSelf(ctx context.Context, path string, stdout io.Writer) error {
	asking, cancel := context.WithTimeout(ctx, 10*time.Second)
	latest, err := build.AskLatest(asking)
	cancel()
	if err != nil {
		return fmt.Errorf("cannot tell the newest release: %w. See %s", err, build.Releases+"/latest")
	}
	if !build.NewerVersion(latest, build.Version) {
		done(stdout, "%s %s is the newest release", build.Name, build.Version)
		return nil
	}
	step(stdout, "downloading %s %s", build.Name, latest)
	if err := daemon.InstallRelease(ctx, latest, path); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("cannot write %s: run `sudo %s update`", path, build.Name)
		}
		return err
	}
	done(stdout, "%s %s is installed. What is new: %s", build.Name, latest, releasePage(latest))
	return nil
}

const oldestServer = "v1.0.0-beta.48"

func updateServer(ctx context.Context, server, public string, stdin io.Reader, stdout io.Writer) error {
	info, err := probe(ctx, server)
	if err != nil {
		return err
	}
	if build.IsRelease(info.version) && build.NewerVersion(oldestServer, info.version) {
		return fmt.Errorf("%s runs %s %s, too old to update from here. Download %s %s from %s/tag/%s, run its `update --server %s`, then run `%s update --server %s` again with this CLI. Do not uninstall %s or add the server again", server, build.Name, info.version, build.Name, oldestServer, build.Releases, oldestServer, server, build.Name, server, build.Name)
	}
	if info.version == "" {
		return noMoin(server)
	}
	if build.NewerVersion(info.version, build.Version) {
		return fmt.Errorf("%s runs %s, newer than this CLI. Update the CLI first with `%s update`", server, info.version, build.Name)
	}
	if err := checkPublicKey(server, public); err != nil {
		return err
	}
	docker, err := sshOutput(ctx, server, shellJoin([]string{"docker", "version", "--format", "{{.Server.Version}}"}), nil)
	if err != nil {
		return err
	}
	if err := daemon.CheckDockerVersion(strings.TrimSpace(string(docker))); err != nil {
		return err
	}
	shown := shows(stdin, stdout)
	has, asked := backupKey(ctx, server)
	needs := false
	if asked == nil {
		if needs, err = newKeyFor(server, has, public, shown); err != nil {
			return err
		}
	}
	if build.IsRelease(build.Version) && info.version == build.Version {
		done(stdout, "%s runs %s %s already", server, build.Name, build.Version)
	} else {
		step(stdout, "putting %s %s on %s, it runs %s now", build.Name, build.Version, server, info.version)
		if err := installMoin(ctx, server, info.arch); err != nil {
			return err
		}
		done(stdout, "%s runs %s %s", server, build.Name, build.Version)
	}
	if asked != nil {
		if has, err = backupKey(ctx, server); err != nil {
			return err
		}
		if needs, err = newKeyFor(server, has, public, shown); err != nil {
			return err
		}
	}
	if !needs {
		return nil
	}
	if oldKey(has) {
		fmt.Fprintln(stdout, terminal.Warn(server+" encrypts its copies with post-quantum keys from now on, so your backup key is new too."))
		fmt.Fprintln(stdout, "  The copies made so far open only by hand, with `age -d -i <your old key>`. Keep it until they expire.")
	}
	return newBackupKey(ctx, server, public, stdin, stdout)
}

func newKeyFor(server string, has *daemon.BackupKey, public string, shown bool) (bool, error) {
	old := oldKey(has)
	switch {
	case public != "" && has != nil && has.Public == public:
		return false, nil
	case public != "" && has != nil && !old:
		return false, fmt.Errorf("%s has another backup key of yours. Take this one with `%s backups set --server %s --public-key <age1pq1…>`", server, build.Name, server)
	case public != "":
		return true, nil
	case old && !shown:
		return false, fmt.Errorf("%s encrypts its copies with post-quantum keys from now on, so it needs a new backup key of yours. Update it on a terminal, which makes one and shows it once. Or make one with `age-keygen -pq` and give its public half: `%s update --server %s --public-key <age1pq1…>`", server, build.Name, server)
	}
	return old, nil
}

func oldKey(has *daemon.BackupKey) bool {
	return has != nil && !strings.HasPrefix(has.Public, "age1pq1")
}
