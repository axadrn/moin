package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/protocol"
)

func (a *apps) recoverDeploys(ctx context.Context) {
	for _, app := range a.names() {
		if a.deploying(app) == 0 {
			continue
		}
		unlock, ok := tryFileLock(a.lockFile(app))
		if !ok {
			continue
		}
		if number := a.deploying(app); number > 0 {
			a.endDeploy(ctx, app, number)
		}
		unlock()
	}
}

func (a *apps) deploying(app string) int {
	numbers := a.releases(app)
	if len(numbers) == 0 {
		return 0
	}
	newest := numbers[len(numbers)-1]
	if a.record(app, newest).Status != deployRunning {
		return 0
	}
	return newest
}

func (a *apps) endDeploy(ctx context.Context, app string, number int) {
	current := a.current(app)
	a.stopped(app, number, current == number)
	if err := a.writeRoutes(app); err != nil {
		slog.Warn("write the routes of the proxy", "app", app, "error", err)
	}
	if current == number {
		return
	}
	a.markFailed(app, number)
	slog.Warn("a deploy stopped before it was live", "app", app, "number", number)
	if current == 0 {
		return
	}
	if a.upApp(ctx, app, a.composeJSON(app), a.live(app), func(string, ...any) {}, "up", "-d", "--remove-orphans") == nil {
		slog.Info("the release before it is running again", "app", app, "number", current)
	}
	if err := a.connectProxy(ctx); err != nil {
		slog.Warn("connect the proxy", "app", app, "error", err)
	}
}

type release struct {
	start       protocol.DeployStart
	server      Config
	dir         string
	composeJSON string
	config      map[string]any
	detected    protocol.Detected
	running     map[string]string
	envFile     string
	env         map[string]string
	logf        func(string, ...any)
	record      *recorder
}

func hasSource(start protocol.DeployStart) bool {
	return start.SourceFile != "" || start.Catalog != ""
}

func (a *apps) runDeploy(ctx context.Context, b *backups, deploy *protocol.DeployStart, logf func(string, ...any)) (_ protocol.Detected, err error) {
	if !protocol.ValidAppName(deploy.App) || deploy.Number < 0 {
		return protocol.Detected{}, errors.New("invalid app name or deploy number")
	}
	defer a.lock(deploy.App)()
	if deploy.Number == 0 {
		deploy.Number = a.nextNumber(deploy.App)
	}
	defer func() {
		if err != nil {
			a.markFailed(deploy.App, deploy.Number)
		}
	}()
	deploy.Domains = a.routing(deploy.App)
	start := *deploy
	record, err := a.startRecord(start, logf)
	if err != nil {
		return protocol.Detected{}, fmt.Errorf("start the deploy log: %w", err)
	}
	defer func() { record.end(err) }()
	release, err := a.newRelease(start, record)
	if err != nil {
		return protocol.Detected{}, err
	}
	if start.FromNumber > 0 {
		err = a.rollBack(ctx, release)
	} else {
		err = a.prepareRelease(ctx, release)
	}
	if err == nil {
		err = a.pinImages(ctx, release)
	}
	if err != nil {
		return release.detected, err
	}
	err = changeRelease(release.dir, func(r *releaseJSON) { r.Detected = release.detected })
	if err != nil {
		return release.detected, err
	}
	a.ownVolumes(ctx, release)
	err = a.startRelease(ctx, b, release)
	if err != nil {
		return release.detected, err
	}
	a.afterStart(ctx, release)
	release.logf("v%d is live", start.Number)
	return release.detected, nil
}

func (a *apps) newRelease(start protocol.DeployStart, record *recorder) (*release, error) {
	server, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	dir := a.releaseDir(start.App, start.Number)
	kind := releaseApply
	if hasSource(start) || start.Image != "" {
		kind = releaseBuild
	}
	err = changeRelease(dir, func(r *releaseJSON) { r.Kind = kind })
	if err != nil {
		return nil, err
	}
	err = a.ensureEnv(start.App)
	if err != nil {
		return nil, err
	}
	env, err := a.env(start.App)
	if err != nil {
		return nil, err
	}
	return &release{start: start, server: server, dir: dir, composeJSON: filepath.Join(dir, "compose.json"), envFile: a.envFile(start.App), env: env, logf: record.logf, record: record}, nil
}

func (a *apps) rollBack(ctx context.Context, release *release) error {
	from := release.start.FromNumber
	release.logf("rolling back to v%d", from)
	old := a.releaseDir(release.start.App, from)
	if !exists(filepath.Join(old, "compose.json")) {
		return fmt.Errorf("v%d is no longer on the server", from)
	}
	err := loadBase(release, old)
	if err != nil {
		return err
	}
	if release.start.Image == "" {
		release.start.Image = release.detected.Image
	}
	release.detected.Image = release.start.Image
	err = copyIfThere(filepath.Join(old, ".env"), filepath.Join(release.dir, ".env"))
	if err != nil {
		return err
	}
	saveJSON(filepath.Join(release.dir, "base.json"), release.config)
	return a.writeCompose(ctx, release)
}

func (a *apps) prepareRelease(ctx context.Context, release *release) error {
	pull := release.start.Image != "" && !strings.HasPrefix(release.start.Image, project(release.start.App)+":")
	err := a.fetch(ctx, release)
	if err != nil {
		return err
	}
	saveJSON(filepath.Join(release.dir, "base.json"), release.config)
	release.detected.Image = release.start.Image
	err = a.writeCompose(ctx, release)
	if err != nil {
		return err
	}
	return a.build(ctx, release, pull)
}

func (a *apps) fetch(ctx context.Context, release *release) error {
	if hasSource(release.start) {
		return a.fetchSource(ctx, release)
	}
	return a.reuseRunningRelease(ctx, release)
}

func (a *apps) fetchSource(ctx context.Context, release *release) error {
	start := release.start
	src := filepath.Join(release.dir, "src")
	var err error
	if start.Catalog != "" {
		release.logf("taking %s from the catalog", start.Catalog)
		err = catalogSource(start.Catalog, src)
		if err == nil {
			err = a.makeSecrets(start.App, start.Catalog)
		}
	} else {
		err = unpackFile(start.SourceFile, src)
	}
	if err != nil {
		return err
	}
	err = copyIfThere(filepath.Join(src, ".env"), filepath.Join(release.dir, ".env"))
	if err != nil {
		return err
	}
	release.config, release.detected, err = a.resolve(ctx, start.App, src, start.Image)
	return err
}

func copyIfThere(from, to string) error {
	body, err := os.ReadFile(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return writeWhole(to, body)
}

func catalogSource(app, src string) error {
	compose, ok := catalog.Compose(app)
	if !ok {
		return fmt.Errorf("the catalog of this daemon has no %s: update the daemon", app)
	}
	if err := os.MkdirAll(src, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(src, "compose.yml"), compose, 0o644)
}

func (a *apps) reuseRunningRelease(ctx context.Context, release *release) error {
	current := a.current(release.start.App)
	if current == 0 {
		return errors.New("no release to take the compose file from: link the app's repo, then deploy the image again")
	}
	dir := a.releaseDir(release.start.App, current)
	err := loadBase(release, dir)
	if err != nil {
		return err
	}
	err = copyIfThere(filepath.Join(dir, ".env"), filepath.Join(release.dir, ".env"))
	if err != nil {
		return err
	}
	if release.start.Image == "" {
		release.start.Image = release.detected.Image
	}
	return a.rebuildMissing(ctx, release)
}

func (a *apps) writeCompose(ctx context.Context, release *release) error {
	detected, err := route(release.start.App, release.detected, release.start.Domains)
	release.detected = detected
	if err != nil {
		return err
	}
	err = finish(release)
	if err != nil {
		return err
	}
	err = a.pinFile(ctx, release.start, release.composeJSON)
	if err != nil {
		return err
	}
	err = a.checkNetworks(release)
	if err != nil {
		return err
	}
	err = a.checkCompose(release)
	if err != nil {
		return err
	}
	if !needsProxy(release.detected) {
		return nil
	}
	err = a.serveWeb(ctx, release.start.App, release.logf)
	if err != nil {
		return fmt.Errorf("proxy: %w", err)
	}
	return nil
}

func needsProxy(detected protocol.Detected) bool {
	return len(detected.Domains) > 0 || len(detected.ServiceDomains) > 0 || detected.Instant != ""
}

func (a *apps) build(ctx context.Context, release *release, pull bool) error {
	start := release.start
	detected := release.detected
	logf := release.logf
	if start.Pull {
		logf("pulling the newest images")
		err := a.run(ctx, logf, nil, a.composeArgs(start.App, release.composeJSON, "--progress", "plain", "pull")...)
		if err != nil {
			return fmt.Errorf("pull: %w", err)
		}
	}
	if pull {
		logf("pulling %s", start.Image)
		err := a.pull(ctx, release)
		if err != nil {
			return fmt.Errorf("pull: %w", err)
		}
	} else if hasSource(start) {
		logf("detected %s, service %s on port %d", detected.Kind, detected.Service, detected.Port)
		if detected.Builder != "" {
			logf("→ Railpack: %s", detected.Builder)
		}
	} else {
		logf("applying env and domains to the running images")
	}
	if !builds(release.config) {
		return nil
	}
	logf("building")
	err := a.run(ctx, logf, nil, a.composeArgs(start.App, release.composeJSON, "--progress", "plain", "build")...)
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}
	return nil
}

func (a *apps) startRelease(ctx context.Context, b *backups, release *release) error {
	start := release.start
	previous := a.current(start.App)
	restart := start.SourceFile == "" && start.Image == "" && start.FromNumber == 0
	if previous > 0 && !restart && !start.NoCopy {
		if err := a.copyDataBefore(ctx, b, release); err != nil {
			return err
		}
	}
	err := a.switchProject(ctx, start.App, start.App, release.logf)
	if err != nil {
		return err
	}
	release.logf("starting")
	err = a.change(start.App, func(state *App) error {
		state.Stopped = false
		return nil
	})
	if err != nil {
		return err
	}
	err = a.start(ctx, start.App, release.composeJSON, release.detected, restart, release.logf)
	if err != nil {
		return a.startPreviousAgain(ctx, release, previous, err)
	}
	err = a.change(start.App, func(state *App) error {
		state.Current = start.Number
		return nil
	})
	if err != nil {
		return err
	}
	err = a.connectProxy(ctx)
	if err != nil {
		return fmt.Errorf("connect the proxy: %w", err)
	}
	err = a.writeRoutes(start.App)
	if err != nil {
		return fmt.Errorf("write the routes of the proxy: %w", err)
	}
	return nil
}

func deployAgain(start protocol.DeployStart) string {
	switch {
	case start.Source == "follow" || start.Pull:
		return ourName + " app deploy …"
	case start.Catalog != "":
		return appCommand(start.App, "app", "deploy") + " --catalog " + start.Catalog
	case start.ImageName != "":
		return appCommand(start.App, "app", "deploy") + " --image " + start.ImageName
	}
	return appCommand(start.App, "app", "deploy")
}

func (a *apps) copyDataBefore(ctx context.Context, b *backups, release *release) error {
	start := release.start
	copies, err := b.copyBefore(ctx, start.App)
	switch {
	case err != nil && start.FromNumber > 0:
		release.logf("the copy before this rollback failed: %s. It goes on without it", err)
	case err != nil:
		return fmt.Errorf("the copy before this deploy failed: %w. Deploy anyway: %s --no-copy", err, deployAgain(start))
	case len(copies) > 0:
		release.record.Copies = copies
		release.logf("copied the data before v%d: %s", start.Number, strings.Join(copies, ", "))
	}
	return nil
}

func (a *apps) startPreviousAgain(ctx context.Context, release *release, previous int, startErr error) error {
	start := release.start
	stop := func() { _ = a.compose(ctx, start.App, release.composeJSON, release.logf, "stop") }
	if previous <= 0 || previous == start.Number {
		stop()
		return startErr
	}
	release.logf("starting v%d again", previous)
	previousFile := filepath.Join(a.releaseDir(start.App, previous), "compose.json")
	_ = a.pinFile(ctx, start, previousFile)
	rollbackErr := a.upApp(ctx, start.App, previousFile, a.live(start.App), release.logf, "up", "-d", "--remove-orphans")
	if err := a.connectProxy(ctx); err != nil {
		release.logf("connect the proxy: %s", err)
	}
	if rollbackErr != nil {
		stop()
		return startErr
	}
	if err := a.writeRoutes(start.App); err != nil {
		release.logf("write the routes of the proxy: %s", err)
	}
	return fmt.Errorf("%w; v%d is running again", startErr, previous)
}

func (a *apps) afterStart(ctx context.Context, release *release) {
	databases, noBackup, err := a.scanDatabases(ctx, release.composeJSON)
	if err == nil {
		release.detected.Databases = databases
		release.detected.NoBackup = noBackup
		writeErr := changeRelease(release.dir, func(r *releaseJSON) { r.Detected = release.detected })
		if writeErr != nil {
			release.logf("write down the databases: %s", writeErr)
		}
	}
	logDatabases(release.detected, release.logf)
	a.prune(ctx, release.start.App)
	a.cleanup(ctx, release.start.App)
}

func logDatabases(detected protocol.Detected, logf func(string, ...any)) {
	for _, database := range detected.Databases {
		if database.Service != "" {
			logf("database %s (%s, service %s)", database.Path, database.Engine(), database.Service)
			continue
		}
		logf("database %s (%s)", database.Path, database.HostPath)
	}
	for _, database := range detected.NoBackup {
		logf("database %s: %s", database.Path, noBackupText)
	}
}

func (a *apps) start(ctx context.Context, app, composeJSON string, detected protocol.Detected, recreate bool, logf func(string, ...any)) error {
	args := []string{"up", "-d", "--remove-orphans", "--wait", "--wait-timeout", strconv.Itoa(int(waitTimeout.Seconds()))}
	if recreate {
		args = append(args, "--force-recreate")
	}
	err := a.upApp(ctx, app, composeJSON, detected, logf, args...)
	if err != nil {
		return fmt.Errorf("start: %w", err)
	}
	running, err := a.stable(ctx, func() (bool, string) {
		return a.serviceState(ctx, app, composeJSON, detected.Service)
	})
	if err != nil {
		return err
	}
	if !running {
		logf("last logs of %s:", detected.Service)
		_ = a.compose(ctx, app, composeJSON, logf, "logs", "--no-color", "--tail", "20", detected.Service)
		return fmt.Errorf("service %s keeps stopping right after it starts; see the deploy log", detected.Service)
	}
	return nil
}

func (a *apps) serviceState(ctx context.Context, app, composeJSON, service string) (bool, string) {
	ids, err := a.runningContainers(ctx, app, composeJSON, service)
	ids = strings.TrimSpace(ids)
	running := err == nil && ids != ""
	return running, a.restartCount(ctx, app, composeJSON, service) + " " + ids
}

func (a *apps) runningContainers(ctx context.Context, app, composeJSON, service string) (string, error) {
	return a.output(ctx, "docker", a.composeArgs(app, composeJSON, "ps", "--status", "running", "-q", service)...)
}

func (a *apps) restartCount(ctx context.Context, app, composeJSON, service string) string {
	ids, _ := a.output(ctx, "docker", a.composeArgs(app, composeJSON, "ps", "-a", "-q", service)...)
	containers := strings.Fields(ids)
	if len(containers) == 0 {
		return ""
	}
	count, _ := a.output(ctx, "docker", "inspect", "-f", "{{.RestartCount}}", containers[0])
	return strings.TrimSpace(count)
}

var (
	stableFor   = 10 * time.Second
	startWindow = 30 * time.Second
	stableTick  = time.Second
)

func (a *apps) stable(ctx context.Context, state func() (bool, string)) (bool, error) {
	deadline := time.Now().Add(startWindow)
	var since time.Time
	last := ""
	for {
		up, print := state()
		switch {
		case !up:
			since = time.Time{}
		case since.IsZero() || print != last:
			since = time.Now()
		case time.Since(since) >= stableFor:
			return true, nil
		}
		last = print
		if time.Now().After(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(stableTick):
		}
	}
}

func (a *apps) rebuildMissing(ctx context.Context, release *release) error {
	replaced := release.start.Image != ""
	services, _ := release.config["services"].(map[string]any)
	for name, item := range services {
		service, _ := item.(map[string]any)
		build, _ := service["build"].(map[string]any)
		image := release.running[name]
		if build == nil || image == "" || (replaced && name == release.detected.Service) {
			continue
		}
		_, err := a.output(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", image)
		if err == nil {
			continue
		}
		source, _ := build["context"].(string)
		_, err = os.Stat(source)
		if source == "" || err != nil {
			return fmt.Errorf("image %s of service %s is gone from the server, and so is the source to build it: deploy again with %s", image, name, deployAgain(release.start))
		}
		release.logf("image %s of service %s is gone from the server: building it again from the kept source", image, name)
		delete(release.running, name)
	}
	return nil
}

func (a *apps) pinImages(ctx context.Context, release *release) error {
	app := release.start.App
	config, err := readJSON(release.composeJSON)
	if err != nil {
		return err
	}
	services, _ := config["services"].(map[string]any)
	base, _ := release.config["services"].(map[string]any)
	pin, pull := []string{}, []string{}
	for _, name := range slices.Sorted(maps.Keys(services)) {
		service, _ := services[name].(map[string]any)
		built, _ := base[name].(map[string]any)
		image, _ := service["image"].(string)
		if image == "" || built["build"] != nil || strings.HasPrefix(image, project(app)+":") {
			continue
		}
		pin = append(pin, name)
		_, err := a.output(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", "--", image)
		if err != nil || service["pull_policy"] == "always" && !release.start.Pull {
			pull = append(pull, name)
		}
	}
	if len(pin) == 0 {
		return nil
	}
	if len(pull) > 0 {
		release.logf("pulling the images of %s", strings.Join(pull, ", "))
		err = a.compose(ctx, app, release.composeJSON, release.logf, append([]string{"pull"}, pull...)...)
		if err != nil {
			return fmt.Errorf("pull: %w", err)
		}
	}
	for _, name := range pin {
		service, _ := services[name].(map[string]any)
		pinned, err := a.pinImage(ctx, app, service["image"].(string))
		if err != nil {
			return err
		}
		runImage(service, pinned)
	}
	body, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(release.composeJSON, body, 0o600)
}

func (a *apps) pull(ctx context.Context, release *release) error {
	return a.run(ctx, release.logf, nil, a.composeArgs(release.start.App, release.composeJSON, "--progress", "plain", "pull", release.detected.Service)...)
}

var imagePattern = regexp.MustCompile(`"image": "([^"]+)"`)

func (a *apps) prune(ctx context.Context, app string) {
	a.rememberImages(app)
	entries, _ := os.ReadDir(filepath.Join(a.appDir(app), "releases"))
	current := a.current(app)
	releases := []protocol.Release{}
	failed := []int{}
	for _, entry := range entries {
		number, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		r, _ := readRelease(a.releaseDir(app, number))
		kind := r.Kind
		if kind == releaseFailed && number != current {
			failed = append(failed, number)
			releases = append(releases, protocol.Release{Number: number})
			continue
		}
		build := kind == releaseBuild
		if kind == "" {
			_, err := os.Stat(filepath.Join(a.releaseDir(app, number), "src"))
			build = err == nil
		}
		releases = append(releases, protocol.Release{Number: number, Build: build})
	}
	kept := protocol.KeptReleases(releases, current)
	named := a.sourcesNamed(app, kept)
	for _, number := range named {
		kept[number] = true
	}
	for _, number := range failed {
		if kept[number] && !slices.Contains(named, number) {
			a.keepRecordOnly(app, number)
		}
	}
	used := map[string]bool{}
	for _, release := range releases {
		if !kept[release.Number] {
			_ = os.RemoveAll(a.releaseDir(app, release.Number))
		}
	}
	for number := range kept {
		body, _ := os.ReadFile(filepath.Join(a.releaseDir(app, number), "compose.json"))
		for _, image := range imagePattern.FindAllStringSubmatch(string(body), -1) {
			used[image[1]] = true
		}
	}
	images, err := a.output(ctx, "docker", "image", "ls", "--format", "{{.Repository}}:{{.Tag}}", "--filter", "reference="+project(app)+"-*")
	if err != nil {
		return
	}
	for _, image := range strings.Fields(images) {
		if !used[image] {
			_ = exec.CommandContext(ctx, "docker", "image", "rm", image).Run()
		}
	}
}

func (a *apps) sourcesNamed(app string, numbers map[int]bool) []int {
	pattern := regexp.MustCompile(regexp.QuoteMeta(filepath.Join(a.appDir(app), "releases")+"/") + `([0-9]+)/src[/"]`)
	found := []int{}
	for number := range numbers {
		for _, name := range []string{"compose.json", "base.json"} {
			body, _ := os.ReadFile(filepath.Join(a.releaseDir(app, number), name))
			for _, match := range pattern.FindAllStringSubmatch(string(body), -1) {
				source, _ := strconv.Atoi(match[1])
				found = append(found, source)
			}
		}
	}
	return found
}

const (
	releaseBuild  = "build"
	releaseApply  = "apply"
	releaseFailed = "failed"
)

func (a *apps) markFailed(app string, number int) {
	if !protocol.ValidAppName(app) || number < 1 {
		return
	}
	release := a.releaseDir(app, number)
	if _, err := os.Stat(release); err != nil || number == a.current(app) {
		return
	}
	_ = changeRelease(release, func(r *releaseJSON) { r.Kind = releaseFailed })
}

func (a *apps) serveWeb(ctx context.Context, app string, logf func(string, ...any)) error {
	if err := a.ensureProxy(ctx, app, logf); err != nil {
		return err
	}
	config, set, err := loadSecurity()
	if err != nil || !set {
		return err
	}
	s := &security{apps: a, config: config}
	return setFirewall(ctx, s.rulesNow, false)
}
