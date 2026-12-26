package service

import (
	"math"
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
	var v model.CloudView
	for _, name := range w.servers {
		server := w.serverView(name, now)
		v.Servers = append(v.Servers, server)
		for _, need := range server.NeedsYou() {
			v.NeedsYou = append(v.NeedsYou, name+": "+need.String())
		}
	}
	for _, o := range slices.Backward(w.state.Outages) {
		v.Outages = append(v.Outages, outageLine(o))
		if len(v.Outages) >= kept {
			break
		}
	}
	return v
}

func (w *WorkspaceCloud) serverView(name string, now time.Time) model.ServerView {
	srv := w.state.Servers[name]
	if srv == nil {
		return model.ServerView{Name: name, State: "no report yet", Problem: &model.Need{What: "No report yet.", Command: build.Name + " cloud connect --server " + name}}
	}
	server := model.ServerView{Name: name, Version: srv.Report.Version, State: "last report " + human.Ago(srv.Received, now), Reported: human.Ago(srv.Received, now)}
	if srv.Silent {
		server.Silent = true
		server.Problem = &model.Need{What: "Stopped reporting " + human.Ago(srv.Received, now) + ".", Command: "ssh " + name}
	} else {
		server.Problems = serverProblems(name, srv.Report)
	}
	server.OK = server.Problem == nil && len(server.Problems) == 0
	for _, app := range srv.Report.Apps {
		a := w.appView(name, app, now)
		server.OK = server.OK && a.OK
		server.Apps = append(server.Apps, a)
	}
	return server
}

func serverProblems(name string, r report.Report) []model.Need {
	apps := make([]string, len(r.Apps))
	for i, app := range r.Apps {
		apps[i] = app.Name
	}
	var problems []model.Need
	for _, problem := range r.Problems {
		what, detail := sentences(name, apps, problem)
		problems = append(problems, model.Need{What: what, Detail: detail})
	}
	for _, need := range r.Needs {
		what, detail := sentences(name, apps, need.Text)
		problems = append(problems, model.Need{What: what, Detail: detail, Command: need.Command})
	}
	return problems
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

func (w *WorkspaceCloud) appView(server string, app report.App, now time.Time) model.AppView {
	a := model.AppView{Name: app.Name, State: "v" + strconv.Itoa(app.Deploy) + " running", Origin: app.Origin}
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
		line := w.domainLine(server, name, app.Stopped, now)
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

func (w *WorkspaceCloud) domainLine(server, name string, stopped bool, now time.Time) model.LineView {
	d := w.state.Domains[name]
	switch {
	case stopped || d == nil:
		return model.LineView{Name: name, State: "not visited"}
	case d.Visited.IsZero():
		return model.LineView{Name: name, State: "not visited yet"}
	}
	u := computeUptime(w.state.Outages, server, name, now)
	line := model.LineView{
		Name:       name,
		State:      "up",
		CheckedAt:  d.Visited.UTC(),
		Checked:    human.Ago(d.Visited, now),
		StatusCode: d.StatusCode,
		Uptime:     &u,
	}
	if d.Down {
		reason := withCode(strings.TrimSuffix(d.Reason, " for "+name), d.Code)
		line.State = "down: " + reason
		line.Problem = &model.Need{What: name + " is down.", Detail: human.Sentence(reason)}
	}
	return line
}

type timeSpan struct {
	start time.Time
	end   time.Time
}

func serverOut(o outage, server string) bool {
	return server != "" && o.Server == server && o.Domain == ""
}

func domainOut(o outage, domain string) bool {
	return domain != "" && o.Domain == domain
}

func computeUptime(outages []outage, server, domain string, now time.Time) model.Uptime {
	var spans []timeSpan
	for _, o := range outages {
		if o.Started.IsZero() || (!serverOut(o, server) && !domainOut(o, domain)) {
			continue
		}
		end := o.Ended
		if end.IsZero() || end.After(now) {
			end = now
		}
		if end.After(o.Started) {
			spans = append(spans, timeSpan{start: o.Started, end: end})
		}
	}
	return model.Uptime{
		H24: windowUptime(spans, now, 24*time.Hour),
		D7:  windowUptime(spans, now, 7*24*time.Hour),
		D30: windowUptime(spans, now, 30*24*time.Hour),
		D90: windowUptime(spans, now, 90*24*time.Hour),
	}
}

func windowUptime(spans []timeSpan, now time.Time, window time.Duration) float64 {
	clipped := clipSpans(spans, now.Add(-window), now)
	if len(clipped) == 0 {
		return 100
	}
	down := mergedDuration(clipped)
	if down >= window {
		return 0
	}
	pct := math.Round(float64(window-down)/float64(window)*10000) / 100
	if down > 0 && pct >= 100 {
		return 99.99
	}
	return pct
}

func clipSpans(spans []timeSpan, start, end time.Time) []timeSpan {
	var clipped []timeSpan
	for _, sp := range spans {
		if !sp.end.After(start) || !sp.start.Before(end) {
			continue
		}
		s, e := sp.start, sp.end
		if s.Before(start) {
			s = start
		}
		if e.After(end) {
			e = end
		}
		if e.After(s) {
			clipped = append(clipped, timeSpan{start: s, end: e})
		}
	}
	return clipped
}

func mergedDuration(spans []timeSpan) time.Duration {
	slices.SortFunc(spans, func(a, b timeSpan) int {
		if cmp := a.start.Compare(b.start); cmp != 0 {
			return cmp
		}
		return a.end.Compare(b.end)
	})
	var total time.Duration
	cur := spans[0]
	for _, next := range spans[1:] {
		if next.start.After(cur.end) {
			total += cur.end.Sub(cur.start)
			cur = next
			continue
		}
		if next.end.After(cur.end) {
			cur.end = next.end
		}
	}
	return total + cur.end.Sub(cur.start)
}

func databaseLine(server, app string, db report.Database, now time.Time) model.LineView {
	backedUp, proven := "No backup yet.", "Restore not proven yet."
	if !db.LastBackup.IsZero() {
		backedUp = "Backed up " + human.Ago(db.LastBackup, now) + "."
	}
	if !db.CheckedBackup.IsZero() {
		proven = "Restore proven " + human.Ago(db.CheckedBackup, now) + "."
	}
	line := model.LineView{Name: db.Name + " (" + db.Kind + ")", State: backedUp + " " + proven}
	what := databaseName(db.Name, app)
	if db.LastBackup.IsZero() {
		line.Problem = &model.Need{What: "No backup of " + what + " yet.", Command: build.Name + " backup set --server " + server + " --bucket <name>"}
	}
	if !db.LastCheck.IsZero() && !db.CheckOK {
		line.State = "Restore check failed " + human.Ago(db.LastCheck, now) + ". " + backedUp
		line.Problem = &model.Need{What: "The restore check of " + what + " failed " + human.Ago(db.LastCheck, now) + "."}
	}
	if db.Error != "" {
		line.State += " " + human.Period(db.Error)
		line.Problem = &model.Need{What: "The backup of " + what + " failed.", Detail: human.Period(db.Error)}
	}
	return line
}

func outageLine(o outage) model.OutageView {
	return model.OutageView{
		Server:  o.Server,
		Domain:  o.Domain,
		Reason:  withCode(strings.TrimSuffix(o.Reason, " for "+o.Domain), o.Code),
		Started: o.Started,
		Ended:   o.Ended,
		Open:    o.Ended.IsZero(),
	}
}
