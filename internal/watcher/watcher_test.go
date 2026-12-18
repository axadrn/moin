package watcher

import (
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/report"
)

var t0 = time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "watcher.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := MakeTables(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func testReport(apps ...report.App) report.Report {
	return report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60, Apps: apps}
}

var shop = report.App{Name: "shop", Release: 3, Running: true, Domains: []string{"shop.example.com"}}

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
	for _, address := range []string{"127.0.0.1:443", "10.0.0.5:443", "192.168.1.1:80", "100.100.1.1:443", "169.254.169.254:80", "0.0.0.0:80", "[::1]:443", "[fe80::1]:443"} {
		if err := RefusePrivate("tcp", address, nil); err == nil {
			t.Errorf("RefusePrivate let %s through", address)
		}
	}
	if err := RefusePrivate("tcp", "203.0.113.7:443", nil); err != nil {
		t.Errorf("RefusePrivate stopped a public address: %v", err)
	}
	local := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer local.Close()
	if _, err := visitClient().Get(local.URL); err == nil || visitFailure(err) != errPrivate.Error() {
		t.Errorf("a visit to loopback: %v", err)
	}
}

func TestReportLimits(t *testing.T) {
	many := testReport(make([]report.App, maxApps+1)...)
	if err := checkReport(&many); err == nil {
		t.Error("took too many apps")
	}
	for _, name := range []string{"", "a b", "../x"} {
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
	w, err := New([]string{"prod"}, nil, testDB(t), "")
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
		d.visited(false, "connection refused", t0.Add(time.Duration(i+1)*time.Minute))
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
	if loadedDomain == nil || !loadedDomain.Down || !loadedDomain.Alerted || loadedDomain.Reason != "connection refused" || !loadedDomain.Since.Equal(t0.Add(time.Minute)) || !loadedDomain.Visited.Equal(t0.Add(3*time.Minute)) {
		t.Fatalf("loaded domain = %+v", loadedDomain)
	}
	if len(again.state.Outages) != 1 || again.state.Outages[0].Domain != "shop.example.com" || !again.state.Outages[0].Started.Equal(t0.Add(time.Minute)) || !again.state.Outages[0].Ended.IsZero() {
		t.Fatalf("loaded outages = %+v", again.state.Outages)
	}
	if len(again.state.Unsent) != 0 {
		t.Fatalf("unsent was loaded: %+v", again.state.Unsent)
	}
	other, err := New([]string{"prod"}, nil, db, "w2")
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

	reported, err := New([]string{"prod"}, nil, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	reported.state.Unsent = []unsent{down}
	reported.Tick(t.Context())
	if calls != 0 || len(reported.state.Unsent) != 1 {
		t.Errorf("a reported destination inside: %d calls, %d unsent", calls, len(reported.state.Unsent))
	}

	own, err := New([]string{"prod"}, []alert.Destination{hook}, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	own.state.Unsent = []unsent{down}
	own.Tick(t.Context())
	if calls != 1 || len(own.state.Unsent) != 0 {
		t.Errorf("the watcher's own destination: %d calls, %d unsent", calls, len(own.state.Unsent))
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
	connected := make(chan struct{})
	go func() {
		if connection, err := inside.Accept(); err == nil {
			connection.Close()
			close(connected)
		}
	}()
	email := alert.Destination{Kind: "email", To: "ada@example.com", SMTP: inside.Addr().String(), User: "alerts@example.com", Password: "x"}
	if err := SendPublic(t.Context(), email, alert.Message{Title: "prod stopped reporting"}); err == nil {
		t.Error("the email went out through an SMTP server inside")
	}
	select {
	case <-connected:
		t.Error("the watcher connected to an SMTP server inside")
	case <-time.After(100 * time.Millisecond):
	}
}
