package cli

import (
	"errors"
	"strings"
	"testing"
)

func FuzzAuditCallNeverLeaksSecretValues(f *testing.F) {
	seeds := []string{
		"hunter22_super_s3cret_tok",
		"p@ss=w0rd&token=xyz",
		"SELECT * FROM users WHERE password='s3cret'; DROP TABLE users;--",
		"https://s3.example.com/backup.age?X-Amz-Signature=deadbeef&X-Amz-Credential=akid",
		"example_api_token_51AbCdEfGhIjKlMnOpQrStUvWxYz",
		"example-auth-k123456CNTRL-secret",
		"line1\nline2\t--flag=val",
		"",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	const sentinel = "SECRET_SENTINEL_"

	f.Fuzz(func(t *testing.T, raw string) {
		secret := sentinel + raw
		errWithSecret := errors.New("operation failed with " + secret)

		cases := []struct {
			verb          string
			args          []string
			wantMutates   bool
			redactsErrors bool
		}{
			{"env", []string{"set", "shop", "API_KEY=" + secret}, true, true},
			{"env", []string{"set-file", "shop", secret}, true, true},
			{"env", []string{"rm", "shop", "API_KEY=" + secret}, true, true},
			{"password", []string{"set", "shop", "--user", "admin", secret}, true, true},
			{"bucket", []string{"set", secret}, true, true},
			{"bucket", []string{"key", "set", secret}, true, true},
			{"alerts", []string{"add", "https://hooks.example.com/" + secret}, true, true},
			{"registry", []string{"set", "ghcr.io", secret}, true, true},
			{"cloud", []string{"connect", secret}, true, true},
			{"cloud-restore", []string{"https://r2.example.com/backup.tar.gz?sig=" + secret}, true, true},
			{"restore", []string{"shop", "--to", "20261225T120000Z-123456", "--db", "main", "--from", "web-1", "--key-stdin", secret}, true, true},
			{"sql", []string{"shop", "--write", "--db", "main", "INSERT INTO secrets VALUES ('" + secret + "')"}, true, true},
			{"tailnet", []string{"up", secret}, true, true},
			{"secure", nil, true, true},
			{"secure", []string{"confirm"}, true, true},
			{"secure", []string{secret}, false, true},
			{"preview", []string{"set", "shop", "https://ada:" + secret + "@github.com/org/repo.git"}, true, false},
		}

		for _, tc := range cases {
			app, action, detail, mutates := auditCall(tc.verb, tc.args)
			if mutates != tc.wantMutates {
				t.Fatalf("%s %v: mutates = %v, want %v", tc.verb, tc.args, mutates, tc.wantMutates)
			}
			combined := app + "\x00" + action + "\x00" + detail
			if strings.Contains(combined, secret) || strings.Contains(combined, sentinel) {
				t.Fatalf("%s %v: secret leaked into auditCall (%q, %q, %q)", tc.verb, tc.args, app, action, detail)
			}
			if !tc.redactsErrors {
				continue
			}
			sanitized := auditError(tc.verb, errWithSecret)
			if sanitized == nil {
				t.Fatalf("%s: auditError returned nil for non-nil error", tc.verb)
			}
			msg := sanitized.Error()
			if msg != "failed" || strings.Contains(msg, secret) || strings.Contains(msg, sentinel) {
				t.Fatalf("%s: secret leaked into auditError: %q", tc.verb, msg)
			}
		}
	})
}

func TestAuditReadVerbsNeverMutate(t *testing.T) {
	reads := []struct {
		name string
		verb string
		args []string
	}{
		{"apps", "apps", nil},
		{"deploys", "deploys", []string{"shop"}},
		{"rollback-deploys", "rollback-deploys", []string{"shop"}},
		{"compose", "compose", []string{"shop"}},
		{"logs", "logs", []string{"shop", "--tail", "100"}},
		{"logs follow", "logs", []string{"shop", "--follow"}},
		{"top", "top", nil},
		{"history", "history", nil},
		{"history with flags", "history", []string{"--app", "shop", "--limit", "20"}},
		{"env list", "env", []string{"shop"}},
		{"env bare", "env", nil},
		{"domains list", "domains", []string{"shop"}},
		{"domains bare", "domains", nil},
		{"networks list", "networks", nil},
		{"keys list", "keys", nil},
		{"backups list", "backups", []string{"shop"}},
		{"bucket status", "bucket", nil},
		{"bucket check", "bucket", []string{"check"}},
		{"bucket key", "bucket", []string{"key"}},
		{"bucket key send", "bucket", []string{"key", "send", "shop", "--db", "main"}},
		{"alerts list", "alerts", nil},
		{"registry list", "registry", nil},
		{"registry pull", "registry", []string{"pull", "nginx:latest"}},
		{"registry digest", "registry", []string{"digest", "nginx:latest"}},
		{"cloud status", "cloud", nil},
		{"tailnet status", "tailnet", nil},
		{"password show", "password", []string{"show", "shop"}},
		{"follow show", "follow", []string{"show", "shop"}},
		{"follow check", "follow", []string{"check", "shop"}},
		{"preview show", "preview", []string{"show", "shop"}},
		{"preview check", "preview", []string{"check", "shop"}},
		{"schedule without flags", "schedule", []string{"shop"}},
		{"sql without write", "sql", []string{"shop"}},
		{"sql tables without write", "sql", []string{"shop", "--tables"}},
		{"sql db limit without write", "sql", []string{"shop", "--db", "main", "--limit", "50"}},
		{"exec", "exec", []string{"shop", "--", "ls"}},
	}

	for _, tc := range reads {
		t.Run(tc.name, func(t *testing.T) {
			app, action, detail, mutates := auditCall(tc.verb, tc.args)
			if mutates {
				t.Fatalf("%s %v: mutates = true (%q, %q, %q), want false", tc.verb, tc.args, app, action, detail)
			}
			if app != "" || action != "" || detail != "" {
				t.Fatalf("%s %v: non-empty audit fields (%q, %q, %q) for read verb", tc.verb, tc.args, app, action, detail)
			}
		})
	}
}
