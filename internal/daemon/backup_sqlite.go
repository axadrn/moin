package daemon

import (
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	// The SQLite driver, for database/sql.
	_ "modernc.org/sqlite"

	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

// sqliteEngine backs up a SQLite file. A copy is VACUUM INTO, SQLite's
// own clean copy while the app writes, into a temp file next to the
// database, gzipped into the bucket, the temp file deleted at once.
//
// What moin puts next to app.db all starts with app.db.moin-:
// app.db.moin-restore (being built), app.db.moin-before-<id> (the old
// file during a restore's switch). Copies and checks are made in the
// daemon's own folder, which no app can reach, and so are the undos:
// apps/<app>/undos/<database>/<id>.db.gz.
//
// The folder of app.db belongs to the app, which can leave links there.
// So every file the daemon writes, renames or removes next to app.db goes
// through an os.Root of that folder: a link never leads it out, as root.
type sqliteEngine struct {
	b        *backups
	app      string
	database protocol.Database
}

func (e *sqliteEngine) Copy(ctx context.Context, w io.Writer) error {
	if err := e.isFile(); err != nil {
		return err
	}
	dir, err := e.tempDir("copy", fileSize(e.database.HostPath))
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "copy.db")
	db, err := sql.Open("sqlite", "file:"+e.database.HostPath+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `VACUUM INTO '`+strings.ReplaceAll(file, `'`, `''`)+`'`)
	db.Close()
	if err != nil {
		return err
	}
	in, err := os.Open(file)
	if err != nil {
		return err
	}
	defer in.Close()
	zipped := gzip.NewWriter(w)
	_, err = io.Copy(zipped, in)
	return errors.Join(err, zipped.Close())
}

// tempDir is a folder for a copy or a check in the daemon's own folder,
// once the disk has room for need bytes.
func (e *sqliteEngine) tempDir(what string, need int64) (string, error) {
	dir := e.b.apps.tempDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := room(dir, need); err != nil {
		return "", err
	}
	return os.MkdirTemp(dir, tempName(what+"-*"))
}

// folder opens the folder the database was found in, and names the
// database in it.
func (e *sqliteEngine) folder() (*os.Root, string, error) { return databaseFolder(e.database) }

// isFile refuses a database that is no longer a plain file in its folder.
func (e *sqliteEngine) isFile() error { return plainDatabase(e.database) }

// databaseFolder opens the folder a SQLite database was found in as an
// os.Root, and names the database in it.
func databaseFolder(database protocol.Database) (*os.Root, string, error) {
	folder := database.HostFolder
	if folder == "" {
		// Found before moin kept the folder.
		folder = filepath.Dir(database.HostPath)
	}
	name, err := filepath.Rel(folder, database.HostPath)
	if err != nil || !within(folder, database.HostPath) {
		return nil, "", fmt.Errorf("%s is not in %s", database.HostPath, folder)
	}
	root, err := os.OpenRoot(folder)
	return root, name, err
}

// plainDatabase refuses a database that is no longer a plain file in its
// folder, such as a link the app put in its place, before SQLite opens it
// by name as root.
func plainDatabase(database protocol.Database) error {
	root, name, err := databaseFolder(database)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a plain file any more, so moin leaves it alone", database.Path)
	}
	return nil
}

// syncIn writes the file or folder name in root to disk.
func syncIn(root *os.Root, name string) error {
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

// Size is how many bytes the database file takes.
func (e *sqliteEngine) Size(ctx context.Context) (int64, error) {
	return fileSize(e.database.HostPath), nil
}

// spareRoom is what stays free on the disk on top of what a copy, a check
// or a restore needs.
const spareRoom = 512 << 20

// room says when the disk of dir has less free than need plus spareRoom.
func room(dir string, need int64) error {
	var stat syscall.Statfs_t
	if syscall.Statfs(dir, &stat) != nil {
		return nil
	}
	if free := int64(stat.Bavail) * int64(stat.Bsize); free < need+spareRoom {
		return fmt.Errorf("the server's disk has %s free and this needs %s: free some space", human.Size(float64(free)), human.Size(float64(need+spareRoom)))
	}
	return nil
}

func fileSize(name string) int64 {
	info, err := os.Stat(name)
	if err != nil {
		return 0
	}
	return info.Size()
}

// Restore builds app.db.moin-restore from a copy or an undo and checks
// it. With the app stopped and the live file's log folded in, it links
// the live file as app.db.moin-before-<id> and renames the built file
// over it: one atomic step, the old file before it, the new one after,
// never none. Both names are in one folder, so the step stays atomic on
// any disk. Once the app runs again, the old file goes into the undo of
// id, in the app's undos folder, which may be on another disk. When that
// fails, the restore is done all the same: the old file stays next to
// the database, and the backups' round keeps it (keepUndos).
func (e *sqliteEngine) Restore(ctx context.Context, from source, id string) error {
	root, live, err := e.folder()
	if err != nil {
		return err
	}
	defer root.Close()
	if from.undo != "" {
		file, err := os.Open(e.undoFile(from.undo))
		if err != nil {
			return fmt.Errorf("there is no state before the restore %s: it is older than the app keeps", from.undo)
		}
		defer file.Close()
		from.copy, from.size = file, fileSize(file.Name())
	}
	aside, built := asideFile(live, id), live+".moin-restore"
	defer removeDatabase(root, built)
	if err := e.buildChecked(ctx, root, from, built); err != nil {
		return err
	}
	info, err := root.Lstat(live)
	if _, asideErr := root.Lstat(aside); err != nil || !info.Mode().IsRegular() || asideErr == nil || exists(e.undoFile(id)) {
		return errors.New("the live file is missing, is not a plain file, or an undo has its name; nothing changed")
	}
	// The undo is kept in the app's folder: the file with its log folded in.
	need := info.Size()
	if log, err := root.Lstat(live + "-wal"); err == nil {
		need += log.Size()
	}
	if err := room(e.b.apps.appDir(e.app), need); err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	if err := errors.Join(root.Chmod(built, info.Mode().Perm()), syncIn(root, built)); err != nil {
		return err
	}
	matchOwnerOf(root, built, info)
	start, err := e.b.apps.stopServices(ctx, e.app)
	if err != nil {
		return err
	}
	// The app is stopped: nothing changes the folder while SQLite folds the
	// log in by name.
	if err := checkpoint(ctx, root, live); err != nil {
		return errors.Join(fmt.Errorf("fold the log into the database: %w; nothing changed", err), start())
	}
	if err := errors.Join(root.Link(live, aside), syncIn(root, filepath.Dir(live))); err != nil {
		root.Remove(aside)
		return errors.Join(fmt.Errorf("keep the undo: %w; nothing changed", err), start())
	}
	// Opened while the app is stopped, so it is the old file for sure, and
	// its size is what the undo keeps.
	old, err := root.Open(aside)
	var oldInfo os.FileInfo
	if err == nil {
		defer old.Close()
		oldInfo, err = old.Stat()
	}
	if err != nil {
		root.Remove(aside)
		return errors.Join(fmt.Errorf("keep the undo: %w; nothing changed", err), start())
	}
	if err := root.Rename(built, live); err != nil {
		root.Remove(aside)
		return errors.Join(fmt.Errorf("switch: %w; nothing changed", err), start())
	}
	_ = syncIn(root, filepath.Dir(live))
	if from.undo != "" {
		// An undo it went back to is used up, like every engine's: it is
		// live now.
		_ = os.Remove(e.undoFile(from.undo))
	}
	if err := start(); err != nil {
		return fmt.Errorf("the restored data is in place, but %w", err)
	}
	if err := e.keep(root, aside, old, oldInfo.Size(), id); err != nil {
		slog.Warn("backup: the undo stays next to the database for now", "app", e.app, "database", e.database.Path, "error", err)
	}
	return nil
}

// keep gzips old, the file aside in root, into the undo of id, then
// removes aside. It reads size bytes, what old had when moin checked it:
// the app may write to the file meanwhile. The undo has its name only
// once it is whole and on the disk.
func (e *sqliteEngine) keep(root *os.Root, aside string, old io.Reader, size int64, id string) error {
	name := e.undoFile(id)
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(name+".new", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	zipped := gzip.NewWriter(out)
	_, err = io.Copy(zipped, io.LimitReader(old, size))
	err = errors.Join(err, zipped.Close(), out.Sync(), out.Close())
	if err == nil {
		err = os.Rename(name+".new", name)
	}
	if err == nil {
		err = syncFile(filepath.Dir(name))
	}
	if err != nil {
		_ = os.Remove(name + ".new")
		return err
	}
	return removeIn(root, aside)
}

// buildChecked builds the restored database into built in root, without
// following a link out of it, and checks it.
func (e *sqliteEngine) buildChecked(ctx context.Context, root *os.Root, from source, built string) error {
	if err := room(root.Name(), from.size); err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	removeDatabase(root, built)
	out, err := root.OpenFile(built, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	if err := errors.Join(gunzipCopy(from, out), out.Close()); err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	if err := integrityCheck(ctx, filepath.Join(root.Name(), built)); err != nil {
		return fmt.Errorf("what came back failed the integrity check, nothing changed: %w", err)
	}
	return nil
}

// asideFile is the old file's second name next to live during a
// restore's switch, until it is in the undo of id.
func asideFile(live, id string) string { return live + ".moin-before-" + id }

// undoFile is where the state before the restore id is kept: a gzipped
// SQLite file in the app's folder on the server, which no app mounts,
// named like a copy.
func (e *sqliteEngine) undoFile(id string) string {
	return filepath.Join(e.b.apps.appDir(e.app), "undos", databaseName(e.database.Path), id+".db.gz")
}

// gunzipCopy writes the gzipped copy of from to out.
func gunzipCopy(from source, out io.Writer) error {
	unzipped, err := gzip.NewReader(from.copy)
	if err != nil {
		return fmt.Errorf("the copy is not gzipped: %w", err)
	}
	_, err = io.Copy(out, unzipped)
	return err
}

// Recover tells from the old file's second name whether the switch
// happened, and keeps the undo if that was cut off. It also removes what
// was half built.
func (e *sqliteEngine) Recover(ctx context.Context, mark restoreMark) (bool, error) {
	root, live, err := e.folder()
	if err != nil {
		return false, err
	}
	defer root.Close()
	defer removeDatabase(root, live+".moin-restore")
	_ = os.Remove(e.undoFile(mark.Undo) + ".new")
	aside := asideFile(live, mark.Undo)
	asideInfo, err := root.Lstat(aside)
	if err != nil {
		// No second name: the switch never began, or it happened and
		// the undo is kept.
		switched := exists(e.undoFile(mark.Undo))
		if switched && mark.From != "" {
			_ = os.Remove(e.undoFile(mark.From))
		}
		return switched, nil
	}
	liveInfo, err := root.Lstat(live)
	if err != nil {
		// No live file: the old one is the only one, it goes back.
		return false, root.Rename(aside, live)
	}
	if os.SameFile(liveInfo, asideInfo) {
		// A second name of the live file: the switch never happened.
		root.Remove(aside)
		return false, nil
	}
	// Another file: the switch happened. The old file goes into the undo
	// once the app runs again (keepUndos).
	if mark.From != "" {
		_ = os.Remove(e.undoFile(mark.From))
	}
	return true, nil
}

// keepUndos keeps as undos what restores left next to the database: the
// old file of a restore whose keep failed or was cut off, or an undo an
// older moin kept there. It never waits: ok is false when another holds
// the app's lock, like a restore that runs, when a restore of the app is
// written down as running, which recover ends first, or when the
// database's folder cannot be read. err says what is left next to the
// database, and why.
func (e *sqliteEngine) keepUndos() (ok bool, err error) {
	root, live, err := e.folder()
	if err != nil {
		return false, nil
	}
	defer root.Close()
	ids, err := asides(root, live)
	if err != nil || len(ids) == 0 {
		return err == nil, nil
	}
	if e.b.restoring(e.app) {
		return false, nil
	}
	unlock, locked := tryFileLock(e.b.apps.lockFile(e.app))
	if !locked {
		return false, nil
	}
	defer unlock()
	if ids, err = asides(root, live); err != nil || e.b.restoring(e.app) {
		return false, nil
	}
	for _, id := range ids {
		aside := asideFile(live, id)
		if keepErr := e.keepAside(root, aside, id); keepErr != nil {
			err = errors.Join(err, fmt.Errorf("the data before the restore %s is %s until then: %w", id, filepath.Join(root.Name(), aside), keepErr))
		}
	}
	return true, err
}

// asides are the ids of the old files next to live in root,
// app.db.moin-before-<id>, oldest first. One from the future is none:
// moin never wrote it.
func asides(root *os.Root, live string) ([]string, error) {
	entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(filepath.Dir(live)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	ids := []string{}
	for _, entry := range entries {
		id, ok := strings.CutPrefix(entry.Name(), asideFile(filepath.Base(live), ""))
		if at, valid := protocol.CopyTime(id); ok && valid && !at.After(time.Now()) {
			ids = append(ids, id)
		}
	}
	return ids, err
}

// keepAside keeps the plain file aside in root as the undo of id. An
// undo of id that is there already wins, so aside only goes. The app may
// put anything in its folder, so aside is opened without waiting, and
// must be the plain file it was before it was opened.
func (e *sqliteEngine) keepAside(root *os.Root, aside, id string) error {
	if exists(e.undoFile(id)) {
		return removeIn(root, aside)
	}
	before, err := root.Lstat(aside)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() {
		return fmt.Errorf("%s is not a plain file", aside)
	}
	old, err := root.OpenFile(aside, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer old.Close()
	info, err := old.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, info) {
		return fmt.Errorf("%s changed while moin opened it", aside)
	}
	if err := room(e.b.apps.appDir(e.app), info.Size()); err != nil {
		return err
	}
	return e.keep(root, aside, old, info.Size(), id)
}

// removeIn removes name in root; one that is gone already is fine.
func removeIn(root *os.Root, name string) error {
	if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Check unpacks a copy in the daemon's own folder and runs SQLite's
// integrity check, which reads every page.
func (e *sqliteEngine) Check(ctx context.Context, from source) error {
	dir, err := e.tempDir("check", from.size)
	if err != nil {
		return notChecked{err}
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "check.db")
	out, err := os.Create(file)
	if err != nil {
		return notChecked{err}
	}
	if err := errors.Join(gunzipCopy(from, out), out.Close()); err != nil {
		return err
	}
	return integrityCheck(ctx, file)
}

// Undos are the undo files of the database, newest first.
func (e *sqliteEngine) Undos(ctx context.Context) ([]protocol.Copy, error) {
	folder := filepath.Dir(e.undoFile(""))
	entries, _ := os.ReadDir(folder)
	undos := []protocol.Copy{}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".db.gz")
		if at, valid := protocol.CopyTime(id); ok && valid {
			undos = append(undos, protocol.Copy{ID: id, At: at, Size: fileSize(filepath.Join(folder, entry.Name()))})
		}
	}
	slices.SortFunc(undos, func(a, b protocol.Copy) int { return strings.Compare(b.ID, a.ID) })
	return undos, nil
}

func (e *sqliteEngine) Drop(ctx context.Context, id string) error {
	err := os.Remove(e.undoFile(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// matchOwnerOf gives the database name in root and its -wal and -shm files
// the owner in info.
func matchOwnerOf(root *os.Root, name string, info os.FileInfo) {
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = root.Lchown(name+suffix, int(owner.Uid), int(owner.Gid))
	}
}

// checkpoint folds the log of the SQLite file live in root into it and
// removes the log.
func checkpoint(ctx context.Context, root *os.Root, live string) error {
	db, err := sql.Open("sqlite", "file:"+filepath.Join(root.Name(), live)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	var busy, logged, folded int
	err = db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logged, &folded)
	db.Close()
	if err == nil && busy != 0 {
		err = errors.New("the database is still in use")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err == nil {
			if err = root.Remove(live + suffix); errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		}
	}
	return err
}

// backupFile says a name is one moin leaves next to a database.
func backupFile(name string) bool { return strings.Contains(name, "."+tempName("")) }

// removeDatabase removes the SQLite file name in root and its log files.
func removeDatabase(root *os.Root, name string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = root.Remove(name + suffix)
	}
}

func integrityCheck(ctx context.Context, file string) error {
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return errors.New(result)
	}
	return nil
}
