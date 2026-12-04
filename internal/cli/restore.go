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
	"github.com/axadrn/moin/protocol"
)

// Where the copies are: in the server's bucket, and in moin cloud for a
// paid workspace. After each scheduled copy the server sends the same
// copy there, encrypted with your backup key, where it can't delete it.
// `moin backups` lists them in one table, `moin backups restore` puts one
// back.
//
// A copy in moin cloud comes back like this: moin cloud gives this laptop
// an address to download it from, for a few minutes, and the laptop hands
// it with your backup key to the server over SSH. The data goes from moin
// cloud's bucket to the server, never through this laptop.

// inBucket is the WHERE of a copy in the server's bucket.
const inBucket = "bucket"

// bucketWhere is the WHERE of a copy in the server's bucket. A copy in
// the folder of a name the server had before a rename says so:
// "bucket · shop-server/".
func bucketWhere(copy protocol.Copy) string {
	if copy.Folder == "" {
		return inBucket
	}
	return inBucket + " · " + copy.Folder + "/"
}

// storedCopy is one copy of a database, and where it is: "bucket" or
// "moin cloud".
type storedCopy struct {
	ID    string    `json:"id"`
	Where string    `json:"where"`
	At    time.Time `json:"at"`
	Size  int64     `json:"size"`
	Plain bool      `json:"plain,omitempty"`
	// Database is the database it is of; `moin backups` lists the copies
	// under it.
	Database string `json:"-"`
}

// databaseBackups is how one database is backed up, as `moin backups`
// shows it: what the server says, with the copies in the bucket and in
// moin cloud, newest first.
type databaseBackups struct {
	protocol.DatabaseBackup
	Copies []storedCopy `json:"copies"`
}

// inCloud are the copies of app that server sent to moin cloud; from
// names another server, like one that is gone. None when this laptop is
// not signed in; when moin cloud does not answer, it is said on said.
func inCloud(ctx context.Context, server, from, app string, said io.Writer) []storedCopy {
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
	if _, err := session.call(ctx, http.MethodGet, "/api/cloud/copies?"+query, nil, &list); err != nil {
		printError(said, err)
		return nil
	}
	copies := []storedCopy{}
	for _, copy := range list {
		copies = append(copies, storedCopy{ID: copy.ID, Where: cloudName, At: copy.MadeAt, Size: copy.Size, Database: copy.Database})
	}
	return copies
}

// listBackups is how the databases of app on server are backed up, with
// the copies in the bucket and in moin cloud. from names another server
// whose copies to list, like one that is gone.
func listBackups(ctx context.Context, server, app, from string, said io.Writer) ([]databaseBackups, error) {
	databases, err := backupsFrom(ctx, server, app, from, said)
	if err != nil {
		return nil, err
	}
	list := []databaseBackups{}
	for _, database := range databases {
		entry := databaseBackups{DatabaseBackup: database, Copies: []storedCopy{}}
		for _, copy := range database.Copies {
			entry.Copies = append(entry.Copies, storedCopy{ID: copy.ID, Where: bucketWhere(copy), At: copy.At, Size: copy.Size, Plain: copy.Plain, Database: database.Database})
		}
		entry.DatabaseBackup.Copies = nil
		list = append(list, entry)
	}
	for _, copy := range inCloud(ctx, server, from, app, said) {
		index := slices.IndexFunc(list, func(entry databaseBackups) bool { return entry.Database == copy.Database })
		if index < 0 {
			list = append(list, databaseBackups{DatabaseBackup: protocol.DatabaseBackup{Database: copy.Database}})
			index = len(list) - 1
		}
		list[index].Copies = append(list[index].Copies, copy)
	}
	for _, entry := range list {
		slices.SortStableFunc(entry.Copies, func(a, b storedCopy) int { return b.At.Compare(a.At) })
	}
	return list, nil
}

// backupsRestore is `moin backups restore`: a database goes back to a
// copy, in the bucket or in moin cloud, and what it was before stays as
// an undo. --to names the copy, always: without it, it lists the newest
// copies and stops. What it asks goes to stderr, so stdout holds only the
// answer of --json.
//
// When a server is gone, its copies come back on a new one with your
// backup key: `moin backups restore --app my-app --server new --from
// my-server --to <copy> --key-file key.txt`. A copy in moin cloud always
// needs your backup key.
func backupsRestore(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("backups restore", "backups restore --app <app> --server <server> --to <copy | 2026-11-27T14:07 | undo-…> [--db <name>] [--from <server>] [--key-file <file|->] [--yes] [--json]").withApp().withYes().withJSON()
	to := flags.String("to", "", flags.does("to"))
	database := flags.String("db", "", flags.does("db"))
	from := flags.String("from", "", flags.does("from"))
	keyFile := flags.String("key-file", "", flags.does("key-file"))
	if err := flags.parse(args); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	prompts := terminal(os.Stderr)
	return onApp(ctx, flags, app, func(server string) error {
		if *to == "" {
			databases, err := listBackups(ctx, server, app, *from, os.Stderr)
			if err != nil {
				return err
			}
			return needsCopy(flags, "to", app, server, *from, *database, databases)
		}
		name, chosen := pickCopy(ctx, server, app, *database, *from, *to)
		question := fmt.Sprintf("Put the data of %s back to %s?", app, chosen.ID)
		if chosen.Where == cloudName {
			question = fmt.Sprintf("Put the data of %s back to the copy %s in %s, taken %s?", app, chosen.ID, chosen.Where, chosen.At.UTC().Format("Jan 2 15:04 UTC"))
		}
		if err := confirm(stdin, prompts, flags.yes(), question+" The app stops for a moment."); err != nil {
			return err
		}
		var restored daemon.Restored
		if chosen.Where == cloudName {
			key, err := yourKey(*keyFile, stdin, prompts)
			if err != nil {
				return err
			}
			if restored, err = restoreFromCloud(ctx, server, app, name, chosen, key); err != nil {
				return err
			}
		} else {
			// The server opens its own copies with its own key. Yours is
			// sent when you give it, or when the server needs it: for a
			// copy another server made.
			var key *age.HybridIdentity
			if *keyFile != "" {
				if key, err = yourKey(*keyFile, stdin, prompts); err != nil {
					return err
				}
			}
			restored, err = restoreCopy(ctx, server, app, name, chosen.ID, *from, key, os.Stderr)
			if errors.Is(err, daemon.ErrNeedsYourKey) && isTerminal(stdin) {
				// Nothing changed: ask for your key, and go again.
				if key, err = yourKey("", stdin, prompts); err != nil {
					return err
				}
				restored, err = restoreCopy(ctx, server, app, name, chosen.ID, *from, key, os.Stderr)
			}
			if errors.Is(err, daemon.ErrNeedsYourKey) {
				return fmt.Errorf("%w. Open it with your backup key: `%s --key-file <file|->`. A copy from before post-quantum keys opens only by hand, with your old key: `age -d -i <old key file> <copy>`", err, restoreLine(app, server, *from, chosen.ID))
			}
			if err != nil {
				return err
			}
		}
		if flags.json() {
			return printJSON(stdout, restored)
		}
		done(stdout, "%s of %s is back at %s", restored.Database, app, restored.To)
		hint(stdout, "Undo it with", restoreLine(app, server, "", restored.Undo))
		return nil
	})
}

// needsCopy stops a command that needs a copy, named by the flag need:
// it says the command to type, and lists the newest copies to name, of
// the database name names, or of every one. from names the server that
// made them, "" for server.
func needsCopy(flags *flagSet, need, app, server, from, name string, databases []databaseBackups) error {
	var copies []storedCopy
	known := name == ""
	for _, database := range databases {
		if name == "" || database.Database == name {
			known = true
			copies = append(copies, database.Copies...)
		}
	}
	line := flags.lineWith(app, server, need)
	switch {
	case !known:
		return fmt.Errorf("%s has no database %s. See them with `%s backups --app %s --server %s`", app, name, build.Name, app, server)
	case len(copies) == 0 && from != "":
		return fmt.Errorf("%s %s needs --%s, and %s made no copy of %s that %s can find. Type: `%s`", build.Name, flags.Name(), need, from, cmp.Or(name, app), server, line)
	case len(copies) == 0:
		return fmt.Errorf("%s %s needs --%s, and %s on %s has no copy yet. Take one: `%s backups add --app %s --server %s`", build.Name, flags.Name(), need, cmp.Or(name, app), server, build.Name, app, server)
	}
	slices.SortStableFunc(copies, func(a, b storedCopy) int { return b.At.Compare(a.At) })
	lines := ""
	for _, copy := range copies[:min(len(copies), 5)] {
		lines += fmt.Sprintf("\n  %s  %s  %s  %s", copy.ID, copy.Where, copy.Database, human.Ago(copy.At, time.Now()))
	}
	where := "on " + server
	if from != "" {
		where = "that " + from + " made"
	}
	return fmt.Errorf("%s %s needs --%s. Type: `%s`. The newest copies of %s %s:%s", build.Name, flags.Name(), need, line, app, where, lines)
}

// restoreCopy puts a database of app back to the copy to in the bucket,
// on server. from names the server that made the copy, "" for this one.
// key, when there is one, goes to the server on stdin, never on a command
// line: the server opens the copy with it and writes it nowhere.
func restoreCopy(ctx context.Context, server, app, database, to, from string, key *age.HybridIdentity, said io.Writer) (daemon.Restored, error) {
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

// restoreFromCloud puts a database of app back to a copy in moin cloud.
// moin cloud gives an address to download it from; the address
// and your key go to the server on stdin, never on a command line. The
// server uses the key for this restore only.
func restoreFromCloud(ctx context.Context, server, app, database string, chosen storedCopy, key *age.HybridIdentity) (daemon.Restored, error) {
	session, err := loadCloudSession()
	if err != nil {
		return daemon.Restored{}, err
	}
	var download struct {
		URL string `json:"url"`
	}
	if _, err := session.call(ctx, http.MethodPost, "/api/cloud/copies/"+url.PathEscape(chosen.ID)+"/download", nil, &download); err != nil {
		return daemon.Restored{}, err
	}
	body, err := json.Marshal(daemon.CloudRestore{App: app, Database: database, Copy: chosen.ID, URL: download.URL, Key: key.String()})
	if err != nil {
		return daemon.Restored{}, err
	}
	var restored daemon.Restored
	err = sshJSON(ctx, server, []string{"cloud-restore"}, bytes.NewReader(body), &restored)
	return restored, err
}

// pickCopy is the database and the copy to go back to. A copy named to
// is looked for in moin cloud first; one it doesn't keep, a time or an
// undo is the server's.
func pickCopy(ctx context.Context, server, app, name, from, to string) (database string, chosen storedCopy) {
	for _, copy := range inCloud(ctx, server, from, app, os.Stderr) {
		if copy.ID == to && (name == "" || copy.Database == name) {
			return copy.Database, copy
		}
	}
	return name, storedCopy{ID: to, Where: inBucket}
}

// hereCloudRestore is `moin here cloud-restore` on the server: the
// restore from a copy in moin cloud, with the address and the key as JSON
// on stdin.
func hereCloudRestore(ctx context.Context, dir string, stdin io.Reader, stdout io.Writer) error {
	var restore daemon.CloudRestore
	if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&restore); err != nil {
		return fmt.Errorf("here cloud-restore reads the restore as JSON on stdin: %w", err)
	}
	value, err := daemon.CloudRestoreHere(ctx, dir, restore, os.Stderr)
	return respond(stdout, value, err)
}
