package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/site/internal/config"
)

func TestPublicRoutes(t *testing.T) {
	handler, err := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://moin.run"}})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{
		"/":                     http.StatusOK,
		"/docs":                 http.StatusOK,
		"/docs.md":              http.StatusOK,
		"/docs/getting-started": http.StatusOK,
		"/docs/interfaces":      http.StatusOK,
		"/docs/security":        http.StatusOK,
		"/docs/what-moin-runs":  http.StatusOK,
		"/docs/shipping":        http.StatusOK,
		"/docs/databases":       http.StatusMovedPermanently,
		"/docs/agents":          http.StatusMovedPermanently,
		"/docs/guides/postgres-sqlite-docker-backup-restore": http.StatusMovedPermanently,
		"/docs/guides/vps-no-open-ports":                     http.StatusMovedPermanently,
		"/docs/guides/deploy-astro":                          http.StatusOK,
		"/guides":                                            http.StatusMovedPermanently,
		"/guides/deploy-astro":                               http.StatusMovedPermanently,
		"/guides/postgres-sqlite-docker-backup-restore":      http.StatusMovedPermanently,
		"/guides/vps-no-open-ports":                          http.StatusMovedPermanently,
		"/guides/does-not-exist":                             http.StatusNotFound,
		"/security":                                          http.StatusMovedPermanently,
		"/catalog":                                           http.StatusOK,
		"/search":                                            http.StatusOK,
		"/roadmap":                                           http.StatusOK,
		"/changelog":                                         http.StatusOK,
		"/changelog.xml":                                     http.StatusOK,
		"/kill-your-saas-subscriptions":                      http.StatusOK,
		"/compare":                                           http.StatusOK,
		"/brand":                                             http.StatusOK,
		"/legal/terms":                                       http.StatusOK,
		"/legal/privacy":                                     http.StatusOK,
		"/cli.sh":                                            http.StatusOK,
		"/robots.txt":                                        http.StatusOK,
		"/sitemap.xml":                                       http.StatusOK,
		"/llms.txt":                                          http.StatusOK,
		"/healthz":                                           http.StatusNoContent,
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}

	for path, wantLocation := range map[string]string{
		"/guides":              "/docs/guides/deploy-nextjs",
		"/guides/deploy-astro": "/docs/guides/deploy-astro",
		"/guides/postgres-sqlite-docker-backup-restore":      "/docs/backups",
		"/guides/vps-no-open-ports":                          "/docs/security#no-open-ports",
		"/docs/databases":                                    "/docs/backups",
		"/docs/agents":                                       "/docs/teams#agents",
		"/docs/guides/postgres-sqlite-docker-backup-restore": "/docs/backups",
		"/docs/guides/vps-no-open-ports":                     "/docs/security#no-open-ports",
		"/security":                                          "/docs/security",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		handler.ServeHTTP(rec, req)
		if got := rec.Header().Get("Location"); got != wantLocation {
			t.Errorf("GET %s Location = %q, want %q", path, got, wantLocation)
		}
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	handler.ServeHTTP(rec, req)
	homeBody := rec.Body.String()
	if got := strings.Count(homeBody, `data-mode-toggle`); got != 1 {
		t.Errorf("GET / rendered %d theme toggles, want 1 in navbar", got)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/docs", nil)
	handler.ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, `id="docs-nav"`) || !strings.Contains(body, `class="moin-sidebar moin-docs-nav"`) || !strings.Contains(body, `aria-current="page"`) {
		t.Errorf("GET /docs did not render shared sidebar docs layout with active page")
	}
	if !strings.Contains(body, `class="moin-toc"`) {
		t.Errorf("GET /docs did not render shared right TOC")
	}
	if strings.Contains(body, `moin-docs-toc`) {
		t.Errorf("GET /docs rendered removed old right TOC class")
	}
	if strings.Contains(body, `moin-docs-tabs`) {
		t.Errorf("GET /docs rendered removed desktop docs tab bar")
	}
	if !strings.Contains(body, `moin-docs-sheet-tabs`) {
		t.Errorf("GET /docs did not render mobile sheet section tabs")
	}
	if got := strings.Count(body, `data-mode-toggle`); got != 1 {
		t.Errorf("GET /docs rendered %d theme toggles, want 1 in navbar", got)
	}
	if !strings.Contains(body, `rel="canonical" href="https://moin.run/docs/getting-started"`) {
		t.Errorf("GET /docs did not canonicalize to /docs/getting-started")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil)
	handler.ServeHTTP(rec, req)
	sitemap := rec.Body.String()
	if strings.Contains(sitemap, "<loc>https://moin.run/docs</loc>") {
		t.Errorf("sitemap.xml contains duplicate /docs entry alongside /docs/getting-started")
	}
	if !strings.Contains(sitemap, "<loc>https://moin.run/docs/getting-started</loc>") {
		t.Errorf("sitemap.xml missing /docs/getting-started entry")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/docs.md", nil)
	handler.ServeHTTP(rec, req)
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
		t.Errorf("GET /docs.md Content-Type = %q, want text/markdown", rec.Header().Get("Content-Type"))
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/assets/"+components.AssetTag()+"/components/css/components.css", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("GET components.css = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" || strings.Contains(cc, "immutable") {
		t.Errorf("GET components.css on dev build Cache-Control = %q, want no-store without immutable", cc)
	}
	cssBody := rec.Body.String()
	for _, want := range []string{"moin-button", "moin-docs-sheet-tabs", "moin-kbd"} {
		if !strings.Contains(cssBody, want) {
			t.Errorf("GET components.css missing %q", want)
		}
	}
}
