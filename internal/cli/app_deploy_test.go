package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

func initTestGitRepo(t *testing.T, dir string) func(args ...string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) string {
		t.Helper()
		full := append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=ada@example.com"}, args...)
		out, err := exec.Command("git", full...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(full, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	return git
}

func writeTestManifest(t *testing.T, path string, m protocol.Manifest) {
	t.Helper()
	data, err := protocol.FormatManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDeployOnlyMovesForward(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(dir string, args ...string) string {
		t.Helper()
		args = append([]string{"-C", dir, "-c", "user.name=Ada", "-c", "user.email=ada@example.com"}, args...)
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(dir, message string) string {
		git(dir, "commit", "-q", "--allow-empty", "--no-verify", "-m", message)
		return git(dir, "rev-parse", "HEAD")
	}

	blog, shop := t.TempDir(), t.TempDir()
	git(blog, "init", "-q", "-b", "main")
	git(shop, "init", "-q", "-b", "main")
	writeTestManifest(t, filepath.Join(blog, build.Name+".yml"), protocol.Manifest{App: "blog", Server: "web-1"})
	git(blog, "add", ".")
	older := commit(blog, "one")
	live := commit(blog, "two")

	writeTestManifest(t, filepath.Join(shop, build.Name+".yml"), protocol.Manifest{App: "blog", Server: "web-1"})
	git(shop, "add", ".")
	commit(shop, "shop")

	followedRepo := t.TempDir()
	git(followedRepo, "init", "-q", "-b", "main")
	writeTestManifest(t, filepath.Join(followedRepo, build.Name+".yml"), protocol.Manifest{
		App:    "blog",
		Server: "web-1",
		Follow: &protocol.ManifestFollow{Repo: "git@github.com:you/blog.git", Branch: "main"},
	})
	git(followedRepo, "add", ".")
	commit(followedRepo, "follow")

	mono := t.TempDir()
	git(mono, "init", "-q", "-b", "main")
	writeTestManifest(t, filepath.Join(mono, build.Name+".yml"), protocol.Manifest{App: "blog", Server: "web-1"})
	for _, app := range []string{"web", "admin"} {
		if err := os.MkdirAll(filepath.Join(mono, "apps", app), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mono, "apps", app, "compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeTestManifest(t, filepath.Join(mono, "apps", app, build.Name+".yml"), protocol.Manifest{App: "blog", Server: "web-1"})
	}
	git(mono, "add", ".")
	monoLive := commit(mono, "both")

	fake := t.TempDir()
	runs, status := filepath.Join(fake, "runs"), filepath.Join(fake, "status")
	script := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*uname*) printf 'x86_64\\ndocker\\n" + build.Name + " " + build.Version + "\\n' ;;\n" +
		"*on-server*apps*) cat " + status + " ;;\n" +
		"*on-server*registry*pull*) printf '{}' ;;\n" +
		"*on-server*deploy*) cat >/dev/null; printf '{\"app\":\"blog\",\"deploy\":3}' ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(fake, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fake, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	testComputer(t)

	runsBlog := daemon.AppStatus{Name: "blog", Deploy: 2, Commit: live, Deployed: time.Now().Add(-2 * time.Hour)}
	fromFolder := func(folder string) daemon.AppStatus {
		return daemon.AppStatus{Name: "blog", Deploy: 2, Commit: monoLive, Folder: folder}
	}
	for _, test := range []struct {
		name   string
		folder string
		sub    string
		head   string
		app    daemon.AppStatus
		args   []string
		stop   bool
		sends  string
	}{
		{name: "zero flags uses manifest", folder: blog, app: runsBlog},
		{name: "the same folder of a monorepo", folder: mono, sub: "apps/web", app: fromFolder("apps/web"), sends: "--folder apps/web"},
		{name: "another folder of a monorepo", folder: mono, sub: "apps/web", app: fromFolder("apps/admin"), stop: true},
		{name: "another folder with --force", folder: mono, sub: "apps/web", app: fromFolder("apps/admin"), args: []string{"--force"}, sends: "--folder apps/web"},
		{name: "the root of the repo", folder: mono, app: fromFolder("."), sends: "--folder ."},
		{name: "a folder over the root", folder: mono, sub: "apps/web", app: fromFolder("."), stop: true},
		{name: "the same commit", folder: blog, app: runsBlog},
		{name: "forward", folder: blog, head: "three", app: runsBlog},
		{name: "behind", folder: blog, app: runsBlog, stop: true},
		{name: "another app's folder", folder: shop, app: runsBlog, stop: true},
		{name: "--force", folder: shop, app: runsBlog, args: []string{"--force"}},
		{name: "--yes is no --force", folder: shop, app: runsBlog, args: []string{"--yes"}, stop: true},
		{name: "an image from the right folder", folder: blog, app: runsBlog, args: []string{"--image", "traefik/whoami"}},
		{name: "an image from another app's folder", folder: shop, app: runsBlog, args: []string{"--image", "traefik/whoami"}, stop: true},
		{name: "over an app without a commit or image", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2}, stop: true},
		{name: "over an app without a commit or image with --force", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2}, args: []string{"--force"}},
		{name: "over an image without a commit", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Image: "ghcr.io/you/blog:main"}, args: []string{"--image", "traefik/whoami"}, stop: true},
		{name: "the first deploy", folder: shop, app: daemon.AppStatus{Name: "other"}},
		{name: "followed app with follow in manifest blocks force", folder: followedRepo, app: daemon.AppStatus{Name: "blog", Deploy: 2, Commit: live, Branch: "main"}, args: []string{"--force"}, stop: true},
		{name: "followed app without follow in manifest requires force", folder: blog, app: daemon.AppStatus{Name: "blog", Deploy: 2, Commit: live, Branch: "main"}, stop: true},
		{name: "followed app without follow in manifest allows force", folder: blog, app: daemon.AppStatus{Name: "blog", Deploy: 2, Commit: live, Branch: "main"}, args: []string{"--force"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			os.Remove(runs)
			folder := test.folder
			if test.name == "behind" {
				folder = t.TempDir()
				git(folder, "clone", "-q", blog, ".")
				git(folder, "reset", "-q", "--hard", older)
			}
			if test.head != "" {
				commit(folder, test.head)
			}
			body, _ := json.Marshal(daemon.Status{Apps: []daemon.AppStatus{test.app}})
			if err := os.WriteFile(status, body, 0o600); err != nil {
				t.Fatal(err)
			}
			t.Chdir(filepath.Join(folder, test.sub))
			err := run(t.Context(), append([]string{"app", "deploy"}, test.args...), strings.NewReader(""), io.Discard)
			ran, _ := os.ReadFile(runs)
			deployed := strings.Contains(string(ran), "deploy")
			if !test.stop {
				if err != nil || !deployed {
					t.Fatalf("err = %v, deployed %v, want a deploy", err, deployed)
				}
				if sent := shellJoin(append([]string{"deploy", "blog"}, strings.Fields(test.sends)...)); test.sends != "" && !strings.Contains(string(ran), sent) {
					t.Fatalf("ran %s, want it to send %q", ran, test.sends)
				}
				return
			}
			if err == nil || deployed {
				t.Fatalf("err = %v, deployed %v, want a stop", err, deployed)
			}
		})
	}
}

func TestDeployManifestGuards(t *testing.T) {
	fake := t.TempDir()
	runs := filepath.Join(fake, "runs")
	deployResp := filepath.Join(fake, "deploy.json")
	script := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*uname*) printf 'x86_64\\ndocker\\n" + build.Name + " " + build.Version + "\\n' ;;\n" +
		"*on-server*apps*) printf '{\"apps\":[]}' ;;\n" +
		"*on-server*registry*pull*) printf '{}' ;;\n" +
		"*on-server*deploy*) cat >/dev/null; cat " + deployResp + " ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(fake, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fake, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	testComputer(t)

	t.Run("missing manifest in non-interactive mode", func(t *testing.T) {
		os.Remove(runs)
		dir := t.TempDir()
		git := initTestGitRepo(t, dir)
		git("commit", "-q", "--allow-empty", "--no-verify", "-m", "init")
		t.Chdir(dir)

		err := run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), build.Name+" init") {
			t.Fatalf("missing manifest err = %v, want hint to run init", err)
		}
		if ran, _ := os.ReadFile(runs); len(ran) > 0 {
			t.Fatalf("ssh ran despite missing manifest: %s", ran)
		}
	})

	t.Run("uncommitted manifest rejected", func(t *testing.T) {
		os.Remove(runs)
		dir := t.TempDir()
		git := initTestGitRepo(t, dir)
		git("commit", "-q", "--allow-empty", "--no-verify", "-m", "init")
		writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), protocol.Manifest{App: "shop", Server: "web-1"})
		t.Chdir(dir)

		err := run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "uncommitted") {
			t.Fatalf("untracked manifest err = %v, want uncommitted error", err)
		}
		if ran, _ := os.ReadFile(runs); len(ran) > 0 {
			t.Fatalf("ssh ran despite untracked manifest: %s", ran)
		}

		git("add", build.Name+".yml")
		git("commit", "-q", "--no-verify", "-m", "add manifest")
		writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), protocol.Manifest{App: "shop", Server: "web-1", Domains: []string{"shop.example.com"}})
		err = run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "uncommitted") {
			t.Fatalf("modified manifest err = %v, want uncommitted error", err)
		}
	})

	t.Run("uncommitted compose file rejected", func(t *testing.T) {
		os.Remove(runs)
		dir := t.TempDir()
		git := initTestGitRepo(t, dir)
		writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), protocol.Manifest{App: "shop", Server: "web-1"})
		git("add", ".")
		git("commit", "-q", "--no-verify", "-m", "add manifest")
		if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)

		err := run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "git add compose.yml && git commit") {
			t.Fatalf("untracked compose.yml err = %v, want the commit command", err)
		}
		git("add", "compose.yml")
		git("commit", "-q", "--no-verify", "-m", "add compose")
		if err := os.WriteFile(filepath.Join(dir, "compose.yml"), []byte("services: {web: {}}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		err = run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "uncommitted changes in compose.yml") {
			t.Fatalf("modified compose.yml err = %v, want uncommitted error", err)
		}
		if ran, _ := os.ReadFile(runs); len(ran) > 0 {
			t.Fatalf("ssh ran despite an uncommitted compose.yml: %s", ran)
		}
	})

	t.Run("ignored compose file deploys and warns that it is stateless", func(t *testing.T) {
		dir := t.TempDir()
		git := initTestGitRepo(t, dir)
		writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), protocol.Manifest{App: "shop", Server: "web-1"})
		for name, body := range map[string]string{".gitignore": "docker-compose.yml\n", "docker-compose.yml": "services: {}\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		git("add", ".")
		git("commit", "-q", "--no-verify", "-m", "add manifest")
		t.Chdir(dir)
		if err := os.WriteFile(deployResp, []byte(`{"app":"shop","deploy":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), &out); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "Stateless deploy") {
			t.Fatalf("no stateless warning for an ignored docker-compose.yml:\n%s", out.String())
		}
	})

	t.Run("followed branch without the commit rejected", func(t *testing.T) {
		os.Remove(runs)
		dir, remote := t.TempDir(), t.TempDir()
		git := initTestGitRepo(t, dir)
		git("commit", "-q", "--allow-empty", "--no-verify", "-m", "one")
		initTestGitRepo(t, remote)("config", "receive.denyCurrentBranch", "ignore")
		git("remote", "add", "origin", remote)
		git("push", "-q", "origin", "main")
		git("config", "url."+remote+".insteadOf", "git@github.com:you/shop.git")
		writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), protocol.Manifest{
			App:    "shop",
			Server: "web-1",
			Follow: &protocol.ManifestFollow{Repo: "git@github.com:you/shop.git", Branch: "main"},
		})
		git("add", ".")
		git("commit", "-q", "--no-verify", "-m", "follow")
		git("push", "-q", "-u", "origin", "main:feature")
		t.Chdir(dir)
		if err := os.WriteFile(deployResp, []byte(`{"app":"shop","deploy":2}`), 0o600); err != nil {
			t.Fatal(err)
		}

		err := run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), "push this commit first") {
			t.Fatalf("unpushed follow err = %v, want to push first", err)
		}
		if ran, _ := os.ReadFile(runs); len(ran) > 0 {
			t.Fatalf("ssh ran before the commit was pushed: %s", ran)
		}
		git("push", "-q", "origin", "main")
		if err := run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard); err != nil {
			t.Fatalf("deploy after the push: %v", err)
		}
		git("config", "url."+filepath.Join(remote, "gone")+".insteadOf", "git@github.com:you/shop.git")
		git("config", "--unset", "url."+remote+".insteadOf")
		if err := run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard); err != nil {
			t.Fatalf("deploy when this computer cannot read the repo: %v", err)
		}
	})

	t.Run("followed image deploys instead of the source", func(t *testing.T) {
		os.Remove(runs)
		dir := t.TempDir()
		git := initTestGitRepo(t, dir)
		writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), protocol.Manifest{
			App:    "shop",
			Server: "web-1",
			Follow: &protocol.ManifestFollow{Image: "ghcr.io/you/shop:main"},
		})
		git("add", ".")
		git("commit", "-q", "--no-verify", "-m", "follow the image")
		t.Chdir(dir)
		dockerBin := t.TempDir()
		dockerRuns := filepath.Join(dockerBin, "runs")
		if err := os.WriteFile(filepath.Join(dockerBin, "docker"), []byte("#!/bin/sh\necho \"$*\" >> \""+dockerRuns+"\"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dockerBin+string(os.PathListSeparator)+os.Getenv("PATH"))
		if err := os.WriteFile(deployResp, []byte(`{"app":"shop","deploy":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run(t.Context(), []string{"app", "deploy"}, strings.NewReader(""), io.Discard); err != nil {
			t.Fatal(err)
		}
		if ran, _ := os.ReadFile(runs); !strings.Contains(string(ran), shellJoin([]string{"--image", "ghcr.io/you/shop:main"})) {
			t.Fatalf("the deploy did not use the followed image: %s", ran)
		}
		if ran, _ := os.ReadFile(dockerRuns); len(ran) > 0 {
			t.Fatalf("a followed image comes from the registry, never from this computer: %s", ran)
		}
	})

	t.Run("app flag mismatch rejected", func(t *testing.T) {
		os.Remove(runs)
		dir := t.TempDir()
		git := initTestGitRepo(t, dir)
		writeTestManifest(t, filepath.Join(dir, build.Name+".yml"), protocol.Manifest{App: "shop", Server: "web-1"})
		git("add", ".")
		git("commit", "-q", "--no-verify", "-m", "add manifest")
		t.Chdir(dir)

		err := run(t.Context(), []string{"app", "deploy", "--app", "other"}, strings.NewReader(""), io.Discard)
		if err == nil || !strings.Contains(err.Error(), `names app "shop", not "other"`) {
			t.Fatalf("app mismatch err = %v", err)
		}
		if ran, _ := os.ReadFile(runs); len(ran) > 0 {
			t.Fatalf("ssh ran despite app mismatch: %s", ran)
		}
	})

	t.Run("manifest image and deploy key output", func(t *testing.T) {
		os.Remove(runs)
		dir := t.TempDir()
		git := initTestGitRepo(t, dir)
		writeTestManifest(t, filepath.Join(dir, "custom.yml"), protocol.Manifest{
			App:    "shop",
			Server: "web-1",
			Image:  "ghcr.io/you/shop:v2",
		})
		git("add", ".")
		git("commit", "-q", "--no-verify", "-m", "add custom manifest")
		t.Chdir(dir)

		resp := `{"app":"shop","deploy":2,"addresses":["https://shop.example.com"],"deploy_key":"ssh-ed25519 AAAAtest","follow_repo":"git@github.com:you/shop.git"}`
		if err := os.WriteFile(deployResp, []byte(resp), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := run(t.Context(), []string{"app", "deploy", "--file", "custom.yml"}, strings.NewReader(""), &out); err != nil {
			t.Fatalf("deploy with --file failed: %v", err)
		}
		if ran, _ := os.ReadFile(runs); !strings.Contains(string(ran), "ghcr.io/you/shop:v2") {
			t.Errorf("ssh runs missing manifest image: %s", ran)
		}
		shown := out.String()
		for _, want := range []string{"ssh-ed25519 AAAAtest", "https://github.com/you/shop/settings/keys/new"} {
			if !strings.Contains(shown, want) {
				t.Errorf("deploy output missing %q:\n%s", want, shown)
			}
		}
	})

	t.Run("interactive missing manifest offers init", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)

		var noAnswers bytes.Buffer
		_ = json.NewEncoder(&noAnswers).Encode(terminal.Answer{Yes: false})
		var noOut strings.Builder
		noWire := &wire{questions: json.NewEncoder(&bytes.Buffer{}), answers: json.NewDecoder(&noAnswers)}
		noCtx := context.WithValue(t.Context(), terminalKey{}, tty{out: colors(&noOut), wire: noWire})
		if err := run(noCtx, []string{"app", "deploy"}, strings.NewReader(""), &noOut); err != nil {
			t.Fatalf("declined init returned err: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, build.Name+".yml")); !os.IsNotExist(err) {
			t.Fatalf("manifest created after declining init")
		}

		var yesAnswers bytes.Buffer
		enc := json.NewEncoder(&yesAnswers)
		_ = enc.Encode(terminal.Answer{Yes: true})
		_ = enc.Encode(terminal.Answer{Text: "shop"})
		_ = enc.Encode(terminal.Answer{Picked: 3})
		_ = enc.Encode(terminal.Answer{Text: "shop.example.com"})
		_ = enc.Encode(terminal.Answer{Picked: 1})
		var yesOut strings.Builder
		yesWire := &wire{questions: json.NewEncoder(&bytes.Buffer{}), answers: json.NewDecoder(&yesAnswers)}
		yesCtx := context.WithValue(t.Context(), terminalKey{}, tty{out: colors(&yesOut), wire: yesWire})
		if err := run(yesCtx, []string{"app", "deploy"}, strings.NewReader(""), &yesOut); err != nil {
			t.Fatalf("accepted init returned err: %v", err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, build.Name+".yml"))
		if err != nil {
			t.Fatalf("manifest not written after accepting init: %v", err)
		}
		got, err := protocol.ParseManifest(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got.App != "shop" || got.Server != "web-1" {
			t.Fatalf("initialized manifest = %+v", got)
		}
		if !strings.Contains(yesOut.String(), "git add") || !strings.Contains(yesOut.String(), build.Name+" app deploy") {
			t.Errorf("init output missing next steps:\n%s", yesOut.String())
		}
	})
}

func TestInstallScript(t *testing.T) {
	for _, tool := range []string{"sh", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not here")
		}
	}
	good := "#!/bin/sh\necho '" + build.Name + " " + build.Version + "'\n"
	other := "#!/bin/sh\necho '" + build.Name + " v0.0.1'\n"
	for _, test := range []struct {
		name, body, sent string
		ok               bool
	}{
		{"whole", good, good, true},
		{"cut off", good, good[:len(good)/2], false},
		{"another version", other, other, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "bin", build.Name)
			if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(binary, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			script := strings.ReplaceAll(installScript([]byte(test.body)), remoteBinary, binary)
			cmd := exec.Command("sh", "-c", shellJoin([]string{"sh", "-c", script}))
			cmd.Stdin = strings.NewReader(test.sent)
			out, err := cmd.CombinedOutput()
			if (err == nil) != test.ok {
				t.Fatalf("the script ended with %v, want ok %v:\n%s", err, test.ok, out)
			}
			want := "old"
			if test.ok {
				want = test.body
			}
			if got, _ := os.ReadFile(binary); string(got) != want {
				t.Errorf("the binary is %q, want %q", got, want)
			}
			if _, err := os.Stat(binary + ".new"); !os.IsNotExist(err) {
				t.Errorf("%s.new is still there: %v", binary, err)
			}
		})
	}
}
