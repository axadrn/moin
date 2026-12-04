package daemon

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/axadrn/moin/protocol"
)

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	for name, body := range files {
		err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = archive.Write([]byte(body))
	}
	archive.Close()
	compressed.Close()
	return out.Bytes()
}

func TestUnpackRefusesPathsOutsideTheSource(t *testing.T) {
	for _, name := range []string{"../evil", "a/../../evil", "/etc/evil"} {
		dir := t.TempDir()
		err := unpack(bytes.NewReader(tarball(t, map[string]string{name: "x"})), filepath.Join(dir, "src"))
		if name == "/etc/evil" {
			// An absolute name lands inside the source directory.
			if _, statErr := os.Stat(filepath.Join(dir, "src", "etc", "evil")); err != nil || statErr != nil {
				t.Fatalf("%s: err = %v, stat = %v", name, err, statErr)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "leaves the source directory") {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

func TestGenerateFindsTheMainPackage(t *testing.T) {
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "go.mod"), []byte("module x\n\ngo 1.26.3\n"), 0o644)
	os.MkdirAll(filepath.Join(src, "cmd", "web"), 0o755)
	os.WriteFile(filepath.Join(src, "cmd", "web", "main.go"), []byte("package main\n"), 0o644)
	kind, err := generate(src, "shop")
	if err != nil || kind != "go" {
		t.Fatalf("generate = %q, %v", kind, err)
	}
	// The Dockerfile moin writes lives in the compose file, so every
	// release built from this source keeps it.
	if _, err := os.Stat(filepath.Join(src, "Dockerfile")); err == nil {
		t.Fatal("generate wrote a Dockerfile into the source")
	}
	body, _ := os.ReadFile(composePath(src))
	var compose struct {
		Services map[string]struct {
			Build struct {
				Context    string `yaml:"context"`
				Dockerfile string `yaml:"dockerfile_inline"`
			} `yaml:"build"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(body, &compose); err != nil {
		t.Fatal(err)
	}
	build := compose.Services["web"].Build
	if build.Context != "." || build.Dockerfile != goDockerfile(src, []byte("module x\n\ngo 1.26.3\n")) || !strings.Contains(build.Dockerfile, "go build -o /app ./cmd/web") {
		t.Fatalf("compose.yml:\n%s", body)
	}
}

// TestGenerateOrder: compose.yml wins, then a Dockerfile, then a Go module,
// and anything else builds with Railpack, from the plan next to src.
func TestGenerateOrder(t *testing.T) {
	for _, test := range []struct {
		files map[string]string
		kind  string
	}{
		{map[string]string{"Dockerfile": "FROM scratch\nEXPOSE 3000\n", "go.mod": "module x\n", "package.json": "{}"}, "dockerfile"},
		{map[string]string{"go.mod": "module x\n\ngo 1.26\n", "main.go": "package main\n", "package.json": "{}"}, "go"},
		{map[string]string{"package.json": `{"scripts":{"start":"node server.js"}}`}, "railpack"},
		{map[string]string{"requirements.txt": "flask\n"}, "railpack"},
	} {
		src := filepath.Join(t.TempDir(), "src")
		os.MkdirAll(src, 0o755)
		for name, body := range test.files {
			os.WriteFile(filepath.Join(src, name), []byte(body), 0o644)
		}
		kind, err := generate(src, "shop")
		if err != nil || kind != test.kind {
			t.Fatalf("%v: generate = %q, %v; want %s", test.files, kind, err, test.kind)
		}
		compose, _ := os.ReadFile(composePath(src))
		if kind == "railpack" {
			for _, want := range []string{"dockerfile: ../railpack-plan.json", "BUILDKIT_SYNTAX: " + railpackFrontend, "cache-key: moin-shop", `PORT: "8080"`, "./data:/data"} {
				if !strings.Contains(string(compose), want) {
					t.Errorf("railpack compose lacks %q:\n%s", want, compose)
				}
			}
		} else if strings.Contains(string(compose), "railpack") {
			t.Errorf("%s compose names railpack:\n%s", kind, compose)
		}
	}
}

// The main service comes from Docker's own fields: the only service, else
// the only one moin builds, else web. Its port: ports, expose, env PORT,
// the Dockerfile's EXPOSE, else 8080.
func TestMainServiceAndPort(t *testing.T) {
	for _, test := range []struct {
		services map[string]any
		want     string
	}{
		{map[string]any{"app": map[string]any{"image": "x"}}, "app"},
		{map[string]any{"app": map[string]any{"build": "."}, "redis": map[string]any{"image": "redis"}}, "app"},
		{map[string]any{"web": map[string]any{"image": "x"}, "redis": map[string]any{"image": "redis"}}, "web"},
		{map[string]any{"app": map[string]any{"image": "x"}, "redis": map[string]any{"image": "redis"}}, ""},
		{map[string]any{"app": map[string]any{"build": "."}, "api": map[string]any{"build": "./api"}}, ""},
	} {
		if got := mainService(test.services); got != test.want {
			t.Errorf("main service of %v = %q, want %q", test.services, got, test.want)
		}
	}
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "Dockerfile"), []byte("FROM scratch\nEXPOSE 4000\n"), 0o644)
	for _, test := range []struct {
		service map[string]any
		want    int
	}{
		{map[string]any{"ports": []any{map[string]any{"target": float64(3000)}}, "expose": []any{"9000"}}, 3000},
		{map[string]any{"expose": []any{"9000/tcp"}, "environment": map[string]any{"PORT": "5000"}}, 9000},
		{map[string]any{"environment": map[string]any{"PORT": "5000"}}, 5000},
		{map[string]any{}, 4000},
	} {
		if got := servicePort(src, test.service); got != test.want {
			t.Errorf("port of %v = %d, want %d", test.service, got, test.want)
		}
	}
	if got := servicePort("", map[string]any{}); got != 8080 {
		t.Errorf("port without anything = %d, want 8080", got)
	}
}

func TestSQLiteFiles(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755)
	header := make([]byte, 100)
	copy(header, "SQLite format 3\x00\x10\x00")
	os.WriteFile(filepath.Join(dir, "a", "b", "app.db"), header, 0o644)
	os.WriteFile(filepath.Join(dir, "notes.db"), []byte("not a database"), 0o644)
	os.WriteFile(filepath.Join(dir, "stub.db"), []byte("SQLite format 3\x00"), 0o644)
	os.MkdirAll(filepath.Join(dir, ".moin-copy-123"), 0o755)
	os.WriteFile(filepath.Join(dir, ".moin-copy-123", "copy.db"), header, 0o644)
	os.WriteFile(filepath.Join(dir, "a", "b", "app.db.moin-before-20261107T140000Z"), header, 0o644)
	os.WriteFile(filepath.Join(dir, "a", "b", "app.db.moin-restore"), header, 0o644)
	files := sqliteFiles(dir)
	if len(files) != 1 || !strings.HasSuffix(files[0], "app.db") {
		t.Fatalf("files = %v", files)
	}
}

func TestFinishImageDeployKeepsTheOtherImages(t *testing.T) {
	base := map[string]any{"services": map[string]any{
		"web":    map[string]any{"build": map[string]any{"context": "."}},
		"worker": map[string]any{"build": map[string]any{"context": "."}},
		"redis":  map[string]any{"image": "redis:7"},
	}}
	file := filepath.Join(t.TempDir(), "compose.json")
	start := protocol.DeployStart{App: "blog", Number: 4, Image: "ghcr.io/me/blog:abc"}
	running := map[string]string{"web": "ghcr.io/me/blog:old", "worker": "moin-blog-worker:3", "redis": "redis:7"}
	env := map[string]string{"KEY": "a$b"}
	err := finish(&release{start: start, config: base, detected: protocol.Detected{Kind: "compose", Service: "web"}, running: running, composeJSON: file, envFile: "/state/apps/blog/app.env", env: env})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(file)
	var config struct {
		Services map[string]struct {
			Build   any      `json:"build"`
			Image   string   `json:"image"`
			EnvFile []string `json:"env_file"`
			Restart string   `json:"restart"`
		} `json:"services"`
	}
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "a$b") {
		t.Fatalf("compose.json holds an env value:\n%s", body)
	}
	web, worker, redis := config.Services["web"], config.Services["worker"], config.Services["redis"]
	if web.Image != "ghcr.io/me/blog:abc" || web.Build != nil || web.EnvFile != nil {
		t.Fatalf("web = %+v", web)
	}
	if worker.Image != "moin-blog-worker:3" || worker.Build != nil || worker.EnvFile != nil {
		t.Fatalf("worker = %+v", worker)
	}
	if redis.Image != "redis:7" || redis.EnvFile != nil || redis.Restart != "unless-stopped" {
		t.Fatalf("redis = %+v", redis)
	}
	if builds(base) != true {
		t.Fatal("finish changed the base")
	}
}

// A service of your own compose.yml gets the env it names, like in plain
// Docker Compose. The main service of a compose file moin made, for a repo
// without one or from the catalog, reads the whole env file, and the PORT
// moin set stays.
func TestFinishEnv(t *testing.T) {
	for _, kind := range []string{"compose", "dockerfile", "railpack", "image", "catalog"} {
		base := map[string]any{"services": map[string]any{
			"web": map[string]any{"image": "shop:1", "environment": map[string]any{"PORT": "8080", "KEY": "${KEY}"}},
		}}
		file := filepath.Join(t.TempDir(), "compose.json")
		start := protocol.DeployStart{App: "shop", Number: 2}
		release := &release{start: start, config: base, detected: protocol.Detected{Kind: kind, Service: "web"}, composeJSON: file, envFile: "/state/apps/shop/app.env", env: map[string]string{"KEY": "k3y-value", "PORT": "3000"}}
		if kind == "catalog" {
			// A catalog app's compose file is a compose.yml, from the catalog.
			release.detected.Kind = "compose"
			release.record = &recorder{DeployRecord: DeployRecord{Catalog: "umami"}}
		}
		err := finish(release)
		if err != nil {
			t.Fatal(err)
		}
		var config struct {
			Services map[string]struct {
				Environment map[string]string `json:"environment"`
				EnvFile     []string          `json:"env_file"`
			} `json:"services"`
		}
		body, _ := os.ReadFile(file)
		if err := json.Unmarshal(body, &config); err != nil {
			t.Fatal(err)
		}
		web := config.Services["web"]
		if web.Environment["PORT"] != "8080" || web.Environment["KEY"] != "${KEY}" {
			t.Errorf("%s: environment = %v", kind, web.Environment)
		}
		want := []string{"/state/apps/shop/app.env"}
		if kind == "compose" {
			want = nil
		}
		if !slices.Equal(web.EnvFile, want) {
			t.Errorf("%s: env_file = %v, want %v", kind, web.EnvFile, want)
		}
	}
}

// A restart after docker image prune builds the gone image again from the
// kept source instead of pulling it; with the source gone too it says what
// to do.
func TestRestartRebuildsMissingImages(t *testing.T) {
	bin := t.TempDir()
	// A docker that has every image but moin-blog-web:3.
	script := "#!/bin/sh\ncase \"$*\" in\n*moin-blog-web:3*) exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	source := t.TempDir()
	base := map[string]any{"services": map[string]any{
		"web":    map[string]any{"build": map[string]any{"context": source}},
		"worker": map[string]any{"build": map[string]any{"context": source}},
	}}
	running := map[string]string{"web": "moin-blog-web:3", "worker": "moin-blog-worker:3"}
	var lines []string
	logf := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	a := &apps{}
	if err := a.rebuildMissing(context.Background(), &release{config: base, running: running, detected: protocol.Detected{Service: "web"}, logf: logf}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "compose.json")
	if err := finish(&release{start: protocol.DeployStart{App: "blog", Number: 5}, config: base, detected: protocol.Detected{Service: "web"}, running: running, composeJSON: file}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(file)
	var config struct {
		Services map[string]struct {
			Build any    `json:"build"`
			Image string `json:"image"`
		} `json:"services"`
	}
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	web, worker := config.Services["web"], config.Services["worker"]
	if web.Image != "moin-blog-web:5" || web.Build == nil || worker.Image != "moin-blog-worker:3" || worker.Build != nil {
		t.Fatalf("web = %+v, worker = %+v", web, worker)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "building it again") {
		t.Fatalf("log = %q", lines)
	}

	gone := map[string]any{"services": map[string]any{"web": map[string]any{"build": map[string]any{"context": filepath.Join(source, "gone")}}}}
	err := a.rebuildMissing(context.Background(), &release{config: gone, running: map[string]string{"web": "moin-blog-web:3"}, detected: protocol.Detected{Service: "web"}, logf: logf})
	if err == nil || !strings.Contains(err.Error(), "deploy again with moin deploy") {
		t.Fatalf("err = %v", err)
	}
}

// fakeDocker puts a docker first on PATH that writes each call to a log
// and gives every image the ID sha256 of its name, but ghcr.io/me/api:main
// until something pulled it. It returns the log.
func fakeDocker(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	script := `#!/bin/sh
echo "$*" >> ` + log + `
for last; do :; done
case "$*" in
image\ inspect*)
	if [ "$last" = ghcr.io/me/api:main ] && ! grep -q " pull " ` + log + `; then exit 1; fi
	echo "sha256:$(printf %s "$last" | sha256sum | cut -c1-64)" ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// pinOf is the pin fakeDocker's image gets: moin-blog and the start of
// its ID.
func pinOf(image string) string {
	sum := sha256.Sum256([]byte(image))
	return "moin-blog:" + hex.EncodeToString(sum[:])[:12]
}

// Every service that does not build here runs its image by its content,
// pulled first when it is not on the server or says pull_policy: always.
// The main image a deploy brought and the built one stay, and base.json
// keeps the tags.
func TestPinImagesPinsEveryService(t *testing.T) {
	calls := fakeDocker(t)
	base := map[string]any{"services": map[string]any{
		"web":    map[string]any{"image": "ghcr.io/me/blog:main"},
		"worker": map[string]any{"build": map[string]any{"context": "."}},
		"api":    map[string]any{"image": "ghcr.io/me/api:main"},
		"db":     map[string]any{"image": "postgres:17"},
		"cache":  map[string]any{"image": "redis:8", "pull_policy": "always"},
	}}
	a := newApps(t.TempDir())
	release := &release{start: protocol.DeployStart{App: "blog", Number: 2, Image: "moin-blog:0a1b2c3d4e5f"}, config: base,
		detected: protocol.Detected{Kind: "compose", Service: "web"}, composeJSON: filepath.Join(t.TempDir(), "compose.json"), logf: t.Logf}
	if err := finish(release); err != nil {
		t.Fatal(err)
	}
	if err := a.pinImages(context.Background(), release); err != nil {
		t.Fatal(err)
	}
	images := imagesIn(release.composeJSON)
	want := map[string]string{"web": "moin-blog:0a1b2c3d4e5f", "worker": "moin-blog-worker:2", "api": pinOf("ghcr.io/me/api:main"), "db": pinOf("postgres:17"), "cache": pinOf("redis:8")}
	if !reflect.DeepEqual(images, want) {
		t.Errorf("images %v, want %v", images, want)
	}
	if body, _ := os.ReadFile(release.composeJSON); strings.Contains(string(body), "pull_policy") {
		t.Errorf("a pinned image still pulls:\n%s", body)
	}
	log, _ := os.ReadFile(calls)
	if !strings.Contains(string(log), "pull api cache\n") || strings.Count(string(log), " pull ") != 1 {
		t.Errorf("pulled other than api and cache:\n%s", log)
	}
	if db, _ := base["services"].(map[string]any)["db"].(map[string]any); db["image"] != "postgres:17" {
		t.Errorf("the base lost its tag: %v", db)
	}
}

// A restart and a rollback run the images of the release they start from,
// pulled and pinned already: no pull, no new pin.
func TestRestartKeepsThePins(t *testing.T) {
	calls := fakeDocker(t)
	base := map[string]any{"services": map[string]any{
		"web":    map[string]any{"build": map[string]any{"context": "."}},
		"api":    map[string]any{"image": "ghcr.io/me/api:main", "pull_policy": "always"},
		"db":     map[string]any{"image": "postgres:17"},
		"new-db": map[string]any{"image": "postgres:18"},
	}}
	running := map[string]string{"web": "moin-blog-web:3", "api": "moin-blog:111111111111", "db": "moin-blog:222222222222"}
	a := newApps(t.TempDir())
	release := &release{start: protocol.DeployStart{App: "blog", Number: 5}, config: base, running: running,
		detected: protocol.Detected{Kind: "compose", Service: "web"}, composeJSON: filepath.Join(t.TempDir(), "compose.json"), logf: t.Logf}
	if err := finish(release); err != nil {
		t.Fatal(err)
	}
	if err := a.pinImages(context.Background(), release); err != nil {
		t.Fatal(err)
	}
	// A service the release before did not have gets its image pinned.
	want := map[string]string{"web": "moin-blog-web:3", "api": "moin-blog:111111111111", "db": "moin-blog:222222222222", "new-db": pinOf("postgres:18")}
	if images := imagesIn(release.composeJSON); !reflect.DeepEqual(images, want) {
		t.Errorf("images %v, want %v", images, want)
	}
	if log, _ := os.ReadFile(calls); strings.Contains(string(log), " pull ") || strings.Count(string(log), "tag ") != 1 {
		t.Errorf("docker calls:\n%s", log)
	}
}

// Every service keeps its logs small, unless it sets its own logging.
func TestFinishRotatesLogs(t *testing.T) {
	own := map[string]any{"driver": "local"}
	base := map[string]any{"services": map[string]any{
		"web": map[string]any{"image": "nginx"},
		"db":  map[string]any{"image": "postgres:17", "logging": own},
	}}
	file := filepath.Join(t.TempDir(), "compose.json")
	if err := finish(&release{start: protocol.DeployStart{App: "blog", Number: 1}, config: base, detected: protocol.Detected{Service: "web"}, composeJSON: file}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(file)
	var config struct {
		Services map[string]struct {
			Logging map[string]any `json:"logging"`
		} `json:"services"`
	}
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	web, db := config.Services["web"].Logging, config.Services["db"].Logging
	options, _ := web["options"].(map[string]any)
	if web["driver"] != "json-file" || options["max-size"] != "10m" || options["max-file"] != "3" {
		t.Errorf("web logging = %v", web)
	}
	if fmt.Sprint(db) != fmt.Sprint(own) {
		t.Errorf("db logging = %v, want its own %v", db, own)
	}
}

func TestRouteDomains(t *testing.T) {
	detected, err := route("blog", protocol.Detected{Service: "web", Port: 8080}, &protocol.Domains{Domains: []string{"Blog.example.com", "www.blog.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if detected.Domains[0] != "blog.example.com" {
		t.Fatalf("detected = %+v", detected)
	}
	config := map[string]any{"services": map[string]any{"web": map[string]any{"image": "x"}}}
	service := config["services"].(map[string]any)["web"].(map[string]any)
	routeService(&release{start: protocol.DeployStart{App: "blog"}, detected: detected}, config, "web", service)
	if rule := routesOf(t, appRoutes("blog", "blog", detected, nil, nil))["routers"]["moin-blog"]["rule"]; rule != "Host(`blog.example.com`) || Host(`www.blog.example.com`)" {
		t.Fatalf("rule = %v", rule)
	}
	if _, ok := service["networks"].(map[string]any)[proxyNetwork]; !ok {
		t.Fatal("the main service is not on the proxy network")
	}
	if _, err := route("blog", protocol.Detected{}, &protocol.Domains{Domains: []string{"not a domain"}}); err == nil {
		t.Fatal("a bad domain must fail")
	}
}

func TestStartKeepsTheCrashInTheDeployLog(t *testing.T) {
	// A docker that starts the app, finds it not running and has its last
	// log line.
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in\n*\" logs \"*) echo \"web-1  | panic: boom\" ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	var lines []string
	logf := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	a := &apps{}
	err := a.start(context.Background(), "blog", "compose.yaml", protocol.Detected{Service: "web"}, false, logf)
	if err == nil || !strings.Contains(err.Error(), "see the deploy log") {
		t.Fatalf("err = %v", err)
	}
	if !slices.Contains(lines, "web-1  | panic: boom") {
		t.Fatalf("deploy log = %q, want the crash", lines)
	}
}

// A deploy whose command stopped is ended by the daemon, which only starts
// the app if the new version never became current. One that still runs
// holds the app's lock and is left alone.
func TestDeployTheDaemonDiedIn(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	fakeCommand(t, "docker", "echo \"$*\" >> "+calls+"\n")

	for _, test := range []struct {
		name        string
		current     int
		wantStarted string
	}{
		{"the new version never became current", 12, "releases/12/compose.json --progress plain up -d --remove-orphans"},
		{"the new version is already current", 13, ""},
		{"the very first deploy", 0, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			os.Remove(calls)
			a := newApps(t.TempDir())
			writeRecord(t, a, "blog", DeployRecord{Number: 13, Status: deployRunning})
			if err := writeState(a.appFile("blog"), App{Current: test.current}); err != nil {
				t.Fatal(err)
			}
			unlock := a.lock("blog")
			a.recoverDeploys(context.Background())
			if a.deploying("blog") != 13 {
				t.Fatal("a deploy that still runs was ended")
			}
			unlock()
			a.recoverDeploys(context.Background())
			if a.deploying("blog") != 0 {
				t.Error("the deploy still runs")
			}
			body, _ := os.ReadFile(calls)
			started := string(body)
			if test.wantStarted == "" && started != "" || test.wantStarted != "" && !strings.Contains(started, test.wantStarted) {
				t.Errorf("docker was asked: %q", started)
			}
		})
	}
}

func TestPruneKeepsBuildsAndTheRestartsAfterThem(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no docker: prune leaves images alone
	a := &apps{dir: t.TempDir()}
	// v1 to v6 are builds, v7 to v13 restarts, v14 a failed deploy, and
	// v2 a build from before the kind file.
	for number := 1; number <= 14; number++ {
		release := a.releaseDir("blog", number)
		if err := os.MkdirAll(release, 0o700); err != nil {
			t.Fatal(err)
		}
		kind := releaseBuild
		switch {
		case number == 2:
			// From before the kind file, with a source: a build.
			if err := os.MkdirAll(filepath.Join(release, "src"), 0o700); err != nil {
				t.Fatal(err)
			}
			continue
		case number == 14:
			kind = releaseFailed
		case number > 6:
			kind = releaseApply
		}
		writeRelease(t, release, releaseJSON{Kind: kind})
	}
	if err := writeState(a.appFile("blog"), App{Current: 13}); err != nil {
		t.Fatal(err)
	}
	a.prune(context.Background(), "blog")
	var kept []int
	for number := 1; number <= 14; number++ {
		if _, err := os.Stat(a.releaseDir("blog", number)); err == nil {
			kept = append(kept, number)
		}
	}
	// The failed v14 keeps what says why it failed, like a restart.
	if want := []int{2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14}; !slices.Equal(kept, want) {
		t.Fatalf("kept %v, want %v", kept, want)
	}
}

// start waits for Docker: --wait holds until a service with a healthcheck
// is healthy, and one that is not fails the start.
func TestStartWaitsForTheHealthcheck(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	fakeCommand(t, "docker", "echo \"$*\" >> "+calls+"\ncase \"$*\" in\n*\" up \"*) echo \"container blog-web-1 is unhealthy\" >&2; exit 1 ;;\nesac\n")
	a := &apps{}
	err := a.start(context.Background(), "blog", "compose.json", protocol.Detected{Service: "web"}, false, func(string, ...any) {})
	if err == nil || !strings.HasPrefix(err.Error(), "start: ") {
		t.Fatalf("err = %v, want the failed start", err)
	}
	body, _ := os.ReadFile(calls)
	if !strings.Contains(string(body), " up -d --remove-orphans --wait --wait-timeout 120") {
		t.Fatalf("calls = %s, want up with --wait", body)
	}
}

// TestComposeJSONKeepsNames: the compose.json of a release names each env
// value as ${NAME}: the values live in app.env. The places are as the
// deploy filled them in,
// and labels a compose file wrote as a list keep their values.
func TestComposeJSONKeepsNames(t *testing.T) {
	config := map[string]any{"services": map[string]any{"web": map[string]any{
		"build":       map[string]any{"context": "/src/${CTX}", "args": map[string]any{"TOKEN": "${TOKEN}"}},
		"image":       "${IMAGE}",
		"environment": []any{"DATABASE_URL=postgres://u:${DB_PASSWORD}@db/x", "KEEP"},
		"labels":      []any{"team=${TEAM}"},
		"volumes":     []any{map[string]any{"type": "volume", "source": "${DATA}", "target": "/data"}},
	}}}
	filled := map[string]any{"services": map[string]any{"web": map[string]any{
		"build":       map[string]any{"context": "/src/app", "args": map[string]any{"TOKEN": "t0ken"}},
		"image":       "shop:1",
		"environment": map[string]any{"DATABASE_URL": "postgres://u:s3cret@db/x"},
		"volumes":     []any{map[string]any{"type": "bind", "source": "/src/data", "target": "/data"}},
	}}}
	mapLists(config)
	takePlaces(config, filled)
	dir := t.TempDir()
	start := protocol.DeployStart{App: "shop", Number: 2, Domains: &protocol.Domains{Domains: []string{"shop.example.net"}}}
	release := &release{start: start, dir: dir, config: config, composeJSON: filepath.Join(dir, "compose.json"), envFile: "/state/apps/shop/app.env", env: map[string]string{"DB_PASSWORD": "s3cret"}}
	release.detected, _ = route("shop", protocol.Detected{Service: "web", Port: 8080}, start.Domains)
	if err := finish(release); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(release.composeJSON)
	for _, leak := range []string{"s3cret", "t0ken"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("compose.json holds %q:\n%s", leak, body)
		}
	}
	var stored struct {
		Services map[string]struct {
			Build       map[string]any    `json:"build"`
			Image       string            `json:"image"`
			Environment map[string]any    `json:"environment"`
			Labels      map[string]string `json:"labels"`
			Volumes     []composeMount    `json:"volumes"`
		} `json:"services"`
	}
	if err := json.Unmarshal(body, &stored); err != nil {
		t.Fatal(err)
	}
	web := stored.Services["web"]
	if web.Environment["DATABASE_URL"] != "postgres://u:${DB_PASSWORD}@db/x" || web.Build["args"].(map[string]any)["TOKEN"] != "${TOKEN}" || web.Labels["team"] != "${TEAM}" {
		t.Errorf("names: %+v", web)
	}
	if _, ok := web.Environment["KEEP"]; !ok {
		t.Errorf("a name without a value is gone: %v", web.Environment)
	}
	if web.Build["context"] != "/src/app" || web.Image != "moin-shop-web:2" || web.Volumes[0].Source != "/src/data" || web.Volumes[0].Type != "bind" {
		t.Errorf("places: %+v", web)
	}
}

// TestTakePlaces: the kept compose file holds only what runs, as the filled
// read has it: no service of a profile nobody turned on, no version. A
// service takes its user and its env PORT filled in, so moin hands it its
// data folders and routes its domain to the right port.
func TestTakePlaces(t *testing.T) {
	config := map[string]any{
		"version":  "3.8",
		"networks": map[string]any{"default": map[string]any{}, "debug": map[string]any{}},
		"services": map[string]any{
			"web":   map[string]any{"image": "shop", "user": "${UID:-1000}:${GID:-1000}"},
			"api":   map[string]any{"image": "api", "environment": map[string]any{"PORT": "${API_PORT}", "TOKEN": "${TOKEN}"}},
			"debug": map[string]any{"image": "busybox", "profiles": []any{"debug"}},
		},
	}
	filled := map[string]any{
		"networks": map[string]any{"default": map[string]any{}},
		"services": map[string]any{
			"web": map[string]any{"image": "shop", "user": "1000:1000"},
			"api": map[string]any{"image": "api", "environment": map[string]any{"PORT": "9000", "TOKEN": "t0ken"}},
		},
	}
	takePlaces(config, filled)
	services := config["services"].(map[string]any)
	if _, ok := services["debug"]; ok || config["version"] != nil || config["networks"].(map[string]any)["debug"] != nil {
		t.Errorf("kept what does not run: %v", config)
	}
	if user := services["web"].(map[string]any)["user"]; user != "1000:1000" {
		t.Errorf("user = %v", user)
	}
	api := services["api"].(map[string]any)
	environment := api["environment"].(map[string]any)
	if environment["PORT"] != "9000" || environment["TOKEN"] != "${TOKEN}" {
		t.Errorf("environment = %v", environment)
	}
	if port := servicePort("", api); port != 9000 {
		t.Errorf("port of api = %d", port)
	}
}

// TestPruneKeepsNamedSources: image deploys run from the source of the
// release they took the compose file from. prune keeps that release while
// a kept one names its source, also past the last builds it keeps.
func TestPruneKeepsNamedSources(t *testing.T) {
	a := newApps(t.TempDir())
	app := "prune-sources"
	source := filepath.Join(a.releaseDir(app, 1), "src")
	for number := 1; number <= protocol.KeepReleases+2; number++ {
		dir := a.releaseDir(app, number)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		compose := `{"services": {"web": {"image": "ghcr.io/me/shop:` + strconv.Itoa(number) + `", "env_file": ["` + source + `/web.env"]}}}`
		os.WriteFile(filepath.Join(dir, "compose.json"), []byte(compose), 0o600)
		writeRelease(t, dir, releaseJSON{Kind: releaseBuild})
	}
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	writeState(a.appFile(app), App{Current: protocol.KeepReleases + 2})
	a.prune(context.Background(), app)
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("the source the kept releases name is gone: %v", err)
	}
	if _, err := os.Stat(a.releaseDir(app, 2)); err == nil {
		t.Fatal("a release nobody names is still there")
	}
	// A release marked failed, like one a broken file marked in the move
	// to release.json, keeps the source a kept release names.
	writeRelease(t, a.releaseDir(app, 1), releaseJSON{Kind: releaseFailed})
	a.prune(context.Background(), app)
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("the source of a failed release a kept one names is gone: %v", err)
	}
	// A restart's compose.json leaves the build out, its base.json keeps
	// it: the source stays for a build again.
	for number := 3; number <= protocol.KeepReleases+2; number++ {
		dir := a.releaseDir(app, number)
		compose := `{"services": {"web": {"image": "ghcr.io/me/shop:` + strconv.Itoa(number) + `"}}}`
		os.WriteFile(filepath.Join(dir, "compose.json"), []byte(compose), 0o600)
		os.WriteFile(filepath.Join(dir, "base.json"), []byte(`{"services": {"web": {"build": {"context": "`+source+`"}}}}`), 0o600)
	}
	a.prune(context.Background(), app)
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("the source a kept base.json names is gone: %v", err)
	}
}
