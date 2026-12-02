package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	for _, want := range []string{"prod\n", "web-1\n", "anna  SHA256:a", "unknown  SHA256:b", "moin keys rename <fingerprint> <name> --server prod"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("moin keys printed no %q:\n%s", want, out.String())
		}
	}
}

// annaPub is a public key file, for keys add.
const annaPub = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAGG731IogRs7r8X4vgdXNFC220RRhY21xST0T/5kGID anna@laptop\n"

// fakeKeysSSH is a server for keys add, rename and rm: it answers list
// to `here keys`, bob's key to `here keys set` and `here keys rename`,
// and anna's to `here keys rm`. It
// returns the file of ssh's runs, and the .pub file of anna.
func fakeKeysSSH(t *testing.T, list string) (runs, file string) {
	testLaptop(t)
	dir := t.TempDir()
	runs = filepath.Join(dir, "runs")
	fake := "#!/bin/sh\n" +
		"echo \"$@\" >> " + runs + "\ncase \"$*\" in\n" +
		"*\"'keys' 'set'\"*|*\"'keys' 'rename'\"*) printf '%s' '{\"type\": \"ssh-ed25519\", \"name\": \"bob\", \"fingerprint\": \"SHA256:a\"}' ;;\n" +
		"*\"'keys' 'rm'\"*) printf '%s' '{\"type\": \"ssh-ed25519\", \"name\": \"anna\", \"fingerprint\": \"SHA256:a\"}' ;;\n" +
		"*) printf '%s' '" + list + "' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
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

// TestAddKeyThereAlready: a key on the server already stops, names it,
// and changes nothing. One without a name gets the command that names
// it, with placeholders.
func TestAddKeyThereAlready(t *testing.T) {
	pub, err := daemon.PlainKey(annaPub)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"anna": "that key is on prod already, as anna",
		"":     "that key is on prod already, as unknown. Name it: `moin keys rename <fingerprint> <name> --server prod`",
	} {
		runs, file := fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "`+name+`", "fingerprint": "`+pub.Fingerprint+`"}]`)
		err := run(t.Context(), []string{"keys", "add", file, "--name", "bob", "--server", "prod"}, strings.NewReader(""), new(strings.Builder))
		if err == nil || err.Error() != want {
			t.Errorf("a key named %q there already: got %v, want %s", name, err, want)
		}
		if args, _ := os.ReadFile(runs); strings.Contains(string(args), "'set'") {
			t.Error("a key there already reached the server")
		}
	}
}

// TestRenameKey: keys rename takes a key by its name or its fingerprint,
// sends its fingerprint with the new name, and says what it was called.
func TestRenameKey(t *testing.T) {
	list := `[{"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:a"}]`
	for _, match := range []string{"anna", "SHA256:a"} {
		runs, _ := fakeKeysSSH(t, list)
		var out strings.Builder
		if err := run(t.Context(), []string{"keys", "rename", match, "bob", "--server", "prod"}, strings.NewReader(""), terminal(&out)); err != nil {
			t.Fatal(err)
		}
		if want := "The key anna (SHA256:a) is now called bob"; !strings.Contains(out.String(), want) {
			t.Errorf("keys rename %s printed %q, want %q", match, out.String(), want)
		}
		if args, _ := os.ReadFile(runs); !strings.Contains(string(args), "'keys' 'rename' 'SHA256:a' 'bob'") {
			t.Errorf("ssh ran %q, want the fingerprint and the new name", args)
		}
	}
}

// TestRenameKeyNeedsOneKey: a name that cannot name a key, a key that
// is not there and a name of two keys stop on the laptop. Two keys are
// listed, with a placeholder for the fingerprint.
func TestRenameKeyNeedsOneKey(t *testing.T) {
	runs, _ := fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:b"}, {"type": "ssh-rsa", "name": "anna", "fingerprint": "SHA256:c"}, {"type": "ssh-ed25519", "name": "carl", "fingerprint": "SHA256:a"}]`)
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"carl", "carl smith"}, `"carl smith" cannot name a key`},
		{[]string{"bob", "zed"}, `prod has no key "bob"`},
		{[]string{"SHA256:z", "zed"}, `prod has no key "SHA256:z"`},
		{[]string{"anna", "zed"}, "2 keys are called anna: ssh-ed25519 SHA256:b, ssh-rsa SHA256:c. Pick the one you mean by its fingerprint: `moin keys rename <fingerprint> <new-name> --server prod`"},
		{[]string{"carl"}, "usage:"},
	} {
		err := run(t.Context(), append([]string{"keys", "rename", "--server", "prod"}, c.args...), strings.NewReader(""), new(strings.Builder))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("keys rename %q: got %v, want %s", c.args, err, c.want)
		}
	}
	if args, _ := os.ReadFile(runs); strings.Contains(string(args), "'rename'") {
		t.Error("a rename that is not one key reached the server")
	}
}

// TestRemoveKeySaysWhatToChange: keys rm asks first and names the key,
// also by its fingerprint. After it, moin says what the key could read,
// which no command takes back. The key goes by its fingerprint.
func TestRemoveKeySaysWhatToChange(t *testing.T) {
	runs, _ := fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:a"}]`)
	err := run(t.Context(), []string{"keys", "rm", "SHA256:a", "--server", "prod"}, strings.NewReader(""), new(strings.Builder))
	if err == nil || !strings.Contains(err.Error(), "Remove the key anna (SHA256:a) from prod? It can no longer log in.") {
		t.Errorf("keys rm without --yes: got %v", err)
	}
	if args, _ := os.ReadFile(runs); strings.Contains(string(args), "'rm'") {
		t.Error("a key went without a yes")
	}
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

// TestRemoveKeyNeedsOneKey: an empty name, a name of no key and a name
// of two keys stop on the laptop. One key on two lines is one key, and
// goes by its fingerprint.
func TestRemoveKeyNeedsOneKey(t *testing.T) {
	runs, _ := fakeKeysSSH(t, `[{"type": "ssh-ed25519", "name": "", "fingerprint": "SHA256:x"}, {"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:b"}, {"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:c"}, {"type": "ssh-ed25519", "name": "carl", "fingerprint": "SHA256:a"}, {"type": "ssh-ed25519", "name": "carl", "fingerprint": "SHA256:a"}]`)
	for name, want := range map[string]string{
		"":     "usage:",
		"bob":  `prod has no key "bob"`,
		"anna": "2 keys are called anna: ssh-ed25519 SHA256:b, ssh-ed25519 SHA256:c. Pick the one you mean by its fingerprint: `moin keys rm <fingerprint> --server prod`",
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
