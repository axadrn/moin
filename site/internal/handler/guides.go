package handler

import (
	"net/http"
	"slices"

	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
)

func Guide(docs *service.Docs) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		all, err := docs.Pages()
		if err != nil {
			renderError(w, "guides unavailable", err)
			return
		}
		slug := "guides/" + r.PathValue("slug")
		if slices.ContainsFunc(all, func(page *model.DocPage) bool { return page.Slug == slug }) {
			http.Redirect(w, r, "/docs/"+slug, http.StatusMovedPermanently)
			return
		}
		NotFound(w, r)
	}
}
