package routes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/config"
	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/cloud/internal/handler"
	"github.com/axadrn/moin/cloud/internal/service"
)

func setupStatusHostFixture(t *testing.T, title string) (http.Handler, string, string) {
	t.Helper()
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
	if _, err := store.ConnectServer(space.ID, "secret-box"); err != nil {
		t.Fatal(err)
	}
	_, hbToken, err := store.CreateHeartbeat(space.ID, "nightly-job", 3600, 300)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	rawReport := `{"server":"secret-box","version":"v1.0.0","every_seconds":60,"apps":[{"name":"shop","deploy":1,"running":true,"domains":["shop.example.com"]}]}`
	if _, err := database.Exec(
		`INSERT INTO reports (workspace_id, server, report, received, silent) VALUES (?, 'secret-box', ?, ?, 0)`,
		space.ID, rawReport, now.Unix(),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(
		`INSERT INTO domains (workspace_id, domain, server, app, down, against, turning, since, code, reason, status_code, alerted, visited) VALUES (?, 'shop.example.com', 'secret-box', 'shop', 0, 0, 0, ?, '', '', 200, 0, ?)`,
		space.ID, now.Add(-time.Hour).Unix(), now.Add(-time.Minute).Unix(),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PatchStatusPage(space.ID, "acme", service.StatusPagePatch{
		Title:   new(title),
		Domains: new([]string{"shop.example.com"}),
		Enabled: new(true),
	}); err != nil {
		t.Fatal(err)
	}

	appURL := "https://cloud.moin.run"
	mails := &outbox{}
	cloud := handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), mails), mails, service.NewGitHub("", "", "", ""), appURL, false)
	site := New(&config.Config{
		RenderConfig: config.RenderConfig{AppURL: appURL},
		StatusHost:   "status.moin.run",
	}, cloud)
	return site, cliToken, hbToken
}

func TestStatusHostBlocksPrivateAndAuthRoutes(t *testing.T) {
	site, cliToken, hbToken := setupStatusHostFixture(t, "Acme Status")

	okReq := httptest.NewRequest(http.MethodGet, "https://status.moin.run/acme", nil)
	okRec := httptest.NewRecorder()
	site.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("status host GET /acme = %d, want 200", okRec.Code)
	}

	hosts := []string{
		"status.moin.run",
		"status.moin.run.",
		"STATUS.MOIN.RUN:443",
	}
	for _, host := range hosts {
		assertStatusHostBlocks(t, site, host, cliToken, hbToken)
	}
}

func assertStatusHostBlocks(t *testing.T, site http.Handler, host, cliToken, hbToken string) {
	t.Helper()
	blockedRoutes := []struct {
		method string
		path   string
		auth   bool
	}{
		{http.MethodGet, "/login", false},
		{http.MethodPost, "/login", false},
		{http.MethodGet, "/api/cloud", true},
		{http.MethodGet, "/api/cloud/status-pages", true},
		{http.MethodPut, "/api/cloud/status-pages/acme", true},
		{http.MethodGet, "/hb/secret", false},
		{http.MethodGet, "/hb/" + hbToken, false},
		{http.MethodPost, "/hb/" + hbToken, false},
		{http.MethodPost, "/webhooks/payment", false},
		{http.MethodGet, "/cli", false},
		{http.MethodPost, "/cli", false},
		{http.MethodPost, "/", false},
	}

	for _, tc := range blockedRoutes {
		req := httptest.NewRequest(tc.method, "https://"+host+tc.path, nil)
		if tc.auth {
			req.Header.Set("Authorization", "Bearer "+cliToken)
		}
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s%s = %d, want 404 or 405", tc.method, host, tc.path, rec.Code)
		}
	}
}

func TestStatusPageResponseHasZeroScriptsAndSafeHeaders(t *testing.T) {
	xssTitle := `Acme <script>alert("xss")</script> Status`
	site, _, _ := setupStatusHostFixture(t, xssTitle)

	targets := []string{
		"https://cloud.moin.run/s/acme",
		"https://status.moin.run/acme",
	}

	for _, target := range targets {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", target, rec.Code)
		}
		html := rec.Body.String()
		if strings.Contains(strings.ToLower(html), "<script") {
			t.Errorf("GET %s rendered a <script tag", target)
		}
		if !strings.Contains(html, "&lt;script&gt;") {
			t.Errorf("GET %s did not HTML-escape title XSS payload", target)
		}
		if cookies := rec.Result().Cookies(); len(cookies) != 0 || rec.Header().Get("Set-Cookie") != "" {
			t.Errorf("GET %s set cookies: %v", target, cookies)
		}
		if got := rec.Header().Get("Cache-Control"); got != "public, max-age=30" {
			t.Errorf("GET %s Cache-Control = %q, want public, max-age=30", target, got)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("GET %s X-Frame-Options = %q, want DENY", target, got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("GET %s X-Content-Type-Options = %q, want nosniff", target, got)
		}
		if got := rec.Header().Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
			t.Errorf("GET %s Referrer-Policy = %q, want strict-origin-when-cross-origin", target, got)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("GET %s Content-Security-Policy = %q", target, csp)
		}
	}
}

func TestRateLimitIgnoresSpoofedCloudflareHeaderFromPublicIP(t *testing.T) {
	appURL := "https://cloud.moin.run"
	site := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: appURL}}, testCloud(t, appURL, &outbox{}))

	for i := range 11 {
		form := url.Values{"mail": {fmt.Sprintf("user%d@example.com", i)}}.Encode()
		req := httptest.NewRequest(http.MethodPost, appURL+"/login", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "198.51.100.7:54321"
		req.Header.Set("CF-Connecting-IP", fmt.Sprintf("203.0.113.%d", i+1))
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)

		want := http.StatusOK
		if i == 10 {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("public IP request %d with spoofed CF-Connecting-IP: status = %d, want %d", i+1, rec.Code, want)
		}
	}

	otherForm := url.Values{"mail": {"other@example.com"}}.Encode()
	otherReq := httptest.NewRequest(http.MethodPost, appURL+"/login", strings.NewReader(otherForm))
	otherReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	otherReq.RemoteAddr = "198.51.100.8:54321"
	otherRec := httptest.NewRecorder()
	site.ServeHTTP(otherRec, otherReq)
	if otherRec.Code != http.StatusOK {
		t.Fatalf("different public IP status = %d, want 200", otherRec.Code)
	}

	for i := range 12 {
		form := url.Values{"mail": {fmt.Sprintf("proxied%d@example.com", i)}}.Encode()
		req := httptest.NewRequest(http.MethodPost, appURL+"/login", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "127.0.0.1:54321"
		req.Header.Set("CF-Connecting-IP", fmt.Sprintf("203.0.113.%d", i+50))
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("trusted loopback proxy request %d with distinct CF-Connecting-IP: status = %d, want 200", i+1, rec.Code)
		}
	}
}
