package pages

import (
	"strings"

	"github.com/axadrn/moin/site/internal/model"
)

type SiteHit struct {
	Title string
	Where string
	Href  string
}

func FindSite(groups []model.DocGroup, apps []model.CatalogEntry, query string, limit int) []SiteHit {
	if strings.TrimSpace(query) == "" {
		var out []SiteHit
		if len(groups) > 0 {
			out = FindDocs(groups[:1], "", 0)
		}
		return append(out, SiteHit{Title: "Catalog", Where: "Open source apps you deploy with one command", Href: "/catalog"})
	}
	if limit <= 0 {
		return nil
	}
	appLimit := max(limit/2, 1)
	out := findCatalog(apps, query, appLimit)
	docLimit := limit - len(out)
	if docLimit > 0 {
		out = append(out, FindDocs(groups, query, docLimit)...)
	}
	return out[:min(len(out), limit)]
}

func findCatalog(apps []model.CatalogEntry, query string, limit int) []SiteHit {
	var named, described []SiteHit
	for _, app := range apps {
		hit := SiteHit{Title: app.Name, Where: "Catalog", Href: "/catalog/" + app.Slug}
		if matches(query, app.Name) {
			named = append(named, hit)
			continue
		}
		if matches(query, app.Name+" "+app.Pitch+" "+app.Category) {
			described = append(described, hit)
		}
	}
	hits := append(named, described...)
	return hits[:min(len(hits), limit)]
}

func FindDocs(groups []model.DocGroup, query string, limit int) []SiteHit {
	var pages, sections, subsections []SiteHit
	empty := strings.TrimSpace(query) == ""
	for _, group := range groups {
		groupPages, groupSections, groupSubsections := findGroupDocs(group, query, empty)
		pages = append(pages, groupPages...)
		sections = append(sections, groupSections...)
		subsections = append(subsections, groupSubsections...)
	}
	hits := append(pages, sections...)
	hits = append(hits, subsections...)
	if empty {
		return hits
	}
	if limit <= 0 {
		return nil
	}
	return hits[:min(len(hits), limit)]
}

func findGroupDocs(group model.DocGroup, query string, empty bool) ([]SiteHit, []SiteHit, []SiteHit) {
	var pages, sections, subsections []SiteHit
	for _, page := range group.Pages {
		if empty && page.Hidden {
			continue
		}
		if matches(query, page.Title) {
			pages = append(pages, SiteHit{Title: page.Title, Where: group.Title, Href: page.URL()})
		}
		if !empty {
			pageSections, pageSubsections := findPageHeadings(page, query)
			sections = append(sections, pageSections...)
			subsections = append(subsections, pageSubsections...)
		}
	}
	return pages, sections, subsections
}

func findPageHeadings(page *model.DocPage, query string) ([]SiteHit, []SiteHit) {
	var sections, subsections []SiteHit
	for _, heading := range page.Headings {
		if heading.Level != 2 && heading.Level != 3 {
			continue
		}
		if !matches(query, page.Title+" "+heading.Text) {
			continue
		}
		hit := SiteHit{Title: heading.Text, Where: page.Title, Href: page.URL() + "#" + heading.ID}
		if heading.Level == 2 {
			sections = append(sections, hit)
			continue
		}
		subsections = append(subsections, hit)
	}
	return sections, subsections
}

func matches(query, text string) bool {
	text = strings.ToLower(text)
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}
