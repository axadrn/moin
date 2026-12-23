package service

import (
	"bytes"
	"context"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/web/model"
	"github.com/axadrn/moin/protocol"
)

const statusTimeout = 15 * time.Second

type Status struct {
	opts   model.Options
	runner *Runner
}

func NewStatus(opts model.Options, r *Runner) *Status {
	return &Status{opts: opts, runner: r}
}

func (s *Status) Overview(ctx context.Context, withBackups bool) model.Overview {
	now := time.Now()
	out := model.Overview{
		CheckedAt: now,
		ActiveRun: s.runner.ActiveChange(),
	}
	if len(s.opts.Servers) == 0 || s.opts.Status == nil {
		return out
	}
	type serverResult struct {
		name   string
		status daemon.Status
		err    error
	}
	results := make([]serverResult, len(s.opts.Servers))
	var wg sync.WaitGroup
	for i, name := range s.opts.Servers {
		wg.Go(func() {
			askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
			defer cancel()
			st, err := s.opts.Status(askCtx, name)
			results[i] = serverResult{name: name, status: st, err: err}
		})
	}
	wg.Wait()

	for _, res := range results {
		sv := model.ServerView{
			Name:   res.name,
			Latest: s.opts.Latest,
		}
		if res.err != nil {
			sv.Error = res.err.Error()
			if s.opts.Unreachable != nil {
				sv.Error = s.opts.Unreachable(res.err)
			}
			out.Servers = append(out.Servers, sv)
			out.Needs = append(out.Needs, model.NeedView{
				Server: res.name,
				Text:   res.name + ": " + sv.Error,
			})
			continue
		}
		sv.Online = true
		sv.Version = res.status.Version
		sv.Outdated = build.NewerVersion(s.opts.Latest, res.status.Version)
		sv.Cloud = res.status.Cloud
		sv.PublicSSH = res.status.PublicSSH
		sv.AppCount = len(res.status.Apps)
		for _, n := range res.status.AllNeeds(res.name) {
			need := model.NeedView{Server: res.name, Text: n.Text, Command: n.Command, Soft: n.Soft}
			sv.Needs = append(sv.Needs, need)
			out.Needs = append(out.Needs, need)
			if !n.Soft {
				sv.NeedsCount++
			}
		}
		out.Servers = append(out.Servers, sv)
		for _, app := range res.status.Apps {
			out.Apps = append(out.Apps, model.AppView{
				Server:    res.name,
				Name:      app.Name,
				Deploy:    app.Deploy,
				State:     app.State(),
				Running:   app.Running,
				Stopped:   app.Stopped,
				Addresses: app.Addresses,
				Password:  app.Password,
				Catalog:   app.Catalog,
				Version:   app.Version,
			})
		}
	}

	if withBackups && s.opts.Backups != nil && len(out.Apps) > 0 {
		out.Backups = s.backups(ctx, out.Apps, now)
	}
	return out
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
		for _, db := range res.list {
			bv := model.BackupView{
				Server:        app.Server,
				App:           app.Name,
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
	}
	return out
}
