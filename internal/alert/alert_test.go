package alert

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func receiver(t *testing.T, status int) (*httptest.Server, *string, *map[string]any) {
	t.Helper()
	var path string
	body := map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &body); err != nil {
			t.Errorf("body is not JSON: %s", data)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("Content-Type = %q", r.Header.Get("Content-Type"))
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "nope")
	}))
	t.Cleanup(server.Close)
	return server, &path, &body
}

var down = Message{Event: "down", Server: "prod", App: "shop", Title: "shop.example.com is down", Text: "No answer within 10s.\n"}

func TestSendWebhookSigned(t *testing.T) {
	var body []byte
	var signature []string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		signature = r.Header.Values("X-Moin-Signature")
	}))
	defer server.Close()
	secret := "a-secret"
	if err := Send(context.Background(), Destination{Kind: "webhook", URL: server.URL, Secret: secret}, down); err != nil {
		t.Fatal(err)
	}
	if len(signature) != 1 {
		t.Fatalf("signature = %q", signature)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	if !hmac.Equal([]byte(signature[0]), []byte("sha256="+hex.EncodeToString(mac.Sum(nil)))) {
		t.Errorf("signature %q does not check out for %s", signature[0], body)
	}
	if err := Send(context.Background(), Destination{Kind: "webhook", URL: server.URL}, down); err != nil {
		t.Fatal(err)
	}
	if len(signature) != 0 {
		t.Errorf("a webhook without a secret is signed: %q", signature)
	}
}

func TestSendFailureHidesSecret(t *testing.T) {
	server, _, _ := receiver(t, http.StatusForbidden)
	address := server.URL + "/hook/secret-token"
	err := Send(context.Background(), Destination{Kind: "webhook", URL: address}, down)
	if err == nil || !strings.Contains(err.Error(), "HTTP 403: nope") {
		t.Fatalf("err = %v", err)
	}
	server.Close()
	err = Send(context.Background(), Destination{Kind: "webhook", URL: address}, down)
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("err = %v, want no secret in it", err)
	}
}

func TestSendRefusesBadDestination(t *testing.T) {
	for _, d := range []Destination{
		{Kind: "mail"}, {Kind: "telegram"}, {Kind: "webhook", URL: "ftp://example.com"},
		{Kind: "telegram", Token: "123/evil", ChatID: "1"},
		{Kind: "telegram", Token: "123?x=1", ChatID: "1"},
		{Kind: "telegram", Token: "123#frag", ChatID: "1"},
		{Kind: "telegram", Token: "123 bad", ChatID: "1"},
		{Kind: "telegram", Token: "123\tbad", ChatID: "1"},
		{Kind: "slack", URL: "http://hooks.example.com/x"}, {Kind: "webhook", URL: "http://10.0.0.5/hook"}, {Kind: "discord"},
		{Kind: "webhook", URL: "http://100.128.0.1/hook"}, {Kind: "webhook", URL: "http://203.0.113.7/hook"},
	} {
		if err := Send(context.Background(), d, down); err == nil {
			t.Errorf("Send(%v) = nil, want an error", d)
		}
	}
}
