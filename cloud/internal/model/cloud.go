package model

import (
	"slices"
	"time"
)

type CloudView struct {
	NeedsYou []string
	Servers  []ServerView
	Outages  []OutageView
}

type ServerView struct {
	Name, Version, State string
	Reported             string
	Silent               bool
	Problem              *Need
	Problems             []Need
	OK                   bool
	Apps                 []AppView
}

func (server ServerView) NeedsYou() []Need {
	var out []Need
	if server.Problem != nil {
		out = append(out, *server.Problem)
	}
	out = append(out, server.Problems...)
	for _, app := range server.Apps {
		out = append(out, app.needsYou()...)
	}
	return out
}

func (app AppView) needsYou() []Need {
	var out []Need
	if app.Problem != nil {
		out = append(out, *app.Problem)
	}
	for _, line := range slices.Concat(app.Domains, app.Databases) {
		if line.Problem != nil {
			out = append(out, *line.Problem)
		}
	}
	return out
}

type Uptime struct {
	H24 float64 `json:"24h"`
	D7  float64 `json:"7d"`
	D30 float64 `json:"30d"`
	D90 float64 `json:"90d"`
}

type AppView struct {
	Name, State, Origin string
	Problem             *Need
	OK, Stopped         bool
	Domains, Databases  []LineView
}

type LineView struct {
	Name, State string
	CheckedAt   time.Time
	Checked     string
	StatusCode  int
	Uptime      *Uptime
	Problem     *Need
}

type Need struct {
	What, Detail, Command string
}

func (n Need) String() string {
	line := n.What
	if n.Detail != "" {
		line += " " + n.Detail
	}
	if n.Command != "" {
		line += " On your computer: " + n.Command
	}
	return line
}

type OutageView struct {
	Server, Domain, Reason string
	Started, Ended         time.Time
	Open                   bool
}

type StatusPage struct {
	ID          string    `json:"-"`
	WorkspaceID string    `json:"-"`
	Slug        string    `json:"slug"`
	Title       string    `json:"title"`
	Domains     []string  `json:"domains"`
	Enabled     bool      `json:"enabled"`
	Created     time.Time `json:"created"`
}

type PublicDomainView struct {
	Name       string
	State      string
	OK         bool
	Unknown    bool
	CheckedAt  time.Time
	Checked    string
	StatusCode int
	Uptime     Uptime
}

type PublicIncidentView struct {
	Domain  string
	Reason  string
	From    string
	Lasted  string
	Started time.Time
	Ended   time.Time
	Open    bool
}

type PublicStatusView struct {
	Slug      string
	Title     string
	AllOK     bool
	AnyDown   bool
	Updated   string
	UpdatedAt time.Time
	Domains   []PublicDomainView
	Incidents []PublicIncidentView
}

type Heartbeat struct {
	ID           string    `json:"-"`
	WorkspaceID  string    `json:"-"`
	Name         string    `json:"name"`
	EverySeconds int       `json:"every_seconds"`
	GraceSeconds int       `json:"grace_seconds"`
	LastPing     time.Time `json:"last_ping,omitzero"`
	Down         bool      `json:"down"`
	DownSince    time.Time `json:"down_since,omitzero"`
	Created      time.Time `json:"created"`
}
