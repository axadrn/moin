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
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const followEvery = time.Minute

type Follow struct {
	App       string `json:"-"`
	Repo      string `json:"repo,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Path      string `json:"path,omitempty"`
	Image     string `json:"image,omitempty"`
	Commit    string `json:"commit,omitempty"`
	Tree      string `json:"tree,omitempty"`
	ImageID   string `json:"image_id,omitempty"`
	Problem   string `json:"problem,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
	KeyKept   bool   `json:"key_kept,omitempty"`
}

func (f Follow) from() string { return cmp.Or(f.Image, f.Branch) }

func (f Follow) what() string {
	if f.Image != "" {
		return "the image " + f.Image
	}
	return "the branch " + f.Branch
}

func (f Follow) tried() string { return cmp.Or(f.ImageID, f.Commit) }

func (f Follow) sameTarget(other *Follow) bool {
	return other != nil && other.Repo == f.Repo && other.Branch == f.Branch && other.Path == f.Path && other.Image == f.Image
}

var errFollowStopped = errors.New("follow is no longer active")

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

func FollowOnServer(dir, app, repo, branch, subdir string) (Follow, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Follow{}, err
	}
	if err := CheckRepo(repo); err != nil {
		return Follow{}, err
	}
	if !validBranch(branch) {
		return Follow{}, fmt.Errorf("%q is not a branch name", branch)
	}
	keepPath := subdir == ""
	cleaned, err := CleanFollowPath(subdir)
	if err != nil {
		return Follow{}, err
	}
	unlock, err := a.lockApp(app)
	if err != nil {
		return Follow{}, err
	}
	defer unlock()
	publicKey, err := a.ensureDeployKey(app)
	if err != nil {
		return Follow{}, err
	}
	var f Follow
	err = a.change(app, func(state *App) error {
		nextPath := cleaned
		if keepPath && state.Follow != nil && state.Follow.Image == "" && state.Follow.Repo == repo {
			nextPath = state.Follow.Path
		}
		if old := state.Follow; old == nil || old.Image != "" || old.Repo != repo || old.Branch != branch || old.Path != nextPath {
			state.Follow = &Follow{Repo: repo, Branch: branch, Path: nextPath}
		}
		f = *state.Follow
		return nil
	})
	if err != nil {
		return Follow{}, err
	}
	f.App = app
	f.PublicKey = publicKey
	return f, nil
}

func FollowImageOnServer(dir, app, image string) (Follow, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Follow{}, err
	}
	if !validImage(image) {
		return Follow{}, fmt.Errorf("%q is not an image", image)
	}
	unlock, err := a.lockApp(app)
	if err != nil {
		return Follow{}, err
	}
	defer unlock()
	var f Follow
	removeKey := true
	err = a.change(app, func(state *App) error {
		if old := state.Follow; old == nil || old.Image != image {
			state.Follow = &Follow{Image: image}
		}
		f = *state.Follow
		removeKey = state.Preview == nil
		return nil
	})
	if err != nil {
		return Follow{}, err
	}
	f.App = app
	if !removeKey {
		return f, nil
	}
	return f, a.removeDeployKey(app)
}

func CheckFollowOnServer(ctx context.Context, dir, app string) (string, error) {
	if err := protocol.CheckName(app); err != nil {
		return "", err
	}
	a := newApps(dir)
	f, ok := a.following(app)
	if !ok {
		return "", fmt.Errorf("%s follows nothing", app)
	}
	return newFollower(a, newBackups(a)).head(ctx, f)
}

func UnfollowOnServer(dir, app string) (Follow, error) {
	if err := protocol.CheckName(app); err != nil {
		return Follow{}, err
	}
	a := newApps(dir)
	unlock, err := a.lockApp(app)
	if err != nil {
		return Follow{}, err
	}
	defer unlock()
	f, ok := a.following(app)
	if !ok {
		return Follow{}, fmt.Errorf("%s follows nothing", app)
	}
	keyKept, err := a.stopFollowing(app)
	if err != nil {
		return Follow{}, err
	}
	f.KeyKept = keyKept
	return f, nil
}

func (a *apps) stopFollowing(app string) (bool, error) {
	keyKept := false
	err := a.change(app, func(state *App) error {
		state.Follow = nil
		keyKept = state.Preview != nil
		return nil
	})
	if err != nil {
		return false, err
	}
	if keyKept {
		return true, nil
	}
	return false, a.removeDeployKey(app)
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

func validBranch(name string) bool {
	return name != "" && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, " \t\n~^:?*[\\") && !strings.Contains(name, "..")
}

func CleanFollowPath(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "-") || strings.Contains(raw, "..") || strings.ContainsAny(raw, "\\:") {
		return "", fmt.Errorf("%q is not a repo subfolder path", raw)
	}
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("%q is not a repo subfolder path", raw)
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		return "", nil
	}
	if strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "-") || strings.HasPrefix(cleaned, "..") {
		return "", fmt.Errorf("%q is not a repo subfolder path", raw)
	}
	return cleaned, nil
}

type followDeploy struct {
	tried   string
	tree    string
	skipped bool
}

type follower struct {
	apps             *apps
	head             func(ctx context.Context, f Follow) (string, error)
	deploy           func(ctx context.Context, f Follow) (followDeploy, error)
	runDeploy        func(ctx context.Context, start protocol.DeployStart) (Result, error)
	heads            func(ctx context.Context, p Preview) (map[string]string, error)
	deployPreview    func(ctx context.Context, p Preview, branch, previewApp, host string) (string, error)
	runPreviewDeploy func(ctx context.Context, start protocol.DeployStart) (Result, error)
	removePreview    func(ctx context.Context, parentApp, previewApp string) error
	gitProtocol      string
	alert            func(ctx context.Context, message alert.Message)
}

func newFollower(a *apps, b *backups) *follower {
	fw := &follower{apps: a}
	fw.head = func(ctx context.Context, f Follow) (string, error) {
		if f.Image != "" {
			return pullImage(ctx, f.Image)
		}
		out, err := fw.git(ctx, f, "ls-remote", "--", f.Repo, "refs/heads/"+f.Branch)
		if err != nil {
			return "", err
		}
		commit, _, _ := strings.Cut(out, "\t")
		if commit == "" {
			return "", fmt.Errorf("%s has no branch %s", f.Repo, f.Branch)
		}
		return commit, nil
	}
	fw.runDeploy = func(ctx context.Context, start protocol.DeployStart) (Result, error) {
		return a.deployOnServer(ctx, b, start, io.Discard)
	}
	fw.heads = func(ctx context.Context, p Preview) (map[string]string, error) {
		return fw.lsRemoteHeads(ctx, p.App, p.Repo)
	}
	fw.runPreviewDeploy = func(ctx context.Context, start protocol.DeployStart) (Result, error) {
		return a.deployOnServer(ctx, nil, start, io.Discard)
	}
	fw.deployPreview = fw.deployPreviewBranch
	fw.removePreview = a.removePreview
	fw.deploy = func(ctx context.Context, f Follow) (followDeploy, error) {
		if f.Image != "" {
			return fw.deployImage(ctx, a, f)
		}
		return fw.deployBranch(ctx, a, f)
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

func (fw *follower) loop(ctx context.Context) {
	ticker := time.NewTicker(followEvery)
	defer ticker.Stop()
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
		f, ok := fw.apps.following(app)
		if !ok || fw.apps.stoppedOnPurpose(app) {
			continue
		}
		next := fw.look(ctx, f)
		if next == f {
			continue
		}
		if err := fw.save(f, next); err != nil {
			slog.Error("follow", "app", f.App, "error", err)
		}
	}
	fw.roundPreviews(ctx)
}

func (fw *follower) save(f, next Follow) error {
	unlock, err := fw.apps.lockApp(f.App)
	if err != nil {
		return err
	}
	defer unlock()
	return fw.apps.change(f.App, func(state *App) error {
		if f.sameTarget(state.Follow) {
			state.Follow = &next
		}
		return nil
	})
}

func (fw *follower) look(ctx context.Context, f Follow) Follow {
	cannotRead := fmt.Sprintf("%s: %s cannot read %s", f.App, build.Name, f.what())
	head, err := fw.head(ctx, f)
	if err != nil {
		if ctx.Err() != nil {
			return f
		}
		return fw.problem(ctx, f, cannotRead, err)
	}
	if f.Problem == cannotRead {
		f = fw.over(ctx, f)
	}
	if head == f.tried() {
		return f
	}
	deployed, err := fw.deploy(ctx, f)
	if ctx.Err() != nil || errors.Is(err, errFollowStopped) {
		return f
	}
	switch {
	case deployed.tried == "":
	case f.Image != "":
		f.ImageID = deployed.tried
	default:
		f.Commit = deployed.tried
	}
	if deployed.tree != "" {
		f.Tree = deployed.tree
	}
	if !deployed.skipped && fw.apps != nil {
		RecordHistory(filepath.Dir(fw.apps.dir), build.Name, f.App, "deploy", "follow "+f.from()+" "+short(cmp.Or(deployed.tried, head)), err)
	}
	if err != nil {
		return fw.problem(ctx, f, fmt.Sprintf("%s: the deploy of %s from %s failed", f.App, short(cmp.Or(deployed.tried, head)), f.from()), err)
	}
	if deployed.skipped {
		return f
	}
	slog.Info("follow: deployed", "app", f.App, "from", f.from(), "tried", short(deployed.tried))
	if f.Problem != "" {
		f = fw.over(ctx, f)
	}
	return f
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

func (fw *follower) deployBranch(ctx context.Context, a *apps, f Follow) (followDeploy, error) {
	if err := os.MkdirAll(a.tempDir(), 0o700); err != nil {
		return followDeploy{}, err
	}
	work, err := os.MkdirTemp(a.tempDir(), tempName("clone-*"))
	if err != nil {
		return followDeploy{}, err
	}
	defer os.RemoveAll(work)
	source, message, deployed, err := fw.prepareBranchArchive(ctx, f, work)
	if err != nil || deployed.skipped {
		return deployed, err
	}
	start := a.newStart(f.App)
	start.SourceFile, start.Message = source, message
	start.Source = "follow"
	if f.Path != "" {
		start.Folder, start.Commit = f.Path, deployed.tried
	}
	result, err := fw.runDeploy(withExpectedFollow(ctx, f), start)
	return deployed, whyFailed(f.App, result, err)
}

func (fw *follower) prepareBranchArchive(ctx context.Context, f Follow, work string) (source, message string, deployed followDeploy, err error) {
	clone := filepath.Join(work, "src")
	if _, err = fw.git(ctx, f, "clone", "--quiet", "--depth=1", "--single-branch", "--branch="+f.Branch, "--", f.Repo, clone); err != nil {
		return "", "", followDeploy{}, err
	}
	commit, err := fw.git(ctx, f, "-C", clone, "rev-parse", "HEAD")
	if err != nil {
		return "", "", followDeploy{}, err
	}
	deployed.tried = commit
	target := "HEAD"
	if f.Path != "" {
		deployed.tree, err = fw.git(ctx, f, "-C", clone, "rev-parse", "HEAD:"+f.Path+"/")
		if err != nil {
			return "", "", followDeploy{tried: commit}, err
		}
		if f.Tree != "" && deployed.tree == f.Tree {
			deployed.skipped = true
			return "", "", deployed, nil
		}
		target = "HEAD:" + f.Path
	}
	message, err = fw.git(ctx, f, "-C", clone, "log", "-1", "--format=%s")
	if err != nil {
		return "", "", followDeploy{tried: commit}, err
	}
	source = filepath.Join(work, "source.tar.gz")
	if _, err = fw.git(ctx, f, "-C", clone, "archive", "--format=tar.gz", "--output="+source, target); err != nil {
		return "", "", followDeploy{tried: commit}, err
	}
	return source, message, deployed, nil
}

func (fw *follower) deployImage(ctx context.Context, a *apps, f Follow) (followDeploy, error) {
	id, err := imageID(ctx, f.Image)
	if err != nil {
		return followDeploy{}, err
	}
	start := a.newStart(f.App)
	start.Source, start.ImageName = "follow", f.Image
	if start.Image, err = a.pinImage(ctx, f.App, f.Image); err != nil {
		return followDeploy{}, err
	}
	result, err := fw.runDeploy(withExpectedFollow(ctx, f), start)
	return followDeploy{tried: id}, whyFailed(f.App, result, err)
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

func short(tried string) string {
	if id, ok := strings.CutPrefix(tried, "sha256:"); ok {
		return id[:min(len(id), 12)]
	}
	return tried[:min(len(tried), 7)]
}
