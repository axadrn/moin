package catalog

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"testing"
)

var docsApp = regexp.MustCompile(`\]\(/catalog/([a-z0-9-]+)\)`)

func TestDocsNameEveryCatalogApp(t *testing.T) {
	folders, err := fs.ReadDir(Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	var apps, named []string
	for _, folder := range folders {
		apps = append(apps, folder.Name())
	}
	doc, err := os.ReadFile("../site/content/docs/catalog.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, match := range docsApp.FindAllStringSubmatch(string(doc), -1) {
		named = append(named, match[1])
	}
	slices.Sort(named)
	if !slices.Equal(apps, named) {
		t.Fatalf("docs/catalog.md names %v\nthe catalog has %v", named, apps)
	}
}

func TestDocsCountTheCatalogApps(t *testing.T) {
	folders, err := fs.ReadDir(Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	count := regexp.MustCompile(fmt.Sprintf(`\b%d (open-source|embedded|built-in|ready)`, len(folders)))
	for _, page := range []string{"docs/catalog.md", "docs/cli.md", "docs/how-it-works.md", "docs/what-moin-runs.md", "roadmap.md", "llms.txt"} {
		body, err := os.ReadFile("../site/content/" + page)
		if err != nil {
			t.Fatal(err)
		}
		if !count.Match(body) {
			t.Errorf("%s does not say that the catalog has %d apps", page, len(folders))
		}
	}
}
