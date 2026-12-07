package cli

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/style"
)

// deploy is `moin deploy --app <app> --server <server>`: it sends the
// last commit of this folder to the server, which builds and starts it as
// the app. The server is one of yours, with moin: `servers add` sets it
// up.
func deploy(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("deploy", "deploy --app <app> --server <server> [--image <image> | --catalog <name> [--domain <domain>]] [--no-copy] [--force] [--json]").withApp().withJSON()
	noCopy := flags.Bool("no-copy", false, flags.does("no-copy"))
	force := flags.Bool("force", false, flags.does("force"))
	image := flags.String("image", "", flags.does("image"))
	catalogApp := flags.String("catalog", "", flags.does("catalog"))
	domain := flags.String("domain", "", flags.does("domain"))
	if err := flags.parse(args); err != nil {
		return err
	}
	if *image != "" && *catalogApp != "" {
		return errors.New("deploy takes --image or --catalog, not both")
	}
	if *domain != "" && *catalogApp == "" {
		return fmt.Errorf("--domain goes with --catalog. Give your own app a domain with `%s domains add`", build.Name)
	}
	// This CLI holds the catalog of its version, like the server.
	if _, ok := catalog.Compose(*catalogApp); *catalogApp != "" && !ok {
		return fmt.Errorf("the catalog has no %s: see them with `%s catalog`", *catalogApp, build.Name)
	}
	suggested := newAppName(*image, *catalogApp)
	flags.newApp = &suggested
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	server := flags.serverNamed()
	// With --json, stdout is for the JSON alone: the log goes to stderr.
	log := stdout
	if flags.json() {
		log = terminal(os.Stderr)
	}
	// What to send first: without a commit there is nothing to deploy,
	// wherever it goes.
	from, err := deploySource(ctx, *image, *catalogApp, log)
	if err != nil {
		return err
	}
	// A deploy of this folder sends the commit from here, pushed or not.
	// A branch that follows none is not pushed on purpose: no warning.
	var pushed *bool
	if *image == "" && *catalogApp == "" {
		upstream, ok := onRemote(ctx)
		pushed = &ok
		if upstream != "" && !ok && !flags.json() {
			fmt.Fprintln(log, style.Warning.Render("!")+" "+from+" is not on "+upstream+" yet. Deploying it anyway.")
		}
	}
	fmt.Fprintf(log, "%s · %s → %s\n", style.Bold.Render(app), from, server)
	if err := checkServer(ctx, server, log); err != nil {
		return err
	}
	// A deploy that sends this folder, its source or with --image its
	// compose.yml, must move the app forward. --catalog sends nothing.
	folder := ""
	if *catalogApp == "" {
		folder = repoFolder(ctx)
		if err := forward(ctx, server, app, folder, *force, flags.line(app, server, 0)+" --force"); err != nil {
			return err
		}
	}
	if *image != "" {
		if err := bringImage(ctx, server, *image, log); err != nil {
			return err
		}
	}
	result, err := runDeploy(ctx, server, app, folder, *image, *catalogApp, *domain, *noCopy, log)
	if err != nil {
		return err
	}
	if flags.json() {
		return printJSON(stdout, struct {
			daemon.Result
			Pushed *bool `json:"pushed,omitempty"`
		}{result, pushed})
	}
	printLive(stdout, result, server, len(result.Databases) == 0 || hasBucket(ctx, server))
	for _, port := range result.Published {
		fmt.Fprintln(stdout, style.Warning.Render("!")+" "+port.Text()+".")
	}
	if result.Release == 1 {
		if status, err := quietStatus(ctx, server); err == nil && len(status.Watchers) == 0 {
			fmt.Fprintln(stdout)
			fmt.Fprintln(stdout, "  "+style.Muted.Render("Nobody watches "+server+" yet. If it dies at 3 a.m., your users tell you first."))
			fmt.Fprintln(stdout, "  "+command(stdout, build.Name+" watcher connect --server "+server)+"   "+style.Muted.Render("30 days free. No card."))
		}
		return offerClose(ctx, server, stdin, stdout)
	}
	return nil
}

// newAppName is the name the picker suggests for a new app: the
// catalog app's name, the last part of the image, like my-app of
// ghcr.io/you/my-app:1.4, or the name of this folder. It is cleaned to
// the rule of app names, and may still be empty.
func newAppName(image, catalogApp string) string {
	name := catalogApp
	if image != "" {
		name, _, _ = strings.Cut(image, "@")
		name = name[strings.LastIndex(name, "/")+1:]
		name, _, _ = strings.Cut(name, ":")
	} else if catalogApp == "" {
		folder, _ := os.Getwd()
		name = filepath.Base(folder)
	}
	clean := []rune(strings.ToLower(name))
	for index, letter := range clean {
		if (letter < 'a' || letter > 'z') && (letter < '0' || letter > '9') {
			clean[index] = '-'
		}
	}
	return strings.Trim(string(clean[:min(len(clean), 63)]), "-")
}

// deploySource says what the deploy sends, like "3f2a9c1" or "catalog
// umami". A deploy of this folder needs a commit: moin sends what is
// committed.
func deploySource(ctx context.Context, image, catalogApp string, stdout io.Writer) (string, error) {
	if catalogApp != "" {
		return "catalog " + catalogApp, nil
	}
	commit, err := gitOutput(ctx, "rev-parse", "--short", "HEAD")
	if err != nil && image != "" {
		return "", errors.New("deploy --image takes the compose.yml and the settings of this folder's commit, so it needs a git repository with a commit")
	}
	if err != nil {
		return "", errors.New("deploy sends the committed source of this folder: run it in a git repository with a commit, or deploy an app of the catalog with --catalog")
	}
	if dirty, _ := gitOutput(ctx, "status", "--porcelain"); dirty != "" {
		fmt.Fprintln(stdout, style.Muted.Render("Changes that are not committed stay here: "+build.Name+" sends "+commit+"."))
	}
	if image != "" {
		return commit + " with image " + image, nil
	}
	return commit, nil
}

// onRemote says whether the upstream of this branch has HEAD, and names
// its remote, like origin. Without an upstream, HEAD is on none, and the
// remote is "".
func onRemote(ctx context.Context) (remote string, ok bool) {
	branch, _ := gitOutput(ctx, "branch", "--show-current")
	if remote, _ := gitOutput(ctx, "config", "branch."+branch+".remote"); remote != "" {
		return remote, exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", "HEAD", "@{upstream}").Run() == nil
	}
	return "", false
}

// repoFolder is the folder of the repo this deploy sends, like apps/web,
// or "." for the root of the repo: git archive sends only the folder it
// runs in.
func repoFolder(ctx context.Context) string {
	prefix, _ := gitOutput(ctx, "rev-parse", "--show-prefix")
	return cmp.Or(strings.TrimSuffix(prefix, "/"), ".")
}

// forward stops a deploy of this folder that would not move the app
// forward. The folder must have the commit that runs live: else it holds
// another app's code, an older copy, or history that was rewritten, and
// the deploy would replace the app with it. It must be the folder of the
// repo the live release came from too: the apps of a monorepo share one
// history, so only the folder tells them apart. A release from before
// moin kept its folder is not checked for it. A live release without a
// commit, of the catalog or an image, is replaced by no folder either.
// --force, the command again, deploys anyway. An app that follows a
// branch takes its code from there, never from a folder. A new app, and
// a server that says none of this, have nothing to check.
func forward(ctx context.Context, server, app, folder string, force bool, again string) error {
	status, err := serverStatus(ctx, server)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(status.Apps, func(each daemon.AppStatus) bool { return each.Name == app })
	if index < 0 {
		return nil
	}
	live := status.Apps[index]
	if live.Branch != "" {
		return fmt.Errorf("%s follows %s on %s. Push to deploy, or stop following first: `%s follow rm --app %s --server %s`", app, live.Branch, server, build.Name, app, server)
	}
	switch {
	case force:
		return nil
	case live.Folder != "" && live.Folder != folder:
		return fmt.Errorf("%s on %s was deployed from %s. This folder is %s. cd to %s, or: `%s`",
			app, server, folderName(live.Folder), folderName(folder), folderName(live.Folder), again)
	case live.Commit != "":
		// No when HEAD does not build on it, and when git does not know it.
		if exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", live.Commit, "HEAD").Run() == nil {
			return nil
		}
		return fmt.Errorf("%s runs %s of %s, deployed %s. This folder does not have it: another app's code, an older copy, or history that was rewritten (rebase, squash, amend). git pull, or deploy the right folder. If you rewrote it on purpose: `%s`",
			server, live.Commit[:min(len(live.Commit), 7)], app, human.Ago(live.Deployed, time.Now()), again)
	case live.Catalog != "":
		return fmt.Errorf("%s on %s runs the catalog app %s. Deploying this folder replaces it: `%s`", app, server, live.Catalog, again)
	case live.Image != "":
		return fmt.Errorf("%s on %s runs the image %s. Deploying this folder replaces it: `%s`", app, server, live.Image, again)
	}
	return nil
}

// folderName says a folder of the repo in words: "." is its root.
func folderName(folder string) string {
	if folder == "." {
		return "the root of the repo"
	}
	return folder
}

// runDeploy runs the deploy on the server and shows its log as it comes.
// folder is the folder of the repo the source comes from, for its record.
func runDeploy(ctx context.Context, server, app, folder, image, catalogApp, domain string, noCopy bool, stdout io.Writer) (daemon.Result, error) {
	args := []string{"deploy", app}
	if folder != "" {
		args = append(args, "--folder", folder)
	}
	if noCopy {
		args = append(args, "--no-copy")
	}
	if image != "" {
		args = append(args, "--image", image)
	}
	if catalogApp != "" {
		args = append(args, "--catalog", catalogApp)
	}
	if domain != "" {
		args = append(args, "--domain", domain)
	}
	var source io.Reader
	if catalogApp == "" {
		archive := exec.CommandContext(ctx, "git", "archive", "--format=tar.gz", "HEAD")
		pipe, err := archive.StdoutPipe()
		if err != nil {
			return daemon.Result{}, err
		}
		if err := archive.Start(); err != nil {
			return daemon.Result{}, err
		}
		defer archive.Wait()
		// Closed first: git ends even when the server stops reading early.
		defer pipe.Close()
		source = pipe
	}
	return runRelease(ctx, server, args, source, stdout, "sending the source")
}

// runRelease runs a command on the server that starts a release, like a
// deploy, a rollback or a restart, shows its log and returns what runs.
func runRelease(ctx context.Context, server string, args []string, stdin io.Reader, stdout io.Writer, first string) (daemon.Result, error) {
	out, err := sshLog(ctx, server, hereLine(args...), stdin, stdout, first)
	var code exitCode
	if errors.As(err, &code) {
		return daemon.Result{}, fmt.Errorf("it did not work on %s: the lines above say why", server)
	}
	if err != nil {
		return daemon.Result{}, err
	}
	var result daemon.Result
	return result, readAnswer(server, out, &result)
}

// hasBucket reports whether the server has a bucket for its copies. When
// it does not answer, it says yes: no hint is better than a wrong one.
func hasBucket(ctx context.Context, server string) bool {
	var bucket *daemon.Bucket
	err := sshJSON(ctx, server, []string{"bucket"}, nil, &bucket)
	return err != nil || bucket != nil
}

// printLive says the app is live, with its address and what to do next:
// with a database, its backups, or the bucket they need first.
func printLive(stdout io.Writer, result daemon.Result, server string, bucket bool) {
	fmt.Fprintln(stdout)
	if len(result.Addresses) == 0 {
		done(stdout, "%s v%d runs. It has no domain yet: `%s domains add <domain> --app %s --server %s`", result.App, result.Release, build.Name, result.App, server)
		return
	}
	done(stdout, "%s v%d is live: %s", result.App, result.Release, result.Addresses[0])
	for _, address := range result.Addresses[1:] {
		fmt.Fprintln(stdout, "  "+style.Muted.Render("also "+address))
	}
	for _, address := range result.CertificatePending {
		fmt.Fprintln(stdout, "  "+style.Muted.Render("No certificate yet for "+address+". It comes by itself once its DNS points at this server."))
	}
	switch {
	case len(result.Databases) == 0:
	case !bucket:
		hint(stdout, strings.Join(result.Databases, " and ")+" found. No backup yet:", build.Name+" backups set --server "+server+" --bucket <name>")
	default:
		hint(stdout, strings.Join(result.Databases, " and ")+" found. See its backups:", build.Name+" backups --app "+result.App+" --server "+server)
	}
}

// sendImage puts a local image on the server: docker save here, docker
// load there.
func sendImage(ctx context.Context, server, image string) error {
	save := exec.CommandContext(ctx, "docker", "save", "--", image)
	save.Stderr = os.Stderr
	pipe, err := save.StdoutPipe()
	if err != nil {
		return err
	}
	if err := save.Start(); err != nil {
		return fmt.Errorf("docker save %s: %w", image, err)
	}
	loadErr := sshRun(ctx, server, shellJoin([]string{"docker", "load"}), pipe, io.Discard, os.Stderr)
	// Closed first, so docker save ends even when the server stopped
	// reading early.
	pipe.Close()
	saveErr := save.Wait()
	if loadErr != nil {
		return loadErr
	}
	if saveErr != nil {
		return fmt.Errorf("docker save %s: %w. Is the image on this computer? See `docker images`", image, saveErr)
	}
	return nil
}

// serverInfo is what a server has before a deploy.
type serverInfo struct {
	arch    string // like amd64
	docker  bool
	version string // moin's version, "" without moin
}

// probe looks at the server with one SSH call, as the SSH user.
func probe(ctx context.Context, server string) (serverInfo, error) {
	line := "uname -m; command -v docker >/dev/null && echo docker; " + remoteBinary + " version 2>/dev/null | head -n 1; true"
	out, err := sshCommand(ctx, server, line, false).Output()
	if err != nil {
		return serverInfo{}, sshError(server, err)
	}
	info := serverInfo{}
	for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch {
		case i == 0:
			info.arch = goArch(line)
		case line == "docker":
			info.docker = true
		case strings.HasPrefix(line, build.Name+" "):
			info.version = strings.TrimPrefix(line, build.Name+" ")
		}
	}
	return info, nil
}

// goArch is Go's name for what uname -m says, "" for one moin has no
// build for.
func goArch(machine string) string {
	switch strings.TrimSpace(machine) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return ""
}

// checkServer looks at a server before a deploy: it needs Docker and
// moin, which `servers add` puts there. Another version of moin gets a
// hint, never an update.
func checkServer(ctx context.Context, server string, stdout io.Writer) error {
	info, err := probe(ctx, server)
	switch {
	case err != nil:
		return err
	case oldDaemon(info.version):
		return oldDaemonError(server, info.version)
	case info.version == "" || !info.docker:
		return noMoin(server)
	}
	warnOtherVersion(stdout, server, info.version)
	return nil
}

// setUp gives a server what moin needs: Docker and moin, after a yes, and
// the daemon, which takes name when the server has none yet.
func setUp(ctx context.Context, server, name string, info serverInfo, yes bool, stdin io.Reader, stdout io.Writer) error {
	if info.version == "" && info.arch == "" {
		return fmt.Errorf("%s is not a 64-bit Intel or ARM server, which %s needs", server, build.Name)
	}
	if err := confirm(stdin, stdout, yes, fmt.Sprintf("Set up %s on %s?", build.Name, server)); err != nil {
		return err
	}
	if !info.docker {
		if _, err := sshLog(ctx, server, shellJoin([]string{"sh", "-c", "curl -fsSL https://get.docker.com | sh"}), nil, stdout, "installing Docker"); err != nil {
			return fmt.Errorf("install Docker on %s: %w", server, err)
		}
	}
	if info.version == "" {
		err := task(stdout, "installing "+build.Name+" "+build.Version, func() error {
			return installMoin(ctx, server, info.arch)
		})
		if err != nil {
			return err
		}
	}
	return task(stdout, "starting the daemon: backups, checks, reports", func() error {
		return sshRun(ctx, server, hereLine("setup", name), nil, io.Discard, os.Stderr)
	})
}

// lastOldVersion is the last release whose daemon took its commands from
// elsewhere, not over SSH.
const lastOldVersion = "v1.0.0-beta.37"

// oldDaemon reports whether version is that release or one before it.
func oldDaemon(version string) bool {
	return build.IsRelease(version) && !build.NewerVersion(version, lastOldVersion)
}

// oldDaemonError says how to remove the daemon of an old release, which
// takes no commands over SSH.
func oldDaemonError(server, version string) error {
	target, _ := sshTarget(server)
	return fmt.Errorf("%s still runs the daemon of %s %s, which takes no commands over SSH. Remove it first, the apps keep running: ssh -t %s %s daemon uninstall. The Upgrade steps of beta.38 in the changelog say what follows", server, build.Name, version, target, build.Name)
}

// warnOtherVersion says when the server runs another moin than this CLI.
func warnOtherVersion(stdout io.Writer, server, version string) {
	if version == build.Version || !build.IsRelease(version) || !build.IsRelease(build.Version) {
		return
	}
	fmt.Fprintln(stdout, style.Warning.Render(fmt.Sprintf("%s runs %s %s, this CLI is %s.", server, build.Name, version, build.Version)))
	hint(stdout, "Put this version there with", build.Name+" update --server "+server)
}

// installMoin puts this CLI's version of moin on a server: for a release
// the signed binary of the server's platform, else this very binary.
func installMoin(ctx context.Context, server, arch string) error {
	body, err := moinFor(ctx, arch)
	if err != nil {
		return err
	}
	return sendBinary(ctx, server, body)
}

// moinFor is the moin binary of this version for a linux server.
func moinFor(ctx context.Context, arch string) ([]byte, error) {
	if build.IsRelease(build.Version) {
		return daemon.FetchRelease(ctx, build.Version, "linux", arch)
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != arch {
		return nil, fmt.Errorf("this build of %s is %s/%s and cannot run on a linux/%s server. Use a release, or build it for linux/%s", build.Name, runtime.GOOS, runtime.GOARCH, arch, arch)
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(self)
}

// sendBinary puts body on the server as its moin and restarts the daemon
// when it has one.
func sendBinary(ctx context.Context, server string, body []byte) error {
	err := sshRun(ctx, server, shellJoin([]string{"sh", "-c", installScript(body)}), bytes.NewReader(body), io.Discard, os.Stderr)
	if err != nil {
		return fmt.Errorf("put %s on %s: %w", build.Name, server, err)
	}
	return nil
}

// installScript is what a server runs to take body from stdin as its moin,
// one step a line. The server checks the SHA-256 of what arrived, so a cut
// off upload never gets installed, and that the new binary runs and says
// it is this version. Only then it moves it over the old one. It uses
// plain sh tools, never a here command, so a server of any version takes
// it.
func installScript(body []byte) string {
	sum := sha256.Sum256(body)
	unit := build.Name + "-daemon"
	return strings.Join([]string{
		"set -e",
		"new=" + shellJoin([]string{remoteBinary + ".new"}),
		"want=" + shellJoin([]string{build.Name + " " + build.Version}),
		`trap 'rm -f "$new"' EXIT`,
		"mkdir -p " + shellJoin([]string{path.Dir(remoteBinary)}),
		`cat > "$new"`,
		`printf '%s  %s\n' ` + shellJoin([]string{hex.EncodeToString(sum[:])}) + ` "$new" | sha256sum -c >/dev/null 2>&1 || { echo "the upload arrived incomplete, nothing changed" >&2; exit 1; }`,
		`chmod 755 "$new"`,
		`got=$("$new" version | head -n 1)`,
		`[ "$got" = "$want" ] || { echo "the new binary says $got, not $want, nothing changed" >&2; exit 1; }`,
		"sync",
		`mv "$new" ` + shellJoin([]string{remoteBinary}),
		"if [ -f " + shellJoin([]string{"/etc/systemd/system/" + unit + ".service"}) + " ]; then",
		"\tsystemctl try-restart " + shellJoin([]string{unit}) + ` || { echo "the new binary is in place, but its daemon did not restart: run systemctl restart ` + unit + `" >&2; exit 1; }`,
		"fi",
	}, "\n") + "\n"
}

// gitOutput runs git in this folder and returns what it printed.
func gitOutput(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	return strings.TrimSpace(string(out)), err
}
