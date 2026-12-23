package handler

import (
	"fmt"
	"io/fs"
	"net/http"
	"strings"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/web/ui"
	"github.com/axadrn/moin/protocol"
)

func (h *Handler) Apps(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	overview := h.status.Overview(r.Context(), false, force)
	server := ""
	if len(overview.Servers) > 0 {
		server = overview.Servers[0].Name
	}
	render(w, r, ui.AppsPage(ui.PageProps{Tab: "Apps", CSRF: h.csrf, Server: server, ActiveRun: overview.ActiveRun, Overview: overview}))
}

func (h *Handler) Servers(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	overview := h.status.Overview(r.Context(), false, force)
	render(w, r, ui.ServersPage(ui.PageProps{Tab: "Servers", CSRF: h.csrf, ActiveRun: overview.ActiveRun, Overview: overview}))
}

func (h *Handler) ServerDetail(w http.ResponseWriter, r *http.Request) {
	server := r.PathValue("server")
	force := r.URL.Query().Get("refresh") == "1"
	detail, err := h.status.ServerDetail(r.Context(), server, force)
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
	force := r.URL.Query().Get("refresh") == "1"
	detail, err := h.status.AppDetail(r.Context(), server, app, force)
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
	force := r.URL.Query().Get("refresh") == "1"
	overview := h.status.Overview(r.Context(), true, force)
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
		Servers: h.status.ServerNames(),
		Error:   errText,
	}))
}

func (h *Handler) CatalogLogo(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := protocol.CheckName(slug); err != nil {
		http.NotFound(w, r)
		return
	}
	for _, logo := range []struct{ file, kind string }{
		{"logo.svg", "image/svg+xml"},
		{"logo.png", "image/png"},
	} {
		data, err := fs.ReadFile(catalog.Files, slug+"/"+logo.file)
		if err == nil {
			w.Header().Set("Content-Type", logo.kind)
			w.Header().Set("Cache-Control", "public, max-age=3600")
			_, _ = w.Write(data)
			return
		}
	}
	if _, ok := catalog.Compose(slug); !ok {
		http.NotFound(w, r)
		return
	}
	letter := strings.ToUpper(slug[:1])
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#2c2c2e"/><text x="16" y="21" text-anchor="middle" font-family="system-ui,sans-serif" font-size="15" font-weight="600" fill="#ffffff">%s</text></svg>`, letter)
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(svg))
}
