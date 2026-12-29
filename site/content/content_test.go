package content

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
)

var (
	docsLink     = regexp.MustCompile(`\]\(/docs/([a-z0-9/-]+)(?:\.md)?(?:#([a-z0-9_-]+))?\)`)
	ownDocsLink  = regexp.MustCompile(`^/docs/([a-z0-9/-]+)(?:#([a-z0-9_-]+))?$`)
	samePageLink = regexp.MustCompile(`\]\(#([a-z0-9_-]+)\)`)
)

func TestDocsLinksLeadSomewhere(t *testing.T) {
	texts := FS(false)
	parser := service.NewParser()
	anchors := map[string]map[string]bool{}
	page := func(slug string) (map[string]bool, bool) {
		if ids, ok := anchors[slug]; ok {
			return ids, true
		}
		source, err := fs.ReadFile(texts, "docs/"+slug+".md")
		if err != nil {
			source, err = fs.ReadFile(texts, "docs/"+slug+"/introduction.md")
			if err != nil {
				return nil, false
			}
		}
		ids := headingIDs(parser, source)
		anchors[slug] = ids
		return ids, true
	}
	for _, row := range model.CompareRows {
		link := ownDocsLink.FindStringSubmatch(row.Ours.Source)
		if link == nil {
			continue
		}
		ids, ok := page(link[1])
		if !ok || link[2] != "" && !ids[link[2]] {
			t.Errorf("the comparison row %q links to %s, which leads nowhere", row.Label, row.Ours.Source)
		}
	}
	err := fs.WalkDir(texts, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !(strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".txt")) || name == "changelog.md" {
			return err
		}
		source, err := fs.ReadFile(texts, name)
		if err != nil {
			return err
		}
		text := string(source)
		for _, link := range docsLink.FindAllStringSubmatch(text, -1) {
			ids, ok := page(link[1])
			if !ok {
				t.Errorf("%s links to /docs/%s, which is no page", name, link[1])
				continue
			}
			if link[2] != "" && !ids[link[2]] {
				t.Errorf("%s links to /docs/%s#%s, which is no heading of it", name, link[1], link[2])
			}
		}
		sameLinks := samePageLink.FindAllStringSubmatch(text, -1)
		if len(sameLinks) == 0 {
			return nil
		}
		own := headingIDs(parser, source)
		for _, link := range sameLinks {
			if !own[link[1]] {
				t.Errorf("%s links to #%s, which is no heading of it", name, link[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func headingIDs(parser *service.Parser, source []byte) map[string]bool {
	ids := map[string]bool{}
	for _, heading := range parser.ExtractHeadings(source) {
		ids[heading.ID] = true
	}
	return ids
}
