package service

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/cloud/internal/db"
	"github.com/axadrn/moin/cloud/internal/model"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	return NewStore(database)
}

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
	if got, err := s.SessionWorkspace(token, "browser"); err != nil || got.ID != space.ID {
		t.Errorf("session = %+v, %v", got, err)
	}
	if _, err := s.SessionWorkspace("wrong", "browser"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a wrong token: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE sessions SET expires = ?`, time.Now().Add(-time.Second).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(token, "browser"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an old session: %v", err)
	}
	token, _ = s.StartSession(space.OwnerID, "cli")
	if err := s.EndSession(token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(token, "cli"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a session signed out: %v", err)
	}
}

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

func TestCLILogin(t *testing.T) {
	s := testStore(t)
	secret, code, err := s.NewCLILogin()
	if err != nil || !regexp.MustCompile(`^[B-Z]{4}-[B-Z]{4}$`).MatchString(code) || strings.ContainsAny(code, "AEIOUY") {
		t.Fatalf("code %q, %v", code, err)
	}
	if _, err := s.FinishCLILogin(secret); !errors.Is(err, ErrWaiting) {
		t.Fatalf("before the browser: %v", err)
	}
	if waiting, err := s.CLILoginWaits(code); err != nil || !waiting {
		t.Errorf("waits for active code = %v, %v", waiting, err)
	}
	if waiting, err := s.CLILoginWaits("BCDF-GHJK"); err != nil || waiting {
		t.Errorf("waits for missing code = %v, %v", waiting, err)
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
	if space, err := s.SessionWorkspace(token, "cli"); err != nil || space.Mail != "ada@example.com" {
		t.Errorf("session = %+v, %v", space, err)
	}
	if _, err := s.FinishCLILogin(secret); !errors.Is(err, ErrNotFound) {
		t.Errorf("handed out twice: %v", err)
	}
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CLILoginWaits(code); err == nil {
		t.Error("CLILoginWaits on closed db returned nil error")
	}
	if _, err := s.FinishCLILogin(secret); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("FinishCLILogin on closed db = %v, want real db error", err)
	}
}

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

func TestAlertsOn(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		w    model.Workspace
		want bool
	}{
		{model.Workspace{Status: "trial"}, true},
		{model.Workspace{Status: "trial", TrialEnds: now.Add(time.Hour)}, true},
		{model.Workspace{Status: "trial", TrialEnds: now.Add(-time.Hour)}, false},
		{model.Workspace{Status: "paid", TrialEnds: now.Add(-time.Hour)}, true},
		{model.Workspace{Status: "ended"}, false},
	} {
		if got := c.w.AlertsOn(now); got != c.want {
			t.Errorf("%+v: alerts on = %v", c.w, got)
		}
	}
}
