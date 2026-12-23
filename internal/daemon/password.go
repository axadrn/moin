package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"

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

func SetPasswordHere(ctx context.Context, dir, app, user, password string, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	if user == "" {
		user = PasswordUser
	}
	if !passwordUser.MatchString(user) {
		return Result{}, fmt.Errorf("%q is not a user name: letters, digits, dots and dashes", user)
	}
	hash, err := passwordHash(password)
	if err != nil {
		return Result{}, err
	}
	return a.changePassword(ctx, app, &Password{User: user, Hash: hash}, out)
}

func PasswordUserHere(dir, app string) (string, error) {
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

func RemovePasswordHere(ctx context.Context, dir, app string, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	if !a.hasPassword(app) {
		return Result{}, fmt.Errorf("%s has no password", app)
	}
	return a.changePassword(ctx, app, nil, out)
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

func (a *apps) changePassword(_ context.Context, app string, password *Password, _ io.Writer) (Result, error) {
	if err := a.setPassword(app, password); err != nil {
		return Result{}, err
	}
	return Result{App: app, Deploy: a.current(app)}, nil
}

func (a *apps) setPassword(app string, password *Password) error {
	defer a.lock(app)()
	var old *Password
	var oldPending []string
	var oldCount int
	var oldRestart bool
	err := a.change(app, func(state *App) error {
		if state.Current == 0 {
			return fmt.Errorf("%w: %s", ErrNoApp, app)
		}
		old = state.Password
		oldPending = slices.Clone(state.PendingChanges)
		oldCount = state.PendingCount
		oldRestart = state.NeedsRestart
		state.Password = password
		markPending(state, "password")
		return nil
	})
	if err != nil {
		return err
	}
	if err := a.writeRoutes(app); err != nil {
		_ = a.change(app, func(state *App) error {
			state.Password = old
			state.PendingChanges = oldPending
			state.PendingCount = oldCount
			state.NeedsRestart = oldRestart
			return nil
		})
		return err
	}
	return nil
}

func (a *apps) passwordUsers(app string) ([]string, error) {
	state, err := a.load(app)
	if err != nil || state.Password == nil {
		return nil, err
	}
	return []string{state.Password.User + ":" + state.Password.Hash}, nil
}
