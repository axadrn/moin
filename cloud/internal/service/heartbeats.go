package service

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/protocol"
)

const (
	maxHeartbeats         = 100
	minHeartbeatEvery     = 60
	maxHeartbeatEvery     = 31 * 24 * 3600
	DefaultHeartbeatGrace = 300
	maxHeartbeatGrace     = 24 * 3600
)

var (
	ErrInvalidHeartbeat = errors.New("invalid heartbeat")
	ErrHeartbeatExists  = errors.New("a heartbeat with that name already exists")
)

func (s *Store) ListHeartbeats(workspaceID string) ([]model.Heartbeat, error) {
	rows, err := s.db.Query(
		`SELECT id, workspace_id, name, every_seconds, grace_seconds, last_ping, down, down_since, created FROM heartbeats WHERE workspace_id = ? ORDER BY name`,
		workspaceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []model.Heartbeat{}
	for rows.Next() {
		hb, err := scanHeartbeat(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, hb)
	}
	return list, rows.Err()
}

func (s *Store) CreateHeartbeat(workspaceID, name string, everySeconds, graceSeconds int) (model.Heartbeat, string, error) {
	if err := protocol.CheckName(name); err != nil {
		return model.Heartbeat{}, "", fmt.Errorf("%w: %v", ErrInvalidHeartbeat, err)
	}
	if everySeconds < minHeartbeatEvery || everySeconds > maxHeartbeatEvery {
		return model.Heartbeat{}, "", fmt.Errorf("%w: pick a time from 1 minute to 31 days", ErrInvalidHeartbeat)
	}
	if graceSeconds < 0 || graceSeconds > maxHeartbeatGrace {
		return model.Heartbeat{}, "", fmt.Errorf("%w: grace must be from 0 to 24 hours", ErrInvalidHeartbeat)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return model.Heartbeat{}, "", err
	}
	defer tx.Rollback()

	var count int
	if err := tx.QueryRow(`SELECT count(*) FROM heartbeats WHERE workspace_id = ?`, workspaceID).Scan(&count); err != nil {
		return model.Heartbeat{}, "", err
	}
	if count >= maxHeartbeats {
		return model.Heartbeat{}, "", fmt.Errorf("%w: at most %d heartbeats per workspace", ErrInvalidHeartbeat, maxHeartbeats)
	}
	id := newToken()
	token := newToken()
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := tx.Exec(
		`INSERT INTO heartbeats (id, workspace_id, name, token_hash, every_seconds, grace_seconds, last_ping, down, down_since, created) VALUES (?, ?, ?, ?, ?, ?, 0, 0, 0, ?)`,
		id, workspaceID, name, hash(token), everySeconds, graceSeconds, now.Unix(),
	); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return model.Heartbeat{}, "", ErrHeartbeatExists
		}
		return model.Heartbeat{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return model.Heartbeat{}, "", err
	}
	return model.Heartbeat{
		ID:           id,
		WorkspaceID:  workspaceID,
		Name:         name,
		EverySeconds: everySeconds,
		GraceSeconds: graceSeconds,
		Created:      now,
	}, token, nil
}

func (s *Store) DeleteHeartbeat(workspaceID, name string) error {
	result, err := s.db.Exec(`DELETE FROM heartbeats WHERE workspace_id = ? AND name = ?`, workspaceID, name)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) PingHeartbeat(token string, now time.Time) (model.Heartbeat, bool, time.Duration, error) {
	if token == "" {
		return model.Heartbeat{}, false, 0, ErrNotFound
	}
	tx, err := s.db.Begin()
	if err != nil {
		return model.Heartbeat{}, false, 0, err
	}
	defer tx.Rollback()

	hb, err := scanHeartbeat(tx.QueryRow(
		`SELECT id, workspace_id, name, every_seconds, grace_seconds, last_ping, down, down_since, created FROM heartbeats WHERE token_hash = ?`,
		hash(token),
	))
	if errors.Is(err, sql.ErrNoRows) {
		return model.Heartbeat{}, false, 0, ErrNotFound
	}
	if err != nil {
		return model.Heartbeat{}, false, 0, err
	}
	wasDown := hb.Down
	var downFor time.Duration
	if wasDown && !hb.DownSince.IsZero() {
		downFor = max(0, now.Sub(hb.DownSince))
	}
	at := now.UTC().Truncate(time.Second)
	if _, err := tx.Exec(
		`UPDATE heartbeats SET last_ping = ?, down = 0, down_since = 0 WHERE id = ?`,
		at.Unix(), hb.ID,
	); err != nil {
		return model.Heartbeat{}, false, 0, err
	}
	if err := tx.Commit(); err != nil {
		return model.Heartbeat{}, false, 0, err
	}
	hb.LastPing = at
	hb.Down = false
	hb.DownSince = time.Time{}
	return hb, wasDown, downFor, nil
}

func (s *Store) OverdueHeartbeats(now, started time.Time) ([]model.Heartbeat, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	at := now.UTC().Truncate(time.Second)
	startedUnix := toUnix(started.UTC().Truncate(time.Second))
	rows, err := tx.Query(
		`SELECT id, workspace_id, name, every_seconds, grace_seconds, last_ping, down, down_since, created
		FROM heartbeats
		WHERE down = 0 AND (MAX(last_ping, created, ?) + every_seconds + grace_seconds) <= ?
		ORDER BY workspace_id, name`,
		startedUnix, at.Unix(),
	)
	if err != nil {
		return nil, err
	}
	var overdue []model.Heartbeat
	for rows.Next() {
		hb, err := scanHeartbeat(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		overdue = append(overdue, hb)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range overdue {
		baseline := max(toUnix(overdue[i].LastPing), toUnix(overdue[i].Created), startedUnix)
		downSince := baseline + int64(overdue[i].EverySeconds) + int64(overdue[i].GraceSeconds)
		if _, err := tx.Exec(
			`UPDATE heartbeats SET down = 1, down_since = ? WHERE id = ? AND down = 0`,
			downSince, overdue[i].ID,
		); err != nil {
			return nil, err
		}
		overdue[i].Down = true
		overdue[i].DownSince = unix(downSince)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return overdue, nil
}

func scanHeartbeat(row interface{ Scan(...any) error }) (model.Heartbeat, error) {
	var hb model.Heartbeat
	var lastPing, downSince, created int64
	var down int
	if err := row.Scan(
		&hb.ID, &hb.WorkspaceID, &hb.Name, &hb.EverySeconds, &hb.GraceSeconds,
		&lastPing, &down, &downSince, &created,
	); err != nil {
		return model.Heartbeat{}, err
	}
	hb.LastPing = unix(lastPing)
	hb.Down = down != 0
	hb.DownSince = unix(downSince)
	hb.Created = unix(created)
	return hb, nil
}
