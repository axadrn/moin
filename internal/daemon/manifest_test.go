package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

func TestSyncManifestAppliesDomainsBackupsAndFollow(t *testing.T) {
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
	if err := a.syncManifest(t.Context(), d, src); err != nil {
		t.Fatalf("syncManifest: %v", err)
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
	if err := a.syncManifest(t.Context(), d, src); err != nil {
		t.Fatalf("syncManifest clear: %v", err)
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
}

func TestSyncManifestRejectsDomainOwnedByAnotherApp(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := a.addDomain("blog", Domain{Domain: "taken.example.com"}); err != nil {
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
	err := a.syncManifest(t.Context(), d, src)
	if err == nil || !strings.Contains(err.Error(), "belongs to blog already") {
		t.Fatalf("err = %v, want domain collision error", err)
	}
}

func TestSyncManifestRejectsAppMismatch(t *testing.T) {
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
	err := a.syncManifest(t.Context(), d, src)
	if err == nil || !strings.Contains(err.Error(), `names app "other"`) {
		t.Fatalf("err = %v, want app mismatch error", err)
	}
}

func TestResolveRejectsManifestVolumesWithComposeFile(t *testing.T) {
	a := newApps(t.TempDir())
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "compose.yml"), []byte("services:\n  web:\n    image: nginx:alpine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, manifestFileName()), []byte("app: shop\nserver: prod-01\nvolumes:\n  - /app/db\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := a.resolve(t.Context(), "shop", src, "")
	if err == nil || !strings.Contains(err.Error(), "only for apps without compose.yml") {
		t.Fatalf("err = %v, want compose conflict error", err)
	}
}

func TestGenerateComposeIncludesExplicitManifestVolumes(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "Dockerfile"), []byte("FROM alpine\nEXPOSE 3000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	kind, err := generate(src, "shop", []string{"/app/db", "/uploads"})
	if err != nil || kind != "dockerfile" {
		t.Fatalf("generate = (%q, %v)", kind, err)
	}
	body, err := os.ReadFile(filepath.Join(src, "compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if !strings.Contains(text, "./vol-app-db:/app/db") || !strings.Contains(text, "./vol-uploads:/uploads") {
		t.Fatalf("unexpected generated compose.yml:\n%s", text)
	}
}
