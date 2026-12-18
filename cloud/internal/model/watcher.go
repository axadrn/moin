package model

import "slices"

type WatcherView struct {
	Name     string
	NeedsYou []string
	Servers  []ServerView
	Outages  []OutageView
	Checks   []CheckView
}

type ServerView struct {
	Name, Version, State string
	Reported             string
	Silent               bool
	Problem              *Need
	Problems             []Need
	OK                   bool
	Apps                 []AppView
	Outdated             bool
	Latest               string
}

func (server ServerView) NeedsYou() []Need {
	var out []Need
	if server.Problem != nil {
		out = append(out, *server.Problem)
	}
	out = append(out, server.Problems...)
	for _, app := range server.Apps {
		if app.Problem != nil {
			out = append(out, *app.Problem)
		}
		for _, line := range slices.Concat(app.Domains, app.Databases) {
			if line.Problem != nil {
				out = append(out, *line.Problem)
			}
		}
	}
	return out
}

type AppView struct {
	Name, State        string
	Problem            *Need
	OK, Stopped        bool
	Domains, Databases []LineView
}

type LineView struct {
	Name, State string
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
	Server, What, From, Lasted, Reason string
	Open                               bool
}

type CheckView struct {
	Server, What, At, Result string
	OK                       bool
}
