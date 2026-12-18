package service

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/axadrn/moin/cloud/internal/model"
)

var ErrNotFound = errors.New("not found")

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) DB() *sql.DB {
	return s.db
}

func CleanMail(text string) (string, error) {
	address := strings.ToLower(strings.TrimSpace(text))
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address || len(address) > 254 {
		return "", fmt.Errorf("%q is not an email address", text)
	}
	return address, nil
}

func (s *Store) SignIn(mail string) (model.Workspace, error) {
	mail, err := CleanMail(mail)
	if err != nil {
		return model.Workspace{}, err
	}
	now := time.Now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		return model.Workspace{}, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO users (id, mail, created) VALUES (?, ?, ?) ON CONFLICT (mail) DO NOTHING`,
		newToken(), mail, now); err != nil {
		return model.Workspace{}, err
	}
	var userID string
	if err := tx.QueryRow(`SELECT id FROM users WHERE mail = ?`, mail).Scan(&userID); err != nil {
		return model.Workspace{}, err
	}
	if _, err := tx.Exec(`INSERT INTO workspaces (id, owner_id, created) VALUES (?, ?, ?) ON CONFLICT (owner_id) DO NOTHING`,
		newToken(), userID, now); err != nil {
		return model.Workspace{}, err
	}
	var workspaceID string
	if err := tx.QueryRow(`SELECT id FROM workspaces WHERE owner_id = ?`, userID).Scan(&workspaceID); err != nil {
		return model.Workspace{}, err
	}
	if _, err := tx.Exec(`INSERT INTO subscriptions (workspace_id) VALUES (?) ON CONFLICT DO NOTHING`, workspaceID); err != nil {
		return model.Workspace{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.Workspace{}, err
	}
	return s.Workspace(workspaceID)
}

func (s *Store) Workspace(id string) (model.Workspace, error) {
	return s.one(`SELECT `+columns+` FROM `+from+` WHERE workspaces.id = ?`, id)
}

const (
	columns = `workspaces.id, workspaces.owner_id, users.mail, subscriptions.status, subscriptions.trial_days,
		coalesce(subscriptions.trial_ends, 0), coalesce(subscriptions.paid_until, 0), coalesce(subscriptions.coupon, ''),
		coalesce(subscriptions.stripe_customer, ''), coalesce(subscriptions.stripe_subscription, '')`
	from = `workspaces
		JOIN users ON users.id = workspaces.owner_id
		JOIN subscriptions ON subscriptions.workspace_id = workspaces.id`
)

func (s *Store) one(query string, args ...any) (model.Workspace, error) {
	w, err := scanWorkspace(s.db.QueryRow(query, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return w, ErrNotFound
	}
	return w, err
}

func scanWorkspace(row interface{ Scan(...any) error }, more ...any) (model.Workspace, error) {
	var w model.Workspace
	var trialEnds, paidUntil int64
	err := row.Scan(append([]any{&w.ID, &w.OwnerID, &w.Mail, &w.Status, &w.TrialDays, &trialEnds, &paidUntil, &w.Coupon, &w.StripeCustomer, &w.StripeSubscription}, more...)...)
	w.TrialEnds, w.PaidUntil = unix(trialEnds), unix(paidUntil)
	return w, err
}

func (s *Store) StartTrial(id string, start time.Time) error {
	_, err := s.db.Exec(`UPDATE subscriptions SET trial_ends = ? + trial_days * 86400 WHERE workspace_id = ? AND status = 'trial' AND trial_ends IS NULL`, start.Unix(), id)
	return err
}

func (s *Store) DeleteWorkspace(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ownerID string
	if err := tx.QueryRow(`DELETE FROM workspaces WHERE id = ? RETURNING owner_id`, id).Scan(&ownerID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	for _, table := range []string{"reports", "domains", "outages"} {
		if _, err := tx.Exec(`DELETE FROM `+table+` WHERE workspace_id = ?`, id); err != nil {
			return err
		}
	}
	var mail string
	if err := tx.QueryRow(`DELETE FROM users WHERE id = ? RETURNING mail`, ownerID).Scan(&mail); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM logins WHERE mail = ?`, mail); err != nil {
		return err
	}
	return tx.Commit()
}

type TrialMail struct {
	Workspace model.Workspace
	Day       int
}

func (s *Store) TrialMailsDue(now time.Time) ([]TrialMail, error) {
	rows, err := s.db.Query(`SELECT `+columns+`, CASE WHEN subscriptions.trial_ends <= ? THEN 30 ELSE 25 END FROM `+from+`
		WHERE subscriptions.status = 'trial' AND subscriptions.trial_ends IS NOT NULL
		AND ((subscriptions.trial_ends <= ? AND subscriptions.trial_mails < 30) OR (subscriptions.trial_ends - ? <= ? AND subscriptions.trial_mails < 25))`,
		now.Unix(), now.Unix(), int64((5 * 24 * time.Hour).Seconds()), now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var due []TrialMail
	for rows.Next() {
		var m TrialMail
		var err error
		if m.Workspace, err = scanWorkspace(rows, &m.Day); err != nil {
			return nil, err
		}
		due = append(due, m)
	}
	return due, rows.Err()
}

func (s *Store) TrialMailSent(id string, day int) error {
	_, err := s.db.Exec(`UPDATE subscriptions SET trial_mails = ? WHERE workspace_id = ?`, day, id)
	return err
}

func newToken() string {
	return rand.Text()
}

func hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func unix(seconds int64) time.Time {
	if seconds == 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}
