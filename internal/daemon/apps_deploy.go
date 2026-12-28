package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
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
	numbers := a.deploys(app)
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
	if current == number {
		if a.finishLiveDeploy(ctx, app) {
			a.stopped(app, number, true)
		}
		return
	}
	a.stopped(app, number, false)
	if err := a.writeRoutes(app); err != nil {
		slog.Warn("write the routes of the proxy", "app", app, "error", err)
	}
	a.markFailed(app, number)
	slog.Warn("a deploy stopped before it was live", "app", app, "number", number)
	if current == 0 {
		return
	}
	detected := a.live(app)
	if err := a.upApp(ctx, app, a.composeJSON(app), detected, func(string, ...any) {}, "up", "-d", "--remove-orphans"); err != nil {
		slog.Warn("the deploy before it did not start again", "app", app, "number", current, "error", err)
	} else {
		slog.Info("the deploy before it is running again", "app", app, "number", current)
		if err := a.syncLiveContainers(ctx, app, detected); err != nil {
			slog.Warn("sync live containers", "app", app, "error", err)
		}
	}
	if err := a.writeRoutes(app); err != nil {
		slog.Warn("write the routes of the proxy", "app", app, "error", err)
	}
	if err := a.connectProxy(ctx); err != nil {
		slog.Warn("connect the proxy", "app", app, "error", err)
	}
}

func (a *apps) finishLiveDeploy(ctx context.Context, app string) bool {
	if err := a.writeRoutes(app); err != nil {
		slog.Warn("write the routes of the proxy", "app", app, "error", err)
		return false
	}
	if err := a.connectProxy(ctx); err != nil {
		slog.Warn("connect the proxy", "app", app, "error", err)
		return false
	}
	if err := a.waitRouted(ctx, app); err != nil {
		slog.Warn("confirm the routes of the proxy", "app", app, "error", err)
		return false
	}
	a.cleanExtraSwapContainers(ctx, app)
	if err := a.syncLiveContainers(ctx, app, a.live(app)); err != nil {
		slog.Warn("sync live containers", "app", app, "error", err)
	}
	if err := a.writeRoutes(app); err != nil {
		slog.Warn("write the routes of the proxy", "app", app, "error", err)
	}
	return true
}

func (a *apps) cleanExtraSwapContainers(ctx context.Context, app string) {
	state, err := a.load(app)
	if err != nil {
		return
	}
	live := a.live(app)
	main := live.Service
	liveNames := state.Containers[main]
	if main == "" || len(liveNames) != 1 || !a.singleReplicaMain(app, main) {
		return
	}
	ids, err := a.serviceContainers(ctx, app, main, "")
	if err != nil || len(ids) <= 1 {
		return
	}
	keepID := a.findContainerByName(ctx, ids, liveNames[0])
	if keepID == "" {
		return
	}
	for _, id := range ids {
		if id != keepID {
			a.waitDrained(ctx, id, live.Port, nil)
			a.stopAndRemoveContainer(ctx, id)
		}
	}
}

func (a *apps) singleReplicaMain(app, main string) bool {
	config, err := readJSON(a.composeJSON(app))
	if err != nil {
		return false
	}
	services, _ := config["services"].(map[string]any)
	service, ok := services[main].(map[string]any)
	if !ok {
		return false
	}
	return isSingleReplica(service)
}

func (a *apps) findContainerByName(ctx context.Context, ids []string, want string) string {
	for _, id := range ids {
		out, err := a.output(ctx, "docker", "inspect", "-f", "{{.Name}}", id)
		if err == nil && strings.TrimPrefix(strings.TrimSpace(out), "/") == want {
			return id
		}
	}
	return ""
}

func (a *apps) stopAndRemoveContainer(ctx context.Context, id string) {
	base := context.WithoutCancel(ctx)
	stopCtx, stopCancel := context.WithTimeout(base, stopContainerTimeout)
	defer stopCancel()
	_, _ = a.output(stopCtx, "docker", "stop", id)
	rmCtx, rmCancel := context.WithTimeout(base, 30*time.Second)
	defer rmCancel()
	_, _ = a.output(rmCtx, "docker", "rm", "-f", id)
}

type deployRun struct {
	start           protocol.DeployStart
	server          Config
	dir             string
	composeJSON     string
	config          map[string]any
	detected        protocol.Detected
	running         map[string]string
	envFile         string
	env             map[string]string
	removedNetworks []Network
	deployKey       string
	followRepo      string
	logf            func(string, ...any)
	record          *recorder
}

func hasSource(start protocol.DeployStart) bool {
	return start.SourceFile != "" || start.Catalog != ""
}

func (a *apps) checkFollowStillActive(app string, expected Follow) error {
	state, err := a.load(app)
	if err != nil {
		return err
	}
	if state.Stopped || !expected.sameTarget(state.Follow) {
		return errFollowStopped
	}
	return nil
}

func (a *apps) runDeploy(ctx context.Context, b *backups, deploy *protocol.DeployStart, logf func(string, ...any)) (_ protocol.Detected, err error) {
	if err := protocol.CheckName(deploy.App); err != nil {
		return protocol.Detected{}, err
	}
	unlock, err := a.lockApp(deploy.App)
	if err != nil {
		return protocol.Detected{}, err
	}
	defer unlock()
	if b != nil && b.restoring(deploy.App) {
		return protocol.Detected{}, fmt.Errorf("a restore of %s did not finish yet: wait for it to finish, then deploy again", deploy.App)
	}
	if expected, ok := expectedFollow(ctx); ok {
		if err := a.checkFollowStillActive(deploy.App, expected); err != nil {
			return protocol.Detected{}, err
		}
	}
	deploy.Number = a.nextNumber(deploy.App)
	defer func() {
		if err != nil {
			a.markFailed(deploy.App, deploy.Number)
		}
	}()
	deploy.Domains = a.domains(deploy.App)
	start := *deploy
	record, err := a.startRecord(start, logf)
	if err != nil {
		return protocol.Detected{}, fmt.Errorf("start the deploy log: %w", err)
	}
	defer func() { record.end(err) }()
	d, err := a.newDeploy(start, record)
	if err != nil {
		return protocol.Detected{}, err
	}
	if start.FromNumber > 0 {
		err = a.rollBack(ctx, d)
	} else {
		err = a.prepareDeploy(ctx, d)
	}
	if err == nil {
		err = a.pinImages(ctx, d)
	}
	if err != nil {
		return d.detected, err
	}
	err = changeDeploy(d.dir, func(r *deployJSON) { r.Detected = d.detected })
	if err != nil {
		return d.detected, err
	}
	a.ownVolumes(ctx, d)
	err = a.startDeploy(ctx, b, d)
	if err != nil {
		return d.detected, err
	}
	a.afterStart(ctx, d)
	d.logf("v%d is live", start.Number)
	return d.detected, nil
}

func (a *apps) newDeploy(start protocol.DeployStart, record *recorder) (*deployRun, error) {
	server, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	dir := a.deployDir(start.App, start.Number)
	kind := kindApply
	if hasSource(start) || start.Image != "" {
		kind = kindBuild
	}
	err = changeDeploy(dir, func(r *deployJSON) { r.Kind = kind })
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
	return &deployRun{start: start, server: server, dir: dir, composeJSON: filepath.Join(dir, "compose.json"), envFile: a.envFile(start.App), env: env, logf: record.logf, record: record}, nil
}

func (a *apps) rollBack(ctx context.Context, d *deployRun) error {
	from := d.start.FromNumber
	d.logf("rolling back to v%d", from)
	old := a.deployDir(d.start.App, from)
	if !exists(filepath.Join(old, "compose.json")) {
		return fmt.Errorf("v%d is no longer on the server", from)
	}
	err := loadBase(d, old)
	if err != nil {
		return err
	}
	if d.start.Image == "" {
		d.start.Image = d.detected.Image
	}
	d.detected.Image = d.start.Image
	err = copyIfThere(filepath.Join(old, ".env"), filepath.Join(d.dir, ".env"))
	if err != nil {
		return err
	}
	if err := saveJSON(filepath.Join(d.dir, "base.json"), d.config); err != nil {
		return err
	}
	return a.writeCompose(ctx, d)
}

func (a *apps) prepareDeploy(ctx context.Context, d *deployRun) error {
	pull := d.start.Image != "" && !isPinnedImage(d.start.App, d.start.Image)
	var err error
	if hasSource(d.start) {
		err = a.fetchSource(ctx, d)
	} else {
		err = a.reuseRunningDeploy(ctx, d)
	}
	if err != nil {
		return err
	}
	if err := saveJSON(filepath.Join(d.dir, "base.json"), d.config); err != nil {
		return err
	}
	d.detected.Image = d.start.Image
	err = a.writeCompose(ctx, d)
	if err != nil {
		return err
	}
	return a.build(ctx, d, pull)
}

func (a *apps) fetchSource(ctx context.Context, d *deployRun) error {
	start := d.start
	src := filepath.Join(d.dir, "src")
	var err error
	if start.Catalog != "" {
		d.logf("taking %s from the catalog", start.Catalog)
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
	err = copyIfThere(filepath.Join(src, ".env"), filepath.Join(d.dir, ".env"))
	if err != nil {
		return err
	}
	d.config, d.detected, err = a.resolve(ctx, start.App, src, start.Image)
	if err != nil {
		return err
	}
	return a.syncManifest(ctx, d, src)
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

func (a *apps) reuseRunningDeploy(ctx context.Context, d *deployRun) error {
	current, err := a.currentDeploy(d.start.App)
	if err != nil {
		return err
	}
	if current == 0 {
		return errors.New("no deploy to take the compose file from: link the app's repo, then deploy the image again")
	}
	dir := a.deployDir(d.start.App, current)
	err = loadBase(d, dir)
	if err != nil {
		return err
	}
	err = copyIfThere(filepath.Join(dir, ".env"), filepath.Join(d.dir, ".env"))
	if err != nil {
		return err
	}
	if d.start.Image == "" {
		d.start.Image = d.detected.Image
	}
	return nil
}

func (a *apps) writeCompose(ctx context.Context, d *deployRun) error {
	detected, err := setDomains(d.start.App, d.detected, d.start.Domains)
	d.detected = detected
	if err != nil {
		return err
	}
	err = finish(d)
	if err != nil {
		return err
	}
	err = a.pinFile(d.start.App, d.composeJSON)
	if err != nil {
		return err
	}
	err = a.checkNetworks(d)
	if err != nil {
		return err
	}
	err = a.checkCompose(d)
	if err != nil {
		return err
	}
	if !needsProxy(d.detected) {
		return nil
	}
	err = a.serveWeb(ctx, d.start.App, d.logf)
	if err != nil {
		return fmt.Errorf("proxy: %w", err)
	}
	return nil
}

func needsProxy(detected protocol.Detected) bool {
	return len(detected.Domains) > 0 || len(detected.ServiceDomains) > 0 || detected.Instant != ""
}

func (a *apps) build(ctx context.Context, d *deployRun, pull bool) error {
	start := d.start
	detected := d.detected
	logf := d.logf
	if start.Pull {
		logf("pulling the newest images")
		err := a.run(ctx, logf, nil, a.composeArgs(start.App, d.composeJSON, "--progress", "plain", "pull")...)
		if err != nil {
			return fmt.Errorf("pull: %w", err)
		}
	}
	if pull {
		logf("pulling %s", start.Image)
		err := a.run(ctx, logf, nil, a.composeArgs(start.App, d.composeJSON, "--progress", "plain", "pull", detected.Service)...)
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
	if !builds(d.config) {
		return nil
	}
	logf("building")
	err := a.run(ctx, logf, nil, a.composeArgs(start.App, d.composeJSON, "--progress", "plain", "build")...)
	if err != nil {
		return fmt.Errorf("build: %w", err)
	}
	return nil
}

func (a *apps) startDeploy(ctx context.Context, b *backups, d *deployRun) error {
	start := d.start
	previous, err := a.currentDeploy(start.App)
	if err != nil {
		return err
	}
	restart := !hasSource(start) && start.Image == "" && start.FromNumber == 0
	if previous > 0 && !restart && !start.NoBackup {
		if err := a.backupDataBefore(ctx, b, d); err != nil {
			return err
		}
	}
	oldID, reason, swap := a.canSwap(ctx, d, previous, restart)
	d.logf("starting")
	err = a.change(start.App, func(state *App) error {
		state.Stopped = false
		return nil
	})
	if err != nil {
		return err
	}
	if swap {
		return a.swapStart(ctx, d, oldID)
	}
	if reason != "" {
		d.logf("restarting in place: %s", reason)
	}
	if err := a.start(ctx, start.App, d.composeJSON, d.detected, restart, d.logf); err != nil {
		return a.startPreviousAgain(ctx, d, previous, err)
	}
	return a.markDeployLive(ctx, start.App, start.Number, d.detected)
}

func (a *apps) markDeployLive(ctx context.Context, app string, number int, detected protocol.Detected) error {
	prev, err := a.load(app)
	if err != nil {
		return err
	}
	containers := a.liveContainers(ctx, app, detected, prev.Containers)
	err = a.change(app, func(state *App) error {
		state.Current = number
		state.Containers = containers
		state.NeedsRestart = false
		state.PendingChanges = nil
		state.PendingCount = 0
		return nil
	})
	if err != nil {
		return err
	}
	if err := a.connectProxy(ctx); err != nil {
		return fmt.Errorf("connect the proxy: %w", err)
	}
	if err := a.writeRoutes(app); err != nil {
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

func (a *apps) backupDataBefore(ctx context.Context, b *backups, d *deployRun) error {
	start := d.start
	list, err := b.backupBefore(ctx, start.App)
	switch {
	case err != nil && start.FromNumber > 0:
		d.logf("the backup before this rollback failed: %s. It goes on without it", err)
	case err != nil:
		return fmt.Errorf("the backup before this deploy failed: %w. Deploy anyway: %s --no-backup", err, deployAgain(start))
	case len(list) > 0:
		d.record.Backups = list
		d.logf("backed up the data before v%d: %s", start.Number, strings.Join(list, ", "))
	}
	return nil
}

func (a *apps) startPreviousAgain(ctx context.Context, d *deployRun, previous int, startErr error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	defer cancel()
	start := d.start
	stop := func() { _ = a.compose(ctx, start.App, d.composeJSON, d.logf, "stop") }
	if previous <= 0 {
		stop()
		return startErr
	}
	d.logf("starting v%d again", previous)
	previousFile := filepath.Join(a.deployDir(start.App, previous), "compose.json")
	live := a.live(start.App)
	rollbackErr := a.upApp(ctx, start.App, previousFile, live, d.logf, "up", "-d", "--remove-orphans")
	if err := a.connectProxy(ctx); err != nil {
		d.logf("connect the proxy: %s", err)
	}
	if rollbackErr != nil {
		stop()
		return errors.Join(startErr, fmt.Errorf("v%d did not start again either: %w", previous, rollbackErr))
	}
	if err := a.syncLiveContainers(ctx, start.App, live); err != nil {
		d.logf("note running containers: %s", err)
	}
	if err := a.writeRoutes(start.App); err != nil {
		d.logf("write the routes of the proxy: %s", err)
	}
	return fmt.Errorf("%w; v%d is running again", startErr, previous)
}

func (a *apps) afterStart(ctx context.Context, d *deployRun) {
	databases, noBackup, err := a.scanDatabases(ctx, d.composeJSON)
	if err != nil {
		d.logf("scan for databases: %s", err)
	} else {
		d.detected.Databases = databases
		d.detected.NoBackup = noBackup
		writeErr := changeDeploy(d.dir, func(r *deployJSON) { r.Detected = d.detected })
		if writeErr != nil {
			d.logf("write down the databases: %s", writeErr)
		}
	}
	logDatabases(d.detected, d.logf)
	a.prune(d.start.App)
	a.cleanup(ctx, d.start.App)
	if len(d.removedNetworks) > 0 {
		if unlock, err := fileLock(a.networksLockFile()); err == nil {
			a.pruneLocked(ctx, d.removedNetworks)
			unlock()
		}
	}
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
	if a.serviceHasHealthcheck(ctx, app, composeJSON, detected.Service) {
		return nil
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

func (a *apps) serviceHasHealthcheck(ctx context.Context, app, composeJSON, service string) bool {
	ids, err := a.output(ctx, "docker", a.composeArgs(app, composeJSON, "ps", "--status", "running", "-q", service)...)
	if err != nil {
		return false
	}
	containers := strings.Fields(ids)
	if len(containers) == 0 {
		return false
	}
	out, err := a.output(ctx, "docker", "inspect", "-f", "{{if .State.Health}}yes{{else}}no{{end}}", containers[0])
	return err == nil && strings.TrimSpace(out) == "yes"
}

func (a *apps) serviceState(ctx context.Context, app, composeJSON, service string) (bool, string) {
	ids, err := a.output(ctx, "docker", a.composeArgs(app, composeJSON, "ps", "--status", "running", "-q", service)...)
	ids = strings.TrimSpace(ids)
	running := err == nil && ids != ""
	return running, a.restartCount(ctx, app, composeJSON, service) + " " + ids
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
	return a.stableWithin(ctx, startWindow, state)
}

func (a *apps) stableWithin(ctx context.Context, readyWindow time.Duration, state func() (bool, string)) (bool, error) {
	readyDeadline := time.Now().Add(readyWindow)
	var since time.Time
	last := ""
	for {
		up, print := state()
		reset := !up || since.IsZero() || print != last
		if reset && time.Now().After(readyDeadline) {
			return false, nil
		}
		switch {
		case !up:
			since = time.Time{}
		case reset:
			since = time.Now()
		case time.Since(since) >= stableFor:
			return true, nil
		}
		last = print
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(stableTick):
		}
	}
}

func (a *apps) pinImages(ctx context.Context, d *deployRun) error {
	app := d.start.App
	config, err := readJSON(d.composeJSON)
	if err != nil {
		return err
	}
	services, _ := config["services"].(map[string]any)
	base, _ := d.config["services"].(map[string]any)
	pin, pull := a.imagesToPin(ctx, app, services, base, d.start.Pull)
	if len(pin) == 0 {
		return nil
	}
	if len(pull) > 0 {
		d.logf("pulling the images of %s", strings.Join(pull, ", "))
		if err := a.compose(ctx, app, d.composeJSON, d.logf, append([]string{"pull"}, pull...)...); err != nil {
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
	return os.WriteFile(d.composeJSON, body, 0o600)
}

func (a *apps) imagesToPin(ctx context.Context, app string, services, base map[string]any, pulled bool) (pin, pull []string) {
	for _, name := range slices.Sorted(maps.Keys(services)) {
		service, _ := services[name].(map[string]any)
		built, _ := base[name].(map[string]any)
		image, _ := service["image"].(string)
		if image == "" || built["build"] != nil || isPinnedImage(app, image) {
			continue
		}
		pin = append(pin, name)
		_, err := a.output(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", "--", image)
		if err != nil || (service["pull_policy"] == "always" && !pulled) {
			pull = append(pull, name)
		}
	}
	return pin, pull
}

var imagePattern = regexp.MustCompile(`"image": "([^"]+)"`)

func (a *apps) prune(app string) {
	a.rememberImages(app)
	entries, _ := os.ReadDir(a.deploysDir(app))
	current := a.current(app)
	deploys := []protocol.Deploy{}
	failed := []int{}
	for _, entry := range entries {
		number, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		r, _ := readDeploy(a.deployDir(app, number))
		if r.Kind == kindFailed && number != current {
			failed = append(failed, number)
			deploys = append(deploys, protocol.Deploy{Number: number})
			continue
		}
		deploys = append(deploys, protocol.Deploy{Number: number, Build: r.Kind == kindBuild})
	}
	kept := protocol.KeptDeploys(deploys, current)
	named := a.sourcesNamed(app, kept)
	for _, number := range named {
		kept[number] = true
	}
	for _, number := range failed {
		if kept[number] && !slices.Contains(named, number) {
			a.keepRecordOnly(app, number)
		}
	}
	for _, deploy := range deploys {
		if !kept[deploy.Number] {
			_ = os.RemoveAll(a.deployDir(app, deploy.Number))
		}
	}
}

func (a *apps) sourcesNamed(app string, numbers map[int]bool) []int {
	pattern := regexp.MustCompile(regexp.QuoteMeta(a.deploysDir(app)+"/") + `([0-9]+)/src[/"]`)
	found := []int{}
	for number := range numbers {
		found = append(found, sourcesNamedInDeploy(a.deployDir(app, number), pattern)...)
	}
	return found
}

func sourcesNamedInDeploy(deployDir string, pattern *regexp.Regexp) []int {
	var found []int
	for _, name := range []string{"compose.json", "base.json"} {
		body, _ := os.ReadFile(filepath.Join(deployDir, name))
		for _, match := range pattern.FindAllStringSubmatch(string(body), -1) {
			source, _ := strconv.Atoi(match[1])
			found = append(found, source)
		}
	}
	return found
}

const (
	kindBuild  = "build"
	kindApply  = "apply"
	kindFailed = "failed"
)

func (a *apps) markFailed(app string, number int) {
	dir := a.deployDir(app, number)
	if _, err := os.Stat(dir); err != nil || number == a.current(app) {
		return
	}
	_ = changeDeploy(dir, func(r *deployJSON) { r.Kind = kindFailed })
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
