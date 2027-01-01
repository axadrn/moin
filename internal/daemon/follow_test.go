package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/protocol"
)

type followTest struct {
	*follower
	repo     testRepo
	deployed []string
	alerts   []alert.Message
	images   map[string]bool
	fail     error
	clock    time.Time
}

func newFollowTest(t *testing.T, follow Follow) *followTest {
	t.Helper()
	a := newApps(t.TempDir())
	repo := newTestRepo(t)
	follow.Repo = repo.url()
	if err := writeState(a.appFile("shop"), App{Current: 1, Follow: &follow}); err != nil {
		t.Fatal(err)
	}
	ft := &followTest{follower: newFollower(a, newBackups(a), io.Discard), repo: repo, images: map[string]bool{}, clock: time.Unix(1_800_000_000, 0)}
	ft.gitProtocol = "file"
	ft.now = func() time.Time { return ft.clock }
	ft.follower.alert = func(_ context.Context, message alert.Message) { ft.alerts = append(ft.alerts, message) }
	ft.imageThere = func(_ context.Context, image string) error {
		if ft.images[image] {
			return nil
		}
		return errors.New("HTTP 404")
	}
	ft.runDeploy = func(_ context.Context, start protocol.DeployStart) (Result, error) {
		ft.deployed = append(ft.deployed, archiveCommit(start.SourceFile))
		return Result{Deploy: 2}, ft.fail
	}
	return ft
}

func (ft *followTest) next(t *testing.T) Follow {
	t.Helper()
	ft.round(t.Context())
	ft.visits.Wait()
	f, ok := ft.apps.following("shop")
	if !ok {
		t.Fatal("shop follows nothing")
	}
	return f
}

func (ft *followTest) wantDeployed(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(ft.deployed, want) {
		t.Fatalf("deployed %v, want %v", ft.deployed, want)
	}
}

const imageManifest = `app: shop
server: prod
from:
  image: ghcr.io/you/shop:${MOIN_COMMIT}
volumes: []
domains: []
backups: off
follow: off
`

func TestFollowReadsOnlyOverSSH(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.gitProtocol = ""
	ft.repo.write("a", "1")
	ft.repo.commit("one")
	_, err := ft.head(t.Context(), Follow{App: "shop", Repo: ft.repo.url(), Branch: "main"})
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("a file:// repo: %v", err)
	}
}

func TestFollowDeploysEachNewCommitOfTheBranchOnce(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.repo.write("a", "1")
	one := ft.repo.commit("one")
	ft.next(t)
	ft.next(t)
	ft.wantDeployed(t, one)
	ft.repo.git("checkout", "-q", "-b", "feature")
	ft.repo.write("a", "other branch")
	ft.repo.commit("feature")
	ft.next(t)
	ft.wantDeployed(t, one)
	ft.repo.git("checkout", "-q", "main")
	ft.repo.write("a", "2")
	two := ft.repo.commit("two")
	ft.next(t)
	ft.wantDeployed(t, one, two)
}

func TestFollowDoesNotRepeatAFailedCommit(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.fail = errors.New("the build broke")
	ft.repo.write("a", "1")
	one := ft.repo.commit("one")
	ft.next(t)
	f := ft.next(t)
	ft.wantDeployed(t, one)
	if len(ft.alerts) != 1 || f.Problem == "" {
		t.Fatalf("alerts = %+v, problem = %q, want one alert", ft.alerts, f.Problem)
	}
}

func TestFollowTagDeploysOnlyHigherVersions(t *testing.T) {
	ft := newFollowTest(t, Follow{Tag: "v*"})
	ft.repo.write("a", "1")
	one := ft.repo.commit("one")
	ft.repo.git("tag", "v1.9")
	ft.next(t)
	ft.wantDeployed(t, one)

	ft.repo.write("a", "2")
	two := ft.repo.commit("two")
	ft.next(t)
	ft.wantDeployed(t, one)
	ft.repo.git("tag", "-a", "v1.10", "-m", "annotated")
	f := ft.next(t)
	ft.wantDeployed(t, one, two)
	if f.Version != "v1.10" || f.Commit != two {
		t.Fatalf("follow = %+v, want v1.10 at %s", f, two)
	}

	ft.repo.write("a", "3")
	ft.repo.commit("three")
	for _, tag := range []string{"v2.0.0-rc.1", "v1.9.9", "nightly", "v"} {
		ft.repo.git("tag", tag)
	}
	ft.next(t)
	ft.wantDeployed(t, one, two)

	ft.repo.git("tag", "-f", "v1.10")
	ft.next(t)
	ft.repo.git("tag", "-d", "v1.10")
	f = ft.next(t)
	ft.wantDeployed(t, one, two)
	if f.Version != "v1.10" || len(ft.alerts) != 0 {
		t.Fatalf("a moved and a deleted tag changed %+v, alerts %+v", f, ft.alerts)
	}
}

func TestFollowTagDeploysEvenWhenTheCommitIsAlreadyLive(t *testing.T) {
	ft := newFollowTest(t, Follow{Tag: "v*"})
	ft.repo.write("a", "1")
	one := ft.repo.commit("one")
	ft.repo.git("tag", "v1.0.0")
	if err := ft.apps.change("shop", func(state *App) error { state.Follow.Commit = one; return nil }); err != nil {
		t.Fatal(err)
	}
	if f := ft.next(t); f.Version != "v1.0.0" {
		t.Fatalf("version = %q, want v1.0.0", f.Version)
	}
	ft.wantDeployed(t, one)
}

func TestFollowWaitsForTheImageOfTheCommit(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.repo.write("moin.yml", imageManifest)
	one := ft.repo.commit("one")
	f := ft.next(t)
	if want := "ghcr.io/you/shop:" + one; f.Waiting.Image != want || f.Waiting.Reason != "HTTP 404" {
		t.Fatalf("waiting = %+v, want %s", f.Waiting, want)
	}
	ft.next(t)
	ft.wantDeployed(t)
	if len(ft.alerts) != 0 || len(ft.apps.deploys("shop")) != 0 {
		t.Fatalf("waiting alerted %+v or left deploys %v", ft.alerts, ft.apps.deploys("shop"))
	}
	ft.images["ghcr.io/you/shop:"+one] = true
	f = ft.next(t)
	ft.wantDeployed(t, one)
	if f.Waiting != (Waiting{}) {
		t.Fatalf("still waiting after the deploy: %+v", f.Waiting)
	}
}

func TestFollowAlertsOnceWhenTheImageNeverComes(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.repo.write("moin.yml", imageManifest)
	ft.repo.commit("one")
	ft.next(t)
	ft.clock = ft.clock.Add(29 * time.Minute)
	ft.next(t)
	if len(ft.alerts) != 0 {
		t.Fatalf("alerted after 29 minutes: %+v", ft.alerts)
	}
	ft.repo.write("a", "2")
	two := ft.repo.commit("two")
	ft.next(t)
	ft.clock = ft.clock.Add(2 * time.Minute)
	ft.next(t)
	ft.next(t)
	if len(ft.alerts) != 1 || !strings.Contains(ft.alerts[0].Text, two) {
		t.Fatalf("alerts = %+v, want one about %s", ft.alerts, two)
	}
	ft.images["ghcr.io/you/shop:"+two] = true
	ft.next(t)
	ft.wantDeployed(t, two)
	if len(ft.alerts) != 2 || !ft.alerts[1].OK {
		t.Fatalf("alerts = %+v, want it over", ft.alerts)
	}
}

func TestFollowDeletedTagEndsTheAlertAboutItsImage(t *testing.T) {
	ft := newFollowTest(t, Follow{Tag: "v*"})
	ft.repo.write("moin.yml", imageManifest)
	one := ft.repo.commit("one")
	ft.repo.git("tag", "v1.0.0")
	ft.images["ghcr.io/you/shop:"+one] = true
	ft.next(t)
	for _, tag := range []string{"v2.0.0", "v3.0.0"} {
		ft.repo.write("a", tag)
		ft.repo.commit(tag)
		ft.repo.git("tag", tag)
		ft.next(t)
		ft.clock = ft.clock.Add(alertAfter)
		if f := ft.next(t); f.Problem == "" || ft.alerts[len(ft.alerts)-1].OK {
			t.Fatalf("%s: no alert about its image, follow = %+v", tag, f)
		}
		ft.repo.git("tag", "-d", tag)
		if f := ft.next(t); f.Problem != "" || !ft.alerts[len(ft.alerts)-1].OK {
			t.Fatalf("%s is gone, but the problem stays: %+v", tag, f)
		}
	}
	ft.wantDeployed(t, one)
}

func TestFollowRecordsTheTagOfTheCommitThatIsLive(t *testing.T) {
	ft := newFollowTest(t, Follow{Tag: "v*"})
	ft.repo.write("a", "1")
	one := ft.repo.commit("one")
	ft.repo.git("tag", "v1.1.0")
	if err := ft.apps.change("shop", func(state *App) error { state.Follow.Commit, state.Follow.Version = one, "v1.0.0"; return nil }); err != nil {
		t.Fatal(err)
	}
	if f := ft.next(t); f.Version != "v1.1.0" {
		t.Fatalf("version = %q, want v1.1.0", f.Version)
	}
	ft.wantDeployed(t, one)
}

func TestFollowDoesNotSwitchByItself(t *testing.T) {
	start := protocol.DeployStart{App: "shop", Folder: "."}
	repo := "git@github.com:you/shop.git"
	now := Follow{Repo: repo, Branch: "main"}
	for _, want := range []*protocol.ManifestFollow{{}, {Repo: repo, Branch: "main"}, {Repo: "https://github.com/you/shop", Branch: "main"}} {
		if err := checkSameFollow(start, want, now, "moin.yml"); err != nil {
			t.Errorf("%+v: %v", want, err)
		}
	}
	for _, want := range []*protocol.ManifestFollow{{Repo: repo, Tag: "v*"}, {Repo: repo, Branch: "release"}, {Repo: "git@github.com:other/shop.git", Branch: "main"}} {
		if err := checkSameFollow(start, want, now, "moin.yml"); err == nil || !strings.Contains(err.Error(), "app deploy") {
			t.Errorf("%+v switched by itself: %v", want, err)
		}
	}
}

func TestFollowAlertsWhenTheRepoStaysUnreadable(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.repo.write("a", "1")
	one := ft.repo.commit("one")
	ft.repo.git("branch", "-m", "main", "other")
	ft.next(t)
	ft.clock = ft.clock.Add(unreadableAfter - time.Second)
	if f := ft.next(t); len(ft.alerts) != 0 || f.Problem != "" {
		t.Fatalf("a short outage alerted: %+v", ft.alerts)
	}
	ft.clock = ft.clock.Add(time.Second)
	ft.next(t)
	ft.next(t)
	if len(ft.alerts) != 1 {
		t.Fatalf("alerts = %+v, want one", ft.alerts)
	}
	ft.repo.git("branch", "-m", "other", "main")
	if f := ft.next(t); f.Problem != "" || f.Unread != 0 || !ft.alerts[len(ft.alerts)-1].OK {
		t.Fatalf("follow = %+v, alerts = %+v, want it over", f, ft.alerts)
	}
	ft.wantDeployed(t, one)
}

func TestFollowSaveNeverGoesBackToAnOlderCommit(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main", Commit: "one"})
	f, _ := ft.apps.following("shop")
	waited := f
	waited.Problem = "cannot read"
	if err := ft.apps.change("shop", func(state *App) error { state.Follow.Commit = "two"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := ft.save(f, waited); err != nil {
		t.Fatal(err)
	}
	if after, _ := ft.apps.following("shop"); after.Commit != "two" || after.Problem != "" {
		t.Fatalf("follow = %+v, want the commit deployed meanwhile", after)
	}
}

func TestFollowDeploysOneAppAfterTheOther(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.repo.write("a", "1")
	ft.repo.commit("one")
	for _, app := range []string{"blog", "docs"} {
		if err := writeState(ft.apps.appFile(app), App{Current: 1, Follow: &Follow{Repo: ft.repo.url(), Branch: "main"}}); err != nil {
			t.Fatal(err)
		}
	}
	var running atomic.Int32
	ft.runDeploy = func(_ context.Context, start protocol.DeployStart) (Result, error) {
		if running.Add(1) > 1 {
			t.Error("two apps deploy at the same time")
		}
		ft.deployed = append(ft.deployed, start.App)
		runtime.Gosched()
		running.Add(-1)
		return Result{Deploy: 2}, nil
	}
	ft.next(t)
	slices.Sort(ft.deployed)
	ft.wantDeployed(t, "blog", "docs", "shop")
}

func TestFollowWaitingForAnImageHoldsUpNobody(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.repo.write("moin.yml", imageManifest)
	one := ft.repo.commit("one")
	if f := ft.next(t); f.Waiting.Commit != one {
		t.Fatalf("follow = %+v, want it to wait", f)
	}
	free := false
	turn(t.Context(), ft.deploys, func() { free = true })
	if !free {
		t.Fatal("an app that waits for its image holds the turn")
	}
}

func TestDeployFollowedRepeatsAFailedCommit(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.fail = errors.New("the build broke")
	ft.repo.write("a", "1")
	one := ft.repo.commit("one")
	f := ft.next(t)
	ft.fail = nil
	next, _, err := ft.bring(t.Context(), f, followTarget{commit: one}, false)
	if err != nil {
		t.Fatal(err)
	}
	ft.wantDeployed(t, one, one)
	if next.Problem != "" || len(ft.alerts) != 2 || !ft.alerts[1].OK {
		t.Fatalf("problem = %q, alerts = %+v, want it over", next.Problem, ft.alerts)
	}
}

func TestFollowSaveKeepsWhatChangedMeanwhile(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.repo.write("a", "1")
	ft.repo.commit("one")
	other := Follow{Repo: "git@example.com:ada/other.git", Branch: "main"}
	ft.runDeploy = func(context.Context, protocol.DeployStart) (Result, error) {
		return Result{Deploy: 2}, ft.apps.change("shop", func(state *App) error {
			state.Current, state.Follow = 2, &other
			return nil
		})
	}
	ft.next(t)
	state, err := ft.apps.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Current != 2 || *state.Follow != other {
		t.Fatalf("state = %+v %+v, want the new follow untouched", state, state.Follow)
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
	ft := newFollowTest(t, Follow{Branch: "main"})
	if err := ft.apps.change("shop", func(state *App) error { state.Stopped = true; return nil }); err != nil {
		t.Fatal(err)
	}
	ft.head = func(context.Context, Follow) (followTarget, error) {
		t.Error("asked the repo of a stopped app")
		return followTarget{}, nil
	}
	ft.next(t)
	ft.wantDeployed(t)
}

func TestFollowDeployAbortsWhenRemovedStoppedOrChanged(t *testing.T) {
	orig := Follow{App: "shop", Repo: "git@example.com:ada/shop.git", Branch: "main", Path: "apps/web"}
	branch, folder, tag, done := orig, orig, orig, orig
	branch.Branch, folder.Path, done.Commit = "release", "apps/api", "aaa1111"
	tag.Branch, tag.Tag = "", "v*"
	for name, before := range map[string]App{
		"removed":          {},
		"stopped":          {Current: 1, Stopped: true, Follow: &orig},
		"changed branch":   {Current: 1, Follow: &branch},
		"changed path":     {Current: 1, Follow: &folder},
		"switched to tags": {Current: 1, Follow: &tag},
		"already deployed": {Current: 1, Follow: &done},
	} {
		t.Run(name, func(t *testing.T) {
			a := newApps(t.TempDir())
			if err := writeState(a.appFile("shop"), before); err != nil {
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
		})
	}
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.fail = fmt.Errorf("deploy: %w", errFollowStopped)
	ft.repo.write("a", "1")
	ft.repo.commit("one")
	if f := ft.next(t); f.Commit != "" || f.Problem != "" || len(ft.alerts) != 0 {
		t.Fatalf("an aborted deploy changed %+v or alerted %+v", f, ft.alerts)
	}
}

func TestFollowNeedsGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	ft := newFollowTest(t, Follow{Branch: "main"})
	t.Setenv("PATH", t.TempDir())
	ft.next(t)
	ft.clock = ft.clock.Add(unreadableAfter)
	f := ft.next(t)
	if f.Problem == "" || len(ft.alerts) != 1 || !strings.Contains(ft.alerts[0].Text, "git is not installed") {
		t.Fatalf("problem = %q, alerts = %+v", f.Problem, ft.alerts)
	}
}

const tagImageManifest = `app: shop
server: prod
from:
  image: ghcr.io/you/shop:${MOIN_TAG}
volumes: []
domains: []
backups: off
follow:
  repo: git@github.com:you/shop.git
  tag: v*
`

func TestFollowWaitsForTheImageNamedByTheTag(t *testing.T) {
	ft := newFollowTest(t, Follow{Tag: "v*"})
	ft.repo.write("moin.yml", tagImageManifest)
	one := ft.repo.commit("one")
	ft.repo.git("tag", "v1.2.0")
	f := ft.next(t)
	if want := "ghcr.io/you/shop:v1.2.0"; f.Waiting.Image != want {
		t.Fatalf("waiting = %+v, want %s", f.Waiting, want)
	}
	ft.images["ghcr.io/you/shop:v1.2.0"] = true
	f = ft.next(t)
	ft.wantDeployed(t, one)
	if f.Waiting != (Waiting{}) || f.Version != "v1.2.0" {
		t.Fatalf("after the deploy: %+v", f)
	}
}

const composeImageManifest = `app: shop
server: prod
from:
  compose: compose.yml
domains: []
backups: off
follow: off
`

func TestFollowWaitsForTheComposeImageOfTheCommit(t *testing.T) {
	ft := newFollowTest(t, Follow{Branch: "main"})
	ft.repo.write("moin.yml", composeImageManifest)
	ft.repo.write("compose.yml", "services:\n  web:\n    image: ghcr.io/you/shop:${MOIN_COMMIT}\n    expose: [\"80\"]\n")
	one := ft.repo.commit("one")
	f := ft.next(t)
	if want := "ghcr.io/you/shop:" + one; f.Waiting.Image != want {
		t.Fatalf("waiting = %+v, want %s", f.Waiting, want)
	}
	ft.wantDeployed(t)
}
