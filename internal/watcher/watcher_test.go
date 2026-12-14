package watcher

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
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

func TestSilent(t *testing.T) {
	started := t0.Add(-time.Hour)
	cases := []struct {
		name     string
		received time.Time
		started  time.Time
		now      time.Time
		every    int
		want     bool
	}{
		{"just reported", t0, started, t0.Add(time.Minute), 60, false},
		{"three intervals is not yet", t0, started, t0.Add(3 * time.Minute), 60, false},
		{"more than three", t0, started, t0.Add(3*time.Minute + time.Second), 60, true},
		{"its own interval", t0, started, t0.Add(20 * time.Minute), 600, false},
		{"no interval means a minute", t0, started, t0.Add(4 * time.Minute), 0, true},
		{"two seconds count as a minute", t0, started, t0.Add(time.Minute), 2, false},
		{"a day counts as an hour", t0, started, t0.Add(4 * time.Hour), 86400, true},
		{"never reported", time.Time{}, started, t0, 60, false},
		{"watcher was off", t0, t0.Add(time.Hour), t0.Add(time.Hour + time.Minute), 60, false},
		{"watcher was off, still silent", t0, t0.Add(time.Hour), t0.Add(time.Hour + 4*time.Minute), 60, true},
	}
	for _, c := range cases {
		if got := silent(c.received, c.started, c.now, c.every); got != c.want {
			t.Errorf("%s: silent = %v, want %v", c.name, got, c.want)
		}
	}
}

// Three visits in a row turn a domain; one in between starts the count over.
func TestDomainInARow(t *testing.T) {
	d := &domain{}
	steps := []struct {
		up   bool
		down bool
	}{
		{false, false}, {false, false}, {true, false}, // a hiccup
		{false, false}, {false, false}, {false, true}, // down
		{true, true}, {false, true}, {true, true}, {true, true}, {true, false}, // back
	}
	for i, step := range steps {
		d.visited(step.up, "connection refused", t0.Add(time.Duration(i)*time.Minute))
		if d.Down != step.down {
			t.Fatalf("after visit %d: down = %v, want %v", i, d.Down, step.down)
		}
	}
	if !d.Since.Equal(t0.Add(8 * time.Minute)) {
		t.Errorf("since = %v, want the first of the three visits", d.Since)
	}
}

func testReport(apps ...report.App) report.Report {
	return report.Report{Server: "prod", Version: "v1.0.0", EverySeconds: 60, Apps: apps}
}

var shop = report.App{Name: "shop", Release: 3, Running: true, Domains: []string{"shop.example.com"}}

// Each event alerts once: silence, back, down, up.
func TestAlertsOnce(t *testing.T) {
	s := newState()
	started := t0.Add(-time.Hour)
	s.receive("prod", testReport(shop), t0)
	if got := s.alerts(started, t0); len(got) != 0 {
		t.Fatalf("alerts after a report = %v", got)
	}

	at := t0.Add(4 * time.Minute)
	got := s.alerts(started, at)
	if len(got) != 1 || got[0].Title != "prod stopped reporting" || got[0].OK || got[0].Event != "silent" {
		t.Fatalf("alerts when silent = %+v", got)
	}
	if got := s.alerts(started, at.Add(time.Minute)); len(got) != 0 {
		t.Fatalf("silence alerted twice: %v", got)
	}

	// A domain of a silent server does not alert.
	d := s.Domains["shop.example.com"]
	for i := range 3 {
		d.visited(false, "connection refused", at.Add(time.Duration(i)*time.Minute))
	}
	if got := s.alerts(started, at.Add(3*time.Minute)); len(got) != 0 {
		t.Fatalf("a silent server's domain alerted: %v", got)
	}

	// Back: the server reports again, and only now the domain alerts.
	back := t0.Add(10 * time.Minute)
	s.receive("prod", testReport(shop), back)
	got = s.alerts(started, back)
	if len(got) != 2 || got[0].Title != "prod reports again" || !got[0].OK || got[0].Event != "silent" || got[1].Title != "shop.example.com is down" || got[1].Event != "down" {
		t.Fatalf("alerts when back = %+v", got)
	}
	if got := s.alerts(started, back); len(got) != 0 {
		t.Fatalf("alerted twice: %v", got)
	}

	for i := range 3 {
		d.visited(true, "", back.Add(time.Duration(i)*time.Minute))
	}
	got = s.alerts(started, back.Add(3*time.Minute))
	if len(got) != 1 || got[0].Title != "shop.example.com is up again" || !got[0].OK || got[0].App != "shop" {
		t.Fatalf("alerts when up = %+v", got)
	}
	if len(s.Outages) != 2 || s.Outages[0].Ended.IsZero() || s.Outages[1].Ended.IsZero() {
		t.Errorf("outages = %+v, want two that ended", s.Outages)
	}
}

// Only running apps' domains are visited; a domain that went away is forgotten.
func TestSyncDomains(t *testing.T) {
	s := newState()
	stopped := report.App{Name: "blog", Domains: []string{"blog.example.com"}}
	s.receive("prod", testReport(shop, stopped), t0)
	if s.Domains["shop.example.com"] == nil || s.Domains["blog.example.com"] != nil {
		t.Fatalf("domains = %v", s.Domains)
	}
	s.receive("prod", testReport(), t0.Add(time.Minute))
	if len(s.Domains) != 0 {
		t.Errorf("domains = %v, want none", s.Domains)
	}
}

// View.Checks comes from the last reports: every database's Checks
// newest first over all servers, and LastCheck alone for a report from
// an old daemon without Checks.
func TestViewChecks(t *testing.T) {
	w, err := New([]string{"prod", "web-1"}, nil, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	app1 := shop
	app1.Databases = []report.Database{
		{
			Name: "main", Kind: "postgres", LastCheck: t0.Add(3 * time.Hour), CheckOK: true, CheckedCopy: t0.Add(2 * time.Hour),
			Checks: []report.Check{
				{At: t0.Add(3 * time.Hour), OK: true, Copy: t0.Add(2 * time.Hour)},
				{At: t0, OK: false, Copy: t0.Add(-time.Hour), Error: "corrupt dump"},
			},
		},
		{Name: "cache", Kind: "redis"}, // no checks and zero LastCheck: omitted
	}
	if err := w.Receive("prod", testReport(app1)); err != nil {
		t.Fatal(err)
	}
	// Old daemon: no Checks slice, only LastCheck.
	app2 := report.App{
		Name:    "blog",
		Running: true,
		Databases: []report.Database{
			{Name: "blog", Kind: "sqlite", LastCheck: t0.Add(2 * time.Hour), CheckOK: false, Error: "no table users"},
		},
	}
	r2 := report.Report{Server: "web-1", Version: "v1.0.0", EverySeconds: 60, Apps: []report.App{app2}}
	if err := w.Receive("web-1", r2); err != nil {
		t.Fatal(err)
	}
	checks := w.View().Checks
	if len(checks) != 3 {
		t.Fatalf("checks = %+v, want 3", checks)
	}
	if checks[0].Server != "prod" || !checks[0].OK || checks[0].Result != "Restored." {
		t.Errorf("newest check = %+v", checks[0])
	}
	if checks[1].Server != "web-1" || checks[1].OK || !strings.Contains(checks[1].Result, "No table users.") {
		t.Errorf("middle check (old daemon) = %+v", checks[1])
	}
	if checks[2].Server != "prod" || checks[2].OK || !strings.Contains(checks[2].Result, "Corrupt dump.") {
		t.Errorf("oldest check = %+v", checks[2])
	}
}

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

// The pages ask to sign in first. They only show: no script, nothing
// from anywhere else, one form to sign out, and they load themselves
// again every minute.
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

// A sign-in takes the password of the config and nothing else. Its
// cookie can't be changed, runs out, and a new password ends it. Signing
// out ends it too. Another site can't sign in.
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

// get asks h for path, with cookie when there is one.
func get(h http.Handler, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != nil {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, request)
	return recorder
}

// login posts password to the sign-in, from origin when there is one.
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

// signIn signs in with password and is the cookie it gets.
func signIn(t *testing.T, h http.Handler, password string) *http.Cookie {
	t.Helper()
	w := login(h, password, "")
	cookies := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" || len(cookies) != 1 || cookies[0].Name != cookieName {
		t.Fatalf("sign in = %d, cookies %v", w.Code, cookies)
	}
	return cookies[0]
}

// The state survives a restart in watcher.db, an old state.json is
// removed on start, and a server gone from the config is forgotten.
func TestStateSaved(t *testing.T) {
	dir := t.TempDir()
	oldState := filepath.Join(dir, "state.json")
	if err := os.WriteFile(oldState, []byte(`{"servers":{"prod":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	config := Config{Password: "x", Servers: map[string]string{"prod": "prod-token-0123456789"}}
	s, err := newSite(config, dir, t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldState); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("old state.json was not removed: %v", err)
	}
	post(t, s.routes(), "prod-token-0123456789", `{"server":"prod","apps":[{"name":"shop","running":true,"domains":["shop.example.com"]}]}`)
	s.watcher.Tick(t.Context())
	s.save()
	s.db.Close()
	if _, err := os.Stat(filepath.Join(dir, "watcher.db")); err != nil {
		t.Fatal(err)
	}
	again, err := newSite(config, dir, t0)
	if err != nil {
		t.Fatal(err)
	}
	defer again.db.Close()
	if again.watcher.state.Servers["prod"] == nil {
		t.Fatalf("after restart: %+v", again.watcher.state)
	}
	gone, err := newSite(Config{Password: "x"}, dir, t0)
	if err != nil {
		t.Fatal(err)
	}
	defer gone.db.Close()
	if len(gone.watcher.state.Servers) != 0 || len(gone.watcher.state.Domains) != 0 {
		t.Fatalf("after removal from config: %+v", gone.watcher.state)
	}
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
	// The watcher's own alerts are optional: the servers bring theirs.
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

// A watcher that restarts does not call a silent server back, nor silent
// again; the next report does call it back.
func TestRestartKeepsSilence(t *testing.T) {
	dir := t.TempDir()
	config := Config{Password: "x", Servers: map[string]string{"prod": "prod-token-0123456789"}}
	first, err := newSite(config, dir, t0)
	if err != nil {
		t.Fatal(err)
	}
	first.watcher.state.receive("prod", testReport(), t0)
	if got := first.watcher.state.alerts(t0, t0.Add(4*time.Minute)); len(got) != 1 {
		t.Fatalf("alerts = %v, want the silence", got)
	}
	first.watcher.dirty = true
	first.save()
	first.db.Close()

	restart := t0.Add(time.Hour)
	restarted, err := newSite(config, dir, restart)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.db.Close()
	w := restarted.watcher
	for _, at := range []time.Duration{time.Minute, 4 * time.Minute} {
		if got := w.state.alerts(restart, restart.Add(at)); len(got) != 0 {
			t.Fatalf("after the restart: %v", got)
		}
	}
	w.state.receive("prod", testReport(), restart.Add(5*time.Minute))
	if got := w.state.alerts(restart, restart.Add(5*time.Minute)); len(got) != 1 || got[0].Title != "prod reports again" {
		t.Fatalf("alerts = %v, want back", got)
	}
}

// A report can only make the watcher visit plain public names.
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

// A report too big or with odd names is refused; a long error is cut.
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

// An alert a destination did not take is sent again on the next check.
func TestUnsentAgain(t *testing.T) {
	var calls, took int
	hook := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			rw.WriteHeader(http.StatusBadGateway)
			return
		}
		took++
	}))
	defer hook.Close()
	config := Config{Password: "x", Servers: map[string]string{"prod": "prod-token-0123456789"}, Alerts: []alert.Destination{{Kind: "webhook", URL: hook.URL}}}
	s, err := newSite(config, t.TempDir(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	w := s.watcher
	w.state.receive("prod", testReport(), time.Now().Add(-10*time.Minute))
	w.Tick(t.Context())
	if took != 0 || len(w.state.Unsent) != 1 {
		t.Fatalf("after a failure: took %d, unsent %d", took, len(w.state.Unsent))
	}
	w.Tick(t.Context())
	if took != 1 || len(w.state.Unsent) != 0 {
		t.Fatalf("after the retry: took %d, unsent %d", took, len(w.state.Unsent))
	}
}

// When two servers report one domain, the one that had it keeps it.
func TestDomainOwner(t *testing.T) {
	s := newState()
	s.receive("web-2", report.Report{Server: "web-2", Apps: []report.App{shop}}, t0)
	s.receive("web-1", report.Report{Server: "web-1", Apps: []report.App{shop}}, t0)
	if got := s.Domains["shop.example.com"].Server; got != "web-2" {
		t.Errorf("owner = %s, want web-2, which had it first", got)
	}
}

// The history drops the oldest outage that ended, never an open one.
func TestOutagesKeepOpen(t *testing.T) {
	s := newState()
	s.addOutage(outage{Server: "prod", Started: t0})
	for i := range kept {
		s.addOutage(outage{Server: "web-1", Started: t0, Ended: t0.Add(time.Duration(i+1) * time.Minute)})
	}
	if len(s.Outages) != kept || s.Outages[0].Server != "prod" || !s.Outages[0].Ended.IsZero() {
		t.Errorf("outages: %d, first %+v", len(s.Outages), s.Outages[0])
	}
}

// Receive takes a report only of a server the watcher watches, under its
// own name.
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

// Save writes servers (without alert channels), domains and outages to
// the three tables, and New loads them back. Unsent alerts and alert
// channels are never written.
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
	// Memory keeps the alert channels after Save.
	if len(w.state.Servers["prod"].Report.Alerts) != 1 {
		t.Fatalf("memory lost alert channels: %+v", w.state.Servers["prod"].Report.Alerts)
	}
	// The reports table holds no alert channels at all.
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
	// Another workspace sees none of w1's rows.
	other, err := New([]string{"prod"}, nil, db, "w2")
	if err != nil || len(other.state.Servers) != 0 || len(other.state.Domains) != 0 || len(other.state.Outages) != 0 {
		t.Fatalf("other workspace = %+v, %v", other.state, err)
	}
}

// moin cloud sends its own kind of alert, like mail, through Send.
func TestOwnSend(t *testing.T) {
	mail := alert.Destination{Kind: "mail", URL: "mailto:ada@example.com"}
	w, err := newAt([]string{"prod"}, []alert.Destination{mail}, testDB(t), "", t0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var sent []alert.Message
	w.Send = func(_ context.Context, to alert.Destination, m alert.Message) error {
		if to != mail {
			t.Errorf("sent to %+v", to)
		}
		sent = append(sent, m)
		return nil
	}
	w.state.receive("prod", testReport(), time.Now().Add(-10*time.Minute))
	w.Tick(t.Context())
	if len(sent) != 1 || sent[0].Title != "prod stopped reporting" || len(w.state.Unsent) != 0 {
		t.Errorf("sent = %+v, unsent = %d", sent, len(w.state.Unsent))
	}
}

// A visitor runs no more visits at once than it may.
func TestVisitorAtOnce(t *testing.T) {
	v := NewVisitor(2)
	v.slots <- struct{}{}
	v.slots <- struct{}{}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if got := v.Visit(ctx, "shop.example.com"); got != "stopped" {
		t.Errorf("a visit with no free slot = %q, want it to wait", got)
	}
}

// SetServers watches a new server and forgets one that is gone.
// What a server says is wrong itself needs you, until it is silent: then
// the silence says more. An app stopped on purpose is grey, not red, and
// its domains are not visited.
func TestServerProblemsAndStopped(t *testing.T) {
	w, err := New([]string{"prod"}, nil, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	blog := report.App{Name: "blog", Release: 2, Stopped: true, Domains: []string{"blog.example.com"}}
	r := testReport(shop, blog)
	r.Problems = []string{"the disk is 93% full"}
	if err := w.Receive("prod", r); err != nil {
		t.Fatal(err)
	}
	view := w.View()
	if strings.Join(view.NeedsYou, " | ") != "prod: The disk is 93% full." {
		t.Errorf("needs you = %q", view.NeedsYou)
	}
	server := view.Servers[0]
	if server.OK || server.Problem != nil {
		t.Errorf("server = %+v", server)
	}
	stopped := server.Apps[1]
	if !stopped.Stopped || !stopped.OK || stopped.Problem != nil || stopped.State != "v2 stopped on purpose" {
		t.Errorf("stopped app = %+v", stopped)
	}
	if _, visited := w.state.Domains["blog.example.com"]; visited {
		t.Error("the domain of a stopped app is visited")
	}
	// Stopped by itself is a problem.
	blog.Stopped = false
	r = testReport(shop, blog)
	r.Needs = []report.Need{{Text: "prod: your backup key is not confirmed.", Command: "moin backups confirm --server prod"}}
	if err := w.Receive("prod", r); err != nil {
		t.Fatal(err)
	}
	if view := w.View(); strings.Join(view.NeedsYou, " | ") != "prod: Your backup key is not confirmed. On your laptop: moin backups confirm --server prod | prod: blog crashed." || !view.Servers[0].Apps[0].OK || view.Servers[0].OK {
		t.Errorf("needs you = %q, ok = %v", view.NeedsYou, view.Servers[0].OK)
	}
	w.state.Servers["prod"].Silent = true
	w.state.Servers["prod"].Report.Problems = []string{"the disk is 93% full"}
	if view := w.View(); len(view.Servers[0].Problems) != 0 {
		t.Errorf("a silent server's problems = %q", view.Servers[0].Problems)
	}
}

// What a daemon says is wrong gets one shape: what, in a sentence with
// an upper-case letter unless it starts with an app, and the rest. The
// server's name in front goes. A database called like its app is named
// once.
func TestNeedShape(t *testing.T) {
	apps := []string{"shop"}
	for text, want := range map[string][2]string{
		"the disk is 93% full": {"The disk is 93% full.", ""},
		"prod: your backup key is not confirmed. Without it nobody can read the copies.": {"Your backup key is not confirmed.", "Without it nobody can read the copies."},
		"shop: no backup yet.": {"shop: no backup yet.", ""},
		"shop keeps crashing":  {"shop keeps crashing.", ""},
	} {
		if what, detail := sentences("prod", apps, text); what != want[0] || detail != want[1] {
			t.Errorf("%q = %q, %q; want %q, %q", text, what, detail, want[0], want[1])
		}
	}
	if got := shortReason("DNS has no address for shop.example.com", "shop.example.com"); got != "DNS has no address" {
		t.Errorf("the reason next to its domain = %q", got)
	}
	never := ServerView{Name: "web-1", Problem: &Need{What: "No report yet."}}
	if serverWord(never) != "no report yet" || serverState(never) != components.StateIdle {
		t.Errorf("a server that never reported says %q", serverWord(never))
	}
	silent := ServerView{Name: "prod", Reported: "5m ago", Silent: true}
	if serverWord(silent) != "silent" || summarize([]ServerView{never, silent}).Silent != 1 {
		t.Errorf("a silent server says %q", serverWord(silent))
	}
	if got := databaseName("api", "api"); got != "api" {
		t.Errorf("api of api = %q", got)
	}
	if got := databaseName("main", "shop"); got != "main in shop" {
		t.Errorf("main of shop = %q", got)
	}
}

func TestSetServers(t *testing.T) {
	w, err := New([]string{"prod"}, nil, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Receive("prod", testReport(shop)); err != nil {
		t.Fatal(err)
	}
	w.Connect = func(server string) string { return "moin watcher connect --server " + server }
	w.SetServers([]string{"web-1"})
	if len(w.state.Servers) != 0 || len(w.state.Domains) != 0 {
		t.Errorf("prod is still known: %+v", w.state)
	}
	view := w.View()
	if len(view.NeedsYou) != 1 || view.NeedsYou[0] != "web-1: No report yet. On your laptop: moin watcher connect --server web-1" {
		t.Errorf("needs you = %v", view.NeedsYou)
	}
	if err := w.Receive("prod", testReport(shop)); err == nil {
		t.Error("took a report of a server it no longer watches")
	}
}

// An alert about a server goes where its last report says and to the
// watcher's own destinations, each once. A server whose report names
// none, like one with an older moin, has the watcher's own only.
func TestReportAlerts(t *testing.T) {
	own := alert.Destination{Kind: "webhook", URL: "https://own.example.com/hook"}
	chat := alert.Destination{Kind: "telegram", Token: "123:test", ChatID: "42"}
	w, err := newAt([]string{"prod", "web-1"}, []alert.Destination{own}, testDB(t), "", t0.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	sent := map[string][]alert.Destination{}
	w.Send = func(_ context.Context, to alert.Destination, m alert.Message) error {
		mu.Lock()
		defer mu.Unlock()
		sent[m.Server] = append(sent[m.Server], to)
		return nil
	}
	w.SendReported = w.Send
	withAlerts := testReport()
	withAlerts.Alerts = []report.Alert{chat, own}
	if err := w.Receive("prod", withAlerts); err != nil {
		t.Fatal(err)
	}
	old := testReport()
	old.Server = "web-1"
	if err := w.Receive("web-1", old); err != nil {
		t.Fatal(err)
	}
	for _, srv := range w.state.Servers {
		srv.Received = time.Now().Add(-10 * time.Minute)
	}
	w.Tick(t.Context())
	if got := sent["prod"]; len(got) != 2 || !slices.Contains(got, chat) || !slices.Contains(got, own) {
		t.Errorf("prod alerted to %+v", sent["prod"])
	}
	if !slices.Equal(sent["web-1"], []alert.Destination{own}) {
		t.Errorf("web-1 alerted to %+v", sent["web-1"])
	}

	// An unsent alert to a destination the server removed is dropped.
	w.state.Unsent = []unsent{{To: chat}, {To: own}}
	if err := w.Receive("prod", testReport()); err != nil {
		t.Fatal(err)
	}
	if len(w.state.Unsent) != 1 || w.state.Unsent[0].To != own {
		t.Errorf("unsent = %+v", w.state.Unsent)
	}

	// A destination the watcher cannot send to is left out.
	unknown := testReport()
	unknown.Alerts = []report.Alert{{Kind: "pager", URL: "https://pager.example.com"}, chat}
	if err := w.Receive("prod", unknown); err != nil {
		t.Fatal(err)
	}
	if got := w.state.Servers["prod"].Report.Alerts; !slices.Equal(got, []report.Alert{chat}) {
		t.Errorf("kept the alerts %+v", got)
	}

	many := testReport()
	many.Alerts = make([]report.Alert, maxAlerts+1)
	if err := w.Receive("prod", many); err == nil {
		t.Error("took a report with too many alerts")
	}
}

// A destination from a report goes out the public door only: it never
// reaches an address on the watcher's own network. The same address in
// the watcher's own list, written by its owner, still gets the alert.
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

	// A report cannot name it at all. A url without https or with a
	// private address written out is left out at the door, so no alert
	// to it is ever kept and tried again. The others stay.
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

// An email a report named goes through a public SMTP server only: the
// watcher does not even connect to one on its own machine.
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

// Every destination gets its alerts at the same time: a slow one does not
// hold up the others. One destination gets its alerts in order, and none
// after the first that failed.
func TestSendAllAtOnce(t *testing.T) {
	slow := alert.Destination{Kind: "webhook", URL: "https://slow.example.com/hook"}
	fast := alert.Destination{Kind: "webhook", URL: "https://fast.example.com/hook"}
	dead := alert.Destination{Kind: "webhook", URL: "https://dead.example.com/hook"}
	w, err := New([]string{"prod"}, []alert.Destination{slow, fast, dead}, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	fastGotIt := make(chan struct{})
	var mu sync.Mutex
	var tried []string
	w.Send = func(_ context.Context, to alert.Destination, m alert.Message) error {
		mu.Lock()
		tried = append(tried, to.URL+" "+m.Title)
		mu.Unlock()
		switch to {
		case slow:
			select {
			case <-fastGotIt:
			case <-time.After(5 * time.Second):
				t.Error("the slow destination held up the fast one")
			}
		case fast:
			close(fastGotIt)
		case dead:
			return errors.New("no answer")
		}
		return nil
	}
	first, second := alert.Message{Title: "first"}, alert.Message{Title: "second"}
	failed := w.sendAll(t.Context(), []unsent{{To: slow, Message: first}, {To: dead, Message: first}, {To: fast, Message: first}, {To: dead, Message: second}})
	if !slices.Equal(failed, []unsent{{To: dead, Message: first}, {To: dead, Message: second}}) {
		t.Errorf("failed = %+v", failed)
	}
	if len(tried) != 3 || slices.Contains(tried, dead.URL+" second") {
		t.Errorf("tried = %v", tried)
	}
}

// A watcher without a config says how to make one.
func TestRunWithoutAConfig(t *testing.T) {
	err := Run(t.Context(), "127.0.0.1:0", filepath.Join(t.TempDir(), "watcher.yml"), t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "watcher token --server <server>") {
		t.Errorf("err = %v", err)
	}
}

// A server that reports with a new name, after `moin servers rename`:
// the watcher knows it by its token and follows. Its line in the config
// takes the new name, the rest of the file stays as it was, and what the
// watcher knew moves along. A name another server has stays refused.
func TestFollowRename(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "watcher.yml")
	text := "password: a-long-test-password\n# my servers\nservers:\n  prod: prod-token-0123456789 # the shop\n  \"web-1\": web-token-0123456789\n"
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newSite(config, filepath.Join(dir, "state"), t0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.db.Close()
	s.configPath = path
	h := s.routes()
	if code := post(t, h, "prod-token-0123456789", `{"server":"prod","every_seconds":60,"apps":[{"name":"shop","running":true,"domains":["shop.example.com"]}]}`); code != http.StatusNoContent {
		t.Fatalf("first report: %d", code)
	}
	if code := post(t, h, "prod-token-0123456789", `{"server":"web-1","every_seconds":60}`); code != http.StatusBadRequest {
		t.Errorf("a name another server has: %d", code)
	}
	if code := post(t, h, "prod-token-0123456789", `{"server":"shop-1","every_seconds":60,"apps":[{"name":"shop","running":true,"domains":["shop.example.com"]}]}`); code != http.StatusNoContent {
		t.Fatalf("report with a new name: %d", code)
	}
	got, _ := os.ReadFile(path)
	if want := strings.Replace(text, "  prod:", "  shop-1:", 1); string(got) != want {
		t.Errorf("config =\n%s\nwant\n%s", got, want)
	}
	if _, err := LoadConfig(path); err != nil {
		t.Errorf("the config after the rename: %v", err)
	}
	state := s.watcher.state
	if state.Servers["prod"] != nil || state.Servers["shop-1"] == nil || state.Domains["shop.example.com"].Server != "shop-1" {
		t.Errorf("state = %+v", state)
	}
	if view := s.watcher.View(); len(view.Servers) != 2 || view.Servers[0].Name != "shop-1" {
		t.Errorf("view = %+v", view.Servers)
	}
	// The quoted name renames too.
	if code := post(t, h, "web-token-0123456789", `{"server":"web-2","every_seconds":60}`); code != http.StatusNoContent {
		t.Fatalf("report of web-1 with a new name: %d", code)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "  \"web-2\": web-token-0123456789\n") {
		t.Errorf("config =\n%s", got)
	}
	// A name YAML reads as no string goes in quotes.
	old := "shop-1"
	for _, name := range []string{"null", "123", "true"} {
		if err := renameInConfig(path, old, name); err != nil {
			t.Fatal(err)
		}
		if config, err := LoadConfig(path); err != nil || config.Servers[name] != "prod-token-0123456789" {
			t.Errorf("after a rename to %s: %+v, %v", name, config.Servers, err)
		}
		old = name
	}
	// A config the watcher cannot write keeps the report out: the server
	// shows silent, and the log says why.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if code := post(t, h, "web-token-0123456789", `{"server":"web-3","every_seconds":60}`); code != http.StatusBadRequest && os.Getuid() != 0 {
		t.Errorf("a config it cannot write: %d", code)
	}
}

// Rename moves the history of a server to its new name.
func TestRenameState(t *testing.T) {
	w, err := New([]string{"prod", "web-1"}, nil, testDB(t), "")
	if err != nil {
		t.Fatal(err)
	}
	w.state.receive("prod", testReport(shop), t0)
	w.state.Outages = append(w.state.Outages, outage{Server: "prod", Started: t0})
	w.Rename("prod", "shop-1")
	w.Rename("shop-1", "shop-1")
	w.Rename("gone", "phantom")
	if !slices.Equal(w.servers, []string{"shop-1", "web-1"}) || w.state.Outages[0].Server != "shop-1" || w.state.Domains["shop.example.com"].Server != "shop-1" {
		t.Errorf("servers %v, state %+v", w.servers, w.state)
	}
	if err := w.Receive("shop-1", report.Report{Server: "shop-1"}); err != nil {
		t.Error(err)
	}
}

// A server that runs an older moin than the newest release is outdated:
// both pages say so next to its version, the page of the server with the
// command that updates it. It is not an issue that needs you. Before the
// watcher knows the newest, no server is outdated.
func TestOutdated(t *testing.T) {
	s := testSite(t)
	h := s.routes()
	post(t, h, "prod-token-0123456789", `{"server":"prod","version":"v1.0.0","every_seconds":60,"apps":[]}`)
	cookie := signIn(t, h, "hunter2")
	if page := get(h, "/", cookie).Body.String(); strings.Contains(page, "outdated") {
		t.Error("outdated before the watcher knows the newest release")
	}

	s.watcher.SetLatest("v1.2.0")
	server := s.watcher.View().Servers[0]
	if !server.Outdated || server.Latest != "v1.2.0" || !server.OK || len(server.NeedsYou()) != 0 {
		t.Errorf("prod = %+v, want outdated and fine", server)
	}
	pages := map[string]string{
		"/":             "v1.0.0 · outdated, newest v1.2.0 · just now",
		"/servers/prod": "Outdated, newest v1.2.0. On your laptop:",
	}
	for path, want := range pages {
		if page := get(h, path, cookie).Body.String(); !strings.Contains(page, want) {
			t.Errorf("%s has no %q", path, want)
		}
	}
	if page := get(h, "/servers/prod", cookie).Body.String(); !strings.Contains(page, "moin update</code> then <code") || !strings.Contains(page, "moin update --server prod</code>") {
		t.Error("the page of prod does not say how to update it")
	}
}

// A watcher you run asks GitHub for the newest release in the
// background, and never with MOIN_NO_UPDATE_CHECK set.
func TestAskLatest(t *testing.T) {
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/axadrn/moin/releases/tag/v1.2.0", http.StatusFound)
	}))
	defer github.Close()
	old := build.Releases
	build.Releases = github.URL + "/axadrn/moin/releases"
	t.Cleanup(func() { build.Releases = old })

	s := testSite(t)
	t.Setenv("MOIN_NO_UPDATE_CHECK", "1")
	s.askLatest(t.Context())
	if s.watcher.latest != "" {
		t.Fatal("asked GitHub with the check turned off")
	}

	t.Setenv("MOIN_NO_UPDATE_CHECK", "")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.askLatest(ctx)
	}()
	defer func() { cancel(); <-done }()
	for range 100 {
		s.watcher.mu.Lock()
		latest := s.watcher.latest
		s.watcher.mu.Unlock()
		if latest == "v1.2.0" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the watcher did not learn the newest release")
}
