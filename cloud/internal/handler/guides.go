package handler

import (
	"io/fs"
	"net/http"

	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

func Guides(files fs.FS) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		guides, err := service.Guides(files)
		if err != nil {
			renderError(w, "guides unavailable", err)
			return
		}
		render(w, r, pages.Guides(service.GuideGroups(guides)))
	}
}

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
