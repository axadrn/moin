package alert

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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
		want    string
	}{
		{"a new message", map[string]answer{
			"getMe":         bot,
			"getUpdates -1": old,
			"getUpdates 8":  {200, `{"ok":true,"result":[{"update_id":8,"message":{"chat":{"id":-42,"type":"group","title":"Ops team"}}}]}`},
		}, "ops_bot found Ops team (group) -42"},
		{"added to a channel", map[string]answer{
			"getMe":         bot,
			"getUpdates -1": {200, `{"ok":true,"result":[]}`},
			"getUpdates 0":  {200, `{"ok":true,"result":[{"update_id":3,"my_chat_member":{"chat":{"id":-1007,"type":"channel","title":"Alerts"}}}]}`},
		}, "ops_bot found Alerts (channel) -1007"},
		{"a wrong token", map[string]answer{
			"getMe": {401, `{"ok":false,"error_code":401,"description":"Unauthorized"}`},
		}, "telegram does not know this token. Copy it again from @BotFather"},
		{"a webhook", map[string]answer{
			"getMe":         bot,
			"getUpdates -1": {409, `{"ok":false,"error_code":409,"description":"Conflict: can't use getUpdates method while webhook is active"}`},
		}, "the bot has a webhook, or another program reads its messages. Pass --chat-id"},
		{"an error", map[string]answer{
			"getMe":         bot,
			"getUpdates -1": {400, `{"ok":false,"error_code":400,"description":"Bad Request: bot ` + token + ` is odd"}`},
		}, "telegram answered HTTP 400: Bad Request: bot … is odd"},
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
			got, err := findChat(context.Background(), token)
			if err != nil {
				got = err.Error()
			}
			if got != each.want {
				t.Errorf("got %q, want %q", got, each.want)
			}
		})
	}
}

func findChat(ctx context.Context, token string) (string, error) {
	bot, err := TelegramBot(ctx, token)
	if err != nil {
		return "", err
	}
	chat, err := TelegramChat(ctx, token)
	if err != nil {
		return "", err
	}
	return bot + " found " + chat.Name() + " (" + chat.Type + ") " + strconv.FormatInt(chat.ID, 10), nil
}
