package handler

import (
	"net/http"
	"net/http/httptest"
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
