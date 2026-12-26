package pages

import (
	"fmt"
	"strings"
	"testing"

	"github.com/axadrn/moin/site/internal/model"
)

func TestFindSiteMatchesCatalogPitchAndCategory(t *testing.T) {
	apps := []model.CatalogEntry{
		{Slug: "umami", Name: "Umami", Pitch: "Simple, privacy-friendly web analytics.", Category: "Analytics"},
		{Slug: "ghost", Name: "Ghost", Pitch: "Publishing and newsletters.", Category: "Websites"},
	}

	byCategory := FindSite(nil, apps, "analytics", 20)
	if len(byCategory) != 1 || byCategory[0].Href != "/catalog/umami" {
		t.Fatalf("FindSite(analytics) = %+v, want Umami", byCategory)
	}

	byPitch := FindSite(nil, apps, "newsletters", 20)
	if len(byPitch) != 1 || byPitch[0].Href != "/catalog/ghost" {
		t.Fatalf("FindSite(newsletters) = %+v, want Ghost", byPitch)
	}

	byName := FindSite(nil, apps, "umami", 20)
	if len(byName) != 1 || byName[0].Title != "Umami" {
		t.Fatalf("FindSite(umami) = %+v, want Umami", byName)
	}
}

func TestFindSiteCapsAppsToPreserveDocs(t *testing.T) {
	apps := make([]model.CatalogEntry, 15)
	for i := range apps {
		apps[i] = model.CatalogEntry{
			Slug:     fmt.Sprintf("app-%02d", i),
			Name:     fmt.Sprintf("Analytics App %02d", i),
			Pitch:    "Web analytics tool.",
			Category: "Analytics",
		}
	}
	groups := []model.DocGroup{
		{
			Title: "Docs",
			Pages: []*model.DocPage{
				{Title: "Analytics overview", Slug: "analytics-overview", Group: "Docs"},
				{Title: "Analytics setup", Slug: "analytics-setup", Group: "Docs"},
				{Title: "Analytics privacy", Slug: "analytics-privacy", Group: "Docs"},
				{Title: "Analytics exports", Slug: "analytics-exports", Group: "Docs"},
				{Title: "Analytics alerts", Slug: "analytics-alerts", Group: "Docs"},
			},
		},
	}

	hits := FindSite(groups, apps, "analytics", 10)
	if len(hits) != 10 {
		t.Fatalf("len(hits) = %d, want 10", len(hits))
	}
	var appHits, docHits int
	for _, hit := range hits {
		if strings.HasPrefix(hit.Href, "/catalog/") {
			appHits++
		}
		if strings.HasPrefix(hit.Href, "/docs/") {
			docHits++
		}
	}
	if appHits != 5 || docHits != 5 {
		t.Errorf("got %d app hits and %d doc hits, want 5 apps and 5 docs", appHits, docHits)
	}
}

func TestFindSiteMatchesHeadings(t *testing.T) {
	groups := []model.DocGroup{
		{
			Title: "Docs",
			Pages: []*model.DocPage{
				{
					Title: "Backups",
					Slug:  "backups",
					Group: "Docs",
					Headings: []model.DocHeading{
						{ID: "sub", Text: "Restore subdetail", Level: 3},
						{ID: "restore", Text: "Restore a database", Level: 2},
						{ID: "deep", Text: "Restore deep detail", Level: 4},
					},
				},
			},
		},
	}

	hits := FindDocs(groups, "restore", 10)
	if len(hits) != 2 {
		t.Fatalf("FindDocs(restore) = %+v, want 2 heading hits", hits)
	}
	if hits[0].Href != "/docs/backups#restore" {
		t.Errorf("first hit href = %q, want %q", hits[0].Href, "/docs/backups#restore")
	}
	if hits[1].Href != "/docs/backups#sub" {
		t.Errorf("second hit href = %q, want %q", hits[1].Href, "/docs/backups#sub")
	}
}

func TestFindSiteMatchesPageTitleWithHeading(t *testing.T) {
	groups := []model.DocGroup{
		{
			Title: "Docs",
			Pages: []*model.DocPage{
				{
					Title: "Backups",
					Slug:  "backups",
					Group: "Docs",
					Headings: []model.DocHeading{
						{ID: "app-files", Text: "App files", Level: 3},
						{ID: "restore", Text: "Restore a database", Level: 2},
					},
				},
			},
		},
	}

	hits := FindDocs(groups, "backup files", 10)
	if len(hits) != 1 {
		t.Fatalf("FindDocs(backup files) = %+v, want 1 hit", hits)
	}
	if hits[0].Title != "App files" || hits[0].Where != "Backups" || hits[0].Href != "/docs/backups#app-files" {
		t.Errorf("hit = %+v, want Backups -> App files (/docs/backups#app-files)", hits[0])
	}
}
