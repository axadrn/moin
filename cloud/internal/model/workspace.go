package model

import "time"

type Workspace struct {
	ID                 string
	OwnerID            string
	Mail               string
	Status             string
	TrialDays          int
	TrialEnds          time.Time
	PaidUntil          time.Time
	Coupon             string
	StripeCustomer     string
	StripeSubscription string
}

func (w Workspace) AlertsOn(now time.Time) bool {
	switch w.Status {
	case "paid":
		return true
	case "trial":
		return w.TrialEnds.IsZero() || now.Before(w.TrialEnds)
	}
	return false
}

type Session struct {
	ID       string
	Kind     string
	Created  time.Time
	LastUsed time.Time
	This     bool
}

type Backup struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"-"`
	Server      string    `json:"server"`
	App         string    `json:"app"`
	Database    string    `json:"database"`
	MadeAt      time.Time `json:"made_at"`
	Size        int64     `json:"size"`
	State       string    `json:"-"`
}

func (c Backup) Key() string {
	return c.WorkspaceID + "/" + c.ID + ".age"
}
