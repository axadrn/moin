package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/axadrn/moin/cloud/internal/config"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
)

func TestAssetRoutesDevCacheControl(t *testing.T) {
	orig := build.Version
	t.Cleanup(func() { build.Version = orig })

	build.Version = "dev"
	handler := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://cloud.moin.run"}}, testCloud(t, "https://cloud.moin.run", nil))

	req := httptest.NewRequest(http.MethodGet, "/assets/"+components.AssetTag()+"/components/css/components.css", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET components.css = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" || strings.Contains(cc, "immutable") {
		t.Errorf("GET components.css on dev build Cache-Control = %q, want no-store without immutable", cc)
	}
	if !strings.Contains(rec.Body.String(), "moin-button") {
		t.Errorf("GET components.css missing moin-button")
	}

	build.Version = "v1.0.0"
	releaseHandler := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://cloud.moin.run"}}, testCloud(t, "https://cloud.moin.run", nil))
	relReq := httptest.NewRequest(http.MethodGet, "/assets/v1.0.0/components/css/components.css", nil)
	relRec := httptest.NewRecorder()
	releaseHandler.ServeHTTP(relRec, relReq)

	if relRec.Code != http.StatusOK {
		t.Fatalf("GET release components.css = %d, want 200", relRec.Code)
	}
	if cc := relRec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("GET release components.css Cache-Control = %q, want immutable", cc)
	}
}

func TestRootRedirectsToDocs(t *testing.T) {
	handler := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://cloud.moin.run"}}, testCloud(t, "https://cloud.moin.run", nil))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("GET / = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "https://moin.run/docs/cloud" {
		t.Errorf("GET / Location = %q, want %q", loc, "https://moin.run/docs/cloud")
	}

	missReq := httptest.NewRequest(http.MethodGet, "/does-not-exist", nil)
	missRec := httptest.NewRecorder()
	handler.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound {
		t.Errorf("GET /does-not-exist = %d, want %d", missRec.Code, http.StatusNotFound)
	}

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/s/acme"},
		{http.MethodGet, "/hb/token"},
		{http.MethodPost, "/hb/token"},
		{http.MethodGet, "/api/cloud/status-pages"},
		{http.MethodPut, "/api/cloud/status-pages/acme"},
		{http.MethodDelete, "/api/cloud/status-pages/acme"},
		{http.MethodGet, "/api/cloud/heartbeats"},
		{http.MethodPost, "/api/cloud/heartbeats"},
		{http.MethodDelete, "/api/cloud/heartbeats/nightly"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, rec.Code, http.StatusNotFound)
		}
	}
}
