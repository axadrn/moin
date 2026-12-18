package watcher

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const (
	cookieName  = build.Name + "-watcher"
	signedInFor = 30 * 24 * time.Hour
	wrongWait   = time.Second
)

func signKey(password string) []byte {
	key := sha256.Sum256([]byte(build.Name + " watcher sign-in\x00" + password))
	return key[:]
}

func (s *site) signature(until string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(until))
	return hex.EncodeToString(mac.Sum(nil))
}

func (s *site) cookie(then time.Time) string {
	until := strconv.FormatInt(then.Unix(), 10)
	return until + "." + s.signature(until)
}

func (s *site) signedIn(r *http.Request) bool {
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	until, signature, ok := strings.Cut(cookie.Value, ".")
	if !ok || !hmac.Equal([]byte(signature), []byte(s.signature(until))) {
		return false
	}
	unix, err := strconv.ParseInt(until, 10, 64)
	return err == nil && time.Now().Before(time.Unix(unix, 0))
}

func (s *site) loginPage(rw http.ResponseWriter, r *http.Request) {
	show(rw, r, siteLogin(s.configPath, ""))
}

func (s *site) login(rw http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.PostFormValue("password")), []byte(s.config.Password)) != 1 {
		time.Sleep(wrongWait)
		show(rw, r, siteLogin(s.configPath, "Wrong password."))
		return
	}
	http.SetCookie(rw, &http.Cookie{Name: cookieName, Value: s.cookie(time.Now().Add(signedInFor)), Path: "/",
		MaxAge: int(signedInFor.Seconds()), HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
	http.Redirect(rw, r, "/", http.StatusSeeOther)
}

func (s *site) logout(rw http.ResponseWriter, r *http.Request) {
	http.SetCookie(rw, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
	http.Redirect(rw, r, "/login", http.StatusSeeOther)
}

func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}
