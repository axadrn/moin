package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/internal/build"
)

func (c *Cloud) StartCopy(w http.ResponseWriter, r *http.Request) {
	if !c.takesCopies(w) {
		return
	}
	token, _ := bearer(r)
	var request service.BackupRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&request); err != nil {
		http.Error(w, "not a copy", http.StatusBadRequest)
		return
	}
	upload, err := c.Copies.Start(r.Context(), token, request)
	if err != nil {
		copyError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, upload)
}

func (c *Cloud) CopyDone(w http.ResponseWriter, r *http.Request) {
	if !c.takesCopies(w) {
		return
	}
	token, _ := bearer(r)
	if err := c.Copies.Done(r.Context(), token, r.PathValue("id")); err != nil {
		copyError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Cloud) CLICopies(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok || !c.takesCopies(w) {
		return
	}
	list, err := c.Copies.List(space.ID, r.URL.Query().Get("server"), r.URL.Query().Get("app"))
	if err != nil {
		renderError(w, "list the copies", err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (c *Cloud) CLIDownload(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok || !c.takesCopies(w) {
		return
	}
	address, err := c.Copies.DownloadURL(r.Context(), space.ID, r.PathValue("id"))
	if err != nil {
		copyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": address})
}

func (c *Cloud) takesCopies(w http.ResponseWriter) bool {
	if c.Copies == nil {
		http.Error(w, "this "+build.Name+" cloud takes no copies", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func copyError(w http.ResponseWriter, err error) {
	var status int
	switch {
	case errors.Is(err, service.ErrUnknownToken):
		status = http.StatusUnauthorized
	case errors.Is(err, service.ErrNotPaid):
		status = http.StatusPaymentRequired
	case errors.Is(err, service.ErrFull):
		status = http.StatusInsufficientStorage
	case errors.Is(err, service.ErrTooOften):
		status = http.StatusTooManyRequests
	case errors.Is(err, service.ErrNotUploaded):
		status = http.StatusConflict
	case errors.Is(err, service.ErrBackupNotFound):
		status = http.StatusNotFound
	case errors.Is(err, service.ErrNotACopy):
		status = http.StatusBadRequest
	default:
		renderError(w, "a copy", err)
		return
	}
	http.Error(w, err.Error(), status)
}
