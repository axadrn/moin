package service

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrTooManyServers = errors.New("too many servers")

func (s *Store) ConnectServer(workspaceID, name string) (string, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var exists int
	err = tx.QueryRow(`SELECT 1 FROM servers WHERE workspace_id = ? AND name = ?`, workspaceID, name).Scan(&exists)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if errors.Is(err, sql.ErrNoRows) {
		var count int
		if err := tx.QueryRow(`SELECT count(*) FROM servers WHERE workspace_id = ?`, workspaceID).Scan(&count); err != nil {
			return "", err
		}
		if count >= maxWorkspaceServers {
			return "", fmt.Errorf("%w: at most %d servers per workspace", ErrTooManyServers, maxWorkspaceServers)
		}
	}
	token := newToken()
	if _, err := tx.Exec(`INSERT INTO servers (id, workspace_id, name, token_hash, created) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (workspace_id, name) DO UPDATE SET token_hash = excluded.token_hash`,
		newToken(), workspaceID, name, hash(token), time.Now().Unix()); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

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

func (s *Store) ServerByToken(token string) (workspaceID, name string, err error) {
	err = s.db.QueryRow(`SELECT workspace_id, name FROM servers WHERE token_hash = ?`, hash(token)).Scan(&workspaceID, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return workspaceID, name, err
}

func (s *Store) CloudWorkspaces() ([]string, error) {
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
