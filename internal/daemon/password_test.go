package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// TestPasswordLine: the file holds the user and a bcrypt hash of the
// password, never the password.
func TestPasswordLine(t *testing.T) {
	line, err := passwordLine("ada", "open sesame")
	if err != nil {
		t.Fatal(err)
	}
	user, hash, _ := strings.Cut(strings.TrimSuffix(line, "\n"), ":")
	if user != "ada" || bcrypt.CompareHashAndPassword([]byte(hash), []byte("open sesame")) != nil {
		t.Fatalf("line = %q", line)
	}
	if strings.Contains(line, "open sesame") {
		t.Fatalf("the line holds the password: %q", line)
	}
	if _, err := passwordLine("ada", ""); err == nil {
		t.Error("no password was taken")
	}
	if _, err := passwordLine("ada", strings.Repeat("x", bcryptLimit+1)); err == nil {
		t.Error("a password bcrypt would cut was taken")
	}
}

// TestPasswordUser: a colon would end the user in the file.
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
	os.MkdirAll(a.appDir("shop"), 0o700)
	os.WriteFile(filepath.Join(a.appDir("shop"), "current"), []byte("1"), 0o600)
	if user, err := PasswordUserHere(dir, "shop"); user != "" || err != nil {
		t.Fatalf("no password: %q, %v", user, err)
	}
	line, _ := passwordLine("ada", "open sesame")
	os.WriteFile(a.passwordFile("shop"), []byte(line), 0o600)
	if user, err := PasswordUserHere(dir, "shop"); user != "ada" || err != nil {
		t.Fatalf("a password: %q, %v, want ada", user, err)
	}
}
