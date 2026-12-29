package handler

import (
	"net/http"

	"github.com/axadrn/moin/site/internal/ui/pages"
)

func Home() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		render(w, r, pages.Home())
	}
}

func NotFound(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && RedirectTrailingSlash(w, r) {
		return
	}
	w.WriteHeader(http.StatusNotFound)
	render(w, r, pages.NotFound())
}
