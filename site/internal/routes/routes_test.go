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
		"/docs/introduction.md": http.StatusOK,
		"/docs/basics":          http.StatusOK,
		"/docs/basics.md":       http.StatusOK,
		"/docs/guides":          http.StatusOK,
		"/docs/guides.md":       http.StatusOK,
		"/docs/getting-started": http.StatusOK,
		"/docs/interfaces":      http.StatusOK,
		"/docs/security":        http.StatusOK,
		"/docs/what-moin-runs":  http.StatusOK,
		"/docs/shipping":        http.StatusOK,
		"/docs/contributing":    http.StatusOK,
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
		"/docs/":               "/docs",
		"/docs/basics/":        "/docs/basics",
		"/docs/guides/":        "/docs/guides",
		"/guides":              "/docs/guides",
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
	if !strings.Contains(homeBody, `class="moin-surface"`) {
		t.Errorf("GET / did not render alternating surface sections")
	}
	if !strings.Contains(homeBody, `Free to deploy. $49 a year to sleep well.`) || !strings.Contains(homeBody, `Add up your own bills and see what you save`) || strings.Contains(homeBody, `moin-pill-link`) {
		t.Errorf("GET / did not render pricing section without pill link")
	}
	if strings.Contains(homeBody, `moin-pricing-more`) {
		t.Errorf("GET / rendered removed pricing details drawer")
	}
	for _, want := range []string{
		`moin-icon-check`,
		`moin-pricing-lead`,
		`moin-pricing-body`,
		`moin-pricing-rows`,
		`moin-pricing-totals`,
		`Open source`,
		`Yearly`,
		`Save $35`,
		`Monthly`,
		`Install moin for free`,
		`Try free for 30 days`,
		`about $4.08 a month`,
		`$84 a year`,
		`UptimeRobot <s>$12/mo</s>`,
		`Statuspage <s>$29/mo</s>`,
		`Healthchecks.io <s>$20/mo</s>`,
		`SnapShooter <s>$19/mo</s>`,
		`4 tools separately`,
		`$80 / month`,
		`$4.08 / month`,
		`$7 / month`,
		`href="/docs"`,
	} {
		if !strings.Contains(homeBody, want) {
			t.Errorf("GET / pricing section missing %q", want)
		}
	}
	for _, unwanted := range []string{
		`moin-bill`,
		`Replaces $80 a month`,
	} {
		if strings.Contains(homeBody, unwanted) {
			t.Errorf("GET / pricing section rendered unwanted %q", unwanted)
		}
	}
	if !strings.Contains(homeBody, `id="site-mobile-nav"`) {
		t.Errorf("GET / did not render shared mobile menu")
	}
	for _, label := range []string{"Docs", "Catalog", "Pricing"} {
		if !strings.Contains(homeBody, `>`+label+`</a>`) {
			t.Errorf("GET / mobile menu missing %q", label)
		}
	}
	for _, removed := range []string{`href="/docs/basics" class="moin-tab"`, `href="/docs/guides" class="moin-tab"`} {
		if strings.Contains(homeBody, removed) {
			t.Errorf("GET / rendered removed top navbar tab %q", removed)
		}
	}

	for _, check := range []struct {
		path      string
		canonical string
		mdPath    string
		nextHref  string
		wantTOC   bool
	}{
		{"/docs", "https://moin.run/docs", "/docs/introduction.md", "/docs/getting-started", true},
		{"/docs/guides", "https://moin.run/docs/guides", "/docs/guides/introduction.md", "/docs/guides/deploy-nextjs", true},
		{"/docs/basics", "https://moin.run/docs/basics", "/docs/basics/introduction.md", "/docs/basics/from-zero-to-live", true},
	} {
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodGet, check.path, nil)
		handler.ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", check.path, rec.Code)
		}
		if !strings.Contains(body, `id="docs-nav"`) || !strings.Contains(body, `class="moin-sidebar moin-docs-nav"`) || !strings.Contains(body, `aria-current="page"`) {
			t.Errorf("GET %s did not render shared sidebar docs layout with active page", check.path)
		}
		if !strings.Contains(body, `href="/docs" class="moin-tab" aria-current="page">Docs</a>`) {
			t.Errorf("GET %s did not mark Docs navbar tab current", check.path)
		}
		docsIdx := strings.Index(body, `<div class="moin-sidebar-label"><span>Docs</span>`)
		guidesIdx := strings.Index(body, `<div class="moin-sidebar-label"><span>Guides</span>`)
		basicsIdx := strings.Index(body, `<div class="moin-sidebar-label"><span>Basics</span>`)
		if docsIdx < 0 || guidesIdx < 0 || basicsIdx < 0 || !(docsIdx < guidesIdx && guidesIdx < basicsIdx) {
			t.Errorf("GET %s did not render grouped sidebar in order Docs, Guides, Basics", check.path)
		}
		if !strings.Contains(body, `href="`+check.path+`" class="moin-sidebar-link" aria-current="page">`) {
			t.Errorf("GET %s did not highlight Introduction in sidebar", check.path)
		}
		if !strings.Contains(body, `<h1 class="moin-title">Introduction</h1>`) {
			t.Errorf("GET %s did not render Introduction heading", check.path)
		}
		hasTOC := strings.Contains(body, `class="moin-toc"`)
		if hasTOC != check.wantTOC {
			t.Errorf("GET %s rendered shared right TOC = %v, want %v", check.path, hasTOC, check.wantTOC)
		}
		if !strings.Contains(body, `rel="canonical" href="`+check.canonical+`"`) {
			t.Errorf("GET %s did not canonicalize to %s", check.path, check.canonical)
		}
		if !strings.Contains(body, `type="text/markdown" href="`+check.mdPath+`"`) {
			t.Errorf("GET %s did not advertise markdown path %s", check.path, check.mdPath)
		}
		if !strings.Contains(body, `href="`+check.nextHref+`"`) {
			t.Errorf("GET %s missing next link to %s", check.path, check.nextHref)
		}
		if strings.Contains(body, `moin-docs-toc`) {
			t.Errorf("GET %s rendered removed old right TOC class", check.path)
		}
		if strings.Contains(body, `moin-docs-tabs`) {
			t.Errorf("GET %s rendered removed desktop docs tab bar", check.path)
		}
		if strings.Contains(body, `moin-docs-sheet-tabs`) {
			t.Errorf("GET %s rendered redundant docs sheet tabs", check.path)
		}
		if !strings.Contains(body, `id="site-mobile-nav"`) {
			t.Errorf("GET %s did not render shared mobile menu", check.path)
		}
		if got := strings.Count(body, `data-mode-toggle`); got != 1 {
			t.Errorf("GET %s rendered %d theme toggles, want 1 in navbar", check.path, got)
		}
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/docs/security", nil)
	handler.ServeHTTP(rec, req)
	secBody := rec.Body.String()
	if strings.Contains(secBody, `data-level="3"`) {
		t.Errorf("GET /docs/security rendered nested h3 items in TOC")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/catalog", nil)
	handler.ServeHTTP(rec, req)
	catalogBody := rec.Body.String()
	for _, want := range []string{`moin-catalog-split`, `data-site-catalog-search`, `data-site-catalog-cat=""`, `data-site-catalog-section=`, `data-site-catalog-item`, `data-site-catalog-empty`} {
		if !strings.Contains(catalogBody, want) {
			t.Errorf("GET /catalog missing %q", want)
		}
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil)
	handler.ServeHTTP(rec, req)
	sitemap := rec.Body.String()
	for _, want := range []string{
		"<loc>https://moin.run/docs</loc>",
		"<loc>https://moin.run/docs/basics</loc>",
		"<loc>https://moin.run/docs/guides</loc>",
		"<loc>https://moin.run/docs/getting-started</loc>",
	} {
		if !strings.Contains(sitemap, want) {
			t.Errorf("sitemap.xml missing %s", want)
		}
	}
	for _, unwanted := range []string{
		"<loc>https://moin.run/docs/introduction</loc>",
		"<loc>https://moin.run/docs/basics/introduction</loc>",
		"<loc>https://moin.run/docs/guides/introduction</loc>",
	} {
		if strings.Contains(sitemap, unwanted) {
			t.Errorf("sitemap.xml contains duplicate %s", unwanted)
		}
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
	for _, want := range []string{"moin-button", "moin-bar-mobile", "moin-kbd"} {
		if !strings.Contains(cssBody, want) {
			t.Errorf("GET components.css missing %q", want)
		}
	}
}

func TestSkillEndpoint(t *testing.T) {
	handler, err := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://moin.run"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/skill.md", nil)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /skill.md = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/markdown") {
		t.Errorf("GET /skill.md Content-Type = %q, want text/markdown", ct)
	}
	body := rec.Body.String()
	for _, want := range []string{"name: moin", "moin help --json"} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /skill.md missing %q", want)
		}
	}
}

func TestTrailingSlashRedirectsOutsideDocs(t *testing.T) {
	handler, err := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://moin.run"}})
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/catalog/":      "/catalog",
		"/catalog/?q=db": "/catalog?q=db",
		"/changelog/":    "/changelog",
		"/roadmap/":      "/roadmap",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusMovedPermanently {
			t.Errorf("GET %s = %d, want 301", path, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != want {
			t.Errorf("GET %s Location = %q, want %q", path, got, want)
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/catalog/", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST /catalog/ = %d, want 404", rec.Code)
	}
}

func TestAssetDirectoryPathsReturnNotFound(t *testing.T) {
	handler, err := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://moin.run"}})
	if err != nil {
		t.Fatal(err)
	}
	tag := components.AssetTag()
	for _, path := range []string{
		"/assets/" + tag + "/",
		"/assets/" + tag + "/js/",
		"/assets/" + tag + "/js",
		"/assets/" + tag + "/css/",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
			t.Errorf("GET %s Cache-Control = %q, want no immutable header on 404", path, cc)
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/"+tag+"/js/site.js", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("GET site.js = %d, want 200", rec.Code)
	}
}
