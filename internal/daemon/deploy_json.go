package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/axadrn/moin/protocol"
)

type deployJSON struct {
	Kind     string            `json:"kind,omitempty"`
	Deploy   *DeployRecord     `json:"deploy,omitempty"`
	Detected protocol.Detected `json:"detected"`
	Schedule *Schedule         `json:"schedule,omitempty"`
}

func readDeploy(dir string) (deployJSON, error) {
	var saved deployJSON
	body, err := os.ReadFile(filepath.Join(dir, "deploy.json"))
	if err != nil {
		return saved, err
	}
	return saved, json.Unmarshal(body, &saved)
}

func changeDeploy(dir string, edit func(*deployJSON)) error {
	saved, err := readDeploy(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	edit(&saved)
	return writeState(filepath.Join(dir, "deploy.json"), saved)
}
