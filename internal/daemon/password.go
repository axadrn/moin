package daemon

import (
	"errors"
	"fmt"
	"regexp"

	"golang.org/x/crypto/bcrypt"

	"github.com/axadrn/moin/internal/build"
)

const PasswordUser = build.Name

type Password struct {
	User string `json:"user"`
	Hash string `json:"hash"`
}

var passwordUser = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

const bcryptLimit = 72

func (a *apps) hasPassword(app string) bool {
	state, _ := a.load(app)
	return state.Password != nil
}

type PasswordResult struct {
	Result
	User string `json:"user,omitempty"`
}

func SetPasswordOnServer(dir, app, user, password string) (PasswordResult, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return PasswordResult{}, err
	}
	if user != "" && !passwordUser.MatchString(user) {
		return PasswordResult{}, fmt.Errorf("%q is not a user name: letters, digits, dots and dashes", user)
	}
	hash, err := passwordHash(password)
	if err != nil {
		return PasswordResult{}, err
	}
	entry := &Password{User: user, Hash: hash}
	result, err := a.changePassword(app, entry)
	if err != nil {
		return PasswordResult{}, err
	}
	return PasswordResult{Result: result, User: entry.User}, nil
}

func resolvedPasswordUser(user string, existing *Password) string {
	if user != "" {
		return user
	}
	if existing != nil && existing.User != "" {
		return existing.User
	}
	return PasswordUser
}

func PasswordUserOnServer(dir, app string) (string, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return "", err
	}
	state, err := a.load(app)
	if err != nil || state.Password == nil {
		return "", err
	}
	return state.Password.User, nil
}

func RemovePasswordOnServer(dir, app string) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	if !a.hasPassword(app) {
		return Result{}, fmt.Errorf("%s has no password", app)
	}
	return a.changePassword(app, nil)
}

func passwordHash(password string) (string, error) {
	if password == "" {
		return "", errors.New("no password, nothing changed")
	}
	if len(password) > bcryptLimit {
		return "", fmt.Errorf("the password is longer than %d bytes, and the rest would not count: take a shorter one", bcryptLimit)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func (a *apps) changePassword(app string, password *Password) (Result, error) {
	unlock, err := a.lockApp(app)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	err = a.change(app, func(state *App) error {
		if state.Current == 0 {
			return fmt.Errorf("%w: %s", ErrNoApp, app)
		}
		if password != nil {
			password.User = resolvedPasswordUser(password.User, state.Password)
		}
		state.Password = password
		markPending(state, "password")
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return Result{App: app, Deploy: a.current(app)}, nil
}

func (a *apps) passwordUsers(app string) ([]string, error) {
	state, err := a.load(app)
	if err != nil || state.Password == nil {
		return nil, err
	}
	return []string{state.Password.User + ":" + state.Password.Hash}, nil
}
