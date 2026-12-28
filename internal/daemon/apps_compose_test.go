package daemon

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/protocol"
	"gopkg.in/yaml.v3"
)

func loadCatalogConfigForTest(t *testing.T, slug string) map[string]any {
	t.Helper()
	raw, ok := catalog.Compose(slug)
	if !ok {
		t.Fatalf("missing catalog app %s", slug)
	}
	text := strings.ReplaceAll(string(raw), "${VERSION}", "v1.0.0")
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("%s compose.yml: %v", slug, err)
	}
	services, _ := parsed["services"].(map[string]any)
	for _, item := range services {
		service, _ := item.(map[string]any)
		delete(service, "volumes")
	}
	return parsed
}

func runFinishForTest(t *testing.T, a *apps, app string, config map[string]any, detected protocol.Detected, record *recorder, start protocol.DeployStart, running map[string]string) map[string]any {
	t.Helper()
	start.App = app
	if start.Number == 0 {
		start.Number = 1
	}
	dir := a.deployDir(app, start.Number)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	d := &deployRun{
		start:       start,
		dir:         dir,
		composeJSON: filepath.Join(dir, "compose.json"),
		config:      config,
		detected:    detected,
		running:     running,
		envFile:     a.envFile(app),
		env:         map[string]string{},
		record:      record,
	}
	if err := finish(d); err != nil {
		t.Fatalf("finish: %v", err)
	}
	out, err := readJSON(d.composeJSON)
	if err != nil {
		t.Fatalf("read compose.json: %v", err)
	}
	return out
}

func serviceEnvFiles(t *testing.T, config map[string]any, name string) []string {
	t.Helper()
	services, _ := config["services"].(map[string]any)
	service, _ := services[name].(map[string]any)
	paths, ok := envFilePaths(service)
	if !ok {
		t.Fatalf("service %s has non-list env_file: %#v", name, service["env_file"])
	}
	return paths
}

func TestFinishAttachesAppEnvToCatalogWorkers(t *testing.T) {
	a := newApps(t.TempDir())
	config := map[string]any{
		"services": map[string]any{
			"web":    map[string]any{"image": "ghcr.io/example/app:v1.0.0"},
			"worker": map[string]any{"image": "ghcr.io/example/app:v1.0.0"},
			"redis":  map[string]any{"image": "redis:8"},
			"db":     map[string]any{"image": "postgres:17"},
		},
	}
	detected := protocol.Detected{Kind: "compose", Service: "web", Port: 3000}
	record := &recorder{DeployRecord: DeployRecord{Catalog: "infisical"}}
	out := runFinishForTest(t, a, "infisical", config, detected, record, protocol.DeployStart{Catalog: "infisical"}, nil)

	wantEnv := a.envFile("infisical")
	for _, appService := range []string{"web", "worker"} {
		if got := serviceEnvFiles(t, out, appService); !slices.Equal(got, []string{wantEnv}) {
			t.Errorf("service %s env_file = %v, want [%s]", appService, got, wantEnv)
		}
	}
	for _, helperService := range []string{"redis", "db"} {
		if got := serviceEnvFiles(t, out, helperService); len(got) != 0 {
			t.Errorf("service %s leaked app.env: %v", helperService, got)
		}
	}
	room := appRoom{
		dataDir:    resolved(filepath.Join(a.appDir("infisical"), "volumes")),
		deploysDir: resolved(a.deploysDir("infisical")),
		project:    "infisical",
		envFile:    wantEnv,
	}
	if reason := room.check(out); reason != "" {
		t.Errorf("failed appRoom.check: %s", reason)
	}
}

func TestFinishCatalogNeverLeaksAppEnvToHelperServices(t *testing.T) {
	folders, err := fs.ReadDir(catalog.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range folders {
		slug := folder.Name()
		a := newApps(t.TempDir())
		config := loadCatalogConfigForTest(t, slug)
		services, _ := config["services"].(map[string]any)
		main := mainService(services)
		mainImage := servicePlainImage(services[main])
		detected := protocol.Detected{Kind: "compose", Service: main, Port: 8080}
		record := &recorder{DeployRecord: DeployRecord{Catalog: slug}}
		out := runFinishForTest(t, a, slug, config, detected, record, protocol.DeployStart{Catalog: slug}, nil)

		wantEnv := a.envFile(slug)
		for name := range services {
			got := serviceEnvFiles(t, out, name)
			wantAttached := name == main || (mainImage != "" && servicePlainImage(services[name]) == mainImage)
			if wantAttached && !slices.Contains(got, wantEnv) {
				t.Errorf("%s/%s: missing %s in env_file %v", slug, name, wantEnv, got)
			}
			if !wantAttached && len(got) > 0 {
				t.Errorf("%s/%s: helper service received env_file %v", slug, name, got)
			}
		}
	}
}

func TestFinishCatalogWorkerKeepsEnvOnImageOverrideAndRestart(t *testing.T) {
	a := newApps(t.TempDir())
	config := map[string]any{
		"services": map[string]any{
			"web":    map[string]any{"image": "ghcr.io/example/app:v1.0.0"},
			"worker": map[string]any{"image": "ghcr.io/example/app:v1.0.0"},
			"redis":  map[string]any{"image": "redis:8"},
			"db":     map[string]any{"image": "postgres:17"},
		},
	}
	detected := protocol.Detected{Kind: "compose", Service: "web", Port: 3000}
	record := &recorder{DeployRecord: DeployRecord{Catalog: "infisical"}}
	start := protocol.DeployStart{Image: "ghcr.io/fork/app:v2"}
	running := map[string]string{
		"web":    "ghcr.io/example/app:v1.0.0@sha256:1111",
		"worker": "ghcr.io/example/app:v1.0.0@sha256:1111",
		"redis":  "redis:8@sha256:2222",
		"db":     "postgres:17@sha256:3333",
	}
	out := runFinishForTest(t, a, "infisical", config, detected, record, start, running)

	wantEnv := a.envFile("infisical")
	for _, appService := range []string{"web", "worker"} {
		if got := serviceEnvFiles(t, out, appService); !slices.Equal(got, []string{wantEnv}) {
			t.Errorf("%s env_file = %v, want [%s]", appService, got, wantEnv)
		}
	}
	for _, helperService := range []string{"redis", "db"} {
		if got := serviceEnvFiles(t, out, helperService); len(got) != 0 {
			t.Errorf("%s leaked app.env: %v", helperService, got)
		}
	}
}

func TestFinishUserComposeDoesNotInjectAppEnv(t *testing.T) {
	a := newApps(t.TempDir())
	config := map[string]any{
		"services": map[string]any{
			"web": map[string]any{
				"image": "ghcr.io/me/shop:v1",
			},
			"worker": map[string]any{
				"image":    "ghcr.io/me/shop:v1",
				"env_file": []any{"/tmp/src/worker.env"},
			},
			"db": map[string]any{
				"image": "postgres:17",
			},
		},
	}
	detected := protocol.Detected{Kind: "compose", Service: "web", Port: 8080}
	out := runFinishForTest(t, a, "shop", config, detected, nil, protocol.DeployStart{}, nil)

	if got := serviceEnvFiles(t, out, "web"); len(got) != 0 {
		t.Errorf("user compose web got unexpected env_file %v", got)
	}
	if got := serviceEnvFiles(t, out, "worker"); !slices.Equal(got, []string{"/tmp/src/worker.env"}) {
		t.Errorf("user compose worker env_file = %v, want [/tmp/src/worker.env]", got)
	}
	if got := serviceEnvFiles(t, out, "db"); len(got) != 0 {
		t.Errorf("user compose db got unexpected env_file %v", got)
	}
}

func TestFinishPreservesExistingEnvFilesOnMadeByMoin(t *testing.T) {
	a := newApps(t.TempDir())
	envPath := a.envFile("shop")
	config := map[string]any{
		"services": map[string]any{
			"web": map[string]any{
				"image":    "ghcr.io/me/shop:v1",
				"env_file": []any{"/tmp/src/defaults.env"},
			},
			"worker": map[string]any{
				"image":    "ghcr.io/me/shop:v1",
				"env_file": []any{envPath},
			},
		},
	}
	detected := protocol.Detected{Kind: "compose", Service: "web", Port: 8080}
	record := &recorder{DeployRecord: DeployRecord{Catalog: "shop"}}
	out := runFinishForTest(t, a, "shop", config, detected, record, protocol.DeployStart{Catalog: "shop"}, nil)

	if got := serviceEnvFiles(t, out, "web"); !slices.Equal(got, []string{"/tmp/src/defaults.env", envPath}) {
		t.Errorf("web env_file = %v, want [/tmp/src/defaults.env %s]", got, envPath)
	}
	if got := serviceEnvFiles(t, out, "worker"); !slices.Equal(got, []string{envPath}) {
		t.Errorf("worker env_file = %v, want [%s] without duplicates", got, envPath)
	}
}
