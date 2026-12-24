package alert

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Chat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

func (c Chat) Name() string {
	return cmp.Or(c.Title, c.FirstName, c.Username, strconv.FormatInt(c.ID, 10))
}

type inChat struct {
	Chat Chat `json:"chat"`
}

type update struct {
	ID           int64  `json:"update_id"`
	Message      inChat `json:"message"`
	ChannelPost  inChat `json:"channel_post"`
	MyChatMember inChat `json:"my_chat_member"`
}

func (u update) chat() Chat {
	return cmp.Or(u.Message.Chat, u.ChannelPost.Chat, u.MyChatMember.Chat)
}

var telegramClient = &http.Client{Timeout: 35 * time.Second, CheckRedirect: noRedirects}

func TelegramBot(ctx context.Context, token string) (string, error) {
	var bot struct {
		Username string `json:"username"`
	}
	if err := telegram(ctx, token, "getMe", nil, &bot); err != nil {
		return "", err
	}
	return bot.Username, nil
}

func TelegramChat(ctx context.Context, token string) (Chat, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	offset, err := nextUpdate(ctx, token)
	for err == nil {
		var updates []update
		err = telegram(ctx, token, "getUpdates", updatesFrom(offset, 25), &updates)
		for _, each := range updates {
			if chat := each.chat(); chat.ID != 0 {
				return chat, nil
			}
			offset = each.ID + 1
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Chat{}, errors.New("no message came in 5 minutes. Send one sooner, or pass --chat-id")
	}
	return Chat{}, err
}

func nextUpdate(ctx context.Context, token string) (int64, error) {
	var updates []update
	if err := telegram(ctx, token, "getUpdates", updatesFrom(-1, 0), &updates); err != nil || len(updates) == 0 {
		return 0, err
	}
	return updates[len(updates)-1].ID + 1, nil
}

func updatesFrom(offset int64, wait int) url.Values {
	return url.Values{"offset": {strconv.FormatInt(offset, 10)}, "timeout": {strconv.Itoa(wait)}}
}

func telegram(ctx context.Context, token, method string, query url.Values, result any) error {
	if err := checkTelegramToken(token); err != nil {
		return err
	}
	address := telegramAPI + "/bot" + token + "/" + method + "?" + query.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errors.New("this is not a Telegram bot token")
	}
	response, err := telegramClient.Do(request)
	if err != nil {
		return errors.New(scrub(err.Error(), token))
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusNotFound:
		return errors.New("telegram does not know this token. Copy it again from @BotFather")
	case http.StatusConflict:
		return errors.New("the bot has a webhook, or another program reads its messages. Pass --chat-id")
	}
	var answer struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&answer); err != nil || !answer.OK {
		return errors.New(scrub(fmt.Sprintf("telegram answered HTTP %d: %s", response.StatusCode, answer.Description), token))
	}
	return json.Unmarshal(answer.Result, result)
}
