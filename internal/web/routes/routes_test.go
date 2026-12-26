package routes

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/internal/web/handler"
	"github.com/axadrn/moin/internal/web/middleware"
	"github.com/axadrn/moin/internal/web/model"
	"github.com/axadrn/moin/internal/web/service"
	"github.com/axadrn/moin/internal/web/ui"
)

func TestRoutesServeAssetsAndPages(t *testing.T) {
	const host = "127.0.0.1:41234"
	runnerSvc := service.NewRunner(context.Background(), "", nil)
	defer runnerSvc.Close()
	statusSvc := service.NewStatus(model.Options{}, runnerSvc)
	h := handler.New(runnerSvc, statusSvc, "csrf-token", func() {})
	sec := middleware.NewSecurity(host, "boot-token", "session-token", "csrf-token")
	srv := New(h, sec)

	bootReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/?token=boot-token", nil)
	bootReq.Host = host
	bootRes := httptest.NewRecorder()
	srv.ServeHTTP(bootRes, bootReq)
	if bootRes.Code != http.StatusSeeOther {
		t.Fatalf("boot status = %d, want 303", bootRes.Code)
	}
	cookies := bootRes.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("missing session cookie")
	}

	versioned := "/assets/" + components.AssetTag() + "/"
	cases := []struct {
		path string
		want string
	}{
		{versioned + "web/web.js", "data-web-csrf"},
		{versioned + "components/css/components.css", "moin-button"},
		{versioned + "components/js/components.js", "data-mode-toggle"},
		{versioned + "components/icons/favicon.svg", "<svg"},
		{"/", "Apps"},
		{"/servers", "Servers"},
		{"/backups", "Backups"},
		{"/catalog", "Catalog"},
		{"/cloud", "Cloud"},
		{"/catalog/umami/logo", "<svg"},
		{"/api/commands", "null"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+tc.path, nil)
		req.Host = host
		req.AddCookie(cookies[0])
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", tc.path, res.Code)
			continue
		}
		if tc.want != "" && !strings.Contains(res.Body.String(), tc.want) {
			t.Errorf("GET %s missing %q", tc.path, tc.want)
		}
	}

	headReq := httptest.NewRequest(http.MethodHead, "http://"+host+versioned+"web/web.js", nil)
	headReq.Host = host
	headReq.AddCookie(cookies[0])
	headRes := httptest.NewRecorder()
	srv.ServeHTTP(headRes, headReq)
	if headRes.Code != http.StatusOK {
		t.Errorf("HEAD web.js = %d, want 200", headRes.Code)
	}
	if ct := headRes.Header().Get("Content-Type"); !strings.Contains(ct, "text/javascript") {
		t.Errorf("HEAD web.js Content-Type = %q, want text/javascript", ct)
	}
	if headRes.Body.Len() != 0 {
		t.Errorf("HEAD web.js wrote %d body bytes, want 0", headRes.Body.Len())
	}

	jsReq := httptest.NewRequest(http.MethodGet, "http://"+host+versioned+"web/web.js", nil)
	jsReq.Host = host
	jsReq.AddCookie(cookies[0])
	jsRes := httptest.NewRecorder()
	srv.ServeHTTP(jsRes, jsReq)
	jsBody := jsRes.Body.String()
	if ct := jsRes.Header().Get("Content-Type"); !strings.Contains(ct, "text/javascript") {
		t.Errorf("GET web.js Content-Type = %q, want text/javascript", ct)
	}
	for _, want := range []string{"(() => {", "data-web-csrf", "data-context-docs", "ArrowRight", "Ctrl+K", `setOutputState("done"`, `showToast("done"`} {
		if !strings.Contains(jsBody, want) {
			t.Errorf("GET web.js missing %q", want)
		}
	}
	if strings.Contains(jsBody, `setOutputState("live"`) {
		t.Errorf("GET web.js must use done state instead of live for finished runs")
	}

	homeReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil)
	homeReq.Host = host
	homeReq.AddCookie(cookies[0])
	homeRes := httptest.NewRecorder()
	srv.ServeHTTP(homeRes, homeReq)
	homeBody := homeRes.Body.String()
	if !strings.Contains(homeBody, `class="moin-button" data-open-palette="">`) {
		t.Errorf("navbar Commands button must be visible (non-quiet, non-compact)")
	}
	if !strings.Contains(homeBody, `class="moin-button" data-kind="danger" data-stop-web=""`) {
		t.Errorf("navbar Quit button must be visible danger (non-quiet, non-compact)")
	}
	if !strings.Contains(homeBody, `href="https://`+build.Name+`.run/docs"`) {
		t.Errorf("navbar missing Docs external link")
	}
	if strings.Contains(homeBody, `data-line`) {
		t.Errorf("tabs must render as soft block tabs without data-line")
	}
	if header, _, ok := strings.Cut(homeBody, "</header>"); ok && strings.Contains(header, `data-compact`) {
		t.Errorf("navbar buttons must share unified height without data-compact")
	}
	if _, afterMain, ok := strings.Cut(homeBody, "<main"); ok {
		if mainPart, _, ok := strings.Cut(afterMain, "</main>"); ok && strings.Contains(mainPart, `data-compact`) {
			t.Errorf("page content buttons must share unified height without data-compact")
		}
	}
	if !strings.Contains(homeBody, `class="moin-kbd"`) {
		t.Errorf("shortcut bar and help dialog must use moin-kbd")
	}
	if !strings.Contains(homeBody, `data-context-docs=""`) {
		t.Errorf("page missing context docs link")
	}
	if !strings.Contains(homeBody, `rel="icon"`) || !strings.Contains(homeBody, `components/icons/favicon.svg`) {
		t.Errorf("page missing svg favicon link")
	}

	favReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/favicon.ico", nil)
	favReq.Host = host
	favReq.AddCookie(cookies[0])
	favRes := httptest.NewRecorder()
	srv.ServeHTTP(favRes, favReq)
	if favRes.Code != http.StatusNoContent {
		t.Errorf("GET /favicon.ico = %d, want 204", favRes.Code)
	}

	missReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/catalog/nonexistent-app-xyz/logo", nil)
	missReq.Host = host
	missReq.AddCookie(cookies[0])
	missRes := httptest.NewRecorder()
	srv.ServeHTTP(missRes, missReq)
	if missRes.Code != http.StatusNotFound {
		t.Errorf("GET missing catalog logo = %d, want 404", missRes.Code)
	}
}

func TestPartialRoutes(t *testing.T) {
	const host = "127.0.0.1:41235"
	fakeBin := filepath.Join(t.TempDir(), "fake-cli")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\necho '[]'\n"), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	runnerSvc := service.NewRunner(context.Background(), "", nil)
	defer runnerSvc.Close()
	opts := model.Options{
		Binary: fakeBin,
		Servers: func() ([]string, error) {
			return []string{"alpha"}, nil
		},
		Status: func(_ context.Context, server string) (daemon.Status, error) {
			return daemon.Status{
				Version: build.Version,
				Apps: []daemon.AppStatus{
					{Name: "web", Deploy: 2, Running: true},
				},
			}, nil
		},
		Bucket: func(_ context.Context, _ string) (daemon.BucketCheck, *daemon.BackupKey, error) {
			return daemon.BucketCheck{}, nil, nil
		},
	}
	statusSvc := service.NewStatus(opts, runnerSvc)
	h := handler.New(runnerSvc, statusSvc, "csrf-token", func() {})
	sec := middleware.NewSecurity(host, "boot-token", "session-token", "csrf-token")
	srv := New(h, sec)

	bootReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/?token=boot-token", nil)
	bootReq.Host = host
	bootRes := httptest.NewRecorder()
	srv.ServeHTTP(bootRes, bootReq)
	cookies := bootRes.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("missing session cookie")
	}

	cases := []struct {
		path string
		code int
		want string
	}{
		{"/partials/apps/BAD_NAME/web", http.StatusBadRequest, ""},
		{"/partials/apps/alpha/BAD_NAME", http.StatusBadRequest, ""},
		{"/partials/servers/BAD_NAME", http.StatusBadRequest, ""},
		{"/partials/apps/alpha/missing", http.StatusNotFound, ""},
		{"/partials/apps/alpha/web", http.StatusOK, "Domains"},
		{"/partials/apps/alpha/web?tab=overview", http.StatusOK, "Overview"},
		{"/partials/apps/alpha/web?tab=env&body=1", http.StatusOK, "Env vars"},
		{"/partials/apps/alpha/web?tab=domains&body=1", http.StatusOK, "Add domain"},
		{"/partials/servers/alpha", http.StatusOK, "Tailscale SSH"},
		{"/partials/servers/alpha?tab=overview", http.StatusOK, "Access"},
		{"/partials/servers/alpha?tab=top&body=1", http.StatusOK, "Server resources"},
		{"/partials/servers/alpha?tab=history&body=1", http.StatusOK, "Change history"},
		{"/partials/servers/alpha?tab=settings&body=1", http.StatusOK, "Danger zone"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+tc.path, nil)
		req.Host = host
		req.AddCookie(cookies[0])
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, req)
		if res.Code != tc.code {
			t.Errorf("GET %s = %d, want %d", tc.path, res.Code, tc.code)
			continue
		}
		if tc.want != "" && !strings.Contains(res.Body.String(), tc.want) {
			t.Errorf("GET %s missing %q", tc.path, tc.want)
		}
		if tc.code == http.StatusOK && strings.Contains(res.Body.String(), "<!doctype html>") {
			t.Errorf("GET %s returned full document instead of fragment", tc.path)
		}
		if strings.Contains(tc.path, "body=1") && strings.Contains(res.Body.String(), "data-subtab-url=") {
			t.Errorf("GET %s returned sub-tab header in body-only response", tc.path)
		}
	}

	statusSvc.RecordPendingChange("alpha", "web", "env")
	statusSvc.RecordPendingChange("alpha", "web", "domains")
	req := httptest.NewRequest(http.MethodGet, "http://"+host+"/partials/apps/alpha/web?tab=overview", nil)
	req.Host = host
	req.AddCookie(cookies[0])
	res := httptest.NewRecorder()
	srv.ServeHTTP(res, req)
	body := res.Body.String()
	if !strings.Contains(body, "Restart · 2") {
		t.Errorf("expected inline primary Restart · 2 button, got:\n%s", body)
	}
	if !strings.Contains(body, "Pending changes: env, domains") {
		t.Errorf("expected quiet pending changes line, got:\n%s", body)
	}
	if strings.Contains(body, `data-state="waiting"`) {
		t.Errorf("expected yellow pending alarm notice box to be removed, got:\n%s", body)
	}
	if strings.Count(body, "Restart · 2") != 1 {
		t.Errorf("expected exactly one Restart button, got %d", strings.Count(body, "Restart · 2"))
	}

	appReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/servers/alpha/apps/web", nil)
	appReq.Host = host
	appReq.AddCookie(cookies[0])
	appRes := httptest.NewRecorder()
	srv.ServeHTTP(appRes, appReq)
	if appRes.Code != http.StatusOK {
		t.Fatalf("GET /servers/alpha/apps/web = %d, want 200", appRes.Code)
	}
	appBody := appRes.Body.String()
	if strings.Count(appBody, "Restart · 2") != 1 {
		t.Errorf("expected exactly one Restart button on direct AppDetailPage, got %d", strings.Count(appBody, "Restart · 2"))
	}
	if !strings.Contains(appBody, `class="moin-stack" data-subtab-body`) {
		t.Errorf("expected moin-stack wrapper on AppDetailPage subtab body")
	}
	if !strings.Contains(appBody, `data-app-deploy="v2"`) {
		t.Errorf("expected data-app-deploy=v2 on AppDetailPane")
	}
	if strings.Contains(appBody, `<span class="moin-muted">custom</span>`) {
		t.Errorf("App Overview Source custom must not be wrapped in moin-muted")
	}

	srvReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/servers/alpha", nil)
	srvReq.Host = host
	srvReq.AddCookie(cookies[0])
	srvRes := httptest.NewRecorder()
	srv.ServeHTTP(srvRes, srvReq)
	if srvRes.Code != http.StatusOK {
		t.Fatalf("GET /servers/alpha = %d, want 200", srvRes.Code)
	}
	srvBody := srvRes.Body.String()
	if strings.Contains(srvBody, "moin-sec-grid") {
		t.Errorf("expected flat rows instead of nested moin-sec-grid on ServerDetailPage")
	}
	if !strings.Contains(srvBody, `class="moin-stack" data-subtab-body`) {
		t.Errorf("expected moin-stack wrapper on ServerDetailPage subtab body")
	}
	if !strings.Contains(srvBody, `data-server-state="live"`) || !strings.Contains(srvBody, `data-server-cloud="false"`) {
		t.Errorf("expected server sync data attributes on ServerDetailPane")
	}
	if strings.Contains(srvBody, `class="moin-master-tag"`) {
		t.Errorf("serversMaster must use quiet moin-master-meta instead of moin-master-tag")
	}
	if strings.Contains(srvBody, `data-line`) {
		t.Errorf("server sub-tabs must not use data-line")
	}
	for _, want := range []string{"Create server", `&#34;command&#34;:[&#34;server&#34;,&#34;create&#34;]`, `?tab=top`, `?tab=history`} {
		if !strings.Contains(srvBody, want) {
			t.Errorf("ServerDetailPage missing %q", want)
		}
	}
	if strings.Contains(srvBody, `&#34;flag&#34;:&#34;token&#34;`) {
		t.Errorf("Create server modal must never pass token as CLI flag")
	}

	settingsReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/partials/servers/alpha?tab=settings&body=1", nil)
	settingsReq.Host = host
	settingsReq.AddCookie(cookies[0])
	settingsRes := httptest.NewRecorder()
	srv.ServeHTTP(settingsRes, settingsReq)
	settingsBody := settingsRes.Body.String()
	for _, want := range []string{
		"Force remove (apps still running or server gone)",
		`&#34;flag&#34;:&#34;force&#34;`,
		"checkbox",
		`data-context-docs=""`,
		"https://" + build.Name + ".run/docs/config",
	} {
		if !strings.Contains(settingsBody, want) {
			t.Errorf("Server Settings missing %q", want)
		}
	}
	if idx := strings.Index(settingsBody, `&#34;title&#34;:&#34;Remove alpha&#34;`); idx < 0 {
		t.Errorf("Server Settings missing Remove alpha modal spec")
	} else {
		specEnd := strings.Index(settingsBody[idx:], `">`)
		spec := settingsBody[idx:]
		if specEnd > 0 {
			spec = spec[:specEnd]
		}
		if strings.Contains(spec, `&#34;context&#34;`) {
			t.Errorf("removeServerModal must not emit orphan context field: %s", spec)
		}
		if strings.Contains(spec, `&#34;flag&#34;:&#34;--force&#34;`) {
			t.Errorf("removeServerModal flag must be force without leading --: %s", spec)
		}
	}

	appSettingsReq := httptest.NewRequest(http.MethodGet, "http://"+host+"/partials/apps/alpha/web?tab=settings&body=1", nil)
	appSettingsReq.Host = host
	appSettingsReq.AddCookie(cookies[0])
	appSettingsRes := httptest.NewRecorder()
	srv.ServeHTTP(appSettingsRes, appSettingsReq)
	appSettingsBody := appSettingsRes.Body.String()
	if strings.Contains(appSettingsBody, `data-kind="danger" data-quiet`) || strings.Contains(appSettingsBody, `data-quiet="" data-kind="danger"`) {
		t.Errorf("rowConfirmDangerButton must not emit data-quiet")
	}

	var cloudBuf bytes.Buffer
	if err := ui.CloudContent(model.CloudView{
		SignedIn: true,
		Servers:  []model.CloudServerView{{Name: "alpha", Cloud: true}},
	}, "", "").Render(context.Background(), &cloudBuf); err != nil {
		t.Fatalf("render CloudContent: %v", err)
	}
	cloudBody := cloudBuf.String()
	if !strings.Contains(cloudBody, `data-master-filter`) {
		t.Errorf("CloudContent missing data-master-filter")
	}
	if !strings.Contains(cloudBody, `data-kind="danger"`) || !strings.Contains(cloudBody, `Disconnect`) {
		t.Errorf("CloudContent missing Disconnect danger button")
	}
	if strings.Contains(cloudBody, `data-quiet`) {
		t.Errorf("rowConfirmDangerButton in CloudContent must not emit data-quiet")
	}
	for _, want := range []string{"/cloud?view=status", "Status pages", "/cloud?view=heartbeats", "Heartbeats"} {
		if !strings.Contains(cloudBody, want) {
			t.Errorf("CloudContent sidebar missing %q", want)
		}
	}

	for _, tc := range []struct {
		path string
		want string
	}{
		{"/cloud?view=status", `/partials/cloud?view=status`},
		{"/cloud?view=heartbeats", `/partials/cloud?view=heartbeats`},
	} {
		cReq := httptest.NewRequest(http.MethodGet, "http://"+host+tc.path, nil)
		cReq.Host = host
		cReq.AddCookie(cookies[0])
		cRes := httptest.NewRecorder()
		srv.ServeHTTP(cRes, cReq)
		if cRes.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", tc.path, cRes.Code)
			continue
		}
		if !strings.Contains(cRes.Body.String(), tc.want) {
			t.Errorf("GET %s missing preserved view URL %q", tc.path, tc.want)
		}
	}

	var backupsBuf bytes.Buffer
	if err := ui.BackupsContent(model.Overview{
		Backups: []model.BackupView{{
			Server:   "alpha",
			App:      "web",
			Database: "postgres",
			Count:    1,
			Snapshots: []model.SnapshotView{{
				ID:      "20261224T000000Z-123456",
				Where:   "bucket",
				Target:  "bucket",
				Ago:     "1h ago",
				Size:    4096,
				Checked: true,
			}},
		}},
	}, 0).Render(context.Background(), &backupsBuf); err != nil {
		t.Fatalf("render BackupsContent: %v", err)
	}
	backupsBody := backupsBuf.String()
	for _, want := range []string{
		`class="moin-sidebar moin-master"`,
		`class="moin-table-wrap"`,
		`class="moin-table" data-snap-table`,
		`data-snap-row`,
		`data-snap-target="bucket"`,
		`data-snap-empty`,
	} {
		if !strings.Contains(backupsBody, want) {
			t.Errorf("BackupsContent missing %q", want)
		}
	}

	for _, tc := range []struct {
		path string
		docs string
	}{
		{"/partials/apps/alpha/web?tab=overview&body=1", "/docs/deploy"},
		{"/partials/apps/alpha/web?tab=env&body=1", "/docs/deploy#env-vars"},
		{"/partials/apps/alpha/web?tab=domains&body=1", "/docs/deploy#domains"},
		{"/partials/apps/alpha/web?tab=backups&body=1", "/docs/backups"},
		{"/partials/apps/alpha/web?tab=deploys&body=1", "/docs/deploy#every-deploy"},
		{"/partials/apps/alpha/web?tab=settings&body=1", "/docs/deploy#password"},
		{"/partials/servers/alpha?tab=overview&body=1", "/docs/security"},
		{"/partials/servers/alpha?tab=top&body=1", "/docs/cli"},
		{"/partials/servers/alpha?tab=history&body=1", "/docs/teams"},
		{"/partials/servers/alpha?tab=access&body=1", "/docs/teams"},
		{"/partials/servers/alpha?tab=settings&body=1", "/docs/config"},
		{"/catalog", "/docs/catalog"},
	} {
		dReq := httptest.NewRequest(http.MethodGet, "http://"+host+tc.path, nil)
		dReq.Host = host
		dReq.AddCookie(cookies[0])
		dRes := httptest.NewRecorder()
		srv.ServeHTTP(dRes, dReq)
		if dRes.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", tc.path, dRes.Code)
			continue
		}
		if !strings.Contains(dRes.Body.String(), `data-context-docs=""`) || !strings.Contains(dRes.Body.String(), tc.docs) {
			t.Errorf("GET %s missing context docs link %q", tc.path, tc.docs)
		}
	}
}

func TestNewV1FeaturesRendering(t *testing.T) {
	if got := ui.NormalizeServerSubTab("top"); got != "top" {
		t.Errorf("NormalizeServerSubTab(top) = %q, want top", got)
	}
	if got := ui.NormalizeServerSubTab("history"); got != "history" {
		t.Errorf("NormalizeServerSubTab(history) = %q, want history", got)
	}
	if got := ui.NormalizeCloudView("status"); got != "status" {
		t.Errorf("NormalizeCloudView(status) = %q, want status", got)
	}
	if got := ui.NormalizeCloudView("heartbeats"); got != "heartbeats" {
		t.Errorf("NormalizeCloudView(heartbeats) = %q, want heartbeats", got)
	}
	if got := ui.NormalizeCloudView("invalid"); got != "" {
		t.Errorf("NormalizeCloudView(invalid) = %q, want empty", got)
	}

	now := time.Now()
	cloud := model.CloudView{
		SignedIn: true,
		Servers: []model.CloudServerView{{
			Name:  "alpha",
			Cloud: true,
			OK:    true,
			Domains: []model.CloudDomainView{{
				Name:   "app.example.com",
				OK:     true,
				Uptime: &model.CloudUptimeView{H24: 100, D7: 99.95, D30: 99.90, D90: 99.85},
			}},
		}},
		StatusPages: []model.CloudStatusPageView{{
			Slug:    "my-app",
			Title:   "My App",
			URL:     "https://status." + build.Name + ".run/my-app",
			Domains: []string{"app.example.com"},
			Enabled: true,
		}},
		Heartbeats: []model.CloudHeartbeatView{{
			Name:         "nightly-job",
			State:        "ok",
			EverySeconds: 3600,
			GraceSeconds: 300,
			LastPing:     &now,
		}},
	}

	var uptimeBuf bytes.Buffer
	if err := ui.CloudContent(cloud, "alpha", "").Render(context.Background(), &uptimeBuf); err != nil {
		t.Fatalf("render CloudContent server uptime: %v", err)
	}
	for _, want := range []string{"Last report", "99.90%", "24h 100.00% · 7d 99.95% · 30d 99.90% · 90d 99.85%", `class="moin-digits"`} {
		if !strings.Contains(uptimeBuf.String(), want) {
			t.Errorf("CloudContent server uptime missing %q", want)
		}
	}
	_, detail, ok := strings.Cut(uptimeBuf.String(), `class="moin-detail"`)
	if !ok || !strings.Contains(detail, "Last report") || strings.Contains(detail, "Heartbeat") {
		t.Errorf("CloudContent server view must use Last report instead of Heartbeat")
	}
	if strings.Contains(uptimeBuf.String(), "14 days") {
		t.Errorf("CloudContent must not fabricate 14 days when KeepBackups is 0")
	}

	var statusBuf bytes.Buffer
	if err := ui.CloudContent(cloud, "", "status").Render(context.Background(), &statusBuf); err != nil {
		t.Fatalf("render CloudContent status pages: %v", err)
	}
	for _, want := range []string{
		"Add status page",
		"my-app",
		"https://status." + build.Name + ".run/my-app",
		`&#34;command&#34;:[&#34;cloud&#34;,&#34;status&#34;,&#34;add&#34;]`,
		`&#34;args&#34;:[&#34;cloud&#34;,&#34;status&#34;,&#34;rm&#34;,&#34;my-app&#34;]`,
		"/docs/cloud#public-status-pages",
	} {
		if !strings.Contains(statusBuf.String(), want) {
			t.Errorf("CloudContent status pages missing %q", want)
		}
	}

	var hbBuf bytes.Buffer
	if err := ui.CloudContent(cloud, "", "heartbeats").Render(context.Background(), &hbBuf); err != nil {
		t.Fatalf("render CloudContent heartbeats: %v", err)
	}
	for _, want := range []string{
		"Add heartbeat",
		"nightly-job",
		`&#34;command&#34;:[&#34;cloud&#34;,&#34;heartbeat&#34;,&#34;add&#34;]`,
		`&#34;args&#34;:[&#34;cloud&#34;,&#34;heartbeat&#34;,&#34;rm&#34;,&#34;nightly-job&#34;]`,
		"/docs/cloud#cron-heartbeats",
	} {
		if !strings.Contains(hbBuf.String(), want) {
			t.Errorf("CloudContent heartbeats missing %q", want)
		}
	}

	var appSettingsBuf bytes.Buffer
	if err := ui.AppSubTabBody(ui.AppPaneProps{
		App: model.AppView{Server: "alpha", Name: "web", Running: true, Origin: "follows main"},
		Tab: "settings",
		Settings: model.AppSettings{
			Follow: model.FollowView{Repo: "git@github.com:you/app.git", Branch: "main", Path: "apps/web"},
			Preview: &model.PreviewView{
				Domain: "preview.example.com",
				Repo:   "git@github.com:you/app.git",
				Base:   "main",
				Items: []model.PreviewItemView{{
					App:     "web-pr-1",
					Branch:  "feat/login",
					Domain:  "feat-login.preview.example.com",
					Running: true,
				}},
			},
		},
	}).Render(context.Background(), &appSettingsBuf); err != nil {
		t.Fatalf("render AppSubTabBody settings: %v", err)
	}
	for _, want := range []string{
		"main · git@github.com:you/app.git (apps/web)",
		`&#34;flag&#34;:&#34;path&#34;`,
		"Previews",
		"*.preview.example.com",
		"https://feat-login.preview.example.com",
		"Edit previews",
		"Disable previews",
		`&#34;command&#34;:[&#34;preview&#34;,&#34;add&#34;]`,
		`&#34;args&#34;:[&#34;preview&#34;,&#34;rm&#34;,&#34;--app&#34;,&#34;web&#34;,&#34;--server&#34;,&#34;alpha&#34;]`,
	} {
		if !strings.Contains(appSettingsBuf.String(), want) {
			t.Errorf("AppSubTabBody settings missing %q", want)
		}
	}

	var appOverviewBuf bytes.Buffer
	if err := ui.AppDetailPane(ui.AppPaneProps{
		App: model.AppView{Server: "alpha", Name: "web-pr-1", Running: true, Origin: "catalog", Catalog: "umami", Version: "v2", PreviewOf: "web"},
		Tab: "overview",
	}).Render(context.Background(), &appOverviewBuf); err != nil {
		t.Fatalf("render AppDetailPane overview: %v", err)
	}
	for _, want := range []string{"preview", "Preview of", "catalog · umami v2"} {
		if !strings.Contains(appOverviewBuf.String(), want) {
			t.Errorf("AppDetailPane overview missing %q", want)
		}
	}

	var backupsBuf bytes.Buffer
	if err := ui.AppBackupsCard("alpha", "web", model.AppBackups{Files: true}).Render(context.Background(), &backupsBuf); err != nil {
		t.Fatalf("render AppBackupsCard: %v", err)
	}
	for _, want := range []string{
		"Files &amp; volumes",
		"Turn off",
		`[&#34;backup&#34;,&#34;files&#34;,&#34;off&#34;,&#34;--app&#34;,&#34;web&#34;,&#34;--server&#34;,&#34;alpha&#34;]`,
	} {
		if !strings.Contains(backupsBuf.String(), want) {
			t.Errorf("AppBackupsCard missing %q", want)
		}
	}

	var topBuf bytes.Buffer
	if err := ui.ServerSubTabBody(ui.ServerPaneProps{
		Server: model.ServerView{Name: "alpha", Online: true},
		Tab:    "top",
		Top: model.ServerTopView{
			Server:      "alpha",
			CPU:         12.5,
			CPUs:        4,
			Load1:       0.42,
			MemUsed:     1 << 30,
			MemTotal:    4 << 30,
			MemPercent:  25.0,
			DiskUsed:    10 << 30,
			DiskTotal:   50 << 30,
			DiskPercent: 20.0,
			Apps: []model.AppTopView{{
				Name:       "web",
				Containers: 2,
				CPU:        3.2,
				MemUsed:    256 << 20,
				DiskUsed:   512 << 20,
			}},
		},
	}).Render(context.Background(), &topBuf); err != nil {
		t.Fatalf("render ServerSubTabBody top: %v", err)
	}
	for _, want := range []string{
		"Server resources",
		"Watch live",
		`[&#34;top&#34;,&#34;--watch&#34;,&#34;--server&#34;,&#34;alpha&#34;]`,
		"12.5%",
		"0.42 / 4",
		"Containers",
		"web",
	} {
		if !strings.Contains(topBuf.String(), want) {
			t.Errorf("ServerSubTabBody top missing %q", want)
		}
	}

	var histBuf bytes.Buffer
	if err := ui.ServerSubTabBody(ui.ServerPaneProps{
		Server: model.ServerView{Name: "alpha", Online: true},
		Tab:    "history",
		History: []model.HistoryEntryView{{
			ID:     1,
			Ago:    "5m ago",
			Who:    "anna",
			App:    "web",
			Action: "deploy",
			Detail: "v3",
			OK:     true,
		}},
	}).Render(context.Background(), &histBuf); err != nil {
		t.Fatalf("render ServerSubTabBody history: %v", err)
	}
	for _, want := range []string{"Change history", "5m ago", "anna", "web", "deploy", "v3", "ok"} {
		if !strings.Contains(histBuf.String(), want) {
			t.Errorf("ServerSubTabBody history missing %q", want)
		}
	}

	var srvOverviewBuf bytes.Buffer
	if err := ui.ServerSubTabBody(ui.ServerPaneProps{
		Server: model.ServerView{Name: "alpha", Online: true, Tailscale: true},
		Tab:    "overview",
	}).Render(context.Background(), &srvOverviewBuf); err != nil {
		t.Fatalf("render ServerSubTabBody overview: %v", err)
	}
	if !strings.Contains(srvOverviewBuf.String(), "private network") || strings.Contains(srvOverviewBuf.String(), "tailnet") {
		t.Errorf("ServerSubTabBody overview should use private network without tailnet")
	}

	var srvSettingsBuf bytes.Buffer
	if err := ui.ServerSubTabBody(ui.ServerPaneProps{
		Server: model.ServerView{Name: "alpha", Online: true},
		Tab:    "settings",
		Bucket: model.BucketView{KeyPublic: "age1abc", KeyConfirmed: false},
	}).Render(context.Background(), &srvSettingsBuf); err != nil {
		t.Fatalf("render ServerSubTabBody settings: %v", err)
	}
	if !strings.Contains(srvSettingsBuf.String(), "key not saved yet") || strings.Contains(srvSettingsBuf.String(), "unconfirmed") {
		t.Errorf("ServerSubTabBody settings should use key not saved yet without unconfirmed")
	}
}

func TestRoutesRejectSecurityViolations(t *testing.T) {
	const host = "127.0.0.1:41236"
	stopped := false
	runnerSvc := service.NewRunner(context.Background(), "", nil)
	defer runnerSvc.Close()
	statusSvc := service.NewStatus(model.Options{}, runnerSvc)
	h := handler.New(runnerSvc, statusSvc, "csrf-token", func() {
		stopped = true
	})
	sec := middleware.NewSecurity(host, "boot-token", "session-token", "csrf-token")
	srv := New(h, sec)
	cookie := &http.Cookie{Name: middleware.CookieName, Value: "session-token"}

	forbidden := []struct {
		name   string
		method string
		path   string
		host   string
		cookie *http.Cookie
		origin string
		csrf   string
	}{
		{"dns rebinding get", http.MethodGet, "/", "evil.com", cookie, "", ""},
		{"dns rebinding post", http.MethodPost, "/api/run", "evil.com", cookie, "http://" + host, "csrf-token"},
		{"missing session cookie get", http.MethodGet, "/api/commands", host, nil, "", ""},
		{"missing session cookie post", http.MethodPost, "/api/stop", host, nil, "http://" + host, "csrf-token"},
		{"missing csrf on post run", http.MethodPost, "/api/run", host, cookie, "http://" + host, ""},
		{"bad csrf on post stop", http.MethodPost, "/api/stop", host, cookie, "http://" + host, "bad-csrf"},
		{"cross-origin post", http.MethodPost, "/api/run", host, cookie, "http://evil.com", "csrf-token"},
		{"cross-origin get", http.MethodGet, "/api/commands", host, cookie, "http://evil.com", ""},
	}

	for _, tc := range forbidden {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://"+host+tc.path, nil)
			req.Host = tc.host
			if tc.cookie != nil {
				req.AddCookie(tc.cookie)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.csrf != "" {
				req.Header.Set(middleware.CSRFHeader, tc.csrf)
			}
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s %s got %d, want 403", tc.method, tc.path, rec.Code)
			}
		})
	}

	if stopped {
		t.Fatal("blocked POST /api/stop triggered stop callback")
	}

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/run"},
		{http.MethodGet, "/api/stop"},
		{http.MethodPost, "/servers"},
	} {
		req := httptest.NewRequest(tc.method, "http://"+host+tc.path, nil)
		req.Host = host
		req.AddCookie(cookie)
		if tc.method == http.MethodPost {
			req.Header.Set("Origin", "http://"+host)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.Header.Set(middleware.CSRFHeader, "csrf-token")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s got %d, want 405", tc.method, tc.path, rec.Code)
		}
	}
}

func TestCloudNeverShowsFalseAllClearOrNotSignedIn(t *testing.T) {
	var signedOut bytes.Buffer
	if err := ui.CloudContent(model.CloudView{
		SignedIn: false,
		Message:  "Sign in to enable cloud alerts.",
	}, "", "").Render(context.Background(), &signedOut); err != nil {
		t.Fatalf("render signed-out CloudContent: %v", err)
	}
	signedOutHTML := signedOut.String()
	if !strings.Contains(signedOutHTML, "Not signed in") {
		t.Errorf("signed-out CloudContent missing Not signed in")
	}
	for _, bad := range []string{"All clear", "Every server and site is up."} {
		if strings.Contains(signedOutHTML, bad) {
			t.Errorf("signed-out CloudContent must not show %q", bad)
		}
	}

	var failed bytes.Buffer
	if err := ui.CloudContent(model.CloudView{
		SignedIn: false,
		Error:    "could not reach cloud",
	}, "", "").Render(context.Background(), &failed); err != nil {
		t.Fatalf("render failed CloudContent: %v", err)
	}
	failedHTML := failed.String()
	if !strings.Contains(failedHTML, "Could not check") {
		t.Errorf("failed CloudContent missing Could not check")
	}
	for _, bad := range []string{"Not signed in", "All clear", "Every server and site is up."} {
		if strings.Contains(failedHTML, bad) {
			t.Errorf("failed CloudContent must not show %q", bad)
		}
	}

	var srvFailed bytes.Buffer
	if err := ui.CloudContent(model.CloudView{
		SignedIn: true,
		Error:    "cloud timeout",
		Servers:  []model.CloudServerView{{Name: "alpha", Cloud: true}},
	}, "alpha", "").Render(context.Background(), &srvFailed); err != nil {
		t.Fatalf("render failed server CloudContent: %v", err)
	}
	srvFailedHTML := srvFailed.String()
	if !strings.Contains(srvFailedHTML, "Could not check.") {
		t.Errorf("failed server CloudContent missing Could not check.")
	}
	if strings.Contains(srvFailedHTML, "All clear") {
		t.Errorf("failed server CloudContent must not show All clear")
	}
}

func TestRemovalAndOfflineResolution(t *testing.T) {
	const host = "127.0.0.1:41237"
	runnerSvc := service.NewRunner(context.Background(), "", nil)
	defer runnerSvc.Close()
	opts := model.Options{
		Servers: func() ([]string, error) {
			return []string{"alpha", "beta"}, nil
		},
		Status: func(_ context.Context, server string) (daemon.Status, error) {
			if server == "beta" {
				return daemon.Status{}, errors.New("connection refused")
			}
			return daemon.Status{
				Version: build.Version,
				Apps:    []daemon.AppStatus{{Name: "web", Deploy: 1, Running: true}},
			}, nil
		},
	}
	statusSvc := service.NewStatus(opts, runnerSvc)
	h := handler.New(runnerSvc, statusSvc, "csrf-token", func() {})
	sec := middleware.NewSecurity(host, "boot-token", "session-token", "csrf-token")
	srv := New(h, sec)
	cookie := &http.Cookie{Name: middleware.CookieName, Value: "session-token"}

	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+path, nil)
		req.Host = host
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	removedApp := get("/servers/alpha/apps/gone")
	if removedApp.Code != http.StatusSeeOther || removedApp.Header().Get("Location") != "/" {
		t.Errorf("GET removed app page = %d (%q), want 303 to /", removedApp.Code, removedApp.Header().Get("Location"))
	}

	removedSrv := get("/servers/gone")
	if removedSrv.Code != http.StatusSeeOther || removedSrv.Header().Get("Location") != "/servers" {
		t.Errorf("GET removed server page = %d (%q), want 303 to /servers", removedSrv.Code, removedSrv.Header().Get("Location"))
	}

	missingSrvPartial := get("/partials/servers/gone")
	if missingSrvPartial.Code != http.StatusNotFound {
		t.Errorf("GET removed server partial = %d, want 404", missingSrvPartial.Code)
	}

	offlinePartial := get("/partials/apps/beta/web")
	if offlinePartial.Code != http.StatusServiceUnavailable {
		t.Errorf("GET offline server app partial = %d, want 503", offlinePartial.Code)
	}
	if !strings.Contains(offlinePartial.Body.String(), "beta is offline") || strings.Contains(offlinePartial.Body.String(), "does not run") {
		t.Errorf("offline app partial body = %q, want clear offline message", offlinePartial.Body.String())
	}

	offlinePage := get("/servers/beta/apps/web")
	if offlinePage.Code != http.StatusServiceUnavailable {
		t.Errorf("GET offline server app page = %d, want 503", offlinePage.Code)
	}
	if !strings.Contains(offlinePage.Body.String(), "beta is offline") || strings.Contains(offlinePage.Body.String(), "does not run") {
		t.Errorf("offline app page body = %q, want clear offline message", offlinePage.Body.String())
	}
}

func TestErrorsAndOfflineNeverShowFalseEmptyFacts(t *testing.T) {
	var topErr bytes.Buffer
	if err := ui.ServerSubTabBody(ui.ServerPaneProps{
		Server: model.ServerView{Name: "alpha", Online: true},
		Tab:    "top",
		Error:  "could not read server metrics",
	}).Render(context.Background(), &topErr); err != nil {
		t.Fatalf("render ServerSubTabBody error: %v", err)
	}
	if !strings.Contains(topErr.String(), "could not read server metrics") {
		t.Errorf("ServerSubTabBody missing error message")
	}
	if strings.Contains(topErr.String(), "Server resources") || strings.Contains(topErr.String(), "0.0%") {
		t.Errorf("ServerSubTabBody must skip tab body when Error is set")
	}

	var settingsErr bytes.Buffer
	if err := ui.ServerSubTabBody(ui.ServerPaneProps{
		Server: model.ServerView{Name: "alpha", Online: true},
		Tab:    "settings",
		Error:  "could not read bucket",
	}).Render(context.Background(), &settingsErr); err != nil {
		t.Fatalf("render ServerSubTabBody settings error: %v", err)
	}
	if strings.Contains(settingsErr.String(), "Backup destination") {
		t.Errorf("ServerSubTabBody settings must hide Backup destination when Error is set")
	}
	if !strings.Contains(settingsErr.String(), "Danger zone") {
		t.Errorf("ServerSubTabBody settings must keep Danger zone when bucket read fails")
	}

	var envErr bytes.Buffer
	if err := ui.AppSubTabBody(ui.AppPaneProps{
		App:   model.AppView{Server: "alpha", Name: "web", Running: true},
		Tab:   "env",
		Error: "could not read env",
	}).Render(context.Background(), &envErr); err != nil {
		t.Fatalf("render AppSubTabBody env error: %v", err)
	}
	if strings.Contains(envErr.String(), "No env vars set.") {
		t.Errorf("AppSubTabBody env must skip tab body when Error is set")
	}

	var deploysErr bytes.Buffer
	if err := ui.AppSubTabBody(ui.AppPaneProps{
		App:   model.AppView{Server: "alpha", Name: "web", Running: true},
		Tab:   "deploys",
		Error: "could not read deploys",
	}).Render(context.Background(), &deploysErr); err != nil {
		t.Fatalf("render AppSubTabBody deploys error: %v", err)
	}
	if strings.Contains(deploysErr.String(), "No deploys yet.") {
		t.Errorf("AppSubTabBody deploys must skip tab body when Error is set")
	}

	var backupsErr bytes.Buffer
	if err := ui.AppBackupsCard("alpha", "web", model.AppBackups{
		Error: "could not read backups",
	}).Render(context.Background(), &backupsErr); err != nil {
		t.Fatalf("render AppBackupsCard error: %v", err)
	}
	if strings.Contains(backupsErr.String(), "Files &amp; volumes") || strings.Contains(backupsErr.String(), ">off<") {
		t.Errorf("AppBackupsCard must skip body when Error is set")
	}

	var noLatest bytes.Buffer
	if err := ui.AppBackupsCard("alpha", "web", model.AppBackups{
		Backups: []model.BackupView{{Server: "alpha", App: "web", Database: "postgres", LatestID: ""}},
	}).Render(context.Background(), &noLatest); err != nil {
		t.Fatalf("render AppBackupsCard empty LatestID: %v", err)
	}
	if strings.Contains(noLatest.String(), "Restore") {
		t.Errorf("AppBackupsCard must hide Restore button when LatestID is empty")
	}

	var serversErr bytes.Buffer
	if err := ui.ServersPage(ui.ServersPageProps{
		PageProps: ui.PageProps{
			Tab:      "Servers",
			Overview: model.Overview{Error: "could not read servers"},
		},
	}).Render(context.Background(), &serversErr); err != nil {
		t.Fatalf("render ServersPage error: %v", err)
	}
	if strings.Contains(serversErr.String(), "No servers yet") {
		t.Errorf("ServersPage must not say No servers yet when Overview.Error is set")
	}

	var backupsOffline bytes.Buffer
	if err := ui.BackupsContent(model.Overview{
		Servers: []model.ServerView{{Name: "alpha", Online: false, Error: "offline"}},
	}, 0).Render(context.Background(), &backupsOffline); err != nil {
		t.Fatalf("render BackupsContent offline: %v", err)
	}
	if strings.Contains(backupsOffline.String(), "No backups yet") || !strings.Contains(backupsOffline.String(), "alpha is offline") {
		t.Errorf("BackupsContent must report offline servers instead of No backups yet")
	}
}

func TestKinderbuchCopyAndJSParity(t *testing.T) {
	var srvOverview bytes.Buffer
	if err := ui.ServerSubTabBody(ui.ServerPaneProps{
		Server: model.ServerView{
			Name:      "alpha",
			Online:    true,
			PublicSSH: true,
			Apps:      []model.AppView{{Server: "alpha", Name: "web", Deploy: 0, Running: true}},
		},
		Tab: "overview",
	}).Render(context.Background(), &srvOverview); err != nil {
		t.Fatalf("render ServerSubTabBody overview: %v", err)
	}
	overviewHTML := srvOverview.String()
	if !strings.Contains(overviewHTML, "door open to the internet") || strings.Contains(overviewHTML, "public port 22") {
		t.Errorf("ServerSubTabBody overview must use door open to the internet")
	}
	if strings.Contains(overviewHTML, ">v0<") {
		t.Errorf("ServerSubTabBody overview must not render v0 for zero deploy")
	}

	var srvList bytes.Buffer
	if err := ui.ServersPage(ui.ServersPageProps{
		PageProps: ui.PageProps{
			Tab: "Servers",
			Overview: model.Overview{
				Servers: []model.ServerView{{Name: "alpha", Online: true, PublicSSH: true}},
			},
		},
	}).Render(context.Background(), &srvList); err != nil {
		t.Fatalf("render ServersPage: %v", err)
	}
	if strings.Contains(srvList.String(), "ssh:22") || !strings.Contains(srvList.String(), "door open to the internet") {
		t.Errorf("ServersPage must use door open to the internet instead of ssh:22")
	}

	var statusModal bytes.Buffer
	if err := ui.CloudContent(model.CloudView{SignedIn: true}, "", "status").Render(context.Background(), &statusModal); err != nil {
		t.Fatalf("render CloudContent status: %v", err)
	}
	if !strings.Contains(statusModal.String(), "Page name") || strings.Contains(statusModal.String(), "Short name") {
		t.Errorf("addStatusPageModal must use Page name instead of Short name")
	}

	var appSettings bytes.Buffer
	if err := ui.AppSubTabBody(ui.AppPaneProps{
		App: model.AppView{Server: "alpha", Name: "web", Running: true},
		Tab: "settings",
	}).Render(context.Background(), &appSettings); err != nil {
		t.Fatalf("render AppSubTabBody settings: %v", err)
	}
	if !strings.Contains(appSettings.String(), "if your app is in a subfolder") || strings.Contains(appSettings.String(), "monorepo") {
		t.Errorf("setFollowModal must use if your app is in a subfolder instead of monorepo")
	}

	jsReq := httptest.NewRequest(http.MethodGet, "/web.js", nil)
	jsRec := httptest.NewRecorder()
	ui.Handler().ServeHTTP(jsRec, jsReq)
	js := jsRec.Body.String()
	for _, want := range []string{`[A-Za-z0-9_@%+=:,.\/-]`, "Nothing found", "Could not copy."} {
		if !strings.Contains(js, want) {
			t.Errorf("web.js missing %q", want)
		}
	}
	if strings.Contains(js, "\u2014") {
		t.Errorf("web.js must not contain em-dash")
	}
}

func TestSetEnvModalSingleAndBulkModes(t *testing.T) {
	var envBuf bytes.Buffer
	if err := ui.AppSubTabBody(ui.AppPaneProps{
		App:      model.AppView{Server: "alpha", Name: "web", Running: true},
		Tab:      "env",
		EnvNames: []string{"DATABASE_URL"},
	}).Render(context.Background(), &envBuf); err != nil {
		t.Fatalf("render AppSubTabBody env: %v", err)
	}
	html := envBuf.String()
	for _, want := range []string{
		`&#34;title&#34;:&#34;Set env var&#34;`,
		`&#34;modes&#34;:[{&#34;id&#34;:&#34;single&#34;,&#34;label&#34;:&#34;Single&#34;},{&#34;id&#34;:&#34;bulk&#34;,&#34;label&#34;:&#34;Bulk .env&#34;}]`,
		`&#34;label&#34;:&#34;Variable name&#34;,&#34;mode&#34;:&#34;single&#34;`,
		`&#34;label&#34;:&#34;Value&#34;,&#34;mode&#34;:&#34;single&#34;,&#34;placeholder&#34;:&#34;secret value&#34;`,
		`&#34;label&#34;:&#34;Paste .env lines&#34;,&#34;name&#34;:&#34;bulk_env&#34;,&#34;mode&#34;:&#34;bulk&#34;`,
		`&#34;kind&#34;:&#34;textarea&#34;,&#34;secret&#34;:true`,
		`&#34;label&#34;:&#34;Or .env file path&#34;,&#34;mode&#34;:&#34;bulk&#34;`,
		`&#34;flag&#34;:&#34;file&#34;`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("AppSubTabBody env modal missing %q", want)
		}
	}
	if strings.Contains(html, `&#34;flag&#34;:&#34;bulk_env&#34;`) || strings.Contains(html, "\u2014") {
		t.Errorf("AppSubTabBody env modal must never bind bulk_env as CLI flag or contain em-dash")
	}

	jsReq := httptest.NewRequest(http.MethodGet, "/web.js", nil)
	jsRec := httptest.NewRecorder()
	ui.Handler().ServeHTTP(jsRec, jsReq)
	js := jsRec.Body.String()
	for _, want := range []string{
		"moin-mode-switch",
		"moin-mode-btn",
		"moin-textarea",
		"buildBulkEnvArgs",
		`data-field-name="bulk_env"`,
		"inputSpec.multiline",
		`"autocorrect", "off"`,
		`"autocapitalize", "off"`,
		"clearFormFields",
		"ArrowLeft",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("web.js missing %q", want)
		}
	}
	if strings.Contains(js, "\u2014") {
		t.Errorf("web.js must not contain em-dash")
	}

	cssReq := httptest.NewRequest(http.MethodGet, "/css/components.css", nil)
	cssRec := httptest.NewRecorder()
	components.Handler(components.Files).ServeHTTP(cssRec, cssReq)
	css := cssRec.Body.String()
	for _, want := range []string{
		".moin-mode-switch",
		".moin-mode-btn",
		".moin-textarea",
		".moin-dialog .moin-mode-switch",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("components.css missing %q", want)
		}
	}
}
