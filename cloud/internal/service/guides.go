package service

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/cloud/internal/markdown"
)

// Guide is one guide: the steps for one thing people search for, a
// Markdown file in guides/, named after its address, with its title,
// description and date on top.
type Guide struct {
	Slug        string
	Title       string
	Description string
	Date        time.Time
	HTML        string
}

// Guides reads guides/ in files, newest first. A file without a title, a
// description or a date stops the site, so no guide goes out half done.
func Guides(files fs.FS) ([]Guide, error) {
	names, err := fs.Glob(files, "guides/*.md")
	if err != nil {
		return nil, err
	}
	parser := markdown.NewParser()
	guides := make([]Guide, 0, len(names))
	for _, name := range names {
		source, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		html, meta, err := parser.ParseWithFrontmatter(source)
		if err != nil {
			return nil, fmt.Errorf("render %s: %w", name, err)
		}
		text := func(key string) string {
			value, _ := meta[key].(string)
			return strings.TrimSpace(value)
		}
		date, err := time.Parse("2006-01-02", text("date"))
		if err != nil || text("title") == "" || text("description") == "" {
			return nil, fmt.Errorf("%s needs a title, a description and a date like 2026-11-25", name)
		}
		guides = append(guides, Guide{
			Slug:        strings.TrimSuffix(path.Base(name), ".md"),
			Title:       text("title"),
			Description: text("description"),
			Date:        date,
			HTML:        string(html),
		})
	}
	slices.SortFunc(guides, func(a, b Guide) int { return b.Date.Compare(a.Date) })
	return guides, nil
}

// GuideBySlug is one guide, or false.
func GuideBySlug(guides []Guide, slug string) (Guide, bool) {
	for _, guide := range guides {
		if guide.Slug == slug {
			return guide, true
		}
	}
	return Guide{}, false
}
