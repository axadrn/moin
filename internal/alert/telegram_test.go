package alert

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type answer struct {
	status int
	body   string
}

func TestTelegramFindsTheChat(t *testing.T) {
	const token = "123:secret-bot-token"
	bot := answer{200, `{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"Ops","username":"ops_bot"}}`}
	old := answer{200, `{"ok":true,"result":[{"update_id":7,"message":{"chat":{"id":5,"type":"private","first_name":"Stranger"}}}]}`}
	for _, each := range []struct {
		name    string
		answers map[string]answer
		wantID  int64
		wantErr bool
	}{
		{"a new message", map[string]answer{
			"getMe":         bot,
			"getUpdates -1": old,
			"getUpdates 8":  {200, `{"ok":true,"result":[{"update_id":8,"message":{"chat":{"id":-42,"type":"group","title":"Ops team"}}}]}`},
		}, -42, false},
		{"an error", map[string]answer{
			"getMe":         bot,
			"getUpdates -1": {400, `{"ok":false,"error_code":400,"description":"Bad Request: bot ` + token + ` is odd"}`},
		}, 0, true},
	} {
		t.Run(each.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
				key := strings.TrimSpace(method + " " + r.URL.Query().Get("offset"))
				reply, ok := each.answers[key]
				if !ok {
					t.Errorf("unexpected call %s", key)
					reply = answer{500, `{"ok":false}`}
				}
				w.WriteHeader(reply.status)
				_, _ = io.WriteString(w, reply.body)
			}))
			defer server.Close()
			saved := telegramAPI
			telegramAPI = server.URL
			defer func() { telegramAPI = saved }()
			if _, err := TelegramBot(context.Background(), token); err != nil {
				t.Fatal(err)
			}
			chat, err := TelegramChat(context.Background(), token)
			if each.wantErr {
				if err == nil || strings.Contains(err.Error(), token) {
					t.Errorf("err = %v, want an error without the token", err)
				}
				return
			}
			if err != nil || chat.ID != each.wantID {
				t.Errorf("chat = %+v, %v; want %d", chat, err, each.wantID)
			}
		})
	}
}

func TestTelegramRejectsBadToken(t *testing.T) {
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	saved := telegramAPI
	telegramAPI = server.URL
	defer func() { telegramAPI = saved }()

	for _, bad := range []string{"", "123:abc/def", "123:abc?x=1", "123:abc#frag", "123:abc def", "123:abc\ndef"} {
		if _, err := TelegramBot(context.Background(), bad); err == nil {
			t.Errorf("TelegramBot(%q) = nil, want error", bad)
		}
	}
	if called {
		t.Fatal("invalid token triggered an HTTP request")
	}
}
