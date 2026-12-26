package handler

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
	"github.com/axadrn/moin/site/internal/ui/pages"
)

func Docs(docs *service.Docs) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if RedirectTrailingSlash(w, r) {
			return
		}
		markdown := strings.HasSuffix(r.URL.Path, ".md")
		slug := strings.Trim(strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, ".md"), "/docs"), "/")
		groups, err := docs.Groups()
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			render(w, r, pages.StatusPage("Docs unavailable", "The docs could not be loaded. Try again.", "Something broke on our side. Try again."))
			return
		}
		if slug == "" && markdown {
			writeMarkdown(w, docsIndexMarkdown(groups))
			return
		}
		page := resolveDocPage(allDocPages(groups), slug)
		switch {
		case page == nil && markdown:
			http.Error(w, "Docs page not found", http.StatusNotFound)
		case page == nil:
			NotFound(w, r)
		case markdown:
			writeMarkdown(w, page.Content)
		default:
			render(w, r, pages.Docs(page, groups, nextDoc(groups, page)))
		}
	}
}

func RedirectTrailingSlash(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.EscapedPath()
	if len(path) <= 1 || !strings.HasSuffix(path, "/") {
		return false
	}
	if strings.HasPrefix(path, "//") || strings.HasPrefix(r.URL.Path, "//") || strings.Contains(path, "\\") || strings.Contains(r.URL.Path, "\\") {
		return false
	}
	target := strings.TrimRight(path, "/")
	if target == "" || !strings.HasPrefix(target, "/") {
		return false
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusMovedPermanently)
	return true
}

func resolveDocPage(all []*model.DocPage, slug string) *model.DocPage {
	switch slug {
	case "":
		return findDocOrGroup(all, "introduction", "Docs")
	case "basics":
		return findDocOrGroup(all, "basics/introduction", "Basics")
	case "guides":
		return findDocOrGroup(all, "guides/introduction", "Guides")
	default:
		if at := slices.IndexFunc(all, func(page *model.DocPage) bool { return page.Slug == slug }); at >= 0 {
			return all[at]
		}
		return nil
	}
}

func findDocOrGroup(all []*model.DocPage, slug, group string) *model.DocPage {
	if at := slices.IndexFunc(all, func(page *model.DocPage) bool { return page.Slug == slug }); at >= 0 {
		return all[at]
	}
	if at := slices.IndexFunc(all, func(page *model.DocPage) bool { return page.Group == group && !page.Hidden }); at >= 0 {
		return all[at]
	}
	if group == "Docs" && len(all) > 0 {
		return all[0]
	}
	return nil
}

func allDocPages(groups []model.DocGroup) []*model.DocPage {
	var all []*model.DocPage
	for _, group := range groups {
		all = append(all, group.Pages...)
	}
	return all
}

func nextDoc(groups []model.DocGroup, current *model.DocPage) *model.DocPage {
	if current == nil || current.Hidden {
		return nil
	}
	for _, group := range groups {
		if group.Title == current.Group {
			return nextInGroup(group.Pages, current.Slug)
		}
	}
	return nil
}

func nextInGroup(pages []*model.DocPage, slug string) *model.DocPage {
	seen := false
	for _, page := range pages {
		if page.Hidden {
			continue
		}
		if seen {
			return page
		}
		if page.Slug == slug {
			seen = true
		}
	}
	return nil
}

func writeMarkdown(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("X-Robots-Tag", "noindex")
	_, _ = w.Write([]byte(content))
}

func docsIndexMarkdown(groups []model.DocGroup) string {
	var b strings.Builder
	b.WriteString("# Docs\n")
	for _, group := range groups {
		fmt.Fprintf(&b, "\n## %s\n\n", group.Title)
		for _, page := range group.Pages {
			fmt.Fprintf(&b, "- [%s](%s)", page.Title, page.MarkdownURL())
			if page.Description != "" {
				fmt.Fprintf(&b, ": %s", page.Description)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}
