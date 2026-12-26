package docsurl

import (
	"maps"

	"github.com/axadrn/moin/internal/build"
)

const Site = "https://" + build.Name + ".run"

var sections = map[string]string{
	"":                 "/docs",
	"docs":             "/docs",
	"apps":             "/docs/deploy",
	"overview":         "/docs/deploy",
	"env":              "/docs/deploy#env-vars",
	"domains":          "/docs/deploy#domains",
	"backups":          "/docs/backups",
	"lock-your-bucket": "/docs/backups#lock-your-bucket",
	"deploys":          "/docs/deploy#every-deploy",
	"settings":         "/docs/deploy#password",
	"preview":          "/docs/deploy#preview-deploys",
	"previews":         "/docs/deploy#preview-deploys",
	"servers":          "/docs/security",
	"server-overview":  "/docs/security",
	"top":              "/docs/cli",
	"history":          "/docs/teams",
	"server-history":   "/docs/teams",
	"access":           "/docs/teams",
	"server-settings":  "/docs/config",
	"catalog":          "/docs/catalog",
	"cloud":            "/docs/cloud",
	"status-pages":     "/docs/cloud#public-status-pages",
	"heartbeats":       "/docs/cloud#cron-heartbeats",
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

func Sections() map[string]string {
	return maps.Clone(sections)
}
