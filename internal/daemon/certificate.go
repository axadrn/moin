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

var (
	certificateWait = time.Minute
	certificateTick = 2 * time.Second
)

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
