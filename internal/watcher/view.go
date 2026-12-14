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

// View is everything the pages of a watcher show, ready to print: what
// needs you, every server and its apps, recent outages, the last proven
// restores. moin cloud shows the same pages. NeedsYou is every Need of
// every server as one line, the server's name first.
type View struct {
	Name     string
	NeedsYou []string
	Servers  []ServerView
	Outages  []OutageView
	Checks   []CheckView
}

// ServerView is one server with its apps. ServerView, AppView and
// LineView each have a Problem when they are red, nil when they are fine.
// A server's Problem is that it is silent or never reported; Problems are
// what it says is wrong itself.
type ServerView struct {
	Name, Version, State string
	// Reported is when the last report came, short: "4m ago". Empty
	// before the first.
	Reported string
	// Silent is true while the server does not report.
	Silent   bool
	Problem  *Need
	Problems []Need
	OK       bool
	Apps     []AppView
	// Knocks are what the server's firewall dropped, as its last report
	// said; nil while it counted none.
	Knocks *report.Knocks
	// Outdated is true when the server runs an older moin than Latest,
	// the newest release. Latest is empty when it is not.
	Outdated bool
	Latest   string
}

// AppView is one app of a server. Stopped is true while it is stopped
// on purpose: grey, not red.
type AppView struct {
	Name, State        string
	Problem            *Need
	OK, Stopped        bool
	Domains, Databases []LineView
}

// LineView is one domain or one database of an app.
type LineView struct {
	Name, State string
	Problem     *Need
}

// Need is one thing on a server that needs you, in one shape for every
// kind: what is wrong as a short sentence, the detail of it, and the
// command on your laptop that settles it. Detail and Command may be empty.
type Need struct {
	What, Detail, Command string
}

// String is the need as one line: "The disk is 93% full." or "SSH is
// open. On your laptop: moin secure --server prod".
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

// OutageView is one outage: a silent server or a domain that was down.
// Server is the server it belongs to.
type OutageView struct {
	Server, What, From, Lasted, Reason string
	Open                               bool
}

// CheckView is one restore check a daemon reported, on Server.
type CheckView struct {
	Server, What, At, Result string
	OK                       bool
}

// View is what the watcher's pages show now.
func (w *Watcher) View() View {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.view(time.Now())
}

// view is what the pages show at now. The caller holds w.mu.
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

// ServerView is one server with its apps, from its newest report.
func (w *Watcher) serverView(name string, now time.Time) ServerView {
	srv := w.state.Servers[name]
	if srv == nil {
		return ServerView{Name: name, State: "no report yet", Problem: &Need{What: "No report yet.", Command: w.Connect(name)}}
	}
	server := ServerView{Name: name, Version: srv.Report.Version, State: "last report " + ago(now, srv.Received), Reported: human.Ago(srv.Received, now), Knocks: srv.Report.Knocks}
	if build.NewerVersion(w.latest, srv.Report.Version) {
		server.Outdated, server.Latest = true, w.latest
	}
	// What a silent server said last is old: the silence says more.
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

// sentences makes what a daemon says is wrong into the shape of a Need:
// its first sentence, and the rest. The name of the server in front goes,
// the page says it already. The first letter is upper case, unless the
// sentence starts with the name of an app.
func sentences(server string, apps []string, text string) (what, detail string) {
	text = strings.TrimPrefix(strings.TrimSpace(text), server+": ")
	what, detail, _ = strings.Cut(text, ". ")
	if first, _, _ := strings.Cut(what, " "); slices.Contains(apps, strings.TrimSuffix(first, ":")) {
		return period(what), period(detail)
	}
	return sentence(what), period(detail)
}

// sentence starts text with an upper-case letter and ends it with a full
// stop.
func sentence(text string) string {
	r, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return text
	}
	return period(string(unicode.ToUpper(r)) + text[size:])
}

// period ends a sentence with a full stop, unless it is empty or ends
// already.
func period(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || strings.HasSuffix(text, ".") || strings.HasSuffix(text, "?") || strings.HasSuffix(text, "!") {
		return text
	}
	return text + "."
}

// databaseName names a database of an app once when it is called like the
// app, and as "main in shop" when not.
func databaseName(name, app string) string {
	if name == app {
		return name
	}
	return name + " in " + app
}

// AppView is one app: running or not, its domains as seen from outside,
// its databases with the last copy and the last proven restore.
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

// domainLine says whether a domain answers from outside.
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

// shortReason is why a visit of domain failed, without the domain where
// it stands next to it: "DNS has no address for shop.example.com" is
// "DNS has no address". Alerts keep the whole reason.
func shortReason(reason, domain string) string {
	return strings.TrimSuffix(reason, " for "+domain)
}

// databaseLine says when the last copy was made and which copy a restore
// last proved. A failed check or a backup error makes it red.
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

// NeedsYou lists what is red on a server, one Need each.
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

// outageLine is one outage, newest first on the page.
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

// checkLine is one restore check of a database, newest first on the page.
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

// ago is how long ago t was, or "never".
func ago(now, t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return spoken(now.Sub(t)) + " ago"
}
