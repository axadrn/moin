package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPreviousRelease skips releases with the live images, like a restart,
// and failed ones.
func TestPreviousRelease(t *testing.T) {
	a := newApps(t.TempDir())
	release := func(number int, kind, image string) {
		dir := a.releaseDir("shop", number)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "kind"), []byte(kind), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "compose.json"), []byte(`{"services": {"web": {"image": "`+image+`"}}}`), 0o600)
	}
	release(1, releaseBuild, "shop:1")
	release(2, releaseBuild, "shop:2")
	release(3, releaseFailed, "shop:3")
	release(4, releaseBuild, "shop:4")
	release(5, releaseApply, "shop:4")
	if got := a.previousRelease("shop", 5); got != 2 {
		t.Errorf("previous of v5 = v%d, want v2: v4 runs the same images, v3 failed", got)
	}
	if got := a.previousRelease("shop", 1); got != 0 {
		t.Errorf("previous of v1 = v%d, want none", got)
	}
	if got := a.releasesText("shop"); got != "v1, v2, v4, v5" {
		t.Errorf("releases = %q", got)
	}
}

// TestKeys reads, adds and refuses keys in authorized_keys.
func TestKeys(t *testing.T) {
	authorizedKeys = filepath.Join(t.TempDir(), "ssh", "authorized_keys")
	ada := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDl4Zpt1qBxP0gT4yQ1yBf1c4aM0f6GmM1tK2f5vH2kQ ada@laptop"
	key, err := AddKeyHere(ada+"\n", "ada")
	if err != nil {
		t.Fatal(err)
	}
	if key.Name != "ada" || !strings.HasPrefix(key.Fingerprint, "SHA256:") {
		t.Errorf("key = %+v", key)
	}
	if _, err := AddKeyHere(ada, "ada"); err == nil {
		t.Error("the same key twice: want an error")
	}
	if _, err := AddKeyHere("not a key", "bob"); err == nil {
		t.Error("not a key: want an error")
	}
	optioned := `from="203.0.113.7" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPQ1nX3Lf2mZ0bQ4c8yK3sN5rT7uW9xY1zA2bC4dE6fG anna`
	if err := os.WriteFile(authorizedKeys, []byte("# team\n"+ada+"\n"+optioned+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keys, err := KeysHere()
	if err != nil || len(keys) != 2 || keys[1].Name != "anna" {
		t.Fatalf("keys = %+v, %v", keys, err)
	}
	if _, err := RemoveKeyHere(t.Context(), "bob", ""); err == nil {
		t.Error("removing a key that is not there: want an error")
	}
	if _, err := RemoveKeyHere(t.Context(), "anna", ""); err == nil {
		t.Error("without knowing the session's key, moin removes none: want an error")
	}
}

// TestKeyNames: a key's name is letters, digits, dots, dashes and
// underscores, on one key only. A key added again gets the new name on
// its line, with its options.
func TestKeyNames(t *testing.T) {
	authorizedKeys = filepath.Join(t.TempDir(), "authorized_keys")
	ada := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDl4Zpt1qBxP0gT4yQ1yBf1c4aM0f6GmM1tK2f5vH2kQ ada@laptop"
	anna := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPQ1nX3Lf2mZ0bQ4c8yK3sN5rT7uW9xY1zA2bC4dE6fG"
	for _, name := range []string{"", "anna smith", "anna@laptop", "-anna", "anna/x"} {
		if _, err := AddKeyHere(ada, name); err == nil {
			t.Errorf("name %q: want an error", name)
		}
	}
	if err := os.WriteFile(authorizedKeys, []byte(`command="echo  hi" `+ada), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := AddKeyHere(ada, "ada.k_1-x"); err != nil {
		t.Fatal(err)
	}
	if _, err := AddKeyHere(anna, "ada.k_1-x"); err == nil || !strings.Contains(err.Error(), "taken") {
		t.Errorf("a name that is taken: want an error, got %v", err)
	}
	if _, err := AddKeyHere(anna+" anna@laptop", "anna"); err != nil {
		t.Fatal(err)
	}
	if _, err := AddKeyHere("garbage\n"+anna, "carl"); err == nil {
		t.Error("two lines: want an error, never a stray line in authorized_keys")
	}
	body, _ := os.ReadFile(authorizedKeys)
	want := `command="echo  hi" ` + strings.TrimSuffix(ada, " ada@laptop") + " ada.k_1-x\n" + anna + " anna\n"
	if string(body) != want {
		t.Errorf("authorized_keys =\n%s\nwant\n%s", body, want)
	}
}

// TestParseKeyHead: the head ends after the key, also when the key's
// text is in a word before it too.
func TestParseKeyHead(t *testing.T) {
	key, ok := ParseKey("ssh-ed25519 ed25 anna")
	if !ok || key.head != "ssh-ed25519 ed25" || key.Name != "anna" {
		t.Errorf("key = %+v, %v", key, ok)
	}
}

// TestRemoveKeyByAName: a name on two keys, written by hand, removes
// none: it says to take one out by its fingerprint.
func TestRemoveKeyByAName(t *testing.T) {
	authorizedKeys = filepath.Join(t.TempDir(), "authorized_keys")
	twins := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDl4Zpt1qBxP0gT4yQ1yBf1c4aM0f6GmM1tK2f5vH2kQ anna\n" +
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPQ1nX3Lf2mZ0bQ4c8yK3sN5rT7uW9xY1zA2bC4dE6fG anna\n" +
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPQ1nX3Lf2mZ0bQ4c8yK3sN5rT7uW9xY1zA2bC4dE6fH\n"
	if err := os.WriteFile(authorizedKeys, []byte(twins), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := RemoveKeyHere(t.Context(), "anna", "")
	// Both with their type, and no command ready to run: the first line
	// is not always the key meant.
	if err == nil || !strings.Contains(err.Error(), "2 keys are called anna: ssh-ed25519 SHA256:") || !strings.Contains(err.Error(), "moin keys rm <fingerprint> --server <server>") || strings.Contains(err.Error(), "keys rm SHA256:") {
		t.Errorf("a name on two keys: want both fingerprints and a placeholder, got %v", err)
	}
	if _, err := RemoveKeyHere(t.Context(), "", ""); err == nil || !strings.Contains(err.Error(), "no key") {
		t.Errorf("no name is no key, never the key without one: got %v", err)
	}
	if body, _ := os.ReadFile(authorizedKeys); string(body) != twins {
		t.Error("authorized_keys changed")
	}
	// One key on two lines is one key, never two of the same name.
	once := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIDl4Zpt1qBxP0gT4yQ1yBf1c4aM0f6GmM1tK2f5vH2kQ anna\n"
	if err := os.WriteFile(authorizedKeys, []byte(once+once), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveKeyHere(t.Context(), "anna", ""); err == nil || strings.Contains(err.Error(), "keys are called") {
		t.Errorf("one key on two lines: want it found once, got %v", err)
	}
}
