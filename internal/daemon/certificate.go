package daemon

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

var (
	certificateWait = time.Minute
	certificateTick = 2 * time.Second
)

func (a *apps) waitForNewCertificates(ctx context.Context, before protocol.Detected, addresses []string, verify func(context.Context, string) error, logf func(string, ...any)) []string {
	if tunnelOn() {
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
		pending = unverifiedAddresses(ctx, pending, verify)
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

func unverifiedAddresses(ctx context.Context, addresses []string, verify func(context.Context, string) error) []string {
	var missing []string
	for _, address := range addresses {
		if verify(ctx, strings.TrimPrefix(address, "https://")) != nil {
			missing = append(missing, address)
		}
	}
	return missing
}

func verifyCertificate(ctx context.Context, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{ServerName: host}}
	conn, err := dialer.DialContext(ctx, "tcp", "127.0.0.1:443")
	if err != nil {
		return err
	}
	return conn.Close()
}

const certificateLate = 14 * day

type certificateNeed struct {
	app, domain string
	end         time.Time
}

func (n certificateNeed) title() string {
	return n.domain + ": the certificate runs out on " + human.Day(n.end)
}

func (a *apps) certificateNeeds(ctx context.Context) []certificateNeed {
	if tunnelOn() {
		return nil
	}
	var needs []certificateNeed
	for _, app := range a.names() {
		needs = append(needs, a.appCertificateNeeds(ctx, app)...)
	}
	return needs
}

func (a *apps) appCertificateNeeds(ctx context.Context, app string) []certificateNeed {
	var needs []certificateNeed
	for _, domain := range a.reachable(a.live(app)) {
		certificate := servedCertificate(ctx, domain)
		if certificate != nil && runsOutSoon(certificate, time.Now()) {
			needs = append(needs, certificateNeed{app: app, domain: domain, end: certificate.NotAfter})
		}
	}
	return needs
}

func servedCertificate(ctx context.Context, domain string) *x509.Certificate {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{ServerName: domain, InsecureSkipVerify: true}}
	conn, err := dialer.DialContext(ctx, "tcp", "127.0.0.1:443")
	if err != nil {
		return nil
	}
	defer conn.Close()
	return conn.(*tls.Conn).ConnectionState().PeerCertificates[0]
}

func runsOutSoon(certificate *x509.Certificate, now time.Time) bool {
	return certificate.Subject.CommonName != "TRAEFIK DEFAULT CERT" && certificate.NotAfter.Sub(now) < certificateLate
}

func (a *apps) certificateProblems(ctx context.Context, server string) map[string]alert.Message {
	problems := map[string]alert.Message{}
	for _, need := range a.certificateNeeds(ctx) {
		problems["certificate/"+need.domain] = alert.Message{Server: server, App: need.app, Title: need.title(), Text: "The proxy did not renew it. Does the domain still point to this server? " + appCommand(need.app, "domain")}
	}
	return problems
}

func (a *apps) certificateStatusNeeds(ctx context.Context) []Need {
	var needs []Need
	for _, need := range a.certificateNeeds(ctx) {
		needs = append(needs, Need{Text: need.title() + ". The proxy did not renew it.", Command: appCommand(need.app, "domain")})
	}
	return needs
}
