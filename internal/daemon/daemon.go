package daemon

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
)

const defaultStateDir = "/var/lib/" + build.Name

func StateDir() string {
	if dir := build.Getenv("STATE_DIR"); dir != "" {
		return dir
	}
	return defaultStateDir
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
	a.removeOldCheckContainers(ctx)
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
	go newFollower(a, b, io.Discard).loop(ctx)
	newWatch(a, b).loop(ctx)
	return nil
}

func (a *apps) removeOldCheckContainers(ctx context.Context) {
	prefix := tempName("check-")
	out, err := a.output(ctx, "docker", "ps", "-a", "--filter", "name="+prefix, "--format", "{{.Names}}")
	if err != nil {
		slog.Warn("list old check containers", "error", err)
		return
	}
	for _, name := range strings.Fields(out) {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		if _, err := a.output(ctx, "docker", "rm", "-f", "-v", name); err != nil {
			slog.Warn("remove old check container", "container", name, "error", err)
		}
	}
}
