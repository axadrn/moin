package service

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/report"
)

func (w *WorkspaceCloud) View() model.CloudView {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.view(time.Now())
}

func (w *WorkspaceCloud) view(now time.Time) model.CloudView {
	v := model.CloudView{Name: build.Name}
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
		view model.CheckView
	}
	var checks []check
	for _, name := range w.servers {
		srv := w.state.Servers[name]
		if srv == nil {
			continue
		}
		for _, app := range srv.Report.Apps {
			for _, db := range app.Databases {
				for _, c := range db.Checks {
					if c.At.IsZero() {
						continue
					}
					checks = append(checks, check{at: c.At, view: checkLine(name, app.Name, db.Name, c)})
				}
			}
		}
	}
	slices.SortStableFunc(checks, func(a, b check) int { return b.at.Compare(a.at) })
	for _, c := range checks {
		v.Checks = append(v.Checks, c.view)
	}
	return v
}

func (w *WorkspaceCloud) serverView(name string, now time.Time) model.ServerView {
	srv := w.state.Servers[name]
	if srv == nil {
		return model.ServerView{Name: name, State: "no report yet", Problem: &model.Need{What: "No report yet.", Command: connectLine(name)}}
	}
	server := model.ServerView{Name: name, Version: srv.Report.Version, State: "last report " + ago(now, srv.Received), Reported: human.Ago(srv.Received, now)}
	if build.NewerVersion(w.latest, srv.Report.Version) {
		server.Outdated, server.Latest = true, w.latest
	}
	if srv.Silent {
		server.Silent = true
		server.Problem = &model.Need{What: "Stopped reporting " + ago(now, srv.Received) + ".", Command: "ssh " + name}
	} else {
		var apps []string
		for _, app := range srv.Report.Apps {
			apps = append(apps, app.Name)
		}
		for _, problem := range srv.Report.Problems {
			what, detail := sentences(name, apps, problem)
			server.Problems = append(server.Problems, model.Need{What: what, Detail: detail})
		}
		for _, need := range srv.Report.Needs {
			what, detail := sentences(name, apps, need.Text)
			server.Problems = append(server.Problems, model.Need{What: what, Detail: detail, Command: need.Command})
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
		return human.Period(what), human.Period(detail)
	}
	return human.Sentence(what), human.Period(detail)
}

func databaseName(name, app string) string {
	if name == app {
		return name
	}
	return name + " in " + app
}

<<<<<<< HEAD:cloud/internal/service/cloud_view.go
func (w *WorkspaceCloud) appView(server string, app report.App, now time.Time) model.AppView {
	a := model.AppView{Name: app.Name, State: "v" + strconv.Itoa(app.Release) + " running"}
=======
func (w *Watcher) appView(server string, app report.App, now time.Time) model.AppView {
	a := model.AppView{Name: app.Name, State: "v" + strconv.Itoa(app.Deploy) + " running"}
>>>>>>> origin/main:cloud/internal/service/watcher_view.go
	switch {
	case app.Running:
	case app.Stopped:
		a.State, a.Stopped = "v"+strconv.Itoa(app.Deploy)+" stopped on purpose", true
	default:
		a.State = "v" + strconv.Itoa(app.Deploy) + " crashed"
		a.Problem = &model.Need{What: app.Name + " crashed."}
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

func (w *WorkspaceCloud) domainLine(name string, running bool) model.LineView {
	d := w.state.Domains[name]
	switch {
	case !running || d == nil:
		return model.LineView{Name: name, State: "not visited"}
	case d.Visited.IsZero():
		return model.LineView{Name: name, State: "not visited yet"}
	case d.Down:
		reason := withCode(shortReason(d.Reason, name), d.Code)
		return model.LineView{Name: name, State: "down: " + reason, Problem: &model.Need{What: name + " is down.", Detail: human.Sentence(reason)}}
	}
	return model.LineView{Name: name, State: "up"}
}

func shortReason(reason, domain string) string {
	return strings.TrimSuffix(reason, " for "+domain)
}

func databaseLine(server, app string, db report.Database, now time.Time) model.LineView {
	copied, proven := "No copy yet.", "Restore not proven yet."
	if !db.LastCopy.IsZero() {
		copied = "Copied " + ago(now, db.LastCopy) + "."
	}
	if !db.CheckedCopy.IsZero() {
		proven = "Restore proven " + ago(now, db.CheckedCopy) + "."
	}
	line := model.LineView{Name: db.Name + " (" + db.Kind + ")", State: copied + " " + proven}
	what := databaseName(db.Name, app)
	if db.LastCopy.IsZero() {
		line.Problem = &model.Need{What: "No copy of " + what + " yet.", Command: build.Name + " backup set --server " + server + " --bucket <name>"}
	}
	if !db.LastCheck.IsZero() && !db.CheckOK {
		line.State = "Restore check failed " + ago(now, db.LastCheck) + ". " + copied
		line.Problem = &model.Need{What: "The restore check of " + what + " failed " + ago(now, db.LastCheck) + "."}
	}
	if db.Error != "" {
		line.State += " " + human.Period(db.Error)
		line.Problem = &model.Need{What: "The backup of " + what + " failed.", Detail: human.Period(db.Error)}
	}
	return line
}

func outageLine(o outage, now time.Time) model.OutageView {
	what := o.Server + " stopped reporting"
	if o.Domain != "" {
		what = o.Domain + " down (" + o.App + " on " + o.Server + ")"
	}
	line := model.OutageView{Server: o.Server, What: what, From: human.Date(o.Started), Reason: withCode(shortReason(o.Reason, o.Domain), o.Code), Open: o.Ended.IsZero()}
	if line.Open {
		line.Lasted = spoken(now.Sub(o.Started)) + " so far"
	} else {
		line.Lasted = spoken(o.Ended.Sub(o.Started))
	}
	return line
}

func checkLine(server, app, database string, c report.Check) model.CheckView {
	line := model.CheckView{Server: server, What: databaseName(database, app) + " on " + server, At: human.Date(c.At), OK: c.OK}
	if c.OK {
		line.Result = "Restored."
	} else {
		line.Result = "Failed."
		if c.Error != "" {
			line.Result += " " + human.Sentence(c.Error)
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
