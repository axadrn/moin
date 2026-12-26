package components

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

func TestAssetTag(t *testing.T) {
	orig := build.Version
	t.Cleanup(func() { build.Version = orig })

	build.Version = "dev"
	tag := AssetTag()
	if !regexp.MustCompile(`^dev-[0-9a-f]{12}$`).MatchString(tag) {
		t.Fatalf("AssetTag() on dev = %q, want dev-<12 hex chars>", tag)
	}
	if again := AssetTag(); again != tag {
		t.Fatalf("AssetTag() not deterministic: %q != %q", again, tag)
	}
	wantURL := "/assets/" + tag + "/components/css/components.css"
	if got := AssetURL("/assets/components/css/components.css"); got != wantURL {
		t.Fatalf("AssetURL() = %q, want %q", got, wantURL)
	}
	if got := AssetURL("/other/file.css"); got != "/other/file.css" {
		t.Fatalf("AssetURL(non-asset) = %q, want /other/file.css", got)
	}

	build.Version = "v1.2.3"
	if got := AssetTag(); got != "v1.2.3" {
		t.Fatalf("AssetTag() on release = %q, want v1.2.3", got)
	}
	if got := AssetURL("/assets/components/css/components.css"); got != "/assets/v1.2.3/components/css/components.css" {
		t.Fatalf("AssetURL() on release = %q", got)
	}
}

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
		"--page-max: 78rem",
		".moin-button",
		".moin-kbd",
		".moin-tabs",
		".moin-sidebar",
		".moin-table",
		".moin-compare",
		".moin-toc",
		".moin-docs-shell",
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
	if strings.Contains(body, "backdrop-filter") {
		t.Errorf("GET css/components.css: must not contain backdrop-filter glassmorphism")
	}
	for _, want := range []string{
		".moin-dialog-foot > #form-back",
		`.moin-notice:is([data-state="running"], [data-state="waiting"])`,
		".moin-field .moin-message",
		"min-height: 2.75rem",
		"touch-action: manipulation",
		"z-index: 2",
		"padding-inline-end: 3.25rem",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET css/components.css: missing %q", want)
		}
	}
	copyBlock := regexp.MustCompile(`\.moin-code > \.moin-copy\s*\{[^}]*z-index:\s*2;[^}]*\}`)
	if !copyBlock.MatchString(body) {
		t.Errorf("GET css/components.css: .moin-code > .moin-copy must set z-index: 2")
	}
	copyBase := regexp.MustCompile(`\.moin-copy\s*\{[^}]*z-index:\s*2;[^}]*touch-action:\s*manipulation;[^}]*\}`)
	if !copyBase.MatchString(body) {
		t.Errorf("GET css/components.css: .moin-copy must set z-index: 2 and touch-action: manipulation")
	}
	tableCode := regexp.MustCompile(`\.moin-table code\s*\{[^}]*white-space:\s*nowrap;[^}]*\}`)
	if !tableCode.MatchString(body) {
		t.Errorf("GET css/components.css: .moin-table code must set white-space: nowrap")
	}
	if !strings.Contains(body, "attr(data-label)") {
		t.Errorf("GET css/components.css: missing attr(data-label) for mobile table cards")
	}
	tableCellMinWidth := regexp.MustCompile(`\.moin-prose \.moin-table td\s*\{[^}]*min-width:\s*13rem;[^}]*\}`)
	if !tableCellMinWidth.MatchString(body) {
		t.Errorf("GET css/components.css: .moin-prose .moin-table td must set min-width: 13rem")
	}
	tableMobileCell := regexp.MustCompile(`\.moin-prose \.moin-table tbody td\s*\{[^}]*max-width:\s*100%;[^}]*overflow-x:\s*auto;[^}]*\}`)
	if !tableMobileCell.MatchString(body) {
		t.Error("GET css/components.css: .moin-prose .moin-table tbody td must set max-width: 100% and overflow-x: auto")
	}
	if strings.Contains(body, ".moin-prose .moin-table td + td") {
		t.Errorf("GET css/components.css: legacy mobile .moin-prose .moin-table td + td rule must be removed")
	}
	proseCodeWrap := regexp.MustCompile(`\.moin-prose\s+:not\(pre\)\s*>\s*code\s*\{[^}]*overflow-wrap:\s*anywhere`)
	if proseCodeWrap.MatchString(body) {
		t.Errorf("GET css/components.css: .moin-prose :not(pre) > code must not set overflow-wrap: anywhere")
	}
	if strings.Contains(body, ".moin-scroll") {
		t.Errorf("GET css/components.css: must not contain legacy .moin-scroll")
	}
	if !strings.Contains(body, `.moin-card .moin-status[data-state="failed"]:not([data-pill], .moin-table *)`) {
		t.Errorf("GET css/components.css: missing .moin-table * exclusion on failed status wrap rule")
	}
	rowsCellWrap := regexp.MustCompile(`\.moin-rows-cell\s*\{[^}]*overflow-wrap:\s*anywhere;[^}]*\}`)
	if !rowsCellWrap.MatchString(body) {
		t.Errorf("GET css/components.css: .moin-rows-cell must set overflow-wrap: anywhere")
	}
}

func TestHandlerJS(t *testing.T) {
	h := Handler(Files)

	req := httptest.NewRequest(http.MethodGet, "/js/components.js", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET js/components.js: got status %d, want %d", rec.Code, http.StatusOK)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/javascript") {
		t.Fatalf("GET js/components.js: got Content-Type %q, want text/javascript", ct)
	}
	body := rec.Body.String()
	order := []string{"data-mode-toggle", "data-copy", "data-docs-open", "moin-toc-link"}
	prev := -1
	for _, want := range order {
		idx := strings.Index(body, want)
		if idx == -1 {
			t.Fatalf("GET js/components.js: missing %q", want)
		}
		if idx <= prev {
			t.Errorf("GET js/components.js: %q appeared out of order", want)
		}
		prev = idx
	}
	for _, want := range []string{
		`execCommand("copy")`,
		"isSecureContext",
		"setSelectionRange",
		`closest(".moin-code")`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET js/components.js: missing %q", want)
		}
	}
}

func TestHandlerHead(t *testing.T) {
	h := Handler(Files)

	for _, tc := range []struct {
		path string
		ct   string
	}{
		{"/css/components.css", "text/css"},
		{"/js/components.js", "text/javascript"},
	} {
		req := httptest.NewRequest(http.MethodHead, tc.path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("HEAD %s: got status %d, want %d", tc.path, rec.Code, http.StatusOK)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, tc.ct) {
			t.Fatalf("HEAD %s: got Content-Type %q, want %s", tc.path, ct, tc.ct)
		}
		if rec.Body.Len() != 0 {
			t.Fatalf("HEAD %s: got non-empty body (%d bytes)", tc.path, rec.Body.Len())
		}
		if rec.Header().Get("Content-Length") == "" {
			t.Fatalf("HEAD %s: missing Content-Length", tc.path)
		}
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
				{"/js/components.js", "data-copy"},
				{"/js/components.js", "data-docs-open"},
				{"/js/components.js", "moin-toc-link"},
				{"/icons/favicon.svg", "<svg"},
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

			fontReq := httptest.NewRequest(http.MethodGet, "/fonts/geist/geist-variable.woff2", nil)
			fontRec := httptest.NewRecorder()
			tc.h.ServeHTTP(fontRec, fontReq)
			if fontRec.Code != http.StatusOK {
				t.Fatalf("GET /fonts/geist/geist-variable.woff2: got status %d, want %d", fontRec.Code, http.StatusOK)
			}
			if fontRec.Body.Len() == 0 {
				t.Fatalf("GET /fonts/geist/geist-variable.woff2: empty body")
			}
		})
	}
}

func TestHandlerBlocksSourceFiles(t *testing.T) {
	for _, tc := range []struct {
		name string
		h    http.Handler
	}{
		{"embed", Handler(Files)},
		{"dirfs", Handler(os.DirFS("."))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, blocked := range []string{
				"/asset.go",
				"/button.templ",
				"/theme/theme.css",
				"/theme/theme.js",
				"/bar.css",
				"/code.js",
				"/fonts/",
				"/icons/",
				"/fonts/../theme.css",
				"/fonts/../../asset.go",
			} {
				req := httptest.NewRequest(http.MethodGet, blocked, nil)
				rec := httptest.NewRecorder()
				tc.h.ServeHTTP(rec, req)
				if rec.Code != http.StatusNotFound {
					t.Errorf("GET %s: got status %d, want %d", blocked, rec.Code, http.StatusNotFound)
				}
			}
		})
	}
}

func TestHandlerNotFoundClearsCacheControl(t *testing.T) {
	h := Handler(Files)
	req := httptest.NewRequest(http.MethodGet, "/icons/missing.svg", nil)
	rec := httptest.NewRecorder()
	rec.Header().Set("Cache-Control", "public, max-age=31536000, immutable")

	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /icons/missing.svg: got status %d, want %d", rec.Code, http.StatusNotFound)
	}
	if got := rec.Header().Get("Cache-Control"); got != "" {
		t.Fatalf("GET /icons/missing.svg: got Cache-Control %q, want empty", got)
	}
}

func TestSharedComponentsRender(t *testing.T) {
	var buf bytes.Buffer
	if err := TOC(TOCProps{Items: []TOCItem{
		{ID: "overview", Text: "Overview"},
		{ID: "details", Text: "Details"},
	}}).Render(context.Background(), &buf); err != nil {
		t.Fatalf("render TOC: %v", err)
	}
	tocHTML := buf.String()
	for _, want := range []string{`class="moin-toc"`, `aria-label="On this page"`, `href="#overview"`, `href="#details"`} {
		if !strings.Contains(tocHTML, want) {
			t.Errorf("TOC HTML missing %q", want)
		}
	}
	if strings.Contains(tocHTML, "data-level") {
		t.Errorf("TOC HTML should not emit data-level: %s", tocHTML)
	}

	buf.Reset()
	if err := Table(TableProps{}).Render(context.Background(), &buf); err != nil {
		t.Fatalf("render Table: %v", err)
	}
	if !strings.Contains(buf.String(), `class="moin-table"`) {
		t.Errorf("Table HTML missing moin-table")
	}

	buf.Reset()
	if err := Sidebar(SidebarProps{ID: "nav", Label: "Navigation", Card: true}).Render(context.Background(), &buf); err != nil {
		t.Fatalf("render Sidebar: %v", err)
	}
	sidebarHTML := buf.String()
	for _, want := range []string{`id="nav"`, `aria-label="Navigation"`, `class="moin-sidebar"`, `data-card`} {
		if !strings.Contains(sidebarHTML, want) {
			t.Errorf("Sidebar HTML missing %q", want)
		}
	}

	buf.Reset()
	if err := Compare(CompareProps{
		Rows: []string{"Backups"},
		Columns: []CompareColumn{{
			Name:     "Tool",
			Featured: true,
			Cells:    []CompareCell{{Mark: "yes", Text: "Built in"}},
		}},
	}).Render(context.Background(), &buf); err != nil {
		t.Fatalf("render Compare: %v", err)
	}
	if !strings.Contains(buf.String(), `class="moin-compare"`) {
		t.Errorf("Compare HTML missing moin-compare")
	}
}
