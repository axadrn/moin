package cli

import (
	"context"
	"io"
	"os"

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
		Commands:        cliCommands(),
		Servers:         servers,
		Latest:          knownLatest(),
		Status:          quietStatus,
		Backups:         tuiBackups,
		RollbackDeploys: rollbackDeploys,
		Unreachable:     unreachable,
		Check:           checkLine,
	})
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
