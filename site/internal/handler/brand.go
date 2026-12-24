package handler

import (
	"net/http"

	"github.com/axadrn/moin/site/internal/ui/pages"
)

func Brand(w http.ResponseWriter, r *http.Request) {
	render(w, r, pages.Brand())
}
