package daemon

import (
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	_ "modernc.org/sqlite"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

type sqliteEngine struct {
	b        *backups
	app      string
	database protocol.Database
}

func (e *sqliteEngine) Backup(ctx context.Context, w io.Writer) error {
	if err := plainDatabase(e.database); err != nil {
		return err
	}
	dir, err := e.tempDir("backup", sqliteSize(e.database.HostPath))
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "backup.db")
	db, err := sql.Open("sqlite", sqliteURI(e.database.HostPath, "mode=ro&_pragma=busy_timeout(5000)"))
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

func (e *sqliteEngine) folder() (*os.Root, string, error) { return databaseFolder(e.database) }

func databaseFolder(database protocol.Database) (*os.Root, string, error) {
	folder := database.HostFolder
	name, err := filepath.Rel(folder, database.HostPath)
	if err != nil || !within(folder, database.HostPath) {
		return nil, "", fmt.Errorf("%s is not in %s", database.HostPath, folder)
	}
	root, err := os.OpenRoot(folder)
	return root, name, err
}

var sqliteCompanions = []string{"-wal", "-shm", "-journal"}

func plainCompanions(root *os.Root, name string) error {
	for _, suffix := range sqliteCompanions {
		info, err := root.Lstat(name + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s%s is not a plain file, so %s leaves it alone", name, suffix, build.Name)
		}
	}
	return nil
}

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
		return fmt.Errorf("%s is not a plain file any more, so %s leaves it alone", database.Path, build.Name)
	}
	return plainCompanions(root, name)
}

func syncIn(root *os.Root, name string) error {
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func (e *sqliteEngine) Size(ctx context.Context) (int64, error) {
	return sqliteSize(e.database.HostPath), nil
}

func sqliteSize(path string) int64 {
	return fileSize(path) + fileSize(path+"-wal")
}

const spareRoom = 512 << 20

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

func restoreTempFile(live string) string { return live + "." + tempName("restore") }

func (e *sqliteEngine) Restore(ctx context.Context, from source, id string) error {
	root, live, err := e.folder()
	if err != nil {
		return err
	}
	defer root.Close()
	aside, built := undoFile(live, id), restoreTempFile(live)
	if from.undo != "" {
		built = undoFile(live, from.undo)
		info, err := root.Lstat(built)
		if err != nil {
			return fmt.Errorf("there is no state before the restore %s: it is older than the app keeps", from.undo)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("the undo %s is not a plain file, so %s leaves it alone", from.undo, build.Name)
		}
		if err := plainCompanions(root, built); err != nil {
			return err
		}
	} else {
		defer removeDatabase(root, built)
		if err := e.buildChecked(ctx, root, from, built); err != nil {
			return err
		}
	}
	if err := prepareRestorePermissions(root, live, aside, built); err != nil {
		return err
	}
	return e.swapDatabaseFile(ctx, root, live, aside, built, from.undo != "")
}

func prepareRestorePermissions(root *os.Root, live, aside, built string) error {
	info, err := root.Lstat(live)
	if _, asideErr := root.Lstat(aside); err != nil || !info.Mode().IsRegular() || asideErr == nil {
		return errors.New("the live file is missing, is not a plain file, or an undo has its name; nothing changed")
	}
	if err := errors.Join(root.Chmod(built, info.Mode().Perm()), syncIn(root, built)); err != nil {
		return err
	}
	matchOwnerOf(root, built, info)
	return nil
}

func (e *sqliteEngine) swapDatabaseFile(ctx context.Context, root *os.Root, live, aside, built string, fromUndo bool) error {
	start, err := e.b.apps.stopServices(ctx, e.app)
	if err != nil {
		return err
	}
	corrupt := false
	if err := checkpoint(ctx, root, live); err != nil {
		if !sqliteCorrupt(err) {
			return errors.Join(fmt.Errorf("fold the log into the database: %w; nothing changed", err), start())
		}
		corrupt = true
	}
	if err := keepSQLiteAside(root, live, aside, corrupt); err != nil {
		return errors.Join(fmt.Errorf("keep the undo: %w; nothing changed", err), start())
	}
	if err := root.Rename(built, live); err != nil {
		_ = moveCompanions(root, aside, live)
		root.Remove(aside)
		return errors.Join(fmt.Errorf("switch: %w; nothing changed", err), start())
	}
	if fromUndo {
		if err := moveCompanions(root, built, live); err != nil {
			_ = syncIn(root, filepath.Dir(live))
			return errors.Join(fmt.Errorf("move the log files back: %w", err), start())
		}
	}
	_ = syncIn(root, filepath.Dir(live))
	if err := start(); err != nil {
		return fmt.Errorf("the restored data is in place, but %w", err)
	}
	return nil
}

func keepSQLiteAside(root *os.Root, live, aside string, moveSidecars bool) error {
	if err := root.Link(live, aside); err != nil {
		return err
	}
	if moveSidecars {
		if err := moveCompanions(root, live, aside); err != nil {
			_ = moveCompanions(root, aside, live)
			root.Remove(aside)
			return err
		}
	}
	if err := syncIn(root, filepath.Dir(live)); err != nil {
		_ = moveCompanions(root, aside, live)
		root.Remove(aside)
		return err
	}
	return nil
}

func sqliteCorrupt(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sqlite_notadb") ||
		strings.Contains(msg, "sqlite_corrupt") ||
		strings.Contains(msg, "file is not a database") ||
		strings.Contains(msg, "not a database file") ||
		strings.Contains(msg, "database disk image is malformed")
}

func moveCompanions(root *os.Root, from, to string) error {
	for _, suffix := range sqliteCompanions {
		err := root.Rename(from+suffix, to+suffix)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (e *sqliteEngine) buildChecked(ctx context.Context, root *os.Root, from source, built string) error {
	if err := room(root.Name(), from.size); err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	removeDatabase(root, built)
	out, err := root.OpenFile(built, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	if err := errors.Join(gunzipBackup(from, out), out.Close()); err != nil {
		return fmt.Errorf("%w; nothing changed", err)
	}
	if err := integrityCheck(ctx, filepath.Join(root.Name(), built)); err != nil {
		return fmt.Errorf("what came back failed the integrity check, nothing changed: %w", err)
	}
	return nil
}

func undoFile(live, id string) string { return live + "." + tempName("before-") + id }

func gunzipBackup(from source, out io.Writer) error {
	unzipped, err := gzip.NewReader(from.backup)
	if err != nil {
		return fmt.Errorf("the backup is not gzipped: %w", err)
	}
	_, err = io.Copy(out, unzipped)
	return err
}

func (e *sqliteEngine) Recover(ctx context.Context, mark restoreMark) (bool, error) {
	root, live, err := e.folder()
	if err != nil {
		return false, err
	}
	defer root.Close()
	aside := undoFile(live, mark.Undo)
	if mark.From == "" {
		defer removeDatabase(root, restoreTempFile(live))
	}
	asideInfo, err := root.Lstat(aside)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	liveInfo, liveErr := root.Lstat(live)
	if liveErr != nil && !errors.Is(liveErr, os.ErrNotExist) {
		return false, liveErr
	}
	switched := liveErr == nil && !os.SameFile(liveInfo, asideInfo)
	if switched && mark.From == "" {
		return true, nil
	}
	if err := e.b.apps.stopOnly(ctx, e.app); err != nil {
		return switched, fmt.Errorf("stop the app: %w", err)
	}
	if liveErr != nil {
		if err := moveCompanions(root, aside, live); err != nil {
			return false, err
		}
		if err := root.Rename(aside, live); err != nil {
			return false, err
		}
		_ = syncIn(root, filepath.Dir(live))
		return false, nil
	}
	if !switched {
		if err := moveCompanions(root, aside, live); err != nil {
			return false, err
		}
		root.Remove(aside)
		_ = syncIn(root, filepath.Dir(live))
		return false, nil
	}
	if err := moveCompanions(root, undoFile(live, mark.From), live); err != nil {
		return true, err
	}
	_ = syncIn(root, filepath.Dir(live))
	return true, nil
}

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
	if err := errors.Join(gunzipBackup(from, out), out.Close()); err != nil {
		return err
	}
	return integrityCheck(ctx, file)
}

func (e *sqliteEngine) Undos(ctx context.Context) ([]protocol.Backup, error) {
	root, live, err := e.folder()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file := filepath.Join(root.Name(), live)
	entries, err := os.ReadDir(filepath.Dir(file))
	if err != nil {
		return nil, err
	}
	prefix := filepath.Base(undoFile(live, ""))
	relDir := filepath.Dir(live)
	undos := []protocol.Backup{}
	for index := len(entries) - 1; index >= 0; index-- {
		entryName := entries[index].Name()
		if !strings.HasPrefix(entryName, prefix) {
			continue
		}
		id := strings.TrimPrefix(entryName, prefix)
		at, ok := protocol.BackupTime(id)
		name := filepath.Join(relDir, entryName)
		if info, statErr := root.Lstat(name); ok && statErr == nil && info.Mode().IsRegular() {
			undos = append(undos, protocol.Backup{ID: id, At: at, Size: info.Size()})
		}
	}
	return undos, nil
}

func (e *sqliteEngine) Drop(ctx context.Context, id string) error {
	root, live, err := e.folder()
	if err != nil {
		return err
	}
	defer root.Close()
	removeDatabase(root, undoFile(live, id))
	return nil
}

func matchOwnerOf(root *os.Root, name string, info os.FileInfo) {
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return
	}
	_ = root.Lchown(name, int(owner.Uid), int(owner.Gid))
	for _, suffix := range sqliteCompanions {
		_ = root.Lchown(name+suffix, int(owner.Uid), int(owner.Gid))
	}
}

func probeSQLiteHeader(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", sqliteURI(path, "mode=ro&immutable=1"))
	if err != nil {
		return err
	}
	defer db.Close()
	var version int
	return db.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&version)
}

func checkpoint(ctx context.Context, root *os.Root, live string) error {
	if err := plainCompanions(root, live); err != nil {
		return err
	}
	path := filepath.Join(root.Name(), live)
	if err := probeSQLiteHeader(ctx, path); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", sqliteURI(path, "_pragma=busy_timeout(5000)"))
	if err != nil {
		return err
	}
	var busy, logged, folded int
	err = db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logged, &folded)
	db.Close()
	if err != nil {
		return err
	}
	if busy != 0 {
		return errors.New("the database is still in use")
	}
	for _, suffix := range sqliteCompanions {
		if err := root.Remove(live + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func backupFile(name string) bool { return strings.Contains(name, "."+tempName("")) }

func removeDatabase(root *os.Root, name string) {
	_ = root.Remove(name)
	for _, suffix := range sqliteCompanions {
		_ = root.Remove(name + suffix)
	}
}

func integrityCheck(ctx context.Context, file string) error {
	db, err := sql.Open("sqlite", sqliteURI(file, "mode=ro"))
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
