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

// Signing in to `moin watcher run`: the password of its config, then a
// cookie. The cookie is a time and the watcher's signature over it. The
// watcher keeps no sessions.

const (
	// cookieName is the cookie of a sign-in.
	cookieName = build.Name + "-watcher"
	// signedInFor is how long a sign-in lasts.
	signedInFor = 30 * 24 * time.Hour
	// wrongWait is how long a wrong password waits for its answer, so
	// guessing is slow.
	wrongWait = time.Second
)

// signKey is the key that signs the cookie, made from the password. A new
// password signs everyone out.
func signKey(password string) []byte {
	key := sha256.Sum256([]byte(build.Name + " watcher sign-in\x00" + password))
	return key[:]
}

// signature is the watcher's signature over until, a Unix time.
func (s *site) signature(until string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(until))
	return hex.EncodeToString(mac.Sum(nil))
}

// cookie is a sign-in that lasts until then.
func (s *site) cookie(then time.Time) string {
	until := strconv.FormatInt(then.Unix(), 10)
	return until + "." + s.signature(until)
}

// signedIn says whether r carries a sign-in of this watcher that did not
// run out.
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

// loginPage is GET /login: the password field.
func (s *site) loginPage(rw http.ResponseWriter, r *http.Request) {
	show(rw, r, siteLogin(s.configPath, ""))
}

// login is POST /login. The right password gets the cookie and the
// overview. A wrong one waits, then gets the form again.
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

// logout is POST /logout: the cookie goes.
func (s *site) logout(rw http.ResponseWriter, r *http.Request) {
	http.SetCookie(rw, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode})
	http.Redirect(rw, r, "/login", http.StatusSeeOther)
}

// secure says whether the browser came over HTTPS: to the watcher itself,
// or to a proxy in front of it that says so. Then the cookie only travels
// over HTTPS.
func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}
