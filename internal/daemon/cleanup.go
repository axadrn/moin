package daemon

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	cleanupEvery  = 24 * time.Hour
	firstCleanup  = 10 * time.Minute
	buildCacheAge = "168h"
)

func (a *apps) rememberImages(app string) {
	err := a.change(app, func(state *App) error {
		for _, image := range a.deployImages(app) {
			if !slices.Contains(state.Images, image) {
				state.Images = append(state.Images, image)
			}
		}
		slices.Sort(state.Images)
		return nil
	})
	if err != nil {
		slog.Warn("remember the images of the app", "app", app, "error", err)
	}
}

func (a *apps) deployImages(app string) []string {
	images := []string{}
	entries, _ := os.ReadDir(a.deploysDir(app))
	for _, entry := range entries {
		number, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		for _, file := range []string{"compose.json", "base.json"} {
			for _, image := range imagesIn(filepath.Join(a.deployDir(app, number), file)) {
				if image != "" && !slices.Contains(images, image) {
					images = append(images, image)
				}
			}
		}
	}
	return images
}

func unusedImages(remembered, named, inContainers, present []string) (remove, keep []string) {
	named, inContainers, present = normalImages(named), normalImages(inContainers), normalImages(present)
	for _, image := range normalImages(remembered) {
		switch {
		case !slices.Contains(present, image):
		case slices.Contains(named, image) || slices.Contains(inContainers, image):
			keep = append(keep, image)
		default:
			remove = append(remove, image)
		}
	}
	return remove, keep
}

func normalImages(images []string) []string {
	normal := make([]string, 0, len(images))
	for _, image := range images {
		image = strings.TrimPrefix(image, "docker.io/")
		image = strings.TrimPrefix(image, "library/")
		last := image[strings.LastIndex(image, "/")+1:]
		if !strings.Contains(last, ":") && !strings.Contains(image, "@") {
			image += ":latest"
		}
		normal = append(normal, image)
	}
	return normal
}

func (a *apps) cleanup(ctx context.Context, locked string) {
	containers, err := a.output(ctx, "docker", "ps", "-a", "--format", "{{.Image}}")
	if err != nil {
		slog.Warn("cleanup: list containers", "error", err)
		return
	}
	inContainers := strings.Fields(containers)
	listed, err := a.output(ctx, "docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}")
	if err != nil {
		slog.Warn("cleanup: list images", "error", err)
		return
	}
	present := strings.Fields(listed)
	for _, app := range a.names() {
		if _, err := os.Stat(a.deploysDir(app)); err != nil {
			continue
		}
		unlock := func() {}
		if app != locked {
			var ok bool
			if unlock, ok = tryFileLock(a.lockFile(app)); !ok {
				continue
			}
		}
		a.rememberImages(app)
		state, _ := a.load(app)
		remove, keep := unusedImages(state.Images, a.deployImages(app), inContainers, present)
		for _, image := range remove {
			if _, err := a.output(ctx, "docker", "image", "rm", image); err != nil {
				keep = append(keep, image)
			}
		}
		slices.Sort(keep)
		err := a.change(app, func(state *App) error {
			state.Images = keep
			return nil
		})
		if err != nil {
			slog.Warn("cleanup: note the images of the app", "app", app, "error", err)
		}
		unlock()
	}
	_, _ = a.output(ctx, "docker", "image", "prune", "-f")
	_, _ = a.output(ctx, "docker", "builder", "prune", "-f", "--filter", "until="+buildCacheAge)
}

func (a *apps) cleanups(ctx context.Context) {
	timer := time.NewTimer(firstCleanup)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		a.cleanup(ctx, "")
		timer.Reset(cleanupEvery)
	}
}
