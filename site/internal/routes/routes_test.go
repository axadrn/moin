package routes

import (
	"net/http"
	"net/http/httptest"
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
		"/docs/getting-started":         http.StatusOK,
		"/docs/guides/deploy-astro":     http.StatusOK,
		"/guides":                       http.StatusOK,
		"/guides/deploy-astro":          http.StatusOK,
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
}
