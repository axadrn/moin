package pages

import (
	"strconv"
	"time"

	"github.com/axadrn/moin/cloud/internal/brand"
	"github.com/axadrn/moin/cloud/internal/workspace"
	"github.com/axadrn/moin/internal/ui/components"
)

// Cloud is what every page of a signed-in workspace shows in its bar:
// whose it is and its plan.
type Cloud struct {
	Mail string
	Plan Plan
}

// Plan is the plan of a workspace in words: its name, a few words after
// it, its state, a sentence, and what it offers: to subscribe, or Billing
// at Stripe.
type Plan struct {
	Name, Note, Text string
	State            components.State
	// AlertsOn says whether alerts and copies are on.
	AlertsOn bool
	// Subscribe offers the prices. Billing links Stripe's portal.
	Subscribe, Billing bool
}

// PlanOf is the plan of space at now. sells says whether this site can
// sell: it has Stripe.
func PlanOf(space workspace.Workspace, now time.Time, sells bool) Plan {
	plan := Plan{
		AlertsOn:  space.AlertsOn(now),
		Subscribe: sells && space.Status != "paid",
		Billing:   sells && space.StripeCustomer != "",
	}
	switch {
	case space.Status == "paid":
		plan.Name, plan.State = "Paid", components.StateLive
		plan.Text = "Alerts and copies are on. Invoices, the card and cancel are in Billing."
		if !space.PaidUntil.IsZero() {
			plan.Note = "until " + space.PaidUntil.Format("Jan 2, 2006")
			plan.Text = "Paid until " + longDate(space.PaidUntil) + ". " + plan.Text
		}
	case !plan.AlertsOn:
		plan.Name, plan.State = "Alerts off", components.StateFailed
		plan.Note = "subscription ended"
		if space.Status == "trial" {
			plan.Note = "trial ended " + space.TrialEnds.Format("Jan 2")
		}
		plan.Text = "Your servers still report, and this page still shows them. Nobody gets a mail when one goes silent, and no new copy is taken."
	case space.TrialDays > 30:
		plan.Name, plan.State = "Free year", components.StateLive
		plan.Note = "starts with the first report"
		plan.Text = "A year with alerts and copies, from the first report. Then $49 a year. The launch price stays yours."
		if !space.TrialEnds.IsZero() {
			plan.Note = "until " + space.TrialEnds.Format("Jan 2, 2006")
			plan.Text = "Free until " + longDate(space.TrialEnds) + ". Then $49 a year. The launch price stays yours."
		}
	case space.TrialEnds.IsZero():
		plan.Name, plan.State = "Trial", components.StateIdle
		plan.Note = "starts with the first report"
		plan.Text = strconv.Itoa(space.TrialDays) + " days with alerts and copies, from the first report. 5 GB of copies during the trial. No card needed."
	default:
		plan.Name, plan.State = "Trial", components.StateIdle
		plan.Note = daysLeft(space.TrialEnds.Sub(now))
		plan.Text = "Alerts and copies are on until " + longDate(space.TrialEnds) + ". 5 GB of copies during the trial. No card needed."
	}
	return plan
}

// longDate is a date as the pages write it: November 28, 2026.
func longDate(t time.Time) string {
	return t.Format("January 2, 2006")
}

// daysLeft is how many days are left, rounded up.
func daysLeft(d time.Duration) string {
	days := int((d + 24*time.Hour - 1) / (24 * time.Hour))
	if days == 1 {
		return "1 day left"
	}
	return strconv.Itoa(days) + " days left"
}

// cloudFreeYear is where a bug or an idea wins a free year of moin cloud:
// the same place the landing page points to.
const cloudFreeYear = homeFreeYear

// connectCommand is the command that connects a server to moin cloud and
// signs the laptop in.
func connectCommand(server string) string {
	return brand.Name + " watcher connect --server " + server
}

// plural is n and its word, with an s when it is not one.
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}
