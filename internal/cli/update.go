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
	"github.com/axadrn/moin/internal/style"
)

// moin never updates itself or a server on its own. Once an hour at most
// it asks GitHub for the newest release and says so loudly when there is
// one. MOIN_NO_UPDATE_CHECK=1 turns it off.

// checkEvery is how often moin asks for a newer release.
const checkEvery = time.Hour

// answerWait is how long moin waits for GitHub's answer once the command
// is done. A slower answer is dropped.
const answerWait = time.Second

// updateCheck is what the last check found, kept in ~/.config/moin.
type updateCheck struct {
	Checked time.Time `json:"checked"`
	Latest  string    `json:"latest"`
}

// version is `moin version`. The first line is the version alone, which
// a server's update checks.
func version(args []string, stdout io.Writer) error {
	flags := newFlags("version", "version [--json]").withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return flags.wrong()
	}
	if flags.json() {
		return printJSON(stdout, struct {
			Version string `json:"version"`
		}{build.Version})
	}
	fmt.Fprintln(stdout, build.Name, build.Version)
	return nil
}

// askNewer starts the check for a newer release next to the command, so
// the command does not wait for it. nil when this CLI does not check: a
// build of your own, or MOIN_NO_UPDATE_CHECK set.
func askNewer(ctx context.Context) <-chan string {
	if !build.IsRelease(build.Version) || build.Getenv("NO_UPDATE_CHECK") != "" {
		return nil
	}
	latest := make(chan string, 1)
	go func() { latest <- latestRelease(ctx, time.Now()) }()
	return latest
}

// warnNewer prints a warning on stderr, after the command, when the check
// found a newer release. It waits for the answer at most answerWait.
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
	fmt.Fprintln(stderr, style.Warning.Bold(true).Render(fmt.Sprintf("%s %s is out, you run %s.", build.Name, version, build.Version)))
	fmt.Fprintln(stderr, "  "+style.Muted.Render("What is new: "+releasePage(version)))
	hint(stderr, "Update this CLI with", build.Name+" update")
}

// releasePage is the release notes of version on GitHub.
func releasePage(version string) string {
	return build.Releases + "/tag/" + version
}

// latestRelease is the newest release, from the check of this hour or a
// new one. "" when it cannot tell.
func latestRelease(ctx context.Context, now time.Time) string {
	file, err := checkFile()
	if err != nil {
		return ""
	}
	last := readCheck(file)
	if !checkDue(last, now) {
		return last.Latest
	}
	// Kept before asking: offline, or when the command ends before the
	// answer, moin asks again in an hour, not on every command.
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

// knownLatest is the newest release the last check found, without
// asking, or this CLI's version when it is newer, as right after `moin
// update`. A server that runs an older one is outdated. "" when a build
// of your own has no check yet, or MOIN_NO_UPDATE_CHECK is set: then no
// server is outdated.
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

// checkDue reports whether the last check is an hour old or more.
func checkDue(last updateCheck, now time.Time) bool {
	return now.Sub(last.Checked) >= checkEvery || last.Checked.After(now)
}

// checkFile is where the last check is kept.
func checkFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "update-check.json"), nil
}

// readCheck reads the last check, an empty one when there is none.
func readCheck(file string) updateCheck {
	var check updateCheck
	body, err := os.ReadFile(file)
	if err == nil {
		_ = json.Unmarshal(body, &check)
	}
	return check
}

// writeCheck keeps a check for the next hour.
func writeCheck(file string, check updateCheck) {
	body, _ := json.Marshal(check)
	if os.MkdirAll(filepath.Dir(file), 0o700) == nil {
		_ = os.WriteFile(file, body, 0o600)
	}
}

// update is `moin update`, this CLI to the newest release, `moin update
// --server <server>`, the server to this CLI's version, and `moin update
// --app <app> --server <server>`, a catalog app to the newest images of
// its version.
func update(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("update", "update, update --server <server> [--public-key <age1pq1…>], or update --app <app> --server <server> [--version <version>]").withApp()
	version := flags.String("version", "", flags.does("version"))
	public := flags.String("public-key", "", flags.does("public-key"))
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return updateWord(flags, *version)
	}
	if *public != "" && (flags.serverNamed() == "" || flags.appNamed() != "") {
		return flags.wrong()
	}
	switch {
	case flags.appNamed() != "" || *version != "":
		app, _, err := appFlags(ctx, flags, 0)
		if err != nil {
			return err
		}
		return updateApp(ctx, flags, app, *version, stdout)
	case flags.serverNamed() != "":
		return updateServer(ctx, flags.serverNamed(), *public, stdin, stdout)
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

// updateWord stops `moin update` with a word, as it took a server or a
// catalog app before. It never acts: it says the command to type now.
func updateWord(flags *flagSet, version string) error {
	word := flags.Arg(0)
	_, known := serverOf(word)
	switch {
	case flags.NArg() > 1 || flags.appNamed() != "":
		return flags.wrong()
	case known && flags.serverNamed() == "" && version == "":
		return flags.serverWord(0)
	case flags.serverNamed() != "" || version != "":
		// What only a catalog app takes: the word is the app.
		return flags.extraWord(0)
	case checkApp(word) != nil:
		// Not an app, like 203.0.113.7: a server.
		return flags.serverWord(0)
	}
	return fmt.Errorf("%s update takes no word. A server is --server, a catalog app is --app. Type: `%s update --server <server>` or `%s`", build.Name, build.Name, flags.line("<app>", "<server>", 0))
}

// updateApp deploys a catalog app again with the newest images of its
// version, after a copy of its databases.
func updateApp(ctx context.Context, flags *flagSet, app, version string, stdout io.Writer) error {
	command := []string{"update-app", app}
	if version != "" {
		command = append(command, "--version", version)
	}
	return onApp(ctx, flags, app, func(server string) error {
		result, err := runRelease(ctx, server, command, nil, stdout, "updating "+app)
		if err != nil {
			return err
		}
		done(stdout, "%s runs v%d", app, result.Release)
		return nil
	})
}

// updateSelf puts the newest signed release in place of the binary at
// path, this CLI. Only the question to GitHub is short; the download
// takes the time it needs.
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

// updateServer puts this CLI's version of moin on a server. A release is
// downloaded by the server itself and checked there; a build of your own
// is copied over. A server whose backup key of yours is of the old kind
// gets a post-quantum one right after (newKeyFor).
func updateServer(ctx context.Context, server, public string, stdin io.Reader, stdout io.Writer) error {
	info, err := probe(ctx, server)
	if err != nil {
		return err
	}
	if oldDaemon(info.version) {
		return oldDaemonError(server, info.version)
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
	terminal := shows(stdin, stdout)
	// Asked before the update, so a stop changes nothing. A server that
	// can't answer is asked again after it.
	has, asked := backupKey(ctx, server)
	needs := false
	if asked == nil {
		if needs, err = newKeyFor(server, has, public, terminal); err != nil {
			return err
		}
	}
	if build.IsRelease(build.Version) && info.version == build.Version {
		done(stdout, "%s runs %s %s already", server, build.Name, build.Version)
	} else {
		step(stdout, "putting %s %s on %s, it runs %s now", build.Name, build.Version, server, info.version)
		if build.IsRelease(build.Version) {
			err = sshRun(ctx, server, hereLine("update", build.Version), nil, io.Discard, os.Stderr)
		} else {
			err = installMoin(ctx, server, info.arch)
		}
		if err != nil {
			return err
		}
		done(stdout, "%s runs %s %s", server, build.Name, build.Version)
	}
	if asked != nil {
		if has, err = backupKey(ctx, server); err != nil {
			return err
		}
		if needs, err = newKeyFor(server, has, public, terminal); err != nil {
			return err
		}
	}
	if !needs {
		return nil
	}
	if oldKey(has) {
		fmt.Fprintln(stdout, style.Warning.Render("!")+" "+server+" encrypts its copies with post-quantum keys from now on, so your backup key is new too.")
		fmt.Fprintln(stdout, "  The copies made so far open only by hand, with `age -d -i <your old key>`. Keep it until they expire.")
	}
	return newBackupKey(ctx, server, public, stdin, stdout)
}

// newKeyFor says whether the update gives server a backup key of yours:
// a new one in place of one of the old kind, or public, from
// --public-key, for a server with none or one of the old kind. A server
// that has public already needs nothing, so a script runs again as it
// is. It stops when a new key can't be shown, without a terminal, and
// when public is not the key the server has.
func newKeyFor(server string, has *daemon.BackupKey, public string, terminal bool) (bool, error) {
	old := oldKey(has)
	switch {
	case public != "" && has != nil && has.Public == public:
		return false, nil
	case public != "" && has != nil && !old:
		return false, fmt.Errorf("%s has another backup key of yours. Take this one with `%s backups set --server %s --public-key <age1pq1…>`", server, build.Name, server)
	case public != "":
		return true, nil
	case old && !terminal:
		return false, fmt.Errorf("%s encrypts its copies with post-quantum keys from now on, so it needs a new backup key of yours. Update it on a terminal, which makes one and shows it once. Or make one with `age-keygen -pq` and give its public half: `%s update --server %s --public-key <age1pq1…>`", server, build.Name, server)
	}
	return old, nil
}

// oldKey says the server has a backup key of yours of the old kind, X25519
// alone, as a server before this version answers it.
func oldKey(has *daemon.BackupKey) bool {
	return has != nil && !strings.HasPrefix(has.Public, "age1pq1")
}
