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
		if path := r.URL.Path; len(path) > 1 && strings.HasSuffix(path, "/") {
			target := strings.TrimRight(path, "/")
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		markdown := strings.HasSuffix(r.URL.Path, ".md")
		slug := strings.Trim(strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, ".md"), "/docs"), "/")
		groups, err := docs.Groups()
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			render(w, r, pages.StatusPage("Docs unavailable", "The docs could not be loaded. Try again.", "500 internal server error"))
			return
		}
		all, _ := docs.Pages()
		if slug == "" {
			if markdown {
				writeMarkdown(w, docsIndexMarkdown(groups))
				return
			}
			at := slices.IndexFunc(all, func(page *model.DocPage) bool { return page.Slug == "getting-started" })
			if at < 0 && len(all) > 0 {
				at = 0
			}
			if at < 0 {
				NotFound(w, r)
				return
			}
			render(w, r, pages.Docs(all[at], groups, nextInTab(docs, all[at])))
			return
		}
		at := slices.IndexFunc(all, func(page *model.DocPage) bool { return page.Slug == slug })
		switch {
		case at < 0 && markdown:
			http.Error(w, "Docs page not found", http.StatusNotFound)
		case at < 0:
			NotFound(w, r)
		case markdown:
			writeMarkdown(w, all[at].Content)
		default:
			render(w, r, pages.Docs(all[at], groups, nextInTab(docs, all[at])))
		}
	}
}

func nextInTab(docs *service.Docs, current *model.DocPage) *model.DocPage {
	if current == nil || current.Hidden {
		return nil
	}
	tabPages, err := docs.TabPages(current.Group)
	if err != nil {
		return nil
	}
	at := slices.IndexFunc(tabPages, func(page *model.DocPage) bool { return page.Slug == current.Slug })
	if at < 0 || at+1 >= len(tabPages) {
		return nil
	}
	return tabPages[at+1]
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
			fmt.Fprintf(&b, "- [%s](/docs/%s.md)", page.Title, page.Slug)
			if page.Description != "" {
				fmt.Fprintf(&b, ": %s", page.Description)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}
