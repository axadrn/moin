package handler

import (
	"io/fs"
	"net/http"

	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

// Guides lists the guides, newest first. Like the changelog it reads the
// files on every request, so a new guide shows without a restart in
// development.
func Guides(files fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		guides, err := service.Guides(files)
		if err != nil {
			renderError(w, "guides unavailable", err)
			return
		}
		render(w, r, pages.Guides(guides))
	}
}

// Guide shows one guide at /guides/{slug}.
func Guide(files fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		guides, err := service.Guides(files)
		if err != nil {
			renderError(w, "guides unavailable", err)
			return
		}
		guide, ok := service.GuideBySlug(guides, r.PathValue("slug"))
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			render(w, r, pages.NotFound())
			return
		}
		render(w, r, pages.Guide(guide, guides))
	}
}
