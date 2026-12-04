//go:build docker

package daemon

import (
	"os"
	"testing"
)

// Removing an app removes the branch it follows and its deploy key, so no
// push brings the app back.
func TestRemoveStopsFollowing(t *testing.T) {
	dir := t.TempDir()
	a := newApps(dir)
	os.MkdirAll(a.releaseDir("gone-app", 1), 0o700)
	os.WriteFile(a.deployKey("gone-app"), []byte("key"), 0o600)
	os.WriteFile(a.knownHosts("gone-app"), []byte("example.com ssh-ed25519 AAAA\n"), 0o600)
	os.WriteFile(a.envFile("gone-app"), []byte("A=b\n"), 0o600)
	writeState(a.appFile("gone-app"), App{
		Domains:  []Domain{{Domain: "gone.example.com"}},
		Password: &Password{User: "ada", Hash: "$2a$10$hash"},
		Follow:   &Follow{Repo: "git@example.com:ada/gone-app.git", Branch: "main"},
	})
	if _, err := a.remove(t.Context(), "gone-app"); err != nil {
		t.Fatal(err)
	}
	if exists(a.deployKey("gone-app")) || exists(a.knownHosts("gone-app")) || exists(a.releaseDir("gone-app", 1)) {
		t.Fatal("the deploy key, its host key or the releases stayed")
	}
	if state, _ := a.load("gone-app"); exists(a.envFile("gone-app")) || len(state.Domains) > 0 || state.Password != nil {
		t.Fatal("the env, the domains or the password stayed: another app could not take the domain")
	}
	if _, ok := a.following("gone-app"); ok {
		t.Fatal("the app still follows its branch")
	}
}
