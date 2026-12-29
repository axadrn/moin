package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/axadrn/moin/protocol"
)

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

func TestFinishGivesAppEnvToTheServiceMoinWrote(t *testing.T) {
	a := newApps(t.TempDir())
	config := map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}}
	out := runFinishForTest(t, a, "shop", config, protocol.Detected{Kind: "dockerfile", Service: "web"}, nil, protocol.DeployStart{}, nil)
	if got := serviceEnvFiles(t, out, "web"); !slices.Equal(got, []string{a.envFile("shop")}) {
		t.Errorf("env_file = %v, want the app's env file", got)
	}
}
