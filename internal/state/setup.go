package state

import (
	"path"
	"strings"

	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/protocol"
)

type SetupFact struct {
	Name  string
	Value string
}

func AppSetup(app daemon.AppStatus) []SetupFact {
	if app.Build == "" {
		return nil
	}
	facts := []SetupFact{{"File", path.Join(app.Folder, app.Manifest)}, {"Build", app.Build}}
	if app.BuildFile != "" {
		facts[1].Value += " · " + app.BuildFile
	}
	if app.Image != "" {
		facts[1].Value += " · " + app.Image
	}
	switch {
	case app.Build == protocol.BuildCompose:
		facts = append(facts, SetupFact{"Volumes", "in " + app.BuildFile})
	case len(app.Volumes) == 0:
		facts = append(facts, SetupFact{"Volumes", "none, the app keeps no files"})
	default:
		facts = append(facts, SetupFact{"Volumes", strings.Join(app.Volumes, ", ")})
	}
	facts = append(facts, SetupFact{"Deploys", deployTrigger(app)})
	if app.Waiting != "" {
		facts = append(facts, SetupFact{"Waiting for", app.Waiting})
	}
	if app.Commit != "" {
		facts = append(facts, SetupFact{"Commit", app.Commit[:min(len(app.Commit), 7)]})
	}
	return facts
}

func deployTrigger(app daemon.AppStatus) string {
	switch {
	case app.Tag != "":
		return "each new tag " + app.Tag + " · " + app.Repo
	case app.Branch != "":
		return "each push to " + app.Branch + " · " + app.Repo
	}
	return "by hand"
}
