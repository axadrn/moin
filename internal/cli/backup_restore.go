package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

func inCloud(ctx context.Context, server, from, app string, said io.Writer) []storedBackup {
	session, err := loadCloudSession()
	if err != nil {
		return nil
	}
	var list []struct {
		ID       string    `json:"id"`
		Database string    `json:"database"`
		MadeAt   time.Time `json:"made_at"`
		Size     int64     `json:"size"`
	}
	query := url.Values{"server": {cmp.Or(from, server)}, "app": {app}}.Encode()
	if _, err := session.call(ctx, http.MethodGet, "/api/cloud/backups?"+query, nil, &list); err != nil {
		printError(said, err)
		return nil
	}
	backups := []storedBackup{}
	for _, backup := range list {
		backups = append(backups, storedBackup{ID: backup.ID, Where: cloudName, At: backup.MadeAt, Size: backup.Size, Database: backup.Database})
	}
	return backups
}

func listBackups(ctx context.Context, server, app, from string, said io.Writer) ([]databaseBackups, error) {
	databases, err := backupsFrom(ctx, server, app, from, said)
	if err != nil {
		return nil, err
	}
	list := []databaseBackups{}
	for _, database := range databases {
		entry := databaseBackups{DatabaseBackup: database, Backups: []storedBackup{}}
		for _, backup := range database.Backups {
			entry.Backups = append(entry.Backups, storedBackup{ID: backup.ID, Where: inBucket, At: backup.At, Size: backup.Size, Database: database.Database})
		}
		entry.DatabaseBackup.Backups = nil
		list = append(list, entry)
	}
	for _, backup := range inCloud(ctx, server, from, app, said) {
		index := slices.IndexFunc(list, func(entry databaseBackups) bool { return entry.Database == backup.Database })
		if index < 0 {
			list = append(list, databaseBackups{DatabaseBackup: protocol.DatabaseBackup{Database: backup.Database}})
			index = len(list) - 1
		}
		list[index].Backups = append(list[index].Backups, backup)
	}
	for _, entry := range list {
		slices.SortStableFunc(entry.Backups, func(a, b storedBackup) int { return b.At.Compare(a.At) })
	}
	return list, nil
}

func backupsRestore(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	to := c.Flag("to")
	database := c.Flag("db")
	from := c.Flag("from")
	keyFile := c.Flag("key-file")
	app := c.App()
	ctx = onStderr(ctx, stdin)
	return onApp(ctx, c, app, func(server string) error {
		if to == "" {
			databases, err := listBackups(ctx, server, app, from, os.Stderr)
			if err != nil {
				return err
			}
			picked, err := needBackup(ctx, c, "to", app, server, from, database, databases)
			if err != nil {
				return err
			}
			to, database = picked.ID, picked.Database
		}
		name, chosen := pickBackup(ctx, server, app, database, from, to)
		question := fmt.Sprintf("Put the data of %s back to %s?", app, chosen.ID)
		if chosen.Where == cloudName {
			question = fmt.Sprintf("Put the data of %s back to the backup %s in %s, taken %s?", app, chosen.ID, chosen.Where, human.Date(chosen.At))
		}
		if err := confirm(ctx, c.Yes(), question+" The app stops for a moment."); err != nil {
			return err
		}
		var restored daemon.Restored
		if chosen.Where == cloudName {
			key, err := yourKey(ctx, keyFile, stdin)
			if err != nil {
				return err
			}
			if restored, err = restoreFromCloud(ctx, server, app, name, chosen, key); err != nil {
				return err
			}
		} else {
			var key *age.HybridIdentity
			var err error
			if keyFile != "" {
				if key, err = yourKey(ctx, keyFile, stdin); err != nil {
					return err
				}
			}
			restored, err = restoreBackup(ctx, server, app, name, chosen.ID, from, key, os.Stderr)
			if _, ok := onTerminal(ctx); ok && errors.Is(err, daemon.ErrNeedsYourKey) {
				if key, err = yourKey(ctx, "", stdin); err != nil {
					return err
				}
				restored, err = restoreBackup(ctx, server, app, name, chosen.ID, from, key, os.Stderr)
			}
			if errors.Is(err, daemon.ErrNeedsYourKey) {
				return fmt.Errorf("%w. Open it with your backup key: `%s --key-file <file|->`. A backup from before post-quantum keys opens only by hand, with your old key: `age -d -i <old key file> <backup>`", err, restoreLine(app, server, from, chosen.ID))
			}
			if err != nil {
				return err
			}
		}
		if c.JSON() {
			return printJSON(stdout, restored)
		}
		done(stdout, "%s of %s is back at %s", restored.Database, app, restored.To)
		hint(stdout, "Undo it with", restoreLine(app, server, "", restored.Undo))
		return nil
	})
}

func needBackup(ctx context.Context, c *Call, need, app, server, from, name string, databases []databaseBackups) (storedBackup, error) {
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
		return storedBackup{}, needsBackup(c, need, app, server, from, name, databases)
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

func needsBackup(c *Call, need, app, server, from, name string, databases []databaseBackups) error {
	var backups []storedBackup
	known := name == ""
	for _, database := range databases {
		if name == "" || database.Database == name {
			known = true
			backups = append(backups, database.Backups...)
		}
	}
	line := c.lineWith(app, server, need)
	switch {
	case !known:
		return fmt.Errorf("%s has no database %s. See them with `%s backup --app %s --server %s`", app, name, build.Name, app, server)
	case len(backups) == 0 && from != "":
		return fmt.Errorf("%s %s needs --%s, and %s made no backup of %s that %s can find. Type: `%s`", build.Name, c.name, need, from, cmp.Or(name, app), server, line)
	case len(backups) == 0:
		return fmt.Errorf("%s %s needs --%s, and %s on %s has no backup yet. Take one: `%s backup add --app %s --server %s`", build.Name, c.name, need, cmp.Or(name, app), server, build.Name, app, server)
	}
	slices.SortStableFunc(backups, func(a, b storedBackup) int { return b.At.Compare(a.At) })
	lines := ""
	for _, backup := range backups[:min(len(backups), 5)] {
		lines += fmt.Sprintf("\n  %s  %s  %s  %s", backup.ID, backup.Where, backup.Database, human.Ago(backup.At, time.Now()))
	}
	where := "on " + server
	if from != "" {
		where = "that " + from + " made"
	}
	return fmt.Errorf("%s %s needs --%s. Type: `%s`. The newest backups of %s %s:%s", build.Name, c.name, need, line, app, where, lines)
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

func restoreFromCloud(ctx context.Context, server, app, database string, chosen storedBackup, key *age.HybridIdentity) (daemon.Restored, error) {
	session, err := loadCloudSession()
	if err != nil {
		return daemon.Restored{}, err
	}
	var download struct {
		URL string `json:"url"`
	}
	if _, err := session.call(ctx, http.MethodPost, "/api/cloud/backups/"+url.PathEscape(chosen.ID)+"/download", nil, &download); err != nil {
		return daemon.Restored{}, err
	}
	body, err := json.Marshal(daemon.CloudRestore{App: app, Database: database, Backup: chosen.ID, URL: download.URL, Key: key.String()})
	if err != nil {
		return daemon.Restored{}, err
	}
	var restored daemon.Restored
	err = sshJSON(ctx, server, []string{"cloud-restore"}, bytes.NewReader(body), &restored)
	return restored, err
}

func pickBackup(ctx context.Context, server, app, name, from, to string) (database string, chosen storedBackup) {
	for _, backup := range inCloud(ctx, server, from, app, os.Stderr) {
		if backup.ID == to && (name == "" || backup.Database == name) {
			return backup.Database, backup
		}
	}
	return name, storedBackup{ID: to, Where: inBucket}
}

func hereCloudRestore(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer) error {
	var restore daemon.CloudRestore
	if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&restore); err != nil {
		return fmt.Errorf("here cloud-restore reads the restore as JSON on stdin: %w", err)
	}
	value, err := daemon.CloudRestoreHere(ctx, dir, restore, os.Stderr)
	return respond(stdout, value, err)
}
