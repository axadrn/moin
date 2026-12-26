package service

import (
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
)

const (
	browserSession = 30 * 24 * time.Hour
	cliSession     = 365 * 24 * time.Hour
)

const usedEvery = time.Minute

func (s *Store) StartSession(userID, kind string) (string, error) {
	lasts := browserSession
	if kind == "cli" {
		lasts = cliSession
	}
	token := newToken()
	now := time.Now()
	_, err := s.db.Exec(`INSERT INTO sessions (token_hash, user_id, kind, expires, created, last_used) VALUES (?, ?, ?, ?, ?, ?)`,
		hash(token), userID, kind, now.Add(lasts).Unix(), now.Unix(), now.Unix())
	return token, err
}

func (s *Store) SessionWorkspace(token, kind string) (model.Workspace, error) {
	if token == "" {
		return model.Workspace{}, ErrNotFound
	}
	now := time.Now()
	space, err := s.one(`SELECT `+columns+` FROM `+from+`
		JOIN sessions ON sessions.user_id = users.id
		WHERE sessions.token_hash = ? AND sessions.kind = ? AND sessions.expires > ?`, hash(token), kind, now.Unix())
	if err != nil {
		return space, err
	}
	_, err = s.db.Exec(`UPDATE sessions SET last_used = ? WHERE token_hash = ? AND last_used <= ?`,
		now.Unix(), hash(token), now.Add(-usedEvery).Unix())
	return space, err
}

func (s *Store) EndSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hash(token))
	return err
}
