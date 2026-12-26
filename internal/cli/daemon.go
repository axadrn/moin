package cli

import (
	"context"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
)

var daemonThing = Thing{Name: "daemon", Does: "Manage the " + build.Name + " daemon on a server", Actions: []Action{
	{Name: "unlock", Does: "Reopen public SSH (run on the server via your provider's web console)", Run: unlock},
	{Name: "uninstall", Confirm: "type", Does: "Uninstall " + build.Name + " from this server (apps keep running by default)", Flags: []Flag{
		{"apps", "", "also remove all apps, their data, the proxy, the tunnel, and the firewall"},
		flagYes,
	}, Run: uninstallDaemon},
}}

func uninstallDaemon(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	dir := daemon.StateDir()
	withApps := c.On("apps")
	stdout := c.Stdout
	question := "Remove " + build.Name + " from this server? The apps keep running."
	if withApps {
		question = "Remove " + build.Name + " and every app on this server with its data? This cannot be undone."
	}
	if err := confirm(ctx, c.Yes(), question); err != nil {
		return err
	}
	kept, err := daemon.Uninstall(ctx, dir, withApps, func(format string, args ...any) { step(stdout, format, args...) })
	if err != nil {
		return err
	}
	done(stdout, "%s is removed from this server", build.Name)
	if len(kept) > 0 {
		note(stdout, "Still here: "+strings.Join(kept, "; ")+".")
	}
	if !withApps {
		hint(stdout, "Remove the apps and their data too, as root, with", build.Name+" daemon uninstall --apps")
	}
	return nil
}
