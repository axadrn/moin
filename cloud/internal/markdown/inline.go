package markdown

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

var inline = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Typographer))

func Inline(line string) string {
	var buf bytes.Buffer
	if err := inline.Convert([]byte(line), &buf); err != nil {
		return ""
	}
	html := strings.TrimSpace(buf.String())
	html = strings.TrimPrefix(html, "<p>")
	return strings.TrimSuffix(html, "</p>")
}
