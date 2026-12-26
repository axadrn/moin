package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
)

type cliHeartbeatCreated struct {
	model.Heartbeat
	Token string `json:"token"`
	URL   string `json:"url"`
}

func (c *Cloud) PingHeartbeat(w http.ResponseWriter, r *http.Request) {
	if !c.hbLimit.allow(clientIP(r), time.Now()) {
		http.Error(w, "too many pings, try again in a minute", http.StatusTooManyRequests)
		return
	}
	err := c.cloud.PingHeartbeat(r.PathValue("token"))
	switch {
	case errors.Is(err, service.ErrUnknownToken):
		http.Error(w, "unknown heartbeat", http.StatusNotFound)
	case err != nil:
		renderError(w, "ping heartbeat", err)
	default:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (c *Cloud) CLIListHeartbeats(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	list, err := c.store.ListHeartbeats(space.ID)
	if err != nil {
		renderError(w, "list the heartbeats", err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (c *Cloud) CLICreateHeartbeat(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	var body struct {
		Name         string `json:"name"`
		EverySeconds int    `json:"every_seconds"`
		GraceSeconds *int   `json:"grace_seconds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "could not read heartbeat request", http.StatusBadRequest)
		return
	}
	grace := service.DefaultHeartbeatGrace
	if body.GraceSeconds != nil {
		grace = *body.GraceSeconds
	}
	hb, token, err := c.store.CreateHeartbeat(space.ID, body.Name, body.EverySeconds, grace)
	switch {
	case errors.Is(err, service.ErrHeartbeatExists):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, service.ErrInvalidHeartbeat):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		renderError(w, "create heartbeat", err)
	default:
		writeJSON(w, http.StatusCreated, cliHeartbeatCreated{
			Heartbeat: hb,
			Token:     token,
			URL:       c.appURL + "/hb/" + token,
		})
	}
}

func (c *Cloud) CLIDeleteHeartbeat(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	err := c.store.DeleteHeartbeat(space.ID, r.PathValue("name"))
	if notFound(err) {
		http.Error(w, "no heartbeat "+r.PathValue("name"), http.StatusNotFound)
		return
	}
	if err != nil {
		renderError(w, "delete heartbeat", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
