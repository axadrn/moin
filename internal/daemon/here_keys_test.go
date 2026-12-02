package daemon

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Three real public keys, as a .pub file has them, without a comment.
const (
	keyA = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAGG731IogRs7r8X4vgdXNFC220RRhY21xST0T/5kGID"
	keyB = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEz6qEWfIDIxJHCYuGX8usKw3JB9mVGTR6P3fNfYKIdo"
	keyC = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHT3sRGWwRDUfLOxE6v00qit2GOr2Rwm3fm1NGd6XDVV"

	fingerprintA = "SHA256:VgiT5IH3W1FWIeTCA0Hl5HLdCoKUF9ipQlYaleSdBso"
	fingerprintB = "SHA256:PZ4UwDrHD6R0d29ZqKd6rOb4xSD51qJ9IlQ1qtD0q1U"
)

// testKeys points authorized_keys at a file with body, and returns its
// path.
func testKeys(t *testing.T, body string) string {
	t.Helper()
	authorizedKeys = filepath.Join(t.TempDir(), "ssh", "authorized_keys")
	if body != "" {
		if err := os.MkdirAll(filepath.Dir(authorizedKeys), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(authorizedKeys, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return authorizedKeys
}

// readKeys is authorized_keys as it is now.
func readKeys(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile(authorizedKeys)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// TestAddKey adds a key with its name in place of its comment, and
// stops a key twice, a name twice and a name that cannot be one.
func TestAddKey(t *testing.T) {
	testKeys(t, "")
	key, err := AddKeyHere(keyA+" ada@laptop\n", "ada")
	if err != nil {
		t.Fatal(err)
	}
	if key.Name != "ada" || key.Fingerprint != fingerprintA || key.Type != "ssh-ed25519" {
		t.Errorf("key = %+v", key)
	}
	if got := readKeys(t); got != keyA+" ada\n" {
		t.Errorf("authorized_keys = %q", got)
	}
	if _, err := AddKeyHere(keyA, "ada"); err == nil || !strings.Contains(err.Error(), "there already") {
		t.Errorf("the same key twice: got %v", err)
	}
	if _, err := AddKeyHere(keyB, "ada"); err == nil || !strings.Contains(err.Error(), "taken by the key "+fingerprintA) {
		t.Errorf("a name that is taken: got %v", err)
	}
	for _, name := range []string{"", "anna smith", "anna@laptop", "-anna", "anna/x", "anna\n", "anna\x00"} {
		if _, err := AddKeyHere(keyB, name); err == nil {
			t.Errorf("name %q: want an error", name)
		}
	}
	if got := readKeys(t); got != keyA+" ada\n" {
		t.Errorf("a refused key changed authorized_keys: %q", got)
	}
}

// TestAddKeyTakesOnlyAPlainKey: a key moin adds is a plain public key.
// Options, a word before it, a type ssh does not know, a second line or
// odd whitespace stop, and nothing is written.
func TestAddKeyTakesOnlyAPlainKey(t *testing.T) {
	testKeys(t, keyA+" ada\n")
	blob := strings.Fields(keyB)[1]
	for _, text := range []string{
		"not a key",
		`command="echo hi" ` + keyB,
		`from="203.0.113.7" ` + keyB,
		"restrict " + keyB,
		"garbage " + keyB,
		"# a comment\n" + keyB,
		keyB + "\n" + keyC,
		keyB + "\r" + keyC,
		"ssh-foo " + blob,
		"ssh-rsa " + blob,
		"ssh-ed25519\v" + blob,
		"ssh-ed25519\x00" + blob,
		"ssh-ed25519 " + blob[:20],
		", " + keyB,
		",,,,\t" + keyB,
		"ssh-ed25519 \v" + blob,
		"ssh-ed25519 \u00a0" + blob,
		"ssh-ed25519\t" + blob,
		"ssh-ed25519  " + blob,
		"ssh-ed25519-cert-v01@openssh.com " + blob,
		certificate(t),
		"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEA\n-----END OPENSSH PRIVATE KEY-----\n",
	} {
		if _, err := AddKeyHere(text, "bob"); err == nil {
			t.Errorf("%q: want an error", text)
		}
	}
	if got := readKeys(t); got != keyA+" ada\n" {
		t.Errorf("authorized_keys = %q", got)
	}
	// What moin writes is ssh's own line: odd whitespace in the comment
	// of the file never gets in.
	if _, err := AddKeyHere(keyB+" \v bob@laptop\n", "bob"); err != nil {
		t.Fatal(err)
	}
	if got := readKeys(t); got != keyA+" ada\n"+keyB+" bob\n" {
		t.Errorf("authorized_keys = %q", got)
	}
}

// TestAddKeyRenames: a key that is there already gets the new name. Its
// options stay exactly as written, also quoted ones with spaces and the
// text of another key, and every other line stays byte for byte.
func TestAddKeyRenames(t *testing.T) {
	options := `command="echo  ` + keyC + ` hi",no-pty `
	before := "# the team\n" +
		"this line is no key\n" +
		options + keyA + " ada@laptop\n" +
		"  " + keyB + "\r\n"
	testKeys(t, before)
	if _, err := AddKeyHere(keyA, "ada"); err != nil {
		t.Fatal(err)
	}
	if _, err := AddKeyHere(keyB+" bob@laptop", "bob"); err != nil {
		t.Fatal(err)
	}
	want := "# the team\n" +
		"this line is no key\n" +
		options + keyA + " ada\n" +
		"  " + keyB + " bob\n"
	if got := readKeys(t); got != want {
		t.Errorf("authorized_keys =\n%q\nwant\n%q", got, want)
	}
	keys, err := KeysHere()
	if err != nil || len(keys) != 2 || keys[0].Fingerprint != fingerprintA || keys[1].Fingerprint != fingerprintB {
		t.Fatalf("keys = %+v, %v: the key in the quotes is no key", keys, err)
	}
	// The key in the quotes is no key of its own: it is not added as
	// one that is there already.
	if _, err := AddKeyHere(keyC, "carl"); err != nil {
		t.Fatal(err)
	}
	if got := readKeys(t); got != want+keyC+" carl\n" {
		t.Errorf("authorized_keys = %q", got)
	}
}

// TestKeysTogether: two adds at once both stay: the lock keeps one
// from writing over the other.
func TestKeysTogether(t *testing.T) {
	testKeys(t, "")
	var wait sync.WaitGroup
	for i := range 20 {
		wait.Go(func() {
			public, _, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Error(err)
				return
			}
			pub, _ := ssh.NewPublicKey(public)
			if _, err := AddKeyHere(string(ssh.MarshalAuthorizedKey(pub)), fmt.Sprintf("key-%d", i)); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	if keys, err := KeysHere(); err != nil || len(keys) != 20 {
		t.Errorf("%d keys, %v: want all 20", len(keys), err)
	}
}

// certificate is an OpenSSH certificate of a new key, as its -cert.pub
// file has it: ssh reads it as a key, but it is no plain key.
func certificate(t *testing.T) string {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := ssh.NewPublicKey(public)
	signer, _ := ssh.NewSignerFromKey(private)
	cert := &ssh.Certificate{Key: pub, CertType: ssh.UserCert, ValidBefore: ssh.CertTimeInfinity}
	if err := cert.SignCert(rand.Reader, signer); err != nil {
		t.Fatal(err)
	}
	return string(ssh.MarshalAuthorizedKey(cert))
}

// fakeJournal puts a journalctl in PATH that prints lines, as sshd's
// lines in the journal.
func fakeJournal(t *testing.T, lines ...string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "journal"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Only sshd's own lines, as root, count.
	script := "#!/bin/sh\ncase \"$*\" in *_UID=0*) cat " + filepath.Join(dir, "journal") + " ;; esac\n"
	if err := os.WriteFile(filepath.Join(dir, "journalctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// The SSH sessions of the tests: A logged in as root with key A, B with
// key B, and ada, a sudo user, with key A.
const (
	sessionA   = "203.0.113.7 51234 203.0.113.1 22"
	sessionB   = "203.0.113.8 40000 203.0.113.1 22"
	sessionAda = "203.0.113.9 50000 203.0.113.1 22"
)

// TestRemoveKey: a key goes from every line it is on. The session's own
// key and root's last key never go, and a line that is no key stays.
func TestRemoveKey(t *testing.T) {
	fakeJournal(t,
		"Accepted publickey for root from 203.0.113.7 port 51234 ssh2: ED25519 "+fingerprintA,
		"Accepted publickey for root from 203.0.113.8 port 40000 ssh2: ED25519 "+fingerprintB,
		"Accepted publickey for root from 203.0.113.9 port 50000 ssh2: ED25519 "+fingerprintB,
		"Accepted publickey for ada from 203.0.113.9 port 50000 ssh2: ED25519 "+fingerprintA,
	)
	testKeys(t, keyA+" ada\n# keep me\n"+keyB+" bob\nrestrict "+keyB+" bob-again\n")
	if _, err := RemoveKeyHere(t.Context(), "ada", sessionA); err == nil || !strings.Contains(err.Error(), "this SSH session logged in with that key") {
		t.Errorf("the session's own key: got %v", err)
	}
	if _, err := RemoveKeyHere(t.Context(), "bob", sessionAda); err == nil || !strings.Contains(err.Error(), "cannot tell") {
		t.Errorf("a sudo user's session, on a port root used before, is not root's: got %v", err)
	}
	if _, err := RemoveKeyHere(t.Context(), "", sessionA); err == nil || !strings.Contains(err.Error(), "no key") {
		t.Errorf("no name is no key, never the key without one: got %v", err)
	}
	key, err := RemoveKeyHere(t.Context(), "bob", sessionA)
	if err != nil || key.Fingerprint != fingerprintB {
		t.Fatalf("key = %+v, %v", key, err)
	}
	if got := readKeys(t); got != keyA+" ada\n# keep me\n" {
		t.Errorf("authorized_keys = %q: key B goes from both lines", got)
	}
}

// TestTwoSessionsRemoveEachOther: A removes B, then B's session, still
// open, tries to remove A. That would leave root with no key: it stops.
func TestTwoSessionsRemoveEachOther(t *testing.T) {
	fakeJournal(t,
		"Accepted publickey for root from 203.0.113.7 port 51234 ssh2: ED25519 "+fingerprintA,
		"Accepted publickey for root from 203.0.113.8 port 40000 ssh2: ED25519 "+fingerprintB,
	)
	testKeys(t, keyA+" ada\n"+keyB+" bob\n")
	if _, err := RemoveKeyHere(t.Context(), "bob", sessionA); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveKeyHere(t.Context(), "ada", sessionB); err == nil || !strings.Contains(err.Error(), "not in") {
		t.Errorf("the last key: got %v", err)
	}
	if got := readKeys(t); got != keyA+" ada\n" {
		t.Errorf("authorized_keys = %q", got)
	}
}

// TestRemoveKeyByAName: a name on two keys, written by hand, removes
// none. It lists both and says to take one out by its fingerprint, with
// no command ready to run: the first line is not always the key meant.
func TestRemoveKeyByAName(t *testing.T) {
	fakeJournal(t, "Accepted publickey for root from 203.0.113.7 port 51234 ssh2: ED25519 SHA256:other")
	twins := keyA + " anna\n" + keyB + " anna\n"
	testKeys(t, twins)
	_, err := RemoveKeyHere(t.Context(), "anna", sessionA)
	if err == nil || !strings.Contains(err.Error(), "2 keys are called anna: ssh-ed25519 "+fingerprintA+", ssh-ed25519 "+fingerprintB) ||
		!strings.Contains(err.Error(), "moin keys rm <fingerprint> --server <server>") || strings.Contains(err.Error(), "keys rm SHA256:") {
		t.Errorf("a name on two keys: got %v", err)
	}
	if got := readKeys(t); got != twins {
		t.Errorf("authorized_keys changed: %q", got)
	}
}

// TestRemoveKeyInQuotes: the text of a key in another key's quoted
// options is no key: removing it never touches that line.
func TestRemoveKeyInQuotes(t *testing.T) {
	fakeJournal(t, "Accepted publickey for root from 203.0.113.7 port 51234 ssh2: ED25519 "+fingerprintA)
	body := keyA + " ada\n" + `command="echo ` + keyC + `" ` + keyB + " bob\n"
	testKeys(t, body)
	c, _ := PlainKey(keyC)
	if _, err := RemoveKeyHere(t.Context(), c.Fingerprint, sessionA); err == nil || !strings.Contains(err.Error(), "no key") {
		t.Errorf("a key only in quotes: got %v", err)
	}
	if got := readKeys(t); got != body {
		t.Errorf("authorized_keys changed: %q", got)
	}
}
