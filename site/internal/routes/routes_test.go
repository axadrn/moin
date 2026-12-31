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
		"/":                         http.StatusOK,
		"/docs":                     http.StatusOK,
		"/docs.md":                  http.StatusOK,
		"/docs/introduction.md":     http.StatusOK,
		"/docs/basics":              http.StatusNotFound,
		"/docs/basics.md":           http.StatusNotFound,
		"/docs/guides":              http.StatusNotFound,
		"/docs/guides.md":           http.StatusNotFound,
		"/docs/guides/deploy-astro": http.StatusNotFound,
		"/docs/guides/postgres-sqlite-docker-backup-restore": http.StatusNotFound,
		"/docs/guides/vps-no-open-ports":                     http.StatusNotFound,
		"/docs/getting-started":                              http.StatusOK,
		"/docs/interfaces":                                   http.StatusOK,
		"/docs/security":                                     http.StatusOK,
		"/docs/what-moin-runs":                               http.StatusOK,
		"/docs/shipping":                                     http.StatusOK,
		"/docs/contributing":                                 http.StatusOK,
		"/docs/databases":                                    http.StatusMovedPermanently,
		"/docs/agents":                                       http.StatusMovedPermanently,
		"/guides":                                            http.StatusNotFound,
		"/guides/deploy-astro":                               http.StatusNotFound,
		"/guides/postgres-sqlite-docker-backup-restore":      http.StatusNotFound,
		"/guides/vps-no-open-ports":                          http.StatusNotFound,
		"/guides/does-not-exist":                             http.StatusNotFound,
		"/security":                                          http.StatusMovedPermanently,
		"/catalog":                                           http.StatusOK,
		"/catalog/umami":                                     http.StatusOK,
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
		"/docs/":          "/docs",
		"/docs/databases": "/docs/backups",
		"/docs/agents":    "/docs/teams#agents",
		"/security":       "/docs/security",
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
	for _, want := range []string{
		`v2 · Open-source app deployment for your Linux VPS →`,
		`Deploy anything.`,
		`Lose nothing.`,
		`Ship your apps to your own VPS over SSH.`,
		`Works on any 64-bit Linux server (VPS or bare metal): Hetzner, DigitalOcean, Vultr, Linode, Scaleway, OVHcloud, Netcup, and more.`,
		`Born and raised in Hamburg`,
		`Add your Linux VPS`,
		`Deploy your app`,
		`Turn on verified backups`,
		`$ moin server add root@203.0.113.7`,
		`$ moin app deploy`,
		`$ moin backup set --server prod-01 --bucket my-s3-bucket`,
		`Every layer, zero black boxes.`,
		`Everything your app needs.`,
		`One command away.`,
		`Firewall &amp; Private Access`,
		`No open ports with Tailscale and Cloudflare Tunnel.`,
		`Deploys &amp; Rollbacks`,
		`Backups &amp; Restores`,
		`Domains &amp; HTTPS`,
		`href="/docs/what-moin-runs"`,
		`href="/docs/security"`,
		`Explicit volumes`,
		`Zero hidden mounts`,
		`Postgres, SQLite, MySQL, MariaDB, MongoDB, ClickHouse`,
		`Alerts when anything breaks`,
		`Free to deploy. $49 a year to sleep well.`,
		`Add up your own bills and see what you save`,
		`moin-icon-check`,
		`moin-pricing-lead`,
		`moin-pricing-body`,
		`moin-pricing-rows`,
		`moin-pricing-totals`,
		`Open source · Apache-2.0`,
		`Yearly`,
		`Save $35`,
		`Monthly`,
		`Install moin for free`,
		`Try free for 30 days`,
		`about $4.08 a month`,
		`$84 a year`,
		`UptimeRobot <s>$12/mo</s>`,
		`SnapShooter <s>$19/mo</s>`,
		`2 tools separately`,
		`$31 / month`,
		`$4.08 / month`,
		`$7 / month`,
		`href="/docs"`,
	} {
		if !strings.Contains(homeBody, want) {
			t.Errorf("GET / missing %q", want)
		}
	}
	for _, unwanted := range []string{
		`moin-pill-link`,
		`moin-pricing-more`,
		`moin-bill`,
		`Statuspage`,
		`Healthchecks.io`,
		`moin-guides-grid`,
		`moin-marquee`,
		`moin-ifaces`,
		`id="features"`,
		`id="interfaces"`,
		`id="agents"`,
		`id="numbers"`,
		`id="guides"`,
		`laptop`,
		"\u2014",
	} {
		if strings.Contains(homeBody, unwanted) {
			t.Errorf("GET / rendered unwanted %q", unwanted)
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
	for _, removed := range []string{`href="/docs/basics" class="moin-tab"`, `href="/docs/guides" class="moin-tab"`, `href="/docs/guides"`} {
		if strings.Contains(homeBody, removed) {
			t.Errorf("GET / rendered removed link %q", removed)
		}
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/docs", nil)
	handler.ServeHTTP(rec, req)
	docsBody := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Errorf("GET /docs = %d, want 200", rec.Code)
	}
	if !strings.Contains(docsBody, `id="docs-nav"`) || !strings.Contains(docsBody, `class="moin-sidebar moin-docs-nav"`) || !strings.Contains(docsBody, `aria-current="page"`) {
		t.Errorf("GET /docs did not render shared sidebar docs layout with active page")
	}
	if !strings.Contains(docsBody, `href="/docs" class="moin-tab" aria-current="page">Docs</a>`) {
		t.Errorf("GET /docs did not mark Docs navbar tab current")
	}
	if !strings.Contains(docsBody, `<div class="moin-sidebar-label"><span>Docs</span>`) {
		t.Errorf("GET /docs missing Docs sidebar group")
	}
	for _, removedGroup := range []string{`<div class="moin-sidebar-label"><span>Basics</span>`, `<div class="moin-sidebar-label"><span>Guides</span>`} {
		if strings.Contains(docsBody, removedGroup) {
			t.Errorf("GET /docs rendered removed sidebar group %q", removedGroup)
		}
	}
	if !strings.Contains(docsBody, `href="/docs" class="moin-sidebar-link" aria-current="page">`) {
		t.Errorf("GET /docs did not highlight Introduction in sidebar")
	}
	if !strings.Contains(docsBody, `<h1 class="moin-title">Introduction</h1>`) {
		t.Errorf("GET /docs did not render Introduction heading")
	}
	if !strings.Contains(docsBody, `rel="canonical" href="https://moin.run/docs"`) {
		t.Errorf("GET /docs did not canonicalize to https://moin.run/docs")
	}
	if !strings.Contains(docsBody, `type="text/markdown" href="/docs/introduction.md"`) {
		t.Errorf("GET /docs did not advertise markdown path /docs/introduction.md")
	}
	if !strings.Contains(docsBody, `href="/docs/getting-started"`) {
		t.Errorf("GET /docs missing next link to /docs/getting-started")
	}
	if got := strings.Count(docsBody, `data-mode-toggle`); got != 1 {
		t.Errorf("GET /docs rendered %d theme toggles, want 1 in navbar", got)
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
	for _, want := range []string{
		`Open-source apps for your own server.`,
		`One command writes a plain compose.yml and moin.yml into your repo.`,
		`data-catalog-search`,
		`data-catalog-cat=""`,
		`data-catalog-cat="Analytics"`,
		`data-catalog-group="Analytics"`,
		`data-catalog-item`,
		`data-catalog-empty`,
		`Umami`,
		`Plausible`,
		`GlitchTip`,
		`Uptime Kuma`,
		`listmonk`,
		`n8n`,
		`Ghost`,
		`Infisical`,
	} {
		if !strings.Contains(catalogBody, want) {
			t.Errorf("GET /catalog missing %q", want)
		}
	}
	if strings.Contains(catalogBody, `app deploy --catalog`) {
		t.Errorf("GET /catalog names `app deploy --catalog`, which does not exist")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/catalog/umami", nil)
	handler.ServeHTTP(rec, req)
	umamiBody := rec.Body.String()
	if !strings.Contains(umamiBody, `moin init --catalog umami`) {
		t.Errorf("GET /catalog/umami missing `moin init --catalog umami`")
	}
	if !strings.Contains(umamiBody, `More in Analytics.`) || !strings.Contains(umamiBody, `href="/catalog/plausible"`) {
		t.Errorf("GET /catalog/umami does not show the other Analytics apps")
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil)
	handler.ServeHTTP(rec, req)
	sitemap := rec.Body.String()
	for _, want := range []string{
		"<loc>https://moin.run/docs</loc>",
		"<loc>https://moin.run/docs/getting-started</loc>",
		"<loc>https://moin.run/catalog</loc>",
	} {
		if !strings.Contains(sitemap, want) {
			t.Errorf("sitemap.xml missing %s", want)
		}
	}
	for _, unwanted := range []string{
		"<loc>https://moin.run/docs/introduction</loc>",
		"<loc>https://moin.run/docs/basics</loc>",
		"<loc>https://moin.run/docs/basics/introduction</loc>",
		"<loc>https://moin.run/docs/guides</loc>",
		"<loc>https://moin.run/docs/guides/introduction</loc>",
	} {
		if strings.Contains(sitemap, unwanted) {
			t.Errorf("sitemap.xml contains unwanted %s", unwanted)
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

func TestHomeSectionsFollowOnePattern(t *testing.T) {
	handler, err := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: "https://moin.run"}})
	if err != nil {
		t.Fatal(err)
	}
	answer := httptest.NewRecorder()
	handler.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, "/", nil))
	surfaces := strings.Split(answer.Body.String(), `<div class="moin-surface">`)[1:]
	if len(surfaces) < 9 {
		t.Fatalf("the home page has %d sections, want at least 9", len(surfaces))
	}
	for i, surface := range surfaces {
		if sections := strings.Count(surface, `class="moin-band"`); sections != 1 {
			t.Errorf("surface %d holds %d sections, want one each so the spacing stays the same", i+1, sections)
		}
		_, head, found := strings.Cut(surface, `moin-band-head" data-gap="3"`)
		if !found {
			continue
		}
		head, _, _ = strings.Cut(head, "</div>")
		if !strings.Contains(head, "moin-statement") || !strings.Contains(head, "moin-lead") {
			t.Errorf("surface %d needs a title and a subtitle: %s", i+1, head)
		}
	}
}
