package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/axadrn/moin/protocol"

	"golang.org/x/crypto/bcrypt"
)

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

func TestPasswordUser(t *testing.T) {
	for user, want := range map[string]bool{"moin": true, "ada@example.com": true, "a:b": false, "a b": false, "": false} {
		if got := passwordUser.MatchString(user); got != want {
			t.Errorf("%q: %v, want %v", user, got, want)
		}
	}
}

func TestFailedPasswordRmKeepsIt(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	password := &Password{User: "ada", Hash: "$2a$10$hash"}
	if err := writeState(a.appFile("shop"), App{Current: 1, Password: password}); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	if _, err := RemovePasswordHere(t.Context(), dir, "shop", &log); err == nil {
		t.Fatalf("the deploy did not fail:\n%s", log.String())
	}
	if state, _ := a.load("shop"); state.Password == nil || *state.Password != *password {
		t.Errorf("the password is %+v after a failed password rm", state.Password)
	}
	if users, err := a.passwordUsers("shop"); err != nil || len(users) != 1 {
		t.Errorf("the routes would ask with %v, %v", users, err)
	}
}

func TestPasswordSetAndRmSaveWithoutDeployAndTrackPending(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	deploy := a.deployDir("shop", 1)
	if err := os.MkdirAll(deploy, 0o700); err != nil {
		t.Fatal(err)
	}
	saveJSON(filepath.Join(deploy, "compose.json"), map[string]any{"services": map[string]any{"web": map[string]any{"image": "shop:1"}}})
	writeDeploy(t, deploy, deployJSON{Detected: protocol.Detected{Service: "web", Port: 8080, Domains: []string{"shop.example.com"}}})
	if err := writeState(a.appFile("shop"), App{Current: 1, Stopped: true}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := SetPasswordHere(ctx, dir, "shop", "ada", "open sesame", &strings.Builder{}); err != nil {
		t.Fatalf("SetPasswordHere err = %v, want nil without running deploy", err)
	}
	state, err := a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Password == nil || state.Password.User != "ada" {
		t.Fatalf("password = %+v after set", state.Password)
	}
	if !state.NeedsRestart || state.PendingCount != 1 || len(state.PendingChanges) != 1 || state.PendingChanges[0] != "password" {
		t.Fatalf("pending = (%v, %d, %v), want (true, 1, [password])", state.NeedsRestart, state.PendingCount, state.PendingChanges)
	}
	if body, err := os.ReadFile(a.routesFile("shop")); err != nil || !strings.Contains(string(body), "basicAuth") {
		t.Errorf("the routes ask for no password: %v\n%s", err, body)
	}
	if _, err := RemovePasswordHere(ctx, dir, "shop", &strings.Builder{}); err != nil {
		t.Fatalf("RemovePasswordHere err = %v, want nil without running deploy", err)
	}
	state, err = a.load("shop")
	if err != nil {
		t.Fatal(err)
	}
	if state.Password != nil {
		t.Fatalf("password = %+v after rm, want nil", state.Password)
	}
	if !state.NeedsRestart || state.PendingCount != 2 || len(state.PendingChanges) != 1 || state.PendingChanges[0] != "password" {
		t.Fatalf("pending after rm = (%v, %d, %v), want (true, 2, [password])", state.NeedsRestart, state.PendingCount, state.PendingChanges)
	}
	if body, err := os.ReadFile(a.routesFile("shop")); err != nil || strings.Contains(string(body), "basicAuth") {
		t.Errorf("the routes still ask for password: %v\n%s", err, body)
	}
}
