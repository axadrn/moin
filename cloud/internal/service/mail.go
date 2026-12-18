package service

import (
	"context"
	"log/slog"
)

type Mail struct {
	To      string
	Subject string
	Text    string
}

type Mailer interface {
	Send(ctx context.Context, message Mail) error
}

func NewMailer(accountID, token, from, api string) Mailer {
	if accountID == "" || token == "" {
		return LogMailer{}
	}
	return NewCloudflareMailer(accountID, token, from, api)
}

type LogMailer struct{}

func (LogMailer) Send(_ context.Context, message Mail) error {
	slog.Info("mail not sent, written to the log", "to", message.To, "subject", message.Subject, "text", message.Text)
	return nil
}
