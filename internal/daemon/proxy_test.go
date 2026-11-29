package daemon

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProxyFlags(t *testing.T) {
	direct := strings.Join(proxyFlags("direct"), " ")
	for _, want := range []string{"--entrypoints.websecure.http.tls.certresolver=le", "--certificatesresolvers.le.acme.httpchallenge=true", "--entrypoints." + tunnelEntrypoint + ".address"} {
		if !strings.Contains(direct, want) {
			t.Errorf("direct flags miss %q: %s", want, direct)
		}
	}
	// Behind a tunnel Let's Encrypt can't reach the server, so asking it
	// for certificates only fails, again and again.
	tunnel := proxyFlags("tunnel")
	for _, flag := range tunnel {
		if strings.Contains(flag, "certresolver") || strings.Contains(flag, "certificatesresolvers") {
			t.Errorf("tunnel flags hold %q", flag)
		}
	}
	if !slices.Contains(tunnel, "--entrypoints."+tunnelEntrypoint+".address=:"+tunnelPort) {
		t.Errorf("tunnel flags miss the tunnel entrypoint: %v", tunnel)
	}
}

// TestRoutersLeaveTLSToTheEntrypoint: a router with a TLS section of its
// own ignores the entrypoint's, certresolver included, so Let's Encrypt was
// never asked for a new domain. The router sets none.
func TestRoutersLeaveTLSToTheEntrypoint(t *testing.T) {
	service := map[string]any{}
	addRouters(map[string]any{}, service, routes{app: "shop", router: project("shop"), domains: []string{"shop.example.com"}, port: 8080})
	labels, _ := service["labels"].(map[string]any)
	if len(labels) == 0 {
		t.Fatalf("no labels: %v", service)
	}
	for key := range labels {
		if strings.Contains(key, ".tls") {
			t.Errorf("router label %s: it hides the entrypoint's certresolver", key)
		}
	}
}

// A port another program listens on stops the proxy with what to do,
// before Docker fails on it.
func TestPortFree(t *testing.T) {
	taken, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(taken.Addr().String())
	if err := portFree(port); err == nil || !strings.Contains(err.Error(), "taken by another program") {
		t.Errorf("taken: %v", err)
	}
	taken.Close()
	if err := portFree(port); err != nil {
		t.Errorf("free: %v", err)
	}
}

// A command that fails gives its last line as the reason, like Docker's
// error after the lines of a pull.
func TestRunGivesTheLastLine(t *testing.T) {
	a := newApps(t.TempDir())
	_, err := a.output(t.Context(), "sh", "-c", "echo pulling >&2; echo 'port is already allocated' >&2; exit 1")
	if err == nil || err.Error() != "port is already allocated" {
		t.Errorf("output: %v", err)
	}
	dir := t.TempDir()
	fake := "#!/bin/sh\necho 'Pulling web'\necho 'manifest unknown' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	err = a.run(t.Context(), func(string, ...any) {}, nil, "pull")
	var exit *exec.ExitError
	if err == nil || !strings.HasPrefix(err.Error(), "manifest unknown: ") || !errors.As(err, &exit) {
		t.Errorf("run: %v", err)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := a.run(stopped, func(string, ...any) {}, nil, "pull"); err == nil || strings.Contains(err.Error(), "manifest") {
		t.Errorf("a stopped run: %v", err)
	}
}
