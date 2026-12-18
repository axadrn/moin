package daemon

import (
	"context"
	"errors"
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
		deploy: func(_ context.Context, f Follow) (string, error) {
			fake.deployed = append(fake.deployed, fake.head)
			return fake.head, fake.fail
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
		defer a.lock("shop")()
		if err := a.change("shop", func(state *App) error { edit(state); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	fake := &fakeFollower{head: "aaa1111"}
	fw := fake.follower()
	fw.apps = a
	fw.deploy = func(context.Context, Follow) (string, error) {
		change(func(state *App) { state.Current = 2 })
		return fake.head, nil
	}
	fw.round(t.Context())
	state, _ := a.load("shop")
	if state.Current != 2 || state.Follow == nil || state.Follow.Commit != "aaa1111" || state.Follow.Branch != "main" {
		t.Fatalf("after the round: %+v %+v", state, state.Follow)
	}

	fake.head = "bbb2222"
	fw.deploy = func(context.Context, Follow) (string, error) {
		change(func(state *App) { state.Follow = &Follow{Image: "ghcr.io/ada/shop:main"} })
		return fake.head, nil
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
	for _, repo := range []string{"https://ada:s3cret@github.com/you/shop.git", "git:s3cret@github.com:you/shop.git", "", "-oProxyCommand=x"} {
		if _, err := FollowHere(dir, "shop", repo, "main"); !errors.Is(err, ErrRepoWithSecret) {
			t.Errorf("%q: %v, want ErrRepoWithSecret", repo, err)
		}
	}
}
