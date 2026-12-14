package watcher

import (
	"database/sql"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/axadrn/moin/internal/report"
	_ "modernc.org/sqlite"
)

// The watcher keeps its memory in three SQLite tables, the same in your
// own watcher's watcher.db (workspace_id '') and in moin cloud's cloud.db
// (workspace_id is the workspace). Times are Unix seconds, 0 is none.
// Alert channels and unsent alerts stay in memory only, never on disk.

const tables = `
-- reports: the last report of each server, and when it came. The report is
-- kept as it came, as JSON, without its alert channels.
CREATE TABLE IF NOT EXISTS reports (
    workspace_id TEXT NOT NULL,
    server TEXT NOT NULL,
    report TEXT NOT NULL,
    received INTEGER NOT NULL,
    -- 1 from the silence alert until the server reports again.
    silent INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (workspace_id, server)
);
-- domains: each domain the watcher visits from outside, up or down.
CREATE TABLE IF NOT EXISTS domains (
    workspace_id TEXT NOT NULL,
    domain TEXT NOT NULL,
    server TEXT NOT NULL,
    app TEXT NOT NULL,
    -- 1 once three visits in a row failed.
    down INTEGER NOT NULL,
    -- Visits in a row that say the opposite of down, since turning.
    against INTEGER NOT NULL,
    turning INTEGER NOT NULL,
    -- When down last changed.
    since INTEGER NOT NULL,
    -- Why the last failed visit failed.
    reason TEXT NOT NULL,
    -- 1 from the down alert to the up alert.
    alerted INTEGER NOT NULL,
    -- When the last visit ran; 0 before the first.
    visited INTEGER NOT NULL,
    PRIMARY KEY (workspace_id, domain)
);
-- outages: a server that stopped reporting (domain '') or a domain that was
-- down. ended is 0 while it lasts.
CREATE TABLE IF NOT EXISTS outages (
    id INTEGER PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    server TEXT NOT NULL,
    app TEXT NOT NULL,
    domain TEXT NOT NULL,
    started INTEGER NOT NULL,
    ended INTEGER NOT NULL,
    reason TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS outages_workspace ON outages(workspace_id, id);
`

// MakeTables creates the three watcher tables if they do not exist yet.
func MakeTables(db *sql.DB) error {
	_, err := db.Exec(tables)
	return err
}

// loadState reads what workspace saved before in db. Loaded reports have
// no alert channels: until a server reports again, its alerts go to the
// watcher's own destinations only.
func loadState(db *sql.DB, workspace string) (*state, error) {
	s := newState()
	rows, err := db.Query(`SELECT server, report, received, silent FROM reports WHERE workspace_id = ?`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, raw string
		var received int64
		var silent int
		if err := rows.Scan(&name, &raw, &received, &silent); err != nil {
			return nil, err
		}
		var r report.Report
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return nil, err
		}
		s.Servers[name] = &server{Report: r, Received: fromUnix(received), Silent: silent != 0}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	drows, err := db.Query(`SELECT domain, server, app, down, against, turning, since, reason, alerted, visited FROM domains WHERE workspace_id = ?`, workspace)
	if err != nil {
		return nil, err
	}
	defer drows.Close()
	for drows.Next() {
		var name string
		var d domain
		var down, alerted int
		var turning, since, visited int64
		if err := drows.Scan(&name, &d.Server, &d.App, &down, &d.Against, &turning, &since, &d.Reason, &alerted, &visited); err != nil {
			return nil, err
		}
		d.Down = down != 0
		d.Turning = fromUnix(turning)
		d.Since = fromUnix(since)
		d.Alerted = alerted != 0
		d.Visited = fromUnix(visited)
		s.Domains[name] = &d
	}
	if err := drows.Err(); err != nil {
		return nil, err
	}

	orows, err := db.Query(`SELECT server, app, domain, started, ended, reason FROM outages WHERE workspace_id = ? ORDER BY id`, workspace)
	if err != nil {
		return nil, err
	}
	defer orows.Close()
	for orows.Next() {
		var o outage
		var started, ended int64
		if err := orows.Scan(&o.Server, &o.App, &o.Domain, &started, &ended, &o.Reason); err != nil {
			return nil, err
		}
		o.Started = fromUnix(started)
		o.Ended = fromUnix(ended)
		s.Outages = append(s.Outages, o)
	}
	if err := orows.Err(); err != nil {
		return nil, err
	}
	return s, nil
}

// saveState replaces the rows of workspace in the three tables, in one
// transaction. Each report is saved without its alert channels; memory
// keeps them.
func saveState(db *sql.DB, workspace string, s *state) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, query := range []string{
		`DELETE FROM reports WHERE workspace_id = ?`,
		`DELETE FROM domains WHERE workspace_id = ?`,
		`DELETE FROM outages WHERE workspace_id = ?`,
	} {
		if _, err := tx.Exec(query, workspace); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Servers)) {
		srv := s.Servers[name]
		// Copy the report and drop its alert channels so no secret is
		// written. Until the server reports again after a restart, alerts
		// go to the watcher's own destinations only.
		r := srv.Report
		r.Alerts = nil
		raw, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO reports (workspace_id, server, report, received, silent) VALUES (?, ?, ?, ?, ?)`,
			workspace, name, string(raw), toUnix(srv.Received), toInt(srv.Silent)); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Domains)) {
		d := s.Domains[name]
		if _, err := tx.Exec(`INSERT INTO domains (workspace_id, domain, server, app, down, against, turning, since, reason, alerted, visited) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			workspace, name, d.Server, d.App, toInt(d.Down), d.Against, toUnix(d.Turning), toUnix(d.Since), d.Reason, toInt(d.Alerted), toUnix(d.Visited)); err != nil {
			return err
		}
	}
	for _, o := range s.Outages {
		if _, err := tx.Exec(`INSERT INTO outages (workspace_id, server, app, domain, started, ended, reason) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			workspace, o.Server, o.App, o.Domain, toUnix(o.Started), toUnix(o.Ended), o.Reason); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// toUnix turns t into Unix seconds; the zero time is 0.
func toUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// fromUnix turns Unix seconds into a time; 0 is the zero time.
func fromUnix(s int64) time.Time {
	if s == 0 {
		return time.Time{}
	}
	return time.Unix(s, 0).UTC()
}

// toInt turns b into 1 or 0 for SQLite.
func toInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
