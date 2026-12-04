package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// App is what moin knows about an app, in apps/<app>/app.json, a file
// only root reads: it holds the hash of the app's password. Every
// write holds the app's lock (apps.lock) and replaces the file whole
// (change), so two writers never lose each other's change.
type App struct {
	// Current is the number of the live deploy, 0 before the first.
	Current int `json:"current,omitempty"`
	// Stopped is true while the app is stopped with `moin stop`.
	Stopped bool `json:"stopped,omitempty"`
	// Project is the Compose project the app runs as (projectOf).
	Project string `json:"project,omitempty"`
	// Volumes are the fixed names of its named volumes (volumeName).
	Volumes map[string]string `json:"volumes,omitempty"`
	// Images are the images its deploys named, for the cleanup.
	Images []string `json:"images,omitempty"`
	// BeforeSQL is the copy taken before the last `moin sql --write`.
	BeforeSQL *sqlNote `json:"before_sql,omitempty"`
	// Domains are its domains, each with the service it reaches.
	Domains []Domain `json:"domains,omitempty"`
	// Networks are the networks of moin's it is on, each with its service
	// there.
	Networks []Network `json:"networks,omitempty"`
	// Password is the user and the hash of its password, nil without one.
	Password *Password `json:"password,omitempty"`
	// Follow is the branch or the image it follows, nil without one.
	Follow *Follow `json:"follow,omitempty"`
}

func (a *apps) appFile(app string) string { return filepath.Join(a.appDir(app), "app.json") }

// load reads the app's app.json. An app without one has an empty App.
func (a *apps) load(app string) (App, error) {
	var state App
	body, err := os.ReadFile(a.appFile(app))
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	return state, json.Unmarshal(body, &state)
}

// change changes the app's app.json with edit and writes it whole. The
// caller holds the app's lock.
func (a *apps) change(app string, edit func(*App) error) error {
	state, err := a.load(app)
	if err != nil {
		return err
	}
	if err := edit(&state); err != nil {
		return err
	}
	return writeState(a.appFile(app), state)
}
