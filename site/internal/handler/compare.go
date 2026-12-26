package handler

import (
	"net/http"

	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/ui/pages"
)

func CompareIndex(w http.ResponseWriter, r *http.Request) {
	render(w, r, pages.CompareIndex())
}

func Compare(w http.ResponseWriter, r *http.Request) {
	competitor, ok := model.FindCompetitor(r.PathValue("name"))
	if !ok {
		NotFound(w, r)
		return
	}
	render(w, r, pages.Compare(competitor))
}
