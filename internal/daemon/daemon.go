// Package daemon is moin on a server: `moin daemon`, which runs the timers,
// and what `moin here …` does there for the CLI on your laptop, over SSH.
// The daemon takes no commands and listens nowhere. It copies the
// databases into the bucket and to the watchers that take copies, proves
// every day that a copy restores, alerts and reports to the watchers.
package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/axadrn/moin/internal/build"
)

// DefaultStateDir is where moin keeps its state on a server. MOIN_STATE_DIR
// overrides it, for example when a daemon runs without root in development.
const DefaultStateDir = "/var/lib/" + build.Name

// StateDir returns MOIN_STATE_DIR or DefaultStateDir.
func StateDir() string {
	if dir := build.Getenv("STATE_DIR"); dir != "" {
		return dir
	}
	return DefaultStateDir
}

// securityEvery is how often the daemon checks that the server still has
// the security `moin secure` set, and puts back what drifted.
const securityEvery = time.Minute

// Run runs the timers until ctx ends: backups and their daily check, the
// cleanup of old images, the security of the server, and every minute a
// report to the watchers and the alerts.
func Run(ctx context.Context, dir string) error {
	if _, err := LoadConfig(); err != nil {
		return err
	}
	// What an older moin closed moves into the config before anything
	// reads it, right after an update. When it can't, the daemon still
	// runs: it closes and opens nothing, and alerts (watch.look). It can
	// go with moveServerJSON.
	if err := moveServerJSON(dir); err != nil {
		slog.Error("security", "problem", err)
	}
	// An app's small files from an older moin move into its app.json
	// first. It can go after the next release.
	if err := MoveToAppJSON(dir); err != nil {
		return err
	}
	a := newApps(dir)
	// What a command that stopped left behind ends first: a restore's
	// switch is one step, so the database is whole.
	a.backups.recover(ctx)
	a.removeOldTemp()
	a.recoverDeploys(ctx)
	// The proxy as this version runs it, right after an update too, on
	// the networks of the apps it routes to.
	if a.hasApps() {
		logf := func(format string, args ...any) { slog.Info(fmt.Sprintf(format, args...)) }
		// The apps move off the old proxy's network only when the new
		// proxy runs, so they never lose it.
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
