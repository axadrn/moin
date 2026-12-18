package cli

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/tui"
	"github.com/axadrn/moin/protocol"
)

func openTUI(ctx context.Context, stdout io.Writer) error {
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return overview(ctx, &Call{Stdout: stdout})
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	return tui.Run(ctx, tui.CLI{
		Binary:          binary,
		Commands:        tuiCommands(),
		Servers:         servers,
		Latest:          knownLatest(),
		Status:          quietStatus,
		Backups:         tuiBackups,
		RollbackDeploys: rollbackDeploys,
		Explain:         explain,
		Unreachable:     unreachable,
		Check:           checkLine,
	})
}

func tuiCommands() []tui.Command {
	var commands []tui.Command
	for _, thing := range things {
		for _, action := range thing.Actions {
			command := tui.Command{Words: strings.Fields(thing.Name + " " + action.Name), Does: action.Does, Reads: action.Reads}
			command.Review = !action.Reads && !slices.Contains(action.Flags, flagYes)
			for _, flag := range action.Flags {
				if flag != flagJSON && flag != flagYes {
					command.Flags = append(command.Flags, tui.Flag{Name: flag.Name, Value: flag.Value, Does: flag.Does})
				}
			}
			split, asked := false, 0
			for _, word := range strings.Fields(action.Args) {
				if word == "--" {
					split = true
					continue
				}
				ask := action.Asks[asked]
				asked++
				if split || strings.HasPrefix(word, "[") {
					command.Asks = append(command.Asks, tui.Ask{Question: ask.Question, Value: ask.Value, Split: split})
				}
			}
			commands = append(commands, command)
		}
	}
	return commands
}

func tuiBackups(ctx context.Context, server, app string, said io.Writer) ([]protocol.DatabaseBackup, error) {
	list, err := listBackups(ctx, server, app, "", said)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.DatabaseBackup, 0, len(list))
	for _, entry := range list {
		db := entry.DatabaseBackup
		db.Backups = make([]protocol.Backup, 0, len(entry.Backups))
		for _, backup := range entry.Backups {
			db.Backups = append(db.Backups, protocol.Backup{
				ID:    backup.ID,
				At:    backup.At,
				Size:  backup.Size,
				Where: backup.Where,
			})
		}
		if len(db.Backups) > 0 && (db.BackedUpAt == nil || db.Backups[0].At.After(*db.BackedUpAt)) {
			newest := db.Backups[0].At
			db.BackedUpAt = &newest
		}
		out = append(out, db)
	}
	return out, nil
}
