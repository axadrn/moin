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

func RollbackHere(ctx context.Context, dir, app string, number int, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	current := a.current(app)
	if number == 0 {
		number = a.previousRelease(app, current)
		if number == 0 {
			return Result{}, fmt.Errorf("%s has no older release to go back to", app)
		}
	}
	if number == current {
		return Result{}, fmt.Errorf("v%d is the live release already", number)
	}
	if !a.canRunAgain(app, number) {
		return Result{}, fmt.Errorf("v%d is not on the server. These are: %s", number, a.releasesText(app))
	}
	start := a.newStart(app)
	start.FromNumber = number
	start.Source = "rollback"
	return a.deployHere(ctx, newBackups(a), start, out)
}

type Release struct {
	DeployRecord
	Before bool `json:"before,omitempty"`
}

func ReleasesHere(dir, app string) ([]Release, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	current := a.current(app)
	before := a.previousRelease(app, current)
	numbers := a.releases(app)
	slices.Reverse(numbers)
	list := []Release{}
	for _, number := range numbers {
		if !a.canRunAgain(app, number) {
			continue
		}
		release := Release{DeployRecord: a.record(app, number), Before: number == before}
		release.Live = number == current
		list = append(list, release)
	}
	return list, nil
}

func (a *apps) previousRelease(app string, current int) int {
	live := a.images(app, current)
	releases := a.releases(app)
	slices.Reverse(releases)
	for _, number := range releases {
		if number < current && a.canRunAgain(app, number) && a.images(app, number) != live {
			return number
		}
	}
	return 0
}

func (a *apps) canRunAgain(app string, number int) bool {
	dir := a.releaseDir(app, number)
	release, _ := readRelease(dir)
	return exists(filepath.Join(dir, "compose.json")) && release.Kind != releaseFailed
}

func (a *apps) images(app string, number int) string {
	body, _ := os.ReadFile(filepath.Join(a.releaseDir(app, number), "compose.json"))
	var images []string
	for _, match := range imagePattern.FindAllStringSubmatch(string(body), -1) {
		images = append(images, match[1])
	}
	slices.Sort(images)
	return strings.Join(images, " ")
}

func (a *apps) releasesText(app string) string {
	var names []string
	for _, number := range a.releases(app) {
		if a.canRunAgain(app, number) {
			names = append(names, fmt.Sprintf("v%d", number))
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
