package pages

import (
	"encoding/json"

	"github.com/axadrn/moin/cloud/content"
	"github.com/axadrn/moin/cloud/internal/ui/layouts"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
)

const description = "Deploy anything. Lose nothing. Open source. Backs up SQLite, Postgres, MySQL and more. Over SSH, no dashboard."

func jsonLD(data any) string {
	body, _ := json.Marshal(data)
	return `<script type="application/ld+json">` + string(body) + `</script>`
}

func homeJSONLD(appURL string) string {
	return jsonLD([]map[string]any{
		{
			"@context":            "https://schema.org",
			"@type":               "SoftwareApplication",
			"name":                build.Name,
			"description":         description,
			"applicationCategory": "DeveloperApplication",
			"operatingSystem":     "Linux, macOS",
			"url":                 appURL,
			"offers":              map[string]any{"@type": "Offer", "price": "0.00", "priceCurrency": "USD"},
		},
		{
			"@context": "https://schema.org",
			"@type":    "Organization",
			"name":     build.Name,
			"url":      appURL,
			"logo":     appURL + components.AssetURL("/assets/img/logo.svg"),
			"email":    "hello@moin.run",
			"sameAs":   []string{layouts.GitHubURL},
		},
	})
}

func guideJSONLD(guide content.Guide, appURL string) string {
	return jsonLD(map[string]any{
		"@context":         "https://schema.org",
		"@type":            "TechArticle",
		"headline":         guide.Title,
		"description":      guide.Description,
		"datePublished":    guide.Date.Format("2006-01-02"),
		"url":              appURL + "/guides/" + guide.Slug,
		"mainEntityOfPage": appURL + "/guides/" + guide.Slug,
		"author":           map[string]any{"@type": "Person", "name": "Axel Adrian", "url": "https://x.com/axadrn"},
		"publisher":        map[string]any{"@type": "Organization", "name": build.Name, "url": appURL},
	})
}

func docsJSONLD(page *content.DocPage, appURL string) string {
	return jsonLD(map[string]any{
		"@context": "https://schema.org",
		"@type":    "BreadcrumbList",
		"itemListElement": []map[string]any{
			{"@type": "ListItem", "position": 1, "name": "Docs", "item": appURL + "/docs"},
			{"@type": "ListItem", "position": 2, "name": page.Title, "item": appURL + docsPageURL(page)},
		},
	})
}
