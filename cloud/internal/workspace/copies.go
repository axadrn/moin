package workspace

import (
	"database/sql"
	"errors"
	"time"
)

type Copy struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"-"`
	Server      string    `json:"server"`
	App         string    `json:"app"`
	Database    string    `json:"database"`
	MadeAt      time.Time `json:"made_at"`
	Size        int64     `json:"size"`
	State       string    `json:"-"`
}

func (c Copy) Key() string {
	return c.WorkspaceID + "/" + c.ID + ".age"
}

func (s *Store) NewCopy(c Copy) (Copy, error) {
	c.ID, c.State = newToken(), "uploading"
	_, err := s.db.Exec(`INSERT INTO copies (id, workspace_id, server, app, database, made_at, size, state, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.WorkspaceID, c.Server, c.App, c.Database, c.MadeAt.Unix(), c.Size, c.State, time.Now().Unix())
	return c, err
}

func (s *Store) CopyOf(workspaceID, id string) (Copy, error) {
	c, err := scanCopy(s.db.QueryRow(`SELECT `+copyColumns+` FROM copies WHERE workspace_id = ? AND id = ?`, workspaceID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

func (s *Store) CopyDone(id string, size int64) error {
	_, err := s.db.Exec(`UPDATE copies SET state = 'done', size = ? WHERE id = ?`, size, id)
	return err
}

func (s *Store) Copies(workspaceID, server, app string) ([]Copy, error) {
	rows, err := s.db.Query(`SELECT `+copyColumns+` FROM copies WHERE workspace_id = ? AND state = 'done'
		AND (? = '' OR server = ?) AND (? = '' OR app = ?) ORDER BY made_at DESC, id`,
		workspaceID, server, server, app, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	copies := []Copy{}
	for rows.Next() {
		c, err := scanCopy(rows)
		if err != nil {
			return nil, err
		}
		copies = append(copies, c)
	}
	return copies, rows.Err()
}

func (s *Store) Storage(workspaceID string) (int64, error) {
	var used int64
	err := s.db.QueryRow(`SELECT coalesce(sum(size), 0) FROM copies WHERE workspace_id = ?`, workspaceID).Scan(&used)
	return used, err
}

func (s *Store) CopiesSince(workspaceID string, since time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM copies WHERE workspace_id = ? AND created > ?`,
		workspaceID, since.Unix()).Scan(&n)
	return n, err
}

func (s *Store) CopiesMadeBetween(workspaceID, server, app, database string, from, to time.Time) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM copies WHERE workspace_id = ? AND server = ? AND app = ? AND database = ?
		AND made_at > ? AND made_at < ?`,
		workspaceID, server, app, database, from.Unix(), to.Unix()).Scan(&n)
	return n, err
}

func (s *Store) Due(now time.Time, keep, grace time.Duration) ([]Copy, error) {
	rows, err := s.db.Query(`SELECT `+copyColumns+` FROM copies
		LEFT JOIN subscriptions ON subscriptions.workspace_id = copies.workspace_id
		WHERE subscriptions.workspace_id IS NULL
		OR (subscriptions.status = 'ended' AND subscriptions.ended <= ?)
		OR (subscriptions.status = 'trial' AND subscriptions.trial_ends <= ?)
		OR (copies.state = 'uploading' AND copies.created <= ?)
		OR (copies.state = 'done' AND copies.created <= ? AND copies.id != (
			SELECT newest.id FROM copies AS newest
			WHERE newest.workspace_id = copies.workspace_id AND newest.server = copies.server
			AND newest.app = copies.app AND newest.database = copies.database AND newest.state = 'done'
			ORDER BY newest.made_at DESC, newest.id LIMIT 1))
		ORDER BY copies.created`,
		now.Add(-grace).Unix(), now.Add(-grace).Unix(), now.Add(-24*time.Hour).Unix(), now.Add(-keep).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	due := []Copy{}
	for rows.Next() {
		c, err := scanCopy(rows)
		if err != nil {
			return nil, err
		}
		due = append(due, c)
	}
	return due, rows.Err()
}

func (s *Store) DeleteCopy(id string) error {
	_, err := s.db.Exec(`DELETE FROM copies WHERE id = ?`, id)
	return err
}

func (s *Store) StorageMailDue(workspaceID string, now time.Time) (bool, error) {
	result, err := s.db.Exec(`UPDATE workspaces SET storage_mail = ? WHERE id = ? AND storage_mail <= ?`,
		now.Unix(), workspaceID, now.Add(-24*time.Hour).Unix())
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

const copyColumns = `copies.id, copies.workspace_id, copies.server, copies.app, copies.database, copies.made_at, copies.size, copies.state`

func scanCopy(row interface{ Scan(...any) error }) (Copy, error) {
	var c Copy
	var madeAt int64
	err := row.Scan(&c.ID, &c.WorkspaceID, &c.Server, &c.App, &c.Database, &madeAt, &c.Size, &c.State)
	c.MadeAt = time.Unix(madeAt, 0).UTC()
	return c, err
}
