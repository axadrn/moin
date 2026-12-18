package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVisitCodes(t *testing.T) {
	up := tlsServer(t, func(http.ResponseWriter, *http.Request) {})
	bad := tlsServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	stop := make(chan struct{})
	hangs := tlsServer(t, func(http.ResponseWriter, *http.Request) { <-stop })
	t.Cleanup(func() { close(stop) })
	resets := tlsServer(t, func(w http.ResponseWriter, _ *http.Request) {
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	})
	silent := silentPort(t)
	refused := closedPort(t)
	roots := x509.NewCertPool()
	for _, s := range []*httptest.Server{up, bad, hangs, resets} {
		roots.AddCert(s.Certificate())
	}

	cases := []struct {
		name, domain, code, reason string
		visitor                    *Visitor
	}{
		{"up", host(up), "", "", testVisitor(roots)},
		{"no address", "shop.example.com", "dns", "DNS has no address for shop.example.com", testVisitor(roots)},
		{"private", host(up), "private", "the domain points at a private address", NewVisitor(1)},
		{"refused", refused, "connect", "connection refused", testVisitor(roots)},
		{"bad certificate", host(up), "tls", "the HTTPS certificate is not valid", testVisitor(x509.NewCertPool())},
		{"no handshake", silent, "tls", "no TLS handshake within 5s", testVisitor(roots)},
		{"no answer", host(hangs), "answer", "connected, no answer within 10s", testVisitor(roots)},
		{"closed after connect", host(resets), "answer", "", testVisitor(roots)},
		{"5xx", host(bad), "status", "HTTP 502", testVisitor(roots)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, reason := c.visitor.Visit(context.Background(), c.domain)
			if code != c.code || (c.reason != "" && reason != c.reason) {
				t.Errorf("got %q %q, want %q %q", code, reason, c.code, c.reason)
			}
		})
	}
}

func tlsServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	s := httptest.NewTLSServer(handler)
	t.Cleanup(s.Close)
	return s
}

func testVisitor(roots *x509.CertPool) *Visitor {
	v := NewVisitor(1)
	v.client.Timeout = time.Second
	transport := v.client.Transport.(*http.Transport)
	noDNS := &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no DNS here") }}
	transport.DialContext = (&net.Dialer{Timeout: time.Second, Resolver: noDNS}).DialContext
	transport.TLSHandshakeTimeout = 500 * time.Millisecond
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	return v
}

func host(s *httptest.Server) string {
	return strings.TrimPrefix(s.URL, "https://")
}

func closedPort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	return address
}

func silentPort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		var held []net.Conn
		defer func() {
			for _, c := range held {
				c.Close()
			}
		}()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()
	return l.Addr().String()
}
