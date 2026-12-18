package catalog

import (
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"io/fs"
	"regexp"
	"slices"
	"strings"
)

//go:embed */app.md */compose.yml */logo.*
var files embed.FS

var Files fs.FS = files

var slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func Compose(slug string) ([]byte, bool) {
	if !slugPattern.MatchString(slug) {
		return nil, false
	}
	body, err := fs.ReadFile(files, slug+"/compose.yml")
	return body, err == nil
}

const VersionVar = "VERSION"

const URLVar = "APP_URL"

const DomainVar = "APP_DOMAIN"

var variablePattern = regexp.MustCompile(`\$\{([A-Z][A-Z0-9_]*)(:?[-?][^}]*)?\}`)

func Secrets(compose []byte) []string {
	var names []string
	for _, match := range variablePattern.FindAllStringSubmatch(string(compose), -1) {
		name, rest := match[1], match[2]
		if name == VersionVar || name == URLVar || name == DomainVar || strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, ":-") {
			continue
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func NewSecret(name string) string {
	size, encode := 32, base64.RawURLEncoding.EncodeToString
	switch {
	case strings.HasSuffix(name, "_HEX16"):
		size, encode = 16, hex.EncodeToString
	case strings.HasSuffix(name, "_HEX"):
		encode = hex.EncodeToString
	}
	buffer := make([]byte, size)
	_, _ = rand.Read(buffer)
	return encode(buffer)
}
