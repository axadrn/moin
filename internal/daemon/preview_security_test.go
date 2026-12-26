package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"
)

func FuzzPreviewNameAlwaysValid(f *testing.F) {
	seeds := []struct {
		app    string
		branch string
	}{
		{"shop", "login"},
		{"shop", "feat/login"},
		{"shop", "feat_login"},
		{"shop", "Feat-Login"},
		{"shop", "UPPERCASE/BRANCH"},
		{"shop", "release/v1.2.3"},
		{"shop", "fix/über-café-🚀"},
		{"shop", "日本語/ブランチ"},
		{"shop", "../etc/passwd"},
		{"shop", "../../.."},
		{"shop", "a..b..c"},
		{"shop", "---"},
		{"shop", "///"},
		{"shop", "..."},
		{"shop", "!@#$%^&*()"},
		{"shop", ""},
		{"shop", " "},
		{"shop", strings.Repeat("feature-branch-", 12)},
		{strings.Repeat("a", 63), "dev"},
		{strings.Repeat("a", 63), "feat/very-long-branch-name-with-symbols-!@#"},
		{"a", "b"},
		{"a", strings.Repeat("Z", 100)},
		{"my-app-1", "hotfix/a--b__c..d"},
	}
	for _, s := range seeds {
		f.Add(s.app, s.branch)
	}

	weirdBranches := []string{
		"feat/login",
		"feat_login",
		"feat-login",
		"Feat-Login",
		"FEAT/LOGIN",
		"feat..login",
		"feat//login",
		`feat\login`,
		"feat login",
		"---",
		"///",
		"...",
		"..",
		"!",
		"🚀",
		"🎉",
		"über",
		"café",
		strings.Repeat("a", 80) + "1",
		strings.Repeat("a", 80) + "2",
	}

	f.Fuzz(func(t *testing.T, app, branch string) {
		if !protocol.ValidName(app) {
			return
		}
		got := previewName(app, branch)
		if !protocol.ValidName(got) {
			t.Fatalf("previewName(%q, %q) = %q, invalid name", app, branch, got)
		}
		if len(got) > 63 {
			t.Fatalf("previewName(%q, %q) = %q (len %d), exceeds 63", app, branch, got, len(got))
		}
		if again := previewName(app, branch); again != got {
			t.Fatalf("previewName(%q, %q) not deterministic: %q vs %q", app, branch, got, again)
		}

		seen := make(map[string]string, len(weirdBranches))
		for _, weird := range weirdBranches {
			name := previewName(app, weird)
			if !protocol.ValidName(name) {
				t.Fatalf("previewName(%q, %q) = %q, invalid name", app, weird, name)
			}
			if prev, ok := seen[name]; ok {
				t.Fatalf("previewName(%q) collided: %q and %q both became %q", app, prev, weird, name)
			}
			seen[name] = weird
		}
	})
}

func TestPreviewNeverDeletesNonPreviewApp(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	dockerLog := filepath.Join(t.TempDir(), "docker.log")
	fakeCommand(t, "docker", `echo "$@" >> '`+dockerLog+`'; exit 0`)

	if err := writeState(a.appFile("prod"), App{
		Current: 3,
		Domains: []Domain{{Domain: "prod.example.com"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeEnv(a.envFile("prod"), map[string]string{"SECRET": "prod-secret"}); err != nil {
		t.Fatal(err)
	}
	prodFile := filepath.Join(a.appDir("prod"), "volumes", "data", "important.txt")
	if err := writeWhole(prodFile, []byte("keep-prod-data")); err != nil {
		t.Fatal(err)
	}
	if err := writeWhole(a.routesFile("prod"), []byte("http: {}\n")); err != nil {
		t.Fatal(err)
	}

	if err := writeState(a.appFile("fresh"), App{Current: 0}); err != nil {
		t.Fatal(err)
	}
	if err := writeEnv(a.envFile("fresh"), map[string]string{"SECRET": "fresh-secret"}); err != nil {
		t.Fatal(err)
	}
	freshFile := filepath.Join(a.appDir("fresh"), "volumes", "data", "draft.txt")
	if err := writeWhole(freshFile, []byte("keep-fresh-data")); err != nil {
		t.Fatal(err)
	}

	if err := writeState(a.appFile("other-feat"), App{
		Current:   1,
		PreviewOf: "other",
		Branch:    "feat",
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeEnv(a.envFile("other-feat"), map[string]string{"SECRET": "other-preview-secret"}); err != nil {
		t.Fatal(err)
	}
	otherFile := filepath.Join(a.appDir("other-feat"), "volumes", "data", "preview.txt")
	if err := writeWhole(otherFile, []byte("keep-other-preview")); err != nil {
		t.Fatal(err)
	}
	if err := writeWhole(a.routesFile("other-feat"), []byte("http: {}\n")); err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	refusals := []struct {
		parent string
		target string
	}{
		{"shop", "prod"},
		{"", "prod"},
		{"shop", "fresh"},
		{"shop", "other-feat"},
		{"", "other-feat"},
		{"shop", "../prod"},
	}
	for _, tc := range refusals {
		if err := a.removePreview(ctx, tc.parent, tc.target); err == nil {
			t.Errorf("removePreview(%q, %q) succeeded, want refusal", tc.parent, tc.target)
		}
	}
	if err := a.removePreviewsOf(ctx, "shop"); err != nil {
		t.Fatalf("removePreviewsOf(shop): %v", err)
	}

	if logged, _ := os.ReadFile(dockerLog); len(logged) != 0 {
		t.Fatalf("docker was invoked on refused removals: %q", logged)
	}

	for path, want := range map[string]string{
		prodFile:                   "keep-prod-data",
		freshFile:                  "keep-fresh-data",
		otherFile:                  "keep-other-preview",
		a.routesFile("prod"):       "http: {}\n",
		a.routesFile("other-feat"): "http: {}\n",
	} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q untouched", path, got, err, want)
		}
	}

	if env, err := a.env("prod"); err != nil || env["SECRET"] != "prod-secret" {
		t.Fatalf("prod env = %v, %v", env, err)
	}
	if env, err := a.env("fresh"); err != nil || env["SECRET"] != "fresh-secret" {
		t.Fatalf("fresh env = %v, %v", env, err)
	}
	if env, err := a.env("other-feat"); err != nil || env["SECRET"] != "other-preview-secret" {
		t.Fatalf("other-feat env = %v, %v", env, err)
	}
}

func TestPreviewRejectsParentDomainAndExistingNonPreviewDir(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{
		Current: 1,
		Domains: []Domain{
			{Domain: "shop.example.com"},
			{Domain: "api.example.com", Service: "api"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	parentDomains := []string{
		"shop.example.com",
		"SHOP.EXAMPLE.COM",
		"  shop.example.com  ",
		"api.example.com",
		"API.EXAMPLE.COM",
	}
	for _, domain := range parentDomains {
		_, err := PreviewAddOnServer(dir, "shop", "git@github.com:you/shop.git", domain, "main")
		if err == nil {
			t.Errorf("PreviewAddOnServer accepted parent domain %q", domain)
		}
		if err != nil && !strings.Contains(err.Error(), "already a domain of shop") {
			t.Errorf("PreviewAddOnServer(%q) err = %v, want parent-domain rejection", domain, err)
		}
	}
	shopState, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if shopState.Preview != nil {
		t.Fatalf("shop Preview was set despite invalid domain: %+v", shopState.Preview)
	}

	if err := writeState(a.appFile("shop-zero"), App{
		Current: 0,
		Domains: []Domain{{Domain: "zero.example.com"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeEnv(a.envFile("shop-zero"), map[string]string{"TOKEN": "keep-zero"}); err != nil {
		t.Fatal(err)
	}
	zeroData := filepath.Join(a.appDir("shop-zero"), "volumes", "data", "note.txt")
	if err := writeWhole(zeroData, []byte("zero-data")); err != nil {
		t.Fatal(err)
	}

	bareFile := filepath.Join(a.appDir("shop-bare"), "keep.txt")
	if err := writeWhole(bareFile, []byte("bare-dir-data")); err != nil {
		t.Fatal(err)
	}

	if err := writeState(a.appFile("other-branch"), App{
		Current:   0,
		PreviewOf: "other",
		Branch:    "branch",
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeEnv(a.envFile("other-branch"), map[string]string{"TOKEN": "keep-other"}); err != nil {
		t.Fatal(err)
	}

	if err := a.preparePreviewApp("shop", "shop-zero", "zero", "shop-zero.preview.example.com", []byte("TOKEN=clobbered\n"), true, &Password{User: "u", Hash: "h"}); err == nil {
		t.Fatal("preparePreviewApp accepted existing non-preview app with Current == 0")
	}
	if err := a.preparePreviewApp("shop", "shop-bare", "bare", "shop-bare.preview.example.com", []byte("TOKEN=clobbered\n"), true, nil); err == nil {
		t.Fatal("preparePreviewApp accepted existing bare non-preview directory")
	}
	if err := a.preparePreviewApp("shop", "other-branch", "branch", "other-branch.preview.example.com", nil, false, nil); err == nil {
		t.Fatal("preparePreviewApp accepted preview directory owned by another parent")
	}
	if err := a.preparePreviewApp("shop", "shop-fresh", "fresh", "shop.example.com", nil, false, nil); err == nil {
		t.Fatal("preparePreviewApp accepted host already owned by parent app")
	}

	zeroState, err := a.load("shop-zero")
	if err != nil {
		t.Fatal(err)
	}
	if zeroState.PreviewOf != "" || zeroState.Current != 0 || zeroState.Password != nil || len(zeroState.Domains) != 1 || zeroState.Domains[0].Domain != "zero.example.com" {
		t.Fatalf("shop-zero state modified: %+v", zeroState)
	}
	if env, err := a.env("shop-zero"); err != nil || env["TOKEN"] != "keep-zero" {
		t.Fatalf("shop-zero env modified: %v, %v", env, err)
	}
	if got, err := os.ReadFile(zeroData); err != nil || string(got) != "zero-data" {
		t.Fatalf("shop-zero file modified: %q, %v", got, err)
	}
	if exists(a.appFile("shop-bare")) {
		t.Fatal("preparePreviewApp created app.json inside bare non-preview directory")
	}
	if got, err := os.ReadFile(bareFile); err != nil || string(got) != "bare-dir-data" {
		t.Fatalf("shop-bare file modified: %q, %v", got, err)
	}
	otherState, err := a.load("other-branch")
	if err != nil {
		t.Fatal(err)
	}
	if otherState.PreviewOf != "other" {
		t.Fatalf("other-branch PreviewOf modified: %+v", otherState)
	}
	if env, err := a.env("other-branch"); err != nil || env["TOKEN"] != "keep-other" {
		t.Fatalf("other-branch env modified: %v, %v", env, err)
	}
	if exists(a.appDir("shop-fresh")) {
		t.Fatal("preparePreviewApp created directory despite parent domain collision")
	}
}
