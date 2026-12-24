package pages

import (
	"encoding/json"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/ui/layouts"
)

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
			"description":         model.Description,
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
			"email":    model.SupportEmail,
			"sameAs":   []string{layouts.GitHubURL},
		},
	})
}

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
