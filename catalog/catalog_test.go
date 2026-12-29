package catalog

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestEveryAppHasMonochromeSVG(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		count++
		name := entry.Name()
		if _, err := os.Stat(filepath.Join(name, "logo.png")); err == nil {
			t.Errorf("%s: unexpected logo.png", name)
		}
		data, err := os.ReadFile(filepath.Join(name, "logo.svg"))
		if err != nil {
			t.Errorf("%s: missing logo.svg: %v", name, err)
			continue
		}
		svg := strings.TrimSpace(string(data))
		if !strings.HasPrefix(svg, "<svg") {
			t.Errorf("%s: logo.svg does not start with <svg", name)
		}
		if !strings.Contains(svg, "viewBox=") {
			t.Errorf("%s: logo.svg missing viewBox=", name)
		}
		lower := strings.ToLower(svg)
		if strings.Contains(lower, "<image") {
			t.Errorf("%s: logo.svg contains <image", name)
		}
		if strings.Contains(lower, "data:image") {
			t.Errorf("%s: logo.svg contains data:image", name)
		}
		if strings.Contains(lower, "<lineargradient") {
			t.Errorf("%s: logo.svg contains <linearGradient", name)
		}
	}
	if count == 0 {
		t.Fatal("no catalog apps found")
	}
}

func TestImagesWithTheirOwnUserKeepFilesInNamedVolumes(t *testing.T) {
	for app, folders := range map[string][]string{
		"directus":   {"/directus/uploads", "/directus/extensions"},
		"docmost":    {"/app/data/storage"},
		"glitchtip":  {"/code/uploads"},
		"outline":    {"/var/lib/outline/data"},
		"privatebin": {"/srv/data"},
		"twenty":     {"/app/packages/twenty-server/.local-storage"},
	} {
		compose, ok := Compose(app)
		if !ok {
			t.Errorf("no %s in the catalog", app)
			continue
		}
		for _, folder := range folders {
			named := regexp.MustCompile(`(?m)^ +- [a-z]+:` + regexp.QuoteMeta(folder) + `$`)
			if !named.Match(compose) {
				t.Errorf("%s runs as its own user and cannot write to a bind mount that root owns: keep %s in a named volume", app, folder)
			}
		}
	}
}
