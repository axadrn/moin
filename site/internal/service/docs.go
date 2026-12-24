package service

import (
	"io/fs"
	"slices"
	"strings"
	"sync"

	"github.com/axadrn/moin/site/internal/model"
)

var docsGroups = []string{"Docs", "Basics", "Guides"}

type Docs struct {
	files  fs.FS
	live   bool
	mu     sync.RWMutex
	groups []model.DocGroup
}

func NewDocs(files fs.FS, live bool) *Docs {
	return &Docs{files: files, live: live}
}

func (s *Docs) Groups() ([]model.DocGroup, error) {
	if !s.live {
		s.mu.RLock()
		cached := s.groups
		s.mu.RUnlock()
		if cached != nil {
			return cached, nil
		}
	}
	kept, err := s.loadGroups()
	if err != nil {
		return nil, err
	}
	if s.live {
		return kept, nil
	}
	s.mu.Lock()
	if s.groups == nil {
		s.groups = kept
	}
	cached := s.groups
	s.mu.Unlock()
	return cached, nil
}

func (s *Docs) loadGroups() ([]model.DocGroup, error) {
	parser := NewParser()
	groups := make([]model.DocGroup, len(docsGroups)+1)
	for i, title := range docsGroups {
		groups[i].Title = title
	}
	groups[len(docsGroups)].Title = "More"
	err := fs.WalkDir(s.files, "docs", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		page, err := readDocPage(parser, s.files, path)
		if err != nil {
			return err
		}
		at := slices.Index(docsGroups, page.Group)
		if at < 0 {
			at = len(docsGroups)
		}
		groups[at].Pages = append(groups[at].Pages, page)
		return nil
	})
	if err != nil {
		return nil, err
	}
	kept := groups[:0]
	for _, group := range groups {
		slices.SortStableFunc(group.Pages, func(a, b *model.DocPage) int { return a.Order - b.Order })
		if len(group.Pages) > 0 {
			kept = append(kept, group)
		}
	}
	return kept, nil
}

func (s *Docs) Pages() ([]*model.DocPage, error) {
	groups, err := s.Groups()
	var pages []*model.DocPage
	for _, group := range groups {
		pages = append(pages, group.Pages...)
	}
	return pages, err
}

func (s *Docs) TabPages(tab string) ([]*model.DocPage, error) {
	groups, err := s.Groups()
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		if group.Title != tab {
			continue
		}
		pages := make([]*model.DocPage, 0, len(group.Pages))
		for _, page := range group.Pages {
			if !page.Hidden {
				pages = append(pages, page)
			}
		}
		return pages, nil
	}
	return nil, nil
}

func readDocPage(parser *Parser, files fs.FS, path string) (*model.DocPage, error) {
	source, err := fs.ReadFile(files, path)
	if err != nil {
		return nil, err
	}
	html, meta, err := parser.ParseWithFrontmatter(source)
	if err != nil {
		return nil, err
	}
	text := func(key string) string {
		value, _ := meta[key].(string)
		return value
	}
	order, _ := meta["order"].(int)
	if f, ok := meta["order"].(float64); ok {
		order = int(f)
	}
	hidden, _ := meta["hidden"].(bool)
	slug := strings.TrimSuffix(strings.TrimPrefix(path, "docs/"), ".md")
	page := &model.DocPage{
		Title:       text("title"),
		Nav:         text("nav"),
		Slug:        slug,
		Group:       text("group"),
		Order:       order,
		Hidden:      hidden,
		Description: text("description"),
		Content:     string(source),
		HTMLContent: string(html),
		Headings:    parser.ExtractHeadings(source),
	}
	if page.Title == "" {
		page.Title = slug
	}
	return page, nil
}
