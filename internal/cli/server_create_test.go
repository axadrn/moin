package cli

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/provider"
	"golang.org/x/crypto/ssh"
)

type fakeProvider struct {
	places        []provider.Place
	sizes         []provider.Size
	created       provider.Created
	placesErr     error
	sizesErr      error
	createErr     error
	createCalled  bool
	gotSpec       provider.Spec
	gotSizesPlace string
}

func (f *fakeProvider) Places(context.Context) ([]provider.Place, error) {
	return f.places, f.placesErr
}

func (f *fakeProvider) Sizes(_ context.Context, place string) ([]provider.Size, error) {
	f.gotSizesPlace = place
	return f.sizes, f.sizesErr
}

func (f *fakeProvider) Create(_ context.Context, spec provider.Spec) (provider.Created, error) {
	f.createCalled = true
	f.gotSpec = spec
	return f.created, f.createErr
}

func generateTestPubKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))) + " test@laptop"
}

func stubServerCreate(t *testing.T, prov provider.Provider, gotToken *string, waitFn func(context.Context, string) error, setupFn func(context.Context, string, string, bool, io.Reader, io.Writer) (addedServer, error)) {
	t.Helper()
	prevProv, prevWait, prevSetup := newProvider, waitSSH, setupCreatedServer
	newProvider = func(name, token string) (provider.Provider, error) {
		if gotToken != nil {
			*gotToken = token
		}
		return prov, nil
	}
	if waitFn != nil {
		waitSSH = waitFn
	}
	if setupFn != nil {
		setupCreatedServer = setupFn
	}
	t.Cleanup(func() {
		newProvider = prevProv
		waitSSH = prevWait
		setupCreatedServer = prevSetup
	})
}

func TestServerCreateNoTokenFlag(t *testing.T) {
	var out strings.Builder
	err := run(context.Background(), []string{"server", "create", "--token", "secret"}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("expected unknown --token flag error, got: %v", err)
	}
}

func TestServerCreateDiscoveryAndValidationOfSSHKeys(t *testing.T) {
	pubKey := generateTestPubKey(t)

	t.Run("discovers default ed25519 key", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		sshDir := filepath.Join(home, ".ssh")
		if err := os.MkdirAll(sshDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sshDir, "id_ed25519.pub"), []byte(pubKey+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gotKey, gotPath, err := resolveSSHKey(context.Background(), "")
		if err != nil {
			t.Fatalf("resolveSSHKey: %v", err)
		}
		if gotKey != pubKey || gotPath != "~/.ssh/id_ed25519.pub" {
			t.Fatalf("got (%q, %q)", gotKey, gotPath)
		}
	})

	t.Run("falls back to rsa key", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		sshDir := filepath.Join(home, ".ssh")
		if err := os.MkdirAll(sshDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sshDir, "id_rsa.pub"), []byte(pubKey+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		gotKey, gotPath, err := resolveSSHKey(context.Background(), "")
		if err != nil {
			t.Fatalf("resolveSSHKey: %v", err)
		}
		if gotKey != pubKey || gotPath != "~/.ssh/id_rsa.pub" {
			t.Fatalf("got (%q, %q)", gotKey, gotPath)
		}
	})

	t.Run("rejects invalid key file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "id_ed25519")
		if err := os.WriteFile(file, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, err := resolveSSHKey(context.Background(), file)
		if err == nil || !strings.Contains(err.Error(), "not a public SSH key") {
			t.Fatalf("expected invalid key error, got: %v", err)
		}
	})

	t.Run("errors when no key found without terminal", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		_, _, err := resolveSSHKey(context.Background(), "")
		if err == nil || !strings.Contains(err.Error(), "--key") {
			t.Fatalf("expected missing key error, got: %v", err)
		}
	})
}

func TestServerCreateTokenLookup(t *testing.T) {
	t.Run("reads from provider env var", func(t *testing.T) {
		t.Setenv("HCLOUD_TOKEN", "env-token-123")
		got, err := readProviderToken(context.Background(), strings.NewReader(""), "hetzner")
		if err != nil || got != "env-token-123" {
			t.Fatalf("got %q, %v", got, err)
		}
	})

	t.Run("reads from piped stdin when env unset", func(t *testing.T) {
		t.Setenv("VULTR_API_KEY", "")
		got, err := readProviderToken(context.Background(), strings.NewReader("stdin-token-456\n"), "vultr")
		if err != nil || got != "stdin-token-456" {
			t.Fatalf("got %q, %v", got, err)
		}
	})

	t.Run("errors on empty token", func(t *testing.T) {
		t.Setenv("LINODE_TOKEN", "")
		_, err := readProviderToken(context.Background(), strings.NewReader("\n"), "linode")
		if err == nil || !strings.Contains(err.Error(), "LINODE_TOKEN") {
			t.Fatalf("expected missing token error mentioning LINODE_TOKEN, got: %v", err)
		}
	})
}

func TestServerCreateValidatesNameBeforeCallingProvider(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HCLOUD_TOKEN", "tok-secret")
	keyFile := filepath.Join(t.TempDir(), "id.pub")
	if err := os.WriteFile(keyFile, []byte(generateTestPubKey(t)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeServers([]serverLine{{name: "web-1", target: "root@203.0.113.1"}}); err != nil {
		t.Fatal(err)
	}

	t.Run("invalid server name", func(t *testing.T) {
		fake := &fakeProvider{
			places: []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:  []provider.Size{{ID: "cx22", Label: "2 vCPU", Price: "€4.51/mo"}},
		}
		stubServerCreate(t, fake, nil, nil, nil)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
			"--name", "Bad_Name", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "not a valid name") {
			t.Fatalf("expected invalid name error, got: %v", err)
		}
		if fake.createCalled {
			t.Fatal("provider.Create must not be called for invalid name")
		}
	})

	t.Run("duplicate server name", func(t *testing.T) {
		fake := &fakeProvider{
			places: []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:  []provider.Size{{ID: "cx22", Label: "2 vCPU", Price: "€4.51/mo"}},
		}
		stubServerCreate(t, fake, nil, nil, nil)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
			"--name", "web-1", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "already") {
			t.Fatalf("expected duplicate name error, got: %v", err)
		}
		if fake.createCalled {
			t.Fatal("provider.Create must not be called for already-taken name")
		}
	})
}

func TestServerCreateFlowAndJSON(t *testing.T) {
	pubKey := generateTestPubKey(t)
	keyFile := filepath.Join(t.TempDir(), "id.pub")
	if err := os.WriteFile(keyFile, []byte(pubKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("human summary", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "super-secret-token")
		fake := &fakeProvider{
			places:  []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:   []provider.Size{{ID: "cx22", Label: "2 vCPU, 4 GB RAM, 40 GB disk", Price: "€4.51/mo"}},
			created: provider.Created{ID: "srv-42", IP: "203.0.113.99"},
		}
		var gotToken, waitedTarget, setupTarget, setupName string
		stubServerCreate(t, fake, &gotToken,
			func(_ context.Context, target string) error {
				waitedTarget = target
				return nil
			},
			func(_ context.Context, target, name string, yes bool, _ io.Reader, _ io.Writer) (addedServer, error) {
				setupTarget, setupName = target, name
				if !yes {
					t.Error("expected yes=true when handing off to addServerTarget")
				}
				return addedServer{name: name, target: target, fresh: true}, nil
			},
		)

		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
			"--name", "web-2", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err != nil {
			t.Fatalf("create failed: %v", err)
		}
		if gotToken != "super-secret-token" {
			t.Fatalf("token = %q", gotToken)
		}
		if fake.gotSpec.Name != "web-2" || fake.gotSpec.Place != "fsn1" || fake.gotSpec.Size != "cx22" || fake.gotSpec.SSHKey != pubKey {
			t.Fatalf("unexpected spec: %+v", fake.gotSpec)
		}
		if waitedTarget != "root@203.0.113.99" || setupTarget != "root@203.0.113.99" || setupName != "web-2" {
			t.Fatalf("wait=%q setup=(%q,%q)", waitedTarget, setupTarget, setupName)
		}
		if strings.Contains(out.String(), "super-secret-token") {
			t.Fatal("token leaked into stdout")
		}
		if !strings.Contains(out.String(), "web-2") || !strings.Contains(out.String(), "203.0.113.99") {
			t.Fatalf("unexpected output: %q", out.String())
		}
	})

	t.Run("json output", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("DIGITALOCEAN_ACCESS_TOKEN", "do-secret")
		fake := &fakeProvider{
			places:  []provider.Place{{ID: "fra1", Name: "Frankfurt 1"}},
			sizes:   []provider.Size{{ID: "s-1vcpu-1gb", Label: "1 vCPU", Price: "$6/mo"}},
			created: provider.Created{ID: "900", IP: "203.0.113.77"},
		}
		stubServerCreate(t, fake, nil,
			func(context.Context, string) error { return nil },
			func(_ context.Context, target, name string, _ bool, _ io.Reader, _ io.Writer) (addedServer, error) {
				return addedServer{name: name, target: target, fresh: true}, nil
			},
		)

		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "digitalocean", "--place", "fra1", "--size", "s-1vcpu-1gb",
			"--name", "app-1", "--key", keyFile, "--yes", "--json",
		}, strings.NewReader(""), &out)
		if err != nil {
			if strings.Contains(err.Error(), "do-secret") {
				t.Fatalf("token leaked into error output: %v", err)
			}
			t.Fatalf("create --json failed: %v", err)
		}
		if strings.Contains(out.String(), "do-secret") {
			t.Fatal("token leaked into json stdout")
		}
		var got createdServer
		if err := json.Unmarshal([]byte(out.String()), &got); err != nil {
			t.Fatalf("invalid json %q: %v", out.String(), err)
		}
		if got.Name != "app-1" || got.Provider != "digitalocean" || got.Place != "fra1" || got.Size != "s-1vcpu-1gb" || got.ID != "900" || got.IP != "203.0.113.77" || got.Target != "root@203.0.113.77" {
			t.Fatalf("unexpected json payload: %+v", got)
		}
	})

	t.Run("error output never leaks token", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("DIGITALOCEAN_ACCESS_TOKEN", "do-secret")
		fake := &fakeProvider{
			places:    []provider.Place{{ID: "fra1", Name: "Frankfurt 1"}},
			sizes:     []provider.Size{{ID: "s-1vcpu-1gb", Label: "1 vCPU", Price: "$6/mo"}},
			createErr: errors.New("provider rejected request"),
		}
		stubServerCreate(t, fake, nil, nil, nil)

		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "digitalocean", "--place", "fra1", "--size", "s-1vcpu-1gb",
			"--name", "app-err", "--key", keyFile, "--yes", "--json",
		}, strings.NewReader(""), &out)
		if err == nil {
			t.Fatal("expected create error")
		}
		if strings.Contains(err.Error(), "do-secret") {
			t.Fatalf("token leaked into error output: %v", err)
		}
		if strings.Contains(out.String(), "do-secret") {
			t.Fatalf("token leaked into stdout: %q", out.String())
		}
	})
}

func TestServerCreateErrorPaths(t *testing.T) {
	pubKey := generateTestPubKey(t)
	keyFile := filepath.Join(t.TempDir(), "id.pub")
	if err := os.WriteFile(keyFile, []byte(pubKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("unknown provider", func(t *testing.T) {
		var out strings.Builder
		err := run(context.Background(), []string{"server", "create", "--provider", "bogus"}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "unknown provider") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("unknown place", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "tok")
		fake := &fakeProvider{places: []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}}}
		stubServerCreate(t, fake, nil, nil, nil)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "mars1", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "unknown place") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("unknown size", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "tok")
		fake := &fakeProvider{
			places: []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:  []provider.Size{{ID: "cx22", Label: "2 vCPU"}},
		}
		stubServerCreate(t, fake, nil, nil, nil)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "mega-99", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "unknown size") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("requires --yes without terminal", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "tok")
		fake := &fakeProvider{
			places: []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:  []provider.Size{{ID: "cx22", Label: "2 vCPU", Price: "€4.51/mo"}},
		}
		stubServerCreate(t, fake, nil, nil, nil)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
			"--name", "web-3", "--key", keyFile,
		}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "--yes") {
			t.Fatalf("expected --yes error, got: %v", err)
		}
		if fake.createCalled {
			t.Fatal("Create should not run without confirmation")
		}
	})

	t.Run("waitSSH failure prints server add recovery hint", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "tok")
		fake := &fakeProvider{
			places:  []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:   []provider.Size{{ID: "cx22", Label: "2 vCPU"}},
			created: provider.Created{ID: "42", IP: "203.0.113.88"},
		}
		stubServerCreate(t, fake, nil,
			func(context.Context, string) error { return errors.New("timed out") },
			nil,
		)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
			"--name", "web-4", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "server add root@203.0.113.88 --name web-4") {
			t.Fatalf("expected recovery hint, got: %v", err)
		}
	})
}

func TestServerCreateRejectsUnsafeIPs(t *testing.T) {
	pubKey := generateTestPubKey(t)
	keyFile := filepath.Join(t.TempDir(), "id.pub")
	if err := os.WriteFile(keyFile, []byte(pubKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	badIPs := []string{
		"",
		"not-an-ip",
		"-oProxyCommand=evil",
		"127.0.0.1",
		"::1",
		"::ffff:127.0.0.1",
		"169.254.169.254",
		"fe80::1",
		"0.0.0.0",
		"0.1.2.3",
		"10.0.0.5",
		"100.64.0.1",
		"255.255.255.255",
		"::",
	}

	for _, badIP := range badIPs {
		t.Run(badIP, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			t.Setenv("HCLOUD_TOKEN", "tok")
			fake := &fakeProvider{
				places:  []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
				sizes:   []provider.Size{{ID: "cx22", Label: "2 vCPU"}},
				created: provider.Created{ID: "99", IP: badIP},
			}
			waitCalled := false
			setupCalled := false
			stubServerCreate(t, fake, nil,
				func(context.Context, string) error {
					waitCalled = true
					return nil
				},
				func(context.Context, string, string, bool, io.Reader, io.Writer) (addedServer, error) {
					setupCalled = true
					return addedServer{}, nil
				},
			)
			var out strings.Builder
			err := run(context.Background(), []string{
				"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
				"--name", "web-bad", "--key", keyFile, "--yes",
			}, strings.NewReader(""), &out)
			if err == nil {
				t.Fatalf("expected error for IP %q, got nil", badIP)
			}
			if waitCalled || setupCalled {
				t.Fatalf("SSH/setup must not run for rejected IP %q", badIP)
			}
		})
	}
}

func TestServerCreateWarnsWithCreatedIDOnError(t *testing.T) {
	pubKey := generateTestPubKey(t)
	keyFile := filepath.Join(t.TempDir(), "id.pub")
	if err := os.WriteFile(keyFile, []byte(pubKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("create fails after provider allocated VM", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "tok")
		fake := &fakeProvider{
			places:    []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:     []provider.Size{{ID: "cx22", Label: "2 vCPU"}},
			created:   provider.Created{ID: "srv-paid-123"},
			createErr: errors.New("timed out waiting for server IP address"),
		}
		stubServerCreate(t, fake, nil, nil, nil)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
			"--name", "web-5", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("expected create error, got: %v", err)
		}
		if !strings.Contains(out.String(), "srv-paid-123") || !strings.Contains(out.String(), "hetzner") {
			t.Fatalf("expected warning with created ID and provider, got: %q", out.String())
		}
	})

	t.Run("create fails without server ID warns user to check provider", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "tok")
		fake := &fakeProvider{
			places:    []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:     []provider.Size{{ID: "cx22", Label: "2 vCPU"}},
			createErr: errors.New("connection reset by peer"),
		}
		stubServerCreate(t, fake, nil, nil, nil)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
			"--name", "web-6", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "connection reset by peer") {
			t.Fatalf("expected network error, got: %v", err)
		}
		if strings.Contains(out.String(), "was created on") {
			t.Fatalf("unexpected created-ID warning when no ID returned: %q", out.String())
		}
		want := "Look for web-6 in hetzner before you try again. It may already be there."
		if !strings.Contains(out.String(), want) {
			t.Fatalf("expected uncertain create warning %q, got: %q", want, out.String())
		}
	})

	t.Run("invalid IP after VM allocation still warns with ID", func(t *testing.T) {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "tok")
		fake := &fakeProvider{
			places:  []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:   []provider.Size{{ID: "cx22", Label: "2 vCPU"}},
			created: provider.Created{ID: "srv-bad-ip-9", IP: "127.0.0.1"},
		}
		stubServerCreate(t, fake, nil, nil, nil)
		var out strings.Builder
		err := run(context.Background(), []string{
			"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22",
			"--name", "web-7", "--key", keyFile, "--yes",
		}, strings.NewReader(""), &out)
		if err == nil {
			t.Fatal("expected invalid IP error")
		}
		if !strings.Contains(out.String(), "srv-bad-ip-9") || !strings.Contains(out.String(), "hetzner") {
			t.Fatalf("expected warning with created ID and provider, got: %q", out.String())
		}
	})
}

func TestWaitForSSHTimesOutWithLastErrorLine(t *testing.T) {
	dir := t.TempDir()
	fake := "#!/bin/sh\necho 'Warning: Permanently added host' >&2\necho 'Permission denied (publickey).' >&2\nexit 255\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	prevTimeout, prevInterval := sshWaitTimeout, sshWaitInterval
	sshWaitTimeout = 150 * time.Millisecond
	sshWaitInterval = 20 * time.Millisecond
	t.Cleanup(func() {
		sshWaitTimeout = prevTimeout
		sshWaitInterval = prevInterval
	})

	err := waitForSSH(context.Background(), "root@203.0.113.88")
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !strings.Contains(err.Error(), "timed out waiting for SSH") || !strings.Contains(err.Error(), "Permission denied (publickey).") {
		t.Fatalf("err = %q, want timeout with last SSH error line", err.Error())
	}
}

func TestServerCreateCustomSSHKeyHint(t *testing.T) {
	pubKey := generateTestPubKey(t)

	runCreate := func(t *testing.T, keyArg string) string {
		t.Helper()
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		t.Setenv("HCLOUD_TOKEN", "tok")
		fake := &fakeProvider{
			places:  []provider.Place{{ID: "fsn1", Name: "Falkenstein, DE"}},
			sizes:   []provider.Size{{ID: "cx22", Label: "2 vCPU"}},
			created: provider.Created{ID: "srv-1", IP: "203.0.113.50"},
		}
		stubServerCreate(t, fake, nil,
			func(context.Context, string) error { return nil },
			func(_ context.Context, target, name string, _ bool, _ io.Reader, _ io.Writer) (addedServer, error) {
				return addedServer{name: name, target: target, fresh: true}, nil
			},
		)
		args := []string{"server", "create", "--provider", "hetzner", "--place", "fsn1", "--size", "cx22", "--name", "web-key", "--yes"}
		if keyArg != "" {
			args = append(args, "--key", keyArg)
		}
		var out strings.Builder
		if err := run(context.Background(), args, strings.NewReader(""), &out); err != nil {
			t.Fatalf("create failed: %v", err)
		}
		return out.String()
	}

	t.Run("custom --key prints ssh-add hint", func(t *testing.T) {
		keyFile := filepath.Join(t.TempDir(), "custom.pub")
		if err := os.WriteFile(keyFile, []byte(pubKey+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		out := runCreate(t, keyFile)
		if !strings.Contains(out, "Using custom SSH key "+keyFile) || !strings.Contains(out, "ssh-add") {
			t.Fatalf("expected custom SSH key hint, got: %q", out)
		}
	})

	t.Run("default key does not print custom key hint", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		sshDir := filepath.Join(home, ".ssh")
		if err := os.MkdirAll(sshDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sshDir, "id_ed25519.pub"), []byte(pubKey+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		out := runCreate(t, "~/.ssh/id_ed25519.pub")
		if strings.Contains(out, "Using custom SSH key") {
			t.Fatalf("unexpected custom SSH key hint for default key: %q", out)
		}
	})
}
