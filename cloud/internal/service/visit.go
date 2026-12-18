package service

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const (
	visitTimeout     = 10 * time.Second
	dialTimeout      = 5 * time.Second
	handshakeTimeout = 5 * time.Second
)

var tooSlow = map[string]string{
	"dns":     "no DNS answer within " + dialTimeout.String(),
	"connect": "no connection within " + dialTimeout.String(),
	"tls":     "no TLS handshake within " + handshakeTimeout.String(),
	"answer":  "connected, no answer within " + visitTimeout.String(),
}

type Visitor struct {
	client *http.Client
	slots  chan struct{}
}

func NewVisitor(atOnce int) *Visitor {
	return &Visitor{client: visitClient(), slots: make(chan struct{}, atOnce)}
}

func (v *Visitor) Visit(ctx context.Context, domain string) (code, reason string) {
	select {
	case v.slots <- struct{}{}:
		defer func() { <-v.slots }()
	case <-ctx.Done():
		return "dns", "stopped"
	}
	var done steps
	request, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, done.trace()), http.MethodGet, "https://"+domain+"/", nil)
	if err != nil {
		return "dns", "not a domain"
	}
	request.Header.Set("User-Agent", build.Name+"-watcher/"+build.Version)
	response, err := v.client.Do(request)
	if err != nil {
		return visitFailure(err, done.failedAt())
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	if response.StatusCode >= 500 {
		return "status", "HTTP " + strconv.Itoa(response.StatusCode)
	}
	return "", ""
}

type steps struct {
	dialed, connected, secured atomic.Bool
}

func (s *steps) trace() *httptrace.ClientTrace {
	return &httptrace.ClientTrace{
		ConnectStart: func(string, string) { s.dialed.Store(true) },
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				s.connected.Store(true)
			}
		},
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				s.secured.Store(true)
			}
		},
	}
}

func (s *steps) failedAt() string {
	switch {
	case s.secured.Load():
		return "answer"
	case s.connected.Load():
		return "tls"
	case s.dialed.Load():
		return "connect"
	}
	return "dns"
}

func visitClient() *http.Client {
	dialer := &net.Dialer{Timeout: dialTimeout, Control: RefusePrivate}
	return &http.Client{
		Timeout: visitTimeout,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			DisableKeepAlives:     true,
			TLSHandshakeTimeout:   handshakeTimeout,
			ResponseHeaderTimeout: visitTimeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var errPrivate = errors.New("the domain points at a private address")

var sharedNetwork = netip.MustParsePrefix("100.64.0.0/10")

func RefusePrivate(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	ip = ip.Unmap()
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || sharedNetwork.Contains(ip) {
		return errPrivate
	}
	return nil
}

func visitFailure(err error, step string) (code, reason string) {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var netErr net.Error
	var urlErr *url.Error
	switch {
	case errors.Is(err, errPrivate):
		return "private", errPrivate.Error()
	case errors.As(err, &netErr) && netErr.Timeout():
		return step, tooSlow[step]
	case errors.As(err, &dnsErr):
		return step, "DNS has no address for " + dnsErr.Name
	case errors.As(err, &certErr):
		return step, "the HTTPS certificate is not valid"
	case errors.Is(err, syscall.ECONNREFUSED):
		return step, "connection refused"
	case errors.Is(err, syscall.ECONNRESET):
		return step, "connection reset"
	case errors.As(err, &urlErr):
		return step, clip(urlErr.Err.Error(), maxError)
	}
	return step, clip(err.Error(), maxError)
}
