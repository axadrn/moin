package handler

import (
	"net/http"

	"github.com/axadrn/moin/internal/web/ui"
)

func (h *Handler) Apps(w http.ResponseWriter, r *http.Request) {
	overview := h.status.Overview(r.Context(), false)
	render(w, r, ui.AppsPage(ui.PageProps{Tab: "Apps", CSRF: h.csrf, Overview: overview}))
}

func (h *Handler) Servers(w http.ResponseWriter, r *http.Request) {
	overview := h.status.Overview(r.Context(), false)
	render(w, r, ui.ServersPage(ui.PageProps{Tab: "Servers", CSRF: h.csrf, Overview: overview}))
}

func (h *Handler) Backups(w http.ResponseWriter, r *http.Request) {
	overview := h.status.Overview(r.Context(), true)
	render(w, r, ui.BackupsPage(ui.PageProps{Tab: "Backups", CSRF: h.csrf, Overview: overview}))
}
