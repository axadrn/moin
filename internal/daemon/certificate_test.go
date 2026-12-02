package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

// A deploy waits only for the addresses the deploy before did not have:
// a redeploy waits for nothing, a new domain waits alone. Behind a
// Cloudflare Tunnel nothing waits.
func TestOnlyNewAddressesWaitForTheirCertificate(t *testing.T) {
	fastCertificates(t)
	a := newApps(t.TempDir())
	live := protocol.Detected{Domains: []string{"shop.example.com"}, Instant: "shop.203-0-113-7.sslip.io"}
	for _, test := range []struct {
		name, mode string
		before     protocol.Detected
		addresses  []string
		want       []string
	}{
		{"first deploy", "direct", protocol.Detected{}, []string{"https://shop.203-0-113-7.sslip.io"}, []string{"shop.203-0-113-7.sslip.io"}},
		{"redeploy", "direct", live, []string{"https://shop.example.com", "https://shop.203-0-113-7.sslip.io"}, nil},
		{"new domain", "direct", live, []string{"https://shop.example.com", "https://www.example.com", "https://shop.203-0-113-7.sslip.io"}, []string{"www.example.com"}},
		{"tunnel", "tunnel", protocol.Detected{}, []string{"https://www.example.com"}, nil},
	} {
		a.proxyMode = func() string { return test.mode }
		var asked []string
		verify := func(_ context.Context, host string) error {
			asked = append(asked, host)
			return nil
		}
		a.waitForNewCertificates(context.Background(), test.before, test.addresses, verify, func(string, ...any) {})
		if !slices.Equal(asked, test.want) {
			t.Errorf("%s: asked for %v, want %v", test.name, asked, test.want)
		}
	}
}

// fastCertificates makes the wait short for a test.
func fastCertificates(t *testing.T) {
	wait, tick := certificateWait, certificateTick
	certificateWait, certificateTick = 50*time.Millisecond, time.Millisecond
	t.Cleanup(func() { certificateWait, certificateTick = wait, tick })
}

// Addresses whose certificates are there wait for nothing and say
// nothing.
func TestCertificatesThereWaitForNothing(t *testing.T) {
	fastCertificates(t)
	var hosts, lines []string
	verify := func(_ context.Context, host string) error {
		hosts = append(hosts, host)
		return nil
	}
	logf := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	pending := waitForCertificates(context.Background(), []string{"https://shop.example.com", "https://shop.203-0-113-7.sslip.io"}, verify, logf)
	if len(pending) != 0 || len(lines) != 0 {
		t.Errorf("pending %v, lines %v", pending, lines)
	}
	if !slices.Equal(hosts, []string{"shop.example.com", "shop.203-0-113-7.sslip.io"}) {
		t.Errorf("asked for %v", hosts)
	}
}

// A new address waits until Let's Encrypt answers, and says so once.
func TestCertificateWaitEndsWhenItComes(t *testing.T) {
	fastCertificates(t)
	certificateWait = time.Minute
	tries := 0
	verify := func(context.Context, string) error {
		tries++
		if tries < 3 {
			return errors.New("self-signed")
		}
		return nil
	}
	var lines []string
	logf := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	pending := waitForCertificates(context.Background(), []string{"https://shop.example.com"}, verify, logf)
	if len(pending) != 0 || tries != 3 {
		t.Errorf("pending %v after %d tries", pending, tries)
	}
	if !slices.Equal(lines, []string{"waiting for the certificate"}) {
		t.Errorf("said %v", lines)
	}
}

// When the time is up, the deploy ends with the addresses still without a
// certificate, and asks no more for those that have one.
func TestCertificateWaitEndsInTime(t *testing.T) {
	fastCertificates(t)
	asked := map[string]int{}
	verify := func(_ context.Context, host string) error {
		asked[host]++
		if host == "shop.example.com" {
			return errors.New("self-signed")
		}
		return nil
	}
	pending := waitForCertificates(context.Background(), []string{"https://shop.example.com", "https://shop.203-0-113-7.sslip.io"}, verify, func(string, ...any) {})
	if !slices.Equal(pending, []string{"https://shop.example.com"}) {
		t.Errorf("pending %v", pending)
	}
	if asked["shop.203-0-113-7.sslip.io"] != 1 || asked["shop.example.com"] < 2 {
		t.Errorf("asked %v", asked)
	}
}

// A deploy whose command stops stops waiting.
func TestCertificateWaitStopsWithTheDeploy(t *testing.T) {
	fastCertificates(t)
	certificateWait = time.Minute
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	verify := func(context.Context, string) error { return errors.New("self-signed") }
	pending := waitForCertificates(ctx, []string{"https://shop.example.com"}, verify, func(string, ...any) {})
	if len(pending) != 1 {
		t.Errorf("pending %v", pending)
	}
}

// A self-signed certificate, like the one the proxy serves until Let's
// Encrypt answers, does not count.
func TestASelfSignedCertificateFails(t *testing.T) {
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	address, _ := url.Parse(server.URL)
	t.Setenv(strings.ToUpper(build.Name)+"_HTTPS_PORT", address.Port())
	err := verifyCertificate(context.Background(), "shop.example.com")
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("got %v", err)
	}
}
