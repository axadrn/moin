package handler

import (
	"net/http"

	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

func Brand(w http.ResponseWriter, r *http.Request) {
	render(w, r, pages.Brand())
}
