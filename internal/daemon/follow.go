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
)

// `moin follow set` makes the server deploy each new commit of a branch. The
// daemon asks the repo every minute, with `git ls-remote` and a read-only
// deploy key made on the server. A new commit is cloned and deployed the
// way a deploy from your laptop is. Each commit is tried once; a deploy
// that fails alerts. CI needs no key to the server: whoever can push to
// the branch deploys.
//
// `moin follow set --image` follows a tag in a registry instead, like
// ghcr.io/ada/my-app:main. Every minute the daemon asks the registry for the
// digest of the tag, and pulls only when it changed. A new image under the tag
// runs with the compose file of the release that runs. Whoever can push
// to the tag deploys.
//
// What an app follows lives in its own folder, apps/<app>:
//
//	app.json      under follow: the repo and the branch, or the image,
//	              and the newest commit or image tried
//	deploy.key    the deploy key of a branch. Its public half is not
//	              kept: ssh-keygen -y reads it from the key
//	known_hosts   the repo's host key, kept on first contact

const followEvery = time.Minute

// Follow is an app that deploys a branch of a repo, or an image.
type Follow struct {
	// App is the app that follows. It is the folder app.json is in, so
	// it is not written.
	App    string `json:"-"`
	Repo   string `json:"repo,omitempty"`
	Branch string `json:"branch,omitempty"`
	// Image is the image the app follows, like ghcr.io/ada/my-app:main.
	Image string `json:"image,omitempty"`
	// Commit is the newest commit moin tried, deployed or failed.
	Commit string `json:"commit,omitempty"`
	// ImageID is the newest image moin tried, as Docker's ID of it.
	ImageID string `json:"image_id,omitempty"`
	// Problem is the title of what went wrong last, alerted once. Empty
	// while all is well.
	Problem string `json:"problem,omitempty"`
	// PublicKey is the deploy key to add to the repo, for the CLI. It is
	// read from deploy.key, never kept.
	PublicKey string `json:"public_key,omitempty"`
}

// from is what the app follows: its branch, or its image.
func (f Follow) from() string { return cmp.Or(f.Image, f.Branch) }

// what is from with its kind, like "the branch main".
func (f Follow) what() string {
	if f.Image != "" {
		return "the image " + f.Image
	}
	return "the branch " + f.Branch
}

// tried is the newest commit or image moin tried.
func (f Follow) tried() string { return cmp.Or(f.ImageID, f.Commit) }

func (a *apps) deployKey(app string) string  { return filepath.Join(a.appDir(app), "deploy.key") }
func (a *apps) knownHosts(app string) string { return filepath.Join(a.appDir(app), "known_hosts") }

// following is what app follows, from its app.json. ok is false when it
// follows nothing.
func (a *apps) following(app string) (f Follow, ok bool) {
	state, err := a.load(app)
	if err != nil || state.Follow == nil {
		return Follow{}, false
	}
	f = *state.Follow
	f.App = app
	return f, true
}

// removeDeployKey removes the deploy key of app and the host key ssh
// kept with it.
func (a *apps) removeDeployKey(app string) error {
	for _, name := range []string{a.deployKey(app), a.knownHosts(app)} {
		if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// FollowingHere is what app follows: its repo and branch, or its image,
// and the last problem. An app that follows nothing has neither.
func FollowingHere(dir, app string) (Follow, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Follow{}, err
	}
	f, _ := a.following(app)
	f.App = app
	return f, nil
}

// FollowHere makes app follow branch of repo. It makes the deploy key
// the first time and returns its public half.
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
		// ssh-keygen writes the public half next to it too. It is not
		// kept: ssh-keygen -y reads it from the key.
		_ = os.Remove(key + ".pub")
	}
	// The key is read before the follow is saved: a key it cannot read
	// follows nothing.
	public, err := exec.Command("ssh-keygen", "-y", "-f", key).Output()
	if err != nil {
		return Follow{}, fmt.Errorf("read the deploy key: %w", err)
	}
	var f Follow
	err = a.change(app, func(state *App) error {
		// The same branch again keeps the commit it tried.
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

// FollowImageHere makes app follow image. The deploy key of a branch it
// followed goes.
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
		// The same image again keeps the image it tried.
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

// CheckFollowHere reads the branch once, with the deploy key, and says
// its newest commit. For an image it pulls it, if it changed, and says its ID.
func CheckFollowHere(ctx context.Context, dir, app string) (string, error) {
	if err := checkAppName(app); err != nil {
		return "", err
	}
	a := newApps(dir)
	f, ok := a.following(app)
	if !ok {
		return "", fmt.Errorf("%s follows nothing", app)
	}
	return newFollower(a).head(ctx, f)
}

// UnfollowHere stops app from following, and removes its deploy key.
func UnfollowHere(dir, app string) (Follow, error) {
	if err := checkAppName(app); err != nil {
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

// stopFollowing removes what app follows from its app.json, and its
// deploy key. The caller holds the app's lock.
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

// ErrRepoWithSecret is a repo address that is none of the forms of
// ValidRepo. It never says the address: it may hold a password.
var ErrRepoWithSecret = errors.New("A repo address takes no password or token: the server pulls with its own deploy key. Use https://host/owner/repo.")

// The forms of a repo address without a password or a token in it:
// https://host/owner/repo, ssh://user@host:port/owner/repo and
// user@host:owner/repo. A user is a plain name, a host a name or an IPv6
// address in brackets. Nothing in them starts with a dash.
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

// ValidRepo reports whether repo is an address of one of the forms
// above. Any other may hold a password or a token, and is refused.
func ValidRepo(repo string) bool {
	return slices.ContainsFunc(repoForms, func(form *regexp.Regexp) bool { return form.MatchString(repo) })
}

// SSHRepo is the SSH address of a valid HTTPS one, like
// git@github.com:you/shop.git for https://github.com/you/shop: a deploy
// key only works over SSH. Any other address stays.
func SSHRepo(repo string) string {
	match := httpsRepo.FindStringSubmatch(repo)
	if match == nil {
		return repo
	}
	return "git@" + match[1] + ":" + strings.TrimSuffix(strings.TrimRight(match[2], "/"), ".git") + ".git"
}

// validBranch is a branch name git takes and no option.
func validBranch(name string) bool {
	return name != "" && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, " \t\n~^:?*[\\") && !strings.Contains(name, "..")
}

// follower looks at the branches and the images. head says the newest
// commit or image, deploy deploys it and says which one it took, alert
// says what went wrong; tests give their own.
type follower struct {
	apps   *apps
	head   func(ctx context.Context, f Follow) (string, error)
	deploy func(ctx context.Context, f Follow) (string, error)
	alert  func(ctx context.Context, message alert.Message)
}

func newFollower(a *apps) *follower {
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

// loop looks at every branch and image now and every followEvery, until ctx ends.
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

// round looks at each app that follows, one after the other.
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

// save writes next, what the look at f found, into the app's app.json,
// under the app's lock. Only when nobody changed the follow meanwhile,
// or stopped it: a look takes a while, a deploy even longer.
func (fw *follower) save(f, next Follow) error {
	defer fw.apps.lock(f.App)()
	return fw.apps.change(f.App, func(state *App) error {
		if now := state.Follow; now != nil && now.Repo == f.Repo && now.Branch == f.Branch && now.Image == f.Image {
			state.Follow = &next
		}
		return nil
	})
}

// look reads the branch or pulls the image once, and deploys a commit or
// an image it did not try yet.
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
	// A deploy that got no commit did not start, like a clone in a
	// network blip: the next look tries again.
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

// problem alerts title once: a problem that lasts says nothing new.
func (fw *follower) problem(ctx context.Context, f Follow, title string, err error) Follow {
	if f.Problem != title {
		fw.alert(ctx, alert.Message{Event: "deploy", App: f.App, Title: title, Text: err.Error()})
		f.Problem = title
	}
	return f
}

// over alerts that the last problem is over.
func (fw *follower) over(ctx context.Context, f Follow) Follow {
	fw.alert(ctx, alert.Message{Event: "deploy", App: f.App, Title: "over: " + f.Problem, OK: true})
	f.Problem = ""
	return f
}

// deployBranch clones the branch and deploys it, as a deploy from your
// laptop does. It returns the commit it built.
func (fw *follower) deployBranch(ctx context.Context, a *apps, f Follow) (string, error) {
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
	source := filepath.Join(work, "source.tar.gz")
	if _, err := fw.git(ctx, f, "-C", clone, "archive", "--format=tar.gz", "--output="+source, "HEAD"); err != nil {
		return commit, err
	}
	start := a.newStart(f.App)
	start.SourceFile = source
	start.Source = "follow"
	result, err := a.deployHere(ctx, start, io.Discard)
	return commit, whyFailed(f.App, result, err)
}

// deployImage deploys the image head just pulled: the release that runs,
// with this image as its main service. It returns the image's ID.
func (fw *follower) deployImage(ctx context.Context, a *apps, f Follow) (string, error) {
	id, err := imageID(ctx, f.Image)
	if err != nil {
		return "", err
	}
	start := a.newStart(f.App)
	start.Source, start.ImageName = "follow", f.Image
	if start.Image, err = a.pinImage(ctx, f.App, f.Image); err != nil {
		return "", err
	}
	result, err := a.deployHere(ctx, start, io.Discard)
	return id, whyFailed(f.App, result, err)
}

// whyFailed is the error of a deploy the server made on its own, with
// the command that shows its log: nobody watched it.
func whyFailed(app string, result Result, err error) error {
	if err == nil || result.Release == 0 {
		return err
	}
	return fmt.Errorf("%w. Why: `%s`", err, appCommand(app, "deploys", fmt.Sprintf("v%d", result.Release)))
}

// git runs git with the app's deploy key and nothing to ask, and returns
// what it printed.
func (fw *follower) git(ctx context.Context, f Follow, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ssh := "ssh -i " + shellQuote(fw.apps.deployKey(f.App)) +
		" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=accept-new" +
		" -o UserKnownHostsFile=" + shellQuote(fw.apps.knownHosts(f.App))
	command := exec.CommandContext(ctx, "git", args...)
	// Only ssh: a repo URL like ext:: or file:// would run commands or
	// read files on the server.
	command.Env = append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=ssh")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("git is not installed on the server: apt-get install git")
	}
	if err != nil {
		// git says why in a few lines, like "Permission denied
		// (publickey)" and then what to check: all of them, on one.
		return "", fmt.Errorf("git: %s", strings.Join(strings.Fields(cmp.Or(stderr.String(), err.Error())), " "))
	}
	return strings.TrimSpace(string(out)), nil
}

// shellQuote quotes a word for the shell git runs ssh in.
func shellQuote(word string) string {
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

// short is the first 7 characters of a commit, or the first 12 of an
// image's ID.
func short(tried string) string {
	if strings.HasPrefix(tried, "sha256:") {
		return shortID(tried)
	}
	return tried[:min(len(tried), 7)]
}
