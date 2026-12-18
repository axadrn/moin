package pages

import (
	"strconv"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/components"
)

type Cloud struct {
	Mail string
	Plan Plan
}

type Plan struct {
	Name, Note, Text   string
	State              components.State
	AlertsOn           bool
	Subscribe, Billing bool
}

func PlanOf(space model.Workspace, now time.Time, sells bool) Plan {
	plan := Plan{
		AlertsOn:  space.AlertsOn(now),
		Subscribe: sells && space.Status != "paid",
		Billing:   sells && space.StripeCustomer != "",
	}
	switch {
	case space.Status == "paid":
		plan.Name, plan.State = "Paid", components.StateLive
		plan.Text = "Alerts and backups are on. Invoices, the card and cancel are in Billing."
		if !space.PaidUntil.IsZero() {
			plan.Note = "until " + human.Day(space.PaidUntil)
			plan.Text = "Paid until " + human.Day(space.PaidUntil) + ". " + plan.Text
		}
	case !plan.AlertsOn:
		plan.Name, plan.State = "Alerts off", components.StateFailed
		plan.Note = "subscription ended"
		if space.Status == "trial" {
			plan.Note = "trial ended " + human.Day(space.TrialEnds)
		}
		plan.Text = "Your servers still report, and this page still shows them. Nobody gets a mail when one goes silent, and no new backup is taken."
	case space.TrialDays > 30:
		plan.Name, plan.State = "Free year", components.StateLive
		plan.Note = "starts with the first report"
		plan.Text = "A year with alerts and backups, from the first report. Then $49 a year. The launch price stays yours."
		if !space.TrialEnds.IsZero() {
			plan.Note = "until " + human.Day(space.TrialEnds)
			plan.Text = "Free until " + human.Day(space.TrialEnds) + ". Then $49 a year. The launch price stays yours."
		}
	case space.TrialEnds.IsZero():
		plan.Name, plan.State = "Trial", components.StateIdle
		plan.Note = "starts with the first report"
		plan.Text = strconv.Itoa(space.TrialDays) + " days with alerts and backups, from the first report. 5 GB of backups during the trial. No card needed."
	default:
		plan.Name, plan.State = "Trial", components.StateIdle
		plan.Note = daysLeft(space.TrialEnds.Sub(now))
		plan.Text = "Alerts and backups are on until " + human.Day(space.TrialEnds) + ". 5 GB of backups during the trial. No card needed."
	}
	return plan
}

func daysLeft(d time.Duration) string {
	days := int((d + 24*time.Hour - 1) / (24 * time.Hour))
	if days == 1 {
		return "1 day left"
	}
	return strconv.Itoa(days) + " days left"
}

const cloudFreeYear = homeFreeYear

func connectCommand(server string) string {
	return build.Name + " cloud connect --server " + server
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
