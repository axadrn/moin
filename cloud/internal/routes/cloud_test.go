package routes

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/config"
	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/cloud/internal/handler"
	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
)

type outbox struct {
	mu   sync.Mutex
	sent []service.Mail
}

func (o *outbox) Send(_ context.Context, m service.Mail) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, m)
	return nil
}

func (o *outbox) last(t *testing.T) service.Mail {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.sent) == 0 {
		t.Fatal("no mail sent")
	}
	return o.sent[len(o.sent)-1]
}

func testCloud(t *testing.T, appURL string, mails *outbox) *handler.Cloud {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	store := service.NewStore(database)
	var send service.Mailer = service.LogMailer{}
	if mails != nil {
		send = mails
	}
	return handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), send), send, service.NewGitHub("", "", "", ""), appURL, false)
}

func testSite(t *testing.T) (*httptest.Server, *http.Client, *outbox) {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	appURL := "http://" + server.Listener.Addr().String()
	mails := &outbox{}
	site := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: appURL}}, testCloud(t, appURL, mails))
	server.Config.Handler = site
	server.Start()
	t.Cleanup(server.Close)
	jar, _ := cookiejar.New(nil)
	return server, &http.Client{Jar: jar}, mails
}

var linkInMail = regexp.MustCompile(`http://\S+/login/link\?\S+`)

func signIn(t *testing.T, server *httptest.Server, browser *http.Client, mails *outbox, mail string) {
	t.Helper()
	response, err := browser.PostForm(server.URL+"/login", url.Values{"mail": {mail}})
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("send the link: %v %v", err, response.Status)
	}
	link := linkInMail.FindString(mails.last(t).Text)
	parsed, _ := url.Parse(link)
	response, err = browser.Get(link)
	if err != nil || response.StatusCode != http.StatusOK || len(browser.Jar.Cookies(parsed)) != 0 {
		t.Fatalf("open the link: %v %v, cookies %v", err, response.Status, browser.Jar.Cookies(parsed))
	}
	if cache := response.Header.Get("Cache-Control"); cache != "no-store" {
		t.Fatalf("login link Cache-Control = %q, want no-store", cache)
	}
	response, err = browser.PostForm(server.URL+"/login/link", url.Values{"token": {parsed.Query().Get("token")}, "next": {"/done"}})
	if err != nil || response.StatusCode != http.StatusOK || response.Request.URL.Path != "/done" {
		t.Fatalf("use the link: %v %v at %v", err, response.Status, response.Request.URL)
	}
}

func TestMailLinkSignIn(t *testing.T) {
	server, browser, mails := testSite(t)
	response, _ := browser.Get(server.URL + "/cli")
	if response.Request.URL.Path != "/login" {
		t.Fatalf("/cli without a session went to %s", response.Request.URL)
	}
	signIn(t, server, browser, mails, " Ada@Example.com ")
	if mails.last(t).To != "ada@example.com" {
		t.Errorf("mail to %q", mails.last(t).To)
	}
	page := body(t, browser, server.URL+"/done")
	if !strings.Contains(page, "All set") {
		t.Errorf("done page: %s", page)
	}
	token := mustQuery(t, linkInMail.FindString(mails.last(t).Text), "token")
	response, _ = http.PostForm(server.URL+"/login/link", url.Values{"token": {token}})
	if response.StatusCode != http.StatusGone {
		t.Errorf("a used link: %s", response.Status)
	}
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/login", strings.NewReader("mail=ada%40example.com"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", "https://evil.example.com")
	if response, _ := http.DefaultClient.Do(request); response.StatusCode != http.StatusForbidden {
		t.Errorf("a form of another site: %s", response.Status)
	}
}

func TestMailLinkLimit(t *testing.T) {
	server, browser, _ := testSite(t)
	for i := range 4 {
		response, _ := browser.PostForm(server.URL+"/login", url.Values{"mail": {"ada@example.com"}})
		want := http.StatusOK
		if i == 3 {
			want = http.StatusTooManyRequests
		}
		if response.StatusCode != want {
			t.Errorf("link %d: %s", i+1, response.Status)
		}
	}
}

func TestCLILoginConnectReport(t *testing.T) {
	server, browser, mails := testSite(t)
	cli := http.DefaultClient

	var login struct{ Secret, Code, URL string }
	postJSON(t, cli, server.URL+"/api/cli/login", "", nil, http.StatusOK, &login)
	if !strings.HasPrefix(login.URL, server.URL+"/cli?code=") || len(login.Code) != 9 {
		t.Fatalf("login = %+v", login)
	}
	postJSON(t, cli, server.URL+"/api/cli/login/finish", "", map[string]string{"secret": login.Secret}, http.StatusAccepted, nil)

	response, _ := browser.Get(login.URL)
	if response.Request.URL.Path != "/login" || response.Request.URL.Query().Get("next") != "/cli?code="+login.Code {
		t.Fatalf("not signed in, /cli went to %s", response.Request.URL)
	}
	signIn(t, server, browser, mails, "ada@example.com")
	cliResp, err := browser.Get(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	cliPageBytes, err := io.ReadAll(cliResp.Body)
	cliResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if cache := cliResp.Header.Get("Cache-Control"); cache != "no-store" {
		t.Errorf("/cli Cache-Control = %q, want no-store", cache)
	}
	if !strings.Contains(string(cliPageBytes), login.Code) {
		t.Fatalf("the page does not show the code")
	}
	response, _ = browser.PostForm(server.URL+"/cli", url.Values{"code": {login.Code}})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("allow: %s", response.Status)
	}
	response.Body.Close()

	expiredGet, err := browser.Get(login.URL)
	if err != nil {
		t.Fatal(err)
	}
	expiredGetBody, _ := io.ReadAll(expiredGet.Body)
	expiredGet.Body.Close()
	if expiredGet.StatusCode != http.StatusGone {
		t.Errorf("GET used /cli = %s, want 410", expiredGet.Status)
	}
	if strings.Contains(string(expiredGetBody), "Sign in again") || strings.Contains(string(expiredGetBody), "/login?") || !strings.Contains(string(expiredGetBody), "cloud connect") {
		t.Errorf("GET used /cli body = %s", string(expiredGetBody))
	}

	expiredPost, err := browser.PostForm(server.URL+"/cli", url.Values{"code": {login.Code}})
	if err != nil {
		t.Fatal(err)
	}
	expiredPostBody, _ := io.ReadAll(expiredPost.Body)
	expiredPost.Body.Close()
	if expiredPost.StatusCode != http.StatusGone {
		t.Errorf("POST used /cli = %s, want 410", expiredPost.Status)
	}
	if strings.Contains(string(expiredPostBody), "Sign in again") || strings.Contains(string(expiredPostBody), "/login?") || !strings.Contains(string(expiredPostBody), "cloud connect") {
		t.Errorf("POST used /cli body = %s", string(expiredPostBody))
	}
	var session struct{ Token string }
	postJSON(t, cli, server.URL+"/api/cli/login/finish", "", map[string]string{"secret": login.Secret}, http.StatusOK, &session)
	postJSON(t, cli, server.URL+"/api/cli/login/finish", "", map[string]string{"secret": login.Secret}, http.StatusGone, nil)

	var connected struct{ URL, Token string }
	postJSON(t, cli, server.URL+"/api/cloud/servers", session.Token, map[string]string{"name": "prod"}, http.StatusOK, &connected)
	if connected.URL != server.URL || connected.Token == "" {
		t.Fatalf("connect = %+v", connected)
	}
	postJSON(t, cli, server.URL+"/api/cloud/servers", "wrong", map[string]string{"name": "prod"}, http.StatusUnauthorized, nil)

	good := map[string]any{"server": "prod", "version": "v1.0.0", "every_seconds": 60, "apps": []map[string]any{{"name": "shop", "deploy": 3, "running": true}}}
	postJSON(t, cli, server.URL+"/report", "wrong-token", good, http.StatusUnauthorized, nil)
	postJSON(t, cli, server.URL+"/report", connected.Token, map[string]any{"server": "web 1"}, http.StatusBadRequest, nil)
	postJSON(t, cli, server.URL+"/report", connected.Token, good, http.StatusNoContent, nil)

	var space struct {
		Mail, Plan string
		Servers    []struct {
			Name string
			OK   bool
			Apps int
		}
		Outages []struct {
			Server    string     `json:"server"`
			Domain    string     `json:"domain"`
			Reason    string     `json:"reason"`
			StartedAt time.Time  `json:"started_at"`
			EndedAt   *time.Time `json:"ended_at"`
			Active    bool       `json:"active"`
		} `json:"outages"`
	}
	getJSON(t, server.URL+"/api/cloud", session.Token, &space)
	if space.Mail != "ada@example.com" || !strings.HasPrefix(space.Plan, "Trial until") || len(space.Servers) != 1 || space.Servers[0].Apps != 1 || !space.Servers[0].OK {
		t.Errorf("moin cloud = %+v", space)
	}
	if space.Outages == nil || len(space.Outages) != 0 {
		t.Errorf("outages = %#v, want empty slice", space.Outages)
	}

	request, _ := http.NewRequest(http.MethodDelete, server.URL+"/api/cloud/servers/prod", nil)
	request.Header.Set("Authorization", "Bearer "+session.Token)
	if response, _ := cli.Do(request); response.StatusCode != http.StatusNoContent {
		t.Errorf("disconnect: %s", response.Status)
	}
	postJSON(t, cli, server.URL+"/report", connected.Token, good, http.StatusUnauthorized, nil)
}

func TestCLIWorkspaceOutages(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	appURL := "http://" + server.Listener.Addr().String()
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	store := service.NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.StartSession(space.OwnerID, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectServer(space.ID, "prod"); err != nil {
		t.Fatal(err)
	}
	startedOld := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	endedOld := startedOld.Add(15 * time.Minute)
	startedActive := startedOld.Add(time.Hour)
	for _, row := range []struct {
		server, app, domain, code, reason string
		started, ended                    int64
	}{
		{"prod", "", "", "", "", startedOld.Unix(), endedOld.Unix()},
		{"prod", "shop", "shop.example.com", "502", "bad gateway for shop.example.com", startedActive.Unix(), 0},
	} {
		if _, err := database.Exec(
			`INSERT INTO outages (workspace_id, server, app, domain, started, ended, code, reason) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			space.ID, row.server, row.app, row.domain, row.started, row.ended, row.code, row.reason,
		); err != nil {
			t.Fatal(err)
		}
	}
	mails := &outbox{}
	cloud := handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), mails), mails, service.NewGitHub("", "", "", ""), appURL, false)
	site := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: appURL}}, cloud)
	server.Config.Handler = site
	server.Start()
	t.Cleanup(server.Close)

	var got struct {
		Mail              string `json:"mail"`
		StorageBytes      int64  `json:"storage_bytes"`
		StorageLimitBytes int64  `json:"storage_limit_bytes"`
		KeepBackups       int    `json:"keep_backups"`
		Servers           []struct {
			Name     string `json:"name"`
			State    string `json:"state"`
			Reported string `json:"reported"`
		} `json:"servers"`
		Backups []struct {
			ID       string `json:"id"`
			Server   string `json:"server"`
			App      string `json:"app"`
			Database string `json:"database"`
			Size     int64  `json:"size"`
		} `json:"backups"`
		Outages []struct {
			Server    string     `json:"server"`
			Domain    string     `json:"domain"`
			Reason    string     `json:"reason"`
			StartedAt time.Time  `json:"started_at"`
			EndedAt   *time.Time `json:"ended_at"`
			Active    bool       `json:"active"`
		} `json:"outages"`
	}
	getJSON(t, server.URL+"/api/cloud", token, &got)
	if got.Mail != "ada@example.com" || len(got.Outages) != 2 {
		t.Fatalf("got = %+v", got)
	}
	if got.KeepBackups != 14 || got.StorageLimitBytes <= 0 || got.Backups == nil || len(got.Servers) != 1 {
		t.Errorf("cloud parity fields = %+v", got)
	}
	active := got.Outages[0]
	if active.Server != "prod" || active.Domain != "shop.example.com" || active.Reason != "bad gateway (502)" || !active.StartedAt.Equal(startedActive) || active.EndedAt != nil || !active.Active {
		t.Errorf("active outage = %+v", active)
	}
	ended := got.Outages[1]
	if ended.Server != "prod" || ended.Domain != "" || ended.Reason != "stopped reporting" || !ended.StartedAt.Equal(startedOld) || ended.EndedAt == nil || !ended.EndedAt.Equal(endedOld) || ended.Active {
		t.Errorf("ended outage = %+v", ended)
	}
}

func TestCLIWorkspaceDomainUptimeChecks(t *testing.T) {
	server := httptest.NewUnstartedServer(nil)
	appURL := "http://" + server.Listener.Addr().String()
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	store := service.NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.StartSession(space.OwnerID, "cli")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConnectServer(space.ID, "prod"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	upAt := now.Add(-2 * time.Minute)
	downAt := now.Add(-1 * time.Minute)
	rawReport := `{"server":"prod","version":"v1.0.0","every_seconds":60,"apps":[{"name":"shop","deploy":1,"running":true,"domains":["up.example.com","down.example.com","fresh.example.com"]}]}`
	if _, err := database.Exec(
		`INSERT INTO reports (workspace_id, server, report, received, silent) VALUES (?, 'prod', ?, ?, 0)`,
		space.ID, rawReport, now.Unix(),
	); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		domain, code, reason string
		down, statusCode     int
		visited              int64
	}{
		{"up.example.com", "", "", 0, http.StatusOK, upAt.Unix()},
		{"down.example.com", "status", "HTTP 502", 1, http.StatusBadGateway, downAt.Unix()},
		{"fresh.example.com", "", "", 0, 0, 0},
	} {
		if _, err := database.Exec(
			`INSERT INTO domains (workspace_id, domain, server, app, down, against, turning, since, code, reason, status_code, alerted, visited) VALUES (?, ?, 'prod', 'shop', ?, 0, 0, ?, ?, ?, ?, 0, ?)`,
			space.ID, row.domain, row.down, row.visited, row.code, row.reason, row.statusCode, row.visited,
		); err != nil {
			t.Fatal(err)
		}
	}
	mails := &outbox{}
	cloud := handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), mails), mails, service.NewGitHub("", "", "", ""), appURL, false)
	site := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: appURL}}, cloud)
	server.Config.Handler = site
	server.Start()
	t.Cleanup(server.Close)

	var got struct {
		Servers []struct {
			Name    string `json:"name"`
			Domains []struct {
				Name       string        `json:"name"`
				State      string        `json:"state"`
				OK         bool          `json:"ok"`
				CheckedAt  *time.Time    `json:"checked_at,omitempty"`
				Checked    string        `json:"checked,omitempty"`
				StatusCode int           `json:"status_code,omitempty"`
				Uptime     *model.Uptime `json:"uptime,omitempty"`
			} `json:"domains"`
		} `json:"servers"`
	}
	getJSON(t, server.URL+"/api/cloud", token, &got)
	if len(got.Servers) != 1 || len(got.Servers[0].Domains) != 3 {
		t.Fatalf("got = %+v", got)
	}
	up := got.Servers[0].Domains[0]
	if up.Name != "up.example.com" || !up.OK || up.State != "up" || up.StatusCode != http.StatusOK || up.CheckedAt == nil || !up.CheckedAt.Equal(upAt) || up.Checked == "" || up.Uptime == nil || up.Uptime.H24 != 100 {
		t.Errorf("up domain = %+v", up)
	}
	down := got.Servers[0].Domains[1]
	if down.Name != "down.example.com" || down.OK || !strings.HasPrefix(down.State, "down:") || down.StatusCode != http.StatusBadGateway || down.CheckedAt == nil || !down.CheckedAt.Equal(downAt) || down.Checked == "" {
		t.Errorf("down domain = %+v", down)
	}
	fresh := got.Servers[0].Domains[2]
	if fresh.Name != "fresh.example.com" || fresh.OK || fresh.State != "not visited yet" || fresh.StatusCode != 0 || fresh.CheckedAt != nil || fresh.Checked != "" {
		t.Errorf("fresh domain = %+v", fresh)
	}
}

func postJSON(t *testing.T, client *http.Client, address, token string, value any, want int, out any) {
	t.Helper()
	data, _ := json.Marshal(value)
	request, _ := http.NewRequest(http.MethodPost, address, strings.NewReader(string(data)))
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != want {
		t.Fatalf("POST %s = %s, want %d", address, response.Status, want)
	}
	if out != nil {
		if err := json.NewDecoder(response.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}

func getJSON(t *testing.T, address, token string, out any) {
	t.Helper()
	request, _ := http.NewRequest(http.MethodGet, address, nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %v %v", address, err, response.Status)
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(out); err != nil {
		t.Fatal(err)
	}
}

func body(t *testing.T, client *http.Client, address string) string {
	t.Helper()
	response, err := client.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	text, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func mustQuery(t *testing.T, link, key string) string {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Query().Get(key)
}

func TestDBErrorsReturnInternalServerError(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := service.NewStore(database)
	space, err := store.SignIn("ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	cliToken, err := store.StartSession(space.OwnerID, "cli")
	if err != nil {
		t.Fatal(err)
	}
	browserToken, err := store.StartSession(space.OwnerID, "browser")
	if err != nil {
		t.Fatal(err)
	}
	serverToken, err := store.ConnectServer(space.ID, "prod")
	if err != nil {
		t.Fatal(err)
	}
	secret, code, err := store.NewCLILogin()
	if err != nil {
		t.Fatal(err)
	}

	appURL := "https://cloud.moin.run"
	mails := &outbox{}
	cloud := handler.NewCloud(store, service.NewCloud(store, service.NewCounts(database), mails), mails, service.NewGitHub("", "", "", ""), appURL, false)
	site := New(&config.Config{RenderConfig: config.RenderConfig{AppURL: appURL}}, cloud)

	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	reportReq := httptest.NewRequest(http.MethodPost, appURL+"/report", strings.NewReader(`{"server":"prod","version":"v1.0.0","every_seconds":60}`))
	reportReq.Header.Set("Authorization", "Bearer "+serverToken)
	reportRec := httptest.NewRecorder()
	site.ServeHTTP(reportRec, reportReq)
	if reportRec.Code != http.StatusInternalServerError {
		t.Errorf("POST /report on closed db = %d (%q), want 500", reportRec.Code, reportRec.Body.String())
	}
	if strings.Contains(strings.ToLower(reportRec.Body.String()), "closed") || strings.Contains(strings.ToLower(reportRec.Body.String()), "sql") {
		t.Errorf("POST /report leaked internal db error: %q", reportRec.Body.String())
	}

	cliReq := httptest.NewRequest(http.MethodGet, appURL+"/api/cloud", nil)
	cliReq.Header.Set("Authorization", "Bearer "+cliToken)
	cliRec := httptest.NewRecorder()
	site.ServeHTTP(cliRec, cliReq)
	if cliRec.Code != http.StatusInternalServerError {
		t.Errorf("GET /api/cloud on closed db = %d, want 500", cliRec.Code)
	}

	pageReq := httptest.NewRequest(http.MethodGet, appURL+"/cli?code="+code, nil)
	pageReq.AddCookie(&http.Cookie{Name: "session", Value: browserToken})
	pageRec := httptest.NewRecorder()
	site.ServeHTTP(pageRec, pageReq)
	if pageRec.Code != http.StatusInternalServerError {
		t.Errorf("GET /cli on closed db = %d, want 500", pageRec.Code)
	}

	finishReq := httptest.NewRequest(http.MethodPost, appURL+"/api/cli/login/finish", strings.NewReader(`{"secret":"`+secret+`"}`))
	finishReq.Header.Set("Content-Type", "application/json")
	finishRec := httptest.NewRecorder()
	site.ServeHTTP(finishRec, finishReq)
	if finishRec.Code != http.StatusInternalServerError {
		t.Errorf("POST /api/cli/login/finish on closed db = %d, want 500", finishRec.Code)
	}
}
