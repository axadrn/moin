package daemon

import (
	"database/sql"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const stateFile = "state.db"

const stateTables = `
CREATE TABLE IF NOT EXISTS alerts (key TEXT PRIMARY KEY, event TEXT, server TEXT, app TEXT, title TEXT, text TEXT, ok INTEGER);
CREATE TABLE IF NOT EXISTS watch (restarts TEXT, missed INTEGER);
CREATE TABLE IF NOT EXISTS backups (database TEXT PRIMARY KEY, last_copy DATETIME, copy_error TEXT, bucket_down INTEGER, failing_since DATETIME, checked_at DATETIME, check_error TEXT, checked_copy TEXT, cloud_tried DATETIME, cloud_error TEXT, cloud_failing_since DATETIME);
CREATE TABLE IF NOT EXISTS checks (database TEXT, at DATETIME, copy TEXT, error TEXT);
CREATE INDEX IF NOT EXISTS checks_database ON checks (database, at);
CREATE TABLE IF NOT EXISTS knocks (minute INTEGER, name TEXT, count INTEGER, PRIMARY KEY (minute, name));
CREATE TABLE IF NOT EXISTS restores (id TEXT PRIMARY KEY, app TEXT, database TEXT, undo TEXT, from_undo TEXT, state TEXT, error TEXT, finished_at DATETIME);
`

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
