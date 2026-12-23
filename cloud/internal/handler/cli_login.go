package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
	"github.com/axadrn/moin/internal/build"
)

type cliLogin struct {
	Secret string `json:"secret"`
	Code   string `json:"code"`
	URL    string `json:"url"`
}

func (c *Cloud) StartCLILogin(w http.ResponseWriter, r *http.Request) {
	if !c.ipLimit.allow(clientIP(r), time.Now()) {
		http.Error(w, "too many logins in a short time, wait 15 minutes", http.StatusTooManyRequests)
		return
	}
	secret, code, err := c.store.NewCLILogin()
	if err != nil {
		renderError(w, "start a cli login", err)
		return
	}
	writeJSON(w, http.StatusOK, cliLogin{Secret: secret, Code: code, URL: c.appURL + "/cli?" + url.Values{"code": {code}}.Encode()})
}

func (c *Cloud) FinishCLILogin(w http.ResponseWriter, r *http.Request) {
	if !c.cliPollLimit.allow(clientIP(r), time.Now()) {
		http.Error(w, "too many requests, try again in a minute", http.StatusTooManyRequests)
		return
	}
	var body struct {
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "not a login", http.StatusBadRequest)
		return
	}
	token, err := c.store.FinishCLILogin(body.Secret)
	switch {
	case errors.Is(err, service.ErrWaiting):
		w.WriteHeader(http.StatusAccepted)
	case notFound(err):
		http.Error(w, "this login ran out or was used: run the login again", http.StatusGone)
	case err != nil:
		renderError(w, "finish a cli login", err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"token": token})
	}
}

func (c *Cloud) CLIPage(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	space, ok := c.signedIn(r)
	if !ok {
		http.Redirect(w, r, "/login?"+url.Values{"next": {"/cli?" + url.Values{"code": {code}}.Encode()}}.Encode(), http.StatusSeeOther)
		return
	}
	if !c.store.CLILoginWaits(code) {
		w.WriteHeader(http.StatusGone)
		render(w, r, pages.CloudLoginFailed("This sign-in ran out or was used. Run "+build.Name+" cloud connect again.", "/cli?"+url.Values{"code": {code}}.Encode()))
		return
	}
	render(w, r, pages.CloudCLI(code, space.Mail))
}

func (c *Cloud) AllowCLI(w http.ResponseWriter, r *http.Request) {
	space, ok := c.signedIn(r)
	if !ok || !c.sameOrigin(r) {
		http.Error(w, "sign in first", http.StatusForbidden)
		return
	}
	if !c.ipLimit.allow(clientIP(r), time.Now()) {
		http.Error(w, "too many logins in a short time, wait 15 minutes", http.StatusTooManyRequests)
		return
	}
	err := c.store.AllowCLILogin(r.PostFormValue("code"), space.Mail)
	if notFound(err) {
		w.WriteHeader(http.StatusGone)
		render(w, r, pages.CloudLoginFailed("This sign-in ran out or was used. Run "+build.Name+" cloud connect again.", "/cli?"+url.Values{"code": {r.PostFormValue("code")}}.Encode()))
		return
	}
	if err != nil {
		renderError(w, "allow a cli login", err)
		return
	}
	render(w, r, pages.CloudCLIAllowed())
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (c *Cloud) CLILogout(w http.ResponseWriter, r *http.Request) {
	if _, ok := c.cliSession(w, r); !ok {
		return
	}
	token, _ := bearer(r)
	if err := c.store.EndSession(token); err != nil {
		renderError(w, "sign the CLI out", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
