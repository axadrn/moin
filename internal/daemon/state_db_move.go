package daemon

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

var oldStateFiles = []string{"alerts.json", "backups.json", "knocks.db", "knocks.db-journal", "restores"}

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
		var mark restoreMark
		if !readOldState(dir, filepath.Join("restores", entry.Name()), &mark) {
			continue
		}
		if err := insertRestore(tx, mark); err != nil {
			return err
		}
	}
	return nil
}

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

func moveKnocks(tx *sql.Tx, dir string) error {
	file := filepath.Join(dir, "knocks.db")
	if !exists(file) {
		return nil
	}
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
