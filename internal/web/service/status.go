package service

import (
	"context"

	"github.com/axadrn/moin/internal/state"
	"github.com/axadrn/moin/internal/web/model"
)

type Status struct {
	*state.Store
	runner *Runner
}

func NewStatus(opts model.Options, r *Runner) *Status {
	return &Status{
		Store:  state.NewStore(opts),
		runner: r,
	}
}

func (s *Status) Overview(ctx context.Context, withBackups, force bool) model.Overview {
	out := s.Store.Overview(ctx, withBackups, force)
	out.ActiveRun = s.runner.ActiveChange()
	return out
}

func (s *Status) CachedOverview(withBackups bool) (model.Overview, bool) {
	out, ok := s.Store.CachedOverview(withBackups)
	if !ok {
		return model.Overview{}, false
	}
	out.ActiveRun = s.runner.ActiveChange()
	return out, true
}
