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

type project struct {
	dir      string
	file     string
	manifest protocol.Manifest
	err      error
}

func (p project) path() string { return filepath.Join(p.dir, p.file) }

func (p project) git(ctx context.Context, args ...string) (string, error) {
	return gitOutput(ctx, append([]string{"-C", p.dir}, args...)...)
}

func (p project) follows(live daemon.AppStatus, folder string) bool {
	want := p.manifest.Follow
	return !want.Off() && daemon.SSHRepo(want.Repo) == live.Repo && want.Branch == live.Branch && want.Tag == live.Tag &&
		live.Folder == folder && live.Manifest == p.file
}

type deployed struct {
	daemon.Result
	Pushed *bool `json:"pushed,omitempty"`
}

func deploy(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	projects, err := findProjects(ctx, c.Flag("file"))
	if err != nil {
		return err
	}
	if len(projects) == 0 {
		return handleMissingManifest(ctx, c, cmp.Or(c.Flag("file"), manifestFileName()))
	}
	picked, err := pickProjects(ctx, c, projects)
	if err != nil {
		return err
	}
	log := c.Stdout
	if c.JSON() {
		log = colors(os.Stderr)
	}
	results, failed := []deployed{}, 0
	for _, p := range picked {
		result, err := deployProject(ctx, c, p, log)
		if err != nil && len(picked) == 1 {
			return err
		}
		if err != nil {
			failed++
			printError(os.Stderr, fmt.Errorf("%s: %w", p.path(), err))
			continue
		}
		results = append(results, result)
	}
	if c.JSON() && (c.On("all") || len(picked) > 1) {
		err = printJSON(c.Stdout, results)
	} else if c.JSON() {
		err = printJSON(c.Stdout, results[0])
	}
	if failed > 0 {
		fmt.Fprintln(log)
		fmt.Fprintln(log, terminal.Warn(fmt.Sprintf("%d of %d apps are not deployed. The lines above say why.", failed, len(picked))))
		return errReported
	}
	return err
}

func findProjects(ctx context.Context, file string) ([]project, error) {
	if file != "" {
		if _, err := os.Stat(file); err != nil {
			return nil, nil
		}
		return []project{readProject(file)}, nil
	}
	names, err := gitOutput(ctx, "ls-files", "-z", "--deduplicate", "--cached", "--others", "--exclude-standard")
	if err != nil {
		entries, err := os.ReadDir(".")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			names += entry.Name() + "\x00"
		}
	}
	projects := []project{}
	for name := range strings.SplitSeq(names, "\x00") {
		if !protocol.IsManifestFile(filepath.Base(name), manifestFileName()) {
			continue
		}
		if _, err := os.Stat(name); err == nil {
			projects = append(projects, readProject(name))
		}
	}
	return projects, nil
}

func readProject(name string) project {
	p := project{dir: filepath.Dir(name), file: filepath.Base(name)}
	if p.err = checkRegularOrMissing(name); p.err != nil {
		return p
	}
	body, err := os.ReadFile(name)
	if err != nil {
		p.err = err
		return p
	}
	if p.manifest, err = protocol.ParseManifest(body); err != nil {
		p.err = fmt.Errorf("%s: %w", name, err)
	}
	return p
}

func pickProjects(ctx context.Context, c *Call, projects []project) ([]project, error) {
	app, server := c.App(), c.Server()
	matching := slices.DeleteFunc(slices.Clone(projects), func(p project) bool {
		return p.err == nil && (app != "" && p.manifest.App != app || server != "" && p.manifest.Server != server)
	})
	readable := slices.DeleteFunc(slices.Clone(matching), func(p project) bool { return p.err != nil })
	if app != "" && len(readable) > 0 {
		matching = readable
	}
	if len(matching) == 0 && len(projects) == 1 {
		p := projects[0]
		return nil, fmt.Errorf("%s names app %q on server %q: change it there, commit and deploy again", p.path(), p.manifest.App, p.manifest.Server)
	}
	if len(matching) == 0 {
		return nil, fmt.Errorf("no %s here names this app and server. Found:\n%s", manifestFileName(), projectLines(projects))
	}
	if app != "" || c.On("all") || len(matching) == 1 {
		return checkProjects(matching)
	}
	on, ok := onTerminal(ctx)
	if !ok || c.JSON() {
		return nil, fmt.Errorf("%d apps here. Add --all, or --file with one of them:\n%s", len(matching), projectLines(matching))
	}
	choices := []terminal.Choice{}
	for _, p := range matching {
		choices = append(choices, terminal.Choice{Name: cmp.Or(p.manifest.App, p.path()), Hint: terminal.Muted.Render(projectHint(p))})
	}
	choices = append(choices, terminal.Choice{Name: fmt.Sprintf("All %d apps", len(matching)), Hint: terminal.Muted.Render("one after the other")})
	index, err := on.pick(ctx, "Which app?", choices, 0)
	if err != nil {
		return nil, err
	}
	if index < len(matching) {
		matching = matching[index : index+1]
	}
	return checkProjects(matching)
}

func checkProjects(projects []project) ([]project, error) {
	errs, seen := []error{}, map[string]string{}
	for _, p := range projects {
		name := p.manifest.App + " on " + p.manifest.Server
		switch {
		case p.err != nil:
			errs = append(errs, p.err)
		case seen[name] != "":
			errs = append(errs, fmt.Errorf("%s and %s both name %s", seen[name], p.path(), name))
		}
		seen[name] = p.path()
	}
	return projects, errors.Join(errs...)
}

func projectHint(p project) string {
	if p.err != nil {
		return "cannot be read"
	}
	return "on " + p.manifest.Server + ", " + p.path()
}

func projectLines(projects []project) string {
	lines := []string{}
	for _, p := range projects {
		lines = append(lines, "  "+p.path()+"   "+strings.TrimSpace(p.manifest.App+" "+strings.TrimSuffix(projectHint(p), ", "+p.path())))
	}
	return strings.Join(lines, "\n")
}

func deployProject(ctx context.Context, c *Call, p project, log io.Writer) (deployed, error) {
	app, server := p.manifest.App, p.manifest.Server
	if _, err := knownServer(server); err != nil {
		return deployed{}, err
	}
	commit, err := p.git(ctx, "rev-parse", "--short", "HEAD")
	if err != nil {
		return deployed{}, errors.New("app deploy sends committed files: run it inside a git repo with a commit")
	}
	if err := checkCommitted(ctx, p); err != nil {
		return deployed{}, err
	}
	if err := checkServer(ctx, server); err != nil {
		return deployed{}, err
	}
	live, err := liveApp(ctx, server, app)
	if err != nil {
		return deployed{}, err
	}
	prefix, _ := p.git(ctx, "rev-parse", "--show-prefix")
	folder := cmp.Or(strings.TrimSuffix(prefix, "/"), ".")
	if p.follows(live, folder) {
		return deployFollowed(ctx, c, p, log)
	}
	if err := checkFollowed(ctx, p, log); err != nil {
		return deployed{}, err
	}
	upstream, pushed := p.onRemote(ctx)
	if upstream != "" && !pushed {
		fmt.Fprintln(log, terminal.Warn(commit+" is not on "+upstream+" yet. Deploying it anyway."))
	}
	if dirty, _ := p.git(ctx, "status", "--porcelain", "--", "."); dirty != "" {
		fmt.Fprintln(log, terminal.Muted.Render("Changes that are not committed stay here: "+build.Name+" sends "+commit+"."))
	}
	fmt.Fprintf(log, "%s · %s → %s\n", terminal.Bold.Render(app), commit, server)
	if !c.On("force") {
		if err := forward(ctx, p, live, folder, c.line(app, server, 0)+" --force"); err != nil {
			return deployed{}, err
		}
	}
	result, err := sendSource(ctx, p, folder, c.On("no-backup"), log)
	if err != nil {
		return deployed{}, err
	}
	answer := deployed{Result: result, Pushed: &pushed}
	if c.JSON() {
		return answer, nil
	}
	return answer, finishDeploy(ctx, server, result, c.Stdin, log)
}

func deployFollowed(ctx context.Context, c *Call, p project, log io.Writer) (deployed, error) {
	app, server, follow := p.manifest.App, p.manifest.Server, p.manifest.Follow
	fmt.Fprintf(log, "%s · newest commit of %s → %s\n", terminal.Bold.Render(app), cmp.Or(follow.Branch, "tag "+follow.Tag), server)
	if target, err := followedCommit(ctx, p); err == nil && !p.isHead(ctx, target) {
		how := "Push it to deploy it."
		if follow.Tag != "" {
			how = "Tag it with a higher version and push the tag to deploy it."
		}
		fmt.Fprintln(log, terminal.Warn("Your last commit here is not the one it deploys. "+how))
	}
	args := []string{"deploy", app, "--followed"}
	if c.On("no-backup") {
		args = append(args, "--no-backup")
	}
	result, err := streamDeploy(ctx, server, args, nil, log, "reading the repo")
	if err != nil {
		return deployed{}, err
	}
	result.DeployKey = ""
	if c.JSON() {
		return deployed{Result: result}, nil
	}
	return deployed{Result: result}, finishDeploy(ctx, server, result, c.Stdin, log)
}

func handleMissingManifest(ctx context.Context, c *Call, file string) error {
	dir, base := filepath.Split(file)
	if dir != "" && filepath.Clean(dir) != "." {
		folder := strings.TrimSuffix(filepath.Clean(dir), string(filepath.Separator))
		return fmt.Errorf("no %s here: run `cd %s && %s init` first", file, folder, build.Name)
	}
	on, ok := onTerminal(ctx)
	if !ok || c.JSON() {
		return fmt.Errorf("no %s in this folder or below: run `%s init` first", file, build.Name)
	}
	q := &terminal.Confirm{Question: fmt.Sprintf("No %s found. Run %s init now?", file, build.Name)}
	if err := on.ask(ctx, q); err != nil {
		return err
	}
	if !q.Yes {
		return nil
	}
	return initManifest(ctx, &Call{Stdout: c.Stdout, flags: map[string]string{"file": base}})
}

func checkCommitted(ctx context.Context, p project) error {
	names := []string{p.file}
	name := p.manifest.SourceFile()
	if name != "" {
		names = append(names, name)
	}
	files, unstaged, err := changedFiles(ctx, p.dir, names)
	if err != nil {
		return err
	}
	if len(files) > 0 {
		return fmt.Errorf("uncommitted changes in %s: commit first so git and %s stay in sync (`%s`)", strings.Join(files, " and "), p.manifest.Server, commitLine("update", files, unstaged))
	}
	if name == "" {
		return nil
	}
	if kind, err := p.git(ctx, "cat-file", "-t", "HEAD:./"+name); err != nil || kind != "blob" {
		return fmt.Errorf("%s says %s, but that file is not there. Write it, or change the line in %s", p.path(), manifestSourceLine(p.manifest), p.file)
	}
	return nil
}

func manifestSourceLine(m protocol.Manifest) string {
	if file := m.SourceFile(); file != "" {
		return m.From.Kind + ": " + file
	}
	return m.Kind()
}

func changedFiles(ctx context.Context, dir string, names []string) (files, unstaged []string, err error) {
	for _, name := range names {
		changed, err := gitOutput(ctx, "-C", dir, "status", "--porcelain", "--ignored", "--", name)
		if err != nil {
			return nil, nil, fmt.Errorf("check git status for %s: %w", name, err)
		}
		if changed == "" {
			continue
		}
		file := filepath.Join(dir, name)
		files = append(files, file)
		if stagedDelete := strings.HasPrefix(changed, "D  "); !stagedDelete {
			unstaged = append(unstaged, file)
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

type remoteCommit struct {
	id  string
	tag string
}

func followedCommit(ctx context.Context, p project) (remoteCommit, error) {
	follow := p.manifest.Follow
	args := []string{"-C", p.dir, "ls-remote", "--", follow.Repo, "refs/heads/" + follow.Branch}
	if follow.Tag != "" {
		args = []string{"-C", p.dir, "ls-remote", "--tags", "--", follow.Repo}
	}
	asking, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ask := exec.CommandContext(asking, "git", args...)
	ask.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	ask.WaitDelay = time.Second
	out, err := ask.Output()
	if err != nil {
		return remoteCommit{}, err
	}
	if follow.Tag != "" {
		tag, id := protocol.NewestRemoteTag(follow.Tag, string(out))
		return remoteCommit{id: id, tag: tag}, nil
	}
	id, _, _ := strings.Cut(string(out), "\t")
	return remoteCommit{id: id}, nil
}

func (p project) isHead(ctx context.Context, commit remoteCommit) bool {
	head, err := p.git(ctx, "rev-parse", "HEAD")
	return err == nil && head == commit.id
}

func checkFollowed(ctx context.Context, p project, log io.Writer) error {
	follow, server := p.manifest.Follow, p.manifest.Server
	if follow.Off() {
		return nil
	}
	target, err := followedCommit(ctx, p)
	if err != nil {
		fmt.Fprintln(log, terminal.Warn("This computer cannot read "+follow.Repo+". Is this commit pushed? "+server+" deploys from there."))
		return nil
	}
	if p.isHead(ctx, target) {
		return nil
	}
	if follow.Branch != "" {
		return fmt.Errorf("%s follows %s of %s, and its newest commit is not the one here: git pull, git push, then deploy again", p.manifest.App, follow.Branch, follow.Repo)
	}
	if target.tag != "" {
		return fmt.Errorf("%s follows the tags %s, and the newest one, %s, is not the commit here. Tag this commit with a higher version and push the tag, then deploy again", p.manifest.App, follow.Tag, target.tag)
	}
	first := strings.Replace(follow.Tag, "*", "1.0.0", 1)
	return fmt.Errorf("%s follows the tags %s, and the repo has none yet. Tag this commit, then deploy again: `git tag %s && git push origin %s`", p.manifest.App, follow.Tag, first, first)
}

func finishDeploy(ctx context.Context, server string, result daemon.Result, stdin io.Reader, stdout io.Writer) error {
	backedUp := true
	if len(result.Databases) > 0 {
		var backups daemon.BucketCheck
		err := sshJSON(ctx, server, []string{"bucket", "check"}, nil, &backups)
		backedUp = err != nil || backups.Bucket != nil || backups.Cloud
	}
	printLive(stdout, result, server, backedUp)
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
	if status, err := quietStatus(ctx, server); err == nil && !status.Cloud {
		fmt.Fprintln(stdout)
		note(stdout, "Nobody watches "+server+" yet. If it dies at 3 a.m., your users tell you first.")
		fmt.Fprintln(stdout, "  "+command(stdout, build.Name+" cloud connect --server "+server)+"   "+terminal.Muted.Render("30 days free. No card."))
	}
	return offerClose(ctx, server, stdin, stdout)
}

func (p project) onRemote(ctx context.Context) (remote string, ok bool) {
	branch, _ := p.git(ctx, "branch", "--show-current")
	remote, _ = p.git(ctx, "config", "branch."+branch+".remote")
	if remote == "" {
		return "", false
	}
	_, err := p.git(ctx, "merge-base", "--is-ancestor", "HEAD", "@{upstream}")
	return remote, err == nil
}

func liveApp(ctx context.Context, server, app string) (daemon.AppStatus, error) {
	status, err := serverStatus(ctx, server)
	if err != nil {
		return daemon.AppStatus{}, err
	}
	for _, each := range status.Apps {
		if each.Name == app {
			return each, nil
		}
	}
	return daemon.AppStatus{}, nil
}

func forward(ctx context.Context, p project, live daemon.AppStatus, folder, again string) error {
	app, server := p.manifest.App, p.manifest.Server
	if live.Name == "" {
		return nil
	}
	_, missing := p.git(ctx, "merge-base", "--is-ancestor", live.Commit, "HEAD")
	switch {
	case live.Folder != "" && live.Folder != folder:
		return fmt.Errorf("%s on %s was deployed from %s. This folder is %s. cd to %s, or: `%s`",
			app, server, folderName(live.Folder), folderName(folder), folderName(live.Folder), again)
	case live.Commit == "":
		return fmt.Errorf("%s on %s was not deployed from git. Deploying this folder replaces it: `%s`", app, server, again)
	case live.Manifest != "" && live.Manifest != p.file:
		return fmt.Errorf("%s on %s was deployed from %s, and %s names the same app. Give it an app name of its own, or replace the app: `%s`", app, server, live.Manifest, p.file, again)
	case missing == nil:
		return nil
	}
	return fmt.Errorf("%s runs %s of %s, deployed %s. This folder does not have it: another app's code, an older copy, or history that was rewritten (rebase, squash, amend). git pull, or deploy the right folder. If you rewrote it on purpose: `%s`",
		server, live.Commit[:min(len(live.Commit), 7)], app, human.Ago(live.Deployed, time.Now()), again)
}

func folderName(folder string) string {
	if folder == "." {
		return "the root of the repo"
	}
	return folder
}

func sendSource(ctx context.Context, p project, folder string, noBackup bool, stdout io.Writer) (daemon.Result, error) {
	args := []string{"deploy", p.manifest.App, "--folder", folder}
	if tree, err := p.git(ctx, "rev-parse", "HEAD:./"); err == nil {
		args = append(args, "--tree", tree)
	}
	if p.file != manifestFileName() {
		args = append(args, "--manifest", p.file)
	}
	tag, err := p.headTag(ctx)
	if err != nil {
		return daemon.Result{}, err
	}
	if tag != "" {
		args = append(args, "--tag", tag)
	}
	if noBackup {
		args = append(args, "--no-backup")
	}
	message, _ := p.git(ctx, "log", "-1", "--format=%s")
	args = append(args, "--message", message)
	archive := exec.CommandContext(ctx, "git", "-C", p.dir, "archive", "--format=tar.gz", "HEAD")
	pipe, err := archive.StdoutPipe()
	if err != nil {
		return daemon.Result{}, err
	}
	if err := archive.Start(); err != nil {
		return daemon.Result{}, err
	}
	defer archive.Wait()
	defer pipe.Close()
	return streamDeploy(ctx, p.manifest.Server, args, pipe, stdout, "sending the source")
}

func (p project) headTag(ctx context.Context) (string, error) {
	follow := p.manifest.Follow
	if follow == nil || follow.Off() || follow.Tag == "" {
		return "", nil
	}
	out, err := p.git(ctx, "tag", "--points-at", "HEAD", "--list", follow.Tag)
	if err != nil {
		return "", err
	}
	tag := protocol.NewestTag(follow.Tag, strings.Fields(out))
	if tag == "" {
		return "", fmt.Errorf("%s: HEAD has no tag like %s, and image: uses ${%s}. Tag this commit and push the tag, then deploy again", p.manifest.App, follow.Tag, protocol.TagVar)
	}
	return tag, nil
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

func printLive(stdout io.Writer, result daemon.Result, server string, backedUp bool) {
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
	case !backedUp:
		hint(stdout, strings.Join(result.Databases, " and ")+" found. No backup yet:", build.Name+" backup set --server "+server+" --bucket <name>")
	default:
		hint(stdout, strings.Join(result.Databases, " and ")+" found. See its backups:", build.Name+" backup --app "+result.App+" --server "+server)
	}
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
