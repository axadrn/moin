package mailer

import (
	"context"
	"log/slog"
)

type Message struct {
	To      string
	Subject string
	Text    string
}

type Mailer interface {
	Send(ctx context.Context, message Message) error
}

func New(accountID, token, from, api string) Mailer {
	if accountID == "" || token == "" {
		return Log{}
	}
	return NewCloudflare(accountID, token, from, api)
}

type Log struct{}

func (Log) Send(_ context.Context, message Message) error {
	slog.Info("mail not sent, written to the log", "to", message.To, "subject", message.Subject, "text", message.Text)
	return nil
}
