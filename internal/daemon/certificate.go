package daemon

import (
	"context"
	"crypto/tls"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/protocol"
)

// certificateWait is how long a deploy waits for the certificates of the
// app's addresses. Let's Encrypt mostly answers within 10 to 20 seconds;
// a minute covers a slow answer, and a domain whose DNS does not point
// here yet holds the deploy no longer than that.
var (
	certificateWait = time.Minute
	certificateTick = 2 * time.Second
)

// waitForNewCertificates waits for the certificates of the addresses that
// before, the app's live deploy before this one, did not have. A redeploy
// waits for nothing: the certificates of its addresses are there, or they
// wait for their DNS, and a deploy cannot hurry that. Behind a Cloudflare
// Tunnel, Cloudflare serves the certificates: nothing to wait for.
func (a *apps) waitForNewCertificates(ctx context.Context, before protocol.Detected, addresses []string, verify func(context.Context, string) error, logf func(string, ...any)) []string {
	if a.proxyMode != nil && a.proxyMode() == "tunnel" {
		return nil
	}
	old := a.addresses(before)
	var fresh []string
	for _, address := range addresses {
		if !slices.Contains(old, address) {
			fresh = append(fresh, address)
		}
	}
	return waitForCertificates(ctx, fresh, verify, logf)
}

// waitForCertificates waits until the proxy serves a valid certificate for
// every address, at most certificateWait, and returns the addresses still
// without one. It says "waiting for the certificate" only when one is
// missing.
func waitForCertificates(ctx context.Context, addresses []string, verify func(context.Context, string) error, logf func(string, ...any)) []string {
	deadline := time.Now().Add(certificateWait)
	pending := addresses
	for first := true; ; first = false {
		var missing []string
		for _, address := range pending {
			if verify(ctx, strings.TrimPrefix(address, "https://")) != nil {
				missing = append(missing, address)
			}
		}
		pending = missing
		if len(pending) == 0 || ctx.Err() != nil || time.Now().After(deadline) {
			return pending
		}
		if first {
			logf("waiting for the certificate")
		}
		select {
		case <-ctx.Done():
			return pending
		case <-time.After(certificateTick):
		}
	}
}

// verifyCertificate asks the proxy on this server for host's certificate
// and checks it as a browser does: for that name, against the system's
// roots. Until Let's Encrypt answers, the proxy serves its own
// self-signed one, which fails.
func verifyCertificate(ctx context.Context, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{ServerName: host}}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", envOr("HTTPS_PORT", "443")))
	if err != nil {
		return err
	}
	return conn.Close()
}
