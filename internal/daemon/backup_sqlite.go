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
	if err := e.isFile(); err != nil {
		return err
	}
	dir, err := e.tempDir("backup", fileSize(e.database.HostPath))
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "backup.db")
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

func (e *sqliteEngine) isFile() error { return plainDatabase(e.database) }

func databaseFolder(database protocol.Database) (*os.Root, string, error) {
	folder := database.HostFolder
	if folder == "" {
		folder = filepath.Dir(database.HostPath)
	}
	name, err := filepath.Rel(folder, database.HostPath)
	if err != nil || !within(folder, database.HostPath) {
		return nil, "", fmt.Errorf("%s is not in %s", database.HostPath, folder)
	}
	root, err := os.OpenRoot(folder)
	return root, name, err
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
	return nil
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
	return fileSize(e.database.HostPath), nil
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

func (e *sqliteEngine) Restore(ctx context.Context, from source, id string) error {
	root, live, err := e.folder()
	if err != nil {
		return err
	}
	defer root.Close()
	aside, built := undoFile(live, id), live+".moin-restore"
	if from.undo != "" {
		built = undoFile(live, from.undo)
		if _, err := root.Lstat(built); err != nil {
			return fmt.Errorf("there is no state before the restore %s: it is older than the app keeps", from.undo)
		}
	} else {
		defer removeDatabase(root, built)
		if err := e.buildChecked(ctx, root, from, built); err != nil {
			return err
		}
	}
	info, err := root.Lstat(live)
	if _, asideErr := root.Lstat(aside); err != nil || !info.Mode().IsRegular() || asideErr == nil {
		return errors.New("the live file is missing, is not a plain file, or an undo has its name; nothing changed")
	}
	if err := errors.Join(root.Chmod(built, info.Mode().Perm()), syncIn(root, built)); err != nil {
		return err
	}
	matchOwnerOf(root, built, info)
	start, err := e.b.apps.stopServices(ctx, e.app)
	if err != nil {
		return err
	}
	if err := checkpoint(ctx, root, live); err != nil {
		return errors.Join(fmt.Errorf("fold the log into the database: %w; nothing changed", err), start())
	}
	if err := errors.Join(root.Link(live, aside), syncIn(root, filepath.Dir(live))); err != nil {
		root.Remove(aside)
		return errors.Join(fmt.Errorf("keep the undo: %w; nothing changed", err), start())
	}
	if err := root.Rename(built, live); err != nil {
		root.Remove(aside)
		return errors.Join(fmt.Errorf("switch: %w; nothing changed", err), start())
	}
	_ = syncIn(root, filepath.Dir(live))
	if err := start(); err != nil {
		return fmt.Errorf("the restored data is in place, but %w", err)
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

func undoFile(live, id string) string { return live + ".moin-before-" + id }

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
		defer removeDatabase(root, live+".moin-restore")
	}
	asideInfo, err := root.Lstat(aside)
	if err != nil {
		return false, nil
	}
	liveInfo, err := root.Lstat(live)
	if err != nil {
		return false, root.Rename(aside, live)
	}
	if os.SameFile(liveInfo, asideInfo) {
		root.Remove(aside)
		return false, nil
	}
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
	files, err := filepath.Glob(filepath.Join(root.Name(), undoFile(live, "*")))
	undos := []protocol.Backup{}
	for index := len(files) - 1; index >= 0; index-- {
		name, _ := filepath.Rel(root.Name(), files[index])
		id := strings.TrimPrefix(name, undoFile(live, ""))
		at, ok := protocol.BackupTime(id)
		if info, statErr := root.Lstat(name); ok && statErr == nil && info.Mode().IsRegular() {
			undos = append(undos, protocol.Backup{ID: id, At: at, Size: info.Size()})
		}
	}
	return undos, err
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
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = root.Lchown(name+suffix, int(owner.Uid), int(owner.Gid))
	}
}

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

func backupFile(name string) bool { return strings.Contains(name, "."+tempName("")) }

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
