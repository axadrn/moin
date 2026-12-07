package cli

import (
	"context"
	"io"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/tui"
	"github.com/axadrn/moin/protocol"
)

// openTUI is `moin` alone on a terminal: the terminal UI, on the same
// functions as the commands. Without servers there is nothing to show
// yet, so it says how to start, as `moin` does.
func openTUI(ctx context.Context, stdout io.Writer) error {
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 {
		return overview(ctx, "", nil, stdout)
	}
	latest := knownLatest()
	return tui.Run(ctx, tui.CLI{
		Servers: servers,
		Latest:  latest,
		Update:  func(server string) []string { return updateCommands(server, latest) },
		Status:  quietStatus,
		// The list shows the new name: the screen has no room for the line.
		Follow: func(server string, status daemon.Status) string {
			return followName(server, status, io.Discard)
		},
		Logs: func(ctx context.Context, server, app string, out io.Writer) error {
			return appLogs(ctx, server, app, 200, true, out, out)
		},
		Backups:        tuiBackups,
		Releases:       appReleases,
		ReleaseChoices: releaseChoices,
		Restart:        restartApp,
		Rollback:       rollBack,
		Backup:         backupNow,
		Restore: func(ctx context.Context, server, app, database, to string, said io.Writer) (daemon.Restored, error) {
			return restoreCopy(ctx, server, app, database, to, "", nil, said)
		},
		Compose: func(ctx context.Context, server, app string, said io.Writer) (string, error) {
			file, err := appCompose(ctx, server, app, said)
			return file.Compose, err
		},
		Explain: explain,
		Check:   checkLine,
	})
}

// tuiBackups lists every database of app on server with its copies in the
// bucket and in moin cloud, newest first, leaving out cache notes.
func tuiBackups(ctx context.Context, server, app string, said io.Writer) ([]protocol.DatabaseBackup, error) {
	list, err := listBackups(ctx, server, app, "", said)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.DatabaseBackup, 0, len(list))
	for _, entry := range list {
		if entry.Note != "" {
			continue
		}
		db := entry.DatabaseBackup
		db.Copies = make([]protocol.Copy, 0, len(entry.Copies))
		for _, copy := range entry.Copies {
			db.Copies = append(db.Copies, protocol.Copy{
				ID:    copy.ID,
				At:    copy.At,
				Size:  copy.Size,
				Plain: copy.Plain,
				Where: copy.Where,
			})
		}
		if len(db.Copies) > 0 && (db.CopiedAt == nil || db.Copies[0].At.After(*db.CopiedAt)) {
			newest := db.Copies[0].At
			db.CopiedAt = &newest
		}
		out = append(out, db)
	}
	return out, nil
}
