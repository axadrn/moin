package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/daemon"
)

func TestAuditCallNeverRecordsSecrets(t *testing.T) {
	const secret = "hunter22_super_s3cret_tok"

	mutating := []struct {
		verb       string
		args       []string
		wantApp    string
		wantAction string
		wantDetail string
	}{
		{"deploy", []string{"shop", "--message", secret, "--catalog", "plausible", "--domain", "stats.example.com"}, "shop", "deploy", "plausible stats.example.com"},
		{"deploy", []string{"shop", "--image", "ghcr.io/org/shop:v1", "--message", secret}, "shop", "deploy", "ghcr.io/org/shop:v1"},
		{"rollback", []string{"shop", "--to", "3"}, "shop", "rollback", "to v3"},
		{"restart", []string{"shop"}, "shop", "restart", ""},
		{"start", []string{"shop"}, "shop", "start", ""},
		{"stop", []string{"shop"}, "shop", "stop", ""},
		{"rm", []string{"shop"}, "shop", "rm", ""},
		{"update-app", []string{"shop", "--version", "2.15.1"}, "shop", "update-app", "2.15.1"},
		{"env", []string{"set", "shop", "API_KEY"}, "shop", "env set", "API_KEY"},
		{"env", []string{"set", "shop", "API_KEY=" + secret}, "shop", "env set", "API_KEY"},
		{"env", []string{"set-file", "shop"}, "shop", "env set-file", ""},
		{"env", []string{"rm", "shop", "API_KEY=" + secret}, "shop", "env rm", "API_KEY"},
		{"domains", []string{"add", "shop", "shop.example.com", "web"}, "shop", "domain add", "shop.example.com"},
		{"domains", []string{"rm", "shop", "shop.example.com"}, "shop", "domain rm", "shop.example.com"},
		{"networks", []string{"add", "shop", "shared"}, "shop", "network add", "shared"},
		{"networks", []string{"rm", "shop", "shared"}, "shop", "network rm", "shared"},
		{"password", []string{"set", "shop", "--user", "admin"}, "shop", "password set", "admin"},
		{"password", []string{"rm", "shop"}, "shop", "password rm", ""},
		{"follow", []string{"set", "shop"}, "shop", "follow set", ""},
		{"follow", []string{"rm", "shop"}, "shop", "follow rm", ""},
		{"preview", []string{"set", "shop"}, "shop", "preview add", ""},
		{"preview", []string{"rm", "shop"}, "shop", "preview rm", ""},
		{"backup", []string{"shop"}, "shop", "backup", ""},
		{"schedule", []string{"shop", "--every", "1h", "--keep", "7d"}, "shop", "schedule", "every 1h keep 7d"},
		{"schedule", []string{"--files", "on", "shop"}, "shop", "schedule", "files on"},
		{"schedule", []string{"shop", "--every", "1h", "--files", "off"}, "shop", "schedule", "every 1h files off"},
		{"restore", []string{"shop", "--to", "20261225T120000Z-123456", "--db", "main", "--from", "web-1", "--key-stdin"}, "shop", "restore", "to 20261225T120000Z-123456 db main from web-1"},
		{"cloud-restore", nil, "", "cloud-restore", ""},
		{"cloud-restore", []string{"shop"}, "shop", "cloud-restore", ""},
		{"cloud-restore", []string{"https://r2.example.com/?sig=" + secret}, "", "cloud-restore", ""},
		{"bucket", []string{"set"}, "", "bucket set", ""},
		{"bucket", []string{"key", "set"}, "", "bucket key set", ""},
		{"bucket", []string{"key", "confirm"}, "", "bucket key confirm", ""},
		{"bucket", []string{"key", "backup"}, "", "bucket key backup", ""},
		{"keys", []string{"set", "--name", "ada"}, "", "key add", "ada"},
		{"keys", []string{"rm", "ada"}, "", "key rm", "ada"},
		{"alerts", []string{"add"}, "", "alert add", ""},
		{"alerts", []string{"rm", "2"}, "", "alert rm", "2"},
		{"registry", []string{"set"}, "", "registry add", ""},
		{"registry", []string{"rm", "ghcr.io"}, "", "registry rm", "ghcr.io"},
		{"cloud", []string{"connect"}, "", "cloud connect", ""},
		{"cloud", []string{"disconnect"}, "", "cloud disconnect", ""},
		{"secure", nil, "", "secure", ""},
		{"secure", []string{"confirm"}, "", "secure confirm", ""},
		{"tailnet", []string{"up"}, "", "tailnet join", ""},
		{"sql", []string{"shop", "--write", "--db", "main"}, "shop", "sql write", "main"},
		{"setup", []string{"web-1"}, "", "setup", "web-1"},
	}

	for _, tc := range mutating {
		app, action, detail, mutates := auditCall(tc.verb, tc.args)
		if !mutates {
			t.Errorf("%s %v: mutates = false, want true", tc.verb, tc.args)
			continue
		}
		if app != tc.wantApp || action != tc.wantAction || detail != tc.wantDetail {
			t.Errorf("%s %v: got (%q, %q, %q), want (%q, %q, %q)", tc.verb, tc.args, app, action, detail, tc.wantApp, tc.wantAction, tc.wantDetail)
		}
		if strings.Contains(app+action+detail, secret) {
			t.Errorf("%s %v: secret leaked into (%q, %q, %q)", tc.verb, tc.args, app, action, detail)
		}
	}

	reads := []struct {
		verb string
		args []string
	}{
		{"apps", nil},
		{"deploys", []string{"shop"}},
		{"rollback-deploys", []string{"shop"}},
		{"compose", []string{"shop"}},
		{"logs", []string{"shop", "--tail", "100"}},
		{"exec", []string{"shop", "--", "env", "TOKEN=" + secret}},
		{"env", []string{"shop"}},
		{"domains", []string{"shop"}},
		{"networks", nil},
		{"keys", nil},
		{"backups", []string{"shop"}},
		{"schedule", []string{"shop"}},
		{"bucket", nil},
		{"bucket", []string{"check"}},
		{"bucket", []string{"key"}},
		{"bucket", []string{"key", "send", "shop", "--db", "main"}},
		{"alerts", nil},
		{"tailnet", nil},
		{"follow", []string{"show", "shop"}},
		{"follow", []string{"check", "shop"}},
		{"preview", []string{"show", "shop"}},
		{"preview", []string{"check", "shop"}},
		{"registry", nil},
		{"registry", []string{"pull", "nginx:latest"}},
		{"registry", []string{"digest", "nginx:latest"}},
		{"password", []string{"show", "shop"}},
		{"sql", []string{"shop", "--tables"}},
		{"sql", []string{"shop"}},
		{"registry", []string{"add"}},
		{"tailnet", []string{"join"}},
		{"history", []string{"--limit", "20"}},
	}

	for _, tc := range reads {
		app, action, detail, mutates := auditCall(tc.verb, tc.args)
		if mutates {
			t.Errorf("%s %v: mutates = true (%q, %q, %q), want false", tc.verb, tc.args, app, action, detail)
		}
	}
}

func TestOnServerHistory(t *testing.T) {
	dir := t.TempDir()
	daemon.RecordHistory(dir, "ada", "shop", "deploy", "v1", nil)
	daemon.RecordHistory(dir, "bob", "blog", "restart", "", nil)

	var out bytes.Buffer
	if err := onServerHistory(dir, []string{"--app", "shop", "--limit", "10"}, &out); err != nil {
		t.Fatal(err)
	}
	var entries []daemon.HistoryEntry
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Who != "ada" || entries[0].App != "shop" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestHistoryCommandMergesServersAndFormats(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := writeServers([]serverLine{
		{name: "web-1", target: "root@10.0.0.1"},
		{name: "web-2", target: "root@10.0.0.2"},
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	ans1, _ := json.Marshal([]daemon.HistoryEntry{
		{ID: 2, At: now.Add(-1 * time.Minute), Who: "ada", App: "shop", Action: "deploy", OK: true},
		{ID: 1, At: now.Add(-10 * time.Minute), Who: "bob", App: "shop", Action: "env set", Detail: "PORT", OK: true},
	})
	ans2, _ := json.Marshal([]daemon.HistoryEntry{
		{ID: 5, At: now.Add(-3 * time.Minute), Who: "carl", App: "api", Action: "rollback", Detail: "to v2", OK: false, Error: "health failed"},
	})

	binDir := t.TempDir()
	catPath, err := exec.LookPath("cat")
	if err != nil {
		t.Skip("no cat")
	}
	file1 := filepath.Join(binDir, "ans1.json")
	file2 := filepath.Join(binDir, "ans2.json")
	os.WriteFile(file1, ans1, 0o600)
	os.WriteFile(file2, ans2, 0o600)
	script := "#!/bin/sh\ncase \"$*\" in\n*10.0.0.1*) " + catPath + " " + file1 + " ;;\n*10.0.0.2*) " + catPath + " " + file2 + " ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(binDir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	var jsonOut bytes.Buffer
	call, err := parse(historyThing, historyThing.Actions[0], []string{"--limit", "2", "--json"}, strings.NewReader(""), &jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	if err := serverHistoryCommand(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	var got []serverHistoryEntry
	if err := json.Unmarshal(jsonOut.Bytes(), &got); err != nil {
		t.Fatalf("json: %v\n%s", err, jsonOut.String())
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2: %+v", len(got), got)
	}
	if got[0].Server != "web-1" || got[0].Who != "ada" || got[1].Server != "web-2" || got[1].Who != "carl" {
		t.Fatalf("merged order = %+v", got)
	}

	var textOut bytes.Buffer
	call, err = parse(historyThing, historyThing.Actions[0], nil, strings.NewReader(""), &textOut)
	if err != nil {
		t.Fatal(err)
	}
	if err := serverHistoryCommand(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	rendered := textOut.String()
	for _, want := range []string{"WHEN", "SERVER", "WHO", "APP", "ACTION", "RESULT", "DETAIL", "web-1", "web-2", "ada", "carl", "failed", "to v2 · health failed"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("table missing %q:\n%s", want, rendered)
		}
	}

	call, err = parse(historyThing, historyThing.Actions[0], []string{"--limit", "0"}, strings.NewReader(""), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if err := serverHistoryCommand(context.Background(), call); err == nil {
		t.Fatal("want error for --limit 0")
	}
}

func TestRecordOnServerAuditSanitizesAndCapsErrors(t *testing.T) {
	dir := t.TempDir()
	const secret = "s3cret_sql_or_webhook_token_999"

	secretVerbs := []struct {
		verb string
		args []string
	}{
		{"sql", []string{"shop", "--write", "--db", "main"}},
		{"env", []string{"set", "shop", "API_KEY"}},
		{"password", []string{"set", "shop", "--user", "admin"}},
		{"bucket", []string{"set"}},
		{"alerts", []string{"add"}},
		{"registry", []string{"set"}},
		{"cloud", []string{"connect"}},
		{"cloud-restore", nil},
		{"restore", []string{"shop", "--to", "20261225T120000Z-123456"}},
		{"tailnet", []string{"up"}},
		{"secure", nil},
	}

	for _, tc := range secretVerbs {
		recordOnServerAudit(context.Background(), dir, tc.verb, tc.args, errors.New("boom: SELECT '"+secret+"' https://hooks.example.com/"+secret))
	}

	longErr := strings.Repeat("x", 350)
	recordOnServerAudit(context.Background(), dir, "deploy", []string{"shop"}, errors.New(longErr))

	entries, err := daemon.HistoryOnServer(dir, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(secretVerbs)+1 {
		t.Fatalf("entries = %d, want %d", len(entries), len(secretVerbs)+1)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Error, secret) {
			t.Fatalf("secret leaked into history error for %q: %q", entry.Action, entry.Error)
		}
		if entry.Action == "deploy" {
			if len([]rune(entry.Error)) != auditErrorLimit {
				t.Fatalf("deploy error len = %d, want %d", len([]rune(entry.Error)), auditErrorLimit)
			}
			continue
		}
		if entry.OK || entry.Error != "failed" {
			t.Fatalf("%q: got ok=%v error=%q, want ok=false error=%q", entry.Action, entry.OK, entry.Error, "failed")
		}
	}
}

func TestCloudRestoreAuditRecordsAppName(t *testing.T) {
	dir := t.TempDir()
	recordOnServerAudit(context.Background(), dir, "cloud-restore", []string{"shop"}, nil)

	entries, err := daemon.HistoryOnServer(dir, "shop", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].App != "shop" || entries[0].Action != "cloud-restore" || !entries[0].OK {
		t.Fatalf("history --app shop = %+v, want 1 cloud-restore entry for shop", entries)
	}
	other, err := daemon.HistoryOnServer(dir, "blog", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("history --app blog = %+v, want empty", other)
	}

	var out bytes.Buffer
	if err := onServerCloudRestore(context.Background(), dir, nil, strings.NewReader(`{"app":"shop"}`), &out); err == nil {
		t.Fatal("want usage error when cloud-restore omits app arg")
	}
	if err := onServerCloudRestore(context.Background(), dir, []string{"shop"}, strings.NewReader(`{"app":"other"}`), &out); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("mismatched app err = %v, want mismatch error", err)
	}
}
