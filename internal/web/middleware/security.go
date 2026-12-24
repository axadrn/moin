package middleware

import (
	"crypto/rand"
	"crypto/subtle"
	"net/http"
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
		if r.Host != s.host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		nonce := rand.Text()
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy(nonce))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		ctx := templ.WithNonce(r.Context(), nonce)

		if r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.Query().Has("token") {
			if !s.consumeBootToken(r.URL.Query().Get("token")) {
				http.Error(w, "forbidden", http.StatusForbidden)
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

		cookie, err := r.Cookie(CookieName)
		if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(s.sessionToken)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			if !s.checkPOST(r) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Security) consumeBootToken(given string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bootUsed {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(given), []byte(s.bootToken)) != 1 {
		return false
	}
	s.bootUsed = true
	return true
}

func (s *Security) checkPOST(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+s.host {
		return false
	}
	given := r.Header.Get(CSRFHeader)
	return subtle.ConstantTimeCompare([]byte(given), []byte(s.csrfToken)) == 1
}

func contentSecurityPolicy(nonce string) string {
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self' 'nonce-" + nonce + "'",
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data:",
		"font-src 'self' data:",
		"connect-src 'self'",
		"frame-ancestors 'none'",
		"base-uri 'self'",
		"form-action 'self'",
	}, "; ")
}
