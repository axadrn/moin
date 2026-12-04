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

// recoverDeploys ends the deploys a stopped command left running, like one
// whose SSH connection broke: the record of the app's newest deploy still
// says running, and nobody holds the app's lock. The daemon runs it when
// it starts and every minute.
func (a *apps) recoverDeploys(ctx context.Context) {
	for _, app := range a.names() {
		if a.deploying(app) == 0 {
			continue
		}
		unlock, ok := tryFileLock(a.lockFile(app))
		if !ok {
			// The deploy still runs.
			continue
		}
		if number := a.deploying(app); number > 0 {
			a.endDeploy(ctx, app, number)
		}
		unlock()
	}
}

// deploying is the number of the app's newest deploy while its record says
// it runs, else 0.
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

// endDeploy ends a deploy whose command stopped. If it got as far as
// being the current version, it worked. If not, the current version
// starts again, as after any failed deploy.
func (a *apps) endDeploy(ctx context.Context, app string, number int) {
	current := a.current(app)
	a.stopped(app, number, current == number)
	// It may have stopped before it wrote the routes of the live release.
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

// release is one deploy on its way to running. Every step of the deploy
// reads from it and writes down what it found.
type release struct {
	// start is what was asked for. A deploy without source takes the
	// image of the running release into start.Image.
	start protocol.DeployStart
	// server is the config of the server when the deploy started.
	server Config
	// dir is the folder of this release.
	dir string
	// composeJSON is the compose.json moin runs for this release.
	composeJSON string
	// config is the compose file as moin read it, before finish filled it in.
	config map[string]any
	// detected is what moin found out about the app so far.
	detected protocol.Detected
	// running names the image of each service of the release a deploy
	// without source or a rollback starts from: it runs them again.
	running map[string]string
	// envFile is the app's env file, which fills ${NAME} of every release,
	// and env the values in it when the deploy started.
	envFile string
	env     map[string]string
	// logf writes a line to the deploy log.
	logf func(string, ...any)
	// record is the deploy's log and record.
	record *recorder
}

// hasSource reports whether a deploy brings source code to build.
func hasSource(start protocol.DeployStart) bool {
	return start.SourceFile != "" || start.Catalog != ""
}

// runDeploy runs the steps of one deploy in order: make the release, take
// the compose file of an older release or fetch and build a new one, start
// it, then follow its databases and clean up. A deploy without a number
// gets the next one here, once it holds the app's lock: two deploys at
// once, like one from your laptop and one of a branch the server follows,
// never take the same number, and neither wipes the other's release. The
// domains are read under the lock too, so a deploy that waited never
// starts with a list older than app.json.
// Every line goes to logf and to the release's deploy log, and the
// release's record says how it ended (startRecord). A failed deploy is
// marked failed before it lets go of the lock.
func (a *apps) runDeploy(ctx context.Context, deploy *protocol.DeployStart, logf func(string, ...any)) (_ protocol.Detected, err error) {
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
	err = a.startRelease(ctx, release)
	if err != nil {
		return release.detected, err
	}
	a.afterStart(ctx, release)
	release.logf("v%d is live", start.Number)
	return release.detected, nil
}

// newRelease writes into the release's release.json, which startRecord
// made, its kind for prune.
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

// rollBack runs an older release again: its compose file and images, with
// the env and the domains as they are now.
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
	// An old release may come from before a rule, or its files may have
	// changed since: writeCompose checks it as a new one.
	return a.writeCompose(ctx, release)
}

// prepareRelease fetches the source, routes the app, writes compose.json and
// builds or pulls its images. A deploy without source takes the image of
// the running release into release.start.
func (a *apps) prepareRelease(ctx context.Context, release *release) error {
	// Asked before fetch: an image fetch takes from the running release is
	// already on the server and needs no pull, and so is one the CLI sent
	// with --image.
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

// fetch fills in the release's compose file and findings, from its source
// or, for a deploy without source, from the running release.
func (a *apps) fetch(ctx context.Context, release *release) error {
	if hasSource(release.start) {
		return a.fetchSource(ctx, release)
	}
	return a.reuseRunningRelease(ctx, release)
}

// fetchSource takes the source from the catalog or unpacks the one the
// CLI sent, and reads its compose file.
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
	// The source's .env fills ${VAR} of the compose file too, when the
	// containers start: it goes next to compose.json (envArgs).
	err = copyIfThere(filepath.Join(src, ".env"), filepath.Join(release.dir, ".env"))
	if err != nil {
		return err
	}
	release.config, release.detected, err = a.resolve(ctx, start.App, src, start.Image)
	return err
}

// copyIfThere copies the file from to to, 0600, when from is there.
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

// catalogSource writes the compose file of the catalog app into src, from
// the catalog built into this daemon.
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

// reuseRunningRelease keeps the compose file of the running release and its
// images. An image the deploy brings replaces the main one; without one the
// deploy takes the running image.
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

// writeCompose routes the app, writes compose.json, pins its names and
// makes sure the proxy runs when the app has an address.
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
	// Before anything builds or starts: the file as it will run.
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

// needsProxy reports whether the app has an address the proxy must serve.
func needsProxy(detected protocol.Detected) bool {
	return len(detected.Domains) > 0 || len(detected.ServiceDomains) > 0 || detected.Instant != ""
}

// build pulls the image built elsewhere, then builds the services that
// build here.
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
	// A Railpack build reads the app's env as BuildKit secrets, from the
	// env file, never from docker's own environment or its arguments.
	err := a.run(ctx, logf, nil, a.composeArgs(start.App, release.composeJSON, "--progress", "plain", "build")...)
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}
	return nil
}

// startRelease starts the release and makes it the current one. When it
// does not come up, the release before it starts again.
func (a *apps) startRelease(ctx context.Context, release *release) error {
	start := release.start
	previous := a.current(start.App)
	// A restart brings nothing new: it needs no copy, and compose would
	// leave the containers as they are, so they are made again.
	restart := start.SourceFile == "" && start.Image == "" && start.FromNumber == 0
	if previous > 0 && !restart && !start.NoCopy {
		if err := a.copyDataBefore(ctx, release); err != nil {
			return err
		}
	}
	err := a.switchProject(ctx, start.App, start.App, release.logf)
	if err != nil {
		return err
	}
	release.logf("starting")
	// A deploy starts an app that was stopped on purpose.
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
	// The proxy joins the networks of the release that is current now.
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

// deployAgain is the deploy to type again: with its --catalog or its
// --image, so it never sends a folder in their place. A deploy of a
// follow or an update is no line of yours: it stays a template.
func deployAgain(start protocol.DeployStart) string {
	switch {
	case start.Source == "follow" || start.Pull:
		return ourName + " deploy …"
	case start.Catalog != "":
		return appCommand(start.App, "deploy") + " --catalog " + start.Catalog
	case start.ImageName != "":
		return appCommand(start.App, "deploy") + " --image " + start.ImageName
	}
	return appCommand(start.App, "deploy")
}

// copyDataBefore makes a copy of each database just before the new release
// touches the data. Without that copy there is no deploy: the way back
// would be missing. --no-copy deploys all the same. A rollback is the way
// back itself and waits for no bucket: it goes on without the copy.
func (a *apps) copyDataBefore(ctx context.Context, release *release) error {
	start := release.start
	copies, err := a.backups.copyBefore(ctx, start.App)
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

// startPreviousAgain starts the release that ran before, after the new one
// failed with startErr. It returns what the deploy failed with.
func (a *apps) startPreviousAgain(ctx context.Context, release *release, previous int, startErr error) error {
	start := release.start
	// A release that did not come up stops all its containers, so none of
	// them keeps writing while the next deploy checks its mounts.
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
	// It may run under a new project name now, with new container names.
	if err := a.writeRoutes(start.App); err != nil {
		release.logf("write the routes of the proxy: %s", err)
	}
	return fmt.Errorf("%w; v%d is running again", startErr, previous)
}

// afterStart notes the databases the running release has, which the
// daemon copies from its next minute on, and drops old releases and images.
func (a *apps) afterStart(ctx context.Context, release *release) {
	databases, noBackup, caches, err := a.scanDatabases(ctx, release.composeJSON)
	if err == nil {
		release.detected.Databases = databases
		release.detected.NoBackup = noBackup
		release.detected.Caches = caches
		writeErr := changeRelease(release.dir, func(r *releaseJSON) { r.Detected = release.detected })
		if writeErr != nil {
			release.logf("write down the databases: %s", writeErr)
		}
	}
	logDatabases(release.detected, release.logf)
	a.prune(ctx, release.start.App)
	a.cleanup(ctx, release.start.App)
}

// logDatabases tells the deploy log what moin backs up and what it cannot.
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
	for _, cache := range detected.Caches {
		logf("%s: %s", cache.Path, cacheText)
	}
}

// start brings the release up and checks that it stays up. --wait waits
// until every service runs, and one with a Docker healthcheck until Docker
// says it is healthy; one that is not fails the start.
func (a *apps) start(ctx context.Context, app, composeJSON string, detected protocol.Detected, recreate bool, logf func(string, ...any)) error {
	args := []string{"up", "-d", "--remove-orphans", "--wait", "--wait-timeout", strconv.Itoa(int(waitTimeout.Seconds()))}
	if recreate {
		args = append(args, "--force-recreate")
	}
	err := a.upApp(ctx, app, composeJSON, detected, logf, args...)
	if err != nil {
		return fmt.Errorf("start: %w", err)
	}
	// A process that crashes right after starting passes --wait without a
	// healthcheck, and with its restart policy it may even be running again
	// a moment later. One that restarts once while its database starts is
	// fine: the service passes once it runs stableFor without a restart,
	// and fails if it does not within startWindow.
	running, err := a.stable(ctx, func() (bool, string) {
		return a.serviceState(ctx, app, composeJSON, detected.Service)
	})
	if err != nil {
		return err
	}
	if !running {
		// The rollback replaces these containers, and their logs with them:
		// keep the crash in the deploy log.
		logf("last logs of %s:", detected.Service)
		_ = a.compose(ctx, app, composeJSON, logf, "logs", "--no-color", "--tail", "20", detected.Service)
		return fmt.Errorf("service %s keeps stopping right after it starts; see the deploy log", detected.Service)
	}
	return nil
}

// serviceState says whether a service runs, and a fingerprint of its
// restarts and containers for stable.
func (a *apps) serviceState(ctx context.Context, app, composeJSON, service string) (bool, string) {
	ids, err := a.runningContainers(ctx, app, composeJSON, service)
	ids = strings.TrimSpace(ids)
	running := err == nil && ids != ""
	return running, a.restartCount(ctx, app, composeJSON, service) + " " + ids
}

// runningContainers lists the IDs of a service's running containers.
func (a *apps) runningContainers(ctx context.Context, app, composeJSON, service string) (string, error) {
	return a.output(ctx, "docker", a.composeArgs(app, composeJSON, "ps", "--status", "running", "-q", service)...)
}

// restartCount is how often the first container of a service restarted,
// "" when it has none.
func (a *apps) restartCount(ctx context.Context, app, composeJSON, service string) string {
	ids, _ := a.output(ctx, "docker", a.composeArgs(app, composeJSON, "ps", "-a", "-q", service)...)
	containers := strings.Fields(ids)
	if len(containers) == 0 {
		return ""
	}
	count, _ := a.output(ctx, "docker", "inspect", "-f", "{{.RestartCount}}", containers[0])
	return strings.TrimSpace(count)
}

// The window a started service gets to settle: it passes once it runs for
// stableFor with nothing about it changing, and fails after startWindow.
var (
	stableFor   = 10 * time.Second
	startWindow = 30 * time.Second
	stableTick  = time.Second
)

// stable polls state, which says whether the service runs and a fingerprint
// of its restarts, until it has run unchanged for stableFor. It reports
// false when startWindow ends first.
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

// rebuildMissing lets finish build again the images of built services that
// are gone from the server, as after docker image prune, from the source
// their release kept. Without it compose would try to pull them. The main
// service is left alone when it runs another image.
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

// pinImages pins the image of every service that does not build here, the
// way pinImage pins the main one: compose.json names each by its content,
// so a restart or a rollback of this release runs these very images, even
// when their tag has moved or the registry deleted them. base.json keeps
// the tags, which the next deploy from source and moin update take. An
// image that is not on the server yet is pulled first, and so is one whose
// service says pull_policy: always.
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

// pull fetches the main service's image.
func (a *apps) pull(ctx context.Context, release *release) error {
	return a.run(ctx, release.logf, nil, a.composeArgs(release.start.App, release.composeJSON, "--progress", "plain", "pull", release.detected.Service)...)
}

var imagePattern = regexp.MustCompile(`"image": "([^"]+)"`)

// prune keeps the newest releases and the images they use. The images of
// the releases it removes stay in app.json for the cleanup.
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
			// A release from before its kind was kept: one with a source was
			// a build. Keeping an old image deploy a little longer is harmless.
			_, err := os.Stat(filepath.Join(a.releaseDir(app, number), "src"))
			build = err == nil
		}
		releases = append(releases, protocol.Release{Number: number, Build: build})
	}
	kept := protocol.KeptReleases(releases, current)
	// An image deploy, a restart or a rollback runs from the source of an
	// older release: its build, its env files and its mounts are there. That
	// release stays while a kept one names it.
	named := a.sourcesNamed(app, kept)
	for _, number := range named {
		kept[number] = true
	}
	// A failed deploy keeps only its log and its record, as long as a
	// release without a build would stay. One whose source a kept release
	// names keeps it, like a release a broken file marked failed in the
	// move to release.json.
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

// sourcesNamed are the releases whose source the compose files of the
// releases in numbers name, as releases/<n>/src: compose.json for its
// mounts and env files, and base.json for the build an image deploy or a
// restart takes along, which compose.json leaves out.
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

// The kind of a release says what it brought: a build (source or
// image), an apply without a build (restart, domains, rollback) or a failed
// deploy. prune keeps releases by it.
const (
	releaseBuild  = "build"
	releaseApply  = "apply"
	releaseFailed = "failed"
)

// markFailed marks the release of a failed deploy, unless it is running.
// The caller holds the app's lock.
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
