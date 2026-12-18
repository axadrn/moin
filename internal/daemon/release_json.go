package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/axadrn/moin/protocol"
)

type releaseJSON struct {
	Kind     string            `json:"kind,omitempty"`
	Deploy   *DeployRecord     `json:"deploy,omitempty"`
	Detected protocol.Detected `json:"detected"`
}

func readRelease(dir string) (releaseJSON, error) {
	var release releaseJSON
	body, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return release, err
	}
	return release, json.Unmarshal(body, &release)
}

func changeRelease(dir string, edit func(*releaseJSON)) error {
	release, err := readRelease(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	edit(&release)
	return writeState(filepath.Join(dir, "release.json"), release)
}
