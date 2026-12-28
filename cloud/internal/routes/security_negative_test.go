package routes

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/axadrn/moin/cloud/internal/config"
)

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
