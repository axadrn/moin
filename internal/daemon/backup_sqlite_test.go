package daemon

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/axadrn/moin/protocol"
)

func TestSQLiteURIIgnoresInjectedPragma(t *testing.T) {
	ctx := context.Background()
	folder := t.TempDir()
	name := "app?_pragma=foreign_keys(1);.db"
	file := filepath.Join(folder, name)

	db, err := sql.Open("sqlite", sqliteURI(file, "mode=rwc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO items (name) VALUES ('safe');`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	if _, err := os.Stat(file); err != nil {
		t.Fatalf("literal filename not created: %v", err)
	}
	if _, err := os.Stat(filepath.Join(folder, "app")); !os.IsNotExist(err) {
		t.Fatalf("truncated file app should not exist, err = %v", err)
	}

	uri := sqliteURI(file, "mode=ro&_pragma=busy_timeout(5000)")
	if !strings.Contains(uri, "%3F") {
		t.Fatalf("sqliteURI did not escape '?': %q", uri)
	}
	opened, err := sql.Open("sqlite", uri)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	var fk int
	if err := opened.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 0 {
		t.Fatalf("PRAGMA foreign_keys = %d, want 0 (injected pragma ran)", fk)
	}

	database := protocol.Database{Path: "/data/" + name, HostPath: file, HostFolder: folder}
	result, err := sqliteRead(ctx, database, `SELECT name FROM items`, 10)
	if err != nil || len(result.Rows) != 1 || *result.Rows[0][0] != "safe" {
		t.Fatalf("sqliteRead = %+v, err = %v", result, err)
	}
	if err := integrityCheck(ctx, file); err != nil {
		t.Fatalf("integrityCheck = %v", err)
	}

	var out bytes.Buffer
	engine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: database}
	if err := engine.Backup(ctx, &out); err != nil {
		t.Fatalf("Backup = %v", err)
	}
	unzipped, err := gzip.NewReader(&out)
	if err != nil {
		t.Fatalf("gzip reader = %v", err)
	}
	body, err := io.ReadAll(unzipped)
	unzipped.Close()
	if err != nil || len(body) == 0 {
		t.Fatalf("backup body len = %d, err = %v", len(body), err)
	}
}

func TestSQLiteCompanionSymlinksRejected(t *testing.T) {
	ctx := context.Background()
	folder := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(folder, "app.db")
	db, err := sql.Open("sqlite", sqliteURI(live, "mode=rwc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY)`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	database := protocol.Database{Path: "/data/app.db", HostPath: live, HostFolder: folder}
	engine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: database}

	for _, suffix := range sqliteCompanions {
		t.Run(suffix, func(t *testing.T) {
			link := live + suffix
			if err := os.Symlink(secret, link); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(link)

			if err := plainDatabase(database); err == nil || !strings.Contains(err.Error(), "not a plain file") {
				t.Fatalf("plainDatabase(%s) = %v, want error", suffix, err)
			}
			if err := engine.Backup(ctx, io.Discard); err == nil {
				t.Fatalf("Backup accepted symlinked %s", suffix)
			}
			root, err := os.OpenRoot(folder)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if err := checkpoint(ctx, root, "app.db"); err == nil || !strings.Contains(err.Error(), "not a plain file") {
				t.Fatalf("checkpoint(%s) = %v, want error", suffix, err)
			}
			if got, _ := os.ReadFile(secret); string(got) != "untouched" {
				t.Fatalf("secret modified: %q", got)
			}
		})
	}

	if err := plainDatabase(database); err != nil {
		t.Fatalf("plainDatabase without symlinks = %v", err)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := checkpoint(ctx, root, "app.db"); err != nil {
		t.Fatalf("checkpoint without symlinks = %v", err)
	}
}

func TestSQLiteRestoreOverCorruptPage1(t *testing.T) {
	ctx := context.Background()
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))
	fakeCommand(t, "docker", "exit 0")

	folder := t.TempDir()
	live := filepath.Join(folder, "app.db")
	db, err := sql.Open("sqlite", sqliteURI(live, "mode=rwc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes (body) VALUES ('saved');`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()

	database := protocol.Database{Path: "/data/app.db", HostPath: live, HostFolder: folder}
	engine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: database}

	var archive bytes.Buffer
	if err := engine.Backup(ctx, &archive); err != nil {
		t.Fatalf("Backup = %v", err)
	}

	corruptBytes := bytes.Repeat([]byte("corrupt-page-1!!"), 256)
	if err := os.WriteFile(live, corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	sidecars := map[string]string{
		"-wal":     "stale-wal",
		"-shm":     "stale-shm",
		"-journal": "stale-journal",
	}
	for suffix, content := range sidecars {
		if err := os.WriteFile(live+suffix, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	undoID := protocol.NewBackupID(time.Now().UTC())
	if err := engine.Restore(ctx, source{backup: bytes.NewReader(archive.Bytes()), size: int64(archive.Len())}, undoID); err != nil {
		t.Fatalf("Restore over corrupt page 1 = %v", err)
	}

	if err := integrityCheck(ctx, live); err != nil {
		t.Fatalf("integrityCheck after restore = %v", err)
	}
	restoredDB, err := sql.Open("sqlite", sqliteURI(live, "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	var gotBody string
	err = restoredDB.QueryRowContext(ctx, `SELECT body FROM notes`).Scan(&gotBody)
	restoredDB.Close()
	if err != nil || gotBody != "saved" {
		t.Fatalf("restored row = %q, err = %v; want saved", gotBody, err)
	}

	aside := undoFile(live, undoID)
	if gotAside, err := os.ReadFile(aside); err != nil || !bytes.Equal(gotAside, corruptBytes) {
		t.Fatalf("aside len = %d, err = %v; want corrupt bytes preserved", len(gotAside), err)
	}
	for suffix, want := range sidecars {
		if _, err := os.Lstat(live + suffix); !os.IsNotExist(err) {
			t.Fatalf("live%s still exists after restore: %v", suffix, err)
		}
		if got, err := os.ReadFile(aside + suffix); err != nil || string(got) != want {
			t.Fatalf("aside%s = %q, err = %v; want %q", suffix, got, err, want)
		}
	}

	undoBackID := protocol.NewBackupID(time.Now().UTC().Add(time.Second))
	if err := engine.Restore(ctx, source{undo: undoID}, undoBackID); err != nil {
		t.Fatalf("Restore from corrupt undo = %v", err)
	}
	if gotLive, err := os.ReadFile(live); err != nil || !bytes.Equal(gotLive, corruptBytes) {
		t.Fatalf("live after undo len = %d, err = %v; want corrupt bytes restored", len(gotLive), err)
	}
	if _, err := os.Lstat(aside); !os.IsNotExist(err) {
		t.Fatalf("previous undo %s still exists: %v", aside, err)
	}
	for suffix, want := range sidecars {
		if got, err := os.ReadFile(live + suffix); err != nil || string(got) != want {
			t.Fatalf("live%s after undo = %q, err = %v; want %q", suffix, got, err, want)
		}
		if _, err := os.Lstat(aside + suffix); !os.IsNotExist(err) {
			t.Fatalf("orphan aside%s still exists after undo: %v", suffix, err)
		}
	}
	if err := integrityCheck(ctx, undoFile(live, undoBackID)); err != nil {
		t.Fatalf("new undo after undo-restore failed integrityCheck: %v", err)
	}

	recoverFolder := t.TempDir()
	recoverLive := filepath.Join(recoverFolder, "app.db")
	if err := os.WriteFile(recoverLive, corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	undo2 := protocol.NewBackupID(time.Now().UTC().Add(2 * time.Second))
	aside2 := undoFile(recoverLive, undo2)
	if err := os.Link(recoverLive, aside2); err != nil {
		t.Fatal(err)
	}
	for suffix, content := range sidecars {
		if err := os.WriteFile(aside2+suffix, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recoverDB := protocol.Database{Path: "/data/app.db", HostPath: recoverLive, HostFolder: recoverFolder}
	recoverEngine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: recoverDB}
	switched, err := recoverEngine.Recover(ctx, restoreMark{Undo: undo2})
	if err != nil || switched {
		t.Fatalf("Recover(SameFile) = (%v, %v), want (false, nil)", switched, err)
	}
	if _, err := os.Lstat(aside2); !os.IsNotExist(err) {
		t.Fatalf("aside2 still exists after Recover: %v", err)
	}
	for suffix, want := range sidecars {
		if got, err := os.ReadFile(recoverLive + suffix); err != nil || string(got) != want {
			t.Fatalf("recoverLive%s = %q, err = %v; want %q", suffix, got, err, want)
		}
		if _, err := os.Lstat(aside2 + suffix); !os.IsNotExist(err) {
			t.Fatalf("aside2%s still exists after Recover: %v", suffix, err)
		}
	}

	splitFolder := t.TempDir()
	splitLive := filepath.Join(splitFolder, "app.db")
	if err := os.WriteFile(splitLive, corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	undo3 := protocol.NewBackupID(time.Now().UTC().Add(3 * time.Second))
	fromUndo3 := protocol.NewBackupID(time.Now().UTC().Add(4 * time.Second))
	if err := os.WriteFile(undoFile(splitLive, undo3), []byte("healthy-aside"), 0o600); err != nil {
		t.Fatal(err)
	}
	for suffix, content := range sidecars {
		if err := os.WriteFile(undoFile(splitLive, fromUndo3)+suffix, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	splitDB := protocol.Database{Path: "/data/app.db", HostPath: splitLive, HostFolder: splitFolder}
	splitEngine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: splitDB}
	switched, err = splitEngine.Recover(ctx, restoreMark{Undo: undo3, From: fromUndo3})
	if err != nil || !switched {
		t.Fatalf("Recover(switched fromUndo) = (%v, %v), want (true, nil)", switched, err)
	}
	for suffix, want := range sidecars {
		if got, err := os.ReadFile(splitLive + suffix); err != nil || string(got) != want {
			t.Fatalf("splitLive%s = %q, err = %v; want %q", suffix, got, err, want)
		}
		if _, err := os.Lstat(undoFile(splitLive, fromUndo3) + suffix); !os.IsNotExist(err) {
			t.Fatalf("orphan fromUndo3%s still exists after Recover: %v", suffix, err)
		}
	}
}

func TestSQLiteUndosWithGlobSpecialCharacters(t *testing.T) {
	ctx := context.Background()
	folder := filepath.Join(t.TempDir(), "data[1]")
	sub := filepath.Join(folder, "sub[a]*?")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(sub, "app[1]?*.db")
	if err := os.WriteFile(live, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	undoID := protocol.NewBackupID(time.Now().UTC())
	if err := os.WriteFile(undoFile(live, undoID), []byte("undo-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	database := protocol.Database{Path: "/data/app.db", HostPath: live, HostFolder: folder}
	engine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: database}

	undos, err := engine.Undos(ctx)
	if err != nil {
		t.Fatalf("Undos = %v", err)
	}
	if len(undos) != 1 || undos[0].ID != undoID {
		t.Fatalf("Undos = %+v, want [%s]", undos, undoID)
	}
}

func TestSQLiteRecoverStopsServicesBeforeMovingCompanions(t *testing.T) {
	ctx := context.Background()
	t.Setenv("MOIN_CONFIG", filepath.Join(t.TempDir(), "config.yml"))

	folder := t.TempDir()
	live := filepath.Join(folder, "app.db")
	if err := os.WriteFile(live, []byte("db-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	undoID := protocol.NewBackupID(time.Now().UTC())
	aside := undoFile(live, undoID)
	if err := os.Link(live, aside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aside+"-wal", []byte("aside-wal"), 0o600); err != nil {
		t.Fatal(err)
	}

	logFile := filepath.Join(t.TempDir(), "order.log")
	fakeCommand(t, "docker", `for arg in "$@"; do
  if [ "$arg" = "stop" ]; then
    if [ -f "`+aside+`-wal" ] && [ ! -e "`+live+`-wal" ]; then
      echo "stop-before-move" >> "`+logFile+`"
    else
      echo "moved-before-stop" >> "`+logFile+`"
    fi
  fi
done
exit 0`)

	database := protocol.Database{Path: "/data/app.db", HostPath: live, HostFolder: folder}
	engine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: database}
	switched, err := engine.Recover(ctx, restoreMark{Undo: undoID})
	if err != nil || switched {
		t.Fatalf("Recover(SameFile) = (%v, %v), want (false, nil)", switched, err)
	}
	logged, err := os.ReadFile(logFile)
	if err != nil || strings.TrimSpace(string(logged)) != "stop-before-move" {
		t.Fatalf("stop order log = %q, err = %v; want stop-before-move", logged, err)
	}
	if got, err := os.ReadFile(live + "-wal"); err != nil || string(got) != "aside-wal" {
		t.Fatalf("live-wal = %q, err = %v; want aside-wal", got, err)
	}

	splitFolder := t.TempDir()
	splitLive := filepath.Join(splitFolder, "app.db")
	if err := os.WriteFile(splitLive, []byte("new-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	undo2 := protocol.NewBackupID(time.Now().UTC().Add(time.Second))
	fromUndo := protocol.NewBackupID(time.Now().UTC().Add(2 * time.Second))
	if err := os.WriteFile(undoFile(splitLive, undo2), []byte("old-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	fromWal := undoFile(splitLive, fromUndo) + "-wal"
	if err := os.WriteFile(fromWal, []byte("from-wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	splitLog := filepath.Join(t.TempDir(), "split-order.log")
	fakeCommand(t, "docker", `for arg in "$@"; do
  if [ "$arg" = "stop" ]; then
    if [ -f "`+fromWal+`" ] && [ ! -e "`+splitLive+`-wal" ]; then
      echo "stop-before-move" >> "`+splitLog+`"
    else
      echo "moved-before-stop" >> "`+splitLog+`"
    fi
  fi
done
exit 0`)

	splitEngine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: protocol.Database{Path: "/data/app.db", HostPath: splitLive, HostFolder: splitFolder}}
	switched, err = splitEngine.Recover(ctx, restoreMark{Undo: undo2, From: fromUndo})
	if err != nil || !switched {
		t.Fatalf("Recover(switched From) = (%v, %v), want (true, nil)", switched, err)
	}
	splitLogged, err := os.ReadFile(splitLog)
	if err != nil || strings.TrimSpace(string(splitLogged)) != "stop-before-move" {
		t.Fatalf("split stop order log = %q, err = %v; want stop-before-move", splitLogged, err)
	}
	if got, err := os.ReadFile(splitLive + "-wal"); err != nil || string(got) != "from-wal" {
		t.Fatalf("splitLive-wal = %q, err = %v; want from-wal", got, err)
	}

	failFolder := t.TempDir()
	failLive := filepath.Join(failFolder, "app.db")
	if err := os.WriteFile(failLive, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	undo3 := protocol.NewBackupID(time.Now().UTC().Add(3 * time.Second))
	failAside := undoFile(failLive, undo3)
	if err := os.Link(failLive, failAside); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(failAside+"-wal", []byte("stay-put"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeCommand(t, "docker", "exit 1")

	failEngine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: protocol.Database{Path: "/data/app.db", HostPath: failLive, HostFolder: failFolder}}
	if _, err := failEngine.Recover(ctx, restoreMark{Undo: undo3}); err == nil {
		t.Fatal("Recover succeeded when stopServices failed")
	}
	if _, err := os.Lstat(failLive + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("live-wal created despite failed stopServices: %v", err)
	}
	if got, err := os.ReadFile(failAside + "-wal"); err != nil || string(got) != "stay-put" {
		t.Fatalf("aside-wal = %q, err = %v; want stay-put", got, err)
	}
}

func TestSQLiteSizeIncludesWAL(t *testing.T) {
	ctx := context.Background()
	folder := t.TempDir()
	live := filepath.Join(folder, "app.db")
	mainBytes := bytes.Repeat([]byte("a"), 4096)
	walBytes := bytes.Repeat([]byte("w"), 12345)
	if err := os.WriteFile(live, mainBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	database := protocol.Database{Path: "/data/app.db", HostPath: live, HostFolder: folder}
	engine := &sqliteEngine{b: newBackups(newApps(t.TempDir())), app: "shop", database: database}

	size, err := engine.Size(ctx)
	if err != nil {
		t.Fatalf("Size without wal = %v", err)
	}
	if size != int64(len(mainBytes)) {
		t.Fatalf("Size without wal = %d, want %d", size, len(mainBytes))
	}

	if err := os.WriteFile(live+"-wal", walBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	size, err = engine.Size(ctx)
	if err != nil {
		t.Fatalf("Size with wal = %v", err)
	}
	want := int64(len(mainBytes) + len(walBytes))
	if size != want {
		t.Fatalf("Size with wal = %d, want %d", size, want)
	}
}
