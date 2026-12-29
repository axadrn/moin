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
