package daemon

import (
	"strings"
	"testing"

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
