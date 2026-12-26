package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
)

type App struct {
	Current        int                 `json:"current,omitempty"`
	Stopped        bool                `json:"stopped,omitempty"`
	NeedsRestart   bool                `json:"needs_restart,omitempty"`
	PendingChanges []string            `json:"pending_changes,omitempty"`
	PendingCount   int                 `json:"pending_count,omitempty"`
	Containers     map[string][]string `json:"containers,omitempty"`
	Images         []string            `json:"images,omitempty"`
	BeforeSQL      *sqlNote            `json:"before_sql,omitempty"`
	Domains        []Domain            `json:"domains,omitempty"`
	Networks       []Network           `json:"networks,omitempty"`
	Password       *Password           `json:"password,omitempty"`
	Follow         *Follow             `json:"follow,omitempty"`
	Preview        *Preview            `json:"preview,omitempty"`
	PreviewOf      string              `json:"preview_of,omitempty"`
	Branch         string              `json:"branch,omitempty"`
}

func markPending(state *App, kind string) {
	if !slices.Contains(state.PendingChanges, kind) {
		state.PendingChanges = append(state.PendingChanges, kind)
	}
	state.PendingCount++
	state.NeedsRestart = true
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
