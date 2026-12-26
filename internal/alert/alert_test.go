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
	"unicode/utf8"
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
		signature = r.Header.Values(SignatureHeader)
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
	if err == nil || err.Error() != "HTTP 403" {
		t.Fatalf("err = %v, want HTTP 403 without response body", err)
	}
	server.Close()
	err = Send(context.Background(), Destination{Kind: "webhook", URL: address}, down)
	if err == nil || strings.Contains(err.Error(), "secret-token") || strings.Contains(err.Error(), "/hook/") {
		t.Errorf("err = %v, want no url or secret in it", err)
	}
}

func TestSendWebhookHidesPathOnlyTokenInBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "Cannot POST "+r.URL.Path)
	}))
	defer server.Close()
	address := server.URL + "/hook/secret-path-token"
	err := Send(context.Background(), Destination{Kind: "webhook", URL: address}, down)
	if err == nil || err.Error() != "HTTP 404" {
		t.Fatalf("err = %v, want HTTP 404", err)
	}
	if strings.Contains(err.Error(), "secret-path-token") || strings.Contains(err.Error(), "/hook/") {
		t.Errorf("err = %v, leaked path token from response body", err)
	}
}

func TestAlertLengthCaps(t *testing.T) {
	cases := []struct {
		name  string
		title string
		text  string
	}{
		{"plain", strings.Repeat("a", 5000), strings.Repeat("b", 5000)},
		{"discord escapes", strings.Repeat("*", 5000), strings.Repeat("*_`~|\\", 1000)},
		{"html escapes", strings.Repeat(`"`, 5000), strings.Repeat(`<>&"'`, 1000)},
		{"multibyte", strings.Repeat("é", 5000), strings.Repeat("🔥", 5000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Message{Event: "down", Server: "prod", App: "shop", Title: tc.title, Text: tc.text}
			discord := discordText(m)
			if n := utf8.RuneCountInString(discord); n >= 2000 {
				t.Errorf("discordText has %d runes, want < 2000", n)
			}
			if !utf8.ValidString(discord) {
				t.Errorf("discordText is not valid UTF-8")
			}
			if strings.HasSuffix(discord, `\…`) && !strings.HasSuffix(discord, `\\…`) {
				t.Errorf("discordText has dangling escape before ellipsis")
			}
			telegram := telegramText(m)
			if n := utf8.RuneCountInString(telegram); n >= 4096 {
				t.Errorf("telegramText has %d runes, want < 4096", n)
			}
			if !utf8.ValidString(telegram) {
				t.Errorf("telegramText is not valid UTF-8")
			}
		})
	}

	huge := Message{Event: "down", Server: "prod", App: "shop", Title: strings.Repeat("t", 5000), Text: strings.Repeat("x", 5000)}
	discordServer, _, discordBody := receiver(t, http.StatusOK)
	if err := Send(context.Background(), Destination{Kind: "discord", URL: discordServer.URL}, huge); err != nil {
		t.Fatal(err)
	}
	if content, _ := (*discordBody)["content"].(string); content == "" || utf8.RuneCountInString(content) >= 2000 {
		t.Errorf("sent discord content has %d runes, want 1..1999", utf8.RuneCountInString(content))
	}

	telegramServer, _, telegramBody := receiver(t, http.StatusOK)
	saved := telegramAPI
	telegramAPI = telegramServer.URL
	defer func() { telegramAPI = saved }()
	if err := Send(context.Background(), Destination{Kind: "telegram", Token: "123:abc", ChatID: "42"}, huge); err != nil {
		t.Fatal(err)
	}
	if text, _ := (*telegramBody)["text"].(string); text == "" || utf8.RuneCountInString(text) >= 4096 {
		t.Errorf("sent telegram text has %d runes, want 1..4095", utf8.RuneCountInString(text))
	}
}

func TestNewSenderDisablesKeepAlives(t *testing.T) {
	sender := NewSender(nil)
	transport, ok := sender.client.Transport.(*http.Transport)
	if !ok || !transport.DisableKeepAlives {
		t.Fatalf("transport = %T, DisableKeepAlives = %v, want true", sender.client.Transport, ok && transport.DisableKeepAlives)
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
		{Kind: "webhook", URL: "http://127.0.0.1.nip.io/hook"},
	} {
		if err := Send(context.Background(), d, down); err == nil {
			t.Errorf("Send(%v) = nil, want an error", d)
		}
	}
}
