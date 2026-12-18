package handler

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/axadrn/moin/cloud/internal/copies"
	"github.com/axadrn/moin/cloud/internal/github"
	"github.com/axadrn/moin/cloud/internal/mailer"
	"github.com/axadrn/moin/cloud/internal/stripe"
	"github.com/axadrn/moin/cloud/internal/watchers"
	"github.com/axadrn/moin/cloud/internal/workspace"
)

type Cloud struct {
	store     *workspace.Store
	watchers  *watchers.Watchers
	mailer    mailer.Mailer
	github    *github.GitHub
	appURL    string
	secure    bool
	mailLimit *limit
	ipLimit   *limit
	Stripe    *stripe.Stripe
	Copies    *copies.Copies
}

func NewCloud(store *workspace.Store, watchers *watchers.Watchers, mailer mailer.Mailer, github *github.GitHub, appURL string, secure bool) *Cloud {
	return &Cloud{
		store: store, watchers: watchers, mailer: mailer, github: github,
		appURL: strings.TrimRight(appURL, "/"), secure: secure,
		mailLimit: newLimit(3, 15*time.Minute),
		ipLimit:   newLimit(10, 15*time.Minute),
	}
}

const sessionCookie = "session"

func (c *Cloud) signedIn(r *http.Request) (workspace.Workspace, bool) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return workspace.Workspace{}, false
	}
	space, err := c.store.SessionWorkspace(cookie.Value)
	return space, err == nil
}

func (c *Cloud) HasSession(r *http.Request) bool {
	_, ok := c.signedIn(r)
	return ok
}

func (c *Cloud) startSession(w http.ResponseWriter, r *http.Request, mail, next string) {
	space, err := c.store.SignIn(mail)
	if err != nil {
		renderError(w, "sign in", err)
		return
	}
	token, err := c.store.StartSession(space.OwnerID, "browser")
	if err != nil {
		renderError(w, "start a session", err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/",
		MaxAge: int((30 * 24 * time.Hour).Seconds()), HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode,
	})
	slog.Info("signed in", "workspace", space.ID)
	http.Redirect(w, r, localPath(next), http.StatusSeeOther)
}

func (c *Cloud) SignOut(w http.ResponseWriter, r *http.Request) {
	if !c.sameOrigin(r) {
		http.Error(w, "this form belongs to another site", http.StatusForbidden)
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := c.store.EndSession(cookie.Value); err != nil {
			slog.Error("end session", "error", err)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (c *Cloud) sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	return origin == "" || origin == c.appURL
}

func localPath(next string) string {
	parsed, err := url.Parse(next)
	if next == "" || err != nil || parsed.Scheme != "" || parsed.Host != "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) {
		return "/cloud"
	}
	return next
}

func clientIP(r *http.Request) string {
	if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func bearer(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token, ok && token != ""
}

func notFound(err error) bool {
	return errors.Is(err, workspace.ErrNotFound)
}
