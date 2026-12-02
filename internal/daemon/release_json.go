package daemon

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/axadrn/moin/protocol"
)

// releaseJSON is what moin keeps about one deploy, in
// releases/<n>/release.json. Every write holds the app's lock
// (apps.lock) and replaces the file whole (changeRelease), so the deploy
// and the daemon's look for new databases every minute never lose each
// other's change.
type releaseJSON struct {
	// Kind is build, apply or failed: what prune keeps.
	Kind string `json:"kind,omitempty"`
	// Deploy is where the deploy came from, what it brought and how it
	// ended. A release from before deploys kept a record has none.
	Deploy *DeployRecord `json:"deploy,omitempty"`
	// Detected is what moin found: the service, its port, its domains
	// and its databases.
	Detected protocol.Detected `json:"detected"`
}

// readRelease reads release.json in the release folder dir. A release
// without one has an empty releaseJSON and an error: the proxy keeps the
// routes of a live release it cannot read (writeRoutes).
func readRelease(dir string) (releaseJSON, error) {
	var release releaseJSON
	body, err := os.ReadFile(filepath.Join(dir, "release.json"))
	if err != nil {
		return release, err
	}
	return release, json.Unmarshal(body, &release)
}

// changeRelease changes release.json in the release folder dir with edit
// and writes it whole. A release without one starts with an empty one.
// The caller holds the app's lock.
func changeRelease(dir string, edit func(*releaseJSON)) error {
	release, err := readRelease(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	edit(&release)
	return writeState(filepath.Join(dir, "release.json"), release)
}
