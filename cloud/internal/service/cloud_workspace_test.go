package service

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/report"
)

var t0 = time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)

func testReport(apps ...report.App) report.Report {
	return report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60, Apps: apps}
}

var shop = report.App{Name: "shop", Deploy: 3, Running: true, Domains: []string{"shop.example.com"}}

func TestReportDomains(t *testing.T) {
	for _, d := range []string{"localhost:1", "127.0.0.1", "example.com/x", "ada@example.com", "[::1]", "localhost", "EXAMPLE.com", "-a.example.com"} {
		r := testReport(report.App{Name: "shop", Running: true, Domains: []string{d}})
		if err := checkReport(&r); err == nil {
			t.Errorf("checkReport took %q", d)
		}
	}
	r := testReport(report.App{Name: "shop", Running: true, Domains: []string{"shop.example.com", "shop.203-0-113-7.sslip.io"}})
	if err := checkReport(&r); err != nil {
		t.Error(err)
	}
	for _, address := range []string{"127.0.0.1:443", "10.0.0.5:443", "192.168.1.1:80", "100.100.1.1:443", "169.254.169.254:80", "0.0.0.0:80", "0.1.2.3:443", "[::1]:443", "[fe80::1]:443"} {
		if err := RefusePrivate("tcp", address, nil); err == nil {
			t.Errorf("RefusePrivate let %s through", address)
		}
	}
	if err := RefusePrivate("tcp", "203.0.113.7:443", nil); err != nil {
		t.Errorf("RefusePrivate stopped a public address: %v", err)
	}
}

func TestReportLimits(t *testing.T) {
	many := testReport(make([]report.App, maxApps+1)...)
	if err := checkReport(&many); err == nil {
		t.Error("took too many apps")
	}
	for _, name := range []string{"", "a b", "../x", "Shop", "shop-", "a.b", "a_b"} {
		r := testReport(report.App{Name: name})
		if err := checkReport(&r); err == nil {
			t.Errorf("took app name %q", name)
		}
	}
	r := testReport(report.App{Name: "shop", Databases: []report.Database{{
		Name:   "data/app.db",
		Error:  strings.Repeat("ü", 300),
		Checks: []report.Check{{At: t0, OK: false, Error: strings.Repeat("ü", 300)}},
	}}})
	if err := checkReport(&r); err != nil {
		t.Fatal(err)
	}
	if got := r.Apps[0].Databases[0].Error; len(got) > maxError+len("…") || !utf8.ValidString(got) {
		t.Errorf("error not cut: %d bytes", len(got))
	}
	if got := r.Apps[0].Databases[0].Checks[0].Error; len(got) > maxError+len("…") || !utf8.ValidString(got) {
		t.Errorf("check error not cut: %d bytes", len(got))
	}
	r = testReport()
	r.Problems = make([]string, maxProblems+1)
	if err := checkReport(&r); err == nil {
		t.Error("took too many problems")
	}
	r.Problems = []string{strings.Repeat("ü", 300)}
	if err := checkReport(&r); err != nil || len(r.Problems[0]) > maxError+len("…") {
		t.Errorf("problem not cut: %v, %d bytes", err, len(r.Problems[0]))
	}
}

func TestReceive(t *testing.T) {
	w, err := NewWorkspaceCloud([]string{"prod"}, nil, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Receive("prod", report.Report{Server: "web-1"}); err == nil {
		t.Error("took a report that names another server")
	}
	if err := w.Receive("web-1", report.Report{Server: "web-1"}); err == nil {
		t.Error("took a report of a server it does not watch")
	}
	if err := w.Receive("prod", testReport(report.App{Name: "a b"})); err == nil {
		t.Error("took an odd app name")
	}
	if err := w.Receive("prod", testReport(shop)); err != nil {
		t.Fatal(err)
	}
	view := w.View()
	if len(view.Servers) != 1 || view.Servers[0].Name != "prod" || len(view.Servers[0].Apps) != 1 || view.Servers[0].Apps[0].Name != "shop" {
		t.Errorf("view = %+v", view)
	}
}

func TestSaveAndNew(t *testing.T) {
	db := testDB(t)
	w, err := newAt([]string{"prod"}, nil, db, "w1", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Save(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM reports`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("saved nothing new: %d rows, %v", count, err)
	}

	chat := report.Alert{Kind: "telegram", Token: "123:secret-bot-token", ChatID: "42"}
	r := testReport(shop)
	r.Alerts = []report.Alert{chat}
	w.state.receive("prod", r, t0)
	d := w.state.Domains["shop.example.com"]
	for i := range 3 {
		d.visited("status", "HTTP 502", http.StatusBadGateway, t0.Add(time.Duration(i+1)*time.Minute))
	}
	w.state.alerts(t0, t0.Add(3*time.Minute))
	w.state.Unsent = []unsent{{To: chat, Message: alert.Message{Title: "shop.example.com is down"}}}
	w.dirty = true
	if err := w.Save(); err != nil {
		t.Fatal(err)
	}
	if len(w.state.Servers["prod"].Report.Alerts) != 1 {
		t.Fatalf("memory lost alert channels: %+v", w.state.Servers["prod"].Report.Alerts)
	}
	var raw string
	if err := db.QueryRow(`SELECT report FROM reports WHERE workspace_id = 'w1' AND server = 'prod'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{`"alerts"`, "secret-bot-token", "telegram"} {
		if strings.Contains(raw, secret) {
			t.Errorf("reports.report contains %s: %s", secret, raw)
		}
	}

	again, err := newAt([]string{"prod"}, nil, db, "w1", t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	srv := again.state.Servers["prod"]
	if srv == nil || !srv.Received.Equal(t0) || len(srv.Report.Apps) != 1 || len(srv.Report.Alerts) != 0 {
		t.Fatalf("loaded server = %+v", srv)
	}
	loadedDomain := again.state.Domains["shop.example.com"]
	if loadedDomain == nil || !loadedDomain.Down || !loadedDomain.Alerted || loadedDomain.Code != "status" || loadedDomain.Reason != "HTTP 502" || loadedDomain.StatusCode != http.StatusBadGateway || !loadedDomain.Since.Equal(t0.Add(time.Minute)) || !loadedDomain.Visited.Equal(t0.Add(3*time.Minute)) {
		t.Fatalf("loaded domain = %+v", loadedDomain)
	}
	if len(again.state.Outages) != 1 || again.state.Outages[0].Domain != "shop.example.com" || again.state.Outages[0].Code != "status" || !again.state.Outages[0].Started.Equal(t0.Add(time.Minute)) || !again.state.Outages[0].Ended.IsZero() {
		t.Fatalf("loaded outages = %+v", again.state.Outages)
	}
	if len(again.state.Unsent) != 0 {
		t.Fatalf("unsent was loaded: %+v", again.state.Unsent)
	}
	other, err := NewWorkspaceCloud([]string{"prod"}, nil, db, "w2")
	if err != nil || len(other.state.Servers) != 0 || len(other.state.Domains) != 0 || len(other.state.Outages) != 0 {
		t.Fatalf("other workspace = %+v, %v", other.state, err)
	}
}

func TestReportedGoesPublicOnly(t *testing.T) {
	calls := 0
	inside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer inside.Close()
	hook := alert.Destination{Kind: "webhook", URL: inside.URL + "/hook"}
	down := unsent{To: hook, Message: alert.Message{Server: "prod", Title: "prod stopped reporting"}}

	reported, err := NewWorkspaceCloud([]string{"prod"}, nil, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	reported.state.Unsent = []unsent{down}
	reported.Tick(t.Context())
	if calls != 0 || len(reported.state.Unsent) != 1 {
		t.Errorf("a reported destination inside: %d calls, %d unsent", calls, len(reported.state.Unsent))
	}

	own, err := NewWorkspaceCloud([]string{"prod"}, []alert.Destination{hook}, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	own.state.Unsent = []unsent{down}
	own.Tick(t.Context())
	if calls != 1 || len(own.state.Unsent) != 0 {
		t.Errorf("the workspace's own destination: %d calls, %d unsent", calls, len(own.state.Unsent))
	}

	outside := alert.Destination{Kind: "slack", URL: "https://hooks.example.com/services/x"}
	named := testReport()
	email := alert.Destination{Kind: "email", To: "ada@example.com", SMTP: "smtp.example.com:587", User: "alerts@example.com", Password: "x"}
	emailInside := email
	emailInside.SMTP = "10.0.0.5:587"
	named.Alerts = []report.Alert{hook, {Kind: "webhook", URL: "https://10.0.0.5/hook"}, {Kind: "discord", URL: "https://[::1]:8443/hook"}, {Kind: "webhook", URL: "http://100.101.102.103/hook"}, emailInside, outside, email}
	if err := reported.Receive("prod", named); err != nil {
		t.Fatal(err)
	}
	if got := reported.state.Servers["prod"].Report.Alerts; !slices.Equal(got, []report.Alert{outside, email}) {
		t.Errorf("kept the alerts %+v", got)
	}
}

func TestReportedEmailGoesPublicOnly(t *testing.T) {
	inside, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer inside.Close()
	firstPeer := make(chan string, 1)
	go func() {
		if connection, err := inside.Accept(); err == nil {
			firstPeer <- connection.RemoteAddr().String()
			connection.Close()
		}
	}()
	email := alert.Destination{Kind: "email", To: "ada@example.com", SMTP: inside.Addr().String(), User: "alerts@example.com", Password: "x"}
	if err := SendPublic(t.Context(), email, alert.Message{Title: "prod stopped reporting"}); err == nil {
		t.Error("the email went out through an SMTP server inside")
	}
	probe, err := net.Dial("tcp", inside.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer probe.Close()
	ours := probe.LocalAddr().String()
	select {
	case got := <-firstPeer:
		if got != ours {
			t.Errorf("it connected to an SMTP server inside (first peer %s, probe %s)", got, ours)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for probe connection")
	}
}

func TestVisitSkipsFailuresWhenOffline(t *testing.T) {
	up := tlsServer(t, func(http.ResponseWriter, *http.Request) {})
	refused := closedPort(t)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	v := testVisitor(roots)
	checks := 0
	v.online = func(context.Context) bool {
		checks++
		return false
	}

	w, err := newAt([]string{"prod", "other"}, nil, testDB(t), "", t0)
	if err != nil {
		t.Fatal(err)
	}
	w.state.Servers["prod"] = &server{Report: testReport(), Received: t0}
	w.state.Servers["other"] = &server{Report: report.Report{Server: "other", Version: "v1.0.0", EverySeconds: 60}, Received: t0}
	w.state.Domains[refused] = &domain{Server: "prod", App: "shop"}
	w.state.Domains[host(up)] = &domain{Server: "other", App: "docs", Down: true, Against: 2}

	for range inARow {
		w.Visit(t.Context(), v)
	}
	if checks != inARow {
		t.Errorf("Online checked %d times, want %d", checks, inARow)
	}
	if d := w.state.Domains[refused]; d.Against != 0 || d.Down {
		t.Errorf("offline visit changed failed domain: %+v", d)
	}
	if d := w.state.Domains[host(up)]; d.Down || d.Against != 0 {
		t.Errorf("offline visit did not apply successful domain check: %+v", d)
	}
	if got := w.state.alerts(t0, t0.Add(time.Minute)); len(got) != 0 {
		t.Errorf("offline visits produced alerts: %+v", got)
	}
}

func TestServerDomainsGroupedAlerts(t *testing.T) {
	w, err := newAt([]string{"prod"}, nil, testDB(t), "", t0)
	if err != nil {
		t.Fatal(err)
	}
	apps := []report.App{
		{Name: "app1", Deploy: 1, Running: true, Domains: []string{"app1.example.com"}},
		{Name: "app2", Deploy: 1, Running: true, Domains: []string{"app2.example.com"}},
		{Name: "app3", Deploy: 1, Running: true, Domains: []string{"app3.example.com"}},
		{Name: "app4", Deploy: 1, Running: true, Domains: []string{"app4.example.com"}},
	}
	w.state.receive("prod", testReport(apps...), t0)

	for i := range inARow {
		at := t0.Add(time.Duration(i+1) * time.Minute)
		for _, app := range apps {
			w.state.Domains[app.Domains[0]].visited("connect", "connection refused", 0, at)
		}
	}
	got := w.state.alerts(t0, t0.Add(3*time.Minute))
	if len(got) != 1 {
		t.Fatalf("got %d alerts for 4 down domains, want 1: %+v", len(got), got)
	}
	m := got[0]
	if m.Event != "down" || m.Server != "prod" || m.OK || m.Title != "all 4 domains on prod are unreachable" {
		t.Errorf("unexpected grouped alert: %+v", m)
	}
	for _, want := range []string{"app1.example.com", "app2.example.com", "app3.example.com", "app4.example.com", "prod is healthy and still reporting", "moin cloud and prod"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("grouped alert text missing %q: %s", want, m.Text)
		}
	}
	if strings.Contains(m.Text, "look at the app") {
		t.Errorf("grouped alert wrongly blames the app: %s", m.Text)
	}
	if len(w.state.Outages) != 4 {
		t.Errorf("outages = %d, want 4", len(w.state.Outages))
	}

	for i := range inARow {
		at := t0.Add(time.Duration(i+10) * time.Minute)
		for _, app := range apps {
			w.state.Domains[app.Domains[0]].visited("", "", http.StatusOK, at)
		}
	}
	w.state.Servers["prod"].Received = t0.Add(13 * time.Minute)
	got = w.state.alerts(t0, t0.Add(13*time.Minute))
	if len(got) != 1 {
		t.Fatalf("got %d recovery alerts for 4 domains, want 1: %+v", len(got), got)
	}
	if !got[0].OK || got[0].Server != "prod" || got[0].Title != "all 4 domains on prod are reachable again" {
		t.Errorf("unexpected grouped recovery alert: %+v", got[0])
	}
	for _, o := range w.state.Outages {
		if o.Ended.IsZero() {
			t.Errorf("outage not ended: %+v", o)
		}
	}

	for i := range inARow {
		at := t0.Add(time.Duration(i+20) * time.Minute)
		w.state.Domains["app1.example.com"].visited("status", "HTTP 502", http.StatusBadGateway, at)
	}
	w.state.Servers["prod"].Received = t0.Add(23 * time.Minute)
	got = w.state.alerts(t0, t0.Add(23*time.Minute))
	if len(got) != 1 || got[0].App != "app1" || got[0].Title != "app1.example.com is down" || !strings.Contains(got[0].Text, "look at the app") {
		t.Errorf("single down alert = %+v", got)
	}
	for i := range inARow {
		at := t0.Add(time.Duration(i+30) * time.Minute)
		w.state.Domains["app1.example.com"].visited("", "", http.StatusOK, at)
	}
	w.state.Servers["prod"].Received = t0.Add(33 * time.Minute)
	got = w.state.alerts(t0, t0.Add(33*time.Minute))
	if len(got) != 1 || !got[0].OK || got[0].App != "app1" || got[0].Title != "app1.example.com is up again" {
		t.Errorf("single recovery alert = %+v", got)
	}
}

func TestCrashedAppStaysMonitoredAndVisible(t *testing.T) {
	w, err := newAt([]string{"prod"}, nil, testDB(t), "w1", t0)
	if err != nil {
		t.Fatal(err)
	}
	w.state.receive("prod", testReport(shop), t0)
	w.state.Domains["shop.example.com"].visited("", "", http.StatusOK, t0.Add(time.Minute))

	crashed := report.App{Name: "shop", Deploy: 3, Running: false, Stopped: false, Domains: []string{"shop.example.com"}}
	w.state.receive("prod", testReport(crashed), t0.Add(2*time.Minute))

	if d := w.state.Domains["shop.example.com"]; d == nil {
		t.Fatal("crashed app domain was dropped from monitoring")
	}
	for i := range inARow {
		at := t0.Add(time.Duration(3+i) * time.Minute)
		w.state.receive("prod", testReport(crashed), at)
		w.state.Domains["shop.example.com"].visited("status", "HTTP 502", http.StatusBadGateway, at)
	}
	got := w.state.alerts(t0, t0.Add(5*time.Minute))
	if len(got) != 1 || got[0].Title != "shop.example.com is down" {
		t.Fatalf("crashed app alerts = %+v, want down alert", got)
	}

	view := w.view(t0.Add(5 * time.Minute))
	dom := view.Servers[0].Apps[0].Domains[0]
	if dom.State == "not visited" || dom.Problem == nil || dom.Uptime == nil {
		t.Fatalf("crashed app domain hidden in view: %+v", dom)
	}
	pub := w.PublicStatus(model.StatusPage{Slug: "acme", Title: "Acme", Domains: []string{"shop.example.com"}, Enabled: true}, t0.Add(5*time.Minute))
	if !pub.AnyDown || pub.Domains[0].Unknown || pub.Domains[0].OK || pub.Domains[0].State != "down" {
		t.Fatalf("crashed app domain hidden on status page: %+v", pub)
	}

	stopped := report.App{Name: "shop", Deploy: 3, Running: false, Stopped: true, Domains: []string{"shop.example.com"}}
	w.state.receive("prod", testReport(stopped), t0.Add(10*time.Minute))
	if d := w.state.Domains["shop.example.com"]; d != nil {
		t.Fatalf("intentionally stopped app domain stayed monitored: %+v", d)
	}
	if w.state.Outages[0].Ended.IsZero() {
		t.Fatalf("intentionally stopped app did not close open outage: %+v", w.state.Outages[0])
	}
	view = w.view(t0.Add(10 * time.Minute))
	if gotState := view.Servers[0].Apps[0].Domains[0].State; gotState != "not visited" {
		t.Fatalf("stopped app domain state = %q, want not visited", gotState)
	}
}

func TestSendAllBoundedByPassTimeout(t *testing.T) {
	if sendPassTimeout != 10*time.Second {
		t.Fatalf("sendPassTimeout = %v, want 10s", sendPassTimeout)
	}
	dest := alert.Destination{Kind: mailKind}
	w, err := newAt([]string{"prod"}, []alert.Destination{dest}, testDB(t), "w1", t0)
	if err != nil {
		t.Fatal(err)
	}
	w.sendTimeout = 50 * time.Millisecond
	w.Send = func(ctx context.Context, _ alert.Destination, _ alert.Message) error {
		<-ctx.Done()
		return ctx.Err()
	}
	w.state.Unsent = []unsent{
		{To: dest, Message: alert.Message{Title: "first"}},
		{To: dest, Message: alert.Message{Title: "second"}},
	}

	start := time.Now()
	w.Tick(t.Context())
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Tick took %v, want bounded by sendTimeout", elapsed)
	}
	if len(w.state.Unsent) != 2 {
		t.Fatalf("unsent alerts after timeout = %d, want 2 kept queued", len(w.state.Unsent))
	}
}

func TestForgetSilentServerClosesOpenOutages(t *testing.T) {
	w, err := newAt([]string{"prod"}, nil, testDB(t), "w1", t0)
	if err != nil {
		t.Fatal(err)
	}
	w.state.receive("prod", testReport(shop), t0)
	silentAt := t0.Add(10 * time.Minute)
	got := w.state.alerts(t0, silentAt)
	if len(got) != 1 || !w.state.Servers["prod"].Silent {
		t.Fatalf("expected silent alert, got %+v", got)
	}
	w.state.addOutage(outage{Server: "ghost", Started: t0}, silentAt)

	endAt := t0.Add(20 * time.Minute)
	w.state.forget(nil, nil, endAt)

	if len(w.state.Servers) != 0 {
		t.Fatalf("servers after forget = %+v, want empty", w.state.Servers)
	}
	for _, o := range w.state.Outages {
		if !o.Ended.Equal(endAt) {
			t.Errorf("outage for %q ended = %v, want %v", o.Server, o.Ended, endAt)
		}
	}
}
