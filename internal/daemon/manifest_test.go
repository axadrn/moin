package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

func TestManifestSettingsAreSavedOnlyWhenTheDeployIsLive(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(t.TempDir(), "config.yml")
	t.Setenv(strings.ToUpper(build.Name)+"_CONFIG", configPath)
	a := newApps(dir)
	src := t.TempDir()
	manifest := `app: shop
server: prod-01
domains:
  - www.shop.example.com
  - shop.example.com
service_domains:
  api:
    - api.shop.example.com
backups: 15m
keep: 30d
files: true
build: compose
build_file: compose.yml
follow:
  repo: git@github.com:me/shop.git
  branch: main
`
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop", Number: 1},
		dir:      a.deployDir("shop", 1),
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}, "api": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	if err := prepareFrom(a, d, src); err != nil {
		t.Fatalf("prepareManifest: %v", err)
	}
	if domains, _ := a.domainList("shop"); len(domains) != 0 {
		t.Fatalf("prepareManifest mutated app.json domains before commit: %+v", domains)
	}
	if _, ok := a.following("shop"); ok {
		t.Fatal("prepareManifest mutated follow before commit")
	}
	if cfg, _ := LoadConfig(); cfg.Backups.Apps["shop"] != (Schedule{}) {
		t.Fatalf("prepareManifest mutated config.yml before commit: %+v", cfg.Backups.Apps["shop"])
	}
	if d.start.Domains == nil || len(d.start.Domains.Domains) != 2 || d.start.Domains.Domains[0] != "www.shop.example.com" {
		t.Fatalf("prepareManifest did not populate in-memory d.start.Domains: %+v", d.start.Domains)
	}

	goLive(t, a, d)
	domains, err := a.domainList("shop")
	if err != nil {
		t.Fatal(err)
	}
	if len(domains) != 3 || domains[0].Domain != "www.shop.example.com" || domains[1].Domain != "shop.example.com" || domains[2].Service != "api" {
		t.Fatalf("domains = %+v", domains)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	sched := cfg.Backups.Apps["shop"]
	if sched.Every != "15m" || sched.Keep != "30d" || !sched.Files || sched.Off {
		t.Fatalf("schedule = %+v", sched)
	}
	f, ok := a.following("shop")
	if !ok || f.Branch != "main" {
		t.Fatalf("follow = %+v, ok=%v", f, ok)
	}

	manifest2 := `app: shop
server: prod-01
build: railpack
volumes: []
domains: []
backups: off
follow: off
`
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest2), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareFrom(a, d, src); err != nil {
		t.Fatalf("prepareManifest clear: %v", err)
	}
	goLive(t, a, d)
	domains, _ = a.domainList("shop")
	if len(domains) != 0 {
		t.Fatalf("expected domains cleared, got %+v", domains)
	}
	if _, ok := a.following("shop"); ok {
		t.Fatal("expected follow cleared")
	}
	cfg, _ = LoadConfig()
	if !cfg.backupsOff("shop") {
		t.Fatalf("expected backups off, got %+v", cfg.Backups.Apps["shop"])
	}
	if schedule, err := ScheduleOnServer("shop"); err != nil || !schedule.Off || schedule.Every != "" {
		t.Fatalf("schedule = %+v, %v, want off", schedule, err)
	}
}

func TestPrepareManifestCustomFileAndPathGuard(t *testing.T) {
	a := newApps(t.TempDir())
	src := t.TempDir()
	staging := "app: shop-staging\nserver: staging\ndomains:\n  - staging.example.com\nbuild: railpack\nvolumes: []\nbackups: off\nfollow: off\n"
	if err := os.WriteFile(filepath.Join(src, "staging.yml"), []byte(staging), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte("app: shop\nserver: prod\ndomains: []\nbuild: railpack\nvolumes: []\nbackups: off\nfollow: off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop-staging", Manifest: "staging.yml"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	if err := prepareFrom(a, d, src); err != nil {
		t.Fatalf("prepareManifest custom file: %v", err)
	}
	if len(d.manifest.domains) != 1 || d.manifest.domains[0].Domain != "staging.example.com" {
		t.Fatalf("custom manifest domains = %+v", d.manifest.domains)
	}

	d.start.Manifest = "../escape.yml"
	if err := prepareFrom(a, d, src); err == nil || !strings.Contains(err.Error(), "inside the repository") {
		t.Fatalf("expected traversal rejection, got %v", err)
	}
}

func TestPrepareManifestFollowDefaultsToMonorepoFolder(t *testing.T) {
	a := newApps(t.TempDir())
	src := t.TempDir()
	manifest := "app: web\nserver: prod\ndomains: []\nbuild: railpack\nvolumes: []\nbackups: off\nfollow:\n  repo: git@github.com:me/mono.git\n  branch: main\n"
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "web", Folder: "apps/web"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	if err := prepareFrom(a, d, src); err != nil {
		t.Fatalf("prepareManifest: %v", err)
	}
	if d.manifest.follow == nil || d.manifest.follow.Path != "apps/web" {
		t.Fatalf("follow = %+v, want Path=apps/web", d.manifest.follow)
	}
}

func TestPrepareManifestRejectsDomainOwnedByAnotherApp(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("blog"), App{Domains: []Domain{{Domain: "taken.example.com"}}}); err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	manifest := "app: shop\nserver: prod-01\ndomains:\n  - taken.example.com\nbuild: railpack\nvolumes: []\nbackups: off\nfollow: off\n"
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	err := prepareFrom(a, d, src)
	if err == nil || !strings.Contains(err.Error(), "belongs to blog already") {
		t.Fatalf("err = %v, want domain collision error", err)
	}
}

func TestFetchSourceRefusesTheManifestOfAnotherAppAndAMissingOne(t *testing.T) {
	other := "app: other\nserver: prod-01\ndomains: []\nbuild: railpack\nvolumes: []\nbackups: off\nfollow: off\n"
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"another app": {map[string]string{"moin.yml": other}, `names app "other"`},
		"no manifest": {map[string]string{"index.html": "hi"}, "is not in the deployed commit"},
	} {
		a := newApps(t.TempDir())
		d := &deployRun{start: protocol.DeployStart{App: "shop", SourceFile: sourceFile(t, tc.files)}, dir: t.TempDir(), record: &recorder{}}
		if err := a.fetchSource(t.Context(), d); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestPrepareManifestKnowsNetworksBeforeTheFirstStart(t *testing.T) {
	a := newApps(t.TempDir())
	src := t.TempDir()
	manifest := "app: shop\nserver: prod\ndomains: []\nnetworks:\n  - shared\nbuild: railpack\nvolumes: []\nbackups: off\nfollow: off\n"
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	if err := prepareFrom(a, d, src); err != nil {
		t.Fatal(err)
	}
	if len(d.networks) != 1 || d.networks[0].Name != "shared" {
		t.Fatalf("networks = %+v, want shared", d.networks)
	}
	if saved := a.networkList("shop"); len(saved) != 0 {
		t.Fatalf("prepare saved networks before the deploy was live: %+v", saved)
	}
}

func TestManifestFollowRefusesUnsafeSources(t *testing.T) {
	for _, want := range []protocol.ManifestFollow{
		{Repo: "https://ada:s3cret@github.com/you/shop.git", Branch: "main"},
		{Repo: "git:s3cret@github.com:you/shop.git", Branch: "main"},
		{Repo: "-oProxyCommand=x", Branch: "main"},
		{Repo: "file:///tmp/repo", Branch: "main"},
		{Repo: "ssh://-oProxyCommand=x/you/shop", Branch: "main"},
		{Repo: "git@github.com:you/shop.git", Branch: "--upload-pack=x"},
	} {
		if follow, err := manifestFollow(protocol.DeployStart{App: "shop"}, &want); err == nil {
			t.Errorf("manifestFollow(%+v) = %+v, want an error", want, follow)
		}
	}
}

func TestManifestFollowKeepsTheManifestFile(t *testing.T) {
	want := &protocol.ManifestFollow{Repo: "git@github.com:you/shop.git", Branch: "main"}
	follow, err := manifestFollow(protocol.DeployStart{App: "shop", Manifest: "staging.yml"}, want)
	if err != nil {
		t.Fatal(err)
	}
	if follow.Manifest != "staging.yml" {
		t.Fatalf("Manifest = %q, want staging.yml", follow.Manifest)
	}
}

func TestDeployWithoutFollowRemovesDeployKey(t *testing.T) {
	t.Setenv(strings.ToUpper(build.Name)+"_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	a := newApps(t.TempDir())
	if err := writeState(a.appFile("blog"), App{Current: 1, Follow: &Follow{Repo: "git@github.com:you/blog.git", Branch: "main"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.deployKey("blog"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	goLive(t, a, &deployRun{
		start:    protocol.DeployStart{App: "blog", Number: 2},
		dir:      a.deployDir("blog", 2),
		manifest: &preparedManifest{},
	})
	state, err := a.load("blog")
	if err != nil {
		t.Fatal(err)
	}
	if state.Follow != nil || exists(a.deployKey("blog")) {
		t.Fatalf("follow = %+v, key exists = %v", state.Follow, exists(a.deployKey("blog")))
	}
}

func prepareFrom(a *apps, d *deployRun, src string) error {
	manifest, name, err := readManifest(src, d.start.Manifest)
	if err != nil {
		return err
	}
	return a.prepareManifest(d, manifest, name)
}

func goLive(t *testing.T, a *apps, d *deployRun) {
	t.Helper()
	d.record = &recorder{}
	if err := os.MkdirAll(d.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeDeploy(t, d.dir, deployJSON{Schedule: &d.manifest.schedule})
	if err := a.markDeployLive(d, nil); err != nil {
		t.Fatalf("markDeployLive: %v", err)
	}
	if err := a.settleManifest(t.Context(), d.start.App, d.start.Number, nil); err != nil {
		t.Fatalf("settleManifest: %v", err)
	}
}

func TestMarkDeployLiveSavesTheManifestWithTheVersion(t *testing.T) {
	a := newApps(t.TempDir())
	if err := writeState(a.appFile("shop"), App{Current: 1, Domains: []Domain{{Domain: "old.example.com"}}}); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop", Number: 2},
		record:   &recorder{DeployRecord: DeployRecord{Commit: "aaa1111"}},
		networks: []Network{{Name: "shared"}},
		manifest: &preparedManifest{
			domains: []Domain{{Domain: "new.example.com"}},
			follow:  &Follow{Repo: "git@github.com:you/shop.git", Branch: "main"},
		},
	}
	if err := a.markDeployLive(d, map[string][]string{"web": {"shop-web-2"}}); err != nil {
		t.Fatal(err)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Current != 2 || !slices.Equal(state.Containers["web"], []string{"shop-web-2"}) {
		t.Fatalf("state = %+v, want v2 with its container", state)
	}
	if !slices.Equal(state.Domains, d.manifest.domains) || !slices.Equal(state.Networks, d.networks) || state.Follow == nil || state.Follow.Commit != "aaa1111" {
		t.Fatalf("state = %+v, want the domains, networks and follow of the manifest", state)
	}
}

func TestMarkDeployLiveWithoutManifestKeepsTheSettings(t *testing.T) {
	a := newApps(t.TempDir())
	domains := []Domain{{Domain: "shop.example.com"}}
	if err := writeState(a.appFile("shop"), App{Current: 1, Domains: domains, Follow: &Follow{Repo: "git@github.com:you/shop.git", Branch: "main"}}); err != nil {
		t.Fatal(err)
	}
	if err := a.markDeployLive(&deployRun{start: protocol.DeployStart{App: "shop", Number: 2}}, nil); err != nil {
		t.Fatal(err)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Current != 2 || !slices.Equal(state.Domains, domains) || state.Follow == nil {
		t.Fatalf("a restart or rollback changed the settings: %+v", state)
	}
}

func TestMarkDeployLiveRefusesADomainAnotherAppTookDuringTheBuild(t *testing.T) {
	a := newApps(t.TempDir())
	taken := []Domain{{Domain: "shop.example.com"}}
	if err := writeState(a.appFile("shop"), App{Current: 1, Domains: taken}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("copy"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{start: protocol.DeployStart{App: "copy", Number: 2}, manifest: &preparedManifest{domains: taken}, record: &recorder{}}
	if err := a.markDeployLive(d, nil); err == nil || !strings.Contains(err.Error(), "belongs to shop") {
		t.Fatalf("err = %v, want the domain refused", err)
	}
	if state, _ := a.load("copy"); state.Current != 1 || len(state.Domains) != 0 {
		t.Fatalf("a refused deploy changed the app: %+v", state)
	}
}

func TestRestoreSwapStateBringsBackTheManifestSettings(t *testing.T) {
	a, d := setupSwapFixture(t, map[string]any{}, map[string]any{}, protocol.Detected{Service: "web", Port: 8080}, App{Current: 1, Domains: []Domain{{Domain: "old.example.com"}}})
	before, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	d.record = &recorder{}
	d.manifest = &preparedManifest{domains: []Domain{{Domain: "new.example.com"}}, follow: &Follow{Repo: "git@github.com:you/shop.git", Branch: "main"}}
	if err := a.markDeployLive(d, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.restoreSwapState("shop", before); err != nil {
		t.Fatal(err)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Current != 1 || !slices.Equal(state.Domains, before.Domains) || state.Follow != nil {
		t.Fatalf("state = %+v, want the state of v1", state)
	}
}

func TestRecoverDeploysAppliesTheBackupScheduleOfALiveDeploy(t *testing.T) {
	t.Setenv(strings.ToUpper(build.Name)+"_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	detected := protocol.Detected{Service: "web", Port: 8080}
	a, d := setupSwapFixture(t, map[string]any{}, map[string]any{}, detected, App{Current: 2})
	writeDeploy(t, d.dir, deployJSON{
		Detected: detected,
		Deploy:   &DeployRecord{Number: 2, Status: deployRunning},
		Schedule: &Schedule{Every: "15m", Files: true},
	})
	fakeCommand(t, "docker", "exit 1\n")
	a.recoverDeploys(t.Context())
	server, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got := server.Backups.Apps["shop"]; got.Every != "15m" || !got.Files {
		t.Fatalf("schedule = %+v, want the one of the live deploy", got)
	}
}

func TestPruneNeverRemovesANetworkMoinDidNotMake(t *testing.T) {
	a := newApps(t.TempDir())
	bin := fakeCommand(t, "docker", `echo "$*" >> "$(dirname "$0")/calls"
case "$*" in
"network ls"*) echo "ours" ;;
esac
`)
	gone := a.pruneLocked(t.Context(), []Network{{Name: "shared"}, {Name: "ours"}})
	if !slices.Equal(gone, []string{"ours"}) {
		t.Fatalf("gone = %v, want only the network moin made", gone)
	}
	calls, err := os.ReadFile(filepath.Join(bin, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(calls), "network rm shared") {
		t.Fatalf("removed a network of the user:\n%s", calls)
	}
}

func TestFinishSkipsDomainsOfAServiceTheVersionDoesNotHave(t *testing.T) {
	var logged string
	d := &deployRun{
		start:       protocol.DeployStart{App: "shop", Number: 3, FromNumber: 1},
		composeJSON: filepath.Join(t.TempDir(), "compose.json"),
		config:      map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}},
		detected: protocol.Detected{
			Kind: "compose", Service: "web", Port: 8080,
			Domains:        []string{"shop.example.com"},
			ServiceDomains: map[string][]string{"api": {"api.example.com"}},
		},
		logf: func(format string, args ...any) { logged += fmt.Sprintf(format, args...) },
	}
	if err := finish(d); err != nil {
		t.Fatalf("a rollback to a version without the service api: %v", err)
	}
	if len(d.detected.ServiceDomains) != 0 || len(d.detected.Domains) != 1 {
		t.Fatalf("detected = %+v, want only the domain of web", d.detected)
	}
	if !strings.Contains(logged, "api.example.com") {
		t.Fatalf("log = %q, want the skipped domain named", logged)
	}
}

func sourceFile(t *testing.T, files map[string]string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "source.tar.gz")
	if err := os.WriteFile(file, tarball(t, files), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestFollowStartsWithTheFolderThatIsLive(t *testing.T) {
	inFolder := &preparedManifest{follow: &Follow{Repo: "git@example.com:ada/shop.git", Branch: "main", Path: "apps/web"}}
	if next := inFolder.followFrom(nil, "one", "tree"); next.Commit != "one" || next.Tree != "tree" {
		t.Fatalf("follow = %+v, want the commit and the tree of the folder", next)
	}
	atRoot := &preparedManifest{follow: &Follow{Repo: "git@example.com:ada/shop.git", Branch: "main"}}
	if next := atRoot.followFrom(nil, "one", "tree"); next.Tree != "" {
		t.Fatalf("follow = %+v, want every commit of the root deployed", next)
	}
}
