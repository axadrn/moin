// Package assets holds the files the pages of the site load besides the
// components' own: its styles, scripts and images.
package assets

import "embed"

//go:embed brand css js img manifest.json
var Files embed.FS
