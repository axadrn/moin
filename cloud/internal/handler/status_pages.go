package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
)

func (c *Cloud) PublicStatusPage(w http.ResponseWriter, r *http.Request) {
	view, err := c.cloud.PublicStatus(r.PathValue("slug"))
	if notFound(err) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		renderError(w, "public status page", err)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=30")
	render(w, r, pages.PublicStatus(view))
}

func (c *Cloud) CLIListStatusPages(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	list, err := c.store.ListStatusPages(space.ID)
	if err != nil {
		renderError(w, "list the status pages", err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (c *Cloud) CLISaveStatusPage(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	var body struct {
		Title   *string   `json:"title"`
		Domains *[]string `json:"domains"`
		Enabled *bool     `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil {
		http.Error(w, "could not read status page request", http.StatusBadRequest)
		return
	}
	saved, err := c.store.PatchStatusPage(space.ID, r.PathValue("slug"), service.StatusPagePatch{
		Title:   body.Title,
		Domains: body.Domains,
		Enabled: body.Enabled,
	})
	switch {
	case errors.Is(err, service.ErrSlugTaken):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, service.ErrInvalidStatusPage):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		renderError(w, "save status page", err)
	default:
		writeJSON(w, http.StatusOK, saved)
	}
}

func (c *Cloud) CLIDeleteStatusPage(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	err := c.store.DeleteStatusPage(space.ID, r.PathValue("slug"))
	if notFound(err) {
		http.Error(w, "no status page "+r.PathValue("slug"), http.StatusNotFound)
		return
	}
	if err != nil {
		renderError(w, "delete status page", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
