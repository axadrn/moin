package tui

import (
	"context"
	"io"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

type CLI struct {
	Servers        []string
	Latest         string
	Update         func(server string) []string
	Status         func(ctx context.Context, server string) (daemon.Status, error)
	Follow         func(server string, status daemon.Status) string
	Logs           func(ctx context.Context, server, app string, out io.Writer) error
	Backups        func(ctx context.Context, server, app string, said io.Writer) ([]protocol.DatabaseBackup, error)
	Releases       func(ctx context.Context, server, app string, said io.Writer) ([]daemon.Release, error)
	ReleaseChoices func(releases []daemon.Release, now time.Time) ([]terminal.Choice, int)
	Restart        func(ctx context.Context, server, app string, log io.Writer) (daemon.Result, error)
	Rollback       func(ctx context.Context, server, app string, number int, log io.Writer) (daemon.Result, error)
	Backup         func(ctx context.Context, server, app string, said io.Writer) ([]daemon.Copied, error)
	Restore        func(ctx context.Context, server, app, database, to string, said io.Writer) (daemon.Restored, error)
	Compose        func(ctx context.Context, server, app string, said io.Writer) (string, error)
	Explain        func(error) string
	Check          func(database protocol.DatabaseBackup, now time.Time) string
}

func Run(ctx context.Context, cli CLI) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	_, err := tea.NewProgram(newModel(ctx, cli), tea.WithContext(ctx)).Run()
	return err
}
