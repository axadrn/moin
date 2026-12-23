package routes

import (
	"io/fs"
	"net/http"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/internal/web/handler"
	"github.com/axadrn/moin/internal/web/middleware"
	"github.com/axadrn/moin/internal/web/ui"
)

func New(h *handler.Handler, sec *middleware.Security) http.Handler {
	mux := http.NewServeMux()
	versioned := "/assets/" + build.Version + "/"
	webAssets, err := fs.Sub(ui.Files, "assets")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET "+versioned+"components/", http.StripPrefix(versioned+"components/", http.FileServerFS(components.Files)))
	mux.Handle("GET "+versioned+"web/", http.StripPrefix(versioned+"web/", http.FileServerFS(webAssets)))
	mux.HandleFunc("GET /{$}", h.Apps)
	mux.HandleFunc("GET /servers", h.Servers)
	mux.HandleFunc("GET /servers/{server}", h.ServerDetail)
	mux.HandleFunc("GET /servers/{server}/apps/{app}", h.AppDetail)
	mux.HandleFunc("GET /partials/apps/{server}/{app}", h.AppDetailPartial)
	mux.HandleFunc("GET /partials/apps/{server}/{app}/backups", h.AppBackupsPartial)
	mux.HandleFunc("GET /partials/servers/{server}", h.ServerDetailPartial)
	mux.HandleFunc("GET /partials/backups", h.BackupsPartial)
	mux.HandleFunc("GET /partials/cloud", h.CloudPartial)
	mux.HandleFunc("GET /backups", h.Backups)
	mux.HandleFunc("GET /catalog", h.Catalog)
	mux.HandleFunc("GET /catalog/{slug}/logo", h.CatalogLogo)
	mux.HandleFunc("GET /cloud", h.Cloud)
	mux.HandleFunc("GET /api/commands", h.Commands)
	mux.HandleFunc("POST /api/run", h.Run)
	mux.HandleFunc("GET /api/runs/{id}/events", h.Events)
	mux.HandleFunc("POST /api/runs/{id}/answer", h.Answer)
	mux.HandleFunc("POST /api/runs/{id}/cancel", h.Cancel)
	mux.HandleFunc("POST /api/stop", h.Stop)
	return middleware.Chain(mux, sec.Protect)
}
