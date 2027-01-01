//go:build docker

package daemon

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

func resolveFiles(t *testing.T, manifest protocol.Manifest, files, env map[string]string) (*apps, string, map[string]any, protocol.Detected, error) {
	t.Helper()
	a := newApps(filepath.Join(t.TempDir(), "apps"))
	src := filepath.Join(a.deployDir("shop", 1), "src")
	for name, body := range files {
		full := filepath.Join(src, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.saveEnv("shop", func(e map[string]string) { maps.Copy(e, env) }); err != nil {
		t.Fatal(err)
	}
	if err := writeDeployEnv(filepath.Join(src, ".env"), filepath.Join(a.deployDir("shop", 1), ".env"), testCommit, ""); err != nil {
		t.Fatal(err)
	}
	config, detected, err := a.resolve(t.Context(), appSource{app: "shop", src: src, manifest: manifest, commit: testCommit})
	return a, src, config, detected, err
}

func resolvedService(t *testing.T, config map[string]any, name string) map[string]any {
	t.Helper()
	services, _ := config["services"].(map[string]any)
	service, ok := services[name].(map[string]any)
	if !ok {
		t.Fatalf("no service %s in %v", name, config)
	}
	return service
}

func TestResolveDockerfileIgnoresTheComposeOfTheComputer(t *testing.T) {
	manifest := protocol.Manifest{From: protocol.Source{Kind: protocol.BuildDockerfile, Value: "apps/web/Dockerfile"}, Volumes: protocol.Volumes{"./data:/app/data", "cache:/cache"}}
	a, src, config, detected, err := resolveFiles(t, manifest, map[string]string{
		"apps/web/Dockerfile": "FROM busybox\nEXPOSE 3000\n",
		"compose.yml":         "services:\n  only-local:\n    image: busybox\n    privileged: true\n",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	web := resolvedService(t, config, "web")
	build, _ := web["build"].(map[string]any)
	if build["context"] != src || build["dockerfile"] != "apps/web/Dockerfile" || detected.Port != 3000 || detected.Service != "web" {
		t.Fatalf("build = %v, detected = %+v", build, detected)
	}
	mounts, _ := web["volumes"].([]any)
	if len(mounts) != 2 {
		t.Fatalf("volumes = %v", mounts)
	}
	if source := mounts[0].(map[string]any)["source"]; source != filepath.Join(a.appDir("shop"), "volumes", "data") {
		t.Fatalf("./data is kept in %v, want it outside the deploy", source)
	}
	if source := mounts[1].(map[string]any)["source"]; source != "cache" {
		t.Fatalf("cache is %v", source)
	}
	if body, _ := os.ReadFile(filepath.Join(src, "compose.yml")); !strings.Contains(string(body), "only-local") {
		t.Fatal("the compose.yml of the commit was overwritten")
	}
}

func TestResolveNeverFallsBackToAnotherBuild(t *testing.T) {
	for name, manifest := range map[string]protocol.Manifest{
		"dockerfile": {From: protocol.Source{Kind: protocol.BuildDockerfile, Value: "Dockerfile"}, Volumes: protocol.Volumes{}},
		"compose":    {From: protocol.Source{Kind: protocol.BuildCompose, Value: "deploy/compose.yml"}},
	} {
		_, _, _, _, err := resolveFiles(t, manifest, map[string]string{"index.html": "hi", "compose.yml": "services: {}\n", "web/Dockerfile": "FROM busybox\n"}, nil)
		if err == nil || !strings.Contains(err.Error(), manifest.From.Value+" is not in the deployed commit") {
			t.Errorf("%s: err = %v, want the missing file named", name, err)
		}
	}
}

func TestResolveComposeInASubfolderWithTheServerEnv(t *testing.T) {
	compose := `services:
  web:
    image: ghcr.io/you/shop:${MOIN_COMMIT}
    ports: ["${PORT:-3000}:3000"]
    environment:
      DATABASE_URL: postgres://shop:${DB_PASSWORD}@db/shop
      LITERAL: stays
    env_file: ../.env
    volumes: [./uploads:/uploads]
  worker:
    image: ghcr.io/you/shop:${MOIN_COMMIT}
    env_file: [.env, worker.env]
`
	manifest := protocol.Manifest{From: protocol.Source{Kind: protocol.BuildCompose, Value: "deploy/compose.prod.yml"}}
	a, src, config, _, err := resolveFiles(t, manifest, map[string]string{"deploy/compose.prod.yml": compose, "deploy/worker.env": "Q=1\n"}, map[string]string{"DB_PASSWORD": "s3cret-value"})
	if err != nil {
		t.Fatal(err)
	}
	web, worker := resolvedService(t, config, "web"), resolvedService(t, config, "worker")
	if want := "ghcr.io/you/shop:" + testCommit; web["image"] != want || worker["image"] != want {
		t.Fatalf("images = %v and %v, want %s for both", web["image"], worker["image"], want)
	}
	environment, _ := web["environment"].(map[string]any)
	if environment["DATABASE_URL"] != "postgres://shop:${DB_PASSWORD}@db/shop" || environment["LITERAL"] != "stays" {
		t.Fatalf("environment = %v", environment)
	}
	if exists(filepath.Join(src, ".env")) || exists(filepath.Join(src, "deploy", ".env")) {
		t.Fatal("an empty .env stayed in the source and would land in the image")
	}
	files, _ := envFilePaths(worker)
	if !slices.Equal(files, []string{a.envFile("shop"), filepath.Join(src, "deploy", "worker.env")}) {
		t.Fatalf("env files of worker = %v", files)
	}
	if files, _ := envFilePaths(web); !slices.Equal(files, []string{a.envFile("shop")}) {
		t.Fatalf("env files of web = %v", files)
	}
	mounts, _ := web["volumes"].([]any)
	if source := mounts[0].(map[string]any)["source"]; source != filepath.Join(a.appDir("shop"), "volumes", "deploy", "uploads") {
		t.Fatalf("uploads are in %v", source)
	}
}

func TestResolveNamesEveryVariableTheServerLacks(t *testing.T) {
	compose := "services:\n  web:\n    image: busybox\n    environment:\n      A: ${STRIPE_KEY}\n      B: ${DB_PASSWORD}\n      C: ${WITH_DEFAULT:-x}\n      D: $${SHELL_ONLY}\n      E: ${FROM_COMMIT}\n"
	manifest := protocol.Manifest{From: protocol.Source{Kind: protocol.BuildCompose, Value: "compose.yml"}}
	files := map[string]string{"compose.yml": compose, ".env": "FROM_COMMIT=1\n"}
	_, _, _, _, err := resolveFiles(t, manifest, files, nil)
	if err == nil || !strings.Contains(err.Error(), "compose.yml needs DB_PASSWORD, STRIPE_KEY, which") {
		t.Fatalf("err = %v, want both variables named", err)
	}
	if _, _, _, _, err := resolveFiles(t, manifest, files, map[string]string{"STRIPE_KEY": "x", "DB_PASSWORD": ""}); err != nil {
		t.Fatalf("every variable is set: %v", err)
	}
}

func TestResolveRailpackBuildsThePlan(t *testing.T) {
	a := newApps(filepath.Join(t.TempDir(), "apps"))
	src := filepath.Join(a.deployDir("shop", 1), "src")
	bin := filepath.Join(filepath.Dir(a.dir), "bin")
	for _, dir := range []string{src, bin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\necho '{\"deploy\":{\"startCommand\":\"node s.js\"}}' > \"$4\"\necho '{\"success\":true,\"detectedProviders\":[\"node\"],\"resolvedPackages\":{\"node\":{\"resolvedVersion\":\"24.1.0\",\"source\":\"'$(cat \"$2/source\")'\"}}}' > \"$6\"\n"
	if err := os.WriteFile(filepath.Join(bin, "railpack-"+railpackVersion), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	resolve := func(source string) (map[string]any, protocol.Detected, error) {
		if err := os.WriteFile(filepath.Join(src, "source"), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		return a.resolve(t.Context(), appSource{app: "shop", src: src, manifest: protocol.Manifest{From: protocol.Source{Kind: protocol.BuildRailpack}, Volumes: protocol.Volumes{}}, commit: testCommit})
	}
	config, detected, err := resolve("package.json")
	if err != nil {
		t.Fatal(err)
	}
	build, _ := resolvedService(t, config, "web")["build"].(map[string]any)
	args, _ := build["args"].(map[string]any)
	if build["context"] != src || args["BUILDKIT_SYNTAX"] != railpackFrontend || !strings.Contains(detected.Builder, "node 24.1.0") || detected.Port != railpackPort {
		t.Fatalf("build = %v, detected = %+v", build, detected)
	}
	if _, _, err := resolve("railpack default"); err == nil || !strings.Contains(err.Error(), "railpack.json") {
		t.Fatalf("err = %v, want an open version refused", err)
	}
}

func TestResolveImageTakesItsPort(t *testing.T) {
	manifest := protocol.Manifest{From: protocol.Source{Kind: protocol.BuildImage, Value: "traefik/whoami:v1.10"}, Volumes: protocol.Volumes{"./data:/data"}}
	_, _, config, detected, err := resolveFiles(t, manifest, map[string]string{"Dockerfile": "FROM scratch\nEXPOSE 9999\n"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	web := resolvedService(t, config, "web")
	if web["image"] != manifest.ImageRef() || web["build"] != nil || detected.Port != 80 || detected.Image != manifest.ImageRef() {
		t.Fatalf("web = %v, detected = %+v", web, detected)
	}
}

func TestCommitImagesAreTheOnesTheDeployPulls(t *testing.T) {
	manifest := "app: shop\nserver: prod\nfrom:\n  compose: compose.yml\ndomains: []\nbackups: off\nfollow: off\n"
	tests := map[string]struct {
		compose string
		want    []string
	}{
		"env of the server and of the commit": {"services:\n  api:\n    image: ghcr.io/${OWNER}/api:$MOIN_COMMIT\n  db:\n    image: postgres:18\n  worker:\n    image: ${REGISTRY}/worker:${MOIN_COMMIT}\n", []string{"ghcr.io/you/api:" + testCommit, "ghcr.io/me/worker:" + testCommit}},
		"a default in the name":               {"services:\n  web:\n    image: ${OTHER:-ghcr.io/you}/shop:${MOIN_COMMIT}\n", []string{"ghcr.io/you/shop:" + testCommit}},
		"built on the server":                 {"services:\n  web:\n    build: .\n    image: shop:${MOIN_COMMIT}\n", nil},
		"a variable nobody set":               {"services:\n  web:\n    image: ${MISSING}/shop:${MOIN_COMMIT}\n", nil},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			a := newApps(filepath.Join(t.TempDir(), "apps"))
			if _, err := a.saveEnv("shop", func(env map[string]string) { env["OWNER"] = "you" }); err != nil {
				t.Fatal(err)
			}
			repo := newTestRepo(t)
			repo.write("moin.yml", manifest)
			repo.write("compose.yml", test.compose)
			repo.write(".env", "REGISTRY=ghcr.io/me\n")
			repo.commit("one")
			archive := filepath.Join(t.TempDir(), "source.tar.gz")
			repo.git("archive", "--format=tar.gz", "--output="+archive, "HEAD")
			got := a.commitImages(t.Context(), protocol.DeployStart{App: "shop", SourceFile: archive}, testCommit)
			if !slices.Equal(got, test.want) {
				t.Fatalf("images = %v, want %v", got, test.want)
			}
		})
	}
}
