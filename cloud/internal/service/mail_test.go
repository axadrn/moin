package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewMailerProductionRequiresCredentials(t *testing.T) {
	if _, err := NewMailer("", "", "noreply@example.com", "https://api.cloudflare.com/client/v4", false); err == nil {
		t.Error("production NewMailer with empty credentials succeeded, want error")
	}
	if _, err := NewMailer("acct", "", "noreply@example.com", "https://api.cloudflare.com/client/v4", false); err == nil {
		t.Error("production NewMailer with empty token succeeded, want error")
	}
	devMailer, err := NewMailer("", "", "noreply@example.com", "https://api.cloudflare.com/client/v4", true)
	if err != nil {
		t.Fatalf("development NewMailer returned error: %v", err)
	}
	if _, ok := devMailer.(LogMailer); !ok {
		t.Errorf("development NewMailer = %T, want LogMailer", devMailer)
	}
	prodMailer, err := NewMailer("acct", "secret", "noreply@example.com", "https://api.cloudflare.com/client/v4", false)
	if err != nil {
		t.Fatalf("production NewMailer with credentials returned error: %v", err)
	}
	if _, ok := prodMailer.(*CloudflareMailer); !ok {
		t.Errorf("production NewMailer = %T, want *CloudflareMailer", prodMailer)
	}
}

func TestCloudflareMailerRefusesRedirects(t *testing.T) {
	redirectHit := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectHit = true
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer target.Close()

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer api.Close()

	mailer := NewCloudflareMailer("acct", "secret-token", "noreply@example.com", api.URL)
	err := mailer.Send(t.Context(), Mail{To: "ada@example.com", Subject: "Sign in", Text: "https://example.com/login/link?token=abc"})
	if err == nil {
		t.Fatal("Send succeeded on redirect, want error")
	}
	if redirectHit {
		t.Error("CloudflareMailer followed redirect and leaked credentials")
	}
}

func TestCloudflareMailerBounceClassification(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantBounce bool
	}{
		{
			name:       "permanent bounce in result",
			status:     http.StatusOK,
			body:       `{"success":true,"result":{"permanent_bounces":["bad@example.com"]}}`,
			wantBounce: true,
		},
		{
			name:       "400 recipient rejected",
			status:     http.StatusBadRequest,
			body:       `{"success":false,"errors":[{"code":1001,"message":"invalid recipient"}]}`,
			wantBounce: true,
		},
		{
			name:       "422 unprocessable recipient",
			status:     http.StatusUnprocessableEntity,
			body:       `{"success":false,"errors":[{"code":1002,"message":"suppressed address"}]}`,
			wantBounce: true,
		},
		{
			name:       "429 rate limited retries",
			status:     http.StatusTooManyRequests,
			body:       `{"success":false,"errors":[{"code":10000,"message":"rate limited"}]}`,
			wantBounce: false,
		},
		{
			name:       "401 auth error retries",
			status:     http.StatusUnauthorized,
			body:       `{"success":false,"errors":[{"code":9109,"message":"invalid token"}]}`,
			wantBounce: false,
		},
		{
			name:       "500 server error retries",
			status:     http.StatusInternalServerError,
			body:       `{"success":false}`,
			wantBounce: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer api.Close()

			mailer := NewCloudflareMailer("acct", "secret", "noreply@example.com", api.URL)
			err := mailer.Send(t.Context(), Mail{To: "bad@example.com", Subject: "Alert", Text: "Down"})
			if err == nil {
				t.Fatal("Send returned nil, want error")
			}
			if got := errors.Is(err, ErrBounced); got != tc.wantBounce {
				t.Errorf("errors.Is(%v, ErrBounced) = %v, want %v", err, got, tc.wantBounce)
			}
		})
	}
}
