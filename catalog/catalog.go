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

const URLVar = "APP_URL"

var variablePattern = regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]*)(:?[-?][^}]*)?\}`)

func Secrets(compose []byte) []string {
	var names []string
	for _, match := range variablePattern.FindAllStringSubmatch(string(compose), -1) {
		name, rest := match[1], match[2]
		if name == URLVar || strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, ":-") {
			continue
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
