package daemon

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const (
	followEvery     = 5 * time.Second
	alertAfter      = 30 * time.Minute
	unreadableAfter = 5 * time.Minute
	parallelLooks   = 4
)

type Follow struct {
	App       string  `json:"-"`
	Repo      string  `json:"repo,omitempty"`
	Branch    string  `json:"branch,omitempty"`
	Tag       string  `json:"tag,omitempty"`
	Path      string  `json:"path,omitempty"`
	Manifest  string  `json:"manifest,omitempty"`
	Commit    string  `json:"commit,omitempty"`
	Version   string  `json:"version,omitempty"`
	Tree      string  `json:"tree,omitempty"`
	Waiting   Waiting `json:"waiting,omitzero"`
	Unread    int64   `json:"unread_since,omitempty"`
	Problem   string  `json:"problem,omitempty"`
	PublicKey string  `json:"public_key,omitempty"`
}

type Waiting struct {
	Commit string `json:"commit"`
	Image  string `json:"image"`
	Reason string `json:"reason"`
	Since  int64  `json:"since"`
}

type followTarget struct {
	commit string
	tag    string
}

func (t followTarget) String() string { return cmp.Or(t.tag, short(t.commit)) }

func (f Follow) from() string {
	if f.Tag != "" {
		return "tag " + f.Tag
	}
	return f.Branch
}

func (f Follow) sameTarget(other *Follow) bool {
	return other != nil && other.Repo == f.Repo && other.Branch == f.Branch && other.Tag == f.Tag && other.Path == f.Path && other.Manifest == f.Manifest
}

func (f Follow) reached(target followTarget) bool {
	if f.Tag == "" || f.Version == "" {
		return target.commit == f.Commit
	}
	return !protocol.TagIsNewer(f.Tag, target.tag, f.Version)
}

var errFollowStopped = errors.New("another deploy came first, or the app stopped or follows something else now")

type expectedFollowKey struct{}

func withExpectedFollow(ctx context.Context, f Follow) context.Context {
	return context.WithValue(ctx, expectedFollowKey{}, f)
}

func expectedFollow(ctx context.Context) (Follow, bool) {
	f, ok := ctx.Value(expectedFollowKey{}).(Follow)
	return f, ok
}

func (a *apps) deployKey(app string) string  { return filepath.Join(a.appDir(app), "deploy.key") }
func (a *apps) knownHosts(app string) string { return filepath.Join(a.appDir(app), "known_hosts") }

func (a *apps) following(app string) (f Follow, ok bool) {
	state, err := a.load(app)
	if err != nil || state.Follow == nil {
		return Follow{}, false
	}
	f = *state.Follow
	f.App = app
	return f, true
}

func (a *apps) removeDeployKey(app string) error {
	for _, name := range []string{a.deployKey(app), a.knownHosts(app)} {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func FollowingOnServer(dir, app string) (Follow, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Follow{}, err
	}
	f, _ := a.following(app)
	f.App = app
	return f, nil
}

func (a *apps) ensureDeployKey(app string) (string, error) {
	key := a.deployKey(app)
	if _, err := os.Stat(key); err != nil {
		comment := build.Name + " " + app
		if config, err := LoadConfig(); err == nil && config.Name != "" {
			comment += " on " + config.Name
		}
		output, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", comment, "-f", key).CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("make the deploy key: %s", cmp.Or(lastLine(string(output)), err.Error()))
		}
		_ = os.Remove(key + ".pub")
	}
	public, err := exec.Command("ssh-keygen", "-y", "-f", key).Output()
	if err != nil {
		return "", fmt.Errorf("read the deploy key: %w", err)
	}
	return strings.TrimSpace(string(public)), nil
}

func (a *apps) stopFollowing(app string) error {
	err := a.change(app, func(state *App) error {
		state.Follow = nil
		return nil
	})
	if err != nil {
		return err
	}
	return a.removeDeployKey(app)
}

var (
	ErrRepoWithSecret = errors.New("A repo address takes no password or token: the server pulls with its own deploy key. Use https://host/owner/repo.")
	ErrInvalidRepo    = errors.New("That is not a repo address. Use https://host/owner/repo or git@host:owner/repo.git.")
)

var (
	repoUser     = `[A-Za-z0-9_][A-Za-z0-9._-]*`
	repoUserForm = regexp.MustCompile(`^` + repoUser + `$`)
	repoHost     = `([A-Za-z0-9][A-Za-z0-9.-]*|\[[0-9A-Fa-f:.]+\])`
	repoPath     = `([A-Za-z0-9._~][A-Za-z0-9._~/-]*)`
	httpsRepo    = regexp.MustCompile(`^https?://` + repoHost + `(?::[0-9]+)?/` + repoPath + `$`)
	repoForms    = []*regexp.Regexp{
		httpsRepo,
		regexp.MustCompile(`^ssh://(?:` + repoUser + `@)?` + repoHost + `(?::[0-9]+)?/` + repoPath + `$`),
		regexp.MustCompile(`^` + repoUser + `@` + repoHost + `:` + repoPath + `$`),
	}
)

func ValidRepo(repo string) bool {
	return slices.ContainsFunc(repoForms, func(form *regexp.Regexp) bool { return form.MatchString(repo) })
}

func CheckRepo(repo string) error {
	if ValidRepo(repo) {
		return nil
	}
	if repoHasSecret(repo) {
		return ErrRepoWithSecret
	}
	return ErrInvalidRepo
}

func repoHasSecret(repo string) bool {
	trimmed := strings.TrimSpace(repo)
	if strings.ContainsAny(trimmed, "?#") {
		return true
	}
	lower := strings.ToLower(trimmed)
	if rest, ok := cutHTTPPrefix(lower); ok {
		authority, _, _ := strings.Cut(rest, "/")
		return strings.Contains(authority, "@")
	}
	if _, rest, ok := strings.Cut(lower, "://"); ok {
		authority, _, _ := strings.Cut(rest, "/")
		user, _, hasAt := strings.Cut(authority, "@")
		return hasAt && (strings.Contains(user, ":") || !repoUserForm.MatchString(user))
	}
	user, _, hasAt := strings.Cut(trimmed, "@")
	return hasAt && strings.Contains(user, ":")
}

func cutHTTPPrefix(lower string) (string, bool) {
	for _, prefix := range []string{"https://", "http://", "//"} {
		if rest, ok := strings.CutPrefix(lower, prefix); ok {
			return rest, true
		}
	}
	return "", false
}

func SSHRepo(repo string) string {
	match := httpsRepo.FindStringSubmatch(repo)
	if match == nil {
		return repo
	}
	return "git@" + match[1] + ":" + strings.TrimSuffix(strings.TrimRight(match[2], "/"), ".git") + ".git"
}

func CheckBranch(name string) error {
	if !validBranch(name) {
		return fmt.Errorf("%q is not a branch name", name)
	}
	return nil
}

func validBranch(name string) bool {
	return name != "" && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, " \t\n~^:?*[\\") && !strings.Contains(name, "..")
}

type follower struct {
	apps        *apps
	head        func(ctx context.Context, f Follow) (followTarget, error)
	runDeploy   func(ctx context.Context, start protocol.DeployStart) (Result, error)
	imageThere  func(ctx context.Context, image string) error
	gitProtocol string
	alert       func(ctx context.Context, message alert.Message)
	now         func() time.Time
	looks       chan struct{}
	deploys     chan struct{}
	visits      sync.WaitGroup
	visiting    sync.Map
}

func newFollower(a *apps, b *backups, out io.Writer) *follower {
	fw := &follower{apps: a, now: time.Now, looks: make(chan struct{}, parallelLooks), deploys: make(chan struct{}, 1)}
	fw.head = fw.remoteHead
	fw.imageThere = func(ctx context.Context, image string) error {
		_, err := remoteDigest(ctx, image)
		return err
	}
	fw.runDeploy = func(ctx context.Context, start protocol.DeployStart) (Result, error) {
		return a.deployOnServer(ctx, b, start, out)
	}
	fw.alert = func(ctx context.Context, message alert.Message) {
		slog.Warn("alert", "title", message.Title, "text", message.Text)
		if config, err := LoadConfig(); err == nil {
			message.Server = config.Name
			sendAlert(ctx, config, message)
		}
	}
	return fw
}

func (fw *follower) remoteHead(ctx context.Context, f Follow) (followTarget, error) {
	if f.Tag != "" {
		return fw.newestTag(ctx, f)
	}
	out, err := fw.git(ctx, f, "ls-remote", "--", f.Repo, "refs/heads/"+f.Branch)
	if err != nil {
		return followTarget{}, err
	}
	commit, _, _ := strings.Cut(out, "\t")
	if commit == "" {
		return followTarget{}, fmt.Errorf("%s has no branch %s", f.Repo, f.Branch)
	}
	return followTarget{commit: commit}, nil
}

func (fw *follower) newestTag(ctx context.Context, f Follow) (followTarget, error) {
	out, err := fw.git(ctx, f, "ls-remote", "--tags", "--", f.Repo)
	if err != nil {
		return followTarget{}, err
	}
	tag, commit := protocol.NewestRemoteTag(f.Tag, out)
	if tag == "" {
		return followTarget{}, fmt.Errorf("%s has no tag like %s with a version number", f.Repo, f.Tag)
	}
	return followTarget{commit: commit, tag: tag}, nil
}

func (fw *follower) loop(ctx context.Context) {
	ticker := time.NewTicker(followEvery)
	defer ticker.Stop()
	defer fw.visits.Wait()
	for {
		fw.round(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (fw *follower) round(ctx context.Context) {
	for _, app := range fw.apps.names() {
		if _, busy := fw.visiting.LoadOrStore(app, true); busy {
			continue
		}
		fw.visits.Go(func() {
			defer fw.visiting.Delete(app)
			fw.visit(ctx, app)
		})
	}
}

func (fw *follower) visit(ctx context.Context, app string) {
	f, ok := fw.apps.following(app)
	if !ok || fw.apps.stoppedOnPurpose(app) {
		return
	}
	next := fw.look(ctx, f)
	if next == f {
		return
	}
	if err := fw.save(f, next); err != nil {
		slog.Error("follow", "app", app, "error", err)
	}
}

func (fw *follower) save(f, next Follow) error {
	unlock, err := fw.apps.lockApp(f.App)
	if err != nil {
		return err
	}
	defer unlock()
	return fw.apps.change(f.App, func(state *App) error {
		if f.sameTarget(state.Follow) && (state.Follow.Commit == f.Commit || state.Follow.Commit == next.Commit) {
			state.Follow = &next
		}
		return nil
	})
}

func turn(ctx context.Context, places chan struct{}, work func()) {
	select {
	case <-ctx.Done():
	case places <- struct{}{}:
		defer func() { <-places }()
		work()
	}
}

func (fw *follower) look(ctx context.Context, f Follow) Follow {
	var target followTarget
	var err error
	turn(ctx, fw.looks, func() { target, err = fw.head(ctx, f) })
	if ctx.Err() != nil {
		return f
	}
	cannotRead := fmt.Sprintf("%s: %s cannot read %s of its repo", f.App, build.Name, f.from())
	if err != nil {
		f.Unread = cmp.Or(f.Unread, fw.now().Unix())
		if fw.now().Sub(time.Unix(f.Unread, 0)) < unreadableAfter {
			return f
		}
		return fw.problem(ctx, f, cannotRead, err)
	}
	f.Unread = 0
	if f.Problem == cannotRead {
		f = fw.over(ctx, f)
	}
	if f.Tag != "" && target.commit == f.Commit && protocol.TagIsNewer(f.Tag, target.tag, f.Version) {
		f.Version = target.tag
	}
	if f.reached(target) {
		f.Waiting = Waiting{}
		if f.Problem == imageMissing(f.App) {
			f = fw.over(ctx, f)
		}
		return f
	}
	if f.Waiting.Commit == target.commit && fw.imageThere(ctx, f.Waiting.Image) != nil {
		return fw.waitedLong(ctx, f)
	}
	next := f
	var result Result
	turn(ctx, fw.deploys, func() { next, result, err = fw.bring(ctx, f, target, false) })
	if ctx.Err() != nil || errors.Is(err, errFollowStopped) {
		return f
	}
	if result.Deploy > 0 {
		RecordHistory(filepath.Dir(fw.apps.dir), build.Name, f.App, "deploy", "follow "+f.from()+" "+target.String(), err)
	}
	return next
}

func imageMissing(app string) string { return app + ": the image of its newest commit is missing" }

func (fw *follower) waitedLong(ctx context.Context, f Follow) Follow {
	if fw.now().Sub(time.Unix(f.Waiting.Since, 0)) < alertAfter {
		return f
	}
	return fw.problem(ctx, f, imageMissing(f.App), fmt.Errorf("%s waits for %s since %s. The version before it keeps running. %s", build.Name, f.Waiting.Image, alertAfter, f.Waiting.Reason))
}

func (fw *follower) problem(ctx context.Context, f Follow, title string, err error) Follow {
	if f.Problem != title {
		fw.alert(ctx, alert.Message{Event: "deploy", App: f.App, Title: title, Text: err.Error()})
		f.Problem = title
	}
	return f
}

func (fw *follower) over(ctx context.Context, f Follow) Follow {
	fw.alert(ctx, alert.Message{Event: "deploy", App: f.App, Title: "over: " + f.Problem, OK: true})
	f.Problem = ""
	return f
}

func (fw *follower) bring(ctx context.Context, f Follow, target followTarget, noBackup bool) (Follow, Result, error) {
	if err := os.MkdirAll(fw.apps.tempDir(), 0o700); err != nil {
		return f, Result{}, err
	}
	work, err := os.MkdirTemp(fw.apps.tempDir(), tempName("clone-*"))
	if err != nil {
		return f, Result{}, err
	}
	defer os.RemoveAll(work)
	source, err := fw.fetch(ctx, f, target, work)
	if errors.Is(err, errSameTree) {
		f.Commit, f.Version, f.Waiting = source.commit, target.tag, Waiting{}
		return f, Result{}, nil
	}
	start := fw.apps.newStart(f.App)
	start.SourceFile, start.Message, start.Manifest, start.Folder, start.Tag = source.archive, source.message, f.Manifest, cmp.Or(f.Path, "."), target.tag
	start.Source, start.Tree, start.NoBackup = "follow", source.tree, noBackup
	if err == nil {
		if waiting := fw.missingImage(ctx, f, start, source.commit); waiting.Image != "" {
			f.Waiting = waiting
			return f, Result{}, fmt.Errorf("%s is not there yet: wait until your CI pushed it. %s", waiting.Image, waiting.Reason)
		}
	}
	var result Result
	if err == nil {
		result, err = fw.runDeploy(withExpectedFollow(ctx, f), start)
		err = whyFailed(f.App, result, err)
	}
	if ctx.Err() != nil || errors.Is(err, errFollowStopped) {
		return f, result, err
	}
	if source.commit != "" {
		f.Commit, f.Version, f.Tree, f.Waiting = source.commit, target.tag, source.tree, Waiting{}
	}
	if err != nil {
		return fw.problem(ctx, f, fmt.Sprintf("%s: the deploy of %s from %s failed", f.App, target, f.from()), err), result, err
	}
	slog.Info("follow: deployed", "app", f.App, "from", f.from(), "target", target.String())
	if f.Problem != "" {
		f = fw.over(ctx, f)
	}
	return f, result, nil
}

type fetched struct {
	folder  string
	archive string
	message string
	commit  string
	tag     string
	tree    string
}

var errSameTree = errors.New("the commit does not change the app's folder")

func (fw *follower) fetch(ctx context.Context, f Follow, target followTarget, work string) (fetched, error) {
	clone := filepath.Join(work, "src")
	source := fetched{folder: filepath.Join(clone, f.Path), archive: filepath.Join(work, "source.tar.gz"), tag: target.tag}
	_, err := fw.git(ctx, f, "clone", "--quiet", "--depth=1", "--single-branch", "--branch="+cmp.Or(target.tag, f.Branch), "--", f.Repo, clone)
	if err != nil {
		return source, err
	}
	if source.commit, err = fw.git(ctx, f, "-C", clone, "rev-parse", "HEAD"); err != nil {
		return source, err
	}
	if f.Path != "" {
		source.tree, err = fw.git(ctx, f, "-C", clone, "rev-parse", "HEAD:"+f.Path+"/")
	}
	if err != nil {
		return source, err
	}
	if source.tree != "" && source.tree == f.Tree {
		return source, errSameTree
	}
	if source.message, err = fw.git(ctx, f, "-C", clone, "log", "-1", "--format=%s"); err != nil {
		return source, err
	}
	_, err = fw.git(ctx, f, "-C", source.folder, "archive", "--format=tar.gz", "--output="+source.archive, "HEAD")
	return source, err
}

func (fw *follower) missingImage(ctx context.Context, f Follow, start protocol.DeployStart, commit string) Waiting {
	for _, image := range fw.apps.commitImages(ctx, start, commit) {
		err := fw.imageThere(ctx, image)
		if err == nil {
			continue
		}
		since := f.Waiting.Since
		if since == 0 {
			since = fw.now().Unix()
		}
		return Waiting{Commit: commit, Image: image, Reason: err.Error(), Since: since}
	}
	return Waiting{}
}

func (a *apps) commitImages(ctx context.Context, start protocol.DeployStart, commit string) []string {
	from, name, err := openSource(start, filepath.Join(filepath.Dir(start.SourceFile), "app"), commit)
	if err != nil {
		return nil
	}
	kind := from.manifest.Kind()
	if kind == protocol.BuildImage && from.manifest.ImageRef() != from.manifest.ImageOf("", "") {
		return []string{from.manifest.ImageOf(commit, start.Tag)}
	}
	if kind != protocol.BuildCompose || checkBuildFile(from.src, from.manifest.From.Value) != nil {
		return nil
	}
	from.file = filepath.Join(from.src, from.manifest.From.Value)
	from.folder = filepath.Dir(from.file)
	_, filled, err := a.readComposeConfig(ctx, from)
	if err != nil {
		slog.Info("follow: the deploy will say why", "app", start.App, "file", name, "error", err)
		return nil
	}
	images := []string{}
	services, _ := filled["services"].(map[string]any)
	for _, name := range sortedKeys(services) {
		service, _ := services[name].(map[string]any)
		image, _ := service["image"].(string)
		if service["build"] != nil {
			continue
		}
		if strings.Contains(image, commit) || start.Tag != "" && strings.Contains(image, start.Tag) {
			images = append(images, image)
		}
	}
	return slices.Compact(images)
}

func DeployFollowedOnServer(ctx context.Context, dir, app string, noBackup bool, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	f, ok := a.following(app)
	if !ok {
		return Result{}, fmt.Errorf("%s follows no branch and no tag", app)
	}
	fw := newFollower(a, newBackups(a), out)
	target, err := fw.head(ctx, f)
	if err != nil {
		return Result{}, err
	}
	if f.Tag != "" && protocol.TagIsNewer(f.Tag, f.Version, target.tag) {
		return Result{}, fmt.Errorf("the newest tag of the repo is %s, older than %s, which was deployed last: go back with `%s`", target.tag, f.Version, appCommand(app, "app", "rollback"))
	}
	f.Tree = ""
	next, result, err := fw.bring(ctx, f, target, noBackup)
	if errors.Is(err, errFollowStopped) {
		return result, err
	}
	return result, errors.Join(err, fw.save(f, next))
}

func whyFailed(app string, result Result, err error) error {
	if err == nil || result.Deploy == 0 {
		return err
	}
	return fmt.Errorf("%w. Why: `%s`", err, appCommand(app, "app", "history", fmt.Sprintf("v%d", result.Deploy)))
}

func (fw *follower) git(ctx context.Context, f Follow, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ssh := "ssh -i " + shellQuote(fw.apps.deployKey(f.App)) +
		" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=accept-new" +
		" -o UserKnownHostsFile=" + shellQuote(fw.apps.knownHosts(f.App))
	command := exec.CommandContext(ctx, "git", args...)
	command.Env = append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL="+cmp.Or(fw.gitProtocol, "ssh"))
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("git is not installed on the server: apt-get install git")
	}
	if err != nil {
		return "", fmt.Errorf("git: %s", strings.Join(strings.Fields(cmp.Or(stderr.String(), err.Error())), " "))
	}
	return strings.TrimSpace(string(out)), nil
}

func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func short(commit string) string { return commit[:min(len(commit), 7)] }
