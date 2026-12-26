package daemon

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/alert"
)

type fakeFollower struct {
	head     string
	readFail error
	fail     error
	deployed []string
	alerts   []alert.Message
}

func (fake *fakeFollower) follower() *follower {
	return &follower{
		head: func(context.Context, Follow) (string, error) { return fake.head, fake.readFail },
		deploy: func(_ context.Context, f Follow) (followDeploy, error) {
			fake.deployed = append(fake.deployed, fake.head)
			return followDeploy{tried: fake.head}, fake.fail
		},
		alert: func(_ context.Context, message alert.Message) { fake.alerts = append(fake.alerts, message) },
	}
}

func TestFollowReadsOnlyOverSSH(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	repo := t.TempDir()
	command := exec.Command("git", "init", "-q", "-b", "main", repo)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s", out)
	}
	a := newApps(t.TempDir())
	fw := newFollower(a, newBackups(a))
	_, err := fw.head(t.Context(), Follow{App: "shop", Repo: "file://" + repo, Branch: "main"})
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("a file:// repo: %v", err)
	}
}

func TestFollowRoundSavesUnderTheLock(t *testing.T) {
	a := newApps(t.TempDir())
	branch := &Follow{Repo: "git@example.com:ada/shop.git", Branch: "main"}
	if err := writeState(a.appFile("shop"), App{Current: 1, Follow: branch}); err != nil {
		t.Fatal(err)
	}
	change := func(edit func(*App)) {
		unlock, err := a.lockApp("shop")
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		if err := a.change("shop", func(state *App) error { edit(state); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	fake := &fakeFollower{head: "aaa1111"}
	fw := fake.follower()
	fw.apps = a
	fw.deploy = func(context.Context, Follow) (followDeploy, error) {
		change(func(state *App) { state.Current = 2 })
		return followDeploy{tried: fake.head}, nil
	}
	fw.round(t.Context())
	state, _ := a.load("shop")
	if state.Current != 2 || state.Follow == nil || state.Follow.Commit != "aaa1111" || state.Follow.Branch != "main" {
		t.Fatalf("after the round: %+v %+v", state, state.Follow)
	}

	fake.head = "bbb2222"
	fw.deploy = func(context.Context, Follow) (followDeploy, error) {
		change(func(state *App) { state.Follow = &Follow{Image: "ghcr.io/ada/shop:main"} })
		return followDeploy{tried: fake.head}, nil
	}
	fw.round(t.Context())
	state, _ = a.load("shop")
	if state.Follow == nil || *state.Follow != (Follow{Image: "ghcr.io/ada/shop:main"}) {
		t.Fatalf("the round overwrote the new follow: %+v", state.Follow)
	}
}

func TestValidBranch(t *testing.T) {
	for name, want := range map[string]bool{"main": true, "release/v2": true, "": false, "--upload-pack=x": false, "a..b": false, "a b": false} {
		if validBranch(name) != want {
			t.Errorf("validBranch(%q) = %v", name, !want)
		}
	}
}

func TestFollowRefusesARepoWithASecret(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"https://ada:s3cret@github.com/you/shop.git", "git:s3cret@github.com:you/shop.git"} {
		if _, err := FollowOnServer(dir, "shop", repo, "main", ""); !errors.Is(err, ErrRepoWithSecret) {
			t.Errorf("%q: %v, want ErrRepoWithSecret", repo, err)
		}
	}
}

func TestFollowRefusesMalformedRepo(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"", "-oProxyCommand=x", "not-a-repo", "https://github.com/", "git@github.com/you/shop", "file:///tmp/repo", "ssh://-oProxyCommand=x/you/shop"} {
		_, err := FollowOnServer(dir, "shop", repo, "main", "")
		if !errors.Is(err, ErrInvalidRepo) || !strings.Contains(err.Error(), "That is not a repo address") || strings.Contains(err.Error(), "password or token") {
			t.Errorf("%q: %v, want ErrInvalidRepo", repo, err)
		}
	}
}

func TestFollowPreservesPathAndClearsWithDot(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("no ssh-keygen")
	}
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	const repo = "git@github.com:you/mono.git"
	f, err := FollowOnServer(dir, "shop", repo, "main", "apps/web")
	if err != nil || f.Path != "apps/web" {
		t.Fatalf("initial follow with path: f=%+v err=%v", f, err)
	}
	if err := a.change("shop", func(state *App) error {
		state.Follow.Commit = "abc1234"
		state.Follow.Tree = "tree123"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	f, err = FollowOnServer(dir, "shop", repo, "main", "")
	if err != nil || f.Path != "apps/web" || f.Commit != "abc1234" || f.Tree != "tree123" {
		t.Fatalf("same repo and branch without --path should preserve path and progress: f=%+v err=%v", f, err)
	}

	f, err = FollowOnServer(dir, "shop", repo, "release", "")
	if err != nil || f.Branch != "release" || f.Path != "apps/web" || f.Commit != "" {
		t.Fatalf("same repo new branch without --path should preserve path: f=%+v err=%v", f, err)
	}

	f, err = FollowOnServer(dir, "shop", repo, "release", ".")
	if err != nil || f.Path != "" {
		t.Fatalf("--path . should clear path: f=%+v err=%v", f, err)
	}

	if _, err := FollowOnServer(dir, "shop", repo, "main", "apps/web"); err != nil {
		t.Fatal(err)
	}
	f, err = FollowOnServer(dir, "shop", "git@github.com:you/other.git", "main", "")
	if err != nil || f.Path != "" {
		t.Fatalf("different repo without --path should not keep old path: f=%+v err=%v", f, err)
	}
}

func TestUnfollowReportsKeyKeptWhenPreviewsActive(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Current: 1,
		Follow:  &Follow{Repo: "git@github.com:you/shop.git", Branch: "main"},
		Preview: &Preview{Repo: "git@github.com:you/shop.git", Domain: "preview.example.com", Base: "main"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.deployKey("shop"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}

	f, err := UnfollowOnServer(dir, "shop")
	if err != nil {
		t.Fatalf("UnfollowOnServer with preview: %v", err)
	}
	if !f.KeyKept {
		t.Fatal("UnfollowOnServer with active preview must report KeyKept=true")
	}
	if !exists(a.deployKey("shop")) {
		t.Fatal("UnfollowOnServer with active preview removed the deploy key")
	}

	if err := writeState(a.appFile("blog"), App{
		Current: 1,
		Follow:  &Follow{Repo: "git@github.com:you/blog.git", Branch: "main"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.deployKey("blog"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}

	f, err = UnfollowOnServer(dir, "blog")
	if err != nil {
		t.Fatalf("UnfollowOnServer without preview: %v", err)
	}
	if f.KeyKept {
		t.Fatal("UnfollowOnServer without preview must report KeyKept=false")
	}
	if exists(a.deployKey("blog")) {
		t.Fatal("UnfollowOnServer without preview left the deploy key behind")
	}
}

func TestFollowRoundSkipsStoppedApp(t *testing.T) {
	a := newApps(t.TempDir())
	branch := &Follow{Repo: "git@example.com:ada/shop.git", Branch: "main"}
	if err := writeState(a.appFile("shop"), App{Current: 1, Stopped: true, Follow: branch}); err != nil {
		t.Fatal(err)
	}
	headCalls := 0
	fake := &fakeFollower{head: "aaa1111"}
	fw := fake.follower()
	fw.apps = a
	fw.head = func(context.Context, Follow) (string, error) {
		headCalls++
		return fake.head, nil
	}
	fw.round(t.Context())
	if headCalls != 0 || len(fake.deployed) != 0 || len(fake.alerts) != 0 {
		t.Fatalf("stopped app was polled or deployed: heads=%d deploys=%v alerts=%+v", headCalls, fake.deployed, fake.alerts)
	}
	if !a.stoppedOnPurpose("shop") {
		t.Fatal("stopped app lost Stopped flag")
	}
}

func TestFollowDeployAbortsWhenRemovedStoppedOrChanged(t *testing.T) {
	orig := Follow{App: "shop", Repo: "git@example.com:ada/shop.git", Branch: "main", Path: "apps/web"}
	cases := []struct {
		name  string
		state App
	}{
		{name: "removed", state: App{}},
		{name: "stopped", state: App{Current: 1, Stopped: true, Follow: &Follow{Repo: orig.Repo, Branch: orig.Branch, Path: orig.Path}}},
		{name: "changed branch", state: App{Current: 1, Follow: &Follow{Repo: orig.Repo, Branch: "release", Path: orig.Path}}},
		{name: "changed path", state: App{Current: 1, Follow: &Follow{Repo: orig.Repo, Branch: orig.Branch, Path: "apps/api"}}},
		{name: "switched to image", state: App{Current: 1, Follow: &Follow{Image: "ghcr.io/ada/shop:main"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newApps(t.TempDir())
			if err := writeState(a.appFile("shop"), tc.state); err != nil {
				t.Fatal(err)
			}
			start := a.newStart("shop")
			start.Source = "follow"
			_, err := a.runDeploy(withExpectedFollow(t.Context(), orig), newBackups(a), &start, func(string, ...any) {})
			if !errors.Is(err, errFollowStopped) {
				t.Fatalf("runDeploy err = %v, want errFollowStopped", err)
			}
			if got := a.deploys("shop"); len(got) != 0 {
				t.Fatalf("aborted follow created deploy records: %v", got)
			}
			state, err := a.load("shop")
			if err != nil {
				t.Fatal(err)
			}
			if state.Stopped != tc.state.Stopped {
				t.Fatalf("Stopped = %v, want %v", state.Stopped, tc.state.Stopped)
			}
		})
	}

	fake := &fakeFollower{head: "bbb2222", fail: errFollowStopped}
	fw := fake.follower()
	got := fw.look(t.Context(), orig)
	if got != orig || len(fake.alerts) != 0 {
		t.Fatalf("look on errFollowStopped changed state or alerted: got=%+v alerts=%+v", got, fake.alerts)
	}
}
