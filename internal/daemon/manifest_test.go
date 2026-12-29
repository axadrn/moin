package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

func TestPrepareAndCommitManifestIsTwoPhaseAtomic(t *testing.T) {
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
follow:
  image: ghcr.io/me/shop:main
`
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}, "api": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	if err := a.prepareManifest(d, src); err != nil {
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

	if err := a.commitManifest(t.Context(), d); err != nil {
		t.Fatalf("commitManifest: %v", err)
	}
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
	if !ok || f.Image != "ghcr.io/me/shop:main" {
		t.Fatalf("follow = %+v, ok=%v", f, ok)
	}

	manifest2 := `app: shop
server: prod-01
backups: off
`
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest2), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.prepareManifest(d, src); err != nil {
		t.Fatalf("prepareManifest clear: %v", err)
	}
	if err := a.commitManifest(t.Context(), d); err != nil {
		t.Fatalf("commitManifest clear: %v", err)
	}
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
	staging := "app: shop-staging\nserver: staging\ndomains:\n  - staging.example.com\n"
	if err := os.WriteFile(filepath.Join(src, "staging.yml"), []byte(staging), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte("app: shop\nserver: prod\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop-staging", Manifest: "staging.yml"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	if err := a.prepareManifest(d, src); err != nil {
		t.Fatalf("prepareManifest custom file: %v", err)
	}
	if len(d.manifest.domains) != 1 || d.manifest.domains[0].Domain != "staging.example.com" {
		t.Fatalf("custom manifest domains = %+v", d.manifest.domains)
	}

	d.start.Manifest = "../escape.yml"
	if err := a.prepareManifest(d, src); err == nil || !strings.Contains(err.Error(), "inside the repository") {
		t.Fatalf("expected traversal rejection, got %v", err)
	}
}

func TestPrepareManifestFollowDefaultsToMonorepoFolder(t *testing.T) {
	a := newApps(t.TempDir())
	src := t.TempDir()
	manifest := "app: web\nserver: prod\nfollow:\n  repo: git@github.com:me/mono.git\n  branch: main\n"
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "web", Folder: "apps/web"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	if err := a.prepareManifest(d, src); err != nil {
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
	manifest := "app: shop\nserver: prod-01\ndomains:\n  - taken.example.com\n"
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	err := a.prepareManifest(d, src)
	if err == nil || !strings.Contains(err.Error(), "belongs to blog already") {
		t.Fatalf("err = %v, want domain collision error", err)
	}
}

func TestPrepareManifestRejectsAppMismatch(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	src := t.TempDir()
	manifest := "app: other\nserver: prod-01\n"
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	err := a.prepareManifest(d, src)
	if err == nil || !strings.Contains(err.Error(), `names app "other"`) {
		t.Fatalf("err = %v, want app mismatch error", err)
	}
}

func TestPrepareManifestNeedsTheFileInTheCommit(t *testing.T) {
	a := newApps(t.TempDir())
	d := &deployRun{start: protocol.DeployStart{App: "shop"}}
	if err := a.prepareManifest(d, t.TempDir()); err == nil || !strings.Contains(err.Error(), "is not in the deployed commit") {
		t.Fatalf("err = %v, want missing manifest error", err)
	}
}

func TestPrepareManifestKnowsNetworksBeforeTheFirstStart(t *testing.T) {
	a := newApps(t.TempDir())
	src := t.TempDir()
	manifest := "app: shop\nserver: prod\nnetworks:\n  - shared\n"
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:    protocol.DeployStart{App: "shop"},
		config:   map[string]any{"services": map[string]any{"web": map[string]any{}}},
		detected: protocol.Detected{Service: "web", Port: 8080},
	}
	if err := a.prepareManifest(d, src); err != nil {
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
		{Image: "--privileged"},
		{Image: "ghcr.io/you/shop:main; rm -rf /"},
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

func TestCommitManifestFollowRemovesDeployKey(t *testing.T) {
	a := newApps(t.TempDir())
	if err := writeState(a.appFile("blog"), App{Current: 1, Follow: &Follow{Repo: "git@github.com:you/blog.git", Branch: "main"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.deployKey("blog"), []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.commitManifestFollow("blog", nil); err != nil {
		t.Fatal(err)
	}
	state, err := a.load("blog")
	if err != nil {
		t.Fatal(err)
	}
	if state.Follow != nil || exists(a.deployKey("blog")) {
		t.Fatalf("follow = %+v, key exists = %v", state.Follow, exists(a.deployKey("blog")))
	}
}
