package daemon

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func RollbackOnServer(ctx context.Context, dir, app string, number int, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	current := a.current(app)
	if number == 0 {
		number = a.previousDeploy(app, current)
		if number == 0 {
			return Result{}, fmt.Errorf("%s has no older deploy to go back to", app)
		}
	}
	if number == current {
		return Result{}, fmt.Errorf("v%d is the live deploy already", number)
	}
	if !a.canRunAgain(app, number) {
		return Result{}, fmt.Errorf("v%d is not on the server. These are: %s", number, a.deploysText(app))
	}
	start := a.newStart(app)
	start.FromNumber = number
	start.Source = "rollback"
	return a.deployOnServer(ctx, newBackups(a), start, out)
}

type RollbackDeploy struct {
	DeployRecord
	Before bool `json:"before,omitempty"`
}

func RollbackDeploysOnServer(dir, app string) ([]RollbackDeploy, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	current := a.current(app)
	before := a.previousDeploy(app, current)
	numbers := a.deploys(app)
	slices.Reverse(numbers)
	list := []RollbackDeploy{}
	for _, number := range numbers {
		if !a.canRunAgain(app, number) {
			continue
		}
		deploy := RollbackDeploy{DeployRecord: a.record(app, number), Before: number == before}
		deploy.Live = number == current
		list = append(list, deploy)
	}
	return list, nil
}

func (a *apps) previousDeploy(app string, current int) int {
	live := a.images(app, current)
	deploys := a.deploys(app)
	slices.Reverse(deploys)
	for _, number := range deploys {
		if number < current && a.canRunAgain(app, number) && a.images(app, number) != live {
			return number
		}
	}
	return 0
}

func (a *apps) canRunAgain(app string, number int) bool {
	dir := a.deployDir(app, number)
	saved, _ := readDeploy(dir)
	return exists(filepath.Join(dir, "compose.json")) && saved.Kind != kindFailed
}

func (a *apps) images(app string, number int) string {
	body, _ := os.ReadFile(filepath.Join(a.deployDir(app, number), "compose.json"))
	var images []string
	for _, match := range imagePattern.FindAllStringSubmatch(string(body), -1) {
		images = append(images, match[1])
	}
	slices.Sort(images)
	return strings.Join(images, " ")
}

func (a *apps) deploysText(app string) string {
	var names []string
	for _, number := range a.deploys(app) {
		if a.canRunAgain(app, number) {
			names = append(names, fmt.Sprintf("v%d", number))
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
