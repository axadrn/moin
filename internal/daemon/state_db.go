package daemon

import (
	"database/sql"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// state.db is what moin remembers on a server, in one SQLite file in the
// daemon's folder: one table for each thing. The daemon and every command
// over SSH open it when they need it, for one short transaction each.
// SQLite lets one write at a time: the others wait, up to busy_timeout.
// WAL lets them read while one writes. A write is on the disk when it
// returns (synchronous FULL), so a restore that is written down is found
// after a crash.

const stateFile = "state.db"

// stateTables are the tables of state.db, made when it opens:
//   - alerts: the alerts that are open now, by their key
//   - watch: one row, what the watch counts between its looks: the
//     restarts of each app in the last looks, as JSON, and the reports in
//     a row no watcher took
//   - backups: the last copy and check of each database
//   - checks: every restore check of each database
//   - knocks: the knocks the firewall counted, per minute or per day
//   - restores: each restore, written down before it starts
const stateTables = `
CREATE TABLE IF NOT EXISTS alerts (key TEXT PRIMARY KEY, event TEXT, server TEXT, app TEXT, title TEXT, text TEXT, ok INTEGER);
CREATE TABLE IF NOT EXISTS watch (restarts TEXT, missed INTEGER);
CREATE TABLE IF NOT EXISTS backups (database TEXT PRIMARY KEY, last_copy DATETIME, copy_error TEXT, bucket_down INTEGER, failing_since DATETIME, checked_at DATETIME, check_error TEXT, checked_copy TEXT, cloud_tried DATETIME, cloud_error TEXT, cloud_failing_since DATETIME);
CREATE TABLE IF NOT EXISTS checks (database TEXT, at DATETIME, copy TEXT, error TEXT);
CREATE INDEX IF NOT EXISTS checks_database ON checks (database, at);
CREATE TABLE IF NOT EXISTS knocks (minute INTEGER, name TEXT, count INTEGER, PRIMARY KEY (minute, name));
CREATE TABLE IF NOT EXISTS restores (id TEXT PRIMARY KEY, app TEXT, database TEXT, undo TEXT, from_undo TEXT, state TEXT, error TEXT, finished_at DATETIME);
`

// openState opens state.db in the daemon's folder dir, and makes its
// tables. A transaction takes the write lock when it begins (immediate),
// so two writers wait for each other instead of failing. Times are
// written in SQLite's own format, and read back as times.
//
// The first open makes the file and turns on WAL, which SQLite does not
// wait for: two processes that open a new state.db at once fail with
// "database is locked". So the opening runs under a file lock, across
// the daemon and every command over SSH.
func openState(dir string) (*sql.DB, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	unlock, err := fileLock(filepath.Join(dir, stateFile+".lock"))
	if err != nil {
		return nil, err
	}
	defer unlock()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, stateFile)+
		"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_txlock=immediate&_time_format=sqlite")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(stateTables); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// changeState runs change in one transaction of state.db: all of it is
// written, or nothing.
func changeState(dir string, change func(tx *sql.Tx) error) error {
	db, err := openState(dir)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := change(tx); err != nil {
		return err
	}
	return tx.Commit()
}
