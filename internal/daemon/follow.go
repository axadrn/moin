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
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const followEvery = time.Minute

type Follow struct {
	App       string `json:"-"`
	Repo      string `json:"repo,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Image     string `json:"image,omitempty"`
	Commit    string `json:"commit,omitempty"`
	ImageID   string `json:"image_id,omitempty"`
	Problem   string `json:"problem,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
}

func (f Follow) from() string { return cmp.Or(f.Image, f.Branch) }

func (f Follow) what() string {
	if f.Image != "" {
		return "the image " + f.Image
	}
	return "the branch " + f.Branch
}

func (f Follow) tried() string { return cmp.Or(f.ImageID, f.Commit) }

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

func FollowingHere(dir, app string) (Follow, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Follow{}, err
	}
	f, _ := a.following(app)
	f.App = app
	return f, nil
}

func FollowHere(dir, app, repo, branch string) (Follow, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Follow{}, err
	}
	if !ValidRepo(repo) {
		return Follow{}, ErrRepoWithSecret
	}
	if !validBranch(branch) {
		return Follow{}, fmt.Errorf("%q is not a branch name", branch)
	}
	defer a.lock(app)()
	key := a.deployKey(app)
	if _, err := os.Stat(key); err != nil {
		comment := build.Name + " " + app
		if config, err := LoadConfig(); err == nil && config.Name != "" {
			comment += " on " + config.Name
		}
		output, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", comment, "-f", key).CombinedOutput()
		if err != nil {
			return Follow{}, fmt.Errorf("make the deploy key: %s", strings.TrimSpace(string(output)))
		}
		_ = os.Remove(key + ".pub")
	}
	public, err := exec.Command("ssh-keygen", "-y", "-f", key).Output()
	if err != nil {
		return Follow{}, fmt.Errorf("read the deploy key: %w", err)
	}
	var f Follow
	err = a.change(app, func(state *App) error {
		if old := state.Follow; old == nil || old.Image != "" || old.Repo != repo || old.Branch != branch {
			state.Follow = &Follow{Repo: repo, Branch: branch}
		}
		f = *state.Follow
		return nil
	})
	if err != nil {
		return Follow{}, err
	}
	f.App = app
	f.PublicKey = strings.TrimSpace(string(public))
	return f, nil
}

func FollowImageHere(dir, app, image string) (Follow, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Follow{}, err
	}
	if !validImage(image) {
		return Follow{}, fmt.Errorf("%q is not an image", image)
	}
	defer a.lock(app)()
	var f Follow
	err := a.change(app, func(state *App) error {
		if old := state.Follow; old == nil || old.Image != image {
			state.Follow = &Follow{Image: image}
		}
		f = *state.Follow
		return nil
	})
	if err != nil {
		return Follow{}, err
	}
	f.App = app
	return f, a.removeDeployKey(app)
}

func CheckFollowHere(ctx context.Context, dir, app string) (string, error) {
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

func UnfollowHere(dir, app string) (Follow, error) {
	if err := protocol.CheckName(app); err != nil {
		return Follow{}, err
	}
	a := newApps(dir)
	defer a.lock(app)()
	f, ok := a.following(app)
	if !ok {
		return Follow{}, fmt.Errorf("%s follows nothing", app)
	}
	return f, a.stopFollowing(app)
}

func (a *apps) stopFollowing(app string) error {
	if _, ok := a.following(app); ok {
		err := a.change(app, func(state *App) error {
			state.Follow = nil
			return nil
		})
		if err != nil {
			return err
		}
	}
	return a.removeDeployKey(app)
}

var ErrRepoWithSecret = errors.New("A repo address takes no password or token: the server pulls with its own deploy key. Use https://host/owner/repo.")

var (
	repoUser  = `[A-Za-z0-9_][A-Za-z0-9._-]*`
	repoHost  = `([A-Za-z0-9][A-Za-z0-9.-]*|\[[0-9A-Fa-f:.]+\])`
	repoPath  = `([A-Za-z0-9._~][A-Za-z0-9._~/-]*)`
	httpsRepo = regexp.MustCompile(`^https?://` + repoHost + `(?::[0-9]+)?/` + repoPath + `$`)
	repoForms = []*regexp.Regexp{
		httpsRepo,
		regexp.MustCompile(`^ssh://(?:` + repoUser + `@)?` + repoHost + `(?::[0-9]+)?/` + repoPath + `$`),
		regexp.MustCompile(`^` + repoUser + `@` + repoHost + `:` + repoPath + `$`),
	}
)

func ValidRepo(repo string) bool {
	return slices.ContainsFunc(repoForms, func(form *regexp.Regexp) bool { return form.MatchString(repo) })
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

type follower struct {
	apps   *apps
	head   func(ctx context.Context, f Follow) (string, error)
	deploy func(ctx context.Context, f Follow) (string, error)
	alert  func(ctx context.Context, message alert.Message)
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
	fw.deploy = func(ctx context.Context, f Follow) (string, error) {
		if f.Image != "" {
			return fw.deployImage(ctx, a, b, f)
		}
		return fw.deployBranch(ctx, a, b, f)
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
		if !ok {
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
}

func (fw *follower) save(f, next Follow) error {
	defer fw.apps.lock(f.App)()
	return fw.apps.change(f.App, func(state *App) error {
		if now := state.Follow; now != nil && now.Repo == f.Repo && now.Branch == f.Branch && now.Image == f.Image {
			state.Follow = &next
		}
		return nil
	})
}

func (fw *follower) look(ctx context.Context, f Follow) Follow {
	cannotRead := fmt.Sprintf("%s: %s cannot read %s", f.App, build.Name, f.what())
	head, err := fw.head(ctx, f)
	if err != nil {
		return fw.problem(ctx, f, cannotRead, err)
	}
	if f.Problem == cannotRead {
		f = fw.over(ctx, f)
	}
	if head == f.tried() {
		return f
	}
	tried, err := fw.deploy(ctx, f)
	switch {
	case tried == "":
	case f.Image != "":
		f.ImageID = tried
	default:
		f.Commit = tried
	}
	if err != nil {
		return fw.problem(ctx, f, fmt.Sprintf("%s: the deploy of %s from %s failed", f.App, short(cmp.Or(tried, head)), f.from()), err)
	}
	slog.Info("follow: deployed", "app", f.App, "from", f.from(), "tried", short(tried))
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

func (fw *follower) deployBranch(ctx context.Context, a *apps, b *backups, f Follow) (string, error) {
	if err := os.MkdirAll(a.tempDir(), 0o700); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(a.tempDir(), tempName("clone-*"))
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	clone := filepath.Join(work, "src")
	if _, err := fw.git(ctx, f, "clone", "--quiet", "--depth=1", "--single-branch", "--branch="+f.Branch, "--", f.Repo, clone); err != nil {
		return "", err
	}
	commit, err := fw.git(ctx, f, "-C", clone, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	message, err := fw.git(ctx, f, "-C", clone, "log", "-1", "--format=%s")
	if err != nil {
		return commit, err
	}
	source := filepath.Join(work, "source.tar.gz")
	if _, err := fw.git(ctx, f, "-C", clone, "archive", "--format=tar.gz", "--output="+source, "HEAD"); err != nil {
		return commit, err
	}
	start := a.newStart(f.App)
	start.SourceFile, start.Message = source, message
	start.Source = "follow"
	result, err := a.deployHere(ctx, b, start, io.Discard)
	return commit, whyFailed(f.App, result, err)
}

func (fw *follower) deployImage(ctx context.Context, a *apps, b *backups, f Follow) (string, error) {
	id, err := imageID(ctx, f.Image)
	if err != nil {
		return "", err
	}
	start := a.newStart(f.App)
	start.Source, start.ImageName = "follow", f.Image
	if start.Image, err = a.pinImage(ctx, f.App, f.Image); err != nil {
		return "", err
	}
	result, err := a.deployHere(ctx, b, start, io.Discard)
	return id, whyFailed(f.App, result, err)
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
	command.Env = append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=ssh")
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
	if strings.HasPrefix(tried, "sha256:") {
		return shortID(tried)
	}
	return tried[:min(len(tried), 7)]
}
