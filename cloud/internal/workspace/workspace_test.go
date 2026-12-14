package workspace

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/internal/watcher"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := watcher.MakeTables(database); err != nil {
		database.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return NewStore(database)
}

// The first sign-in makes the workspace; the mail is trimmed and lowercase.
func TestSignIn(t *testing.T) {
	s := testStore(t)
	first, err := s.SignIn(" Ada@Example.com")
	if err != nil || first.OwnerID == "" || first.Mail != "ada@example.com" || first.Status != "trial" || !first.TrialEnds.IsZero() {
		t.Fatalf("first = %+v, %v", first, err)
	}
	again, err := s.SignIn("ada@example.com")
	if err != nil || again.ID != first.ID || again.OwnerID != first.OwnerID {
		t.Fatalf("again = %+v, %v", again, err)
	}
	for _, bad := range []string{"", "ada", "Ada <ada@example.com>", "ada@example.com, bob@example.com"} {
		if _, err := s.SignIn(bad); err == nil {
			t.Errorf("signed in %q", bad)
		}
	}
}

// Only the hash of a token is stored; a session ends when it is signed out.
func TestSessions(t *testing.T) {
	s := testStore(t)
	space, _ := s.SignIn("ada@example.com")
	token, err := s.StartSession(space.OwnerID, "browser")
	if err != nil || len(token) < 26 {
		t.Fatalf("token %q, %v", token, err)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT token_hash FROM sessions`).Scan(&stored); err != nil || stored == token || stored != hash(token) {
		t.Errorf("stored %q for token %q", stored, token)
	}
	if got, err := s.SessionWorkspace(token); err != nil || got.ID != space.ID {
		t.Errorf("session = %+v, %v", got, err)
	}
	if _, err := s.SessionWorkspace("wrong"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a wrong token: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE sessions SET expires = ?`, time.Now().Add(-time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(token); !errors.Is(err, ErrNotFound) {
		t.Errorf("an old session: %v", err)
	}
	token, _ = s.StartSession(space.OwnerID, "cli")
	if err := s.EndSession(token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(token); !errors.Is(err, ErrNotFound) {
		t.Errorf("a session signed out: %v", err)
	}
}

// A mail link works once and not after 15 minutes.
func TestMailLink(t *testing.T) {
	s := testStore(t)
	token, err := s.NewMailLink("Ada@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if mail, err := s.UseMailLink(token); err != nil || mail != "ada@example.com" {
		t.Fatalf("mail %q, %v", mail, err)
	}
	if _, err := s.UseMailLink(token); !errors.Is(err, ErrNotFound) {
		t.Errorf("used twice: %v", err)
	}
	token, _ = s.NewMailLink("ada@example.com")
	if _, err := s.db.Exec(`UPDATE logins SET expires = ?`, time.Now().Add(-time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UseMailLink(token); !errors.Is(err, ErrNotFound) {
		t.Errorf("an old link: %v", err)
	}
}

// A CLI login waits for a browser, then hands its session out once.
func TestCLILogin(t *testing.T) {
	s := testStore(t)
	secret, code, err := s.NewCLILogin()
	if err != nil || !regexp.MustCompile(`^[B-Z]{4}-[B-Z]{4}$`).MatchString(code) || strings.ContainsAny(code, "AEIOUY") {
		t.Fatalf("code %q, %v", code, err)
	}
	if _, err := s.FinishCLILogin(secret); !errors.Is(err, ErrWaiting) {
		t.Fatalf("before the browser: %v", err)
	}
	if !s.CLILoginWaits(code) || s.CLILoginWaits("BCDF-GHJK") {
		t.Error("waits says wrong")
	}
	if err := s.AllowCLILogin(code, "ada@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.AllowCLILogin(code, "eve@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("allowed twice: %v", err)
	}
	token, err := s.FinishCLILogin(secret)
	if err != nil {
		t.Fatal(err)
	}
	if space, err := s.SessionWorkspace(token); err != nil || space.Mail != "ada@example.com" {
		t.Errorf("session = %+v, %v", space, err)
	}
	if _, err := s.FinishCLILogin(secret); !errors.Is(err, ErrNotFound) {
		t.Errorf("handed out twice: %v", err)
	}
}

// A server connected again gets a new token; the old one stops working.
func TestServers(t *testing.T) {
	s := testStore(t)
	space, _ := s.SignIn("ada@example.com")
	first, err := s.ConnectServer(space.ID, "prod")
	if err != nil {
		t.Fatal(err)
	}
	second, _ := s.ConnectServer(space.ID, "prod")
	if _, _, err := s.ServerByToken(first); !errors.Is(err, ErrNotFound) {
		t.Errorf("the old token: %v", err)
	}
	if id, name, err := s.ServerByToken(second); err != nil || id != space.ID || name != "prod" {
		t.Errorf("server = %s %s, %v", id, name, err)
	}
	if names, _ := s.ServerNames(space.ID); len(names) != 1 {
		t.Errorf("names = %v", names)
	}
	if err := s.DisconnectServer(space.ID, "prod"); err != nil {
		t.Fatal(err)
	}
	if err := s.DisconnectServer(space.ID, "prod"); !errors.Is(err, ErrNotFound) {
		t.Errorf("disconnected twice: %v", err)
	}
}

// Deleting a workspace takes its sessions, servers, watcher rows and logins with it.
func TestDeleteWorkspace(t *testing.T) {
	s := testStore(t)
	space, _ := s.SignIn("ada@example.com")
	other, _ := s.SignIn("bob@example.com")
	session, _ := s.StartSession(space.OwnerID, "browser")
	token, _ := s.ConnectServer(space.ID, "prod")
	if _, err := s.NewMailLink("ada@example.com"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{space.ID, other.ID} {
		for _, query := range []string{
			`INSERT INTO reports (workspace_id, server, report, received, silent) VALUES (?, 'prod', '{}', 100, 0)`,
			`INSERT INTO domains (workspace_id, domain, server, app, down, against, turning, since, reason, alerted, visited) VALUES (?, 'shop.example.com', 'prod', 'shop', 0, 0, 0, 100, '', 0, 100)`,
			`INSERT INTO outages (workspace_id, server, app, domain, started, ended, reason) VALUES (?, 'prod', '', '', 100, 0, '')`,
		} {
			if _, err := s.db.Exec(query, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.DeleteWorkspace(space.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(session); !errors.Is(err, ErrNotFound) {
		t.Errorf("session: %v", err)
	}
	if _, _, err := s.ServerByToken(token); !errors.Is(err, ErrNotFound) {
		t.Errorf("server: %v", err)
	}
	var logins int
	if err := s.db.QueryRow(`SELECT count(*) FROM logins`).Scan(&logins); err != nil || logins != 0 {
		t.Errorf("logins left: %d, %v", logins, err)
	}
	for _, table := range []string{"reports", "domains", "outages"} {
		var left int
		if err := s.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE workspace_id = ?`, space.ID).Scan(&left); err != nil || left != 0 {
			t.Errorf("%s left for deleted workspace: %d, %v", table, left, err)
		}
		if err := s.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE workspace_id = ?`, other.ID).Scan(&left); err != nil || left != 1 {
			t.Errorf("%s for other workspace: %d, %v", table, left, err)
		}
	}
	for _, table := range []string{"users", "subscriptions"} {
		var left int
		if err := s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&left); err != nil || left != 1 {
			t.Errorf("%s left: %d, %v", table, left, err)
		}
	}
	if err := s.DeleteWorkspace(space.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
}

// A new workspace gets 30 days from its start; an early backer keeps the
// free year of the offer.
func TestStartTrial(t *testing.T) {
	s := testStore(t)
	start := time.Unix(1_800_000_000, 0)
	ada, _ := s.SignIn("ada@example.com")
	backer, _ := s.SignIn("bob@example.com")
	if _, err := s.db.Exec(`UPDATE subscriptions SET trial_days = 365 WHERE workspace_id = ?`, backer.ID); err != nil {
		t.Fatal(err)
	}
	for space, days := range map[string]int{ada.ID: 30, backer.ID: 365} {
		if err := s.StartTrial(space, start); err != nil {
			t.Fatal(err)
		}
		// The second report starts nothing again.
		if err := s.StartTrial(space, start.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		got, _ := s.Workspace(space)
		if got.TrialDays != days || !got.TrialEnds.Equal(start.Add(time.Duration(days)*24*time.Hour)) {
			t.Errorf("%s: %d days, ends %v, want %d", got.Mail, got.TrialDays, got.TrialEnds, days)
		}
	}
}

// Alerts go out while paid and during the trial, not after it.
func TestAlertsOn(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		w    Workspace
		want bool
	}{
		{Workspace{Status: "trial"}, true},
		{Workspace{Status: "trial", TrialEnds: now.Add(time.Hour)}, true},
		{Workspace{Status: "trial", TrialEnds: now.Add(-time.Hour)}, false},
		{Workspace{Status: "paid", TrialEnds: now.Add(-time.Hour)}, true},
		{Workspace{Status: "ended"}, false},
	} {
		if got := c.w.AlertsOn(now); got != c.want {
			t.Errorf("%+v: alerts on = %v", c.w, got)
		}
	}
}

// Copies are taken when paid or while the trial runs.
func TestCopiesOn(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		w    Workspace
		want bool
	}{
		{Workspace{Status: "trial", TrialDays: 30}, true},
		{Workspace{Status: "trial", TrialDays: 30, TrialEnds: now.Add(-time.Hour)}, false},
		{Workspace{Status: "trial", TrialDays: 365}, true},
		{Workspace{Status: "trial", TrialDays: 365, TrialEnds: now.Add(time.Hour)}, true},
		{Workspace{Status: "trial", TrialDays: 365, TrialEnds: now.Add(-time.Hour)}, false},
		{Workspace{Status: "paid", TrialDays: 30}, true},
		{Workspace{Status: "ended", TrialDays: 365}, false},
	} {
		if got := c.w.CopiesOn(now); got != c.want {
			t.Errorf("%+v: copies on = %v", c.w, got)
		}
	}
}
