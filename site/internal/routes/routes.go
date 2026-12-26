package routes

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	catalogfiles "github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/site/assets"
	"github.com/axadrn/moin/site/content"
	"github.com/axadrn/moin/site/internal/config"
	"github.com/axadrn/moin/site/internal/handler"
	"github.com/axadrn/moin/site/internal/middleware"
	"github.com/axadrn/moin/site/internal/service"
)

func New(cfg *config.Config) (http.Handler, error) {
	texts := content.FS(cfg.Development)
	catalogFS := fs.FS(catalogfiles.Files)
	if cfg.Development {
		catalogFS = os.DirFS("../catalog")
	}
	entries, err := service.LoadCatalog(catalogFS)
	if err != nil {
		return nil, err
	}
	docs := service.NewDocs(texts, cfg.Development)
	seo := handler.NewSEOHandler(docs, entries, cfg.AppURL, texts)
	catalogPages := handler.NewCatalogHandler(entries, cfg.AppURL, cfg.Development)

	mux := http.NewServeMux()
	assetRoutes(mux, cfg.Development)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /robots.txt", seo.Robots)
	mux.HandleFunc("GET /sitemap.xml", seo.Sitemap)
	mux.HandleFunc("GET /llms.txt", seo.LLMs)
	mux.HandleFunc("GET /skill.md", seo.Skill)
	mux.HandleFunc("GET /{$}", handler.Home(texts, docs, handler.SiteNumbers(cfg.Development)))
	mux.HandleFunc("GET /docs", handler.Docs(docs))
	mux.HandleFunc("GET /docs.md", handler.Docs(docs))
	mux.Handle("GET /docs/databases", http.RedirectHandler("/docs/backups", http.StatusMovedPermanently))
	mux.Handle("GET /docs/agents", http.RedirectHandler("/docs/teams#agents", http.StatusMovedPermanently))
	mux.Handle("GET /docs/guides/postgres-sqlite-docker-backup-restore", http.RedirectHandler("/docs/backups", http.StatusMovedPermanently))
	mux.Handle("GET /docs/guides/vps-no-open-ports", http.RedirectHandler("/docs/security#no-open-ports", http.StatusMovedPermanently))
	mux.HandleFunc("GET /docs/", handler.Docs(docs))
	mux.HandleFunc("GET /search", handler.NewSiteSearchHandler(docs, entries).Search)
	mux.HandleFunc("GET /roadmap", handler.Roadmap(texts))
	mux.HandleFunc("GET /changelog", handler.Changelog(texts))
	mux.HandleFunc("GET /changelog.xml", handler.ChangelogFeed(texts, cfg.AppURL, build.Name))
	mux.Handle("GET /guides", http.RedirectHandler("/docs/guides", http.StatusMovedPermanently))
	mux.Handle("GET /guides/postgres-sqlite-docker-backup-restore", http.RedirectHandler("/docs/backups", http.StatusMovedPermanently))
	mux.Handle("GET /guides/vps-no-open-ports", http.RedirectHandler("/docs/security#no-open-ports", http.StatusMovedPermanently))
	mux.HandleFunc("GET /guides/{slug}", handler.Guide(docs))
	mux.Handle("GET /security", http.RedirectHandler("/docs/security", http.StatusMovedPermanently))
	mux.HandleFunc("GET /catalog", catalogPages.List)
	mux.HandleFunc("GET /catalog/{slug}", catalogPages.Show)
	mux.HandleFunc("GET /catalog/{slug}/logo", catalogPages.Logo)
	mux.HandleFunc("GET /kill-your-saas-subscriptions", handler.Kill(texts, entries))
	mux.HandleFunc("GET /compare", handler.CompareIndex)
	mux.HandleFunc("GET /compare/{name}", handler.Compare)
	mux.HandleFunc("GET /brand", handler.Brand)
	mux.HandleFunc("GET /legal/{page}", handler.Legal(texts))
	mux.HandleFunc("GET /cli.sh", handler.CLIScript(cfg.AppURL))
	mux.HandleFunc("/", handler.NotFound)

	return middleware.Chain(
		mux,
		middleware.RequestLogging,
		middleware.SecurityHeaders(cfg),
		middleware.RenderContext(cfg.RenderConfig),
	), nil
}

func assetRoutes(mux *http.ServeMux, development bool) {
	files, look := fs.FS(assets.Files), fs.FS(components.Files)
	if development {
		files, look = os.DirFS("assets"), os.DirFS("../internal/ui/components")
	}
	versioned := "/assets/" + components.AssetTag() + "/"
	forever := "public, max-age=31536000, immutable"
	serve := noDirAssets(files, cached(development, forever, http.FileServerFS(files)))
	mux.Handle("GET "+versioned, http.StripPrefix(versioned, serve))
	mux.Handle("GET "+versioned+"components/", cached(development, forever, http.StripPrefix(versioned+"components/", components.Handler(look))))
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, files, "img/favicon.ico")
	})
}

func noDirAssets(files fs.FS, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if info, err := fs.Stat(files, name); err == nil && info.IsDir() {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func cached(development bool, control string, next http.Handler) http.Handler {
	if development || build.Version == "dev" || build.Version == "" {
		control = "no-store"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", control)
		next.ServeHTTP(w, r)
	})
}
