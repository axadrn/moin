package protocol

import (
	"strings"
	"testing"
)

func TestParseAndFormatManifestRoundTrip(t *testing.T) {
	input := `app: my-app
server: prod-01
domains:
  - Example.COM
  - www.example.com
service_domains:
  api:
    - api.example.com
backups: hourly
keep: 30d
files: true
networks:
  - internal
follow:
  image: ghcr.io/me/my-app:main
`
	m, err := ParseManifest([]byte(input))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if m.App != "my-app" || m.Server != "prod-01" {
		t.Fatalf("got app=%q server=%q", m.App, m.Server)
	}
	if len(m.Domains) != 2 || m.Domains[0] != "example.com" || m.Domains[1] != "www.example.com" {
		t.Fatalf("domains = %v", m.Domains)
	}
	formatted, err := FormatManifest(m)
	if err != nil {
		t.Fatalf("FormatManifest: %v", err)
	}
	text := string(formatted)
	if !strings.Contains(text, "domains:\n  - example.com\n  - www.example.com\n") {
		t.Fatalf("expected block-style YAML list:\n%s", text)
	}
	reparsed, err := ParseManifest(formatted)
	if err != nil {
		t.Fatalf("re-parse formatted manifest: %v", err)
	}
	if reparsed.Follow == nil || reparsed.Follow.Image != "ghcr.io/me/my-app:main" {
		t.Fatalf("reparsed follow = %+v", reparsed.Follow)
	}
}

func TestParseManifestRejectsInvalidAndNegativeCases(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"unknown field", "app: web\nserver: s1\ndomain: a.com\n", "not found"},
		{"missing app", "server: s1\n", "app:"},
		{"missing server", "app: web\n", "server:"},
		{"bad app name", "app: ../evil\nserver: s1\n", "app:"},
		{"duplicate domain", "app: web\nserver: s1\ndomains:\n  - a.com\n  - A.COM\n", "listed twice"},
		{"duplicate across service_domains", "app: web\nserver: s1\ndomains:\n  - a.com\nservice_domains:\n  api:\n    - a.com\n", "listed twice"},
		{"bad backup span", "app: web\nserver: s1\nbackups: 1m\n", "too short"},
		{"bad keep span", "app: web\nserver: s1\nkeep: 1h\n", "too short"},
		{"follow both image and repo", "app: web\nserver: s1\nfollow:\n  image: x:1\n  repo: git@github.com:a/b.git\n  branch: main\n", "not both"},
		{"follow missing branch", "app: web\nserver: s1\nfollow:\n  repo: git@github.com:a/b.git\n", "both repo and branch"},
		{"follow traversal path", "app: web\nserver: s1\nfollow:\n  repo: git@github.com:a/b.git\n  branch: main\n  path: ../escape\n", "inside the repository"},
		{"duplicate network", "app: web\nserver: s1\nnetworks:\n  - net1\n  - net1\n", "listed twice"},
		{"multi document yaml", "app: web\nserver: s1\n---\napp: evil\nserver: s2\n", "single YAML document"},
		{"null byte", "app: web\x00\nserver: s1\n", "null byte"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseManifest([]byte(tc.input))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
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
		m, err := ParseManifest([]byte("app: shop\nserver: prod\nservice_domains:\n  " + service + ": [api.example.com]\n"))
		if err != nil || len(m.ServiceDomains[service]) != 1 {
			t.Errorf("%s: %+v, %v, want the domain kept", service, m.ServiceDomains, err)
		}
	}
	if _, err := ParseManifest([]byte("app: shop\nserver: prod\nservice_domains:\n  \"../api\": [api.example.com]\n")); err == nil {
		t.Error("../api passed as a service name")
	}
}

func TestParseManifestRefusesAnImageWithAFollowedBranch(t *testing.T) {
	base := "app: shop\nserver: prod\nimage: ghcr.io/you/shop:1.4\nfollow:\n"
	if _, err := ParseManifest([]byte(base + "  repo: git@github.com:you/shop.git\n  branch: main\n")); err == nil || !strings.Contains(err.Error(), "do not go together") {
		t.Fatalf("err = %v, want image and follow.repo refused", err)
	}
	if _, err := ParseManifest([]byte(base + "  image: ghcr.io/you/shop:main\n")); err != nil {
		t.Fatalf("image with follow.image: %v", err)
	}
}
