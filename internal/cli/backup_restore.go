package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

const inBucket = "bucket"

type storedBackup struct {
	ID       string    `json:"id"`
	Where    string    `json:"where"`
	At       time.Time `json:"at"`
	Size     int64     `json:"size"`
	Database string    `json:"-"`
}

type databaseBackups struct {
	protocol.DatabaseBackup
	Backups []storedBackup `json:"backups"`
}

func bucketBackups(databases []protocol.DatabaseBackup) []databaseBackups {
	list := make([]databaseBackups, 0, len(databases))
	for _, database := range databases {
		entry := databaseBackups{DatabaseBackup: database, Backups: []storedBackup{}}
		for _, backup := range database.Backups {
			entry.Backups = append(entry.Backups, storedBackup{ID: backup.ID, Where: inBucket, At: backup.At, Size: backup.Size, Database: database.Database})
		}
		entry.DatabaseBackup.Backups = nil
		list = append(list, entry)
	}
	return list
}

func listBackups(ctx context.Context, server, app, from string, said io.Writer) ([]databaseBackups, error) {
	databases, err := backupsFrom(ctx, server, app, from, said)
	if err != nil {
		return nil, err
	}
	list := bucketBackups(databases)
	for _, entry := range list {
		slices.SortStableFunc(entry.Backups, func(a, b storedBackup) int { return b.At.Compare(a.At) })
	}
	return list, nil
}

func backupsRestore(ctx context.Context, c *Call) error {
	app := c.App()
	ctx = onStderr(ctx, c.Stdin)
	return onApp(ctx, c, app, func(server string) error {
		return restoreOnServer(ctx, c, server, app)
	})
}

func restoreOnServer(ctx context.Context, c *Call, server, app string) error {
	to, database, err := resolveRestoreTarget(ctx, c, server, app, c.Flag("db"), c.Flag("from"), c.Flag("to"))
	if err != nil {
		return err
	}
	from := c.Flag("from")
	keyFile := c.Flag("key-file")
	name, chosen := pickBackup(ctx, server, app, database, from, to)
	if err := confirm(ctx, c.Yes(), restoreQuestion(app, chosen)); err != nil {
		return err
	}
	restored, err := runRestore(ctx, server, app, name, from, keyFile, chosen, c.Stdin)
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(c.Stdout, restored)
	}
	done(c.Stdout, "%s of %s is back at %s", restored.Database, app, restored.To)
	hint(c.Stdout, "Undo it with", restoreLine(app, server, "", restored.Undo))
	return nil
}

func resolveRestoreTarget(ctx context.Context, c *Call, server, app, database, from, to string) (string, string, error) {
	if to != "" {
		return to, database, nil
	}
	if _, ok := onTerminal(ctx); !ok {
		return "", "", needsBackup(c, "to", app, server)
	}
	databases, err := listBackups(ctx, server, app, from, os.Stderr)
	if err != nil {
		return "", "", err
	}
	picked, err := needBackup(ctx, c, "to", app, server, database, databases)
	if err != nil {
		return "", "", err
	}
	return picked.ID, picked.Database, nil
}

func restoreQuestion(app string, chosen storedBackup) string {
	return fmt.Sprintf("Put the data of %s back to %s? The app stops for a moment.", app, chosen.ID)
}

func runRestore(ctx context.Context, server, app, name, from, keyFile string, chosen storedBackup, stdin io.Reader) (daemon.Restored, error) {
	var key *age.HybridIdentity
	var err error
	if keyFile != "" {
		if key, err = yourKey(ctx, keyFile, stdin); err != nil {
			return daemon.Restored{}, err
		}
	}
	restored, err := restoreBackup(ctx, server, app, name, chosen.ID, from, key, os.Stderr)
	if _, ok := onTerminal(ctx); ok && errors.Is(err, daemon.ErrNeedsYourKey) {
		if key, err = yourKey(ctx, "", stdin); err != nil {
			return daemon.Restored{}, err
		}
		restored, err = restoreBackup(ctx, server, app, name, chosen.ID, from, key, os.Stderr)
	}
	if errors.Is(err, daemon.ErrNeedsYourKey) {
		return daemon.Restored{}, fmt.Errorf("%w. Open it with your backup key: `%s --key-file <file|->`", err, restoreLine(app, server, from, chosen.ID))
	}
	return restored, err
}

func needBackup(ctx context.Context, c *Call, need, app, server, name string, databases []databaseBackups) (storedBackup, error) {
	on, ok := onTerminal(ctx)
	var backups []storedBackup
	for _, database := range databases {
		if name != "" && database.Database != name {
			continue
		}
		backups = append(backups, database.Backups...)
		for _, undo := range database.Undos {
			if need == "to" {
				backups = append(backups, storedBackup{ID: "undo-" + undo.ID, Where: "before a restore", At: undo.At, Database: database.Database})
			}
		}
	}
	if !ok || len(backups) == 0 {
		return storedBackup{}, needsBackup(c, need, app, server)
	}
	slices.SortStableFunc(backups, func(a, b storedBackup) int { return b.At.Compare(a.At) })
	var choices []terminal.Choice
	now := time.Now()
	for _, backup := range backups {
		details := []string{backup.Database, backup.Where}
		if backup.Size > 0 {
			details = append(details, human.Size(float64(backup.Size)))
		}
		choices = append(choices, terminal.Choice{Name: backup.ID, Hint: human.Ago(backup.At, now) + "  " + terminal.Muted.Render(strings.Join(details, "  "))})
	}
	index, err := on.pick(ctx, "Which backup?", choices, 0)
	if err != nil {
		return storedBackup{}, err
	}
	return backups[index], nil
}

func needsBackup(c *Call, need, app, server string) error {
	return fmt.Errorf("%s %s needs --%s. Type: `%s`. See backups with `%s backup --app %s --server %s`",
		build.Name, c.name, need, c.lineWith(app, server, need), build.Name, app, server)
}

func restoreBackup(ctx context.Context, server, app, database, to, from string, key *age.HybridIdentity, said io.Writer) (daemon.Restored, error) {
	line := []string{"restore", app, "--to", to, "--db", database, "--from", from}
	var stdin io.Reader
	if key != nil {
		line = append(line, "--key-stdin")
		stdin = strings.NewReader(key.String() + "\n")
	}
	var restored daemon.Restored
	err := sshAnswer(ctx, server, line, stdin, said, &restored)
	return restored, err
}

func pickBackup(ctx context.Context, server, app, name, from, to string) (database string, chosen storedBackup) {
	return name, storedBackup{ID: to, Where: inBucket}
}
