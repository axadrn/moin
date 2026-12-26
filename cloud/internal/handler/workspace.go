package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/protocol"
)

const (
	reportLimit  = 1 << 20
	backupsShown = 20
)

func plan(space model.Workspace) string {
	switch {
	case space.Status == "paid" && !space.PaidUntil.IsZero():
		return "Paid until " + human.Day(space.PaidUntil)
	case space.Status == "paid":
		return "Paid"
	case space.Status == "ended":
		return "Ended"
	case space.TrialEnds.IsZero():
		return "Trial of " + strconv.Itoa(space.TrialDays) + " days, starts with the first report"
	case space.TrialEnds.Before(time.Now()):
		return "Trial ended " + human.Day(space.TrialEnds) + ", alerts are off"
	}
	return "Trial until " + human.Day(space.TrialEnds)
}

type cliWorkspace struct {
	Mail              string             `json:"mail"`
	Status            string             `json:"status"`
	Plan              string             `json:"plan"`
	TrialEnds         *time.Time         `json:"trial_ends,omitempty"`
	PaidUntil         *time.Time         `json:"paid_until,omitempty"`
	Billing           string             `json:"billing"`
	NeedsYou          []string           `json:"needs_you"`
	Servers           []cliServer        `json:"servers"`
	Outages           []cliOutage        `json:"outages"`
	Backups           []cliBackup        `json:"backups"`
	StatusPages       []model.StatusPage `json:"status_pages"`
	Heartbeats        []model.Heartbeat  `json:"heartbeats"`
	Storage           int64              `json:"storage"`
	StorageLimit      int64              `json:"storage_limit"`
	StorageBytes      int64              `json:"storage_bytes"`
	StorageLimitBytes int64              `json:"storage_limit_bytes"`
	KeepBackups       int                `json:"keep_backups"`
}

type cliBackup struct {
	ID       string    `json:"id"`
	Server   string    `json:"server"`
	App      string    `json:"app"`
	Database string    `json:"database"`
	Size     int64     `json:"size"`
	At       time.Time `json:"at"`
}

type cliDomain struct {
	Name       string        `json:"name"`
	State      string        `json:"state"`
	OK         bool          `json:"ok"`
	CheckedAt  *time.Time    `json:"checked_at,omitempty"`
	Checked    string        `json:"checked,omitempty"`
	StatusCode int           `json:"status_code,omitempty"`
	Uptime     *model.Uptime `json:"uptime,omitempty"`
}

type cliOutage struct {
	Server    string     `json:"server"`
	Domain    string     `json:"domain,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Active    bool       `json:"active"`
}

type cliServer struct {
	Name     string      `json:"name"`
	OK       bool        `json:"ok"`
	Silent   bool        `json:"silent,omitempty"`
	State    string      `json:"state"`
	Reported string      `json:"reported,omitempty"`
	Version  string      `json:"version,omitempty"`
	Apps     int         `json:"apps"`
	Domains  []cliDomain `json:"domains,omitempty"`
}

func (c *Cloud) cliSession(w http.ResponseWriter, r *http.Request) (model.Workspace, bool) {
	token, _ := bearer(r)
	space, err := c.store.SessionWorkspace(token, "cli")
	if notFound(err) {
		http.Error(w, "not signed in: run "+build.Name+" cloud connect --server <server>", http.StatusUnauthorized)
		return space, false
	}
	if err != nil {
		renderError(w, "check cli session", err)
		return space, false
	}
	return space, true
}

func (c *Cloud) CLIWorkspace(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	view, err := c.cloud.View(space.ID)
	if err != nil {
		renderError(w, "the cloud view", err)
		return
	}
	storage, err := c.store.Storage(space.ID)
	if err != nil {
		renderError(w, "the storage of the backups", err)
		return
	}
	backups, err := c.store.Backups(space.ID, "", "")
	if err != nil {
		renderError(w, "list the backups", err)
		return
	}
	statusPages, err := c.store.ListStatusPages(space.ID)
	if err != nil {
		renderError(w, "list the status pages", err)
		return
	}
	heartbeats, err := c.store.ListHeartbeats(space.ID)
	if err != nil {
		renderError(w, "list the heartbeats", err)
		return
	}
	limit := service.StorageLimit(space)
	needsYou := view.NeedsYou
	if needsYou == nil {
		needsYou = []string{}
	}
	answer := cliWorkspace{
		Mail:              space.Mail,
		Status:            space.Status,
		Plan:              plan(space),
		NeedsYou:          needsYou,
		Servers:           cliServers(view.Servers),
		Outages:           cliOutages(view.Outages),
		Backups:           cliBackups(backups),
		StatusPages:       statusPages,
		Heartbeats:        heartbeats,
		Storage:           storage,
		StorageLimit:      limit,
		StorageBytes:      storage,
		StorageLimitBytes: limit,
		KeepBackups:       int(service.KeepBackups / (24 * time.Hour)),
	}
	if !space.TrialEnds.IsZero() {
		answer.TrialEnds = &space.TrialEnds
	}
	if !space.PaidUntil.IsZero() {
		answer.PaidUntil = &space.PaidUntil
	}
	writeJSON(w, http.StatusOK, answer)
}

func cliServers(servers []model.ServerView) []cliServer {
	out := make([]cliServer, 0, len(servers))
	for _, server := range servers {
		out = append(out, cliServer{
			Name:     server.Name,
			OK:       server.OK,
			Silent:   server.Silent,
			State:    server.State,
			Reported: server.Reported,
			Version:  server.Version,
			Apps:     len(server.Apps),
			Domains:  cliServerDomains(server.Apps),
		})
	}
	return out
}

func cliServerDomains(apps []model.AppView) []cliDomain {
	var out []cliDomain
	for _, app := range apps {
		for _, domain := range app.Domains {
			item := cliDomain{
				Name:       domain.Name,
				State:      domain.State,
				OK:         domain.Problem == nil && domain.State == "up",
				Checked:    domain.Checked,
				StatusCode: domain.StatusCode,
				Uptime:     domain.Uptime,
			}
			if !domain.CheckedAt.IsZero() {
				at := domain.CheckedAt.UTC()
				item.CheckedAt = &at
			}
			out = append(out, item)
		}
	}
	return out
}

func cliBackups(backups []model.Backup) []cliBackup {
	count := min(len(backups), backupsShown)
	out := make([]cliBackup, 0, count)
	for _, backup := range backups[:count] {
		out = append(out, cliBackup{
			ID:       backup.ID,
			Server:   backup.Server,
			App:      backup.App,
			Database: backup.Database,
			Size:     backup.Size,
			At:       backup.MadeAt,
		})
	}
	return out
}

func cliOutages(outages []model.OutageView) []cliOutage {
	out := make([]cliOutage, 0, len(outages))
	for _, outage := range outages {
		item := cliOutage{
			Server:    outage.Server,
			Domain:    outage.Domain,
			Reason:    outage.Reason,
			StartedAt: outage.Started,
			Active:    outage.Open,
		}
		if item.Reason == "" && item.Domain == "" {
			item.Reason = "stopped reporting"
		}
		if !outage.Ended.IsZero() {
			ended := outage.Ended
			item.EndedAt = &ended
		}
		out = append(out, item)
	}
	return out
}

func (c *Cloud) ConnectServer(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "send the server's name", http.StatusBadRequest)
		return
	}
	if err := protocol.CheckName(body.Name); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	token, err := c.store.ConnectServer(space.ID, body.Name)
	if errors.Is(err, service.ErrTooManyServers) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err != nil {
		renderError(w, "connect a server", err)
		return
	}
	if err := c.cloud.Changed(space.ID); err != nil {
		renderError(w, "connect a server", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": c.appURL, "token": token})
}

func (c *Cloud) DisconnectServer(w http.ResponseWriter, r *http.Request) {
	space, ok := c.cliSession(w, r)
	if !ok {
		return
	}
	err := c.store.DisconnectServer(space.ID, r.PathValue("name"))
	if notFound(err) {
		http.Error(w, "no server "+r.PathValue("name")+" in "+build.Name+" cloud", http.StatusNotFound)
		return
	}
	if err != nil {
		renderError(w, "disconnect a server", err)
		return
	}
	if err := c.cloud.Changed(space.ID); err != nil {
		renderError(w, "disconnect a server", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *Cloud) Report(w http.ResponseWriter, r *http.Request) {
	token, ok := bearer(r)
	if !ok {
		http.Error(w, "unknown token", http.StatusUnauthorized)
		return
	}
	var got report.Report
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, reportLimit)).Decode(&got); err != nil {
		http.Error(w, "not a report", http.StatusBadRequest)
		return
	}
	err := c.cloud.Receive(token, got)
	switch {
	case errors.Is(err, service.ErrUnknownToken):
		http.Error(w, "unknown token", http.StatusUnauthorized)
	case errors.Is(err, service.ErrBadReport):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case err != nil:
		renderError(w, "receive report", err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
