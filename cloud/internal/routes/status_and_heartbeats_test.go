package routes

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/config"
	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/cloud/internal/handler"
	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/internal/ui/components"
)

func TestStatusPagesRoutesAndStatusHost(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	store := service.NewStore(database)
	space, err := store.SignIn("owner-secret@example.com")
	if err != nil {
		t.Fatal(err)
	}
	cliToken, err := store.StartSession(space.OwnerID, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectServer(space.ID, "eu-secret-box"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	rawReport := `{"server":"eu-secret-box","version":"v1.0.0","every_seconds":60,"apps":[{"name":"secret-shop","deploy":1,"running":true,"domains":["shop.example.com","admin.example.com"]}]}`
	if _, err := database.Exec(
		`INSERT INTO reports (workspace_id, server, report, received, silent) VALUES (?, 'eu-secret-box', ?, ?, 0)`,
		space.ID, rawReport, now.Unix(),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(
		`INSERT INTO domains (workspace_id, domain, server, app, down, against, turning, since, code, reason, status_code, alerted, visited) VALUES (?, 'shop.example.com', 'eu-secret-box', 'secret-shop', 0, 0, 0, ?, '', '', 200, 0, ?)`,
		space.ID, now.Add(-time.Hour).Unix(), now.Add(-time.Minute).Unix(),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(
		`INSERT INTO outages (workspace_id, server, app, domain, started, ended, code, reason) VALUES (?, 'eu-secret-box', 'secret-shop', 'shop.example.com', ?, ?, 'status', 'HTTP 502')`,
		space.ID, now.Add(-30*time.Minute).Unix(), now.Add(-25*time.Minute).Unix(),
	); err != nil {
		t.Fatal(err)
	}

	appURL := "https://cloud.moin.run"
	cloud := handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), &outbox{}), &outbox{}, service.NewGitHub("", "", "", ""), appURL, false)
	site := New(&config.Config{
		RenderConfig: config.RenderConfig{AppURL: appURL},
		StatusHost:   "status.moin.run",
	}, cloud)

	putReq := httptest.NewRequest(http.MethodPut, "/api/cloud/status-pages/acme", strings.NewReader(`{"title":"Acme Status","domains":["shop.example.com"]}`))
	putReq.Header.Set("Authorization", "Bearer "+cliToken)
	putRec := httptest.NewRecorder()
	site.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT status page = %d: %s", putRec.Code, putRec.Body.String())
	}

	listReq := httptest.NewRequest(http.MethodGet, "/api/cloud/status-pages", nil)
	listReq.Header.Set("Authorization", "Bearer "+cliToken)
	listRec := httptest.NewRecorder()
	site.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET status pages = %d", listRec.Code)
	}
	var pages []model.StatusPage
	if err := json.Unmarshal(listRec.Body.Bytes(), &pages); err != nil || len(pages) != 1 || pages[0].Slug != "acme" {
		t.Fatalf("pages = %+v, err = %v", pages, err)
	}

	pubReq := httptest.NewRequest(http.MethodGet, "/s/acme", nil)
	pubRec := httptest.NewRecorder()
	site.ServeHTTP(pubRec, pubReq)
	if pubRec.Code != http.StatusOK {
		t.Fatalf("GET /s/acme = %d: %s", pubRec.Code, pubRec.Body.String())
	}
	if cc := pubRec.Header().Get("Cache-Control"); cc != "public, max-age=30" {
		t.Errorf("Cache-Control = %q, want public, max-age=30", cc)
	}
	html := pubRec.Body.String()
	if strings.Contains(strings.ToLower(html), "<script") {
		t.Errorf("public status page must contain zero <script> tags")
	}
	for _, want := range []string{"Acme Status", "shop.example.com", "Everything is up", "Outages", "HTTP 5xx", "https://moin.run/docs/cloud", `data-wide="1"`, `<span class="moin-only-phone moin-small moin-muted">24h</span>`, `<span class="moin-only-phone moin-small moin-muted">90d</span>`} {
		if !strings.Contains(html, want) {
			t.Errorf("public status page missing %q", want)
		}
	}
	for _, secret := range []string{"eu-secret-box", "secret-shop", "admin.example.com", "owner-secret@example.com"} {
		if strings.Contains(html, secret) {
			t.Errorf("public status page leaked %q", secret)
		}
	}

	hostReq := httptest.NewRequest(http.MethodGet, "https://status.moin.run/acme", nil)
	hostRec := httptest.NewRecorder()
	site.ServeHTTP(hostRec, hostReq)
	if hostRec.Code != http.StatusOK || !strings.Contains(hostRec.Body.String(), "Acme Status") {
		t.Errorf("status host GET /acme = %d", hostRec.Code)
	}

	rootReq := httptest.NewRequest(http.MethodGet, "https://status.moin.run/", nil)
	rootRec := httptest.NewRecorder()
	site.ServeHTTP(rootRec, rootReq)
	if rootRec.Code != http.StatusFound || rootRec.Header().Get("Location") != "https://moin.run/docs/cloud" {
		t.Errorf("status host GET / = %d, Location = %q", rootRec.Code, rootRec.Header().Get("Location"))
	}

	healthReq := httptest.NewRequest(http.MethodGet, "https://status.moin.run/healthz", nil)
	healthRec := httptest.NewRecorder()
	site.ServeHTTP(healthRec, healthReq)
	if healthRec.Code != http.StatusNoContent {
		t.Errorf("status host GET /healthz = %d, want 204", healthRec.Code)
	}

	assetReq := httptest.NewRequest(http.MethodGet, "https://status.moin.run/assets/"+components.AssetTag()+"/components/css/components.css", nil)
	assetRec := httptest.NewRecorder()
	site.ServeHTTP(assetRec, assetReq)
	if assetRec.Code != http.StatusOK {
		t.Errorf("status host GET components.css = %d, want 200", assetRec.Code)
	}

	favReq := httptest.NewRequest(http.MethodGet, "https://status.moin.run/favicon.ico", nil)
	favRec := httptest.NewRecorder()
	site.ServeHTTP(favRec, favReq)
	if favRec.Code != http.StatusOK {
		t.Errorf("status host GET /favicon.ico = %d, want 200", favRec.Code)
	}

	for _, blocked := range []struct {
		method string
		host   string
		path   string
	}{
		{http.MethodGet, "status.moin.run", "/login"},
		{http.MethodGet, "status.moin.run.", "/login"},
		{http.MethodGet, "status.moin.run.:443", "/login"},
		{http.MethodGet, "status.moin.run", "/api/cloud"},
		{http.MethodPost, "status.moin.run", "/acme"},
		{http.MethodPost, "status.moin.run", "/api/cli/login"},
	} {
		req := httptest.NewRequest(blocked.method, "https://"+blocked.host+blocked.path, nil)
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("status host %s %s %s = %d, want 404", blocked.host, blocked.method, blocked.path, rec.Code)
		}
	}

	offReq := httptest.NewRequest(http.MethodPut, "/api/cloud/status-pages/acme", strings.NewReader(`{"enabled":false}`))
	offReq.Header.Set("Authorization", "Bearer "+cliToken)
	offRec := httptest.NewRecorder()
	site.ServeHTTP(offRec, offReq)
	if offRec.Code != http.StatusOK {
		t.Fatalf("PUT partial off = %d: %s", offRec.Code, offRec.Body.String())
	}
	var offPage model.StatusPage
	if err := json.Unmarshal(offRec.Body.Bytes(), &offPage); err != nil {
		t.Fatal(err)
	}
	if offPage.Enabled || offPage.Title != "Acme Status" || len(offPage.Domains) != 1 || offPage.Domains[0] != "shop.example.com" {
		t.Fatalf("partial off wiped fields: %+v", offPage)
	}
	hiddenReq := httptest.NewRequest(http.MethodGet, "/s/acme", nil)
	hiddenRec := httptest.NewRecorder()
	site.ServeHTTP(hiddenRec, hiddenReq)
	if hiddenRec.Code != http.StatusNotFound {
		t.Errorf("GET disabled /s/acme = %d, want 404", hiddenRec.Code)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/cloud/status-pages/acme", nil)
	delReq.Header.Set("Authorization", "Bearer "+cliToken)
	delRec := httptest.NewRecorder()
	site.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status page = %d", delRec.Code)
	}
	missReq := httptest.NewRequest(http.MethodGet, "/s/acme", nil)
	missRec := httptest.NewRecorder()
	site.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound {
		t.Errorf("GET deleted /s/acme = %d, want 404", missRec.Code)
	}
}

func TestHeartbeatsAndWorkspaceAPI(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	store := service.NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	cliToken, err := store.StartSession(space.OwnerID, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectServer(space.ID, "prod"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	rawReport := `{"server":"prod","version":"v1.0.0","every_seconds":60,"apps":[{"name":"shop","deploy":1,"running":true,"domains":["shop.example.com"]}]}`
	if _, err := database.Exec(
		`INSERT INTO reports (workspace_id, server, report, received, silent) VALUES (?, 'prod', ?, ?, 0)`,
		space.ID, rawReport, now.Unix(),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(
		`INSERT INTO domains (workspace_id, domain, server, app, down, against, turning, since, code, reason, status_code, alerted, visited) VALUES (?, 'shop.example.com', 'prod', 'shop', 0, 0, 0, ?, '', '', 200, 0, ?)`,
		space.ID, now.Add(-time.Hour).Unix(), now.Add(-time.Minute).Unix(),
	); err != nil {
		t.Fatal(err)
	}

	appURL := "https://cloud.moin.run"
	cloud := handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), &outbox{}), &outbox{}, service.NewGitHub("", "", "", ""), appURL, false)
	site := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: appURL}}, cloud)

	createReq := httptest.NewRequest(http.MethodPost, "/api/cloud/heartbeats", strings.NewReader(`{"name":"nightly-sync","every_seconds":3600,"grace_seconds":300}`))
	createReq.Header.Set("Authorization", "Bearer "+cliToken)
	createRec := httptest.NewRecorder()
	site.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST heartbeat = %d: %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Name  string `json:"name"`
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Name != "nightly-sync" || created.Token == "" || created.URL != appURL+"/hb/"+created.Token {
		t.Fatalf("created = %+v", created)
	}

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	for _, method := range []string{http.MethodGet, http.MethodPost} {
		pingReq := httptest.NewRequest(method, "/hb/"+created.Token, nil)
		pingRec := httptest.NewRecorder()
		site.ServeHTTP(pingRec, pingReq)
		if pingRec.Code != http.StatusNoContent {
			t.Errorf("%s /hb/<token> = %d, want 204", method, pingRec.Code)
		}
	}
	logs := logBuf.String()
	if strings.Contains(logs, created.Token) {
		t.Errorf("heartbeat token leaked into request logs: %s", logs)
	}
	if !strings.Contains(logs, "/hb/[redacted]") {
		t.Errorf("expected redacted heartbeat path in logs: %s", logs)
	}

	badPingReq := httptest.NewRequest(http.MethodGet, "/hb/does-not-exist", nil)
	badPingRec := httptest.NewRecorder()
	site.ServeHTTP(badPingRec, badPingReq)
	if badPingRec.Code != http.StatusNotFound {
		t.Errorf("GET /hb/does-not-exist = %d, want 404", badPingRec.Code)
	}

	wsReq := httptest.NewRequest(http.MethodGet, "/api/cloud", nil)
	wsReq.Header.Set("Authorization", "Bearer "+cliToken)
	wsRec := httptest.NewRecorder()
	site.ServeHTTP(wsRec, wsReq)
	if wsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/cloud = %d", wsRec.Code)
	}
	var ws struct {
		Servers []struct {
			Domains []struct {
				Name   string        `json:"name"`
				Uptime *model.Uptime `json:"uptime"`
			} `json:"domains"`
		} `json:"servers"`
		StatusPages []model.StatusPage `json:"status_pages"`
		Heartbeats  []model.Heartbeat  `json:"heartbeats"`
	}
	if err := json.Unmarshal(wsRec.Body.Bytes(), &ws); err != nil {
		t.Fatal(err)
	}
	if len(ws.Servers) != 1 || len(ws.Servers[0].Domains) != 1 || ws.Servers[0].Domains[0].Uptime == nil || ws.Servers[0].Domains[0].Uptime.H24 != 100 {
		t.Errorf("workspace domain uptime = %+v", ws.Servers)
	}
	if ws.StatusPages == nil || len(ws.Heartbeats) != 1 || ws.Heartbeats[0].Name != "nightly-sync" || ws.Heartbeats[0].LastPing.IsZero() {
		t.Errorf("workspace status_pages/heartbeats = %+v / %+v", ws.StatusPages, ws.Heartbeats)
	}

	delReq := httptest.NewRequest(http.MethodDelete, "/api/cloud/heartbeats/nightly-sync", nil)
	delReq.Header.Set("Authorization", "Bearer "+cliToken)
	delRec := httptest.NewRecorder()
	site.ServeHTTP(delRec, delReq)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE heartbeat = %d", delRec.Code)
	}

	defaultGraceReq := httptest.NewRequest(http.MethodPost, "/api/cloud/heartbeats", strings.NewReader(`{"name":"default-grace","every_seconds":3600}`))
	defaultGraceReq.Header.Set("Authorization", "Bearer "+cliToken)
	defaultGraceRec := httptest.NewRecorder()
	site.ServeHTTP(defaultGraceRec, defaultGraceReq)
	if defaultGraceRec.Code != http.StatusCreated {
		t.Fatalf("POST default-grace = %d: %s", defaultGraceRec.Code, defaultGraceRec.Body.String())
	}
	var defaultHB model.Heartbeat
	if err := json.Unmarshal(defaultGraceRec.Body.Bytes(), &defaultHB); err != nil {
		t.Fatal(err)
	}
	if defaultHB.GraceSeconds != service.DefaultHeartbeatGrace {
		t.Errorf("omitted grace_seconds = %d, want %d", defaultHB.GraceSeconds, service.DefaultHeartbeatGrace)
	}

	zeroGraceReq := httptest.NewRequest(http.MethodPost, "/api/cloud/heartbeats", strings.NewReader(`{"name":"zero-grace","every_seconds":3600,"grace_seconds":0}`))
	zeroGraceReq.Header.Set("Authorization", "Bearer "+cliToken)
	zeroGraceRec := httptest.NewRecorder()
	site.ServeHTTP(zeroGraceRec, zeroGraceReq)
	if zeroGraceRec.Code != http.StatusCreated {
		t.Fatalf("POST zero-grace = %d: %s", zeroGraceRec.Code, zeroGraceRec.Body.String())
	}
	var zeroHB model.Heartbeat
	if err := json.Unmarshal(zeroGraceRec.Body.Bytes(), &zeroHB); err != nil {
		t.Fatal(err)
	}
	if zeroHB.GraceSeconds != 0 {
		t.Errorf("explicit 0 grace_seconds = %d, want 0", zeroHB.GraceSeconds)
	}
}
