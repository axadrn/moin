package service

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/site/internal/model"
)

var guideGroups = []string{"Starters", "Deploy", "Backups", "Security"}

func Guides(files fs.FS) ([]model.Guide, error) {
	names, err := fs.Glob(files, "docs/guides/*.md")
	if err != nil {
		return nil, err
	}
	parser := NewParser()
	guides := make([]model.Guide, 0, len(names))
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
		group := text("section")
		if group == "" {
			group = text("group")
		}
		date, err := time.Parse("2006-01-02", text("date"))
		if err != nil || text("title") == "" || text("description") == "" || !slices.Contains(guideGroups, group) {
			return nil, fmt.Errorf("%s needs a title, a description, a date like 2026-11-25 and a group: %s", name, strings.Join(guideGroups, ", "))
		}
		guides = append(guides, model.Guide{
			Slug:        strings.TrimSuffix(path.Base(name), ".md"),
			Title:       text("title"),
			Description: text("description"),
			Group:       group,
			Date:        date,
			HTML:        string(html),
		})
	}
	slices.SortStableFunc(guides, func(a, b model.Guide) int { return b.Date.Compare(a.Date) })
	return guides, nil
}

func GuideGroups(guides []model.Guide) []model.GuideGroup {
	groups := make([]model.GuideGroup, 0, len(guideGroups))
	for _, title := range guideGroups {
		group := model.GuideGroup{Title: title}
		for _, guide := range guides {
			if guide.Group == title {
				group.Guides = append(group.Guides, guide)
			}
		}
		if len(group.Guides) > 0 {
			groups = append(groups, group)
		}
	}
	return groups
}

func GuideBySlug(guides []model.Guide, slug string) (model.Guide, bool) {
	for _, guide := range guides {
		if guide.Slug == slug {
			return guide, true
		}
	}
	return model.Guide{}, false
}
