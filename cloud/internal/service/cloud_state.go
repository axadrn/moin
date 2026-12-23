package service

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/report"
)

const (
	silentAfter = 3
	inARow      = 3
	kept        = 100
)

type state struct {
	Servers map[string]*server
	Domains map[string]*domain
	Outages []outage
	Unsent  []unsent
}

type unsent struct {
	To      alert.Destination
	Message alert.Message
}

type server struct {
	Report   report.Report
	Received time.Time
	Silent   bool
}

type domain struct {
	Server     string
	App        string
	Down       bool
	Against    int
	Turning    time.Time
	Since      time.Time
	Code       string
	Reason     string
	StatusCode int
	Alerted    bool
	Visited    time.Time
}

type outage struct {
	Server  string
	App     string
	Domain  string
	Started time.Time
	Ended   time.Time
	Code    string
	Reason  string
}

func newState() *state {
	return &state{Servers: map[string]*server{}, Domains: map[string]*domain{}}
}

func (s *state) forget(servers []string, own []alert.Destination, now time.Time) {
	for name := range s.Servers {
		if !slices.Contains(servers, name) {
			delete(s.Servers, name)
		}
	}
	s.syncDomains(now)
	s.forgetUnsent(own)
}

func (s *state) forgetUnsent(own []alert.Destination) {
	s.Unsent = slices.DeleteFunc(s.Unsent, func(u unsent) bool {
		if slices.Contains(own, u.To) {
			return false
		}
		for _, srv := range s.Servers {
			if slices.Contains(srv.Report.Alerts, u.To) {
				return false
			}
		}
		return true
	})
}

func (s *state) destinations(server string, own []alert.Destination) []alert.Destination {
	var out []alert.Destination
	if srv := s.Servers[server]; srv != nil {
		out = append(out, srv.Report.Alerts...)
	}
	for _, d := range own {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

func (s *state) receive(name string, r report.Report, now time.Time) {
	before := s.Servers[name]
	if before == nil {
		before = &server{}
		s.Servers[name] = before
	}
	before.Report, before.Received = r, now
	s.syncDomains(now)
}

func (s *state) syncDomains(now time.Time) {
	want := map[string]*domain{}
	for _, name := range slices.Sorted(maps.Keys(s.Servers)) {
		for _, app := range s.Servers[name].Report.Apps {
			if !app.Running {
				continue
			}
			for _, d := range app.Domains {
				if _, taken := want[d]; taken && !s.owns(d, name, app.Name) {
					continue
				}
				want[d] = &domain{Server: name, App: app.Name}
			}
		}
	}
	for name, d := range s.Domains {
		if w, ok := want[name]; ok && w.Server == d.Server && w.App == d.App {
			continue
		}
		if d.Alerted {
			s.end(d.Server, name, now)
		}
		delete(s.Domains, name)
	}
	for name, d := range want {
		if s.Domains[name] == nil {
			d.Since = now
			s.Domains[name] = d
		}
	}
}

func (s *state) owns(domain, server, app string) bool {
	d := s.Domains[domain]
	return d != nil && d.Server == server && d.App == app
}

func silent(received, started, now time.Time, everySeconds int) bool {
	if received.IsZero() {
		return false
	}
	every := min(max(time.Duration(everySeconds)*time.Second, time.Minute), time.Hour)
	return now.Sub(later(received, started)) > silentAfter*every
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (d *domain) visited(code, reason string, statusCode int, at time.Time) {
	d.Visited = at
	d.StatusCode = statusCode
	up := code == "" && reason == ""
	if !up {
		d.Code, d.Reason = code, reason
	}
	if up != d.Down {
		d.Against = 0
		return
	}
	if d.Against == 0 {
		d.Turning = at
	}
	d.Against++
	if d.Against >= inARow {
		d.Down, d.Since, d.Against = !up, d.Turning, 0
	}
}

func (s *state) alerts(started, now time.Time) []alert.Message {
	var out []alert.Message
	for _, name := range slices.Sorted(maps.Keys(s.Servers)) {
		if m, ok := s.serverAlert(name, started, now); ok {
			out = append(out, m)
		}
	}
	byServer := s.domainsByServer()
	grouped := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(byServer)) {
		if m, ok := s.serverDomainsAlert(name, byServer[name], now); ok {
			out = append(out, m)
			grouped[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Domains)) {
		if grouped[s.Domains[name].Server] {
			continue
		}
		if m, ok := s.domainAlert(name, now); ok {
			out = append(out, m)
		}
	}
	return out
}

func (s *state) domainsByServer() map[string][]string {
	out := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(s.Domains)) {
		srv := s.Domains[name].Server
		out[srv] = append(out[srv], name)
	}
	return out
}

func (s *state) serverDomainsAlert(name string, domains []string, now time.Time) (alert.Message, bool) {
	srv := s.Servers[name]
	if srv == nil || srv.Silent || len(domains) < 2 {
		return alert.Message{}, false
	}
	down, alerted := 0, 0
	for _, dName := range domains {
		d := s.Domains[dName]
		if d.Down {
			down++
		}
		if d.Alerted {
			alerted++
		}
	}
	if down == len(domains) && alerted < len(domains) {
		var earliest time.Time
		reason, code := "", ""
		for _, dName := range domains {
			d := s.Domains[dName]
			if earliest.IsZero() || d.Since.Before(earliest) {
				earliest = d.Since
				reason, code = d.Reason, d.Code
			}
			if !d.Alerted {
				d.Alerted = true
				s.addOutage(outage{Server: name, App: d.App, Domain: dName, Started: d.Since, Code: d.Code, Reason: d.Reason})
			}
		}
		return alert.Message{
			Event:  "down",
			Server: name,
			Title:  fmt.Sprintf("all %d domains on %s are unreachable", len(domains), name),
			Text: fmt.Sprintf("No good answer from outside since %s: %s.\nDomains: %s.\n%s is healthy and still reporting, so the problem may be between %s cloud and %s rather than in each app.",
				human.Date(earliest), withCode(reason, code), strings.Join(domains, ", "), name, build.Name, name),
		}, true
	}
	if down == 0 && alerted >= 2 {
		var earliest time.Time
		for _, dName := range domains {
			d := s.Domains[dName]
			if d.Alerted {
				d.Alerted = false
				from := s.end(name, dName, now)
				if earliest.IsZero() || from.Before(earliest) {
					earliest = from
				}
			}
		}
		return alert.Message{
			Event:  "down",
			Server: name,
			Title:  fmt.Sprintf("all %d domains on %s are reachable again", alerted, name),
			OK:     true,
			Text:   "They were unreachable for " + human.Duration(now.Sub(earliest)) + ".",
		}, true
	}
	return alert.Message{}, false
}

func (s *state) serverAlert(name string, started, now time.Time) (alert.Message, bool) {
	srv := s.Servers[name]
	quiet := silent(srv.Received, started, now, srv.Report.EverySeconds)
	if quiet && !srv.Silent {
		srv.Silent = true
		s.addOutage(outage{Server: name, Started: srv.Received})
		return alert.Message{
			Event:  "silent",
			Server: name,
			Title:  name + " stopped reporting",
			Text: "No report since " + human.Date(srv.Received) + ". The server, its network or " + build.Name + " on it is down." + appsOf(srv.Report) +
				"\nLook: ssh " + name + ", or the console of your provider.",
		}, true
	}
	if !quiet && srv.Silent && srv.Received.After(started) {
		srv.Silent = false
		from := s.end(name, "", now)
		return alert.Message{Event: "silent", Server: name, Title: name + " reports again", OK: true, Text: "It was silent for " + human.Duration(now.Sub(from)) + "."}, true
	}
	return alert.Message{}, false
}

func (s *state) domainAlert(name string, now time.Time) (alert.Message, bool) {
	d := s.Domains[name]
	srv := s.Servers[d.Server]
	if d.Down && !d.Alerted && srv != nil && !srv.Silent {
		d.Alerted = true
		s.addOutage(outage{Server: d.Server, App: d.App, Domain: name, Started: d.Since, Code: d.Code, Reason: d.Reason})
		return alert.Message{
			Event: "down", Server: d.Server, App: d.App,
			Title: name + " is down",
			Text: "No good answer from outside since " + human.Date(d.Since) + ": " + withCode(d.Reason, d.Code) + ".\n" +
				d.Server + " still reports, so look at the app: " + build.Name + " app logs --app " + d.App + " --server " + d.Server,
		}, true
	}
	if !d.Down && d.Alerted {
		d.Alerted = false
		from := s.end(d.Server, name, now)
		return alert.Message{Event: "down", Server: d.Server, App: d.App, Title: name + " is up again", OK: true, Text: "It was down for " + human.Duration(now.Sub(from)) + "."}, true
	}
	return alert.Message{}, false
}

func (s *state) addOutage(o outage) {
	s.Outages = append(s.Outages, o)
	for len(s.Outages) > kept {
		i := slices.IndexFunc(s.Outages, func(o outage) bool { return !o.Ended.IsZero() })
		if i < 0 {
			return
		}
		s.Outages = slices.Delete(s.Outages, i, i+1)
	}
}

func (s *state) end(server, domain string, now time.Time) time.Time {
	for i := len(s.Outages) - 1; i >= 0; i-- {
		o := &s.Outages[i]
		if o.Server == server && o.Domain == domain && o.Ended.IsZero() {
			o.Ended = now
			return o.Started
		}
	}
	return now
}

func appsOf(r report.Report) string {
	const shown = 10
	if len(r.Apps) == 0 {
		return ""
	}
	var names []string
	for _, app := range r.Apps[:min(len(r.Apps), shown)] {
		names = append(names, app.Name)
	}
	more := ""
	if len(r.Apps) > shown {
		more = fmt.Sprintf(" and %d more", len(r.Apps)-shown)
	}
	return "\nApps on it: " + strings.Join(names, ", ") + more + "."
}

func withCode(reason, code string) string {
	if code == "" {
		return reason
	}
	return reason + " (" + code + ")"
}

func loadState(db *sql.DB, workspace string) (*state, error) {
	s := newState()
	rows, err := db.Query(`SELECT server, report, received, silent FROM reports WHERE workspace_id = ?`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, raw string
		var received int64
		var silent int
		if err := rows.Scan(&name, &raw, &received, &silent); err != nil {
			return nil, err
		}
		var r report.Report
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		s.Servers[name] = &server{Report: trimOld(r), Received: fromUnix(received), Silent: silent != 0}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	drows, err := db.Query(`SELECT domain, server, app, down, against, turning, since, code, reason, status_code, alerted, visited FROM domains WHERE workspace_id = ?`, workspace)
	if err != nil {
		return nil, err
	}
	defer drows.Close()
	for drows.Next() {
		var name string
		var d domain
		var down, alerted int
		var turning, since, visited int64
		if err := drows.Scan(&name, &d.Server, &d.App, &down, &d.Against, &turning, &since, &d.Code, &d.Reason, &d.StatusCode, &alerted, &visited); err != nil {
			return nil, err
		}
		d.Down = down != 0
		d.Turning = fromUnix(turning)
		d.Since = fromUnix(since)
		d.Alerted = alerted != 0
		d.Visited = fromUnix(visited)
		s.Domains[name] = &d
	}
	if err := drows.Err(); err != nil {
		return nil, err
	}

	orows, err := db.Query(`SELECT server, app, domain, started, ended, code, reason FROM outages WHERE workspace_id = ? ORDER BY id`, workspace)
	if err != nil {
		return nil, err
	}
	defer orows.Close()
	for orows.Next() {
		var o outage
		var started, ended int64
		if err := orows.Scan(&o.Server, &o.App, &o.Domain, &started, &ended, &o.Code, &o.Reason); err != nil {
			return nil, err
		}
		o.Started = fromUnix(started)
		o.Ended = fromUnix(ended)
		s.Outages = append(s.Outages, o)
	}
	if err := orows.Err(); err != nil {
		return nil, err
	}
	return s, nil
}

func saveState(db *sql.DB, workspace string, s *state) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, query := range []string{
		`DELETE FROM reports WHERE workspace_id = ?`,
		`DELETE FROM domains WHERE workspace_id = ?`,
		`DELETE FROM outages WHERE workspace_id = ?`,
	} {
		if _, err := tx.Exec(query, workspace); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Servers)) {
		srv := s.Servers[name]
		r := srv.Report
		r.Alerts = nil
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO reports (workspace_id, server, report, received, silent) VALUES (?, ?, ?, ?, ?)`,
			workspace, name, string(raw), toUnix(srv.Received), toInt(srv.Silent)); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Domains)) {
		d := s.Domains[name]
		if _, err := tx.Exec(`INSERT INTO domains (workspace_id, domain, server, app, down, against, turning, since, code, reason, status_code, alerted, visited) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			workspace, name, d.Server, d.App, toInt(d.Down), d.Against, toUnix(d.Turning), toUnix(d.Since), d.Code, d.Reason, d.StatusCode, toInt(d.Alerted), toUnix(d.Visited)); err != nil {
			return err
		}
	}
	for _, o := range s.Outages {
		if _, err := tx.Exec(`INSERT INTO outages (workspace_id, server, app, domain, started, ended, code, reason) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			workspace, o.Server, o.App, o.Domain, toUnix(o.Started), toUnix(o.Ended), o.Code, o.Reason); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func toUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(s int64) time.Time {
	if s == 0 {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC()
}

func toInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
