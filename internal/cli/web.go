package cli

import (
	"context"
	"os"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/web"
	"github.com/axadrn/moin/internal/web/model"
)

var flagNoOpen = Flag{"no-open", "", "print the URL without opening a browser"}

var webThing = Thing{Name: "web", Does: "Open the local web UI", Actions: []Action{
	{Does: "Open the local web UI on 127.0.0.1", Flags: []Flag{flagNoOpen}},
}}

func runWeb(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	return web.Run(ctx, model.Options{
		Binary:      binary,
		Commands:    cliCommands(),
		Servers:     loadServers,
		Latest:      knownLatest(),
		NoOpen:      c.On("no-open"),
		Stdout:      c.Stdout,
		Status:      quietStatus,
		Bucket:      webBucket,
		Backups:     tuiBackups,
		Unreachable: unreachable,
		Check:       checkLine,
	})
}

func webBucket(ctx context.Context, server string) (daemon.BucketCheck, *daemon.BackupKey, error) {
	each, err := loadServerBackups(ctx, server)
	return each.BucketCheck, each.BackupKey, err
}
