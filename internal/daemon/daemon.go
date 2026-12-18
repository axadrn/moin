package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const DefaultStateDir = "/var/lib/" + build.Name

func StateDir() string {
	if dir := build.Getenv("STATE_DIR"); dir != "" {
		return dir
	}
	return DefaultStateDir
}

const securityEvery = time.Minute

func Run(ctx context.Context, dir string) error {
	if _, err := LoadConfig(); err != nil {
		return err
	}
	if err := moveServerJSON(dir); err != nil {
		slog.Error("security", "problem", err)
	}
	if err := MoveToAppJSON(dir); err != nil {
		return err
	}
	a := newApps(dir)
	a.backups.recover(ctx)
	a.removeOldTemp()
	a.recoverDeploys(ctx)
	if a.hasApps() {
		logf := func(format string, args ...any) { slog.Info(fmt.Sprintf(format, args...)) }
		if err := a.ensureProxy(ctx, "", logf); err != nil {
			slog.Error("proxy", "problem", err)
		} else if err := a.leaveProxyNetwork(ctx); err != nil {
			slog.Error("proxy", "problem", err)
		}
	}
	go a.backups.loop(ctx)
	go a.cleanups(ctx)
	go keepSecurity(ctx, dir, a)
	go newFollower(a).loop(ctx)
	go countKnocks(ctx, dir)
	newWatch(a).loop(ctx)
	return nil
}
