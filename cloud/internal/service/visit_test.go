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
		name, domain, code, want string
		statusCode               int
		fail                     bool
		visitor                  *Visitor
	}{
		{"up", host(up), "", "", http.StatusOK, false, testVisitor(roots)},
		{"no address", "shop.example.com", "", "", 0, true, testVisitor(roots)},
		{"private", host(up), "private", "the domain points at a private address", 0, true, NewVisitor(1)},
		{"refused", refused, "", "connection refused", 0, true, testVisitor(roots)},
		{"bad certificate", host(up), "", "certificate", 0, true, testVisitor(x509.NewCertPool())},
		{"no handshake", silent, "", "", 0, true, shortTimeoutVisitor(roots)},
		{"no answer", host(hangs), "", "", 0, true, testVisitor(roots)},
		{"closed after connect", host(resets), "", "", 0, true, testVisitor(roots)},
		{"5xx", host(bad), "status", "HTTP 502", http.StatusBadGateway, true, testVisitor(roots)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, reason, statusCode := c.visitor.Visit(context.Background(), c.domain)
			if code != c.code || statusCode != c.statusCode || (c.fail && reason == "") || (!c.fail && reason != "") || (c.want != "" && !strings.Contains(reason, c.want)) {
				t.Errorf("got %q %q %d, want code %q containing %q status %d", code, reason, statusCode, c.code, c.want, c.statusCode)
			}
		})
	}
}

func TestVisitorOnline(t *testing.T) {
	up := tlsServer(t, func(http.ResponseWriter, *http.Request) {})
	bad := tlsServer(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	refused := closedPort(t)
	roots := x509.NewCertPool()
	roots.AddCert(up.Certificate())
	roots.AddCert(bad.Certificate())

	cases := []struct {
		name   string
		canary []string
		hook   func(context.Context) bool
		want   bool
	}{
		{"hook true", nil, func(context.Context) bool { return true }, true},
		{"hook false", []string{up.URL}, func(context.Context) bool { return false }, false},
		{"canary up", []string{up.URL}, nil, true},
		{"canary 5xx still online", []string{bad.URL}, nil, true},
		{"first fails second up", []string{"https://" + refused + "/", up.URL}, nil, true},
		{"all unreachable", []string{"https://" + refused + "/", "https://" + refused + "/x"}, nil, false},
		{"empty canary", nil, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := testVisitor(roots)
			v.canary = c.canary
			v.online = c.hook
			if got := v.Online(context.Background()); got != c.want {
				t.Errorf("Online() = %v, want %v", got, c.want)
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
	v.client.Timeout = 5 * time.Second
	transport := v.client.Transport.(*http.Transport)
	noDNS := &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no DNS here") }}
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second, Resolver: noDNS}).DialContext
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.TLSClientConfig = &tls.Config{RootCAs: roots}
	return v
}

func shortTimeoutVisitor(roots *x509.CertPool) *Visitor {
	v := testVisitor(roots)
	v.client.Timeout = time.Second
	v.client.Transport.(*http.Transport).TLSHandshakeTimeout = 500 * time.Millisecond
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
