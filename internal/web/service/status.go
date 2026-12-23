package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/web/model"
	"github.com/axadrn/moin/protocol"
)

const (
	statusTimeout = 15 * time.Second
	cacheTTL      = 30 * time.Second
)

type cached[T any] struct {
	value T
	at    time.Time
}

func (c cached[T]) fresh(now time.Time) bool {
	return !c.at.IsZero() && now.Sub(c.at) < cacheTTL
}

type Status struct {
	opts   model.Options
	runner *Runner

	mu              sync.Mutex
	overview        cached[model.Overview]
	backupsOverview cached[model.Overview]
	servers         map[string]cached[model.ServerDetail]
	apps            map[string]cached[model.AppDetail]
	catalogLoaded   bool
	catalog         []model.CatalogEntry
}

func NewStatus(opts model.Options, r *Runner) *Status {
	return &Status{
		opts:    opts,
		runner:  r,
		servers: map[string]cached[model.ServerDetail]{},
		apps:    map[string]cached[model.AppDetail]{},
	}
}

func (s *Status) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.overview = cached[model.Overview]{}
	s.backupsOverview = cached[model.Overview]{}
	s.servers = map[string]cached[model.ServerDetail]{}
	s.apps = map[string]cached[model.AppDetail]{}
}

func (s *Status) serverList() ([]string, error) {
	if s.opts.Servers == nil {
		return nil, nil
	}
	return s.opts.Servers()
}

func (s *Status) ServerNames() []string {
	list, err := s.serverList()
	if err != nil {
		return nil
	}
	return list
}

func (s *Status) readJSON(ctx context.Context, out any, args ...string) error {
	if s.opts.Binary == "" {
		return fmt.Errorf("missing %s binary", build.Name)
	}
	askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	cmd := exec.CommandContext(askCtx, s.opts.Binary, append(args, "--json")...)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return json.Unmarshal(stdout.Bytes(), out)
}

func (s *Status) Overview(ctx context.Context, withBackups, force bool) model.Overview {
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit := s.overview
		if withBackups {
			hit = s.backupsOverview
		}
		s.mu.Unlock()
		if hit.fresh(now) {
			out := hit.value
			out.ActiveRun = s.runner.ActiveChange()
			return out
		}
	}

	out := model.Overview{
		CheckedAt: now,
		ActiveRun: s.runner.ActiveChange(),
	}
	servers, err := s.serverList()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if len(servers) == 0 || s.opts.Status == nil {
		return out
	}
	type serverResult struct {
		name   string
		status daemon.Status
		err    error
	}
	results := make([]serverResult, len(servers))
	var wg sync.WaitGroup
	for i, name := range servers {
		wg.Go(func() {
			askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
			defer cancel()
			st, err := s.opts.Status(askCtx, name)
			results[i] = serverResult{name: name, status: st, err: err}
		})
	}
	wg.Wait()

	for _, res := range results {
		sv := s.serverView(res.name, res.status, res.err)
		out.Servers = append(out.Servers, sv)
		out.Apps = append(out.Apps, sv.Apps...)
		out.Needs = append(out.Needs, sv.Needs...)
	}

	if withBackups && s.opts.Backups != nil && len(out.Apps) > 0 {
		out.Backups = s.backups(ctx, out.Apps, now)
	}

	s.mu.Lock()
	if withBackups {
		s.backupsOverview = cached[model.Overview]{value: out, at: now}
	} else {
		s.overview = cached[model.Overview]{value: out, at: now}
	}
	s.mu.Unlock()
	return out
}

func (s *Status) cachedServerView(ctx context.Context, server string, force bool) (model.ServerView, bool) {
	overview := s.Overview(ctx, false, force)
	for _, sv := range overview.Servers {
		if sv.Name == server {
			return sv, true
		}
	}
	return model.ServerView{}, false
}

func (s *Status) serverView(name string, status daemon.Status, err error) model.ServerView {
	sv := model.ServerView{
		Name:   name,
		Latest: s.opts.Latest,
	}
	if err != nil {
		sv.Error = err.Error()
		sv.OtherVersion = strings.Contains(err.Error(), "another "+build.Name+" version")
		if s.opts.Unreachable != nil {
			short := s.opts.Unreachable(err)
			if short == "other version" {
				sv.OtherVersion = true
			}
			sv.Error = short
		}
		cmd := ""
		if sv.OtherVersion {
			cmd = build.Name + " server update --server " + name
		}
		sv.Needs = append(sv.Needs, model.NeedView{
			Server:  name,
			Text:    name + ": " + err.Error(),
			Command: cmd,
		})
		sv.NeedsCount = len(sv.Needs)
		return sv
	}
	sv.Online = true
	sv.Version = status.Version
	sv.Outdated = build.NewerVersion(s.opts.Latest, status.Version)
	sv.Cloud = status.Cloud
	sv.PublicSSH = status.PublicSSH
	sv.AppCount = len(status.Apps)
	for _, n := range status.AllNeeds(name) {
		need := model.NeedView{Server: name, Text: n.Text, Command: n.Command, Soft: n.Soft}
		sv.Needs = append(sv.Needs, need)
		if !n.Soft {
			sv.NeedsCount++
		}
	}
	for _, app := range status.Apps {
		sv.Apps = append(sv.Apps, appView(name, app))
	}
	return sv
}

func appView(server string, app daemon.AppStatus) model.AppView {
	return model.AppView{
		Server:    server,
		Name:      app.Name,
		Deploy:    app.Deploy,
		State:     app.State(),
		Running:   app.Running,
		Stopped:   app.Stopped,
		Addresses: app.Addresses,
		Password:  app.Password,
		Catalog:   app.Catalog,
		Version:   app.Version,
	}
}

func (s *Status) ServerDetail(ctx context.Context, server string, force bool) (model.ServerDetail, error) {
	if err := protocol.CheckName(server); err != nil {
		return model.ServerDetail{}, err
	}
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.servers[server]
		s.mu.Unlock()
		if ok && hit.fresh(now) {
			out := hit.value
			out.ActiveRun = s.runner.ActiveChange()
			return out, nil
		}
	}

	detail := model.ServerDetail{
		Server:    model.ServerView{Name: server, Latest: s.opts.Latest},
		ActiveRun: s.runner.ActiveChange(),
	}
	sv, found := s.cachedServerView(ctx, server, force)
	if !found && s.opts.Status != nil {
		askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
		st, err := s.opts.Status(askCtx, server)
		cancel()
		sv = s.serverView(server, st, err)
	}
	detail.Server = sv
	if !sv.Online {
		return detail, nil
	}

	var mu sync.Mutex
	addErr := func(label string, err error) {
		if err == nil {
			return
		}
		mu.Lock()
		detail.Errors = append(detail.Errors, label+": "+err.Error())
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		var list []struct {
			Server string       `json:"server"`
			Keys   []daemon.Key `json:"keys"`
		}
		if err := s.readJSON(ctx, &list, "key", "--server", server); err != nil {
			addErr("keys", err)
			return
		}
		for _, entry := range list {
			for _, k := range entry.Keys {
				detail.Keys = append(detail.Keys, model.KeyView{Name: k.Name, Fingerprint: k.Fingerprint})
			}
		}
	})
	wg.Go(func() {
		var list []struct {
			Server string   `json:"server"`
			Alerts []string `json:"alerts"`
		}
		if err := s.readJSON(ctx, &list, "alert", "--server", server); err != nil {
			addErr("alerts", err)
			return
		}
		for _, entry := range list {
			detail.Alerts = append(detail.Alerts, entry.Alerts...)
		}
	})
	wg.Go(func() {
		var list []struct {
			Server     string            `json:"server"`
			Registries []daemon.Registry `json:"registries"`
		}
		if err := s.readJSON(ctx, &list, "registry", "--server", server); err != nil {
			addErr("registries", err)
			return
		}
		for _, entry := range list {
			for _, r := range entry.Registries {
				detail.Registries = append(detail.Registries, model.RegistryView{Registry: r.Registry, User: r.User})
			}
		}
	})
	wg.Go(func() {
		var list []struct {
			Server   string               `json:"server"`
			Networks []daemon.NetworkApps `json:"networks"`
		}
		if err := s.readJSON(ctx, &list, "network", "--server", server); err != nil {
			addErr("networks", err)
			return
		}
		for _, entry := range list {
			for _, n := range entry.Networks {
				nv := model.NetworkView{Name: n.Name}
				for _, a := range n.Apps {
					nv.Apps = append(nv.Apps, model.NetworkAppView{App: a.App, Service: a.Service, Answers: a.Answers})
				}
				detail.Networks = append(detail.Networks, nv)
			}
		}
	})
	wg.Go(func() {
		if s.opts.Bucket != nil {
			askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
			check, key, err := s.opts.Bucket(askCtx, server)
			cancel()
			if err != nil {
				addErr("backups", err)
				return
			}
			bv := model.BucketView{
				Cloud: check.Cloud,
				Error: check.Error,
			}
			if check.Bucket != nil {
				bv.Name = check.Bucket.Bucket
				bv.Endpoint = check.Bucket.Endpoint
				bv.Locked = check.Bucket.Locked
			}
			if key != nil {
				bv.KeyPublic = key.Public
				bv.KeyConfirmed = key.Confirmed
			}
			detail.Bucket = bv
			return
		}
		var ans struct {
			Servers []struct {
				Server string `json:"server"`
				daemon.BucketCheck
				BackupKey *daemon.BackupKey `json:"backup_key"`
			} `json:"servers"`
		}
		if err := s.readJSON(ctx, &ans, "backup", "--server", server); err != nil {
			addErr("backups", err)
			return
		}
		if len(ans.Servers) == 0 {
			return
		}
		top := ans.Servers[0]
		bv := model.BucketView{
			Cloud: top.Cloud,
			Error: top.Error,
		}
		if top.Bucket != nil {
			bv.Name = top.Bucket.Bucket
			bv.Endpoint = top.Bucket.Endpoint
			bv.Locked = top.Bucket.Locked
		}
		if top.BackupKey != nil {
			bv.KeyPublic = top.BackupKey.Public
			bv.KeyConfirmed = top.BackupKey.Confirmed
		}
		detail.Bucket = bv
	})
	wg.Wait()

	s.mu.Lock()
	s.servers[server] = cached[model.ServerDetail]{value: detail, at: now}
	s.mu.Unlock()
	return detail, nil
}

func (s *Status) AppDetail(ctx context.Context, server, app string, force bool) (model.AppDetail, error) {
	if err := protocol.CheckName(server); err != nil {
		return model.AppDetail{}, err
	}
	if err := protocol.CheckName(app); err != nil {
		return model.AppDetail{}, err
	}
	key := server + "/" + app
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.apps[key]
		s.mu.Unlock()
		if ok && hit.fresh(now) {
			out := hit.value
			out.ActiveRun = s.runner.ActiveChange()
			return out, nil
		}
	}

	detail := model.AppDetail{
		App:       model.AppView{Server: server, Name: app},
		ActiveRun: s.runner.ActiveChange(),
	}
	sv, found := s.cachedServerView(ctx, server, force)
	if !found && s.opts.Status != nil {
		askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
		st, err := s.opts.Status(askCtx, server)
		cancel()
		sv = s.serverView(server, st, err)
	}
	if !sv.Online {
		detail.ServerError = sv.Error
		return detail, nil
	}
	detail.ServerOnline = true
	appFound := false
	for _, each := range sv.Apps {
		if each.Name == app {
			detail.App = each
			appFound = true
			break
		}
	}
	if !appFound {
		return detail, fmt.Errorf("%s does not run %s", server, app)
	}

	var mu sync.Mutex
	addErr := func(label string, err error) {
		if err == nil {
			return
		}
		mu.Lock()
		detail.Errors = append(detail.Errors, label+": "+err.Error())
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		var list []struct {
			Domains []daemon.Domain `json:"domains"`
		}
		if err := s.readJSON(ctx, &list, "domain", "--app", app, "--server", server); err != nil {
			addErr("domains", err)
			return
		}
		for _, entry := range list {
			for _, d := range entry.Domains {
				detail.Domains = append(detail.Domains, model.DomainView{Domain: d.Domain, Service: d.Service})
			}
		}
	})
	wg.Go(func() {
		var list []struct {
			Names []string `json:"names"`
		}
		if err := s.readJSON(ctx, &list, "env", "--app", app, "--server", server); err != nil {
			addErr("env", err)
			return
		}
		for _, entry := range list {
			detail.EnvNames = append(detail.EnvNames, entry.Names...)
		}
	})
	wg.Go(func() {
		var list []struct {
			Deploys []daemon.DeployRecord `json:"deploys"`
		}
		if err := s.readJSON(ctx, &list, "app", "history", "--app", app, "--server", server); err != nil {
			addErr("history", err)
			return
		}
		for _, entry := range list {
			for _, d := range entry.Deploys {
				took := ""
				if !d.Ended.IsZero() {
					took = human.Duration(d.Ended.Sub(d.At))
				}
				from := d.Source
				if d.From > 0 {
					from = fmt.Sprintf("rollback to v%d", d.From)
				}
				detail.History = append(detail.History, model.DeployView{
					Number: d.Number,
					When:   human.Ago(d.At, now),
					From:   from,
					Status: d.Status,
					Live:   d.Live,
					Took:   took,
					What:   d.What(),
				})
			}
		}
	})
	wg.Go(func() {
		var ans struct {
			Apps []struct {
				Schedule  daemon.BackupSchedule `json:"schedule"`
				Databases []struct {
					protocol.DatabaseBackup
					Backups []struct {
						ID string    `json:"id"`
						At time.Time `json:"at"`
					} `json:"backups"`
				} `json:"databases"`
			} `json:"apps"`
		}
		if err := s.readJSON(ctx, &ans, "backup", "--app", app, "--server", server); err != nil {
			addErr("backups", err)
			return
		}
		if len(ans.Apps) == 0 {
			return
		}
		detail.Every = ans.Apps[0].Schedule.Every
		detail.Keep = ans.Apps[0].Schedule.Keep
		var dbs []protocol.DatabaseBackup
		for _, raw := range ans.Apps[0].Databases {
			db := raw.DatabaseBackup
			for _, b := range raw.Backups {
				db.Backups = append(db.Backups, protocol.Backup{ID: b.ID, At: b.At})
			}
			if len(db.Backups) > 0 && (db.BackedUpAt == nil || db.Backups[0].At.After(*db.BackedUpAt)) {
				newest := db.Backups[0].At
				db.BackedUpAt = &newest
			}
			dbs = append(dbs, db)
		}
		detail.Backups = s.backupViews(server, app, dbs, now)
	})
	wg.Go(func() {
		var list []struct {
			Password bool   `json:"password"`
			User     string `json:"user"`
		}
		if err := s.readJSON(ctx, &list, "password", "--app", app, "--server", server); err != nil {
			addErr("password", err)
			return
		}
		if len(list) > 0 {
			detail.Password = model.PasswordView{Enabled: list[0].Password, User: list[0].User}
		}
	})
	wg.Go(func() {
		var list []struct {
			Repo    string `json:"repo"`
			Branch  string `json:"branch"`
			Image   string `json:"image"`
			Problem string `json:"problem"`
		}
		if err := s.readJSON(ctx, &list, "follow", "--app", app, "--server", server); err != nil {
			addErr("follow", err)
			return
		}
		if len(list) > 0 {
			f := list[0]
			detail.Follow = model.FollowView{Repo: f.Repo, Branch: f.Branch, Image: f.Image, Problem: f.Problem}
		}
	})
	wg.Go(func() {
		var list []struct {
			Networks []daemon.NetworkApps `json:"networks"`
		}
		if err := s.readJSON(ctx, &list, "network", "--server", server); err != nil {
			addErr("networks", err)
			return
		}
		for _, entry := range list {
			for _, n := range entry.Networks {
				var apps []model.NetworkAppView
				for _, a := range n.Apps {
					if a.App == app {
						apps = append(apps, model.NetworkAppView{App: a.App, Service: a.Service, Answers: a.Answers})
					}
				}
				if len(apps) > 0 {
					detail.Networks = append(detail.Networks, model.NetworkView{Name: n.Name, Apps: apps})
				}
			}
		}
	})
	wg.Wait()

	s.mu.Lock()
	s.apps[key] = cached[model.AppDetail]{value: detail, at: now}
	s.mu.Unlock()
	return detail, nil
}

func (s *Status) Catalog(ctx context.Context) ([]model.CatalogEntry, error) {
	s.mu.Lock()
	if s.catalogLoaded {
		out := s.catalog
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()

	var list []model.CatalogEntry
	if err := s.readJSON(ctx, &list, "catalog"); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.catalog = list
	s.catalogLoaded = true
	s.mu.Unlock()
	return list, nil
}

func (s *Status) backups(ctx context.Context, apps []model.AppView, now time.Time) []model.BackupView {
	type result struct {
		list []protocol.DatabaseBackup
		err  error
	}
	results := make([]result, len(apps))
	var wg sync.WaitGroup
	for i, app := range apps {
		wg.Go(func() {
			askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
			defer cancel()
			var said bytes.Buffer
			list, err := s.opts.Backups(askCtx, app.Server, app.Name, &said)
			results[i] = result{list: list, err: err}
		})
	}
	wg.Wait()

	var out []model.BackupView
	for i, app := range apps {
		res := results[i]
		if res.err != nil {
			out = append(out, model.BackupView{
				Server: app.Server,
				App:    app.Name,
				Error:  res.err.Error(),
			})
			continue
		}
		out = append(out, s.backupViews(app.Server, app.Name, res.list, now)...)
	}
	return out
}

func (s *Status) backupViews(server, app string, list []protocol.DatabaseBackup, now time.Time) []model.BackupView {
	var out []model.BackupView
	for _, db := range list {
		bv := model.BackupView{
			Server:        server,
			App:           app,
			Database:      db.Database,
			Kind:          db.Kind,
			Error:         db.Error,
			CloudError:    db.CloudError,
			Count:         len(db.Backups),
			CheckedBackup: db.CheckedBackup,
			CheckError:    db.CheckError,
		}
		if s.opts.Check != nil {
			bv.CheckLine = s.opts.Check(db, now)
		}
		if len(db.Backups) > 0 {
			bv.LatestID = db.Backups[0].ID
			bv.LatestAgo = human.Ago(db.Backups[0].At, now)
		} else if db.BackedUpAt != nil {
			bv.LatestAgo = human.Ago(*db.BackedUpAt, now)
		}
		if db.CheckedAt != nil {
			bv.CheckedAgo = human.Ago(*db.CheckedAt, now)
		}
		out = append(out, bv)
	}
	return out
}
