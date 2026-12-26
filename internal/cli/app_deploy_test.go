package cli

import (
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
)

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
	commit(shop, "shop")
	older := commit(blog, "one")
	live := commit(blog, "two")
	mono := t.TempDir()
	git(mono, "init", "-q", "-b", "main")
	for _, app := range []string{"web", "admin"} {
		if err := os.MkdirAll(filepath.Join(mono, "apps", app), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mono, "apps", app, "compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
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
		{name: "the catalog sends no folder", folder: shop, app: daemon.AppStatus{Name: "other"}, args: []string{"--catalog", "umami"}},
		{name: "catalog over a live app", folder: shop, app: runsBlog, args: []string{"--catalog", "umami"}, stop: true},
		{name: "catalog over a live app with --force", folder: shop, app: runsBlog, args: []string{"--catalog", "umami", "--force"}},
		{name: "catalog over the same catalog app", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Catalog: "umami"}, args: []string{"--catalog", "umami"}, stop: true},
		{name: "catalog over the same catalog app with --force", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Catalog: "umami"}, args: []string{"--catalog", "umami", "--force"}},
		{name: "catalog over another catalog app", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Catalog: "plausible"}, args: []string{"--catalog", "umami"}, stop: true},
		{name: "catalog over an image", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Image: "ghcr.io/you/blog:main"}, args: []string{"--catalog", "umami"}, stop: true},
		{name: "catalog over a followed app", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Commit: live, Branch: "main"}, args: []string{"--catalog", "umami", "--force"}, stop: true},
		{name: "over a catalog app", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Catalog: "umami"}, stop: true},
		{name: "over a catalog app with --force", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Catalog: "umami"}, args: []string{"--force"}},
		{name: "over an image without a commit", folder: shop, app: daemon.AppStatus{Name: "blog", Deploy: 2, Image: "ghcr.io/you/blog:main"}, args: []string{"--image", "traefik/whoami"}, stop: true},
		{name: "the first deploy", folder: shop, app: daemon.AppStatus{Name: "other"}},
		{name: "a followed app", folder: blog, app: daemon.AppStatus{Name: "blog", Deploy: 2, Commit: live, Branch: "main"}, args: []string{"--force"}, stop: true},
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
			args := append([]string{"--app", "blog", "--server", "web-1"}, test.args...)
			err := run(t.Context(), append([]string{"app", "deploy"}, args...), strings.NewReader(""), io.Discard)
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

func TestDeployCatalogGuardsLiveApp(t *testing.T) {
	fake := t.TempDir()
	runs, status := filepath.Join(fake, "runs"), filepath.Join(fake, "status")
	script := "#!/bin/sh\necho \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*uname*) printf 'x86_64\\ndocker\\n" + build.Name + " " + build.Version + "\\n' ;;\n" +
		"*on-server*apps*) cat " + status + " ;;\n" +
		"*on-server*deploy*) printf '{\"app\":\"umami\",\"deploy\":2}' ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(fake, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	testComputer(t)

	for _, test := range []struct {
		name string
		app  daemon.AppStatus
		want string
	}{
		{"same catalog", daemon.AppStatus{Name: "umami", Deploy: 1, Catalog: "umami"}, "app update"},
		{"other catalog", daemon.AppStatus{Name: "umami", Deploy: 1, Catalog: "plausible"}, "--force"},
		{"image app", daemon.AppStatus{Name: "umami", Deploy: 1, Image: "ghcr.io/you/umami:1"}, "--force"},
		{"repo app", daemon.AppStatus{Name: "umami", Deploy: 1, Commit: "abcdef1234"}, "--force"},
	} {
		t.Run(test.name, func(t *testing.T) {
			os.Remove(runs)
			body, _ := json.Marshal(daemon.Status{Apps: []daemon.AppStatus{test.app}})
			if err := os.WriteFile(status, body, 0o600); err != nil {
				t.Fatal(err)
			}
			err := run(t.Context(), []string{"app", "deploy", "--catalog", "umami", "--app", "umami", "--server", "web-1"}, strings.NewReader(""), io.Discard)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want message containing %q", err, test.want)
			}
			if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), "deploy") {
				t.Fatalf("unexpected deploy ran: %s", ran)
			}
		})
	}

	os.Remove(runs)
	body, _ := json.Marshal(daemon.Status{Apps: []daemon.AppStatus{{Name: "other", Deploy: 1}}})
	if err := os.WriteFile(status, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"app", "deploy", "--catalog", "umami", "--app", "umami", "--server", "web-1"}, strings.NewReader(""), io.Discard); err != nil {
		t.Fatalf("new catalog app failed: %v", err)
	}
	if ran, _ := os.ReadFile(runs); strings.Contains(string(ran), "--folder") {
		t.Fatalf("catalog deploy sent --folder: %s", ran)
	}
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
