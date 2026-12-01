package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"

	"golang.org/x/crypto/bcrypt"

	"github.com/axadrn/moin/internal/build"
)

// An app's password lives on the server in its app.json: the user and
// the hash, made here with bcrypt. With it the proxy asks every visitor
// of the app for the user and the password, on every address.
//
// The proxy reads the line from the app's routes file
// (writeRoutes): a new password reaches it with the release that starts
// for it.

// PasswordUser is the user of an app's password when you name none.
const PasswordUser = build.Name

// Password is the user of an app's password and the bcrypt hash of it.
type Password struct {
	User string `json:"user"`
	Hash string `json:"hash"`
}

// passwordUser is a user name: no colon, which ends it in the proxy's
// user:hash line, and no space.
var passwordUser = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)

// bcryptLimit is how many bytes of a password bcrypt reads.
const bcryptLimit = 72

// hasPassword reports whether the app asks for a password.
func (a *apps) hasPassword(app string) bool {
	state, _ := a.load(app)
	return state.Password != nil
}

// SetPasswordHere makes the app ask every visitor for user and password,
// and starts it with them, without a build. When that fails, the
// password stays as it was.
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

// RemovePasswordHere lets every visitor in again and starts the app
// without its password.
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

// passwordHash is the bcrypt hash of the password.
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

// changePassword sets the app's password, or removes it for nil, under
// the app's lock, and applies it. A failed deploy puts the old password
// back, and the old routes, as the old release runs again.
func (a *apps) changePassword(ctx context.Context, app string, password *Password, out io.Writer) (Result, error) {
	old, err := a.setPassword(app, password)
	if err != nil {
		return Result{}, err
	}
	result, err := a.deployHere(ctx, a.newStart(app), out)
	if err != nil {
		_, _ = a.setPassword(app, old)
		_ = a.writeRoutes(app)
	}
	return result, err
}

// setPassword writes the app's password into its app.json, under the
// app's lock, and says what it was.
func (a *apps) setPassword(app string, password *Password) (*Password, error) {
	defer a.lock(app)()
	var old *Password
	err := a.change(app, func(state *App) error {
		old, state.Password = state.Password, password
		return nil
	})
	return old, err
}

// passwordUsers are the lines the proxy asks with, user:hash, none for an
// app without a password.
func (a *apps) passwordUsers(app string) ([]string, error) {
	state, err := a.load(app)
	if err != nil || state.Password == nil {
		return nil, err
	}
	return []string{state.Password.User + ":" + state.Password.Hash}, nil
}
