package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/axadrn/moin/site/internal/config"
)

func TestPublicRoutes(t *testing.T) {
	handler, err := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://moin.run"}})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{
		"/":                             http.StatusOK,
		"/docs":                         http.StatusOK,
		"/docs.md":                      http.StatusOK,
		"/docs/getting-started":         http.StatusOK,
		"/docs/security":                http.StatusOK,
		"/docs/guides/deploy-astro":     http.StatusOK,
		"/guides":                       http.StatusMovedPermanently,
		"/guides/deploy-astro":          http.StatusMovedPermanently,
		"/guides/does-not-exist":        http.StatusNotFound,
		"/security":                     http.StatusMovedPermanently,
		"/catalog":                      http.StatusOK,
		"/search":                       http.StatusOK,
		"/roadmap":                      http.StatusOK,
		"/changelog":                    http.StatusOK,
		"/changelog.xml":                http.StatusOK,
		"/kill-your-saas-subscriptions": http.StatusOK,
		"/compare":                      http.StatusOK,
		"/brand":                        http.StatusOK,
		"/legal/terms":                  http.StatusOK,
		"/legal/privacy":                http.StatusOK,
		"/cli.sh":                       http.StatusOK,
		"/robots.txt":                   http.StatusOK,
		"/sitemap.xml":                  http.StatusOK,
		"/llms.txt":                     http.StatusOK,
		"/healthz":                      http.StatusNoContent,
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
		"/security":            "/docs/security",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		handler.ServeHTTP(rec, req)
		if got := rec.Header().Get("Location"); got != wantLocation {
			t.Errorf("GET %s Location = %q, want %q", path, got, wantLocation)
		}
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/docs", nil)
	handler.ServeHTTP(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, `id="docs-nav"`) || !strings.Contains(body, `aria-current="page"`) {
		t.Errorf("GET /docs did not render sidebar docs layout with active page")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/docs.md", nil)
	handler.ServeHTTP(rec, req)
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
		t.Errorf("GET /docs.md Content-Type = %q, want text/markdown", rec.Header().Get("Content-Type"))
	}
}
