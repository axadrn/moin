package components

import (
	"embed"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

// Files are the look of the components: css/components.css and the fonts
// and icons it loads. A site serves them at AssetURL("/assets/components/").
//
//go:embed css fonts icons
var Files embed.FS

// AssetURL is the path of a file under /assets/ with the version of this
// build in it: /assets/css/x.css is /assets/<version>/css/x.css. A new
// release or deploy gives every file a new URL, so a browser or a CDN never
// keeps an old one, and a relative url() in CSS keeps the version. A site
// serves these paths with the version in them.
func AssetURL(path string) string {
	rest, ok := strings.CutPrefix(path, "/assets/")
	if !ok {
		return path
	}
	return "/assets/" + build.Version + "/" + rest
}
