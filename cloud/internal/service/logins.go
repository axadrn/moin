package service

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"time"
)

const (
	linkLasts     = 15 * time.Minute
	cliLoginLasts = 10 * time.Minute
)

func (s *Store) NewMailLink(mail string) (string, error) {
	mail, err := CleanMail(mail)
	if err != nil {
		return "", err
	}
	token := newToken()
	_, err = s.db.Exec(`INSERT INTO logins (token_hash, mail, kind, expires) VALUES (?, ?, 'browser', ?)`,
		hash(token), mail, time.Now().Add(linkLasts).Unix())
	return token, err
}

func (s *Store) UseMailLink(token string) (string, error) {
	var mail string
	err := s.db.QueryRow(`UPDATE logins SET used = 1
		WHERE token_hash = ? AND kind = 'browser' AND used = 0 AND expires > ? RETURNING mail`,
		hash(token), time.Now().Unix()).Scan(&mail)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return mail, err
}

func (s *Store) NewCLILogin() (secret, code string, err error) {
	secret, code = newToken(), newCode()
	_, err = s.db.Exec(`INSERT INTO logins (token_hash, code, kind, expires) VALUES (?, ?, 'cli', ?)`,
		hash(secret), code, time.Now().Add(cliLoginLasts).Unix())
	return secret, code, err
}

func (s *Store) CLILoginWaits(code string) (bool, error) {
	var found int
	err := s.db.QueryRow(`SELECT 1 FROM logins WHERE code = ? AND kind = 'cli' AND mail = '' AND used = 0 AND expires > ?`,
		code, time.Now().Unix()).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) AllowCLILogin(code, mail string) error {
	result, err := s.db.Exec(`UPDATE logins SET mail = ? WHERE code = ? AND kind = 'cli' AND mail = '' AND used = 0 AND expires > ?`,
		mail, code, time.Now().Unix())
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

var ErrWaiting = errors.New("waiting for the browser")

func (s *Store) FinishCLILogin(secret string) (string, error) {
	now := time.Now().Unix()
	var mail string
	err := s.db.QueryRow(`UPDATE logins SET used = 1
		WHERE token_hash = ? AND kind = 'cli' AND mail != '' AND used = 0 AND expires > ? RETURNING mail`,
		hash(secret), now).Scan(&mail)
	if errors.Is(err, sql.ErrNoRows) {
		var waiting int
		waitErr := s.db.QueryRow(`SELECT 1 FROM logins WHERE token_hash = ? AND kind = 'cli' AND used = 0 AND expires > ?`, hash(secret), now).Scan(&waiting)
		if waitErr == nil {
			return "", ErrWaiting
		}
		if errors.Is(waitErr, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", waitErr
	}
	if err != nil {
		return "", err
	}
	workspace, err := s.SignIn(mail)
	if err != nil {
		return "", err
	}
	return s.StartSession(workspace.OwnerID, "cli")
}

const codeLetters = "BCDFGHJKLMNPQRSTVWXZ"

func newCode() string {
	code := make([]byte, 0, 9)
	for i := range 8 {
		if i == 4 {
			code = append(code, '-')
		}
		code = append(code, randomCodeByte())
	}
	return string(code)
}

func randomCodeByte() byte {
	maxByte := 256 - (256 % len(codeLetters))
	var b [1]byte
	for {
		_, _ = rand.Read(b[:])
		if int(b[0]) < maxByte {
			return codeLetters[int(b[0])%len(codeLetters)]
		}
	}
}

func (s *Store) DeleteOld() error {
	now := time.Now().Unix()
	if _, err := s.db.Exec(`DELETE FROM logins WHERE expires <= ?`, now); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires <= ?`, now)
	return err
}
