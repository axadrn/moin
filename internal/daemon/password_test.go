package daemon

import (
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

func TestRemovePasswordWithoutPasswordFails(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := RemovePasswordOnServer(dir, "shop"); err == nil {
		t.Fatal("RemovePasswordOnServer succeeded without a password")
	}
	if state, _ := a.load("shop"); state.NeedsRestart || state.PendingCount != 0 {
		t.Errorf("failed RemovePasswordOnServer marked restart: %+v", state)
	}
}

func TestPasswordSetAndRmStageUntilRestart(t *testing.T) {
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
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetPasswordOnServer(dir, "shop", "ada", "open sesame"); err != nil {
		t.Fatalf("SetPasswordOnServer err = %v, want nil without running deploy", err)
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
	if body, err := os.ReadFile(a.routesFile("shop")); err != nil || strings.Contains(string(body), "basicAuth") {
		t.Errorf("routes changed before restart: %v\n%s", err, body)
	}
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(a.routesFile("shop")); err != nil || !strings.Contains(string(body), "basicAuth") {
		t.Errorf("routes after restart ask for no password: %v\n%s", err, body)
	}
	if _, err := RemovePasswordOnServer(dir, "shop"); err != nil {
		t.Fatalf("RemovePasswordOnServer err = %v, want nil without running deploy", err)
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
	if body, err := os.ReadFile(a.routesFile("shop")); err != nil || !strings.Contains(string(body), "basicAuth") {
		t.Errorf("routes dropped password before restart: %v\n%s", err, body)
	}
	if err := a.writeRoutes("shop"); err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(a.routesFile("shop")); err != nil || strings.Contains(string(body), "basicAuth") {
		t.Errorf("routes after restart still ask for password: %v\n%s", err, body)
	}
}

func TestSetPasswordWithoutUserPreservesExistingUsername(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	if err := writeState(a.appFile("shop"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}
	if err := writeState(a.appFile("fresh"), App{Current: 1}); err != nil {
		t.Fatal(err)
	}

	first, err := SetPasswordOnServer(dir, "shop", "ada", "first secret")
	if err != nil {
		t.Fatal(err)
	}
	if first.User != "ada" {
		t.Fatalf("first.User = %q, want ada", first.User)
	}

	rotated, err := SetPasswordOnServer(dir, "shop", "", "second secret")
	if err != nil {
		t.Fatal(err)
	}
	if rotated.User != "ada" {
		t.Fatalf("rotated.User = %q, want ada", rotated.User)
	}
	state, err := a.load("shop")
	if err != nil || state.Password == nil {
		t.Fatalf("load shop: %v, %+v", err, state.Password)
	}
	if state.Password.User != "ada" {
		t.Fatalf("saved user = %q, want ada", state.Password.User)
	}
	if bcrypt.CompareHashAndPassword([]byte(state.Password.Hash), []byte("second secret")) != nil {
		t.Fatal("saved password hash did not update to second secret")
	}

	defaulted, err := SetPasswordOnServer(dir, "fresh", "", "first secret")
	if err != nil {
		t.Fatal(err)
	}
	if defaulted.User != PasswordUser {
		t.Fatalf("defaulted.User = %q, want %q", defaulted.User, PasswordUser)
	}
}
