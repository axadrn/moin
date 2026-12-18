package workspace

import (
	"time"
)

const (
	browserSession = 30 * 24 * time.Hour
	cliSession     = 365 * 24 * time.Hour
)

const usedEvery = time.Minute

type Session struct {
	ID       string
	Kind     string
	Created  time.Time
	LastUsed time.Time
	This     bool
}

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

func (s *Store) SessionWorkspace(token string) (Workspace, error) {
	if token == "" {
		return Workspace{}, ErrNotFound
	}
	now := time.Now()
	space, err := s.one(`SELECT `+columns+` FROM `+from+`
		JOIN sessions ON sessions.user_id = users.id
		WHERE sessions.token_hash = ? AND sessions.expires > ?`, hash(token), now.Unix())
	if err != nil {
		return space, err
	}
	_, err = s.db.Exec(`UPDATE sessions SET last_used = ? WHERE token_hash = ? AND last_used <= ?`,
		now.Unix(), hash(token), now.Add(-usedEvery).Unix())
	return space, err
}

func (s *Store) Sessions(userID, current string) ([]Session, error) {
	rows, err := s.db.Query(`SELECT token_hash, kind, created, last_used FROM sessions
		WHERE user_id = ? AND expires > ? ORDER BY last_used DESC, created DESC`, userID, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []Session{}
	for rows.Next() {
		var session Session
		var created, used int64
		if err := rows.Scan(&session.ID, &session.Kind, &created, &used); err != nil {
			return nil, err
		}
		session.Created, session.LastUsed = unix(created), unix(used)
		session.This = session.ID == hash(current)
		sessions = append(sessions, session)
	}
	return sessions, rows.Err()
}

func (s *Store) EndSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hash(token))
	return err
}

func (s *Store) EndSessionOf(userID, id string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND token_hash = ?`, userID, id)
	return err
}

func (s *Store) EndSessions(userID string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}
