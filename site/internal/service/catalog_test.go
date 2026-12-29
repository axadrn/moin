package service

import (
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/site/internal/model"
)

func validCatalogEntry() model.CatalogEntry {
	return model.CatalogEntry{
		Slug: "memos", Name: "Memos", Pitch: "Quick notes.", Category: "Productivity",
		Website: "https://usememos.com", Image: "neosmemo/memos",
		Compose: []byte("services:\n  web:\n    image: neosmemo/memos:${VERSION:-stable}\n"),
	}
}

func TestCatalogAcceptsAnyDefaultTag(t *testing.T) {
	for _, tag := range []string{"latest", "stable", "13.0.12", "v2.1-alpine"} {
		entry := validCatalogEntry()
		entry.Compose = []byte("image: neosmemo/memos:${VERSION:-" + tag + "}")
		if err := validateEntry(entry); err != nil {
			t.Errorf("default tag %q: %v", tag, err)
		}
	}
}

func TestCatalogRefusesImageWithoutDefaultTag(t *testing.T) {
	for _, image := range []string{
		"neosmemo/memos",
		"neosmemo/memos:stable",
		"neosmemo/memos:${VERSION}",
		"neosmemo/memos:${VERSION:-}",
		"neosmemo/memos:${VERSION:- }",
		"other/memos:${VERSION:-stable}",
	} {
		entry := validCatalogEntry()
		entry.Compose = []byte("image: " + image)
		if err := validateEntry(entry); err == nil || !strings.Contains(err.Error(), "default tag") {
			t.Errorf("image %q: got %v, want an error about the default tag", image, err)
		}
	}
}

func TestCatalogRefusesUnknownCategory(t *testing.T) {
	for _, category := range []string{"", "Other", "analytics"} {
		entry := validCatalogEntry()
		entry.Category = category
		if err := validateEntry(entry); err == nil || !strings.Contains(err.Error(), "category") {
			t.Errorf("category %q: got %v, want an error about the category", category, err)
		}
	}
}

func TestSimilarEntriesStayInTheCategory(t *testing.T) {
	entries := []model.CatalogEntry{
		{Slug: "ghost", Category: "Websites"},
		{Slug: "grafana", Category: "Analytics"},
		{Slug: "metabase", Category: "Analytics"},
		{Slug: "umami", Category: "Analytics"},
	}
	slugs := func(found []model.CatalogEntry) []string {
		var out []string
		for _, entry := range found {
			out = append(out, entry.Slug)
		}
		return out
	}
	if got := slugs(SimilarEntries(entries, entries[3], 4)); !slices.Equal(got, []string{"grafana", "metabase"}) {
		t.Errorf("similar to umami = %v", got)
	}
	if got := slugs(SimilarEntries(entries, entries[3], 1)); !slices.Equal(got, []string{"grafana"}) {
		t.Errorf("one similar to umami = %v", got)
	}
	if got := SimilarEntries(entries, entries[0], 4); len(got) != 0 {
		t.Errorf("similar to ghost = %v, want none", got)
	}
}
