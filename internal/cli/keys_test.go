package cli

import (
	"crypto/ed25519"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/axadrn/moin/internal/daemon"
)

// TestKeysList: moin keys lists every server's keys by name. A key
// without one shows unknown, and the command that gives it one.
func TestKeysList(t *testing.T) {
	fakeSSH(t, `[{"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:a"}, {"type": "ssh-ed25519", "name": "", "fingerprint": "SHA256:b"}]`)
	var out strings.Builder
	if err := run(t.Context(), []string{"keys"}, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"prod\n", "web-1\n", "anna  SHA256:a", "unknown  SHA256:b", "moin keys add <file.pub> --name <person> --server prod"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("moin keys printed no %q:\n%s", want, out.String())
		}
	}
}

// annaPub is a public key file, for keys add.
const annaPub = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAGG731IogRs7r8X4vgdXNFC220RRhY21xST0T/5kGID anna@laptop\n"

// fakeKeysSSH is a server for keys add and rm: it answers list to `here
// keys`, bob's key to `here keys set` and anna's to `here keys rm`. The
// folder is the home: ssh -G names the identity file %d/id_own and the
// agent $MOIN_TEST_SOCK, whose ssh-add lists agent.pub at agent.sock. It
// returns the file of ssh's runs, and the .pub file of anna.
func fakeKeysSSH(t *testing.T, list string) (runs, file string) {
	testLaptop(t)
	dir := t.TempDir()
	runs = filepath.Join(dir, "runs")
	fake := "#!/bin/sh\n[ \"$1\" = -G ] && [ -n \"$MOIN_TEST_G_FAILS\" ] && exit 255\n" +
		"[ \"$1\" = -G ] && echo 'identityfile %d/id_own' && echo 'identityagent $MOIN_TEST_SOCK' && exit\n" +
		"echo \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*\"'keys' 'set'\"*) printf '%s' '{\"type\": \"ssh-ed25519\", \"name\": \"bob\", \"fingerprint\": \"SHA256:a\"}' ;;\n" +
		"*\"'keys' 'rm'\"*) printf '%s' '{\"type\": \"ssh-ed25519\", \"name\": \"anna\", \"fingerprint\": \"SHA256:a\"}' ;;\n" +
		"*) printf '%s' '" + list + "' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	agent := "#!/bin/sh\n[ \"$SSH_AUTH_SOCK\" = " + filepath.Join(dir, "agent.sock") + " ] && read -r line < " + filepath.Join(dir, "agent.pub") + " && echo \"$line\"\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh-add"), []byte(agent), 0o755); err != nil {
		t.Fatal(err)
	}
	// The real ssh-keygen reads private keys.
	if keygen, err := exec.LookPath("ssh-keygen"); err == nil {
		if err := os.Symlink(keygen, filepath.Join(dir, "ssh-keygen")); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("HOME", dir)
	t.Setenv("MOIN_TEST_SOCK", filepath.Join(dir, "agent.sock"))
	file = filepath.Join(dir, "anna.pub")
	if err := os.WriteFile(file, []byte(annaPub), 0o600); err != nil {
		t.Fatal(err)
	}
	return runs, file
}

// TestAddKeyNeedsAName: keys add stops without a name, and with one that
// cannot name a key, before it reaches the server. The name goes to the
// server with the key.
func TestAddKeyNeedsAName(t *testing.T) {
	runs, file := fakeKeysSSH(t, `[]`)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{file, "--server", "prod"}, "a key needs a name, the person it is for: `moin keys add <file.pub> --name <person> --server prod`"},
		{[]string{file, "--name", "anna smith", "--server", "prod"}, `"anna smith" cannot name a key`},
		{[]string{file, "--name", "anna@laptop", "--server", "prod"}, `"anna@laptop" cannot name a key`},
	} {
		err := addKey(t.Context(), c.args, strings.NewReader(""), new(strings.Builder))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("keys add %q: got %v, want %s", c.args, err, c.want)
		}
	}
	if _, err := os.Stat(runs); err == nil {
		t.Error("a key without a fitting name reached the server")
	}
	var out strings.Builder
	if err := run(t.Context(), []string{"keys", "add", file, "--name", "bob", "--server", "prod"}, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "bob may log in to prod as root now") {
		t.Errorf("keys add printed %q", out.String())
	}
	if args, _ := os.ReadFile(runs); !strings.Contains(string(args), "'keys' 'set' '--name' 'bob'") {
		t.Errorf("ssh ran %q, want the name with the key", args)
	}
}

// TestAddKeyRenames: a key on the server already gets the new name, and
// moin says so. One that has a name asks first: in a script it needs
// --yes, or nothing changes.
func TestAddKeyRenames(t *testing.T) {
	pub, err := daemon.PlainKey(annaPub)
	if err != nil {
		t.Fatal(err)
	}
	named := `[{"type": "ssh-ed25519", "name": "anna@laptop", "fingerprint": "` + pub.Fingerprint + `"}]`
	runs, file := fakeKeysSSH(t, named)
	err = run(t.Context(), []string{"keys", "add", file, "--name", "bob", "--server", "prod"}, strings.NewReader(""), new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "as anna@laptop. Call it bob from now on? Answer it on a terminal, or add --yes") {
		t.Errorf("renaming a named key without --yes: got %v", err)
	}
	if args, _ := os.ReadFile(runs); strings.Contains(string(args), "'set'") {
		t.Error("the key was renamed without a yes")
	}
	var out strings.Builder
	if err := run(t.Context(), []string{"keys", "add", file, "--name", "bob", "--server", "prod", "--yes"}, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatal(err)
	}
	if want := "The key anna@laptop (" + pub.Fingerprint + ") is now called bob"; !strings.Contains(out.String(), want) {
		t.Errorf("keys add printed %q, want %q", out.String(), want)
	}
	// A name another key has: no question, the server says it is taken.
	runs, file = fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "anna@laptop", "fingerprint": "`+pub.Fingerprint+`"}, {"type": "ssh-ed25519", "name": "bob", "fingerprint": "SHA256:b"}]`)
	_ = run(t.Context(), []string{"keys", "add", file, "--name", "bob", "--server", "prod"}, strings.NewReader(""), new(strings.Builder))
	if args, _ := os.ReadFile(runs); !strings.Contains(string(args), "'set'") {
		t.Error("a taken name asked first, instead of the server saying it is taken")
	}
	_, file = fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "", "fingerprint": "`+pub.Fingerprint+`"}]`)
	out.Reset()
	if err := run(t.Context(), []string{"keys", "add", file, "--name", "bob", "--server", "prod"}, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatalf("a key without a name gets one without a question: %v", err)
	}
	if want := "The key " + pub.Fingerprint + " is now called bob"; !strings.Contains(out.String(), want) {
		t.Errorf("keys add printed %q, want %q", out.String(), want)
	}
}

// TestRemoveKeySaysWhatToChange: after keys rm, moin says what the key
// could read, which no command takes back. The key goes by its
// fingerprint.
func TestRemoveKeySaysWhatToChange(t *testing.T) {
	runs, _ := fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:a"}]`)
	var out strings.Builder
	if err := run(t.Context(), []string{"keys", "rm", "anna", "--server", "prod", "--yes"}, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"anna can no longer log in to prod", "the env values", "the bucket's secret key", "your backup key", "the registry and watcher tokens", "tailnet", "moin cloud", "docs/teams#someone-leaves"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("keys rm printed no %q:\n%s", want, out.String())
		}
	}
	if args, _ := os.ReadFile(runs); !strings.Contains(string(args), "'keys' 'rm' 'SHA256:a'") {
		t.Errorf("ssh ran %q, want the key's fingerprint", args)
	}
}

// TestRemoveOwnKey: keys rm never removes a key this laptop logs in
// with, by name or by fingerprint: from the .pub file of an identity
// file, from the private key when there is no .pub file, or from the
// agent the config names. It says so, and nothing reaches the server.
func TestRemoveOwnKey(t *testing.T) {
	pub, err := daemon.PlainKey(annaPub)
	if err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	locked, err := ssh.MarshalPrivateKeyWithPassphrase(private, "", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	sshPublic, _ := ssh.NewPublicKey(public)
	privateOnly := ssh.FingerprintSHA256(sshPublic)
	for _, c := range []struct {
		where, file, body, fingerprint string
	}{
		{"the .pub file", "id_own.pub", annaPub, pub.Fingerprint},
		{"the private key", "id_own", string(pem.EncodeToMemory(block)), privateOnly},
		{"the private key behind a passphrase", "id_own", string(pem.EncodeToMemory(locked)), privateOnly},
		{"the agent", "agent.pub", annaPub, pub.Fingerprint},
	} {
		runs, _ := fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "anna", "fingerprint": "`+c.fingerprint+`"}]`)
		if err := os.WriteFile(filepath.Join(filepath.Dir(runs), c.file), []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		// An empty .pub file next to a private key: the private key counts.
		if c.file == "id_own" {
			if err := os.WriteFile(filepath.Join(filepath.Dir(runs), "id_own.pub"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"anna", c.fingerprint} {
			err := run(t.Context(), []string{"keys", "rm", name, "--server", "prod", "--yes"}, strings.NewReader(""), new(strings.Builder))
			if err == nil || !strings.Contains(err.Error(), "anna is your own key: this laptop logs in to prod with it. Take it out from another laptop") {
				t.Errorf("%s, keys rm %s: got %v", c.where, name, err)
			}
		}
		if args, _ := os.ReadFile(runs); strings.Contains(string(args), "'rm'") {
			t.Errorf("%s: your own key reached the server to be removed", c.where)
		}
	}
}

// TestRemoveKeyWhenSSHCannotSay: when ssh -G fails, moin cannot tell
// which keys are yours, and removes none.
func TestRemoveKeyWhenSSHCannotSay(t *testing.T) {
	runs, _ := fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:a"}]`)
	t.Setenv("MOIN_TEST_G_FAILS", "1")
	err := run(t.Context(), []string{"keys", "rm", "anna", "--server", "prod", "--yes"}, strings.NewReader(""), new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "removes none") {
		t.Errorf("got %v", err)
	}
	if args, _ := os.ReadFile(runs); strings.Contains(string(args), "'rm'") {
		t.Error("a key went without knowing yours")
	}
}

// TestRemoveKeyNeedsOneKey: an empty name, a name of no key and a name
// of two keys stop on the laptop. One key on two lines is one key, and
// goes by its fingerprint.
func TestRemoveKeyNeedsOneKey(t *testing.T) {
	runs, _ := fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "", "fingerprint": "SHA256:x"}, {"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:b"}, {"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:c"}, {"type": "ssh-ed25519", "name": "carl", "fingerprint": "SHA256:a"}, {"type": "ssh-ed25519", "name": "carl", "fingerprint": "SHA256:a"}]`)
	for name, want := range map[string]string{
		"":     "usage:",
		"bob":  `prod has no key "bob"`,
		"anna": "2 keys are called anna: ssh-ed25519 SHA256:b, ssh-ed25519 SHA256:c. Take out the one you mean by its fingerprint: `moin keys rm <fingerprint> --server prod`",
	} {
		err := run(t.Context(), []string{"keys", "rm", name, "--server", "prod", "--yes"}, strings.NewReader(""), new(strings.Builder))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("keys rm %q: got %v, want %s", name, err, want)
		}
	}
	if args, _ := os.ReadFile(runs); strings.Contains(string(args), "'rm'") {
		t.Error("a name that is not one key reached the server")
	}
	if err := run(t.Context(), []string{"keys", "rm", "carl", "--server", "prod", "--yes"}, strings.NewReader(""), new(strings.Builder)); err != nil {
		t.Fatal(err)
	}
	if args, _ := os.ReadFile(runs); !strings.Contains(string(args), "'keys' 'rm' 'SHA256:a'") {
		t.Errorf("ssh ran %q, want carl's fingerprint", args)
	}
}

// TestHereKeysTooLong: more than 64 KiB on stdin stops, and is never cut
// off into a key.
func TestHereKeysTooLong(t *testing.T) {
	long := strings.NewReader(strings.Repeat("A", 64<<10+1))
	err := hereKeys([]string{"set", "--name", "anna"}, long, new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "more than 64 KiB") {
		t.Errorf("got %v", err)
	}
}
