package service

import (
	"errors"
	"testing"
	"time"
)

func TestSessionList(t *testing.T) {
	s := testStore(t)
	space, _ := s.SignIn("ada@example.com")
	other, _ := s.SignIn("grace@example.com")
	browser, _ := s.StartSession(space.OwnerID, "browser")
	cli, _ := s.StartSession(space.OwnerID, "cli")
	stranger, _ := s.StartSession(other.OwnerID, "browser")
	if _, err := s.db.Exec(`UPDATE sessions SET last_used = ? WHERE user_id = ?`, time.Now().Add(-time.Hour).Unix(), space.OwnerID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(browser, "cli"); !errors.Is(err, ErrNotFound) {
		t.Errorf("browser token accepted as cli: %v", err)
	}
	if _, err := s.SessionWorkspace(cli, "browser"); !errors.Is(err, ErrNotFound) {
		t.Errorf("cli token accepted as browser: %v", err)
	}
	if _, err := s.SessionWorkspace(browser, "browser"); err != nil {
		t.Fatal(err)
	}
	sessions, err := s.Sessions(space.OwnerID, browser)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %+v, %v", sessions, err)
	}
	if first := sessions[0]; first.Kind != "browser" || !first.This || time.Since(first.LastUsed) > time.Minute || first.Created.IsZero() {
		t.Errorf("the browser that was just used is not first: %+v", sessions)
	}
	if sessions[1].Kind != "cli" || sessions[1].This {
		t.Errorf("the CLI: %+v", sessions[1])
	}
	if err := s.EndSessionOf(other.OwnerID, sessions[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(cli, "cli"); err != nil {
		t.Errorf("another user signed the CLI out: %v", err)
	}
	if err := s.EndSessionOf(space.OwnerID, sessions[1].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(cli, "cli"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the CLI signed out: %v", err)
	}
	if err := s.EndSessions(space.OwnerID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(browser, "browser"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the browser after sign out everywhere: %v", err)
	}
	if _, err := s.SessionWorkspace(stranger, "browser"); err != nil {
		t.Errorf("another user's session: %v", err)
	}
}
