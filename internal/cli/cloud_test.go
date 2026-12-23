package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
)

func TestCloudSession(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MOIN_CLOUD_URL", "http://localhost:8090/")
	if _, err := loadCloudSession(); !errors.Is(err, errNotSignedIn) {
		t.Fatalf("before login: %v", err)
	}
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	file, _ := cloudSessionFile()
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 || filepath.Base(file) != "cloud.json" {
		t.Fatalf("session file: %v %v", info.Mode(), err)
	}
	if session, err := loadCloudSession(); err != nil || session.Token != "secret" || session.URL != "http://localhost:8090" {
		t.Fatalf("session = %+v, %v", session, err)
	}
	t.Setenv("MOIN_CLOUD_URL", "")
	if _, err := loadCloudSession(); !errors.Is(err, errNotSignedIn) {
		t.Errorf("a session of another moin cloud: %v", err)
	}
	if backups := inCloud(context.Background(), "prod", "", "shop", io.Discard); backups != nil {
		t.Errorf("a computer that is not signed in lists backups of moin cloud: %+v", backups)
	}
}

func TestCloudLogout(t *testing.T) {
	ended := ""
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/cli/logout" {
			http.NotFound(w, r)
			return
		}
		ended = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer cloud.Close()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MOIN_CLOUD_URL", cloud.URL)
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"cloud", "logout"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if ended != "Bearer secret" {
		t.Errorf("moin cloud got %q", ended)
	}
	if _, err := loadCloudSession(); !errors.Is(err, errNotSignedIn) {
		t.Errorf("the session is still on this computer: %v", err)
	}

	cloud.Close()
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run(context.Background(), []string{"cloud", "logout"}, nil, &out); err != nil || strings.Contains(out.String(), "/cloud/settings") || !strings.Contains(out.String(), "cloud logout") || !strings.Contains(out.String(), "support") {
		t.Errorf("moin cloud away: %q, %v", out.String(), err)
	}
	if _, err := loadCloudSession(); !errors.Is(err, errNotSignedIn) {
		t.Errorf("moin cloud away, the session is still on this computer: %v", err)
	}
}

func TestCloudDisconnectRemovedServer(t *testing.T) {
	runs := fakeSSH(t, "")
	var deleted []string
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/cloud":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"servers":[{"name":"prod"},{"name":"gone-web"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/cloud/servers/gone-web":
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/cloud/servers/missing":
			w.WriteHeader(http.StatusNotFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer cloud.Close()
	t.Setenv("MOIN_CLOUD_URL", cloud.URL)
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run(context.Background(), []string{"cloud", "disconnect", "--server", "gone-web", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("disconnect removed server: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != "/api/cloud/servers/gone-web" {
		t.Errorf("deleted = %v, want [/api/cloud/servers/gone-web]", deleted)
	}
	if _, err := os.Stat(runs); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected SSH to be skipped for non-local server, stat err = %v", err)
	}
	if !strings.Contains(out.String(), "gone-web no longer reports to "+cloudName) {
		t.Errorf("output = %q", out.String())
	}

	out.Reset()
	err := run(context.Background(), []string{"cloud", "disconnect", "--server", "missing", "--yes"}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "missing is not in "+cloudName) {
		t.Errorf("disconnect unknown server: err = %v", err)
	}
	if _, err := os.Stat(runs); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected SSH to be skipped for unknown server, stat err = %v", err)
	}

	out.Reset()
	err = run(context.Background(), []string{"cloud", "disconnect", "--yes"}, strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("missing --server: expected error")
	}
	for _, want := range []string{"--server", "prod", "gone-web"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing --server error %q does not contain %q", err.Error(), want)
		}
	}
	if strings.Count(err.Error(), "prod") != 1 {
		t.Errorf("missing --server error duplicated prod: %q", err.Error())
	}
}

func TestCloudDisconnectUnreachableLocalServer(t *testing.T) {
	testComputer(t)
	dir := t.TempDir()
	fake := "#!/bin/sh\nexit 255\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/api/cloud/servers/prod" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer cloud.Close()
	t.Setenv("MOIN_CLOUD_URL", cloud.URL)
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run(context.Background(), []string{"cloud", "disconnect", "--server", "prod", "--yes"}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("disconnect unreachable local server: %v", err)
	}
	if !strings.Contains(out.String(), "was not reached over SSH") || !strings.Contains(out.String(), "prod no longer reports to "+cloudName) {
		t.Errorf("output = %q", out.String())
	}
}

func TestCloudBilling(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	auth := ""
	answer := `{"url":"https://billing.stripe.test/p/cus_1"}`
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/cloud/billing" {
			http.NotFound(w, r)
			return
		}
		auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	defer cloud.Close()
	t.Setenv("MOIN_CLOUD_URL", cloud.URL)

	var out bytes.Buffer
	if err := run(context.Background(), []string{"cloud", "billing", "--no-open"}, nil, &out); !errors.Is(err, errNotSignedIn) {
		t.Fatalf("before login: %v", err)
	}
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"cloud", "billing", "--no-open"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer secret" {
		t.Errorf("authorization = %q", auth)
	}
	if got := strings.TrimSpace(out.String()); got != "https://billing.stripe.test/p/cus_1" {
		t.Errorf("output = %q", got)
	}

	out.Reset()
	if err := run(context.Background(), []string{"cloud", "billing", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "{\n  \"url\": \"https://billing.stripe.test/p/cus_1\"\n}" {
		t.Errorf("json output = %q", got)
	}

	answer = `{"url":"javascript:alert(1)"}`
	if err := run(context.Background(), []string{"cloud", "billing", "--no-open"}, nil, &out); err == nil {
		t.Error("expected error for invalid billing URL")
	}

	if err := run(context.Background(), []string{"cloud", "billing", "extra"}, nil, &out); err == nil {
		t.Error("expected error for extra argument")
	}
}

func TestCloudListOutages(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	startedActive := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Second)
	startedOld := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	endedOld := startedOld.Add(5 * time.Minute)
	payload := struct {
		Mail    string `json:"mail"`
		Status  string `json:"status"`
		Plan    string `json:"plan"`
		Servers []struct {
			Name string `json:"name"`
		} `json:"servers"`
		Outages []cloudOutage `json:"outages"`
	}{
		Mail:   "ada@example.com",
		Status: "trial",
		Plan:   "Trial until tomorrow",
		Outages: []cloudOutage{
			{Server: "prod", Domain: "shop.example.com", Reason: "bad gateway (502)", StartedAt: startedActive, Active: true},
			{Server: "old-web", Reason: "stopped reporting", StartedAt: startedOld, EndedAt: &endedOld, Active: false},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	body := raw
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/cloud" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer cloud.Close()
	t.Setenv("MOIN_CLOUD_URL", cloud.URL)
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := run(context.Background(), []string{"cloud", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Cloud struct {
			Outages []cloudOutage `json:"outages"`
		} `json:"cloud"`
	}
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Cloud.Outages) != 2 {
		t.Fatalf("outages = %+v", decoded.Cloud.Outages)
	}
	if decoded.Cloud.Outages[0].Domain != "shop.example.com" || decoded.Cloud.Outages[0].Reason != "bad gateway (502)" || !decoded.Cloud.Outages[0].Active || !decoded.Cloud.Outages[0].StartedAt.Equal(startedActive) || decoded.Cloud.Outages[0].EndedAt != nil {
		t.Errorf("active outage = %+v", decoded.Cloud.Outages[0])
	}
	if decoded.Cloud.Outages[1].Server != "old-web" || decoded.Cloud.Outages[1].Active || decoded.Cloud.Outages[1].EndedAt == nil || !decoded.Cloud.Outages[1].EndedAt.Equal(endedOld) {
		t.Errorf("ended outage = %+v", decoded.Cloud.Outages[1])
	}

	out.Reset()
	if err := run(context.Background(), []string{"cloud"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "shop.example.com (prod)") || !strings.Contains(text, "bad gateway (502)") {
		t.Errorf("human output missing active outage: %q", text)
	}
	if strings.Contains(text, "old-web") {
		t.Errorf("human output printed ended outage: %q", text)
	}

	body = []byte(`{"mail":"ada@example.com","status":"trial","plan":"Trial"}`)
	out.Reset()
	if err := run(context.Background(), []string{"cloud", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"outages": []`) {
		t.Errorf("expected empty outages array, got: %s", out.String())
	}
}

func TestCloudCallSanitizesHTMLErrors(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		contentType string
		body        string
		want        string
	}{
		{"404 html header", http.StatusNotFound, "text/html; charset=utf-8", "Not found", cloudName + " answered HTTP 404 (update " + cloudName + " if this command is new)"},
		{"404 doctype body", http.StatusNotFound, "text/plain", "  <!DOCTYPE html><html><body>404</body></html>", cloudName + " answered HTTP 404 (update " + cloudName + " if this command is new)"},
		{"502 html tag", http.StatusBadGateway, "", "<HTML><body>Bad gateway</body></HTML>", cloudName + " answered HTTP 502"},
		{"500 html header", http.StatusInternalServerError, "TEXT/HTML", "boom", cloudName + " answered HTTP 500"},
		{"400 plain text", http.StatusBadRequest, "text/plain", "bad input", cloudName + " answered HTTP 400: bad input"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if c.contentType != "" {
					w.Header().Set("Content-Type", c.contentType)
				}
				w.WriteHeader(c.status)
				_, _ = w.Write([]byte(c.body))
			}))
			defer srv.Close()
			session := cloudSession{URL: srv.URL, Token: "secret"}
			_, err := session.call(context.Background(), http.MethodGet, "/api/cloud", nil, nil)
			if err == nil || err.Error() != c.want {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestCloudListDomainUptimeFields(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	checkedAt := time.Date(2026, 12, 23, 19, 40, 0, 0, time.UTC)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/cloud" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"mail":   "ada@example.com",
			"status": "trial",
			"plan":   "Trial",
			"servers": []map[string]any{
				{
					"name": "prod",
					"ok":   false,
					"domains": []map[string]any{
						{"name": "up.example.com", "state": "up", "ok": true, "checked_at": checkedAt, "checked": "2m ago", "status_code": 200},
						{"name": "down.example.com", "state": "down: HTTP 502 (status)", "ok": false, "checked_at": checkedAt, "checked": "2m ago", "status_code": 502},
						{"name": "fresh.example.com", "state": "not visited yet", "ok": false},
					},
				},
			},
		})
	}))
	defer cloud.Close()
	t.Setenv("MOIN_CLOUD_URL", cloud.URL)
	if err := saveCloudSession(cloudSession{URL: build.CloudURL(), Token: "secret"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"cloud", "--json"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Cloud struct {
			Servers []struct {
				Domains []cloudDomain `json:"domains"`
			} `json:"servers"`
		} `json:"cloud"`
	}
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	domains := decoded.Cloud.Servers[0].Domains
	if len(domains) != 3 {
		t.Fatalf("domains = %+v", domains)
	}
	if domains[0].CheckedAt == nil || !domains[0].CheckedAt.Equal(checkedAt) || domains[0].Checked != "2m ago" || domains[0].StatusCode != 200 {
		t.Errorf("up domain = %+v", domains[0])
	}
	if domains[1].CheckedAt == nil || !domains[1].CheckedAt.Equal(checkedAt) || domains[1].Checked != "2m ago" || domains[1].StatusCode != 502 {
		t.Errorf("down domain = %+v", domains[1])
	}
	if domains[2].CheckedAt != nil || domains[2].Checked != "" || domains[2].StatusCode != 0 {
		t.Errorf("fresh domain = %+v", domains[2])
	}
}
