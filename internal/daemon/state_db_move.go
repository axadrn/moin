package daemon

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// The move from the files the daemon kept before state.db. It can go after
// the next release, with the move to app.json.

// oldStateFiles are the files and the folder state.db replaces.
var oldStateFiles = []string{"alerts.json", "backups.json", "knocks.db", "knocks.db-journal", "restores"}

// moveToStateDB moves what the old files in the daemon's folder dir say
// into state.db, in one step, then deletes them. What state.db has wins,
// so running it twice changes nothing. A file it cannot read is left out,
// with a line in the log, and goes too. Only a restore it cannot read
// stops the move: it may be one that runs, which the daemon has to end
// after a crash.
func moveToStateDB(dir string) error {
	if !hasAny(dir, oldStateFiles) {
		return nil
	}
	err := changeState(dir, func(tx *sql.Tx) error {
		for _, move := range []func(*sql.Tx, string) error{moveRestores, moveAlerts, moveBackups, moveKnocks} {
			if err := move(tx, dir); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, name := range oldStateFiles {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// moveRestores moves restores/<id>.json into the table restores. A file
// another move took meanwhile is skipped.
func moveRestores(tx *sql.Tx, dir string) error {
	entries, err := os.ReadDir(filepath.Join(dir, "restores"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		file := filepath.Join(dir, "restores", entry.Name())
		body, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var mark restoreMark
		if err == nil {
			err = json.Unmarshal(body, &mark)
		}
		if err != nil {
			return fmt.Errorf("%s: %w. It may be a restore that runs: fix the file, then run the command again", file, err)
		}
		if err := insertRestore(tx, mark); err != nil {
			return err
		}
	}
	return nil
}

// moveAlerts moves alerts.json into the tables alerts and watch, when
// state.db has no watch yet.
func moveAlerts(tx *sql.Tx, dir string) error {
	var old watchState
	if !readOldState(dir, "alerts.json", &old) {
		return nil
	}
	var watches int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM watch`).Scan(&watches); err != nil || watches > 0 {
		return err
	}
	return insertWatch(tx, old)
}

// moveBackups moves backups.json into the table backups.
func moveBackups(tx *sql.Tx, dir string) error {
	old := map[string]*state{}
	if !readOldState(dir, "backups.json", &old) {
		return nil
	}
	for database, s := range old {
		if s == nil {
			continue
		}
		if err := insertState(tx, database, s); err != nil {
			return err
		}
	}
	return nil
}

// moveKnocks moves the table knocks of knocks.db into the one of
// state.db.
func moveKnocks(tx *sql.Tx, dir string) error {
	file := filepath.Join(dir, "knocks.db")
	if !exists(file) {
		return nil
	}
	// mode=rw never makes a new knocks.db.
	old, err := sql.Open("sqlite", "file:"+file+"?mode=rw&_pragma=busy_timeout(5000)")
	if err != nil {
		slog.Warn("knocks.db is left out", "error", err)
		return nil
	}
	defer old.Close()
	rows, err := old.Query(`SELECT minute, name, count FROM knocks`)
	if err != nil {
		slog.Warn("knocks.db is left out", "error", err)
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var minute, count int64
		var name string
		if err := rows.Scan(&minute, &name, &count); err != nil {
			slog.Warn("knocks.db is left out", "error", err)
			return nil
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO knocks (minute, name, count) VALUES (?, ?, ?)`, minute, name, count); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		slog.Warn("knocks.db is left out", "error", err)
	}
	return nil
}

// readOldState reads the JSON file name in dir into value, and says
// whether it did. One it cannot read is left out, with a line in the log.
func readOldState(dir, name string, value any) bool {
	body, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err == nil {
		err = json.Unmarshal(body, value)
	}
	if err != nil {
		slog.Warn(name+" is left out", "error", err)
		return false
	}
	return true
}
