package content

import (
	"embed"
	"io/fs"
	"os"
)

//go:embed all:docs all:guides all:legal changelog.md llms.txt prices.json roadmap.md tweets.json
var files embed.FS

func FS(development bool) fs.FS {
	if development {
		return os.DirFS("content")
	}
	return files
}
