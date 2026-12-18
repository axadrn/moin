package watcher

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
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
	Server  string
	App     string
	Down    bool
	Against int
	Turning time.Time
	Since   time.Time
	Reason  string
	Alerted bool
	Visited time.Time
}

type outage struct {
	Server  string
	App     string
	Domain  string
	Started time.Time
	Ended   time.Time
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

func (s *state) rename(old, name string) {
	if srv := s.Servers[old]; srv != nil {
		s.Servers[name] = srv
		delete(s.Servers, old)
	}
	for _, d := range s.Domains {
		if d.Server == old {
			d.Server = name
		}
	}
	for i := range s.Outages {
		if s.Outages[i].Server == old {
			s.Outages[i].Server = name
		}
	}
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

func (d *domain) visited(up bool, reason string, at time.Time) {
	d.Visited = at
	if !up {
		d.Reason = reason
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
	for _, name := range slices.Sorted(maps.Keys(s.Domains)) {
		if m, ok := s.domainAlert(name, now); ok {
			out = append(out, m)
		}
	}
	return out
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
			Text: "No report since " + clock(srv.Received) + ". The server, its network or " + build.Name + " on it is down." + appsOf(srv.Report) +
				"\nLook: ssh " + name + ", or the console of your provider.",
		}, true
	}
	if !quiet && srv.Silent && srv.Received.After(started) {
		srv.Silent = false
		from := s.end(name, "", now)
		return alert.Message{Event: "silent", Server: name, Title: name + " reports again", OK: true, Text: "It was silent for " + spoken(now.Sub(from)) + "."}, true
	}
	return alert.Message{}, false
}

func (s *state) domainAlert(name string, now time.Time) (alert.Message, bool) {
	d := s.Domains[name]
	srv := s.Servers[d.Server]
	if d.Down && !d.Alerted && srv != nil && !srv.Silent {
		d.Alerted = true
		s.addOutage(outage{Server: d.Server, App: d.App, Domain: name, Started: d.Since, Reason: d.Reason})
		return alert.Message{
			Event: "down", Server: d.Server, App: d.App,
			Title: name + " is down",
			Text: "No good answer from outside since " + clock(d.Since) + ": " + d.Reason + ".\n" +
				d.Server + " still reports, so look at the app: " + build.Name + " logs --app " + d.App + " --server " + d.Server,
		}, true
	}
	if !d.Down && d.Alerted {
		d.Alerted = false
		from := s.end(d.Server, name, now)
		return alert.Message{Event: "down", Server: d.Server, App: d.App, Title: name + " is up again", OK: true, Text: "It was down for " + spoken(now.Sub(from)) + "."}, true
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

func clock(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

func spoken(d time.Duration) string {
	switch {
	case d < time.Minute:
		return plural(int(d.Seconds()), "second")
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute")
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "hour")
	}
	return plural(int(d.Hours()/24), "day")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
