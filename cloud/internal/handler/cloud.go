package handler

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

type Cloud struct {
	store        *service.Store
	cloud        *service.Cloud
	mailer       service.Mailer
	github       *service.GitHub
	appURL       string
	secure       bool
	mailLimit    *limit
	ipLimit      *limit
	cliPollLimit *limit
	hbLimit      *limit
	billingMu    sync.Mutex
	Stripe       *service.Stripe
	Backups      *service.Backups
}

func NewCloud(store *service.Store, cloud *service.Cloud, mailer service.Mailer, github *service.GitHub, appURL string, secure bool) *Cloud {
	return &Cloud{
		store: store, cloud: cloud, mailer: mailer, github: github,
		appURL: strings.TrimRight(appURL, "/"), secure: secure,
		mailLimit:    newLimit(3, 15*time.Minute),
		ipLimit:      newLimit(10, 15*time.Minute),
		cliPollLimit: newLimit(60, time.Minute),
		hbLimit:      newLimit(120, time.Minute),
	}
}

const sessionCookie = "session"

func (c *Cloud) signedIn(r *http.Request) (model.Workspace, bool, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return model.Workspace{}, false, nil
	}
	space, err := c.store.SessionWorkspace(cookie.Value, "browser")
	if notFound(err) {
		return model.Workspace{}, false, nil
	}
	if err != nil {
		return model.Workspace{}, false, err
	}
	return space, true, nil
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
		http.Error(w, "this request came from another site", http.StatusForbidden)
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := c.store.EndSession(cookie.Value); err != nil {
			slog.Error("end session", "error", err)
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (c *Cloud) sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	origin := r.Header.Get("Origin")
	return origin == "" || origin == c.appURL
}

func localPath(next string) string {
	parsed, err := url.Parse(next)
	if next == "" || err != nil || parsed.Scheme != "" || parsed.Host != "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, `\`) {
		return "/done"
	}
	return next
}

func (c *Cloud) Done(w http.ResponseWriter, r *http.Request) {
	render(w, r, pages.CloudDone())
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := host
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" && trustedProxy(host) {
		ip = cf
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap()
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

func trustedProxy(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate()
}

func bearer(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token, ok && token != ""
}

func notFound(err error) bool {
	return errors.Is(err, service.ErrNotFound)
}
