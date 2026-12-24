package cli

import (
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"filippo.io/age"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

func backupsDownload(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	id := c.Flag("backup")
	name := c.Flag("db")
	out := c.Flag("out")
	keyFile := c.Flag("key-file")
	app := c.App()
	ctx = onStderr(ctx, stdin)
	prompts := colors(os.Stderr)
	return onApp(ctx, c, app, func(server string) error {
		if id == "" {
			if _, ok := onTerminal(ctx); !ok {
				return needsBackup(c, "backup", app, server)
			}
		}
		databases, err := backupsFrom(ctx, server, app, "", os.Stderr)
		if err != nil {
			return err
		}
		if id == "" {
			list := []databaseBackups{}
			for _, database := range databases {
				entry := databaseBackups{DatabaseBackup: database}
				for _, each := range database.Backups {
					entry.Backups = append(entry.Backups, storedBackup{ID: each.ID, Where: inBucket, At: each.At, Database: database.Database})
				}
				list = append(list, entry)
			}
			picked, err := needBackup(ctx, c, "backup", app, server, name, list)
			if err != nil {
				return err
			}
			id, name = picked.ID, picked.Database
		}
		backup, err := databaseOf(c, app, server, databases, name, id)
		if err != nil {
			return err
		}
		if !protocol.ValidBackupID(id) {
			return fmt.Errorf("%q is not a valid backup ID", id)
		}
		key, err := yourKey(ctx, keyFile, stdin)
		if err != nil {
			return err
		}
		file := out
		if file == "" {
			if file, err = downloadName(app, backup.Database, len(databases) > 1, id, backup.Kind); err != nil {
				return err
			}
		}
		var size int64
		err = task(prompts, "Downloading the backup "+id+" of "+backup.Database, func() error {
			size, err = downloadBackup(ctx, server, app, backup.Database, id, backup.Kind, key, file, stdout)
			return err
		})
		if err != nil || file == "-" {
			return err
		}
		done(stdout, "Wrote %s of %s to %s, %s", backup.Database, app, file, human.Size(float64(size)))
		return nil
	})
}

func databaseOf(c *Call, app, server string, databases []protocol.DatabaseBackup, name, backup string) (protocol.DatabaseBackup, error) {
	var found []protocol.DatabaseBackup
	for _, database := range databases {
		if name != "" && database.Database != name {
			continue
		}
		if slices.ContainsFunc(database.Backups, func(each protocol.Backup) bool { return each.ID == backup }) {
			found = append(found, database)
		}
	}
	switch len(found) {
	case 0:
		return protocol.DatabaseBackup{}, fmt.Errorf("the bucket has no backup %s of %s. Only backups in the bucket download. See them with `%s backup --app %s --server %s`", backup, cmp.Or(name, app), build.Name, app, server)
	case 1:
		return found[0], nil
	}
	return protocol.DatabaseBackup{}, fmt.Errorf("%s has the backup %s in more than one database. Name one: `%s`", app, backup, c.lineWith(app, server, "db"))
}

func yourKey(ctx context.Context, file string, stdin io.Reader) (*age.HybridIdentity, error) {
	if file == "" {
		return askBackupKey(ctx, stdin, "Your backup key:")
	}
	var body []byte
	var err error
	if file == "-" {
		body, err = io.ReadAll(io.LimitReader(stdin, 64<<10))
	} else {
		body, err = os.ReadFile(file)
	}
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(string(body)) {
		if key, err := age.ParseHybridIdentity(strings.TrimSpace(line)); err == nil {
			return key, nil
		}
	}
	return nil, errors.New("--key-file holds no backup key: one starts with AGE-SECRET-KEY-PQ-1")
}

func downloadName(app, database string, several bool, backup, kind string) (string, error) {
	if !protocol.ValidBackupID(backup) {
		return "", fmt.Errorf("%q is not a valid backup ID", backup)
	}
	name := app
	if several {
		base := strings.TrimSuffix(path.Base(database), path.Ext(database))
		if kind != "" {
			base = strings.ReplaceAll(database, "/", "-")
		}
		name += "-" + base
	}
	file := filepath.Base(name + "-" + backup + downloadExtension(kind))
	if file == "." || file == ".." || file == string(filepath.Separator) {
		return "", fmt.Errorf("invalid download name %q", file)
	}
	return file, nil
}

func downloadExtension(kind string) string {
	if kind == "" {
		return ".db"
	}
	return strings.TrimSuffix(strings.TrimPrefix(protocol.BackupFile("", kind), "backups/"), protocol.Encrypted)
}

func downloadBackup(ctx context.Context, server, app, database, backup, kind string, key age.Identity, file string, stdout io.Writer) (int64, error) {
	runCtx, cancel := context.WithCancel(ctx)
	reader, writer := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		line := hereLine("bucket", "key", "send", app, "--db", database, "--backup", backup)
		writer.CloseWithError(sshRun(runCtx, server, line, nil, writer, os.Stderr))
	}()
	defer func() {
		reader.Close()
		cancel()
		<-done
	}()
	if file == "-" {
		return writePlain(reader, kind, key, raw(stdout))
	}
	part := file + ".part"
	target, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	defer os.Remove(part)
	size, err := writePlain(reader, kind, key, target)
	if err := cmp.Or(err, target.Close()); err != nil {
		return 0, err
	}
	return size, os.Rename(part, file)
}

func writePlain(encrypted io.Reader, kind string, key age.Identity, w io.Writer) (int64, error) {
	plain, err := daemon.DecryptBackup(encrypted, key)
	if err != nil {
		return 0, err
	}
	if kind == "" {
		if plain, err = gzip.NewReader(plain); err != nil {
			return 0, fmt.Errorf("what it holds is not a database: %w", err)
		}
	}
	return io.Copy(w, plain)
}
