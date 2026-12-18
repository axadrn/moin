package handler

import (
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

func (c *Cloud) Settings(w http.ResponseWriter, r *http.Request) {
	space, frame, ok := c.page(w, r)
	if !ok {
		return
	}
	sessions, ok := c.sessions(w, r, space)
	if !ok {
		return
	}
	render(w, r, pages.CloudSettings(pages.CloudSettingsProps{Cloud: frame, Sessions: sessions}))
}

func (c *Cloud) sessions(w http.ResponseWriter, r *http.Request, space model.Workspace) ([]model.Session, bool) {
	current := ""
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		current = cookie.Value
	}
	sessions, err := c.store.Sessions(space.OwnerID, current)
	if err != nil {
		renderError(w, "list the sessions", err)
		return nil, false
	}
	return sessions, true
}

func (c *Cloud) EndSessions(w http.ResponseWriter, r *http.Request) {
	space, ok := c.signedIn(r)
	if !ok || !c.sameOrigin(r) {
		http.Error(w, "sign in first", http.StatusForbidden)
		return
	}
	sessions, ok := c.sessions(w, r, space)
	if !ok {
		return
	}
	id := r.PostFormValue("session")
	this := id == "all"
	var err error
	if this {
		err = c.store.EndSessions(space.OwnerID)
	} else {
		this = slices.ContainsFunc(sessions, func(s model.Session) bool { return s.ID == id && s.This })
		err = c.store.EndSessionOf(space.OwnerID, id)
	}
	if err != nil {
		renderError(w, "sign a session out", err)
		return
	}
	slog.Info("sessions signed out", "workspace", space.ID, "all", id == "all")
	if this {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/cloud/settings", http.StatusSeeOther)
}

func (c *Cloud) DeleteAccount(w http.ResponseWriter, r *http.Request) {
	space, ok := c.signedIn(r)
	if !ok || !c.sameOrigin(r) {
		http.Error(w, "sign in first", http.StatusForbidden)
		return
	}
	frame := pages.Cloud{Mail: space.Mail, Plan: pages.PlanOf(space, time.Now(), c.Stripe != nil)}
	typed, _ := service.CleanMail(r.PostFormValue("mail"))
	if typed != space.Mail {
		w.WriteHeader(http.StatusBadRequest)
		render(w, r, pages.CloudSettings(pages.CloudSettingsProps{Cloud: frame, Problem: "Type " + space.Mail + " to delete the account."}))
		return
	}
	if err := c.cancelSubscription(r.Context(), space); err != nil {
		slog.Error("subscription not cancelled, account kept", "workspace", space.ID, "error", err)
		w.WriteHeader(http.StatusBadGateway)
		render(w, r, pages.CloudSettings(pages.CloudSettingsProps{Cloud: frame, Problem: "Your subscription did not cancel, so the account is still here. Try again in a minute."}))
		return
	}
	if err := c.store.DeleteWorkspace(space.ID); err != nil {
		renderError(w, "delete an account", err)
		return
	}
	c.watchers.Forget(space.ID)
	slog.Info("account deleted", "workspace", space.ID)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: c.secure, SameSite: http.SameSiteLaxMode})
	render(w, r, pages.CloudDeleted())
}
