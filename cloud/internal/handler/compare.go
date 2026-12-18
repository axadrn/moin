package handler

import (
	"net/http"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

func CompareIndex(w http.ResponseWriter, r *http.Request) {
	render(w, r, pages.CompareIndex())
}

func Compare(w http.ResponseWriter, r *http.Request) {
	competitor, ok := model.FindCompetitor(r.PathValue("name"))
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		render(w, r, pages.NotFound())
		return
	}
	render(w, r, pages.Compare(competitor))
}
