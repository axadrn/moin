package service

import (
	"context"

	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/web/model"
)

type Status struct {
	store  *state.Store
	runner *Runner
}

func NewStatus(opts model.Options, r *Runner) *Status {
	return &Status{
		store:  state.NewStore(opts),
		runner: r,
	}
}

func (s *Status) Invalidate() {
	s.store.Invalidate()
}

func (s *Status) RecordPendingChange(server, app, kind string) {
	s.store.RecordPendingChange(server, app, kind)
}

func (s *Status) ClearPendingChanges(server, app string) {
	s.store.ClearPendingChanges(server, app)
}

func (s *Status) ServerNames() []string {
	return s.store.ServerNames()
}

func (s *Status) Overview(ctx context.Context, withBackups, force bool) model.Overview {
	out := s.store.Overview(ctx, withBackups, force)
	out.ActiveRun = s.runner.ActiveChange()
	return out
}

func (s *Status) ServerDetail(ctx context.Context, server string, force bool) (model.ServerDetail, error) {
	detail, err := s.store.ServerDetail(ctx, server, force)
	detail.ActiveRun = s.runner.ActiveChange()
	return detail, err
}

func (s *Status) AppDetail(ctx context.Context, server, app string, force bool) (model.AppDetail, error) {
	detail, err := s.store.AppDetail(ctx, server, app, force)
	detail.ActiveRun = s.runner.ActiveChange()
	return detail, err
}

func (s *Status) AppBackups(ctx context.Context, server, app string, force bool) model.AppBackups {
	return s.store.AppBackups(ctx, server, app, force)
}

func (s *Status) CachedAppBackups(server, app string) (model.AppBackups, bool) {
	return s.store.CachedAppBackups(server, app)
}

func (s *Status) CachedOverview(withBackups bool) (model.Overview, bool) {
	out, ok := s.store.CachedOverview(withBackups)
	if !ok {
		return model.Overview{}, false
	}
	out.ActiveRun = s.runner.ActiveChange()
	return out, true
}

func (s *Status) CachedCloud() (model.CloudView, bool) {
	return s.store.CachedCloud()
}

func (s *Status) CachedAppDetail(server, app string) (model.AppDetail, bool) {
	detail, ok := s.store.CachedAppDetail(server, app)
	if !ok {
		return model.AppDetail{}, false
	}
	detail.ActiveRun = s.runner.ActiveChange()
	return detail, true
}

func (s *Status) CachedServerDetail(server string) (model.ServerDetail, bool) {
	detail, ok := s.store.CachedServerDetail(server)
	if !ok {
		return model.ServerDetail{}, false
	}
	detail.ActiveRun = s.runner.ActiveChange()
	return detail, true
}

func (s *Status) Catalog(ctx context.Context) ([]model.CatalogEntry, error) {
	return s.store.Catalog(ctx)
}

func (s *Status) Cloud(ctx context.Context, force bool) model.CloudView {
	return s.store.Cloud(ctx, force)
}
