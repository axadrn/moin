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

func TestPrintLiveSaysWhatTheBackupsNeed(t *testing.T) {
	result := daemon.Result{App: "shop", Release: 1, Addresses: []string{"https://shop.example.com"}, Databases: []string{"postgres"}}
	for _, test := range []struct {
		bucket    bool
		want, not string
	}{
		{false, "No backup yet: `moin backups set --server prod --bucket <name>`", "See its backups"},
		{true, "See its backups: `moin backups --app shop --server prod`", "No backup yet"},
	} {
		var out strings.Builder
		printLive(terminal(&out), result, "prod", test.bucket)
		if !strings.Contains(out.String(), test.want) || strings.Contains(out.String(), test.not) {
			t.Errorf("bucket %v: printLive wrote\n%s\nwant %q, not %q", test.bucket, out.String(), test.want, test.not)
		}
	}
}

func TestPrintLiveWithoutADatabaseSaysNothingOfBackups(t *testing.T) {
	var out strings.Builder
	printLive(terminal(&out), daemon.Result{App: "shop", Release: 1, Addresses: []string{"https://shop.example.com"}}, "prod", false)
	if strings.Contains(out.String(), "backup") {
		t.Errorf("printLive wrote\n%s\nwant nothing about backups", out.String())
	}
}

// An address still without its certificate is named, with what it waits
// for.
func TestPrintLiveNamesTheAddressWithoutACertificate(t *testing.T) {
	var out strings.Builder
	result := daemon.Result{App: "shop", Release: 1, Addresses: []string{"https://shop.example.com", "https://shop.203-0-113-7.sslip.io"}, CertificatePending: []string{"https://shop.example.com"}}
	printLive(terminal(&out), result, "prod", false)
	want := "No certificate yet for https://shop.example.com. It comes by itself once its DNS points at this server."
	if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "for https://shop.203-0-113-7.sslip.io") {
		t.Errorf("printLive wrote\n%s\nwant %q, and only for that address", out.String(), want)
	}
}

// Without a terminal, as in CI, the deploy log leaves out "v1 is live":
// the result says it, after the wait for the certificate.
func TestDeployLogWithoutATerminalSaysLiveOnce(t *testing.T) {
	var out strings.Builder
	p := newProgress(&out, "sending the source")
	for _, line := range []string{"starting", "v1 is live", "waiting for the certificate"} {
		p.line(line)
	}
	p.end(false)
	if text := out.String(); strings.Contains(text, "is live") || !strings.Contains(text, "waiting for the certificate") {
		t.Errorf("the log says\n%s", text)
	}
}

func TestNearCommand(t *testing.T) {
	for typed, want := range map[string]string{"deplyo": "deploy", "lgos": "logs", "backpus": "backups", "bakcups": "backups", "zebra": ""} {
		if got := nearCommand(typed); got != want {
			t.Errorf("nearCommand(%q) = %q, want %q", typed, got, want)
		}
	}
}

func TestOnRemote(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	bare := filepath.Join(dir, "origin.git")
	t.Chdir(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		args = append([]string{"-c", "user.name=Ada", "-c", "user.email=ada@example.com"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	check := func(wantRemote string, wantOK bool) {
		t.Helper()
		if remote, ok := onRemote(t.Context()); remote != wantRemote || ok != wantOK {
			t.Errorf("onRemote() = %q, %v, want %q, %v", remote, ok, wantRemote, wantOK)
		}
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "--no-verify", "-m", "one")
	check("", false)

	// A remote the branch does not follow is no upstream.
	git("init", "-q", "--bare", bare)
	git("remote", "add", "origin", bare)
	check("", false)

	git("push", "-q", "--no-verify", "-u", "origin", "main")
	check("origin", true)

	git("commit", "-q", "--allow-empty", "--no-verify", "-m", "two")
	check("origin", false)
}

// --domain is for a catalog app: your own app gets one with domains add.
func TestDeployDomainNeedsCatalog(t *testing.T) {
	err := deploy(t.Context(), []string{"prod", "--domain", "shop.example.com"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "--domain goes with --catalog") {
		t.Errorf("err = %v", err)
	}
}

// A catalog app this CLI does not know stops before anything is sent.
func TestDeployUnknownCatalogApp(t *testing.T) {
	err := deploy(t.Context(), []string{"prod", "--catalog", "umamy"}, strings.NewReader(""), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "the catalog has no umamy") {
		t.Errorf("err = %v", err)
	}
}

// deploy --image outside git says what it needs, in one thought.
func TestDeployImageWithoutGit(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	_, err := deploySource(t.Context(), "traefik/whoami", "", io.Discard)
	if err == nil || err.Error() != "deploy --image takes the compose.yml and the settings of this folder's commit, so it needs a git repository with a commit" {
		t.Errorf("err = %v", err)
	}
}

// TestDeployOnlyMovesForward: a deploy of a folder goes on only when the
// folder has the commit that runs live, so the code of another app, or
// older code, never replaces an app by mistake. A fake ssh plays web-1,
// where blog runs the commit of the test.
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
	// A monorepo: web and admin, each in its folder, share one history.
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
		"*uname*) printf 'x86_64\\ndocker\\n" + build.Name + " dev\\n' ;;\n" +
		"*here*apps*) cat " + status + " ;;\n" +
		"*here*registry*pull*) printf '{}' ;;\n" +
		"*here*deploy*) cat >/dev/null; printf '{\"app\":\"blog\",\"release\":3}' ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(fake, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// This computer has no image: the server pulls it.
	if err := os.WriteFile(filepath.Join(fake, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	testLaptop(t)

	runsBlog := daemon.AppStatus{Name: "blog", Release: 2, Commit: live, Deployed: time.Now().Add(-2 * time.Hour)}
	fromFolder := func(folder string) daemon.AppStatus {
		return daemon.AppStatus{Name: "blog", Release: 2, Commit: monoLive, Folder: folder}
	}
	for _, test := range []struct {
		name   string
		folder string
		sub    string // the folder in the repo the deploy runs in
		head   string // a new commit of the folder, made before the deploy
		app    daemon.AppStatus
		args   []string
		stop   string // "" when the deploy goes on
		sends  string // what the deploy says to the server, when it goes on
	}{
		{name: "the same folder of a monorepo", folder: mono, sub: "apps/web", app: fromFolder("apps/web"), sends: "--folder apps/web"},
		{name: "another folder of a monorepo", folder: mono, sub: "apps/web", app: fromFolder("apps/admin"), stop: "blog on web-1 was deployed from apps/admin. This folder is apps/web. cd to apps/admin, or: `" + build.Name + " deploy --app blog --server web-1 --force`"},
		{name: "another folder with --force", folder: mono, sub: "apps/web", app: fromFolder("apps/admin"), args: []string{"--force"}, sends: "--folder apps/web"},
		{name: "a folder from an older record", folder: mono, sub: "apps/web", app: fromFolder(""), sends: "--folder apps/web"},
		{name: "the root of the repo", folder: mono, app: fromFolder("."), sends: "--folder ."},
		{name: "a folder over the root", folder: mono, sub: "apps/web", app: fromFolder("."), stop: "blog on web-1 was deployed from the root of the repo. This folder is apps/web. cd to the root of the repo, or:"},
		{name: "the same commit", folder: blog, app: runsBlog},
		{name: "forward", folder: blog, head: "three", app: runsBlog},
		{name: "behind", folder: blog, app: runsBlog, stop: "web-1 runs " + live[:7] + " of blog, deployed 2h ago. This folder does not have it"},
		{name: "another app's folder", folder: shop, app: runsBlog, stop: "If you rewrote it on purpose: `" + build.Name + " deploy --app blog --server web-1 --force`"},
		{name: "--force", folder: shop, app: runsBlog, args: []string{"--force"}},
		{name: "--yes is no --force", folder: shop, app: runsBlog, args: []string{"--yes"}, stop: "--yes"},
		{name: "an image from the right folder", folder: blog, app: runsBlog, args: []string{"--image", "traefik/whoami"}},
		{name: "an image from another app's folder", folder: shop, app: runsBlog, args: []string{"--image", "traefik/whoami"}, stop: "This folder does not have it: another app's code, an older copy, or history that was rewritten (rebase, squash, amend)"},
		{name: "the catalog sends no folder", folder: shop, app: runsBlog, args: []string{"--catalog", "umami"}},
		{name: "over a catalog app", folder: shop, app: daemon.AppStatus{Name: "blog", Release: 2, Catalog: "umami"}, stop: "blog on web-1 runs the catalog app umami. Deploying this folder replaces it: `" + build.Name + " deploy --app blog --server web-1 --force`"},
		{name: "over a catalog app with --force", folder: shop, app: daemon.AppStatus{Name: "blog", Release: 2, Catalog: "umami"}, args: []string{"--force"}},
		{name: "over an image without a commit", folder: shop, app: daemon.AppStatus{Name: "blog", Release: 2, Image: "ghcr.io/you/blog:main"}, args: []string{"--image", "traefik/whoami"}, stop: "blog on web-1 runs the image ghcr.io/you/blog:main. Deploying this folder replaces it: `" + build.Name + " deploy --app blog --server web-1 --image <image> --force`"},
		{name: "the first deploy", folder: shop, app: daemon.AppStatus{Name: "other"}},
		{name: "an old server that says no commit", folder: shop, app: daemon.AppStatus{Name: "blog", Release: 2}},
		{name: "a followed app", folder: blog, app: daemon.AppStatus{Name: "blog", Release: 2, Commit: live, Branch: "main"}, args: []string{"--force"}, stop: "blog follows main on web-1. Push to deploy, or stop following first: `" + build.Name + " follow rm --app blog --server web-1`"},
	} {
		t.Run(test.name, func(t *testing.T) {
			os.Remove(runs)
			folder := test.folder
			if test.name == "behind" {
				// A folder whose newest commit is older than the live one.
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
			err := deploy(t.Context(), args, strings.NewReader(""), io.Discard)
			ran, _ := os.ReadFile(runs)
			deployed := strings.Contains(string(ran), "deploy")
			if test.stop == "" {
				if err != nil || !deployed {
					t.Fatalf("err = %v, deployed %v, want a deploy", err, deployed)
				}
				if sent := shellJoin(append([]string{"deploy", "blog"}, strings.Fields(test.sends)...)); test.sends != "" && !strings.Contains(string(ran), sent) {
					t.Fatalf("ran %s, want it to send %q", ran, test.sends)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.stop) || deployed {
				t.Fatalf("err = %v, deployed %v, want a stop with %q", err, deployed, test.stop)
			}
		})
	}
}

// TestInstallScript runs the script a server runs to take a new moin, in
// a folder of the test in place of the server's: it installs what arrived
// whole and says this version, and changes nothing otherwise.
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
			script = strings.ReplaceAll(script, "/etc/systemd/system/", dir+"/")
			// Quoted as sendBinary sends it, through the login shell.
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
