package watcher

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/internal/ui/components"
)

type summary struct {
	Servers, Silent       int
	Apps, Stopped         int
	StoppedOnPurpose      int
	Databases, Fine       int
	Domains, Up           int
	KnocksToday, KnocksYr int64
	FirstRed              string
}

func summarize(servers []ServerView) summary {
	var s summary
	for _, server := range servers {
		c := serverCount(server)
		s.Servers++
		if server.Silent {
			s.Silent++
		}
		s.Apps += c.Apps
		s.Stopped += c.Stopped
		s.StoppedOnPurpose += c.StoppedOnPurpose
		s.Databases += c.Databases
		s.Fine += c.Fine
		s.Domains += c.Domains
		s.Up += c.Up
		s.KnocksToday += c.KnocksToday
		s.KnocksYr += c.KnocksYr
		if s.FirstRed == "" {
			s.FirstRed = c.FirstRed
		}
	}
	return s
}

func serverCount(server ServerView) summary {
	s := summary{Servers: 1}
	if server.Knocks != nil {
		s.KnocksToday, s.KnocksYr = server.Knocks.Today, server.Knocks.Year
	}
	for _, app := range server.Apps {
		s.Apps++
		if app.Problem != nil {
			s.Stopped++
		}
		if app.Stopped {
			s.StoppedOnPurpose++
		}
		for _, d := range app.Domains {
			s.Domains++
			if d.Problem == nil {
				s.Up++
			}
		}
		for _, db := range app.Databases {
			s.Databases++
			if db.Problem == nil {
				s.Fine++
			} else if s.FirstRed == "" {
				s.FirstRed = db.Name
			}
		}
	}
	return s
}

func serverState(server ServerView) components.State {
	switch {
	case server.Silent:
		return components.StateFailed
	case server.Reported == "":
		return components.StateIdle
	}
	return components.StateLive
}

func serverWord(server ServerView) string {
	switch {
	case server.Silent:
		return "silent"
	case server.Reported == "":
		return "no report yet"
	}
	return "online"
}

func serverNote(server ServerView) string {
	if server.Reported == "" {
		return ""
	}
	return server.Version + " · " + server.State
}

func needsYou(base string, servers []ServerView) []components.NoticeLine {
	var lines []components.NoticeLine
	for _, server := range servers {
		switch n := len(server.NeedsYou()); n {
		case 0:
		case 1:
			lines = append(lines, components.NoticeLine{Text: server.Name + ": 1 thing needs you", Href: serverHref(base, server.Name)})
		default:
			lines = append(lines, components.NoticeLine{Text: server.Name + ": " + strconv.Itoa(n) + " things need you", Href: serverHref(base, server.Name)})
		}
	}
	return lines
}

func rowState(issues int) components.State {
	if issues > 0 {
		return components.StateFailed
	}
	return components.StateLive
}

func issuesWord(n int) string {
	if n == 1 {
		return "1 issue"
	}
	return strconv.Itoa(n) + " issues"
}

func reportedLine(server ServerView) string {
	switch {
	case server.Reported == "":
		return "No report yet"
	case server.Version == "":
		return server.Reported
	case server.Outdated:
		return server.Version + " · outdated, newest " + server.Latest + " · " + server.Reported
	}
	return server.Version + " · " + server.Reported
}

func serverHref(base, name string) string {
	return base + "/servers/" + name
}

func appState(app AppView) components.State {
	switch {
	case !app.OK:
		return components.StateFailed
	case app.Stopped:
		return components.StateIdle
	}
	return components.StateLive
}

func lineState(line LineView) components.State {
	switch {
	case line.Problem != nil:
		return components.StateFailed
	case strings.HasPrefix(line.State, "not visited"):
		return components.StateIdle
	}
	return components.StateLive
}

func outageState(open bool) components.State {
	if open {
		return components.StateFailed
	}
	return components.StateIdle
}

func checkState(ok bool) components.State {
	if ok {
		return components.StateDone
	}
	return components.StateFailed
}

func outageNote(o OutageView) string {
	return strings.TrimSpace(sentence(o.Lasted) + " " + sentence(o.Reason))
}

func newestChecks(checks []CheckView) []CheckView {
	seen := map[string]bool{}
	var out []CheckView
	for _, c := range checks {
		key := c.Server + "\x00" + c.What
		if !seen[key] {
			seen[key] = true
			out = append(out, c)
		}
	}
	return out
}

func first[T any](list []T, n int) []T {
	return list[:min(len(list), n)]
}

type database struct {
	LineView
	App string
}

func databasesOf(server ServerView) []database {
	var out []database
	for _, app := range server.Apps {
		for _, db := range app.Databases {
			out = append(out, database{LineView: db, App: app.Name})
		}
	}
	return out
}

func KnockBars(k report.Knocks, n int) []components.BarRow {
	type knock struct {
		bar   components.BarRow
		count int64
	}
	var knocks []knock
	for name, count := range k.TodayByName {
		bar := components.BarRow{Label: "Other ports", Value: human.Count(count)}
		if k.Today > 0 {
			bar.Share = count * 100 / k.Today
		}
		for _, port := range report.KnockPorts {
			if port.Name == name {
				bar.Label = port.Label
				var numbers []string
				for _, number := range port.Ports {
					numbers = append(numbers, strconv.Itoa(number))
				}
				bar.Note = strings.Join(numbers, ", ")
			}
		}
		knocks = append(knocks, knock{bar, count})
	}
	slices.SortFunc(knocks, func(a, b knock) int {
		return cmp.Or(cmp.Compare(b.count, a.count), cmp.Compare(a.bar.Label, b.bar.Label))
	})
	var bars []components.BarRow
	for _, top := range first(knocks, n) {
		bars = append(bars, top.bar)
	}
	return bars
}

func (v View) ServerPage(name string) (p ServerProps, ok bool) {
	i := slices.IndexFunc(v.Servers, func(s ServerView) bool { return s.Name == name })
	if i < 0 {
		return p, false
	}
	p.Server = v.Servers[i]
	for _, o := range v.Outages {
		if o.Server == name {
			p.Outages = append(p.Outages, o)
		}
	}
	return p, true
}
