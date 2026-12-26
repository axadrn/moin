package service

import (
	"context"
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
	"github.com/axadrn/moin/internal/netutil"
)

const (
	visitTimeout     = 10 * time.Second
	dialTimeout      = 5 * time.Second
	handshakeTimeout = 5 * time.Second
	canaryTimeout    = 3 * time.Second
)

type Visitor struct {
	client *http.Client
	slots  chan struct{}
	canary []string
	online func(context.Context) bool
}

func NewVisitor(atOnce int) *Visitor {
	dialer := &net.Dialer{Timeout: dialTimeout, Control: RefusePrivate}
	return &Visitor{
		client: &http.Client{
			Timeout: visitTimeout,
			Transport: &http.Transport{
				DialContext:           dialer.DialContext,
				DisableKeepAlives:     true,
				TLSHandshakeTimeout:   handshakeTimeout,
				ResponseHeaderTimeout: visitTimeout,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slots:  make(chan struct{}, atOnce),
		canary: []string{"https://cloudflare.com/", "https://google.com/"},
	}
}

func (v *Visitor) Online(ctx context.Context) bool {
	if v.online != nil {
		return v.online(ctx)
	}
	for _, target := range v.canary {
		if v.probe(ctx, target) {
			return true
		}
	}
	return len(v.canary) == 0
}

func (v *Visitor) probe(ctx context.Context, target string) bool {
	checkCtx, cancel := context.WithTimeout(ctx, canaryTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(checkCtx, http.MethodHead, target, nil)
	if err != nil {
		return false
	}
	request.Header.Set("User-Agent", build.Name+"-cloud/"+build.Version)
	response, err := v.client.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return true
}

func (v *Visitor) Visit(ctx context.Context, domain string) (code, reason string, statusCode int) {
	select {
	case v.slots <- struct{}{}:
		defer func() { <-v.slots }()
	case <-ctx.Done():
		return "", "stopped", 0
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+domain+"/", nil)
	if err != nil {
		return "", "not a domain", 0
	}
	request.Header.Set("User-Agent", build.Name+"-cloud/"+build.Version)
	response, err := v.client.Do(request)
	if err != nil {
		var urlErr *url.Error
		switch {
		case errors.Is(err, errPrivate):
			return "private", errPrivate.Error(), 0
		case errors.As(err, &urlErr):
			return "", clip(urlErr.Err.Error(), maxError), 0
		default:
			return "", clip(err.Error(), maxError), 0
		}
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	if response.StatusCode >= 500 {
		return "status", "HTTP " + strconv.Itoa(response.StatusCode), response.StatusCode
	}
	return "", "", response.StatusCode
}

var errPrivate = errors.New("the domain points at a private address")

func RefusePrivate(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return err
	}
	if !netutil.IsPublicIP(ip) {
		return errPrivate
	}
	return nil
}
