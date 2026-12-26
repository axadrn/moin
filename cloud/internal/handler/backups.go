package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/internal/build"
)

func (c *Cloud) StartBackup(w http.ResponseWriter, r *http.Request) {
	if !c.takesBackups(w) {
		return
	}
	token, _ := bearer(r)
	var request service.BackupRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&request); err != nil {
		http.Error(w, "not a backup", http.StatusBadRequest)
		return
	}
	upload, err := c.Backups.Start(r.Context(), token, request)
	if err != nil {
		backupError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, upload)
}

func (c *Cloud) BackupDone(w http.ResponseWriter, r *http.Request) {
	if !c.takesBackups(w) {
		return
	}
	token, _ := bearer(r)
	if err := c.Backups.Done(r.Context(), token, r.PathValue("id")); err != nil {
		backupError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Cloud) CLIBackups(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok || !c.takesBackups(w) {
		return
	}
	list, err := c.Backups.List(space.ID, r.URL.Query().Get("server"), r.URL.Query().Get("app"))
	if err != nil {
		renderError(w, "list the backups", err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (c *Cloud) CLIDownload(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok || !c.takesBackups(w) {
		return
	}
	address, err := c.Backups.DownloadURL(r.Context(), space.ID, r.PathValue("id"))
	if err != nil {
		backupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": address})
}

func (c *Cloud) takesBackups(w http.ResponseWriter) bool {
	if c.Backups == nil {
		http.Error(w, "backups are not set up on this "+build.Name+" cloud", http.StatusServiceUnavailable)
		return false
	}
	return true
}

func backupError(w http.ResponseWriter, err error) {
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
	case errors.Is(err, service.ErrNotABackup):
		status = http.StatusBadRequest
	default:
		renderError(w, "a backup", err)
		return
	}
	http.Error(w, err.Error(), status)
}
