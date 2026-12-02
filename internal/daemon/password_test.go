package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"

	"golang.org/x/crypto/bcrypt"
)

// TestPasswordHash: app.json keeps a bcrypt hash of the password, never
// the password.
func TestPasswordHash(t *testing.T) {
	hash, err := passwordHash("open sesame")
	if err != nil {
		t.Fatal(err)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte("open sesame")) != nil || strings.Contains(hash, "open sesame") {
		t.Fatalf("hash = %q", hash)
	}
	if _, err := passwordHash(""); err == nil {
		t.Error("no password was taken")
	}
	if _, err := passwordHash(strings.Repeat("x", bcryptLimit+1)); err == nil {
		t.Error("a password bcrypt would cut was taken")
	}
}

// TestPasswordUser: a colon would end the user in the proxy's line.
func TestPasswordUser(t *testing.T) {
	for user, want := range map[string]bool{"moin": true, "ada@example.com": true, "a:b": false, "a b": false, "": false} {
		if got := passwordUser.MatchString(user); got != want {
			t.Errorf("%q: %v, want %v", user, got, want)
		}
	}
}

// TestPasswordUserHere says the user of an app's password, "" for an
// app without one, and never the hash.
func TestPasswordUserHere(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if _, err := PasswordUserHere(dir, "shop"); !errors.Is(err, ErrNoApp) {
		t.Fatalf("no app: %v, want ErrNoApp", err)
	}
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	if user, err := PasswordUserHere(dir, "shop"); user != "" || err != nil {
		t.Fatalf("no password: %q, %v", user, err)
	}
	if err := writeState(a.appFile("shop"), App{Current: 1, Password: &Password{User: "ada", Hash: "$2a$10$hash"}}); err != nil {
		t.Fatal(err)
	}
	if user, err := PasswordUserHere(dir, "shop"); user != "ada" || err != nil {
		t.Fatalf("a password: %q, %v, want ada", user, err)
	}
}

// TestFailedPasswordOffKeepsIt: when the deploy of `password off` fails,
// the password stays, in app.json and in the routes: the app never opens
// by mistake.
func TestFailedPasswordOffKeepsIt(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	password := &Password{User: "ada", Hash: "$2a$10$hash"}
	// v1 has no compose file, so starting it again fails.
	if err := writeState(a.appFile("shop"), App{Current: 1, Project: "shop", Password: password}); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	if _, err := RemovePasswordHere(t.Context(), dir, "shop", &log); err == nil {
		t.Fatalf("the deploy did not fail:\n%s", log.String())
	}
	if state, _ := a.load("shop"); state.Password == nil || *state.Password != *password {
		t.Errorf("the password is %+v after a failed password off", state.Password)
	}
	if users, err := a.passwordUsers("shop"); err != nil || len(users) != 1 {
		t.Errorf("the routes would ask with %v, %v", users, err)
	}
}

// TestFailedPasswordSetKeepsIt: a new password is saved and in the
// routes before the deploy, so the app never runs open while it waits.
// When the deploy fails, the new password stays: the safe side.
func TestFailedPasswordSetKeepsIt(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	release := a.releaseDir("shop", 1)
	if err := os.MkdirAll(release, 0o700); err != nil {
		t.Fatal(err)
	}
	saveJSON(filepath.Join(release, "compose.json"), map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}})
	writeRelease(t, release, releaseJSON{Detected: protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}})
	if err := writeState(a.appFile("shop"), App{Current: 1, Project: "shop", Stopped: true}); err != nil {
		t.Fatal(err)
	}
	// A cancelled context makes the deploy fail.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := SetPasswordHere(ctx, dir, "shop", "ada", "open sesame", &strings.Builder{})
	if err == nil || !strings.Contains(err.Error(), "The new password is saved") {
		t.Fatalf("err = %v", err)
	}
	if state, _ := a.load("shop"); state.Password == nil || state.Password.User != "ada" {
		t.Errorf("the password is %+v after a failed deploy", state.Password)
	}
	if body, err := os.ReadFile(a.routesFile("shop")); err != nil || !strings.Contains(string(body), "basicAuth") {
		t.Errorf("the routes ask for no password: %v\n%s", err, body)
	}
}

// TestPasswordOfARemovedApp: an app removed while the command waited
// gets no password.
func TestPasswordOfARemovedApp(t *testing.T) {
	a := newApps(t.TempDir())
	if err := a.setPassword("shop", &Password{User: "ada", Hash: "$2a$10$hash"}); err == nil {
		t.Error("a removed app got a password")
	}
	if a.hasPassword("shop") {
		t.Error("a stray password stayed")
	}
}
