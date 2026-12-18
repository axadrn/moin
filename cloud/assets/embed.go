package assets

import "embed"

//go:embed brand css js img manifest.json
var Files embed.FS
