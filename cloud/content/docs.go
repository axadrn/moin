package content

import (
	"io/fs"
	"slices"
	"strings"

	"github.com/axadrn/moin/cloud/internal/markdown"
)

type DocPage struct {
	Title       string
	Slug        string
	Group       string
	Order       int
	Description string
	Content     string
	HTMLContent string
	Headings    []markdown.Heading
}

type DocGroup struct {
	Title string
	Pages []*DocPage
}

var docsGroups = []string{"Start", "Basics", "Apps", "Servers and data", "Reference"}

type Docs struct {
	files  fs.FS
	live   bool
	groups []DocGroup
}

func NewDocs(files fs.FS, live bool) *Docs {
	return &Docs{files: files, live: live}
}

func (s *Docs) Groups() ([]DocGroup, error) {
	if s.groups != nil && !s.live {
		return s.groups, nil
	}
	parser := markdown.NewParser()
	groups := make([]DocGroup, len(docsGroups)+1)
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
		slices.SortStableFunc(group.Pages, func(a, b *DocPage) int { return a.Order - b.Order })
		if len(group.Pages) > 0 {
			kept = append(kept, group)
		}
	}
	s.groups = kept
	return kept, nil
}

func (s *Docs) Pages() ([]*DocPage, error) {
	groups, err := s.Groups()
	var pages []*DocPage
	for _, group := range groups {
		pages = append(pages, group.Pages...)
	}
	return pages, err
}

func readDocPage(parser *markdown.Parser, files fs.FS, path string) (*DocPage, error) {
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
	slug := strings.TrimSuffix(strings.TrimPrefix(path, "docs/"), ".md")
	page := &DocPage{
		Title:       text("title"),
		Slug:        slug,
		Group:       text("group"),
		Order:       order,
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
