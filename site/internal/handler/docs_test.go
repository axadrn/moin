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

func TestDocsRootAndSectionFallbacks(t *testing.T) {
	files := fstest.MapFS{
		"docs/getting-started.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Quickstart\ngroup: Docs\norder: 1\n---\n\n## One\n\n## Two\n"),
		},
		"docs/basics/from-zero-to-live.md": &fstest.MapFile{
			Data: []byte("---\ntitle: From zero to live\ngroup: Basics\norder: 1\n---\n\n## One\n\n## Two\n"),
		},
		"docs/guides/deploy-nextjs.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Next.js\ngroup: Guides\norder: 1\n---\n\n## One\n\n## Two\n"),
		},
	}
	docs := service.NewDocs(files, false)
	h := Docs(docs)

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/docs", "Quickstart"},
		{"/docs/basics", "From zero to live"},
		{"/docs/guides", "Next.js"},
	} {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", tc.path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `<h1 class="moin-title">`+tc.want+`</h1>`) {
			t.Errorf("GET %s did not fall back to %q", tc.path, tc.want)
		}
	}
}

func TestDocsIntroMarkdownEndpoints(t *testing.T) {
	files := fstest.MapFS{
		"docs/introduction.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Introduction\ngroup: Docs\norder: 0\n---\n\nDocs intro.\n"),
		},
		"docs/basics/introduction.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Introduction\ngroup: Basics\norder: 0\n---\n\nBasics intro.\n"),
		},
		"docs/guides/introduction.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Introduction\ngroup: Guides\norder: 0\n---\n\nGuides intro.\n"),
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
		{"/docs/basics.md", "Basics intro."},
		{"/docs/basics/introduction.md", "Basics intro."},
		{"/docs/guides.md", "Guides intro."},
		{"/docs/guides/introduction.md", "Guides intro."},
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

func TestDocsGroupedSidebarOrder(t *testing.T) {
	files := fstest.MapFS{
		"docs/introduction.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Introduction\nnav: Introduction\ngroup: Docs\norder: 0\n---\n\nDocs intro.\n"),
		},
		"docs/getting-started.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Quickstart\ngroup: Docs\norder: 1\n---\n\nStart.\n"),
		},
		"docs/guides/introduction.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Introduction\nnav: Introduction\ngroup: Guides\norder: 0\n---\n\nGuides intro.\n"),
		},
		"docs/guides/deploy-nextjs.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Next.js\ngroup: Guides\norder: 1\n---\n\nNext.\n"),
		},
		"docs/basics/introduction.md": &fstest.MapFile{
			Data: []byte("---\ntitle: Introduction\nnav: Introduction\ngroup: Basics\norder: 0\n---\n\nBasics intro.\n"),
		},
		"docs/basics/from-zero-to-live.md": &fstest.MapFile{
			Data: []byte("---\ntitle: From zero to live\ngroup: Basics\norder: 1\n---\n\nZero.\n"),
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
	docsIdx := strings.Index(body, `<div class="moin-sidebar-label"><span>Docs</span>`)
	guidesIdx := strings.Index(body, `<div class="moin-sidebar-label"><span>Guides</span>`)
	basicsIdx := strings.Index(body, `<div class="moin-sidebar-label"><span>Basics</span>`)
	if docsIdx < 0 || guidesIdx < 0 || basicsIdx < 0 || !(docsIdx < guidesIdx && guidesIdx < basicsIdx) {
		t.Fatalf("sidebar groups missing or out of order: docs=%d guides=%d basics=%d", docsIdx, guidesIdx, basicsIdx)
	}
	for _, href := range []string{`href="/docs"`, `href="/docs/guides"`, `href="/docs/basics"`} {
		if !strings.Contains(body, href) {
			t.Errorf("grouped sidebar missing %s", href)
		}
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
		{"/docs/basics/?q=1", "/docs/basics?q=1"},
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
