package service

import (
	"context"
	"errors"
	"log/slog"
)

var ErrBounced = errors.New("mail bounced")

type Mail struct {
	To      string
	Subject string
	Text    string
}

type Mailer interface {
	Send(ctx context.Context, message Mail) error
}

func NewMailer(accountID, token, from, api string, development bool) (Mailer, error) {
	if accountID == "" || token == "" {
		if !development {
			return nil, errors.New("mail needs CLOUDFLARE_ACCOUNT_ID and CLOUDFLARE_API_TOKEN outside development")
		}
		return LogMailer{}, nil
	}
	return NewCloudflareMailer(accountID, token, from, api), nil
}

type LogMailer struct{}

func (LogMailer) Send(_ context.Context, message Mail) error {
	slog.Info("mail not sent, written to the log", "to", message.To, "subject", message.Subject, "text", message.Text)
	return nil
}
