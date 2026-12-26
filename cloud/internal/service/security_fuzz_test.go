package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/protocol"
)

func FuzzStatusPageSlugValidation(f *testing.F) {
	seeds := []string{
		"acme",
		"my-app-1",
		"a",
		"status-2026",
		"",
		"-acme",
		"acme-",
		"ACME",
		"a b",
		"über",
		"café",
		"status-🚀",
		"аcme",
		"../admin",
		"../../etc/passwd",
		"..",
		"a/b",
		`a\b`,
		"/acme",
		"acme/",
		"acme?x=1",
		"acme#frag",
		"acme%2fadmin",
		"acme' OR '1'='1",
		"acme; DROP TABLE status_pages;--",
		"<script>alert(1)</script>",
		`"><img src=x onerror=alert(1)>`,
		"acme\x00",
		"acme\n",
		strings.Repeat("a", 64),
		"api",
		"login",
		"healthz",
		"s",
		"hb",
		"webhooks",
		"cli",
		"status",
		"assets",
		build.Name,
	}
	for _, seed := range seeds {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, slug string) {
		_, _, err := validateStatusPage(slug, "Status", []string{"app.example.com"})
		wantValid := protocol.ValidName(slug) && slug != build.Name && !reservedSlugs[slug]

		if wantValid && err != nil {
			t.Fatalf("valid slug %q rejected: %v", slug, err)
		}
		if !wantValid && !errors.Is(err, ErrInvalidStatusPage) {
			t.Fatalf("invalid slug %q: err = %v, want ErrInvalidStatusPage", slug, err)
		}
		if err != nil {
			return
		}
		if !isSafeStatusSlug(slug) {
			t.Fatalf("accepted unsafe slug %q", slug)
		}
	})
}

func isSafeStatusSlug(slug string) bool {
	if len(slug) == 0 || len(slug) > 63 {
		return false
	}
	if strings.ContainsAny(slug, `/\?#<>'"% `) {
		return false
	}
	if slug == build.Name || reservedSlugs[slug] {
		return false
	}
	for i := range len(slug) {
		c := slug[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return slug[0] != '-' && slug[len(slug)-1] != '-'
}

func FuzzPublicIncidentReason(f *testing.F) {
	seeds := []struct {
		code   string
		reason string
	}{
		{"", "dial tcp 203.0.113.42:443: connect: connection refused"},
		{"", "lookup internal-db.corp on 10.0.0.1:53: no such host"},
		{"", "tls: x509: certificate is valid for admin@example.com, not public.example.com"},
		{"", "dial tcp 10.0.0.1:443: i/o timeout"},
		{"", "context deadline exceeded contacting 203.0.113.42"},
		{"status", "HTTP 502 from 203.0.113.42 for secret.internal"},
		{"tls", "<script>alert(1)</script> owner@example.com"},
		{"timeout", "slow origin 10.0.0.1"},
		{"dns", "dns error for private-host.internal"},
		{"silent", "eu-secret-box stopped reporting"},
		{"", "<script>alert('xss')</script>"},
		{"", "HTTP 500 internal error for ada@example.com at 203.0.113.42"},
		{"other", "raw upstream leak 10.0.0.1 203.0.113.42"},
	}
	for _, s := range seeds {
		f.Add(s.code, s.reason)
	}

	allowed := map[string]bool{
		"HTTP 5xx":           true,
		"TLS error":          true,
		"timeout":            true,
		"DNS error":          true,
		"server unreachable": true,
		"unreachable":        true,
	}
	leaks := []string{
		"10.0.0.1",
		"203.0.113.42",
		"secret@example.com",
		"private-origin.internal",
		"<script",
	}

	f.Fuzz(func(t *testing.T, code, reason string) {
		got := publicIncidentReason(code, reason)
		if !allowed[got] {
			t.Fatalf("publicIncidentReason(%q, %q) = %q, not in safe allowlist", code, reason, got)
		}

		tainted := reason + " 10.0.0.1 203.0.113.42 secret@example.com private-origin.internal <script>alert(1)</script>"
		gotTainted := publicIncidentReason(code, tainted)
		if !allowed[gotTainted] {
			t.Fatalf("publicIncidentReason(%q, tainted) = %q, not in safe allowlist", code, gotTainted)
		}
		for _, leak := range leaks {
			if strings.Contains(strings.ToLower(gotTainted), strings.ToLower(leak)) {
				t.Fatalf("publicIncidentReason leaked %q in %q", leak, gotTainted)
			}
		}
	})
}

func TestDBBackupRejectsWrongKeyAndCorruptArchive(t *testing.T) {
	ctx := context.Background()
	s3 := newFakeS3(t)
	bucket := s3.bucket("cloud-db-bucket")

	dbPath := filepath.Join(t.TempDir(), "cloud.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	if _, err := NewStore(database).SignIn("ada@example.com"); err != nil {
		t.Fatal(err)
	}

	goodKey, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	wrongKey, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}

	backup, err := NewDBBackup(dbPath, bucket, goodKey.Recipient().String(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().UTC().Add(-5 * time.Minute)
	keyName, err := backup.BackupAt(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	validArchive, ok := s3.get("cloud-db-bucket", keyName)
	if !ok {
		t.Fatalf("uploaded archive %s missing", keyName)
	}

	check, err := RestoreCheckDBBackup(ctx, bucket, goodKey)
	if err != nil || check.Workspaces != 1 {
		t.Fatalf("baseline restore check = (%+v, %v), want 1 workspace", check, err)
	}

	wrongDest := filepath.Join(t.TempDir(), "wrong-key.db")
	if _, err := RestoreCheckDBBackup(ctx, bucket, wrongKey); err == nil {
		t.Fatal("restore check succeeded with wrong PQ key")
	}
	if _, err := RestoreDBBackup(ctx, bucket, wrongKey, wrongDest, true, true); err == nil {
		t.Fatal("restore succeeded with wrong PQ key")
	}
	assertNoFile(t, wrongDest)

	truncated := validArchive[:len(validArchive)/2]
	flipped := slices.Clone(validArchive)
	flipped[len(flipped)-10] ^= 0xff
	nonSQLite := encryptGzipPayload(t, goodKey.Recipient(), []byte("this is not a sqlite database"))

	corruptCases := []struct {
		name string
		data []byte
	}{
		{"truncated ciphertext", truncated},
		{"flipped ciphertext byte", flipped},
		{"non-sqlite payload", nonSQLite},
	}

	for _, tc := range corruptCases {
		s3.set("cloud-db-bucket", keyName, tc.data)

		dest := filepath.Join(t.TempDir(), "restored.db")
		if _, err := RestoreCheckDBBackup(ctx, bucket, goodKey); err == nil {
			t.Errorf("%s: restore check succeeded, want error", tc.name)
		}
		if _, err := RestoreDBBackup(ctx, bucket, goodKey, dest, true, true); err == nil {
			t.Errorf("%s: restore succeeded, want error", tc.name)
		}
		assertNoFile(t, dest)
	}
}

func encryptGzipPayload(t *testing.T, recipient age.Recipient, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc, err := age.Encrypt(&buf, recipient)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(enc)
	if _, err := gz.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func assertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed restore left file behind at %s: %v", path, err)
	}
}

func TestStatusPageNeverLeaksUnselectedDomainsOrServerNames(t *testing.T) {
	database := testDB(t)
	store := NewStore(database)
	cloud := NewCloud(store, NewCounts(database), &outbox{})

	space, err := store.SignIn("owner-private@example.com")
	if err != nil {
		t.Fatal(err)
	}
	tokenAlpha, err := store.ConnectServer(space.ID, "eu-prod-alpha")
	if err != nil {
		t.Fatal(err)
	}
	tokenBeta, err := store.ConnectServer(space.ID, "us-prod-beta")
	if err != nil {
		t.Fatal(err)
	}

	if err := cloud.Receive(tokenAlpha, report.Report{
		Server:       "eu-prod-alpha",
		Version:      "v1.0.0",
		EverySeconds: 60,
		Apps: []report.App{
			{Name: "shop-backend", Deploy: 4, Running: true, Domains: []string{"public-shop.example.com"}},
			{Name: "admin-panel", Deploy: 2, Running: true, Domains: []string{"internal-admin.example.com"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cloud.Receive(tokenBeta, report.Report{
		Server:       "us-prod-beta",
		Version:      "v1.0.0",
		EverySeconds: 60,
		Apps: []report.App{
			{Name: "secret-worker", Deploy: 7, Running: true, Domains: []string{"staging-api.example.com"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	w, err := cloud.of(space.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	w.mu.Lock()
	w.state.Domains["public-shop.example.com"].visited("", "", http.StatusOK, now)
	w.state.Domains["internal-admin.example.com"].visited("status", "HTTP 502 from 10.0.0.42", http.StatusBadGateway, now)
	w.state.Domains["staging-api.example.com"].visited("timeout", "dial tcp 203.0.113.99:443: i/o timeout", 0, now)
	w.state.addOutage(outage{
		Server:  "eu-prod-alpha",
		App:     "shop-backend",
		Domain:  "public-shop.example.com",
		Started: now.Add(-40 * time.Minute),
		Ended:   now.Add(-35 * time.Minute),
		Code:    "timeout",
		Reason:  "dial tcp 203.0.113.99:443: i/o timeout for ops-secret@example.com",
	}, now)
	w.state.addOutage(outage{
		Server:  "eu-prod-alpha",
		App:     "admin-panel",
		Domain:  "internal-admin.example.com",
		Started: now.Add(-30 * time.Minute),
		Ended:   now.Add(-20 * time.Minute),
		Code:    "status",
		Reason:  "HTTP 500 on 10.0.0.42",
	}, now)
	w.state.addOutage(outage{
		Server:  "us-prod-beta",
		App:     "secret-worker",
		Domain:  "staging-api.example.com",
		Started: now.Add(-15 * time.Minute),
		Code:    "dns",
		Reason:  "lookup staging-api.example.com on 10.0.0.42:53: no such host",
	}, now)
	w.state.addOutage(outage{
		Server:  "us-prod-beta",
		Started: now.Add(-2 * time.Hour),
		Ended:   now.Add(-90 * time.Minute),
		Code:    "silent",
		Reason:  "us-prod-beta stopped reporting",
	}, now)
	w.mu.Unlock()

	if _, err := store.PatchStatusPage(space.ID, "acme-public", StatusPagePatch{
		Title:   new("Acme Public Status"),
		Domains: new([]string{"public-shop.example.com"}),
		Enabled: new(true),
	}); err != nil {
		t.Fatal(err)
	}

	view, err := cloud.PublicStatus("acme-public")
	if err != nil {
		t.Fatal(err)
	}
	if !view.AllOK || view.AnyDown || len(view.Domains) != 1 || view.Domains[0].Name != "public-shop.example.com" {
		t.Fatalf("unexpected public view domains: %+v", view)
	}
	if len(view.Incidents) != 1 || view.Incidents[0].Domain != "public-shop.example.com" || view.Incidents[0].Reason != "timeout" {
		t.Fatalf("unexpected public view incidents: %+v", view.Incidents)
	}

	rawJSON, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	combined := string(rawJSON) + "\n" + fmt.Sprintf("%+v", view)
	secrets := []string{
		"eu-prod-alpha",
		"us-prod-beta",
		"shop-backend",
		"admin-panel",
		"secret-worker",
		"internal-admin.example.com",
		"staging-api.example.com",
		"owner-private@example.com",
		"ops-secret@example.com",
		"10.0.0.42",
		"203.0.113.99",
	}
	for _, secret := range secrets {
		if strings.Contains(combined, secret) {
			t.Errorf("PublicStatusView leaked %q: %s", secret, combined)
		}
	}
}
