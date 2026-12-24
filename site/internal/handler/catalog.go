package handler

import (
	"fmt"
	"html"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
	"github.com/axadrn/moin/site/internal/ui/pages"
)

type CatalogHandler struct {
	entries     []model.CatalogEntry
	appURL      string
	development bool
}

func NewCatalogHandler(entries []model.CatalogEntry, appURL string, development bool) *CatalogHandler {
	return &CatalogHandler{entries: entries, appURL: strings.TrimRight(appURL, "/"), development: development}
}

func (h *CatalogHandler) entry(r *http.Request) (model.CatalogEntry, bool) {
	at := slices.IndexFunc(h.entries, func(e model.CatalogEntry) bool { return e.Slug == r.PathValue("slug") })
	if at < 0 {
		return model.CatalogEntry{}, false
	}
	return h.entries[at], true
}

func (h *CatalogHandler) List(w http.ResponseWriter, r *http.Request) {
	render(w, r, pages.Catalog(h.entries))
}

func (h *CatalogHandler) Show(w http.ResponseWriter, r *http.Request) {
	entry, ok := h.entry(r)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		render(w, r, pages.NotFound())
		return
	}
	render(w, r, pages.CatalogApp(entry, service.SimilarEntries(h.entries, entry, 4), h.appURL))
}

func (h *CatalogHandler) Logo(w http.ResponseWriter, r *http.Request) {
	entry, ok := h.entry(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if h.development || build.Version == "dev" || build.Version == "" {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	if len(entry.Logo) == 0 {
		first, _ := utf8.DecodeRuneInString(entry.Name)
		w.Header().Set("Content-Type", "image/svg+xml")
		fmt.Fprintf(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 40 40"><text x="20" y="27" text-anchor="middle" font-family="system-ui, sans-serif" font-size="22" font-weight="600" fill="#1c1c1e">%s</text></svg>`, html.EscapeString(strings.ToUpper(string(first))))
		return
	}
	w.Header().Set("Content-Type", entry.LogoType)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	_, _ = w.Write(entry.Logo)
}
