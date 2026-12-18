package watcher

import (
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/report"
)

type View struct {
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
	Knocks               *report.Knocks
	Outdated             bool
	Latest               string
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
		line += " On your laptop: " + n.Command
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

func (w *Watcher) View() View {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.view(time.Now())
}

func (w *Watcher) view(now time.Time) View {
	v := View{Name: build.Name}
	for _, name := range w.servers {
		server := w.serverView(name, now)
		v.Servers = append(v.Servers, server)
		for _, need := range server.NeedsYou() {
			v.NeedsYou = append(v.NeedsYou, name+": "+need.String())
		}
	}
	for _, o := range slices.Backward(w.state.Outages) {
		v.Outages = append(v.Outages, outageLine(o, now))
	}
	type check struct {
		at   time.Time
		view CheckView
	}
	var checks []check
	for _, name := range w.servers {
		srv := w.state.Servers[name]
		if srv == nil {
			continue
		}
		for _, app := range srv.Report.Apps {
			for _, db := range app.Databases {
				if len(db.Checks) > 0 {
					for _, c := range db.Checks {
						if c.At.IsZero() {
							continue
						}
						checks = append(checks, check{at: c.At, view: checkLine(name, app.Name, db.Name, c)})
					}
					continue
				}
				if db.LastCheck.IsZero() {
					continue
				}
				c := report.Check{At: db.LastCheck, OK: db.CheckOK, Copy: db.CheckedCopy}
				if !db.CheckOK {
					c.Error = db.Error
				}
				checks = append(checks, check{at: c.At, view: checkLine(name, app.Name, db.Name, c)})
			}
		}
	}
	slices.SortStableFunc(checks, func(a, b check) int { return b.at.Compare(a.at) })
	for _, c := range checks {
		v.Checks = append(v.Checks, c.view)
	}
	return v
}

func (w *Watcher) serverView(name string, now time.Time) ServerView {
	srv := w.state.Servers[name]
	if srv == nil {
		return ServerView{Name: name, State: "no report yet", Problem: &Need{What: "No report yet.", Command: w.Connect(name)}}
	}
	server := ServerView{Name: name, Version: srv.Report.Version, State: "last report " + ago(now, srv.Received), Reported: human.Ago(srv.Received, now), Knocks: srv.Report.Knocks}
	if build.NewerVersion(w.latest, srv.Report.Version) {
		server.Outdated, server.Latest = true, w.latest
	}
	if srv.Silent {
		server.Silent = true
		server.Problem = &Need{What: "Stopped reporting " + ago(now, srv.Received) + ".", Command: "ssh " + name}
	} else {
		var apps []string
		for _, app := range srv.Report.Apps {
			apps = append(apps, app.Name)
		}
		for _, problem := range srv.Report.Problems {
			what, detail := sentences(name, apps, problem)
			server.Problems = append(server.Problems, Need{What: what, Detail: detail})
		}
		for _, need := range srv.Report.Needs {
			what, detail := sentences(name, apps, need.Text)
			server.Problems = append(server.Problems, Need{What: what, Detail: detail, Command: need.Command})
		}
	}
	server.OK = server.Problem == nil && len(server.Problems) == 0
	for _, app := range srv.Report.Apps {
		a := w.appView(name, app, now)
		server.OK = server.OK && a.OK
		server.Apps = append(server.Apps, a)
	}
	return server
}

func sentences(server string, apps []string, text string) (what, detail string) {
	text = strings.TrimPrefix(strings.TrimSpace(text), server+": ")
	what, detail, _ = strings.Cut(text, ". ")
	if first, _, _ := strings.Cut(what, " "); slices.Contains(apps, strings.TrimSuffix(first, ":")) {
		return period(what), period(detail)
	}
	return sentence(what), period(detail)
}

func sentence(text string) string {
	r, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return text
	}
	return period(string(unicode.ToUpper(r)) + text[size:])
}

func period(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || strings.HasSuffix(text, ".") || strings.HasSuffix(text, "?") || strings.HasSuffix(text, "!") {
		return text
	}
	return text + "."
}

func databaseName(name, app string) string {
	if name == app {
		return name
	}
	return name + " in " + app
}

func (w *Watcher) appView(server string, app report.App, now time.Time) AppView {
	a := AppView{Name: app.Name, State: "v" + strconv.Itoa(app.Release) + " running"}
	switch {
	case app.Running:
	case app.Stopped:
		a.State, a.Stopped = "v"+strconv.Itoa(app.Release)+" stopped on purpose", true
	default:
		a.State = "v" + strconv.Itoa(app.Release) + " crashed"
		a.Problem = &Need{What: app.Name + " crashed."}
	}
	a.OK = a.Problem == nil
	for _, name := range app.Domains {
		line := w.domainLine(name, app.Running)
		a.OK = a.OK && line.Problem == nil
		a.Domains = append(a.Domains, line)
	}
	for _, db := range app.Databases {
		line := databaseLine(server, app.Name, db, now)
		a.OK = a.OK && line.Problem == nil
		a.Databases = append(a.Databases, line)
	}
	return a
}

func (w *Watcher) domainLine(name string, running bool) LineView {
	d := w.state.Domains[name]
	switch {
	case !running || d == nil:
		return LineView{Name: name, State: "not visited"}
	case d.Visited.IsZero():
		return LineView{Name: name, State: "not visited yet"}
	case d.Down:
		reason := shortReason(d.Reason, name)
		return LineView{Name: name, State: "down: " + reason, Problem: &Need{What: name + " is down.", Detail: sentence(reason)}}
	}
	return LineView{Name: name, State: "up"}
}

func shortReason(reason, domain string) string {
	return strings.TrimSuffix(reason, " for "+domain)
}

func databaseLine(server, app string, db report.Database, now time.Time) LineView {
	copied, proven := "No copy yet.", "Restore not proven yet."
	if !db.LastCopy.IsZero() {
		copied = "Copied " + ago(now, db.LastCopy) + "."
	}
	if !db.CheckedCopy.IsZero() {
		proven = "Restore proven " + ago(now, db.CheckedCopy) + "."
	}
	line := LineView{Name: db.Name + " (" + db.Kind + ")", State: copied + " " + proven}
	what := databaseName(db.Name, app)
	if db.LastCopy.IsZero() {
		line.Problem = &Need{What: "No copy of " + what + " yet.", Command: build.Name + " backups set --server " + server + " --bucket <name>"}
	}
	if !db.LastCheck.IsZero() && !db.CheckOK {
		line.State = "Restore check failed " + ago(now, db.LastCheck) + ". " + copied
		line.Problem = &Need{What: "The restore check of " + what + " failed " + ago(now, db.LastCheck) + "."}
	}
	if db.Error != "" {
		line.State += " " + period(db.Error)
		line.Problem = &Need{What: "The backup of " + what + " failed.", Detail: period(db.Error)}
	}
	return line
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

func outageLine(o outage, now time.Time) OutageView {
	what := o.Server + " stopped reporting"
	if o.Domain != "" {
		what = o.Domain + " down (" + o.App + " on " + o.Server + ")"
	}
	line := OutageView{Server: o.Server, What: what, From: clock(o.Started), Reason: shortReason(o.Reason, o.Domain), Open: o.Ended.IsZero()}
	if line.Open {
		line.Lasted = spoken(now.Sub(o.Started)) + " so far"
	} else {
		line.Lasted = spoken(o.Ended.Sub(o.Started))
	}
	return line
}

func checkLine(server, app, database string, c report.Check) CheckView {
	line := CheckView{Server: server, What: databaseName(database, app) + " on " + server, At: clock(c.At), OK: c.OK}
	if c.OK {
		line.Result = "Restored."
	} else {
		line.Result = "Failed."
		if c.Error != "" {
			line.Result += " " + sentence(c.Error)
		}
	}
	return line
}

func ago(now, t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return spoken(now.Sub(t)) + " ago"
}
