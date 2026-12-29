package catalog

import (
	"embed"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/axadrn/moin/protocol"
)

//go:embed */app.md */compose.yml */logo.svg
var files embed.FS

var Files fs.FS = files

func Compose(slug string) ([]byte, bool) {
	if !protocol.ValidName(slug) {
		return nil, false
	}
	body, err := fs.ReadFile(files, slug+"/compose.yml")
	return body, err == nil
}

var Categories = []string{
	"AI", "Analytics", "Automation", "Communication", "Developer tools", "Documents", "Finance",
	"Marketing", "Media", "Monitoring", "Productivity", "Reading", "Security", "Websites",
}

type Group[T any] struct {
	Category string
	Apps     []T
}

func GroupByCategory[T any](apps []T, categoryOf func(T) string) []Group[T] {
	var groups []Group[T]
	for _, category := range Categories {
		members := slices.DeleteFunc(slices.Clone(apps), func(app T) bool { return categoryOf(app) != category })
		if len(members) > 0 {
			groups = append(groups, Group[T]{Category: category, Apps: members})
		}
	}
	return groups
}

const URLVar = "APP_URL"

const DomainVar = "APP_DOMAIN"

var variablePattern = regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]*)(:?[-?][^}]*)?\}`)

func Secrets(compose []byte) []string {
	var names []string
	for _, match := range variablePattern.FindAllStringSubmatch(string(compose), -1) {
		name, rest := match[1], match[2]
		if name == URLVar || name == DomainVar || strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, ":-") {
			continue
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
