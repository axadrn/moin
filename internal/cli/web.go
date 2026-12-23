package cli

import (
	"context"
	"os"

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
	servers, err := loadServers()
	if err != nil {
		return err
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	return web.Run(ctx, model.Options{
		Binary:      binary,
		Commands:    cliCommands(),
		Servers:     servers,
		Latest:      knownLatest(),
		NoOpen:      c.On("no-open"),
		Stdout:      c.Stdout,
		Status:      quietStatus,
		Backups:     tuiBackups,
		Unreachable: unreachable,
		Check:       checkLine,
	})
}
