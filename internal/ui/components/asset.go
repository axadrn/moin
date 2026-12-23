package components

import (
	"embed"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

//go:embed css fonts icons js
var Files embed.FS

func AssetURL(path string) string {
	rest, ok := strings.CutPrefix(path, "/assets/")
	if !ok {
		return path
	}
	return "/assets/" + build.Version + "/" + rest
}
