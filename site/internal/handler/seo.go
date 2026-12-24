package handler

import (
	"fmt"
	"io/fs"
	"net/http"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
)

type SEOHandler struct {
	docs    *service.Docs
	catalog []model.CatalogEntry
	baseURL string
	files   fs.FS
}

func NewSEOHandler(docs *service.Docs, entries []model.CatalogEntry, baseURL string, files fs.FS) *SEOHandler {
	return &SEOHandler{docs: docs, catalog: entries, baseURL: strings.TrimSuffix(baseURL, "/"), files: files}
}

func (h *SEOHandler) Robots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "User-agent: *\nAllow: /\nSitemap: %s/sitemap.xml\n", h.baseURL)
}

func (h *SEOHandler) Sitemap(w http.ResponseWriter, _ *http.Request) {
	docs, err := h.docs.Pages()
	if err != nil {
		renderError(w, "sitemap: docs", err)
		return
	}
	pages := []service.SitemapPage{{Path: "/"}, {Path: "/catalog"}, {Path: "/kill-your-saas-subscriptions"}, {Path: "/compare"}, {Path: "/brand"}, {Path: "/roadmap"}, {Path: "/legal/terms"}, {Path: "/legal/privacy"}}
	for _, page := range docs {
		pages = append(pages, service.SitemapPage{Path: docSitemapPath(page.Slug)})
	}
	for _, entry := range h.catalog {
		pages = append(pages, service.SitemapPage{Path: "/catalog/" + entry.Slug})
	}
	for _, competitor := range model.Competitors {
		pages = append(pages, service.SitemapPage{Path: "/compare/" + competitor.Slug})
	}
	changelog := service.SitemapPage{Path: "/changelog"}
	if releases, err := service.ChangelogReleases(h.files); err == nil && len(releases) > 0 {
		changelog.Changed = releases[0].Date
	}
	content, err := service.Sitemap(h.baseURL, append(pages, changelog))
	if err != nil {
		renderError(w, "sitemap", err)
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write(content)
}

func (h *SEOHandler) Skill(w http.ResponseWriter, r *http.Request) {
	content, err := fs.ReadFile(h.files, "skill.md")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = w.Write(content)
}

func (h *SEOHandler) LLMs(w http.ResponseWriter, r *http.Request) {
	content, err := fs.ReadFile(h.files, "llms.txt")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	docs, err := h.docs.Pages()
	if err != nil {
		renderError(w, "llms.txt: docs", err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprint(w, strings.TrimRight(string(content), "\n"))
	fmt.Fprint(w, "\n\n## Documentation\n\n")
	for _, page := range docs {
		fmt.Fprintf(w, "- [%s](%s/docs/%s.md): %s\n", page.Title, h.baseURL, page.Slug, page.Description)
	}
	fmt.Fprint(w, "\n## Catalog\n\n")
	for _, entry := range h.catalog {
		fmt.Fprintf(w, "- [%s](%s/catalog/%s): %s\n", entry.Name, h.baseURL, entry.Slug, entry.Pitch)
	}
	fmt.Fprint(w, "\n## Compare\n\n")
	for _, competitor := range model.Competitors {
		fmt.Fprintf(w, "- [%s vs %s](%s/compare/%s): %s\n", build.Name, competitor.Name, h.baseURL, competitor.Slug, competitor.Lead)
	}
}

func docSitemapPath(slug string) string {
	switch slug {
	case "", "introduction":
		return "/docs"
	case "basics/introduction":
		return "/docs/basics"
	case "guides/introduction":
		return "/docs/guides"
	default:
		return "/docs/" + slug
	}
}
