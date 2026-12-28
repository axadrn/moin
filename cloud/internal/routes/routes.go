package routes

import (
	"io/fs"
	"net/http"
	"os"

	"github.com/axadrn/moin/cloud/assets"
	"github.com/axadrn/moin/cloud/internal/config"
	"github.com/axadrn/moin/cloud/internal/handler"
	"github.com/axadrn/moin/cloud/internal/middleware"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/docsurl"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/internal/ui/components"
)

func New(cfg *config.Config, cloud *handler.Cloud) http.Handler {
	mux := http.NewServeMux()
	files, look := fs.FS(assets.Files), fs.FS(components.Files)
	if cfg.Development {
		files, look = os.DirFS("assets"), os.DirFS("../internal/ui/components")
	}
	versioned := "/assets/" + components.AssetTag() + "/"
	cacheControl := "public, max-age=31536000, immutable"
	if cfg.Development || build.Version == "dev" || build.Version == "" {
		cacheControl = "no-store"
	}
	mux.Handle("GET "+versioned, withCacheControl(cacheControl, http.StripPrefix(versioned, http.FileServerFS(files))))
	mux.Handle("GET "+versioned+"components/", withCacheControl(cacheControl, http.StripPrefix(versioned+"components/", components.Handler(look))))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, files, "img/favicon.ico")
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, docsurl.URL("cloud"), http.StatusFound)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /login", cloud.Login)
	mux.HandleFunc("POST /login", cloud.SendLink)
	mux.HandleFunc("GET /login/link", cloud.LinkPage)
	mux.HandleFunc("POST /login/link", cloud.UseLink)
	mux.HandleFunc("GET /auth/github", cloud.GitHubStart)
	mux.HandleFunc("GET /auth/github/callback", cloud.GitHubBack)
	mux.HandleFunc("POST /logout", cloud.SignOut)
	mux.HandleFunc("GET /cli", cloud.CLIPage)
	mux.HandleFunc("POST /cli", cloud.AllowCLI)
	mux.HandleFunc("GET /done", cloud.Done)

	mux.HandleFunc("POST /webhooks/payment", cloud.StripeWebhook)
	mux.HandleFunc("POST /api/cli/login", cloud.StartCLILogin)
	mux.HandleFunc("POST /api/cli/login/finish", cloud.FinishCLILogin)
	mux.HandleFunc("POST /api/cli/logout", cloud.CLILogout)
	mux.HandleFunc("GET /api/cloud", cloud.CLIWorkspace)
	mux.HandleFunc("POST /api/cloud/billing", cloud.CLIBilling)
	mux.HandleFunc("POST /api/cloud/servers", cloud.ConnectServer)
	mux.HandleFunc("DELETE /api/cloud/servers/{name}", cloud.DisconnectServer)
	mux.HandleFunc("POST "+report.Path, cloud.Report)
	mux.HandleFunc("POST /api/backups", cloud.StartBackup)
	mux.HandleFunc("POST /api/backups/{id}/done", cloud.BackupDone)
	mux.HandleFunc("GET /api/cloud/backups", cloud.CLIBackups)
	mux.HandleFunc("POST /api/cloud/backups/{id}/download", cloud.CLIDownload)

	return middleware.Chain(
		mux,
		middleware.RequestLogging,
		middleware.SecurityHeaders(),
		middleware.VaryCookie,
	)
}

func withCacheControl(control string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", control)
		next.ServeHTTP(w, r)
	})
}
