package service

import (
	"errors"
	"testing"
)

func TestSessionKindIsolation(t *testing.T) {
	s := testStore(t)
	space, _ := s.SignIn("ada@example.com")
	browser, _ := s.StartSession(space.OwnerID, "browser")
	cli, _ := s.StartSession(space.OwnerID, "cli")
	if _, err := s.SessionWorkspace(browser, "cli"); !errors.Is(err, ErrNotFound) {
		t.Errorf("browser token accepted as cli: %v", err)
	}
	if _, err := s.SessionWorkspace(cli, "browser"); !errors.Is(err, ErrNotFound) {
		t.Errorf("cli token accepted as browser: %v", err)
	}
	if _, err := s.SessionWorkspace(browser, "browser"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionWorkspace(cli, "cli"); err != nil {
		t.Fatal(err)
	}
}
