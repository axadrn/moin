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

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

func deploy(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	stdin, stdout := c.Stdin, c.Stdout
	noBackup := c.On("no-backup")
	force := c.On("force")
	manifestFile := cmp.Or(c.Flag("file"), manifestFileName())
	if c.Flag("file") != "" {
		cleanFile, err := protocol.CleanSubpath(manifestFile)
		if err != nil {
			return fmt.Errorf("--file: %w", err)
		}
		manifestFile = cleanFile
	}
	manifest, ok, err := loadDeployManifest(ctx, c, manifestFile)
	if err != nil || !ok {
		return err
	}
	if flagApp := c.App(); flagApp != "" && flagApp != manifest.App {
		return fmt.Errorf("%s names app %q, not %q", manifestFile, manifest.App, flagApp)
	}
	app := manifest.App
	server := cmp.Or(c.Server(), manifest.Server)
	if _, err := knownServer(server); err != nil {
		return err
	}
	image := cmp.Or(c.Flag("image"), manifest.Image)
	if image == "" && manifest.Follow != nil {
		image = manifest.Follow.Image
	}
	log := stdout
	if c.JSON() {
		log = colors(os.Stderr)
	}
	from, err := deploySource(ctx, image, log)
	if err != nil {
		return err
	}
	if err := checkCommitted(ctx, manifestFile, server); err != nil {
		return err
	}
	if err := checkFollowPushed(ctx, manifest.Follow, server, log); err != nil {
		return err
	}
	var pushed *bool
	if image == "" {
		upstream, ok := onRemote(ctx)
		pushed = &ok
		if upstream != "" && !ok && !c.JSON() {
			fmt.Fprintln(log, terminal.Warn(from+" is not on "+upstream+" yet. Deploying it anyway."))
		}
	}
	fmt.Fprintf(log, "%s · %s → %s\n", terminal.Bold.Render(app), from, server)
	if err := checkServer(ctx, server); err != nil {
		return err
	}
	prefix, _ := gitOutput(ctx, "rev-parse", "--show-prefix")
	folder := cmp.Or(strings.TrimSuffix(prefix, "/"), ".")
	if err := forward(ctx, server, app, folder, manifest.Follow != nil, force, c.line(app, server, 0)+" --force"); err != nil {
		return err
	}
	if image != "" {
		followed := manifest.Follow != nil && image == manifest.Follow.Image
		if err := bringImage(ctx, server, image, followed, log); err != nil {
			return err
		}
	}
	result, err := runDeploy(ctx, server, app, folder, manifestFile, image, noBackup, log)
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, struct {
			daemon.Result
			Pushed *bool `json:"pushed,omitempty"`
		}{result, pushed})
	}
	return finishDeploy(ctx, server, result, stdin, stdout)
}

func loadDeployManifest(ctx context.Context, c *Call, manifestFile string) (protocol.Manifest, bool, error) {
	body, err := os.ReadFile(manifestFile)
	if errors.Is(err, os.ErrNotExist) {
		return protocol.Manifest{}, false, handleMissingManifest(ctx, c, manifestFile)
	}
	if err != nil {
		return protocol.Manifest{}, false, err
	}
	manifest, err := protocol.ParseManifest(body)
	if err != nil {
		return protocol.Manifest{}, false, fmt.Errorf("%s: %w", manifestFile, err)
	}
	return manifest, true, nil
}

func handleMissingManifest(ctx context.Context, c *Call, manifestFile string) error {
	on, ok := onTerminal(ctx)
	if !ok || c.JSON() {
		return fmt.Errorf("no %s found in this folder: run `%s init` first", manifestFile, build.Name)
	}
	q := &terminal.Confirm{Question: fmt.Sprintf("No %s found. Run %s init now?", manifestFile, build.Name)}
	if err := on.ask(ctx, q); err != nil {
		return err
	}
	if !q.Yes {
		return nil
	}
	return runInitForFile(ctx, on, manifestFile, c.Stdout)
}

func checkCommitted(ctx context.Context, manifestFile, server string) error {
	changed, err := gitOutput(ctx, "status", "--porcelain", "--ignored", "--", manifestFile)
	if err != nil {
		return fmt.Errorf("check git status for %s: %w", manifestFile, err)
	}
	files, unstaged, err := changedComposeFiles(ctx, ".")
	if err != nil {
		return err
	}
	if changed != "" {
		files, unstaged = append([]string{manifestFile}, files...), append([]string{manifestFile}, unstaged...)
	}
	if len(files) == 0 {
		return nil
	}
	return fmt.Errorf("uncommitted changes in %s: commit first so git and %s stay in sync (`%s`)", strings.Join(files, " and "), server, commitLine("update", files, unstaged))
}

func changedComposeFiles(ctx context.Context, dir string) (files, unstaged []string, err error) {
	for _, name := range composeFileNames {
		changed, err := gitOutput(ctx, "-C", dir, "status", "--porcelain", "--", name)
		if err != nil {
			return nil, nil, fmt.Errorf("check git status for %s: %w", name, err)
		}
		if changed == "" {
			continue
		}
		files = append(files, name)
		if stagedDelete := strings.HasPrefix(changed, "D  "); !stagedDelete {
			unstaged = append(unstaged, name)
		}
	}
	return files, unstaged, nil
}

func commitLine(verb string, files, unstaged []string) string {
	names := make([]string, len(files))
	for i, file := range files {
		names[i] = filepath.Base(file)
	}
	commit := "git commit -m " + runner.ShellWord(verb+" "+strings.Join(names, " and "))
	if len(unstaged) == 0 {
		return commit
	}
	words := make([]string, len(unstaged))
	for i, file := range unstaged {
		words[i] = runner.ShellWord(file)
	}
	return "git add " + strings.Join(words, " ") + " && " + commit
}

func checkFollowPushed(ctx context.Context, follow *protocol.ManifestFollow, server string, log io.Writer) error {
	if follow == nil || follow.Repo == "" {
		return nil
	}
	asking, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ask := exec.CommandContext(asking, "git", "ls-remote", "--", follow.Repo, "refs/heads/"+follow.Branch)
	ask.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	ask.WaitDelay = time.Second
	out, err := ask.Output()
	if err != nil {
		fmt.Fprintln(log, terminal.Warn("This computer cannot read "+follow.Repo+". Is this commit pushed to "+follow.Branch+"? "+server+" deploys from there."))
		return nil
	}
	head, _, _ := strings.Cut(string(out), "\t")
	if head != "" && exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", "HEAD", head).Run() == nil {
		return nil
	}
	return fmt.Errorf("%s of %s does not have this commit, or has newer ones you did not pull: %s deploys from there, so git pull and push this commit first", follow.Branch, follow.Repo, server)
}

func finishDeploy(ctx context.Context, server string, result daemon.Result, stdin io.Reader, stdout io.Writer) error {
	bucketReady := true
	if len(result.Databases) > 0 {
		var bucket *daemon.Bucket
		err := sshJSON(ctx, server, []string{"bucket"}, nil, &bucket)
		bucketReady = err != nil || bucket != nil
	}
	printLive(stdout, result, server, bucketReady)
	for _, port := range result.Published {
		fmt.Fprintln(stdout, terminal.Warn(port.Text()+"."))
	}
	if result.DeployKey != "" && result.FollowRepo != "" {
		fmt.Fprintln(stdout)
		if err := ensureDeployKey(ctx, server, result.FollowRepo, result.DeployKey, stdout); err != nil {
			return err
		}
	}
	if result.Deploy != 1 {
		return nil
	}
	if sent, err := gitOutput(ctx, append([]string{"ls-tree", "--name-only", "HEAD", "--"}, composeFileNames...)...); err == nil && sent == "" {
		fmt.Fprintln(stdout, terminal.Warn("Stateless deploy (no compose.yml in the commit): files inside the container reset on next deploy. Add compose.yml with volumes: to persist SQLite or uploads."))
	}
	if status, err := quietStatus(ctx, server); err == nil && !status.Cloud {
		fmt.Fprintln(stdout)
		note(stdout, "Nobody watches "+server+" yet. If it dies at 3 a.m., your users tell you first.")
		fmt.Fprintln(stdout, "  "+command(stdout, build.Name+" cloud connect --server "+server)+"   "+terminal.Muted.Render("30 days free. No card."))
	}
	return offerClose(ctx, server, stdin, stdout)
}

func deploySource(ctx context.Context, image string, stdout io.Writer) (string, error) {
	commit, err := gitOutput(ctx, "rev-parse", "--short", "HEAD")
	if err != nil && image != "" {
		return "", errors.New("app deploy --image needs a git repo with at least one commit (for compose.yml and settings)")
	}
	if err != nil {
		return "", errors.New("app deploy sends committed files from this folder: run it inside a git repo with a commit")
	}
	if dirty, _ := gitOutput(ctx, "status", "--porcelain"); dirty != "" {
		fmt.Fprintln(stdout, terminal.Muted.Render("Changes that are not committed stay here: "+build.Name+" sends "+commit+"."))
	}
	if image != "" {
		return commit + " with image " + image, nil
	}
	return commit, nil
}

func onRemote(ctx context.Context) (remote string, ok bool) {
	branch, _ := gitOutput(ctx, "branch", "--show-current")
	if remote, _ := gitOutput(ctx, "config", "branch."+branch+".remote"); remote != "" {
		return remote, exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", "HEAD", "@{upstream}").Run() == nil
	}
	return "", false
}

func forward(ctx context.Context, server, app, folder string, wantsFollow, force bool, again string) error {
	status, err := serverStatus(ctx, server)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(status.Apps, func(each daemon.AppStatus) bool { return each.Name == app })
	if index < 0 {
		return nil
	}
	live := status.Apps[index]
	if live.Branch != "" && (wantsFollow || !force) {
		return fmt.Errorf("%s follows %s on %s. Push to deploy, or remove follow from %s and deploy with --force", app, live.Branch, server, manifestFileName())
	}
	if force {
		return nil
	}
	switch {
	case live.Folder != "" && live.Folder != folder:
		return fmt.Errorf("%s on %s was deployed from %s. This folder is %s. cd to %s, or: `%s`",
			app, server, folderName(live.Folder), folderName(folder), folderName(live.Folder), again)
	case live.Commit != "":
		if exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", live.Commit, "HEAD").Run() == nil {
			return nil
		}
		return fmt.Errorf("%s runs %s of %s, deployed %s. This folder does not have it: another app's code, an older copy, or history that was rewritten (rebase, squash, amend). git pull, or deploy the right folder. If you rewrote it on purpose: `%s`",
			server, live.Commit[:min(len(live.Commit), 7)], app, human.Ago(live.Deployed, time.Now()), again)
	case live.Image != "":
		return fmt.Errorf("%s on %s runs the image %s. Deploying this folder replaces it: `%s`", app, server, live.Image, again)
	}
	return fmt.Errorf("%s on %s was not deployed from git. Deploying this folder replaces it: `%s`", app, server, again)
}

func folderName(folder string) string {
	if folder == "." {
		return "the root of the repo"
	}
	return folder
}

func runDeploy(ctx context.Context, server, app, folder, manifestFile, image string, noBackup bool, stdout io.Writer) (daemon.Result, error) {
	args := []string{"deploy", app}
	if folder != "" {
		args = append(args, "--folder", folder)
	}
	if manifestFile != "" && manifestFile != manifestFileName() {
		args = append(args, "--manifest", manifestFile)
	}
	if noBackup {
		args = append(args, "--no-backup")
	}
	if image != "" {
		args = append(args, "--image", image)
	}
	message, _ := gitOutput(ctx, "log", "-1", "--format=%s")
	args = append(args, "--message", message)
	archive := exec.CommandContext(ctx, "git", "archive", "--format=tar.gz", "HEAD")
	pipe, err := archive.StdoutPipe()
	if err != nil {
		return daemon.Result{}, err
	}
	if err := archive.Start(); err != nil {
		return daemon.Result{}, err
	}
	defer archive.Wait()
	defer pipe.Close()
	return streamDeploy(ctx, server, args, pipe, stdout, "sending the source")
}

func streamDeploy(ctx context.Context, server string, args []string, stdin io.Reader, stdout io.Writer, first string) (daemon.Result, error) {
	out, err := sshLog(ctx, server, onServerLine(args...), stdin, stdout, first)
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

func printLive(stdout io.Writer, result daemon.Result, server string, bucket bool) {
	fmt.Fprintln(stdout)
	if len(result.Addresses) == 0 {
		done(stdout, "%s v%d runs. It has no domain yet: add domains in %s and run `%s app deploy`", result.App, result.Deploy, manifestFileName(), build.Name)
		return
	}
	done(stdout, "%s v%d is live: %s", result.App, result.Deploy, result.Addresses[0])
	for _, address := range result.Addresses[1:] {
		note(stdout, "also "+address)
	}
	for _, address := range result.CertificatePending {
		note(stdout, "No certificate yet for "+address+". It comes by itself once its DNS points at this server.")
	}
	switch {
	case len(result.Databases) == 0:
	case !bucket:
		hint(stdout, strings.Join(result.Databases, " and ")+" found. No backup yet:", build.Name+" backup set --server "+server+" --bucket <name>")
	default:
		hint(stdout, strings.Join(result.Databases, " and ")+" found. See its backups:", build.Name+" backup --app "+result.App+" --server "+server)
	}
}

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

type serverInfo struct {
	arch    string
	docker  bool
	version string
}

func probe(ctx context.Context, server string) (serverInfo, error) {
	line := "uname -m; command -v docker >/dev/null && echo docker; " + remoteBinary + " version 2>/dev/null | head -n 1; true"
	out, err := sshCommand(ctx, server, line, false).Output()
	if err != nil {
		return serverInfo{}, sshError(server, line, err)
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

func goArch(machine string) string {
	switch strings.TrimSpace(machine) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return ""
}

func checkServer(ctx context.Context, server string) error {
	info, err := probe(ctx, server)
	switch {
	case err != nil:
		return err
	case info.version == "" || !info.docker:
		return noMoin(server)
	case info.version != build.Version:
		return otherVersion(server)
	}
	return nil
}

func setUp(ctx context.Context, server, name string, info serverInfo, yes bool, stdin io.Reader, stdout io.Writer) error {
	if info.version == "" && info.arch == "" {
		return fmt.Errorf("%s is not a 64-bit Intel or ARM server, which %s needs", server, build.Name)
	}
	if err := confirm(ctx, yes, fmt.Sprintf("Set up %s on %s?", build.Name, server)); err != nil {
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
		return sshRun(ctx, server, onServerLine("setup", name), nil, io.Discard, os.Stderr)
	})
}

func installMoin(ctx context.Context, server, arch string) error {
	body, err := moinFor(ctx, arch)
	if err != nil {
		return err
	}
	if err := sshRun(ctx, server, shellJoin([]string{"sh", "-c", installScript(body)}), bytes.NewReader(body), io.Discard, os.Stderr); err != nil {
		return fmt.Errorf("put %s on %s: %w", build.Name, server, err)
	}
	return nil
}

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

func installScript(body []byte) string {
	sum := sha256.Sum256(body)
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
	}, "\n") + "\n"
}

func gitOutput(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	return strings.TrimSpace(string(out)), err
}
