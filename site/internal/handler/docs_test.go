package handler

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/axadrn/moin/site/internal/service"
)

func TestDocsRootFallbackAndGuidesNotFound(t *testing.T) {
	files := fstest.MapFS{
		"docs/getting-started.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Quickstart\ngroup: Docs\norder: 1\n---\n\n## One\n\n## Two\n"),
		},
		"docs/guides/deploy-nextjs.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Next.js\ngroup: Guides\norder: 1\n---\n\n## One\n\n## Two\n"),
		},
	}
	docs := service.NewDocs(files, false)
	h := Docs(docs)

	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /docs = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `<h1 class="moin-title">Quickstart</h1>`) {
		t.Errorf("GET /docs did not fall back to Quickstart")
	}

	for _, path := range []string{"/docs/guides", "/docs/guides.md", "/docs/guides/deploy-nextjs"} {
		rec = httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}

func TestDocsIntroMarkdownEndpoints(t *testing.T) {
	files := fstest.MapFS{
		"docs/introduction.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Introduction\ngroup: Docs\norder: 0\n---\n\nDocs intro.\n"),
		},
	}
	docs := service.NewDocs(files, false)
	h := Docs(docs)

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/docs.md", "# Docs"},
		{"/docs/introduction.md", "Docs intro."},
	} {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", tc.path, rec.Code)
		}
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/markdown") {
			t.Errorf("GET %s Content-Type = %q, want text/markdown", tc.path, rec.Header().Get("Content-Type"))
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("GET %s body missing %q", tc.path, tc.want)
		}
	}
}

func TestDocsSidebarHasOnlyDocsGroup(t *testing.T) {
	files := fstest.MapFS{
		"docs/introduction.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Introduction\nnav: Introduction\ngroup: Docs\norder: 0\n---\n\nDocs intro.\n"),
		},
		"docs/getting-started.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Quickstart\ngroup: Docs\norder: 1\n---\n\nStart.\n"),
		},
	}
	docs := service.NewDocs(files, false)
	h := Docs(docs)

	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/docs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /docs = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<div class="moin-sidebar-label"><span>Docs</span>`) {
		t.Fatalf("sidebar missing Docs group")
	}
	if strings.Contains(body, `<div class="moin-sidebar-label"><span>Guides</span>`) {
		t.Errorf("sidebar rendered removed Guides group")
	}
	if !strings.Contains(body, `href="/docs"`) {
		t.Errorf("sidebar missing /docs link")
	}
}

func TestRedirectTrailingSlashRejectsOpenRedirects(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  *url.URL
	}{
		{"backslash", &url.URL{Path: `/\evil.com/`}},
		{"encoded_backslash", &url.URL{Path: `/\evil.com/`, RawPath: `/%5Cevil.com/`}},
		{"double_slash", &url.URL{Path: `//evil.com/`}},
		{"encoded_double_slash", &url.URL{Path: `//evil.com/`, RawPath: `/%2Fevil.com/`}},
		{"triple_slash", &url.URL{Path: `///`}},
		{"nested_backslash", &url.URL{Path: `/docs/\evil.com/`}},
		{"root", &url.URL{Path: `/`}},
	} {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := &http.Request{Method: http.MethodGet, URL: tc.url}
			if RedirectTrailingSlash(rec, req) {
				t.Errorf("RedirectTrailingSlash(%q) redirected to %q, want false", tc.url.String(), rec.Header().Get("Location"))
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Errorf("RedirectTrailingSlash(%q) set Location = %q, want empty", tc.url.String(), loc)
			}
		})
	}

	for _, tc := range []struct {
		target string
		want   string
	}{
		{"/docs/", "/docs"},
		{"/docs/security/?q=1", "/docs/security?q=1"},
		{"/docs/foo%20bar/", "/docs/foo%20bar"},
	} {
		t.Run("allow_"+tc.target, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			if !RedirectTrailingSlash(rec, req) {
				t.Fatalf("RedirectTrailingSlash(%q) = false, want true", tc.target)
			}
			if rec.Code != http.StatusMovedPermanently {
				t.Errorf("status = %d, want 301", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != tc.want {
				t.Errorf("Location = %q, want %q", got, tc.want)
			}
		})
	}
}
