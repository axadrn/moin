package handler

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/build"
)

// cli.sh checks downloads with the keys `moin update` trusts.
func TestCLIScriptHasTheReleaseKeys(t *testing.T) {
	recorder := httptest.NewRecorder()
	CLIScript("https://moin.example.com/")(recorder, httptest.NewRequest("GET", "/cli.sh", nil))
	body, _ := io.ReadAll(recorder.Body)
	script := string(body)
	if strings.Contains(script, "%!") {
		t.Fatalf("the script has a formatting error:\n%s", script)
	}
	if !strings.Contains(script, allowedSigners(build.ReleaseKeys)+"KEYS\n") {
		t.Errorf("the script does not check with the release keys:\n%s", script)
	}
}

// When cli.sh puts moin in a folder that is not on PATH, it prints the
// one line that fixes it, for the system and the shell of the user. bash
// on a Mac runs as a login shell: it reads the first of ~/.bash_profile,
// ~/.bash_login and ~/.profile.
func TestCLIScriptPathLine(t *testing.T) {
	recorder := httptest.NewRecorder()
	CLIScript("https://moin.example.com")(recorder, httptest.NewRequest("GET", "/cli.sh", nil))
	script := recorder.Body.String()
	start, end := strings.Index(script, `case ":$PATH:" in`), strings.Index(script, `echo "Next`)
	if start < 0 || end < start {
		t.Fatalf("no PATH check in the script:\n%s", script)
	}
	hint := script[start:end]
	run := func(home, path, system, shell string) string {
		cmd := exec.Command("sh", "-c", "dir=\"$HOME/.local/bin\"\nos="+system+"\n"+hint)
		cmd.Env = []string{"HOME=" + home, "PATH=" + path, "SHELL=" + shell}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s %s: %v", system, shell, err)
		}
		return string(out)
	}
	export := func(home, rc string) string {
		return `echo 'export PATH="` + home + `/.local/bin:$PATH"' >> ` + rc
	}
	home := t.TempDir()
	withBashProfile := t.TempDir()
	if err := os.WriteFile(withBashProfile+"/.bash_profile", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	withBashLogin := t.TempDir()
	if err := os.WriteFile(withBashLogin+"/.bash_login", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ home, os, shell, want string }{
		{home, "linux", "/bin/zsh", export(home, "~/.zshrc")},
		{home, "darwin", "/bin/zsh", export(home, "~/.zshrc")},
		{home, "linux", "/usr/bin/bash", export(home, "~/.bashrc")},
		{withBashProfile, "linux", "/usr/bin/bash", export(withBashProfile, "~/.bashrc")},
		{home, "darwin", "/bin/bash", export(home, "~/.profile")},
		{withBashProfile, "darwin", "/bin/bash", export(withBashProfile, "~/.bash_profile")},
		{withBashLogin, "darwin", "/bin/bash", export(withBashLogin, "~/.bash_login")},
		{home, "darwin", "/opt/homebrew/bin/fish", `fish_add_path "` + home + `/.local/bin"`},
		{home, "linux", "/usr/bin/fish", `fish_add_path "` + home + `/.local/bin"`},
		{home, "linux", "/bin/sh", export(home, "~/.profile")},
		{home, "linux", "", export(home, "~/.profile")},
	} {
		out := run(test.home, "/usr/bin:/bin", test.os, test.shell)
		if !strings.Contains(out, "\n  "+test.want+"\n") || !strings.Contains(out, "open a new terminal") {
			t.Errorf("%s %q: %q, want %q", test.os, test.shell, out, test.want)
		}
	}
	if out := run(home, home+"/.local/bin:/usr/bin", "linux", "/bin/zsh"); out != "" {
		t.Errorf("on PATH already: %q", out)
	}
}

// update.sh checks a release of moin.run with the keys moin update trusts,
// and so does its first install on the shipping page.
func TestUpdateScriptHasTheReleaseKeys(t *testing.T) {
	for _, path := range []string{"../../deploy/update.sh", "../../content/docs/shipping.md"} {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), "<< 'KEYS'\n"+allowedSigners(build.ReleaseKeys)+"KEYS\n") {
			t.Errorf("%s does not check with the release keys", path)
		}
	}
}

// Every file of cloud/deploy ships with a release: the image of the site
// carries it in /deploy, and update.sh takes it out. .env.example is
// env.example there.
func TestDeployFilesShipWithEveryRelease(t *testing.T) {
	entries, err := os.ReadDir("../../deploy")
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile("../../deploy/update.sh")
	if err != nil {
		t.Fatal(err)
	}
	dockerfile, err := os.ReadFile("../../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dockerfile), "\nCOPY cloud/deploy /deploy\n") {
		t.Error("the Dockerfile does not copy cloud/deploy into /deploy")
	}
	var taken []string
	for line := range strings.Lines(string(script)) {
		if list, ok := strings.CutPrefix(line, `files="`); ok {
			taken = strings.Fields(strings.Trim(list, "\"\n"))
		}
	}
	for _, entry := range entries {
		name := strings.TrimPrefix(entry.Name(), ".")
		if !slices.Contains(taken, name) {
			t.Errorf("update.sh does not take %s", name)
		}
	}
	if len(taken) != len(entries) {
		t.Errorf("cloud/deploy has %d files, update.sh takes %v", len(entries), taken)
	}
}

// What scripts/sshsig.sh signs in the Deploy workflow, ssh-keygen accepts
// with the allowed signers cli.sh has, and only for the file it signed.
func TestSSHSignatureOfARelease(t *testing.T) {
	for _, tool := range []string{"openssl", "ssh-keygen"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not installed")
		}
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	sums := filepath.Join(dir, "SHA256SUMS")
	allowed := filepath.Join(dir, "allowed_signers")
	write := func(path, text string) {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(sums, "1234  moin-linux-amd64\n")
	write(allowed, allowedSigners([]string{base64.StdEncoding.EncodeToString(public)}))

	sign := exec.Command("sh", "../../../scripts/sshsig.sh", sums)
	sign.Stdin = bytes.NewReader(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	signature, err := sign.Output()
	if err != nil {
		t.Fatalf("sshsig.sh: %v", err)
	}
	write(sums+".sshsig", string(signature))

	verify := func() error {
		cmd := exec.Command("ssh-keygen", "-Y", "verify", "-f", allowed, "-I", build.Name+"-release", "-n", build.Name+"-release", "-s", sums+".sshsig")
		cmd.Stdin, _ = os.Open(sums)
		return cmd.Run()
	}
	if err := verify(); err != nil {
		t.Fatalf("ssh-keygen does not accept the signature: %v", err)
	}
	write(sums, "1234  moin-linux-amd64\n5678  moin-linux-arm64\n")
	if verify() == nil {
		t.Error("ssh-keygen accepts the signature for other checksums")
	}
}
