package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type App struct {
	Current   int               `json:"current,omitempty"`
	Stopped   bool              `json:"stopped,omitempty"`
	Project   string            `json:"project,omitempty"`
	Volumes   map[string]string `json:"volumes,omitempty"`
	Images    []string          `json:"images,omitempty"`
	BeforeSQL *sqlNote          `json:"before_sql,omitempty"`
	Domains   []Domain          `json:"domains,omitempty"`
	Networks  []Network         `json:"networks,omitempty"`
	Password  *Password         `json:"password,omitempty"`
	Follow    *Follow           `json:"follow,omitempty"`
}

func (a *apps) appFile(app string) string { return filepath.Join(a.appDir(app), "app.json") }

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
