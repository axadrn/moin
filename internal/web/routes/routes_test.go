package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/web/handler"
	"github.com/axadrn/moin/internal/web/middleware"
	"github.com/axadrn/moin/internal/web/model"
	"github.com/axadrn/moin/internal/web/service"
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

	versioned := "/assets/" + build.Version + "/"
	cases := []struct {
		path string
		want string
	}{
		{versioned + "web/web.js", "data-web-csrf"},
		{versioned + "components/css/components.css", "moin-button"},
		{versioned + "components/js/components.js", "data-mode-toggle"},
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
	runnerSvc := service.NewRunner(context.Background(), "", nil)
	defer runnerSvc.Close()
	opts := model.Options{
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
}
