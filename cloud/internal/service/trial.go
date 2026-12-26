package service

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
)

func (c *Cloud) mailTrials(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, sendPassTimeout)
	defer cancel()
	due, err := c.store.TrialMailsDue(time.Now())
	if err != nil {
		slog.Error("trial mails", "error", err)
		return
	}
	for _, m := range due {
		message := trialMail(m.Day, m.Workspace.TrialEnds)
		message.To = m.Workspace.Mail
		err := c.mailer.Send(ctx, message)
		if err != nil && !errors.Is(err, ErrBounced) {
			slog.Error("trial mail not sent, trying again soon", "workspace", m.Workspace.ID, "error", err)
			continue
		}
		if errors.Is(err, ErrBounced) {
			slog.Warn("trial mail bounced, not trying again", "workspace", m.Workspace.ID, "error", err)
		}
		if err := c.store.TrialMailSent(m.Workspace.ID, m.Day); err != nil {
			slog.Error("trial mail sent, but not noted", "workspace", m.Workspace.ID, "error", err)
		}
	}
}

func trialMail(day int, ends time.Time) Mail {
	name := build.Name + " cloud"
	if day == 25 {
		return Mail{
			Subject: "Your " + name + " trial ends in 5 days",
			Text: "Your " + name + " trial ends on " + human.Day(ends) + ". After that, your servers still report, but alerts and backups pause.\n\n" +
				"Keep them on: " + build.Name + " cloud billing",
		}
	}
	return Mail{
		Subject: "Your " + name + " trial is over. Alerts are off",
		Text: "Your servers still report to " + name + ", but alerts and backups are off.\n\n" +
			"Turn them back on: " + build.Name + " cloud billing",
	}
}
