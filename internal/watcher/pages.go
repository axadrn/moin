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

// What the pages of pages.templ count and how they color it.

// summary counts what a watcher's servers report, for the overview.
type summary struct {
	Servers, Silent       int
	Apps, Stopped         int
	StoppedOnPurpose      int
	Databases, Fine       int
	Domains, Up           int
	KnocksToday, KnocksYr int64
	// FirstRed is the first database with a problem.
	FirstRed string
}

// summarize counts the servers, apps, databases and domains of servers.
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

// serverCount counts one server.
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

// serverState is the dot of a server: red when it is silent, open before
// its first report, green while it reports.
func serverState(server ServerView) components.State {
	switch {
	case server.Silent:
		return components.StateFailed
	case server.Reported == "":
		return components.StateIdle
	}
	return components.StateLive
}

// serverWord is the word next to a server's dot.
func serverWord(server ServerView) string {
	switch {
	case server.Silent:
		return "silent"
	case server.Reported == "":
		return "no report yet"
	}
	return "online"
}

// serverNote is what stands after a server's state on its page: its
// version and its last report.
func serverNote(server ServerView) string {
	if server.Reported == "" {
		return ""
	}
	return server.Version + " · " + server.State
}

// needsYou is one line for each server that needs you, a link to its
// page: "staging: 4 things need you".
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

// rowState is the one dot of a server on the overview: red with an
// issue, green without.
func rowState(issues int) components.State {
	if issues > 0 {
		return components.StateFailed
	}
	return components.StateLive
}

// issuesWord says how many issues a server has: "1 issue", "4 issues".
func issuesWord(n int) string {
	if n == 1 {
		return "1 issue"
	}
	return strconv.Itoa(n) + " issues"
}

// reportedLine is the version of a server and when it last reported:
// "v1.0.0 · 4m ago", with "outdated, newest v1.2.0" between them when a
// newer release is out.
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

// serverHref is the page of a server, under base.
func serverHref(base, name string) string {
	return base + "/servers/" + name
}

// appState is the dot of an app: red when it is not fine, quiet while it
// is stopped on purpose, green otherwise.
func appState(app AppView) components.State {
	switch {
	case !app.OK:
		return components.StateFailed
	case app.Stopped:
		return components.StateIdle
	}
	return components.StateLive
}

// lineState is the dot of a domain or a database: red with a problem,
// open while a domain was not visited yet, green otherwise.
func lineState(line LineView) components.State {
	switch {
	case line.Problem != nil:
		return components.StateFailed
	case strings.HasPrefix(line.State, "not visited"):
		return components.StateIdle
	}
	return components.StateLive
}

// outageState is the dot of an outage: red while it lasts, quiet after.
func outageState(open bool) components.State {
	if open {
		return components.StateFailed
	}
	return components.StateIdle
}

// checkState is the dot of a restore check: a quiet check when it
// restored, red when not.
func checkState(ok bool) components.State {
	if ok {
		return components.StateDone
	}
	return components.StateFailed
}

// outageNote says how long an outage lasted, and why: "12 minutes so
// far. DNS has no address."
func outageNote(o OutageView) string {
	return strings.TrimSpace(sentence(o.Lasted) + " " + sentence(o.Reason))
}

// newestChecks is the newest check of each database, newest first.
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

// first is at most n of list.
func first[T any](list []T, n int) []T {
	return list[:min(len(list), n)]
}

// database is one database of a server, with the app it belongs to.
type database struct {
	LineView
	App string
}

// databasesOf are the databases of every app of a server.
func databasesOf(server ServerView) []database {
	var out []database
	for _, app := range server.Apps {
		for _, db := range app.Databases {
			out = append(out, database{LineView: db, App: app.Name})
		}
	}
	return out
}

// KnockBars are the ports with the most knocks today as Bars, at most n,
// the most first: the name people know each by, its port numbers, its
// knocks and its share of today.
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

// ServerPage is what the page of the server called name shows: the
// server and its outages. ok is false when v has no server of that name.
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
