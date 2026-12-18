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
	copy := c.Flag("copy")
	name := c.Flag("db")
	out := c.Flag("out")
	keyFile := c.Flag("key-file")
	app := c.App()
	ctx = onStderr(ctx, stdin)
	prompts := colors(os.Stderr)
	return onApp(ctx, c, app, func(server string) error {
		databases, err := appBackups(ctx, server, app, os.Stderr)
		if err != nil {
			return err
		}
		if copy == "" {
			list := []databaseBackups{}
			for _, database := range databases {
				entry := databaseBackups{DatabaseBackup: database}
				for _, each := range database.Copies {
					entry.Copies = append(entry.Copies, storedCopy{ID: each.ID, Where: inBucket, At: each.At, Database: database.Database})
				}
				list = append(list, entry)
			}
			picked, err := needCopy(ctx, c, "copy", app, server, "", name, list)
			if err != nil {
				return err
			}
			copy, name = picked.ID, picked.Database
		}
		backup, err := databaseOf(c, app, server, databases, name, copy)
		if err != nil {
			return err
		}
		key, err := yourKey(ctx, keyFile, stdin)
		if err != nil {
			return err
		}
		file := cmp.Or(out, downloadName(app, backup.Database, len(databases) > 1, copy, backup.Kind))
		var size int64
		err = task(prompts, "Downloading the copy "+copy+" of "+backup.Database, func() error {
			size, err = downloadCopy(ctx, server, app, backup.Database, copy, backup.Kind, key, file, stdout)
			return err
		})
		if err != nil || file == "-" {
			return err
		}
		done(stdout, "Wrote %s of %s to %s, %s", backup.Database, app, file, human.Size(float64(size)))
		return nil
	})
}

func databaseOf(c *Call, app, server string, databases []protocol.DatabaseBackup, name, copy string) (protocol.DatabaseBackup, error) {
	var found []protocol.DatabaseBackup
	for _, database := range databases {
		if name != "" && database.Database != name {
			continue
		}
		if slices.ContainsFunc(database.Copies, func(each protocol.Copy) bool { return each.ID == copy }) {
			found = append(found, database)
		}
	}
	switch len(found) {
	case 0:
		return protocol.DatabaseBackup{}, fmt.Errorf("the bucket has no copy %s of %s. Only copies in the bucket download. See them with `%s backup --app %s --server %s`", copy, cmp.Or(name, app), build.Name, app, server)
	case 1:
		return found[0], nil
	}
	return protocol.DatabaseBackup{}, fmt.Errorf("%s has the copy %s in more than one database. Name one: `%s`", app, copy, c.lineWith(app, server, "db"))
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

func downloadName(app, database string, several bool, copy, kind string) string {
	name := app
	if several {
		base := strings.TrimSuffix(path.Base(database), path.Ext(database))
		if kind != "" {
			base = strings.ReplaceAll(database, "/", "-")
		}
		name += "-" + base
	}
	return name + "-" + copy + downloadExtension(kind)
}

func downloadExtension(kind string) string {
	if kind == "" {
		return ".db"
	}
	return strings.TrimSuffix(strings.TrimPrefix(protocol.CopyFile("", kind), "copies/"), protocol.Encrypted)
}

func downloadCopy(ctx context.Context, server, app, database, copy, kind string, key age.Identity, file string, stdout io.Writer) (int64, error) {
	reader, writer := io.Pipe()
	defer reader.Close()
	go func() {
		line := hereLine("bucket", "key", "send", app, "--db", database, "--copy", copy)
		writer.CloseWithError(sshRun(ctx, server, line, nil, writer, os.Stderr))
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
	plain, err := daemon.DecryptCopy(encrypted, key)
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
