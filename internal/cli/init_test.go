package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

func TestInitFreshNonInteractiveAndJSON(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	var out bytes.Buffer
	args := []string{
		"init",
		"--app", "shop",
		"--server", "web-1",
		"--domain", "Example.COM, www.example.com",
		"--backups", "15m",
		"--dir", dir,
		"--yes",
		"--json",
	}
	if err := run(context.Background(), args, strings.NewReader(""), &out); err != nil {
		t.Fatalf("init failed: %v", err)
	}
	var res initResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("json decode %q: %v", out.String(), err)
	}
	wantPath := filepath.Join(dir, build.Name+".yml")
	if res.File != wantPath || res.Updated {
		t.Fatalf("result file/updated = (%q, %v), want (%q, false)", res.File, res.Updated, wantPath)
	}
	if res.Manifest.App != "shop" || res.Manifest.Server != "web-1" || res.Manifest.Backups != "15m" {
		t.Fatalf("manifest = %+v", res.Manifest)
	}
	if len(res.Manifest.Domains) != 2 || res.Manifest.Domains[0] != "example.com" || res.Manifest.Domains[1] != "www.example.com" {
		t.Fatalf("domains = %v", res.Manifest.Domains)
	}

	raw, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	text := string(raw)
	for _, want := range []string{"app: shop\n", "server: web-1\n", "domains:\n  - example.com\n  - www.example.com\n", "backups: 15m\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("manifest YAML missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "[example.com") {
		t.Errorf("manifest YAML used flow-style list:\n%s", text)
	}
	parsed, err := protocol.ParseManifest(raw)
	if err != nil {
		t.Fatalf("ParseManifest failed: %v", err)
	}
	if parsed.App != "shop" || parsed.Server != "web-1" {
		t.Fatalf("parsed = %+v", parsed)
	}
}

func TestInitEditPreservesExistingFields(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	initial := protocol.Manifest{
		App:            "shop",
		Server:         "prod",
		Domains:        []string{"old.example.com"},
		ServiceDomains: map[string][]string{"api": {"api.example.com"}},
		Backups:        "daily",
		Keep:           "30d",
		Files:          new(true),
		Networks:       []string{"backend"},
		From:           protocol.Source{Kind: protocol.BuildCompose, Value: "deploy/compose.yml"},
		Follow:         &protocol.ManifestFollow{Repo: "git@github.com:you/shop.git", Branch: "main"},
	}
	data, err := protocol.FormatManifest(initial)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, build.Name+".yml")
	if err := os.WriteFile(manifestPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run(context.Background(), []string{"init", "--domain", "new.example.com", "--dir", dir, "--yes", "--json"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("init edit failed: %v", err)
	}
	var res initResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("json decode: %v", err)
	}
	if !res.Updated {
		t.Fatalf("Updated = false, want true")
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	got, err := protocol.ParseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.App != "shop" || got.Server != "prod" || got.Backups != "daily" || got.Keep != "30d" || !*got.Files || got.From.Value != "deploy/compose.yml" {
		t.Fatalf("preserved scalar fields broken: %+v", got)
	}
	if len(got.Domains) != 1 || got.Domains[0] != "new.example.com" {
		t.Fatalf("domains = %v, want [new.example.com]", got.Domains)
	}
	if len(got.ServiceDomains["api"]) != 1 || got.ServiceDomains["api"][0] != "api.example.com" {
		t.Fatalf("service_domains lost: %+v", got.ServiceDomains)
	}
	if len(got.Networks) != 1 || got.Networks[0] != "backend" {
		t.Fatalf("networks lost: %+v", got.Networks)
	}
	if got.Follow == nil || got.Follow.Repo != "git@github.com:you/shop.git" || got.Follow.Branch != "main" {
		t.Fatalf("follow lost: %+v", got.Follow)
	}
}

func TestInitCatalogWritesComposeAndReportsSecrets(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()

	var out bytes.Buffer
	args := []string{"init", "--catalog", "umami", "--server", "web-1", "--dir", dir, "--yes"}
	if err := run(context.Background(), args, strings.NewReader(""), &out); err != nil {
		t.Fatalf("init --catalog umami failed: %v", err)
	}

	composePath := filepath.Join(dir, "compose.yml")
	composeRaw, err := os.ReadFile(composePath)
	if err != nil {
		t.Fatalf("read compose.yml: %v", err)
	}
	if !strings.Contains(string(composeRaw), "${VERSION:-latest}") {
		t.Errorf("compose.yml missing ${VERSION:-latest}:\n%s", composeRaw)
	}
	if strings.Contains(string(composeRaw), "${VERSION}") {
		t.Errorf("compose.yml still contains bare ${VERSION}:\n%s", composeRaw)
	}

	manifestRaw, err := os.ReadFile(filepath.Join(dir, build.Name+".yml"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	manifest, err := protocol.ParseManifest(manifestRaw)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if manifest.App != "umami" || manifest.Server != "web-1" || manifest.Backups != "hourly" {
		t.Fatalf("manifest = %+v", manifest)
	}

	shown := out.String()
	for _, want := range []string{
		"openssl rand -hex 32 | " + build.Name + " env set APP_SECRET --app umami --server web-1",
		"openssl rand -hex 32 | " + build.Name + " env set DB_PASSWORD --app umami --server web-1",
		"git add",
		build.Name + " app deploy",
	} {
		if !strings.Contains(shown, want) {
			t.Errorf("output missing %q:\n%s", want, shown)
		}
	}

	if err := os.WriteFile(composePath, []byte("custom-compose\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), args, strings.NewReader(""), &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("overwrite without --force: err = %v, want --force hint", err)
	}
	if got, _ := os.ReadFile(composePath); string(got) != "custom-compose\n" {
		t.Fatalf("compose.yml was overwritten without --force: %q", got)
	}

	if err := run(context.Background(), append(args, "--force"), strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatalf("overwrite with --force failed: %v", err)
	}
	if got, _ := os.ReadFile(composePath); !strings.Contains(string(got), "${VERSION:-latest}") {
		t.Fatalf("compose.yml was not overwritten with --force: %q", got)
	}

	if err := run(context.Background(), []string{"init", "--catalog", "does-not-exist", "--server", "web-1", "--dir", t.TempDir(), "--yes"}, strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Fatal("unknown catalog app: want error, got nil")
	}
}

func TestInitNonInteractiveErrors(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	t.Run("missing server", func(t *testing.T) {
		dir := t.TempDir()
		err := run(context.Background(), []string{"init", "--app", "shop", "--dir", dir, "--yes"}, strings.NewReader(""), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "server") {
			t.Fatalf("missing server: err = %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, build.Name+".yml")); !os.IsNotExist(statErr) {
			t.Fatalf("manifest should not be written on error")
		}
	})

	t.Run("missing app from invalid folder name", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "---")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		err := run(context.Background(), []string{"init", "--server", "web-1", "--dir", dir, "--yes"}, strings.NewReader(""), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "app") {
			t.Fatalf("missing app: err = %v", err)
		}
	})

	t.Run("invalid domain does not write manifest", func(t *testing.T) {
		dir := t.TempDir()
		err := run(context.Background(), []string{"init", "--app", "shop", "--server", "web-1", "--domain", "not a domain", "--dir", dir, "--yes"}, strings.NewReader(""), &bytes.Buffer{})
		if err == nil {
			t.Fatal("invalid domain: want error, got nil")
		}
		if _, statErr := os.Stat(filepath.Join(dir, build.Name+".yml")); !os.IsNotExist(statErr) {
			t.Fatalf("manifest should not be written on validation error")
		}
	})

	t.Run("invalid backup schedule", func(t *testing.T) {
		dir := t.TempDir()
		err := run(context.Background(), []string{"init", "--app", "shop", "--server", "web-1", "--backups", "1m", "--dir", dir, "--yes"}, strings.NewReader(""), &bytes.Buffer{})
		if err == nil {
			t.Fatal("invalid backups: want error, got nil")
		}
	})
}

func TestInitInteractiveWithServerPicker(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()

	var answers bytes.Buffer
	enc := json.NewEncoder(&answers)
	_ = enc.Encode(terminal.Answer{Text: "my-shop"})
	_ = enc.Encode(terminal.Answer{Picked: 3})
	_ = enc.Encode(terminal.Answer{Picked: 4})
	_ = enc.Encode(terminal.Answer{Text: "ghcr.io/you/shop:${MOIN_COMMIT}"})
	_ = enc.Encode(terminal.Answer{Text: "../out:/x"})
	_ = enc.Encode(terminal.Answer{Text: "/app/data, cache:/cache"})
	_ = enc.Encode(terminal.Answer{Text: "shop.example.com"})
	_ = enc.Encode(terminal.Answer{Picked: 2})
	_ = enc.Encode(terminal.Answer{Text: "30d"})
	_ = enc.Encode(terminal.Answer{Picked: 1})
	_ = enc.Encode(terminal.Answer{Picked: 3})
	_ = enc.Encode(terminal.Answer{Text: "git@github.com:you/shop.git"})
	_ = enc.Encode(terminal.Answer{Text: "v*"})

	var asked bytes.Buffer
	var out strings.Builder
	w := &wire{questions: json.NewEncoder(&asked), answers: json.NewDecoder(&answers)}
	ctx := context.WithValue(context.Background(), terminalKey{}, tty{out: colors(&out), wire: w})

	if err := run(ctx, []string{"init", "--dir", dir}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("interactive init failed: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, build.Name+".yml"))
	if err != nil {
		t.Fatal(err)
	}
	want := `app: my-shop
server: web-1
from:
  image: ghcr.io/you/shop:${MOIN_COMMIT}
volumes:
  - ./data:/app/data
  - cache:/cache
domains:
  - shop.example.com
backups: 15m
keep: 30d
files: false
follow:
  repo: git@github.com:you/shop.git
  tag: v*
`
	if string(raw) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", raw, want)
	}
}

func TestInitCatalogHandlesAppURL(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	err := run(context.Background(), []string{"init", "--catalog", "plausible", "--server", "web-1", "--domain", "stats.example.com", "--dir", dir, "--yes", "--json"}, strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("init plausible with domain: %v", err)
	}
	compose, err := os.ReadFile(filepath.Join(dir, "compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), "${APP_URL:-https://stats.example.com}") {
		t.Fatalf("expected APP_URL default in compose.yml:\n%s", string(compose))
	}

	dir2 := t.TempDir()
	var out2 bytes.Buffer
	err = run(context.Background(), []string{"init", "--catalog", "plausible", "--server", "web-1", "--dir", dir2, "--yes", "--json"}, strings.NewReader(""), &out2)
	if err != nil {
		t.Fatalf("init plausible without domain: %v", err)
	}
	var res initResult
	if err := json.Unmarshal(out2.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res.Secrets, "APP_URL") {
		t.Fatalf("expected APP_URL in secrets when no domain given, got %v", res.Secrets)
	}
}

func TestCatalogComposeGetsTheBareDomain(t *testing.T) {
	compose := []byte("HOST: ${APP_DOMAIN}\nKEY: ${SECRET_KEY}\n")
	got, secrets := renderCatalogCompose(compose, []string{"docs.example.com", "www.docs.example.com"})
	if string(got) != "HOST: ${APP_DOMAIN:-docs.example.com}\nKEY: ${SECRET_KEY}\n" || !slices.Equal(secrets, []string{"SECRET_KEY"}) {
		t.Fatalf("with a domain: %s %v", got, secrets)
	}
	got, secrets = renderCatalogCompose(compose, nil)
	if string(got) != string(compose) || !slices.Equal(secrets, []string{"SECRET_KEY", "APP_DOMAIN"}) {
		t.Fatalf("without a domain: %s %v", got, secrets)
	}
}

func TestInitRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.yml")
	if err := os.Symlink(outside, filepath.Join(dir, build.Name+".yml")); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), []string{"init", "--app", "shop", "--server", "web-1", "--dir", dir, "--yes"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}
	if _, statErr := os.Stat(outside); !os.IsNotExist(statErr) {
		t.Fatal("dangling symlink target was created")
	}

	dir2 := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir2, "compose.yml")); err != nil {
		t.Fatal(err)
	}
	err = run(context.Background(), []string{"init", "--catalog", "umami", "--server", "web-1", "--dir", dir2, "--yes", "--force"}, strings.NewReader(""), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected the compose.yml symlink refused, got %v", err)
	}
}

func TestInitPrintsCommandsThatCommitEverything(t *testing.T) {
	testComputer(t)
	t.Setenv("GIT_AUTHOR_NAME", "Ada")
	t.Setenv("GIT_AUTHOR_EMAIL", "ada@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Ada")
	t.Setenv("GIT_COMMITTER_EMAIL", "ada@example.com")
	for _, test := range []struct {
		name string
		repo bool
	}{{"inside a repo", true}, {"without a repo", false}} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			if test.repo {
				initTestGitRepo(t, root)
			}
			t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
			dir := filepath.Join("apps", "my web")
			if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, dir, "compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Chdir(root)
			var out bytes.Buffer
			if err := run(t.Context(), []string{"init", "--app", "shop", "--server", "web-1", "--dir", dir, "--yes"}, strings.NewReader(""), &out); err != nil {
				t.Fatal(err)
			}
			first := "cd "
			start := strings.Index(out.String(), first)
			if start < 0 {
				t.Fatalf("no commit command in:\n%s", out.String())
			}
			line, _, _ := strings.Cut(out.String()[start:], "`")
			if strings.Contains(line, "git init") == test.repo {
				t.Errorf("git init in %q, repo %v", line, test.repo)
			}
			script := line + " && git status --porcelain && git ls-tree -r --name-only HEAD"
			got, err := exec.Command("sh", "-c", script).CombinedOutput()
			if err != nil || !strings.HasSuffix(string(got), "compose.yml\n"+build.Name+".yml\n") {
				t.Fatalf("%s: %v\n%s", script, err, got)
			}
		})
	}
}

func TestSecretLineMatchesTheSecretKind(t *testing.T) {
	set := build.Name + " env set "
	for name, want := range map[string]string{
		"APP_SECRET":           "openssl rand -hex 32 | " + set,
		"ENCRYPTION_KEY_HEX16": "openssl rand -hex 16 | " + set,
		"APP_URL":              set,
		"APP_DOMAIN":           set,
		"ADMIN_PASSWORD":       set,
	} {
		if got := secretLine(name, "shop", "web-1"); got != want+name+" --app shop --server web-1" {
			t.Errorf("secretLine(%s) = %q", name, got)
		}
	}
}

func TestInitSuggestsWhatTheFolderHolds(t *testing.T) {
	testComputer(t)
	for file, want := range map[string]string{
		"package.json":        "from: railpack\nvolumes: []\n",
		"Dockerfile":          "from:\n  dockerfile: Dockerfile\nvolumes: []\n",
		"docker-compose.yaml": "from:\n  compose: docker-compose.yaml\ndomains: []\n",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, file), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run(t.Context(), []string{"init", "--app", "shop", "--server", "web-1", "--dir", dir, "--yes"}, strings.NewReader(""), &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if body, _ := os.ReadFile(filepath.Join(dir, build.Name+".yml")); !strings.Contains(string(body), want) {
			t.Errorf("%s: got\n%s\nwant\n%s", file, body, want)
		}
	}
}

func TestInitAddsAnEnvironmentWithItsOwnData(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), protocol.Manifest{
		App: "shop", Server: "web-1", From: protocol.Source{Kind: protocol.BuildCompose, Value: "compose.yml"}, Domains: []string{"shop.example.com"},
		ServiceDomains: map[string][]string{"api": {"api.example.com"}}, Backups: "hourly", Keep: "30d", Files: new(true),
		Follow: &protocol.ManifestFollow{Repo: "git@github.com:you/shop.git", Tag: "v*"},
	})
	live, _ := os.ReadFile(filepath.Join(dir, build.Name+".yml"))
	args := []string{"init", "--file", build.Name + ".staging.yml", "--dir", dir, "--domain", "staging.example.com", "--repo", "git@github.com:you/shop.git", "--branch", "main", "--yes"}
	if err := run(t.Context(), args, strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	body, _ := os.ReadFile(filepath.Join(dir, build.Name+".staging.yml"))
	want := "app: shop-staging\nserver: web-1\nfrom:\n  compose: compose.yml\ndomains:\n  - staging.example.com\nbackups: hourly\nkeep: 30d\nfiles: true\nfollow:\n  repo: git@github.com:you/shop.git\n  branch: main\n"
	if string(body) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", body, want)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, build.Name+".yml")); string(after) != string(live) {
		t.Fatalf("the live manifest changed:\n%s", after)
	}
	if err := run(t.Context(), []string{"init", "--file", "staging.yml", "--dir", dir, "--yes"}, strings.NewReader(""), &bytes.Buffer{}); err == nil {
		t.Fatal("a file name app deploy does not find was taken")
	}
}

func TestInitRefusesWhatItWouldDropOrShare(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	base := protocol.Manifest{App: "shop", Server: "web-1", From: protocol.Source{Kind: protocol.BuildRailpack}, Volumes: protocol.Volumes{"/srv/shop:/data"}}
	writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), base)
	for want, args := range map[string][]string{
		"/srv/shop":     {"--file", build.Name + ".staging.yml"},
		"--volume":      {"--build", "compose", "--volume", "/data"},
		"--keep":        {"--backups", "off", "--keep", "7d"},
		"leave out":     {"--catalog", "umami", "--build", "railpack"},
		"--force":       {"--catalog", "umami"},
		"name it":       {"--file", "staging.yml"},
		"not a valid d": {"--domain", "no domain"},
	} {
		err := run(t.Context(), append([]string{"init", "--dir", dir, "--yes"}, args...), strings.NewReader(""), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("init %v: err = %v, want %q", args, err, want)
		}
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 1 {
		t.Errorf("a refused init wrote files: %v", files)
	}
}

func TestInitNamesTheLinesThatAreGone(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	file := filepath.Join(dir, build.Name+".yml")
	writeTestManifest(t, file, protocol.Manifest{App: "shop", Server: "web-1", From: protocol.Source{Kind: protocol.BuildRailpack}, Volumes: protocol.Volumes{"./data:/data"}})
	body, _ := os.ReadFile(file)
	if err := os.WriteFile(file, append([]byte("# ours\n"), body...), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"init", "--file", file, "--build", "compose", "--build-file", "compose.yml", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "volumes (./data:/data) and comments") {
		t.Fatalf("got:\n%s", out.String())
	}
}

func TestKeptFoldersNeverShareAFolder(t *testing.T) {
	got := keptFolders("/app/data, /var/lib/data, db:/var/lib/postgresql")
	want := protocol.Volumes{"./data:/app/data", "./var/lib/data:/var/lib/data", "db:/var/lib/postgresql"}
	if !slices.Equal(got, want) {
		t.Fatalf("volumes = %v, want %v", got, want)
	}
}

func TestInitDirPrintsCommitStepsForItsOwnRepository(t *testing.T) {
	testComputer(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "shop")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git := initTestGitRepo(t, dir)
	git("commit", "-q", "--allow-empty", "--no-verify", "-m", "init")
	t.Chdir(parent)
	var out bytes.Buffer
	if err := run(t.Context(), []string{"init", "--dir", "shop", "--app", "shop", "--server", "web-1", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatal(err)
	}
	text := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(out.String(), "")
	if !strings.Contains(text, "cd shop && git add moin.yml") {
		t.Fatalf("commit hint should enter shop first:\n%s", text)
	}
	if !strings.Contains(text, "moin app deploy") {
		t.Fatalf("deploy hint missing:\n%s", text)
	}
	command := strings.Trim(strings.TrimSpace(strings.Split(strings.Split(text, "Commit it: ")[1], "\n")[0]), "`")
	if err := runShell(t, parent, command); err != nil {
		t.Fatal(err)
	}
}

func runShell(t *testing.T, dir, script string) error {
	t.Helper()
	command := exec.Command("bash", "-c", script)
	command.Dir = dir
	command.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=Ada", "GIT_AUTHOR_EMAIL=ada@example.com", "GIT_COMMITTER_NAME=Ada", "GIT_COMMITTER_EMAIL=ada@example.com")
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("run %q: %v\n%s", script, err, output)
	}
	return nil
}
