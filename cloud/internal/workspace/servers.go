package workspace

import (
	"database/sql"
	"errors"
	"time"
)

// ConnectServer gives a server of a workspace a new token to report with,
// and returns it. A server connected before gets a new one; the old one
// stops working.
func (s *Store) ConnectServer(workspaceID, name string) (string, error) {
	token := newToken()
	_, err := s.db.Exec(`INSERT INTO servers (id, workspace_id, name, token_hash, created) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (workspace_id, name) DO UPDATE SET token_hash = excluded.token_hash`,
		newToken(), workspaceID, name, hash(token), time.Now().Unix())
	return token, err
}

// DisconnectServer forgets a server of a workspace; its token stops working.
func (s *Store) DisconnectServer(workspaceID, name string) error {
	result, err := s.db.Exec(`DELETE FROM servers WHERE workspace_id = ? AND name = ?`, workspaceID, name)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

// ServerNames are the names of the servers of a workspace, by name.
func (s *Store) ServerNames(workspaceID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT name FROM servers WHERE workspace_id = ? ORDER BY name`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// ServerByToken is the workspace and the name of the server a token
// belongs to.
func (s *Store) ServerByToken(token string) (workspaceID, name string, err error) {
	err = s.db.QueryRow(`SELECT workspace_id, name FROM servers WHERE token_hash = ?`, hash(token)).Scan(&workspaceID, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return workspaceID, name, err
}

// ErrNameTaken is a new name another server of the workspace has.
var ErrNameTaken = errors.New("another server of this workspace has that name")

// RenameServer gives the server of token its new name, and its copies
// with it, after `moin servers rename`. It returns the name it had. A
// name another server of the workspace has is ErrNameTaken.
func (s *Store) RenameServer(token, name string) (old string, err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var workspaceID string
	err = tx.QueryRow(`SELECT workspace_id, name FROM servers WHERE token_hash = ?`, hash(token)).Scan(&workspaceID, &old)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil || old == name {
		return old, err
	}
	var taken int
	if err := tx.QueryRow(`SELECT count(*) FROM servers WHERE workspace_id = ? AND name = ?`, workspaceID, name).Scan(&taken); err != nil {
		return old, err
	}
	if taken > 0 {
		return old, ErrNameTaken
	}
	if _, err := tx.Exec(`UPDATE servers SET name = ? WHERE token_hash = ?`, name, hash(token)); err != nil {
		return old, err
	}
	if _, err := tx.Exec(`UPDATE copies SET server = ? WHERE workspace_id = ? AND server = ?`, name, workspaceID, old); err != nil {
		return old, err
	}
	return old, tx.Commit()
}

// WatchedWorkspaces are the workspaces that have a server.
func (s *Store) WatchedWorkspaces() ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT workspace_id FROM servers ORDER BY workspace_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
