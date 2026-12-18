package watcher

import (
	"database/sql"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/internal/ui/components"
)

var t0 = time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := openDB(filepath.Join(t.TempDir(), "watcher.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func testReport(apps ...report.App) report.Report {
	return report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60, Apps: apps}
}

var shop = report.App{Name: "shop", Release: 3, Running: true, Domains: []string{"shop.example.com"}}

func testSite(t *testing.T) *site {
	t.Helper()
	config := Config{Password: "hunter2", Servers: map[string]string{"prod": "prod-token-0123456789", "web-1": "web-token-0123456789"}}
	s, err := newSite(config, t.TempDir(), t0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.db.Close() })
	return s
}

func post(t *testing.T, h http.Handler, token, body string) int {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, report.Path, strings.NewReader(body))
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder.Code
}

func TestReceiveAuth(t *testing.T) {
	s := testSite(t)
	h := s.routes()
	body := `{"server":"prod","every_seconds":60,"apps":[{"name":"shop","running":true,"domains":["shop.example.com"]}]}`
	if code := post(t, h, "", body); code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}
	if code := post(t, h, "wrong-token-0123456789", body); code != http.StatusUnauthorized {
		t.Errorf("unknown token: %d", code)
	}
	if code := post(t, h, "web-token-0123456789", body); code != http.StatusBadRequest {
		t.Errorf("another server's token: %d", code)
	}
	if code := post(t, h, "prod-token-0123456789", "{"); code != http.StatusBadRequest {
		t.Errorf("not JSON: %d", code)
	}
	if code := post(t, h, "prod-token-0123456789", body); code != http.StatusNoContent {
		t.Errorf("good report: %d", code)
	}
	if state := s.watcher.state; state.Servers["prod"] == nil || state.Domains["shop.example.com"] == nil {
		t.Errorf("state = %+v", state)
	}
}

func TestPages(t *testing.T) {
	s := testSite(t)
	h := s.routes()
	post(t, h, "prod-token-0123456789", `{"server":"prod","version":"v1.0.0","every_seconds":60,"apps":[{"name":"shop","release":3,"running":true,"domains":["shop.example.com"],"databases":[{"name":"main","kind":"sqlite"}]}]}`)
	cookie := signIn(t, h, "hunter2")
	css := components.AssetURL("/assets/components/css/components.css")
	pages := map[string][]string{
		"/":              {"prod", "shop", "prod: 1 thing needs you", "web-1: 1 thing needs you", `href="/servers/prod"`, `href="/servers/web-1"`, "v1.0.0 · just now", "1 issue", "No report yet", css},
		"/servers/prod":  {"prod", "shop.example.com", "main (sqlite)", "No copy of main in shop yet.", "moin backups set --server prod --bucket &lt;name&gt;", `href="/"`},
		"/servers/web-1": {"no report yet", "No report yet.", "watcher connect", "--server web-1"},
		"/alerts":        {"Restore checks", `href="/"`},
	}
	for path, wants := range pages {
		if w := get(h, path, nil); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
			t.Errorf("GET %s without signing in = %d, to %q", path, w.Code, w.Header().Get("Location"))
		}
		w := get(h, path, cookie)
		page := w.Body.String()
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", path, w.Code, page)
		}
		for _, want := range wants {
			if !strings.Contains(page, want) {
				t.Errorf("%s has no %q", path, want)
			}
		}
		if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s: Content-Security-Policy %q", path, csp)
		}
		if w.Header().Get("Refresh") != "60" {
			t.Errorf("%s does not load itself again", path)
		}
		if strings.Count(page, "<form") != 1 || !strings.Contains(page, `action="/logout"`) || strings.Contains(page, "<script") {
			t.Errorf("%s must not change anything but the sign-in", path)
		}
	}

	if page := get(h, "/servers/web-1", cookie).Body.String(); strings.Contains(page, "Knocks") || strings.Contains(page, "silent") {
		t.Error("a server that never reported shows more than how to connect it")
	}
	if w := get(h, css, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), ".moin-content") {
		t.Errorf("the stylesheet = %d", w.Code)
	}
	if w := get(h, "/servers/nobody", cookie); w.Code != http.StatusNotFound {
		t.Errorf("an unknown server = %d", w.Code)
	}
	request := httptest.NewRequest(http.MethodPost, "/", nil)
	request.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST / = %d", recorder.Code)
	}
}

func TestSignIn(t *testing.T) {
	s := testSite(t)
	h := s.routes()
	if w := get(h, "/login", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `type="password"`) || w.Header().Get("Refresh") != "" {
		t.Fatalf("the sign-in = %d", w.Code)
	}
	if w := login(h, "wrong", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Wrong password.") || len(w.Result().Cookies()) != 0 {
		t.Errorf("a wrong password = %d, cookies %v", w.Code, w.Result().Cookies())
	}
	if w := login(h, "hunter2", "https://evil.example.com"); w.Code != http.StatusForbidden {
		t.Errorf("a sign-in from another site = %d", w.Code)
	}
	cookie := signIn(t, h, "hunter2")
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Secure {
		t.Errorf("cookie = %+v", cookie)
	}
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader("password=hunter2"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("X-Forwarded-Proto", "https")
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	if cookies := recorder.Result().Cookies(); len(cookies) != 1 || !cookies[0].Secure {
		t.Errorf("over HTTPS the cookie is not Secure: %v", cookies)
	}

	signedIn := func(c *http.Cookie, h http.Handler) bool { return get(h, "/", c).Code == http.StatusOK }
	if !signedIn(cookie, h) {
		t.Fatal("the cookie does not sign in")
	}
	until, _, _ := strings.Cut(cookie.Value, ".")
	later, _ := strconv.ParseInt(until, 10, 64)
	for name, value := range map[string]string{
		"changed":  strconv.FormatInt(later+86400, 10) + strings.TrimPrefix(cookie.Value, until),
		"made up":  until + "." + strings.Repeat("0", 64),
		"ran out":  s.cookie(time.Now().Add(-time.Minute)),
		"no point": "x",
	} {
		if signedIn(&http.Cookie{Name: cookieName, Value: value}, h) {
			t.Errorf("a cookie that is %s signs in", name)
		}
	}
	other, err := newSite(Config{Password: "a new password, long enough"}, t.TempDir(), t0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.db.Close() })
	if signedIn(cookie, other.routes()) {
		t.Error("a cookie of the old password signs in")
	}

	request = httptest.NewRequest(http.MethodPost, "/logout", nil)
	request.AddCookie(cookie)
	recorder = httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	if cookies := recorder.Result().Cookies(); recorder.Code != http.StatusSeeOther || len(cookies) != 1 || cookies[0].MaxAge >= 0 {
		t.Errorf("sign out = %d, cookies %v", recorder.Code, cookies)
	}
}

func get(h http.Handler, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder
}

func login(h http.Handler, password, origin string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(url.Values{"password": {password}}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		request.Header.Set("Origin", origin)
		request.Header.Set("Sec-Fetch-Site", "cross-site")
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder
}

func signIn(t *testing.T, h http.Handler, password string) *http.Cookie {
	t.Helper()
	w := login(h, password, "")
	cookies := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" || len(cookies) != 1 || cookies[0].Name != cookieName {
		t.Fatalf("sign in = %d, cookies %v", w.Code, cookies)
	}
	return cookies[0]
}

func TestLoadConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "watcher.yml")
	write := func(text string) string {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const good = "password: a-long-test-password\nalerts:\n  - kind: webhook\n    url: https://example.com/hook\n"
	config, err := LoadConfig(write(good + "servers:\n  prod: test-token-of-prod\n"))
	if err != nil || config.Servers["prod"] == "" || config.Alerts[0].Kind != "webhook" {
		t.Fatalf("config = %+v, %v", config, err)
	}
	for _, bad := range []string{
		"alerts:\n  - kind: webhook\n    url: https://example.com/hook\n",
		"password: short\nalerts:\n  - kind: webhook\n    url: https://example.com/hook\n",
		"password: a-long-test-password\nalerts:\n  - kind: mail\n",
		"password: a-long-test-password\nalerts:\n  - kind: webhook\n    url: http://example.com/hook\n",
		good + "servers:\n  prod: short\n",
		good + "servers:\n  prod: test-token-of-prod\n  web-1: test-token-of-prod\n",
		good + "servers:\n  'a b': test-token-of-prod\n",
		good + "unknown: 1\n",
	} {
		if _, err := LoadConfig(write(bad)); err == nil {
			t.Errorf("LoadConfig(%q) = nil, want an error", bad)
		}
	}
	if _, err := LoadConfig(write("password: a-long-test-password\n")); err != nil {
		t.Errorf("a config without alerts: %v", err)
	}
	write(good)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("a config others can read: %v", err)
	}
}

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
