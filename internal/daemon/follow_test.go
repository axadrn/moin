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
