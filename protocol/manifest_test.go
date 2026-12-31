package protocol

import (
	"slices"
	"strings"
	"testing"
)

const smallManifest = `app: my-app
server: prod-01
from: railpack
volumes:
  - ./data:/app/data
domains: []
backups: daily
keep: 7d
files: false
follow: off
`

const composeManifest = `app: shop
server: prod-1
from:
  compose: deploy/compose.prod.yml
domains:
  - shop.example.com
  - www.shop.example.com
service_domains:
  api:
    - api.example.com
networks:
  - internal
backups: hourly
keep: 30d
files: true
follow:
  repo: git@github.com:you/shop.git
  tag: v*
`

func TestFormatManifestWritesEveryLineAsRead(t *testing.T) {
	for _, input := range []string{
		smallManifest,
		composeManifest,
		strings.Replace(smallManifest, "from: railpack", "from:\n  dockerfile: apps/web/Dockerfile", 1),
		strings.Replace(smallManifest, "build: railpack\nvolumes:\n  - ./data:/app/data", "image: ghcr.io/you/shop:${MOIN_COMMIT}\nvolumes: []", 1),
		strings.Replace(smallManifest, "backups: daily\nkeep: 7d\nfiles: false\n", "backups: off\n", 1),
	} {
		manifest, err := ParseManifest([]byte(input))
		if err != nil {
			t.Fatalf("%v\n%s", err, input)
		}
		formatted, err := FormatManifest(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if string(formatted) != input {
			t.Errorf("got:\n%s\nwant:\n%s", formatted, input)
		}
	}
}

func TestParseManifestCleansValues(t *testing.T) {
	input := strings.NewReplacer("domains: []", "domains: [Example.COM]", "./data:/app/data", "./data/:/app//data", "app: my-app", "app: ' my-app '").Replace(smallManifest)
	manifest, err := ParseManifest([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.App != "my-app" || manifest.Domains[0] != "example.com" || manifest.Volumes[0] != "./data:/app/data" {
		t.Fatalf("manifest = %+v", manifest)
	}
}

func TestParseManifestNamesEachMissingLine(t *testing.T) {
	dockerfileManifest := strings.Replace(smallManifest, "from: railpack", "from:\n  dockerfile: apps/web/Dockerfile", 1)
	imageManifest := strings.Replace(smallManifest, "from: railpack", "from:\n  image: ghcr.io/you/shop:${MOIN_COMMIT}", 1)
	for _, tc := range []struct{ manifest, line, want string }{
		{smallManifest, "app: my-app\n", "app:"},
		{smallManifest, "server: prod-01\n", "server:"},
		{smallManifest, "from: railpack\n", "from:"},
		{smallManifest, "volumes:\n  - ./data:/app/data\n", "volumes:"},
		{smallManifest, "domains: []\n", "domains:"},
		{smallManifest, "backups: daily\n", "backups:"},
		{smallManifest, "keep: 7d\n", "keep:"},
		{smallManifest, "files: false\n", "files:"},
		{smallManifest, "follow: off\n", "follow:"},
		{dockerfileManifest, "", ""},
		{imageManifest, "", ""},
		{composeManifest, "", ""},
	} {
		if tc.line == "" {
			continue
		}
		_, err := ParseManifest([]byte(strings.Replace(tc.manifest, tc.line, "", 1)))
		if err == nil || !strings.HasPrefix(err.Error(), tc.want+" is missing. Write `"+strings.TrimSuffix(tc.want, ":")) {
			t.Errorf("without %q: err = %v, want %q named", tc.line, err, tc.want)
		}
	}
}

func TestParseManifestRefusesWhatDoesNotFit(t *testing.T) {
	imageManifest := strings.Replace(smallManifest, "from: railpack", "from:\n  image: ghcr.io/you/shop:${MOIN_COMMIT}", 1)
	tagManifest := "app: shop\nserver: prod-1\nfrom:\n  image: ghcr.io/you/shop:${MOIN_TAG}\nvolumes: []\ndomains: []\nbackups: off\nfollow:\n  repo: git@github.com:you/shop.git\n  tag: v*\n"
	for name, tc := range map[string]struct{ manifest, old, new, want string }{
		"unknown field":                {smallManifest, "server:", "domain: a.com\nserver:", "not found"},
		"bad app name":                 {smallManifest, "my-app", "../evil", "app:"},
		"unknown build":                {smallManifest, "from: railpack", "from: nixpacks", "not one of"},
		"old build compose":            {smallManifest, "from: railpack", "build: compose", "not found"},
		"old flat compose":             {smallManifest, "from: railpack", "compose: compose.yml", "not found"},
		"railpack with a value":        {smallManifest, "from: railpack", "from:\n  railpack: x", "not one of"},
		"from dockerfile scalar":       {smallManifest, "from: railpack", "from: dockerfile", "not one of"},
		"from two sources":             {smallManifest, "from: railpack", "from:\n  dockerfile: Dockerfile\n  image: nginx:1", "one of"},
		"from unknown source":          {smallManifest, "from: railpack", "from:\n  nixpacks: x", "not one of"},
		"volumes with compose":         {composeManifest, "domains:", "volumes: []\ndomains:", "volumes: does not go with"},
		"service_domains with one":     {smallManifest, "backups:", "service_domains: {api: [a.example.com]}\nbackups:", "service_domains: does not go with"},
		"compose outside":              {composeManifest, "deploy/compose.prod.yml", "../compose.yml", "compose:"},
		"dockerfile outside":           {smallManifest, "from: railpack", "from:\n  dockerfile: ../Dockerfile", "dockerfile:"},
		"image with another variable":  {imageManifest, "MOIN_COMMIT", "TAG", "takes only"},
		"tag variable without a tag":   {tagManifest, "follow:\n  repo: git@github.com:you/shop.git\n  tag: v*", "follow: off", "needs follow: with a tag"},
		"tag variable with a branch":   {tagManifest, "  tag: v*", "  branch: main", "needs follow: with a tag"},
		"image that is a flag":         {imageManifest, "ghcr.io/you/shop:${MOIN_COMMIT}", "--privileged", "not an image"},
		"volume without target":        {smallManifest, "./data:/app/data", "./data", "not a volume"},
		"volume leading out":           {smallManifest, "./data:/app/data", "./../data:/app/data", "not a volume"},
		"volume to the container root": {smallManifest, "./data:/app/data", "./data:/", "not a volume"},
		"volume with a variable":       {smallManifest, "./data:/app/data", "./${X}:/app/data", "not a volume"},
		"volume target twice":          {smallManifest, "  - ./data:/app/data", "  - ./a:/data\n  - ./b:/data/", "listed twice"},
		"domain twice":                 {smallManifest, "domains: []", "domains: [a.com, A.COM]", "listed twice"},
		"domain also of a service":     {composeManifest, "api.example.com", "shop.example.com", "listed twice"},
		"service name":                 {composeManifest, "  api:", "  ../api:", "service"},
		"backups too often":            {smallManifest, "daily", "1m", "too short"},
		"keep too short":               {smallManifest, "7d", "1h", "too short"},
		"network twice":                {composeManifest, "  - internal", "  - internal\n  - internal", "listed twice"},
		"branch and tag":               {composeManifest, "tag: v*", "tag: v*\n  branch: main", "branch or tag"},
		"neither branch nor tag":       {composeManifest, "\n  tag: v*", "", "branch or tag"},
		"branch without repo":          {composeManifest, "repo: git@github.com:you/shop.git\n  tag: v*", "branch: main", "repo is missing"},
		"tag without star":             {composeManifest, "tag: v*", "tag: v1.2.0", "needs one *"},
		"tag with two stars":           {composeManifest, "tag: v*", "tag: v*.*", "needs one *"},
		"old follow.path":              {composeManifest, "tag: v*", "tag: v*\n  path: apps/web", "path is not a field"},
		"old follow.image":             {composeManifest, "tag: v*", "image: shop:main", "image is not a field"},
		"empty follow":                 {smallManifest, "follow: off", "follow: {}", "write off, or repo"},
		"follow on":                    {smallManifest, "follow: off", "follow: on", "write off, or repo"},
		"two documents":                {smallManifest, "follow: off\n", "follow: off\n---\napp: evil\n", "single YAML document"},
		"null byte":                    {smallManifest, "my-app", "my\x00app", "null byte"},
	} {
		if !strings.Contains(tc.manifest, tc.old) {
			t.Errorf("%s: the manifest does not hold %q", name, tc.old)
		}
		_, err := ParseManifest([]byte(strings.Replace(tc.manifest, tc.old, tc.new, 1)))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

func TestParseManifestRejectsOversized(t *testing.T) {
	big := make([]byte, MaxManifestBytes+1)
	if _, err := ParseManifest(big); err == nil {
		t.Fatal("expected error for oversized manifest")
	}
}

func TestManifestBackupEvery(t *testing.T) {
	cases := []struct {
		raw   string
		every string
		off   bool
	}{
		{"", "", false},
		{"off", "", true},
		{"hourly", "1h", false},
		{"daily", "1d", false},
		{"15m", "15m", false},
	}
	for _, tc := range cases {
		every, off := ManifestBackupEvery(tc.raw)
		if every != tc.every || off != tc.off {
			t.Errorf("ManifestBackupEvery(%q) = (%q, %v), want (%q, %v)", tc.raw, every, off, tc.every, tc.off)
		}
	}
}

func TestCleanSubpath(t *testing.T) {
	valid := map[string]string{
		"apps/web":      "apps/web",
		"apps/web/":     "apps/web",
		"./apps/web":    "apps/web",
		"./apps/web/":   "apps/web",
		"apps//web":     "apps/web",
		"apps/./web":    "apps/web",
		"services/v1.2": "services/v1.2",
	}
	for raw, want := range valid {
		got, err := CleanSubpath(raw)
		if err != nil || got != want {
			t.Errorf("CleanSubpath(%q) = (%q, %v), want (%q, nil)", raw, got, err, want)
		}
	}

	invalid := []string{
		"",
		".",
		"./",
		"/",
		"/apps/web",
		"-apps",
		"./-apps",
		"..",
		"../apps",
		"apps/../web",
		"apps/..",
		"apps\\web",
		"apps:web",
		"apps web",
		" apps/web",
		"apps/web ",
		"apps/\tweb",
		"apps/\nweb",
		"apps/\x00web",
		"apps/\x1bweb",
	}
	for _, raw := range invalid {
		got, err := CleanSubpath(raw)
		if err == nil {
			t.Errorf("CleanSubpath(%q) = %q, nil; want error", raw, got)
		}
	}
}

func TestParseManifestTakesEveryComposeServiceName(t *testing.T) {
	for _, service := range []string{"api_server", "API", "api.v1"} {
		manifest, err := ParseManifest([]byte(strings.Replace(composeManifest, "  api:", "  "+service+":", 1)))
		if err != nil || len(manifest.ServiceDomains[service]) != 1 {
			t.Errorf("%s: %+v, %v, want the domain kept", service, manifest.ServiceDomains, err)
		}
	}
}

func TestNewestTagTakesTheHighestVersion(t *testing.T) {
	for _, tc := range []struct {
		pattern string
		tags    []string
		want    string
	}{
		{"v*", []string{"v1.9.0", "v1.10.0", "v1.2"}, "v1.10.0"},
		{"v*", []string{"v1.0.0", "v2.0.0-rc.1", "v2.0.0-beta", "vnext", "2.0.0"}, "v1.0.0"},
		{"*", []string{"1.0", "2.0", "v3.0"}, "2.0"},
		{"web-v*", []string{"web-v1.1", "api-v9.0"}, "web-v1.1"},
		{"release/*", []string{"release/3", "release/12"}, "release/12"},
		{"v*", []string{"main", ""}, ""},
		{"v*", nil, ""},
	} {
		if got := NewestTag(tc.pattern, tc.tags); got != tc.want {
			t.Errorf("NewestTag(%q, %v) = %q, want %q", tc.pattern, tc.tags, got, tc.want)
		}
		slices.Reverse(tc.tags)
		if got := NewestTag(tc.pattern, tc.tags); got != tc.want {
			t.Errorf("NewestTag(%q, %v) = %q, want %q", tc.pattern, tc.tags, got, tc.want)
		}
	}
}

func TestTagIsNewerNeverGoesBack(t *testing.T) {
	for _, tc := range []struct {
		tag, than string
		want      bool
	}{
		{"v1.1", "v1.0", true}, {"v1.0", "v1.0", false}, {"v1.0.0", "v1.0", false},
		{"v0.9", "v1.0", false}, {"v2.0-rc1", "v1.0", false}, {"v1.0", "", true}, {"", "v1.0", false},
	} {
		if got := TagIsNewer("v*", tc.tag, tc.than); got != tc.want {
			t.Errorf("TagIsNewer(%q, %q) = %v, want %v", tc.tag, tc.than, got, tc.want)
		}
	}
}

func TestIsManifestFileFindsEnvironments(t *testing.T) {
	for name, want := range map[string]bool{
		"moin.yml": true, "moin.staging.yml": true, "moin.web.yml": true,
		"moin.yaml": false, "moin..yml": false, "moin.a.b.yml": false, "mymoin.yml": false, "compose.yml": false,
	} {
		if got := IsManifestFile(name, "moin.yml"); got != want {
			t.Errorf("IsManifestFile(%q) = %v, want %v", name, got, want)
		}
	}
}
