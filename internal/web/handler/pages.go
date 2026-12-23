package handler

import (
	"net/http"

	"github.com/axadrn/moin/internal/web/ui"
)

func (h *Handler) Apps(w http.ResponseWriter, r *http.Request) {
	overview := h.status.Overview(r.Context(), false)
	render(w, r, ui.AppsPage(ui.PageProps{Tab: "Apps", CSRF: h.csrf, ActiveRun: overview.ActiveRun, Overview: overview}))
}

func (h *Handler) Servers(w http.ResponseWriter, r *http.Request) {
	overview := h.status.Overview(r.Context(), false)
	render(w, r, ui.ServersPage(ui.PageProps{Tab: "Servers", CSRF: h.csrf, ActiveRun: overview.ActiveRun, Overview: overview}))
}

func (h *Handler) ServerDetail(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	detail, err := h.status.ServerDetail(r.Context(), server)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	render(w, r, ui.ServerDetailPage(ui.ServerPageProps{
		PageProps: ui.PageProps{
			Tab:       "Servers",
			CSRF:      h.csrf,
			Server:    server,
			ActiveRun: detail.ActiveRun,
		},
		Detail: detail,
	}))
}

func (h *Handler) AppDetail(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	app := r.PathValue("app")
	detail, err := h.status.AppDetail(r.Context(), server, app)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	render(w, r, ui.AppDetailPage(ui.AppPageProps{
		PageProps: ui.PageProps{
			Tab:       "Apps",
			CSRF:      h.csrf,
			Server:    server,
			App:       app,
			ActiveRun: detail.ActiveRun,
		},
		Detail: detail,
	}))
}

func (h *Handler) Backups(w http.ResponseWriter, r *http.Request) {
	overview := h.status.Overview(r.Context(), true)
	render(w, r, ui.BackupsPage(ui.PageProps{Tab: "Backups", CSRF: h.csrf, ActiveRun: overview.ActiveRun, Overview: overview}))
}

func (h *Handler) Catalog(w http.ResponseWriter, r *http.Request) {
	entries, err := h.status.Catalog(r.Context())
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	render(w, r, ui.CatalogPage(ui.CatalogPageProps{
		PageProps: ui.PageProps{
			Tab:       "Catalog",
			CSRF:      h.csrf,
			ActiveRun: h.runner.ActiveChange(),
		},
		Entries: entries,
		Error:   errText,
	}))
}
