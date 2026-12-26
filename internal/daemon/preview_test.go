package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

func TestPreviewName(t *testing.T) {
	if got := previewName("shop", "login"); got != "shop-login" {
		t.Fatalf("previewName(shop, login) = %q, want shop-login", got)
	}

	slash := previewName("shop", "feat/login")
	under := previewName("shop", "feat_login")
	plain := previewName("shop", "feat-login")
	upper := previewName("shop", "Feat-Login")
	all := []string{slash, under, plain, upper}
	for _, name := range all {
		if !protocol.ValidName(name) {
			t.Errorf("%q is not a valid name", name)
		}
	}
	if len(slices.Compact(slices.Sorted(slices.Values(all)))) != len(all) {
		t.Errorf("branches collided: %v", all)
	}

	longBranch := strings.Repeat("feature-branch-", 10)
	longName := previewName("shop", longBranch)
	if !protocol.ValidName(longName) || len(longName) > 63 {
		t.Errorf("long branch name %q (len %d) invalid", longName, len(longName))
	}

	longApp := strings.Repeat("a", 63)
	longAppPreview := previewName(longApp, "dev")
	if !protocol.ValidName(longAppPreview) || len(longAppPreview) > 63 {
		t.Errorf("long app preview %q (len %d) invalid", longAppPreview, len(longAppPreview))
	}

	dashes := previewName("shop", "---")
	slashes := previewName("shop", "///")
	if !protocol.ValidName(dashes) || !protocol.ValidName(slashes) || dashes == slashes {
		t.Errorf("punctuation branches invalid or collided: %q vs %q", dashes, slashes)
	}
}

func TestPreviewAddValidationAndDeployKeySharing(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("no ssh-keygen")
	}
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Current: 1,
		Domains: []Domain{{Domain: "shop.example.com"}, {Domain: "api.example.com", Service: "api"}},
	}); err != nil {
		t.Fatal(err)
	}

	for _, badDomain := range []string{"shop.example.com", "API.EXAMPLE.COM", "not a domain", ""} {
		if _, err := PreviewAddOnServer(dir, "shop", "git@github.com:you/shop.git", badDomain, "main"); err == nil {
			t.Errorf("PreviewAddOnServer with domain %q: want error", badDomain)
		}
	}
	if _, err := PreviewAddOnServer(dir, "shop", "https://ada:s3cret@github.com/you/shop.git", "preview.example.com", "main"); !errors.Is(err, ErrRepoWithSecret) {
		t.Errorf("repo with secret: got %v, want ErrRepoWithSecret", err)
	}
	if _, err := PreviewAddOnServer(dir, "shop", "shop", "preview.example.com", "main"); !errors.Is(err, ErrInvalidRepo) {
		t.Errorf("malformed repo: got %v, want ErrInvalidRepo", err)
	}

	p, err := PreviewAddOnServer(dir, "shop", "git@github.com:you/shop.git", "preview.example.com", "")
	if err != nil {
		t.Fatalf("PreviewAddOnServer: %v", err)
	}
	if p.Base != "main" || p.Domain != "preview.example.com" || p.PublicKey == "" {
		t.Fatalf("unexpected preview: %+v", p)
	}

	if err := writeState(a.appFile("shop-dev"), App{Current: 1, PreviewOf: "shop", Branch: "dev"}); err != nil {
		t.Fatal(err)
	}
	if _, err := PreviewAddOnServer(dir, "shop-dev", "git@github.com:you/shop.git", "other.example.com", "main"); err == nil {
		t.Fatal("expected error enabling previews on a preview app")
	}

	f, err := FollowOnServer(dir, "shop", "git@github.com:you/shop.git", "main", "")
	if err != nil {
		t.Fatalf("FollowOnServer: %v", err)
	}
	if f.PublicKey != p.PublicKey {
		t.Fatalf("follow and preview should share the deploy key")
	}
	if _, err := UnfollowOnServer(dir, "shop"); err != nil {
		t.Fatalf("UnfollowOnServer: %v", err)
	}
	if !exists(a.deployKey("shop")) {
		t.Fatal("UnfollowOnServer removed deploy key while previews were still active")
	}
	if err := os.RemoveAll(a.appDir("shop-dev")); err != nil {
		t.Fatal(err)
	}
	if _, err := PreviewRmOnServer(t.Context(), dir, "shop"); err != nil {
		t.Fatalf("PreviewRmOnServer: %v", err)
	}
	if exists(a.deployKey("shop")) {
		t.Fatal("PreviewRmOnServer left deploy key behind when follow was off")
	}
}

func TestPreviewRoundDiffingAndSafety(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}

	repo := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commitFile := func(name, content, msg string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit("add", ".")
		runGit("commit", "-q", "-m", msg)
		return runGit("rev-parse", "HEAD")
	}

	runGit("init", "-q", "-b", "main")
	commitFile("app.txt", "main v1\n", "init main")

	runGit("checkout", "-q", "-b", "feat/alpha")
	alphaCommit1 := commitFile("app.txt", "alpha v1\n", "alpha v1")

	runGit("checkout", "-q", "main")
	runGit("checkout", "-q", "-b", "feat/beta")
	betaCommit := commitFile("app.txt", "beta v1\n", "beta v1")

	runGit("checkout", "-q", "main")
	runGit("checkout", "-q", "-b", "taken")
	commitFile("app.txt", "taken v1\n", "taken v1")
	runGit("checkout", "-q", "main")

	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Current:  1,
		Domains:  []Domain{{Domain: "shop.example.com"}},
		Password: &Password{User: "preview-user", Hash: "$2a$10$hash"},
		Preview: &Preview{
			Repo:   "file://" + repo,
			Domain: "preview.example.com",
			Base:   "main",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeEnv(a.envFile("shop"), map[string]string{"APP_ENV": "staging"}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("shop-taken"), App{
		Current: 1,
		Domains: []Domain{{Domain: "taken.example.com"}},
	}); err != nil {
		t.Fatal(err)
	}

	var deployed []protocol.DeployStart
	var removed []string
	var alerts []alert.Message

	fw := newFollower(a, newBackups(a))
	fw.gitProtocol = "file"
	fw.alert = func(_ context.Context, m alert.Message) { alerts = append(alerts, m) }
	fw.runPreviewDeploy = func(_ context.Context, start protocol.DeployStart) (Result, error) {
		deployed = append(deployed, start)
		err := a.change(start.App, func(s *App) error {
			s.Current++
			return nil
		})
		return Result{App: start.App, Deploy: 1}, err
	}
	fw.removePreview = func(_ context.Context, parentApp, previewApp string) error {
		state, _ := a.load(previewApp)
		if state.PreviewOf != parentApp {
			return fmt.Errorf("%s is not a preview of %s", previewApp, parentApp)
		}
		removed = append(removed, previewApp)
		return os.RemoveAll(a.appDir(previewApp))
	}

	fw.round(t.Context())

	alphaApp := previewName("shop", "feat/alpha")
	betaApp := previewName("shop", "feat/beta")
	if len(deployed) != 2 {
		t.Fatalf("first round deployed %d previews, want 2 (alpha and beta): %+v", len(deployed), deployed)
	}
	for _, start := range deployed {
		if !start.NoBackup {
			t.Errorf("preview %s deployed without NoBackup", start.App)
		}
		if start.App == previewName("shop", "main") || start.App == "shop-taken" {
			t.Errorf("unexpected deploy for %s", start.App)
		}
	}

	alphaState, err := a.load(alphaApp)
	if err != nil {
		t.Fatal(err)
	}
	if alphaState.PreviewOf != "shop" || alphaState.Branch != "feat/alpha" {
		t.Fatalf("alpha state = %+v", alphaState)
	}
	if len(alphaState.Domains) != 1 || alphaState.Domains[0].Domain != alphaApp+".preview.example.com" {
		t.Fatalf("alpha domains = %+v", alphaState.Domains)
	}
	if alphaState.Password == nil || alphaState.Password.User != "preview-user" {
		t.Fatalf("alpha password not copied: %+v", alphaState.Password)
	}
	alphaEnv, err := a.env(alphaApp)
	if err != nil || alphaEnv["APP_ENV"] != "staging" {
		t.Fatalf("alpha env = %v, err = %v", alphaEnv, err)
	}

	takenState, err := a.load("shop-taken")
	if err != nil {
		t.Fatal(err)
	}
	if takenState.PreviewOf != "" || len(takenState.Domains) != 1 || takenState.Domains[0].Domain != "taken.example.com" {
		t.Fatalf("real app shop-taken was clobbered: %+v", takenState)
	}
	if len(alerts) == 0 {
		t.Fatal("expected alert when refusing to clobber real app shop-taken")
	}
	isAlpha, err1 := a.isPreview(alphaApp)
	isShop, err2 := a.isPreview("shop")
	isTaken, err3 := a.isPreview("shop-taken")
	if err1 != nil || err2 != nil || err3 != nil || !isAlpha || isShop || isTaken {
		t.Fatalf("isPreview mismatch: (%v,%v) (%v,%v) (%v,%v)", isAlpha, err1, isShop, err2, isTaken, err3)
	}

	deployed = nil
	fw.round(t.Context())
	if len(deployed) != 0 {
		t.Fatalf("second round with no changes deployed %d previews, want 0", len(deployed))
	}

	runGit("checkout", "-q", "feat/alpha")
	alphaCommit2 := commitFile("app.txt", "alpha v2\n", "alpha v2")
	runGit("checkout", "-q", "main")
	runGit("branch", "-D", "feat/beta")

	fw.round(t.Context())
	if len(deployed) != 1 || deployed[0].App != alphaApp || deployed[0].Commit != alphaCommit2 {
		t.Fatalf("update round deployed = %+v, want only %s at %s", deployed, alphaApp, alphaCommit2)
	}
	if !slices.Equal(removed, []string{betaApp}) {
		t.Fatalf("removed = %v, want [%s]", removed, betaApp)
	}
	parentState, _ := a.load("shop")
	if parentState.Preview.Branches["feat/alpha"] != alphaCommit2 || parentState.Preview.Branches["feat/beta"] != "" {
		t.Fatalf("parent preview branches = %+v (alpha1=%s beta=%s)", parentState.Preview.Branches, alphaCommit1, betaCommit)
	}
}

func TestPreviewCapsAtMaxPreviewsSortedByBranch(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Current: 1,
		Preview: &Preview{Repo: "git@example.com:you/shop.git", Domain: "preview.example.com", Base: "main"},
	}); err != nil {
		t.Fatal(err)
	}

	remote := map[string]string{"main": "0000000"}
	for i := 1; i <= 12; i++ {
		remote[fmt.Sprintf("b-%02d", i)] = fmt.Sprintf("commit%02d", i)
	}
	var deployed []string
	fw := newFollower(a, newBackups(a))
	fw.heads = func(context.Context, Preview) (map[string]string, error) { return remote, nil }
	fw.deployPreview = func(_ context.Context, _ Preview, branch, _ string, _ string) (string, error) {
		deployed = append(deployed, branch)
		return remote[branch], nil
	}

	fw.roundPreviews(t.Context())
	want := []string{"b-01", "b-02", "b-03", "b-04", "b-05", "b-06", "b-07", "b-08", "b-09", "b-10"}
	if !slices.Equal(deployed, want) {
		t.Fatalf("deployed = %v, want %v", deployed, want)
	}
}

func TestRemovePreviewRefusesRealAppAndRemovesPreview(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("blog"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("shop-dev"), App{Current: 1, PreviewOf: "shop", Branch: "dev"}); err != nil {
		t.Fatal(err)
	}
	if err := writeWhole(a.routesFile("shop-dev"), []byte("http: {}\n")); err != nil {
		t.Fatal(err)
	}

	if err := a.removePreview(t.Context(), "shop", "blog"); err == nil {
		t.Fatal("removePreview should refuse a real non-preview app")
	}
	if err := a.removePreview(t.Context(), "blog", "shop-dev"); err == nil {
		t.Fatal("removePreview should refuse a preview belonging to another parent")
	}

	binDir := t.TempDir()
	logFile := filepath.Join(binDir, "docker.log")
	script := "#!/bin/sh\necho \"$@\" >> " + logFile + "\nexit 0\n"
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	if err := a.removePreview(t.Context(), "shop", "shop-dev"); err != nil {
		t.Fatalf("removePreview: %v", err)
	}
	if exists(a.routesFile("shop-dev")) {
		t.Fatal("routes file was not removed")
	}
	if exists(a.appDir("shop-dev")) {
		t.Fatal("preview app directory was not removed")
	}
	body, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "compose -p shop-dev down --volumes --rmi all --remove-orphans") {
		t.Fatalf("docker log = %q", string(body))
	}
}

func TestStatusAndFollowHistory(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1, Follow: &Follow{Repo: "git@example.com:you/shop.git", Branch: "main"}}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("shop-feat"), App{Current: 1, PreviewOf: "shop", Branch: "feat/ui", Domains: []Domain{{Domain: "shop-feat.preview.example.com"}}}); err != nil {
		t.Fatal(err)
	}

	fake := &fakeFollower{head: "abc1234567890"}
	fw := fake.follower()
	fw.apps = a
	fw.round(t.Context())

	entries, err := HistoryOnServer(dir, "shop", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Who != build.Name || entries[0].Action != "deploy" || entries[0].Detail != "follow main abc1234" || !entries[0].OK {
		t.Fatalf("history entries = %+v", entries)
	}

	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	status := StatusOnServer(t.Context(), dir)
	foundPreview := false
	for _, app := range status.Apps {
		if app.Name == "shop-feat" {
			foundPreview = true
			if app.PreviewOf != "shop" || app.Branch != "feat/ui" {
				t.Fatalf("preview status = %+v", app)
			}
		}
	}
	if !foundPreview {
		t.Fatalf("shop-feat missing from StatusOnServer: %+v", status.Apps)
	}
}

func TestPreviewRefusesExistingNonPreviewDirWithCurrentZero(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Current: 1,
		Preview: &Preview{
			Repo:   "git@example.com:you/shop.git",
			Domain: "preview.example.com",
			Base:   "main",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("shop-pending"), App{
		Current: 0,
		Domains: []Domain{{Domain: "pending.example.com"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeEnv(a.envFile("shop-pending"), map[string]string{"SECRET": "keep"}); err != nil {
		t.Fatal(err)
	}

	if err := a.preparePreviewApp("shop", "shop-pending", "pending", "shop-pending.preview.example.com", []byte("SECRET=clobbered\n"), true, nil); err == nil {
		t.Fatal("preparePreviewApp adopted existing non-preview app with Current == 0")
	}

	var deployed []string
	var alerts []alert.Message
	fw := newFollower(a, newBackups(a))
	fw.heads = func(context.Context, Preview) (map[string]string, error) {
		return map[string]string{"main": "0000000", "pending": "abc1234"}, nil
	}
	fw.deployPreview = func(_ context.Context, _ Preview, branch, _, _ string) (string, error) {
		deployed = append(deployed, branch)
		return "abc1234", nil
	}
	fw.alert = func(_ context.Context, m alert.Message) { alerts = append(alerts, m) }

	fw.roundPreviews(t.Context())
	if len(deployed) != 0 {
		t.Fatalf("expected no deploy for colliding Current==0 dir, deployed = %v", deployed)
	}
	if len(alerts) == 0 {
		t.Fatal("expected alert for colliding Current==0 dir")
	}
	state, err := a.load("shop-pending")
	if err != nil {
		t.Fatal(err)
	}
	if state.PreviewOf != "" || len(state.Domains) != 1 || state.Domains[0].Domain != "pending.example.com" {
		t.Fatalf("shop-pending was modified: %+v", state)
	}
	env, err := a.env("shop-pending")
	if err != nil || env["SECRET"] != "keep" {
		t.Fatalf("shop-pending env was clobbered: %v %v", env, err)
	}
}

func TestRemovePreviewIdempotent(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop-dev"), App{Current: 1, PreviewOf: "shop", Branch: "dev"}); err != nil {
		t.Fatal(err)
	}
	fakeCommand(t, "docker", "exit 0")

	if err := a.removePreview(t.Context(), "shop", "shop-dev"); err != nil {
		t.Fatalf("first removePreview: %v", err)
	}
	if err := a.removePreview(t.Context(), "shop", "shop-dev"); err != nil {
		t.Fatalf("second removePreview should be idempotent: %v", err)
	}
	if err := a.removePreview(t.Context(), "shop", "shop-missing"); err != nil {
		t.Fatalf("removePreview on missing app should be idempotent: %v", err)
	}
}

func TestPreviewCancelledParentAbortsAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	previewCfg := Preview{
		App:    "shop",
		Repo:   "git@example.com:you/shop.git",
		Domain: "preview.example.com",
		Base:   "main",
	}
	if err := writeState(a.appFile("shop"), App{Current: 1, Preview: &previewCfg}); err != nil {
		t.Fatal(err)
	}

	if err := a.change("shop", func(s *App) error { s.Preview = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := a.readParentPreviewSettings(previewCfg); !errors.Is(err, errPreviewStopped) {
		t.Fatalf("readParentPreviewSettings after disable = %v, want errPreviewStopped", err)
	}

	if err := writeState(a.appFile("shop"), App{Current: 1, Preview: &previewCfg}); err != nil {
		t.Fatal(err)
	}
	var removed []string
	var alerts []alert.Message
	fw := newFollower(a, newBackups(a))
	fw.heads = func(context.Context, Preview) (map[string]string, error) {
		return map[string]string{"main": "0000000", "feat-a": "aaa1111"}, nil
	}
	fw.deployPreview = func(_ context.Context, _ Preview, branch, previewApp, _ string) (string, error) {
		if err := writeState(a.appFile(previewApp), App{Current: 1, PreviewOf: "shop", Branch: branch}); err != nil {
			t.Fatal(err)
		}
		if err := a.change("shop", func(s *App) error { s.Preview = nil; return nil }); err != nil {
			t.Fatal(err)
		}
		return "aaa1111", nil
	}
	fw.removePreview = func(_ context.Context, parentApp, previewApp string) error {
		removed = append(removed, parentApp+":"+previewApp)
		return os.RemoveAll(a.appDir(previewApp))
	}
	fw.alert = func(_ context.Context, m alert.Message) { alerts = append(alerts, m) }

	fw.roundPreviews(t.Context())
	if !slices.Equal(removed, []string{"shop:shop-feat-a"}) {
		t.Fatalf("orphaned preview was not cleaned up: removed = %v", removed)
	}
	if len(alerts) != 0 {
		t.Fatalf("unexpected alerts on cancelled preview: %+v", alerts)
	}
	parentState, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if parentState.Preview != nil {
		t.Fatalf("parent Preview was resurrected: %+v", parentState.Preview)
	}

	if err := writeState(a.appFile("shop"), App{Current: 1, Preview: &previewCfg}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	fw.deployPreview = func(ctx context.Context, _ Preview, _, _, _ string) (string, error) {
		cancel()
		return "aaa1111", ctx.Err()
	}
	fw.roundPreviews(ctx)
	if len(alerts) != 0 {
		t.Fatalf("context cancellation fired false alert: %+v", alerts)
	}
	parentState, _ = a.load("shop")
	if parentState.Preview == nil || parentState.Preview.Branches["feat-a"] != "" {
		t.Fatalf("context cancellation recorded branch commit: %+v", parentState.Preview)
	}
}

func TestPreviewStrictIsolation(t *testing.T) {
	useConfig(t, "server_access: true\nmounts:\n  - /tmp\n")
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop-dev"), App{Current: 0, PreviewOf: "shop", Branch: "dev"}); err != nil {
		t.Fatal(err)
	}
	d, err := a.newDeploy(protocol.DeployStart{App: "shop-dev", Number: 1, Source: "preview"}, &recorder{})
	if err != nil {
		t.Fatalf("newDeploy: %v", err)
	}
	if d.server.ServerAccess || len(d.server.Mounts) != 0 {
		t.Fatalf("preview deploy kept host privileges: ServerAccess=%v Mounts=%v", d.server.ServerAccess, d.server.Mounts)
	}
	d2, err := a.newDeploy(protocol.DeployStart{App: "shop-dev", Number: 2, Source: "apply"}, &recorder{})
	if err != nil {
		t.Fatalf("newDeploy apply on preview: %v", err)
	}
	if d2.server.ServerAccess || len(d2.server.Mounts) != 0 {
		t.Fatalf("apply on preview app kept host privileges: ServerAccess=%v Mounts=%v", d2.server.ServerAccess, d2.server.Mounts)
	}
}

func TestPreviewFailedCloneRetriesAndNoFalseOverAlert(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Current: 1,
		Preview: &Preview{
			Repo:   "git@example.com:you/shop.git",
			Domain: "preview.example.com",
			Base:   "main",
		},
	}); err != nil {
		t.Fatal(err)
	}

	remote := map[string]string{"main": "0000000", "feat-a": "aaa1111"}
	attempts := 0
	var alerts []alert.Message
	fw := newFollower(a, newBackups(a))
	fw.heads = func(context.Context, Preview) (map[string]string, error) { return remote, nil }
	fw.alert = func(_ context.Context, m alert.Message) { alerts = append(alerts, m) }
	fw.removePreview = func(context.Context, string, string) error { return nil }
	fw.deployPreview = func(_ context.Context, _ Preview, branch, _, _ string) (string, error) {
		attempts++
		if branch == "feat-a" && attempts == 1 {
			return "", errors.New("clone timeout")
		}
		return remote[branch], nil
	}

	fw.roundPreviews(t.Context())
	state, _ := a.load("shop")
	if state.Preview.Branches["feat-a"] != "" {
		t.Fatalf("failed clone recorded commit: %+v", state.Preview.Branches)
	}
	if state.Preview.Problem == "" || len(alerts) != 1 || alerts[0].OK {
		t.Fatalf("after failed clone: problem=%q alerts=%+v", state.Preview.Problem, alerts)
	}

	fw.roundPreviews(t.Context())
	state, _ = a.load("shop")
	if attempts != 2 || state.Preview.Branches["feat-a"] != "aaa1111" {
		t.Fatalf("clone retry: attempts=%d branches=%+v", attempts, state.Preview.Branches)
	}
	if state.Preview.Problem != "" || len(alerts) != 2 || !alerts[1].OK {
		t.Fatalf("after retry success: problem=%q alerts=%+v", state.Preview.Problem, alerts)
	}

	alerts = nil
	attempts = 0
	remote["feat-b"] = "bad1111"
	fw.deployPreview = func(_ context.Context, _ Preview, branch, _, _ string) (string, error) {
		attempts++
		if branch == "feat-b" && remote[branch] == "bad1111" {
			return "bad1111", errors.New("build failed")
		}
		return remote[branch], nil
	}

	fw.roundPreviews(t.Context())
	state, _ = a.load("shop")
	if state.Preview.Branches["feat-b"] != "bad1111" || state.Preview.Problem == "" || len(alerts) != 1 || alerts[0].OK {
		t.Fatalf("after build failure: preview=%+v alerts=%+v", state.Preview, alerts)
	}

	fw.roundPreviews(t.Context())
	state, _ = a.load("shop")
	if attempts != 1 {
		t.Fatalf("expected broken commit to be skipped, attempts=%d", attempts)
	}
	if state.Preview.Problem == "" || len(alerts) != 1 {
		t.Fatalf("skipping broken commit falsely cleared problem or fired over alert: problem=%q alerts=%+v", state.Preview.Problem, alerts)
	}

	remote["feat-c"] = "ccc3333"
	fw.roundPreviews(t.Context())
	state, _ = a.load("shop")
	if state.Preview.Problem == "" || len(alerts) != 1 {
		t.Fatalf("unrelated branch deploy falsely cleared feat-b problem: problem=%q alerts=%+v", state.Preview.Problem, alerts)
	}

	remote["feat-b"] = "fix2222"
	fw.roundPreviews(t.Context())
	state, _ = a.load("shop")
	if state.Preview.Problem != "" || len(alerts) != 2 || !alerts[1].OK || !strings.HasPrefix(alerts[1].Title, "over: ") {
		t.Fatalf("successful deploy of fixed branch did not clear problem: problem=%q alerts=%+v", state.Preview.Problem, alerts)
	}

	alerts = nil
	remote["feat-d"] = "ddd4444"
	fw.deployPreview = func(_ context.Context, _ Preview, branch, _, _ string) (string, error) {
		return remote[branch], errors.New("broken branch")
	}
	fw.roundPreviews(t.Context())
	state, _ = a.load("shop")
	if state.Preview.Problem == "" || len(alerts) != 1 {
		t.Fatalf("after feat-d failure: problem=%q alerts=%+v", state.Preview.Problem, alerts)
	}
	delete(remote, "feat-d")
	fw.roundPreviews(t.Context())
	state, _ = a.load("shop")
	if state.Preview.Problem != "" || len(alerts) != 2 || !alerts[1].OK || !strings.HasPrefix(alerts[1].Title, "over: ") {
		t.Fatalf("removing failed branch did not clear problem: problem=%q alerts=%+v", state.Preview.Problem, alerts)
	}
}

func TestIsPreviewFailsClosedOnCorruptAppJSON(t *testing.T) {
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	dir := t.TempDir()
	a := newApps(dir)
	if err := os.MkdirAll(a.appDir("shop"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.appFile("shop"), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if preview, err := a.isPreview("shop"); err == nil || preview {
		t.Fatalf("isPreview on corrupt app.json = (%v, %v), want error", preview, err)
	}
	start := protocol.DeployStart{App: "shop", Number: 1}
	rec, err := a.startRecord(start, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.newDeploy(start, rec); err == nil {
		t.Fatal("newDeploy succeeded with corrupt app.json")
	}
}

func TestRemovePreviewReturnsDeleteError(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop-feat"), App{Current: 1, PreviewOf: "shop"}); err != nil {
		t.Fatal(err)
	}
	blockingRoute := a.routesFile("shop-feat")
	if err := os.MkdirAll(blockingRoute, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blockingRoute, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeCommand(t, "docker", `exit 0`)
	if err := a.removePreview(t.Context(), "shop", "shop-feat"); err == nil {
		t.Fatal("removePreview succeeded despite unremovable route file")
	}
}

func TestPreviewAddPartialUpdateKeepsBase(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("no ssh-keygen")
	}
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Current: 1,
		Domains: []Domain{{Domain: "shop.example.com"}},
		Follow:  &Follow{Repo: "git@github.com:you/shop.git", Branch: "main"},
	}); err != nil {
		t.Fatal(err)
	}

	p, err := PreviewAddOnServer(dir, "shop", "git@github.com:you/shop.git", "preview.example.com", "develop")
	if err != nil {
		t.Fatalf("first PreviewAddOnServer: %v", err)
	}
	if p.Base != "develop" {
		t.Fatalf("initial Base = %q, want develop", p.Base)
	}

	p, err = PreviewAddOnServer(dir, "shop", "", "preview2.example.com", "")
	if err != nil {
		t.Fatalf("partial PreviewAddOnServer: %v", err)
	}
	if p.Base != "develop" || p.Domain != "preview2.example.com" || p.Repo != "git@github.com:you/shop.git" {
		t.Fatalf("after partial update: %+v, want Base=develop Domain=preview2.example.com", p)
	}

	p, err = PreviewAddOnServer(dir, "shop", "", "preview2.example.com", "release")
	if err != nil {
		t.Fatalf("explicit base PreviewAddOnServer: %v", err)
	}
	if p.Base != "release" {
		t.Fatalf("after explicit base update: Base = %q, want release", p.Base)
	}
}

func TestPreviewBuildsFollowedSubfolder(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}

	repo := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	writeRepoFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	runGit("init", "-q", "-b", "main")
	writeRepoFile("README.md", "mono\n")
	writeRepoFile("apps/web/index.txt", "web main\n")
	writeRepoFile("apps/api/main.txt", "api main\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "initial")

	runGit("checkout", "-q", "-b", "feat/ui")
	writeRepoFile("apps/web/index.txt", "web preview\n")
	runGit("add", ".")
	runGit("commit", "-q", "-m", "preview ui")

	runGit("checkout", "-q", "main")
	runGit("checkout", "-q", "-b", "feat/no-web")
	runGit("rm", "-q", "-r", "apps/web")
	runGit("commit", "-q", "-m", "drop web")
	runGit("checkout", "-q", "main")

	dir := t.TempDir()
	a := newApps(dir)
	repoURL := "file://" + repo
	if err := writeState(a.appFile("web"), App{
		Current: 1,
		Follow:  &Follow{Repo: repoURL, Branch: "main", Path: "apps/web"},
		Preview: &Preview{Repo: repoURL, Domain: "preview.example.com", Base: "main"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("other"), App{
		Current: 1,
		Follow:  &Follow{Repo: "git@example.com:you/other.git", Branch: "main", Path: "apps/web"},
		Preview: &Preview{Repo: repoURL, Domain: "other.example.com", Base: "main"},
	}); err != nil {
		t.Fatal(err)
	}

	type capture struct {
		start protocol.DeployStart
		files map[string]string
	}
	captured := map[string]capture{}

	fw := newFollower(a, newBackups(a))
	fw.gitProtocol = "file"
	fw.alert = func(context.Context, alert.Message) {}
	fw.runPreviewDeploy = func(_ context.Context, start protocol.DeployStart) (Result, error) {
		captured[start.App] = capture{start: start, files: readArchiveFiles(t, start.SourceFile)}
		err := a.change(start.App, func(s *App) error {
			s.Current++
			return nil
		})
		return Result{App: start.App, Deploy: 1}, err
	}

	fw.roundPreviews(t.Context())

	webUI := previewName("web", "feat/ui")
	gotWeb, ok := captured[webUI]
	if !ok {
		t.Fatalf("missing preview deploy for %s: got %v", webUI, captured)
	}
	if gotWeb.start.Folder != "apps/web" {
		t.Errorf("web preview Folder = %q, want apps/web", gotWeb.start.Folder)
	}
	if keys := mapKeys(gotWeb.files); !slices.Equal(keys, []string{"index.txt"}) || gotWeb.files["index.txt"] != "web preview\n" {
		t.Errorf("web preview files = %v, want only index.txt with preview content", gotWeb.files)
	}
	webMissing := previewName("web", "feat/no-web")
	if _, deployed := captured[webMissing]; deployed {
		t.Errorf("branch without followed subfolder should not deploy")
	}
	webState, err := a.load("web")
	if err != nil {
		t.Fatal(err)
	}
	if webState.Preview.Problem == "" || webState.Preview.ProblemBranch != "feat/no-web" {
		t.Errorf("missing subfolder problem = (%q, %q), want feat/no-web failure", webState.Preview.Problem, webState.Preview.ProblemBranch)
	}

	otherUI := previewName("other", "feat/ui")
	gotOther, ok := captured[otherUI]
	if !ok {
		t.Fatalf("missing preview deploy for %s", otherUI)
	}
	if gotOther.start.Folder != "" {
		t.Errorf("different-repo preview Folder = %q, want empty", gotOther.start.Folder)
	}
	if _, hasRoot := gotOther.files["README.md"]; !hasRoot {
		t.Errorf("different-repo preview should archive repo root, got %v", mapKeys(gotOther.files))
	}
}
