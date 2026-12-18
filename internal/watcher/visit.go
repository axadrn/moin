package watcher

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"syscall"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const visitTimeout = 10 * time.Second

type Visitor struct {
	client *http.Client
	slots  chan struct{}
}

func NewVisitor(atOnce int) *Visitor {
	return &Visitor{client: visitClient(), slots: make(chan struct{}, atOnce)}
}

func (v *Visitor) Visit(ctx context.Context, domain string) string {
	select {
	case v.slots <- struct{}{}:
		defer func() { <-v.slots }()
	case <-ctx.Done():
		return "stopped"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/", nil)
	if err != nil {
		return "not a domain"
	}
	request.Header.Set("User-Agent", build.Name+"-watcher/"+build.Version)
	response, err := v.client.Do(request)
	if err != nil {
		return visitFailure(err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	if response.StatusCode >= 500 {
		return "HTTP " + strconv.Itoa(response.StatusCode)
	}
	return ""
}

func visitClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: RefusePrivate}
	return &http.Client{
		Timeout: visitTimeout,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			DisableKeepAlives:     true,
			TLSHandshakeTimeout:   5 * time.Second,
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

func visitFailure(err error) string {
	var dnsErr *net.DNSError
	var certErr *tls.CertificateVerificationError
	var netErr net.Error
	var urlErr *url.Error
	switch {
	case errors.Is(err, errPrivate):
		return errPrivate.Error()
	case errors.As(err, &dnsErr):
		return "DNS has no address for " + dnsErr.Name
	case errors.As(err, &certErr):
		return "the HTTPS certificate is not valid"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.Is(err, syscall.ECONNRESET):
		return "connection reset"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "no answer within " + visitTimeout.String()
	case errors.As(err, &urlErr):
		return clip(urlErr.Err.Error(), maxError)
	}
	return clip(err.Error(), maxError)
}
