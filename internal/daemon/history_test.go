package daemon

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
)

func TestParseSSHAuthFingerprint(t *testing.T) {
	logText := strings.Join([]string{
		"Failed publickey for root from 203.0.113.10 port 54321 ssh2: ED25519 SHA256:WRONG11111111111111111111111111111111111111",
		"Accepted publickey for root from 203.0.113.10 port 54321 ssh2: ED25519 SHA256:OLDER22222222222222222222222222222222222222",
		"Accepted publickey for root from 203.0.113.10 port 543210 ssh2: ED25519 SHA256:LONGERPORT333333333333333333333333333333333",
		"Accepted publickey for root from 203.0.113.10 port 54321 ssh2: ED25519 SHA256:NEWEST4444444444444444444444444444444444444",
		"Accepted publickey for ubuntu from 2001:db8::1 port 41234 ssh2: RSA (SHA256:IPV6PAREN5555555555555555555555555555555555)",
		"Accepted password for root from 203.0.113.10 port 54322 ssh2",
	}, "\n")

	if got := parseSSHAuthFingerprint(logText, "203.0.113.10", "54321"); got != "SHA256:NEWEST4444444444444444444444444444444444444" {
		t.Fatalf("ipv4 newest = %q", got)
	}
	if got := parseSSHAuthFingerprint(logText, "2001:db8::1", "41234"); got != "SHA256:IPV6PAREN5555555555555555555555555555555555" {
		t.Fatalf("ipv6 paren = %q", got)
	}
	if got := parseSSHAuthFingerprint(logText, "203.0.113.10", "5432"); got != "" {
		t.Fatalf("port prefix matched = %q", got)
	}
	if got := parseSSHAuthFingerprint(logText, "203.0.113.10", "54322"); got != "" {
		t.Fatalf("password line matched = %q", got)
	}
	if got := parseSSHAuthFingerprint(logText, "", "54321"); got != "" {
		t.Fatalf("empty ip matched = %q", got)
	}
}

func TestResolveActor(t *testing.T) {
	testKeys(t, keyA+" ada\n"+keyB+" bob\n")
	parsedA, err := PlainKey(keyA)
	if err != nil {
		t.Fatal(err)
	}
	parsedB, err := PlainKey(keyB)
	if err != nil {
		t.Fatal(err)
	}
	parsedC, err := PlainKey(keyC)
	if err != nil {
		t.Fatal(err)
	}

	origJournal := journalSSHLogs
	origFiles := authLogFiles
	t.Cleanup(func() {
		journalSSHLogs = origJournal
		authLogFiles = origFiles
	})
	journalSSHLogs = func(context.Context) string { return "" }
	authLogFiles = nil

	t.Run("no ssh env returns product name", func(t *testing.T) {
		t.Setenv("SSH_USER_AUTH", "")
		t.Setenv("SSH_CONNECTION", "")
		t.Setenv("SUDO_USER", "")
		if got := ResolveActor(context.Background()); got != build.Name {
			t.Fatalf("got %q, want %q", got, build.Name)
		}
	})

	t.Run("SSH_USER_AUTH matches named key", func(t *testing.T) {
		authFile := filepath.Join(t.TempDir(), "auth")
		if err := os.WriteFile(authFile, []byte("publickey "+keyA+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SSH_USER_AUTH", authFile)
		t.Setenv("SSH_CONNECTION", "")
		if got := ResolveActor(context.Background()); got != "ada" {
			t.Fatalf("got %q, want ada", got)
		}
	})

	t.Run("SSH_USER_AUTH unknown key returns short fingerprint", func(t *testing.T) {
		authFile := filepath.Join(t.TempDir(), "auth")
		if err := os.WriteFile(authFile, []byte("publickey "+keyC+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("SSH_USER_AUTH", authFile)
		t.Setenv("SSH_CONNECTION", "")
		want := shortFingerprint(parsedC.Fingerprint)
		if got := ResolveActor(context.Background()); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("SSH_CONNECTION matches journalctl log", func(t *testing.T) {
		t.Setenv("SSH_USER_AUTH", "")
		t.Setenv("SSH_CONNECTION", "203.0.113.5 55111 198.51.100.1 22")
		journalSSHLogs = func(context.Context) string {
			return "Accepted publickey for root from 203.0.113.5 port 55111 ssh2: ED25519 " + parsedB.Fingerprint + "\n"
		}
		if got := ResolveActor(context.Background()); got != "bob" {
			t.Fatalf("got %q, want bob", got)
		}
	})

	t.Run("SSH_CONNECTION falls back to auth log tail", func(t *testing.T) {
		t.Setenv("SSH_USER_AUTH", "")
		t.Setenv("SSH_CONNECTION", "203.0.113.6 55222 198.51.100.1 22")
		journalSSHLogs = func(context.Context) string { return "" }
		logPath := filepath.Join(t.TempDir(), "auth.log")
		padding := strings.Repeat("unrelated log line\n", 10000)
		line := "Accepted publickey for root from 203.0.113.6 port 55222 ssh2: ED25519 (" + parsedA.Fingerprint + ")\n"
		if err := os.WriteFile(logPath, []byte(padding+line), 0o600); err != nil {
			t.Fatal(err)
		}
		authLogFiles = []string{logPath}
		if got := ResolveActor(context.Background()); got != "ada" {
			t.Fatalf("got %q, want ada", got)
		}
	})

	t.Run("SSH_CONNECTION falls back to SUDO_USER then ssh", func(t *testing.T) {
		t.Setenv("SSH_USER_AUTH", "")
		t.Setenv("SSH_CONNECTION", "203.0.113.7 55333 198.51.100.1 22")
		t.Setenv("SUDO_USER", "ops")
		journalSSHLogs = func(context.Context) string { return "" }
		authLogFiles = nil
		if got := ResolveActor(context.Background()); got != "ops" {
			t.Fatalf("got %q, want ops", got)
		}
		t.Setenv("SUDO_USER", "")
		if got := ResolveActor(context.Background()); got != "ssh" {
			t.Fatalf("got %q, want ssh", got)
		}
	})
}

func TestRecordAndQueryHistory(t *testing.T) {
	dir := t.TempDir()

	empty, err := HistoryOnServer(dir, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty = %#v, want non-nil empty slice", empty)
	}

	RecordHistory(dir, "ada", "shop", "deploy", "", nil)
	RecordHistory(dir, "bob", "blog", "env set", "API_KEY", nil)
	RecordHistory(dir, "ada", "shop", "rollback", "to v2", errors.New("container failed"))

	all, err := HistoryOnServer(dir, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("len = %d, want 3", len(all))
	}
	if all[0].Action != "rollback" || all[0].OK || all[0].Error != "container failed" || all[0].Detail != "to v2" {
		t.Fatalf("newest = %+v", all[0])
	}
	if all[1].Action != "env set" || all[1].Who != "bob" || !all[1].OK || all[1].Detail != "API_KEY" {
		t.Fatalf("middle = %+v", all[1])
	}
	if all[2].Action != "deploy" || all[2].App != "shop" || !all[2].OK {
		t.Fatalf("oldest = %+v", all[2])
	}

	shopOnly, err := HistoryOnServer(dir, "shop", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(shopOnly) != 2 || shopOnly[0].App != "shop" || shopOnly[1].App != "shop" {
		t.Fatalf("shopOnly = %+v", shopOnly)
	}

	limited, err := HistoryOnServer(dir, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(limited) != 1 || limited[0].Action != "rollback" {
		t.Fatalf("limited = %+v", limited)
	}

	if _, err := HistoryOnServer(dir, "INVALID_APP", 10); err == nil {
		t.Fatal("invalid app filter should error")
	}
}

func TestRecordHistoryPrunesBeyondLimit(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().UTC().Add(-time.Hour)
	if err := changeState(dir, func(tx *sql.Tx) error {
		stmt, err := tx.Prepare(`INSERT INTO history (at, who, app, action, detail, ok, error) VALUES (?, ?, ?, ?, ?, 1, '')`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i := range historyMaxRows + 25 {
			if _, err := stmt.Exec(start.Add(time.Duration(i)*time.Millisecond), "ada", "shop", "deploy", ""); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	RecordHistory(dir, "bob", "shop", "restart", "latest", nil)

	db, err := openState(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM history`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != historyMaxRows {
		t.Fatalf("count = %d, want %d", count, historyMaxRows)
	}

	entries, err := HistoryOnServer(dir, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Detail != "latest" {
		t.Fatalf("newest = %+v", entries)
	}
}

func TestRecordHistoryBestEffortOnBadDir(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	RecordHistory(blocker, "ada", "shop", "deploy", "", nil)
}
