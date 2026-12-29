package docsurl

import "github.com/axadrn/moin/internal/build"

const Site = "https://" + build.Name + ".run"

var sections = map[string]string{
	"":                 "/docs",
	"docs":             "/docs",
	"apps":             "/docs/apps",
	"overview":         "/docs/apps",
	"env":              "/docs/apps#env-vars",
	"domains":          "/docs/apps#domains",
	"backups":          "/docs/backups",
	"lock-your-bucket": "/docs/backups#lock-your-bucket",
	"deploys":          "/docs/apps#every-deploy",
	"settings":         "/docs/deploy#every-field",
	"servers":          "/docs/security",
	"server-overview":  "/docs/security",
	"top":              "/docs/cli",
	"history":          "/docs/teams",
	"server-history":   "/docs/teams",
	"access":           "/docs/teams",
	"server-settings":  "/docs/config",
	"catalog":          "/docs/catalog",
	"cloud":            "/docs/cloud",
	"security":         "/docs/security",
	"interfaces":       "/docs/interfaces",
	"cli":              "/docs/cli",
	"teams":            "/docs/teams",
	"someone-leaves":   "/docs/teams#someone-leaves",
	"faq":              "/docs/faq",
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
