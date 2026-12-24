package components

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestHandlerCSS(t *testing.T) {
	h := Handler(Files)

	req := httptest.NewRequest(http.MethodGet, "/css/components.css", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET css/components.css: got status %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("GET css/components.css: got Content-Type %q, want text/css", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"@layer moin-theme, moin-layout, moin-components;",
		"--radius: 0px",
		".moin-button",
		".moin-kbd",
		".moin-tabs",
		".moin-docs-ext",
		".moin-icon-external",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET css/components.css: missing %q", want)
		}
	}
	if !strings.HasPrefix(body, "@layer moin-theme, moin-layout, moin-components;") {
		t.Errorf("GET css/components.css: expected @layer declaration first")
	}
}

func TestHandlerHead(t *testing.T) {
	h := Handler(Files)

	req := httptest.NewRequest(http.MethodHead, "/css/components.css", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD css/components.css: got status %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/css") {
		t.Fatalf("HEAD css/components.css: got Content-Type %q, want text/css", ct)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("HEAD css/components.css: got non-empty body (%d bytes)", rec.Body.Len())
	}
	if rec.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD css/components.css: missing Content-Length")
	}
}

func TestHandlerStaticAndDirFS(t *testing.T) {
	for _, tc := range []struct {
		name string
		h    http.Handler
	}{
		{"embed", Handler(Files)},
		{"dirfs", Handler(os.DirFS("."))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, asset := range []struct {
				path string
				want string
			}{
				{"/js/components.js", "data-mode-toggle"},
				{"/icons/external.svg", "<svg"},
				{"/css/components.css", ".moin-kbd"},
			} {
				req := httptest.NewRequest(http.MethodGet, asset.path, nil)
				rec := httptest.NewRecorder()
				tc.h.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s: got status %d, want %d", asset.path, rec.Code, http.StatusOK)
				}
				if !strings.Contains(rec.Body.String(), asset.want) {
					t.Errorf("GET %s: missing %q", asset.path, asset.want)
				}
			}
		})
	}
}
