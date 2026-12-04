package pages

import (
	"encoding/json"

	"github.com/axadrn/moin/cloud/internal/brand"
	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/ui/layouts"
	"github.com/axadrn/moin/internal/ui/components"
)

// jsonLD is data for search engines, as a script tag. json.Marshal escapes
// < and >, so no value can close the tag.
func jsonLD(data any) string {
	body, _ := json.Marshal(data)
	return `<script type="application/ld+json">` + string(body) + `</script>`
}

// homeJSONLD says what the home page is about: the product, free and open
// source, and who makes it.
func homeJSONLD(appURL string) string {
	return jsonLD([]map[string]any{
		{
			"@context":            "https://schema.org",
			"@type":               "SoftwareApplication",
			"name":                brand.Name,
			"description":         brand.Description,
			"applicationCategory": "DeveloperApplication",
			"operatingSystem":     "Linux, macOS",
			"url":                 appURL,
			"offers":              map[string]any{"@type": "Offer", "price": "0.00", "priceCurrency": "USD"},
		},
		{
			"@context": "https://schema.org",
			"@type":    "Organization",
			"name":     brand.Name,
			"url":      appURL,
			"logo":     appURL + components.AssetURL("/assets/img/logo.svg"),
			"email":    brand.SupportEmail,
			"sameAs":   []string{layouts.GitHubURL, layouts.XURL},
		},
	})
}

// guideJSONLD says what a guide is, who wrote it and when.
func guideJSONLD(guide service.Guide, appURL string) string {
	return jsonLD(map[string]any{
		"@context":         "https://schema.org",
		"@type":            "TechArticle",
		"headline":         guide.Title,
		"description":      guide.Description,
		"datePublished":    guide.Date.Format("2006-01-02"),
		"url":              appURL + "/guides/" + guide.Slug,
		"mainEntityOfPage": appURL + "/guides/" + guide.Slug,
		"author":           map[string]any{"@type": "Person", "name": "Axel Adrian", "url": "https://x.com/axadrn"},
		"publisher":        map[string]any{"@type": "Organization", "name": brand.Name, "url": appURL},
	})
}

// docsJSONLD is the way from the docs to a page, for the crumbs under a
// search result. A folder is no page of its own, so the way is the docs,
// then the page.
func docsJSONLD(page *model.DocPage, appURL string) string {
	return jsonLD(map[string]any{
		"@context": "https://schema.org",
		"@type":    "BreadcrumbList",
		"itemListElement": []map[string]any{
			{"@type": "ListItem", "position": 1, "name": "Docs", "item": appURL + "/docs"},
			{"@type": "ListItem", "position": 2, "name": page.Title, "item": appURL + docsPageURL(page)},
		},
	})
}
