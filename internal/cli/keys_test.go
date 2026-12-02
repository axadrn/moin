package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

// TestAddKeyNeedsAName: keys add stops without a name, and with one that
// cannot name a key, before it reaches the server. The name goes to the
// server with the key.
func TestAddKeyNeedsAName(t *testing.T) {
	runs := fakeSSH(t, `{"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:a"}`)
	file := filepath.Join(t.TempDir(), "anna.pub")
	if err := os.WriteFile(file, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPQ1nX3Lf2mZ0bQ4c8yK3sN5rT7uW9xY1zA2bC4dE6fG anna@laptop\n"), 0o600); err != nil {
		t.Fatal(err)
	}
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
	if err := run(t.Context(), []string{"keys", "add", file, "--name", "anna", "--server", "prod"}, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "anna may log in to prod as root now") {
		t.Errorf("keys add printed %q", out.String())
	}
	if args, _ := os.ReadFile(runs); !strings.Contains(string(args), "'keys' 'add' '--name' 'anna'") {
		t.Errorf("ssh ran %q, want the name with the key", args)
	}
}

// TestRemoveKeySaysWhatToChange: after keys rm, moin says what the key
// could read, which no command takes back.
func TestRemoveKeySaysWhatToChange(t *testing.T) {
	fakeSSH(t, `{"type": "ssh-ed25519", "name": "anna", "fingerprint": "SHA256:a"}`)
	var out strings.Builder
	if err := run(t.Context(), []string{"keys", "rm", "anna", "--server", "prod", "--yes"}, strings.NewReader(""), terminal(&out)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"anna can no longer log in to prod", "the env values", "the bucket's secret key", "your backup key", "the registry and watcher tokens", "tailnet", "moin cloud", "docs/teams#someone-leaves"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("keys rm printed no %q:\n%s", want, out.String())
		}
	}
}
