package middleware

import (
	"crypto/rand"
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"github.com/a-h/templ"
	"github.com/axadrn/moin/internal/build"
)

const CSRFHeader = "X-Moin-Web"

var CookieName = build.Name + "_web"

type Security struct {
	host         string
	bootToken    string
	sessionToken string
	csrfToken    string

	mu       sync.Mutex
	bootUsed bool
}

func NewSecurity(host, bootToken, sessionToken, csrfToken string) *Security {
	return &Security{
		host:         host,
		bootToken:    bootToken,
		sessionToken: sessionToken,
		csrfToken:    csrfToken,
	}
}

func (s *Security) Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(s.host) || r.Host != s.host {
			http.Error(w, "open this page from the local address printed in your terminal", http.StatusForbidden)
			return
		}
		nonce := rand.Text()
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy(nonce))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "geolocation=(), microphone=(), camera=(), payment=(), usb=(), magnetometer=()")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Cache-Control", "no-store")
		ctx := templ.WithNonce(r.Context(), nonce)

		if r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.Query().Has("token") {
			tokens := r.URL.Query()["token"]
			if len(tokens) != 1 || !s.consumeBootToken(tokens[0]) {
				http.Error(w, "this link is not valid or was already used", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{
				Name:     CookieName,
				Value:    s.sessionToken,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}

		if !s.hasValidSession(r) {
			http.Error(w, "open the link from your terminal first", http.StatusForbidden)
			return
		}

		if !s.hasAllowedOrigin(r) {
			http.Error(w, "request blocked; reload the page and try again", http.StatusForbidden)
			return
		}

		if !isSafeMethod(r.Method) && !s.checkPOST(r) {
			http.Error(w, "request blocked; reload the page and try again", http.StatusForbidden)
			return
		}

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isLoopbackHost(hostPort string) bool {
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil || port == "" {
		return false
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

func (s *Security) consumeBootToken(given string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bootUsed || s.bootToken == "" || s.sessionToken == "" {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(given), []byte(s.bootToken)) != 1 {
		return false
	}
	s.bootUsed = true
	return true
}

func (s *Security) hasValidSession(r *http.Request) bool {
	if s.sessionToken == "" {
		return false
	}
	cookies := r.CookiesNamed(CookieName)
	if len(cookies) != 1 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cookies[0].Value), []byte(s.sessionToken)) == 1
}

func (s *Security) hasAllowedOrigin(r *http.Request) bool {
	expectedOrigin := "http://" + s.host
	for _, origin := range r.Header.Values("Origin") {
		if origin != expectedOrigin {
			return false
		}
	}
	return true
}

func isSafeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

func (s *Security) checkPOST(r *http.Request) bool {
	if s.csrfToken == "" {
		return false
	}
	for _, site := range r.Header.Values("Sec-Fetch-Site") {
		if site != "same-origin" {
			return false
		}
	}
	tokens := r.Header.Values(CSRFHeader)
	if len(tokens) != 1 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(tokens[0]), []byte(s.csrfToken)) == 1
}

func contentSecurityPolicy(nonce string) string {
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self' 'nonce-" + nonce + "'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data:",
		"font-src 'self' data:",
		"connect-src 'self'",
		"object-src 'none'",
		"frame-ancestors 'none'",
		"base-uri 'self'",
		"form-action 'self'",
	}, "; ")
}
