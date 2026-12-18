package tui

import (
	"context"
	"io"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/protocol"
)

type CLI struct {
	Binary          string
	Commands        []Command
	Servers         []string
	Latest          string
	Status          func(ctx context.Context, server string) (daemon.Status, error)
	Backups         func(ctx context.Context, server, app string, said io.Writer) ([]protocol.DatabaseBackup, error)
	RollbackDeploys func(ctx context.Context, server, app string, said io.Writer) ([]daemon.RollbackDeploy, error)
	Explain         func(error) string
	Unreachable     func(error) string
	Check           func(database protocol.DatabaseBackup, now time.Time) string
}

type Command struct {
	Words  []string
	Does   string
	Asks   []Ask
	Flags  []Flag
	Reads  bool
	Review bool
}

type Ask struct {
	Question string
	Value    string
	Split    bool
}

type Flag struct {
	Name  string
	Value string
	Does  string
}

func Run(ctx context.Context, cli CLI) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m := newModel(ctx, cli)
	_, err := tea.NewProgram(m, tea.WithContext(ctx)).Run()
	for _, r := range []*run{m.run, m.background} {
		if r != nil {
			m.drop(r)
			<-r.exited
		}
	}
	return err
}
