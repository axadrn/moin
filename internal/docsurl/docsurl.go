package docsurl

import "maps"

const Site = "https://moin.run"

var sections = map[string]string{
	"":                "/docs",
	"docs":            "/docs",
	"apps":            "/docs/deploy",
	"overview":        "/docs/deploy",
	"env":             "/docs/deploy#env-vars",
	"domains":         "/docs/deploy#domains",
	"backups":         "/docs/backups",
	"deploys":         "/docs/deploy#every-deploy",
	"settings":        "/docs/deploy#password",
	"servers":         "/docs/security",
	"server-overview": "/docs/security",
	"access":          "/docs/teams",
	"server-settings": "/docs/config",
	"catalog":         "/docs/catalog",
	"cloud":           "/docs/cloud",
	"security":        "/docs/security",
	"interfaces":      "/docs/interfaces",
	"cli":             "/docs/cli",
	"teams":           "/docs/teams",
	"faq":             "/docs/faq",
}

func Path(section string) string {
	if path, ok := sections[section]; ok {
		return path
	}
	return "/docs"
}

func URL(section string) string {
	return Site + Path(section)
}

func Sections() map[string]string {
	return maps.Clone(sections)
}
