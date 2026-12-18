package service

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strings"

	"github.com/axadrn/moin/cloud/internal/model"
)

var legalSlug = regexp.MustCompile(`^[a-z-]+$`)

func ReadLegalPage(files fs.FS, slug string) (*model.LegalPage, error) {
	if !legalSlug.MatchString(slug) {
		return nil, fmt.Errorf("no legal page %q", slug)
	}
	source, err := fs.ReadFile(files, path.Join("legal", slug+".md"))
	if err != nil {
		return nil, err
	}
	source = []byte(strings.ReplaceAll(string(source), "{{support_email}}", model.SupportEmail))
	html, meta, err := NewParser().ParseWithFrontmatter(source)
	if err != nil {
		return nil, err
	}
	text := func(key string) string {
		value, _ := meta[key].(string)
		return value
	}
	return &model.LegalPage{
		Title:       text("title"),
		Description: text("description"),
		Slug:        slug,
		Content:     string(html),
		LastUpdated: text("lastUpdated"),
	}, nil
}
