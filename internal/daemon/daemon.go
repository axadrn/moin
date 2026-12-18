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
	config, err := LoadConfig()
	if err != nil {
		return fmt.Errorf("%w. Fix it or run `%s server update` again", err, build.Name)
	}
	a := newApps(dir)
	b := newBackups(a)
	b.good = config
	b.recover(ctx)
	a.removeOldTemp()
	a.recoverDeploys(ctx)
	if a.hasApps() {
		logf := func(format string, args ...any) { slog.Info(fmt.Sprintf(format, args...)) }
		if err := a.ensureProxy(ctx, "", logf); err != nil {
			slog.Error("proxy", "problem", err)
		}
	}
	go b.loop(ctx)
	go a.cleanups(ctx)
	go keepSecurity(ctx, a)
	go newFollower(a, b).loop(ctx)
	newWatch(a, b).loop(ctx)
	return nil
}
