package daemon

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/protocol"
)

// Every minute the daemon looks at its server, tells the watchers what it
// sees (a report) and alerts what is wrong: a backup that fails, a copy
// that did not restore, an app that keeps crashing, a disk that is almost
// full, a bucket that is away, a mistake in the config, and watchers it
// cannot reach. Each problem alerts once when it starts and once when it
// is over.

const (
	watchEvery = time.Minute
	// An app keeps crashing when its containers restarted crashRestarts
	// times within the last crashWindow looks.
	crashWindow   = 10
	crashRestarts = 3
	// The disk is almost full from diskFull percent on, and fine again
	// under diskFine.
	diskFull = 90
	diskFine = 85
	// watcherMisses is how many reports in a row no watcher took before
	// that is a problem.
	watcherMisses = 5
	// checkLate is how old the newest daily check may get before that is
	// a problem of its own: something keeps the checks from running.
	checkLate = 2 * day
	// cloudLate is how long the watchers that take copies may take none
	// of a server with a bucket before that is a problem: the copies in
	// the bucket are there.
	cloudLate = day
)

// watch is the daemon's look at its server, once a minute.
type watch struct {
	apps *apps
	// open are the problems that alerted and are not over, by their key,
	// with the alert. They are written down, so a restart alerts nothing
	// twice.
	open map[string]alert.Message
	// restarts are the restart counts of each app at the last looks.
	restarts map[string][]int
	// missed counts the reports in a row that no watcher took.
	missed int
	// saved is what is written down now, so only a change is written.
	saved []byte
}

// watchState is what a watch writes down in state.db: the open problems,
// and what it counts to tell that one goes on. A daemon that starts again
// alerts nothing twice and calls nothing over that is not.
type watchState struct {
	Open     map[string]alert.Message `json:"open"`
	Restarts map[string][]int         `json:"restarts"`
	Missed   int                      `json:"missed"`
}

// newWatch reads what an earlier daemon wrote down.
func newWatch(a *apps) *watch {
	w := &watch{apps: a, open: map[string]alert.Message{}, restarts: map[string][]int{}}
	if err := w.read(); err != nil {
		slog.Error("read the open alerts", "error", err)
	}
	return w
}

// stateDir is the daemon's folder, with state.db.
func (w *watch) stateDir() string { return filepath.Dir(w.apps.dir) }

// read reads the open alerts and the counts from state.db.
func (w *watch) read() error {
	db, err := openState(w.stateDir())
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT key, event, server, app, title, text, ok FROM alerts`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var message alert.Message
		if err := rows.Scan(&key, &message.Event, &message.Server, &message.App, &message.Title, &message.Text, &message.OK); err != nil {
			return err
		}
		w.open[key] = message
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var restarts string
	err = db.QueryRow(`SELECT restarts, missed FROM watch`).Scan(&restarts, &w.missed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(restarts), &w.restarts); err != nil || w.restarts == nil {
		w.restarts = map[string][]int{}
		return err
	}
	return nil
}

// save writes down what the watch knows, when it changed.
func (w *watch) save() {
	state := watchState{Open: w.open, Restarts: w.restarts, Missed: w.missed}
	body, _ := json.Marshal(state)
	if bytes.Equal(body, w.saved) {
		return
	}
	err := changeState(w.stateDir(), func(tx *sql.Tx) error { return insertWatch(tx, state) })
	if err != nil {
		slog.Error("write down the open alerts", "error", err)
		return
	}
	w.saved = body
}

// insertWatch puts state into the tables alerts and watch, in place of
// what was there.
func insertWatch(tx *sql.Tx, state watchState) error {
	if _, err := tx.Exec(`DELETE FROM alerts`); err != nil {
		return err
	}
	for key, message := range state.Open {
		_, err := tx.Exec(`INSERT INTO alerts (key, event, server, app, title, text, ok) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			key, message.Event, message.Server, message.App, message.Title, message.Text, message.OK)
		if err != nil {
			return err
		}
	}
	restarts, _ := json.Marshal(state.Restarts)
	if _, err := tx.Exec(`DELETE FROM watch`); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO watch (restarts, missed) VALUES (?, ?)`, string(restarts), state.Missed)
	return err
}

// loop looks at the server every minute until ctx ends.
func (w *watch) loop(ctx context.Context) {
	ticker := time.NewTicker(watchEvery)
	defer ticker.Stop()
	for {
		w.look(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// look is one round: end what stopped deploys left, report, alert. A
// config with a mistake is a problem of its own, and the last good one
// keeps everything working.
func (w *watch) look(ctx context.Context) {
	config, mistake := w.apps.backups.configNow()
	w.apps.recoverDeploys(ctx)
	containers := w.apps.containers(ctx)
	statuses := w.apps.backups.statuses(ctx)
	problems := w.problems(config, containers, statuses)
	if mistake != nil {
		slog.Error("the config has a mistake: the last good one keeps working", "error", mistake)
		problems["config"] = alert.Message{Server: config.Name, Title: "the config has a mistake", Text: mistake.Error() + ". Nothing changed: the last good config keeps working."}
	}
	// What is closed sits in the config too, or in an older moin's
	// server.json that could not move.
	if _, _, err := loadSecurity(filepath.Dir(w.apps.dir)); err != nil && mistake == nil {
		problems["security"] = alert.Message{Server: config.Name, Title: "what is closed cannot be read", Text: err.Error() + ". Nothing closes or opens until it is fixed."}
	}
	maps.Copy(problems, tailnetAlerts(ctx, filepath.Dir(w.apps.dir), config.Name))
	w.report(ctx, config, containers, statuses, problems)
	w.alert(ctx, config, problems)
	w.save()
}

// appContainers is what the containers of one app do now.
type appContainers struct {
	// running is false when one stopped that should run.
	running bool
	// restarts is how often Docker started them again, all together.
	restarts int
}

// containers looks at the containers of every app, by app.
func (a *apps) containers(ctx context.Context) map[string]appContainers {
	found := map[string]appContainers{}
	ids, err := a.output(ctx, "docker", "ps", "-aq", "--filter", "label=com.docker.compose.project")
	if err != nil || strings.TrimSpace(ids) == "" {
		return found
	}
	format := `{{index .Config.Labels "com.docker.compose.project"}} {{.State.Status}} {{.State.ExitCode}} {{.RestartCount}}`
	out, _ := a.output(ctx, "docker", append([]string{"inspect", "-f", format}, strings.Fields(ids)...)...)
	apps := map[string]string{}
	for _, app := range a.names() {
		apps[a.projectOf(app)] = app
	}
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) != 4 || apps[fields[0]] == "" {
			continue
		}
		app := apps[fields[0]]
		state, seen := found[app]
		if !seen {
			state.running = true
		}
		// A container that ended well, like a migration, is fine.
		endedWell := fields[1] == "exited" && fields[2] == "0"
		if fields[1] != "running" && !endedWell {
			state.running = false
		}
		restarts, _ := strconv.Atoi(fields[3])
		state.restarts += restarts
		found[app] = state
	}
	return found
}

// report tells every watcher how the server stands, its problems too,
// and counts the rounds in which none of them took it.
func (w *watch) report(ctx context.Context, config Config, containers map[string]appContainers, statuses map[string][]protocol.DatabaseBackup, problems map[string]alert.Message) {
	if len(config.Watchers) == 0 {
		w.missed = 0
		return
	}
	r := w.newReport(ctx, config, containers, statuses, problems)
	reached := false
	for _, watcher := range config.Watchers {
		err := report.Send(ctx, watcher.URL, watcher.Token, r)
		if err != nil {
			slog.Warn("a watcher did not take the report", "error", err)
			continue
		}
		reached = true
	}
	if reached {
		w.missed = 0
		return
	}
	w.missed++
}

// newReport is how the server stands, for its watchers.
func (w *watch) newReport(ctx context.Context, config Config, containers map[string]appContainers, statuses map[string][]protocol.DatabaseBackup, problems map[string]alert.Message) report.Report {
	r := report.Report{Server: config.Name, Version: build.Version, EverySeconds: int(watchEvery.Seconds()), Apps: []report.App{}}
	r.Knocks = knocksReport(filepath.Dir(w.apps.dir))
	// The watchers alert where the server does, when it no longer can.
	r.Alerts = config.Alerts
	r.Problems = reportProblems(problems)
	r.Needs = w.reportNeeds(ctx, config, statuses)
	for _, app := range w.apps.names() {
		if w.apps.current(app) == 0 {
			continue
		}
		r.Apps = append(r.Apps, w.reportApp(app, containers[app], statuses[app]))
	}
	return r
}

// reportNeeds are the server-level needs that the CLI and TUI also show
// under "Needs you", beyond alerts and per-database errors: an unconfirmed
// or missing backup key, public SSH, and ports published past the proxy.
func (w *watch) reportNeeds(ctx context.Context, config Config, statuses map[string][]protocol.DatabaseBackup) []report.Need {
	if config.Name == "" {
		return nil
	}
	var needs []report.Need
	for _, need := range backupKeyNeeds(config, statuses) {
		needs = append(needs, report.Need{Text: need.Text, Command: need.Command})
	}
	if PublicSSHHere(ctx, filepath.Dir(w.apps.dir)) {
		needs = append(needs, report.Need{
			Text:    config.Name + ": port 22 is open to the internet.",
			Command: serverCommand(config.Name, "secure"),
		})
	}
	published := w.apps.published(ctx)
	for _, app := range w.apps.names() {
		if w.apps.current(app) == 0 {
			continue
		}
		for _, port := range published[app] {
			needs = append(needs, report.Need{
				Text:    app + ": " + port.Text(),
				Command: serverCommand(config.Name, "secure"),
			})
		}
	}
	return needs
}

// send sends one report to watcher now, the one the daemon would send.
func (w *watch) send(ctx context.Context, config Config, watcher Watcher) error {
	containers := w.apps.containers(ctx)
	statuses := w.apps.backups.statuses(ctx)
	r := w.newReport(ctx, config, containers, statuses, w.problems(config, containers, statuses))
	return report.Send(ctx, watcher.URL, watcher.Token, r)
}

// reportApp is one app in a report.
func (w *watch) reportApp(app string, containers appContainers, statuses []protocol.DatabaseBackup) report.App {
	detected := w.apps.live(app)
	a := report.App{Name: app, Release: w.apps.current(app), Running: containers.running, Domains: w.apps.reachable(detected), Databases: []report.Database{}}
	a.Stopped = !a.Running && w.apps.stoppedOnPurpose(app)
	for _, status := range statuses {
		a.Databases = append(a.Databases, reportDatabase(status))
	}
	return a
}

// shownByDatabase are the kinds of problems a report shows on the line of
// a database already, and that no watcher is reachable, which a report
// that arrives ends.
var shownByDatabase = []string{"backup", "bucket", "check", "cloud-copy", "watchers"}

// reportProblems are the titles of the problems a watcher shows as the
// server's own, sorted.
func reportProblems(problems map[string]alert.Message) []string {
	var titles []string
	for key, message := range problems {
		if !slices.Contains(shownByDatabase, event(key)) {
			titles = append(titles, message.Title)
		}
	}
	slices.Sort(titles)
	return titles
}

// event is the kind of a problem, the start of its key: "disk", "crash".
func event(key string) string {
	kind, _, _ := strings.Cut(key, "/")
	return kind
}

// reportDatabase is one database in a report.
func reportDatabase(status protocol.DatabaseBackup) report.Database {
	d := report.Database{Name: status.Database, Kind: status.Kind, Error: status.Error}
	if d.Kind == "" {
		d.Kind = "sqlite"
	}
	if status.CopiedAt != nil {
		d.LastCopy = *status.CopiedAt
	}
	if status.CheckedAt != nil {
		d.LastCheck = *status.CheckedAt
		d.CheckOK = status.CheckError == ""
	}
	d.CheckedCopy, _ = protocol.CopyTime(status.CheckedCopy)
	for _, c := range status.Checks {
		copyAt, _ := protocol.CopyTime(c.Copy)
		d.Checks = append(d.Checks, report.Check{
			At:    c.At,
			OK:    c.Error == "",
			Copy:  copyAt,
			Error: c.Error,
		})
	}
	d.Error = cmp.Or(d.Error, status.CheckError, status.CloudError)
	return d
}

// problems are what is wrong on the server now, by a key that stays the
// same while the problem lasts.
func (w *watch) problems(config Config, containers map[string]appContainers, statuses map[string][]protocol.DatabaseBackup) map[string]alert.Message {
	problems := map[string]alert.Message{}
	add := func(key, app, title, text string) {
		problems[key] = alert.Message{Server: config.Name, App: app, Title: title, Text: text}
	}
	noBucket := noBucket(config.Name).Error()
	for app, databases := range statuses {
		for _, status := range databases {
			switch {
			// A server without a bucket is no news: the deploy said so.
			case status.Error == "" || status.Error == noBucket:
			// A bucket that is away is one problem, not one for each database.
			case status.BucketDown:
				add("bucket", "", "the bucket takes no backups", status.Error)
			default:
				add("backup/"+app+"/"+status.Database, app, fmt.Sprintf("%s: the backup of %s fails", app, status.Database), status.Error)
			}
			if status.CheckError != "" {
				add("check/"+app+"/"+status.Database, app, fmt.Sprintf("%s: the restore check of %s failed", app, status.Database), status.CheckError)
			}
			if status.CloudFailingSince != nil && time.Since(*status.CloudFailingSince) > cloudLate {
				add("cloud-copy/"+app+"/"+status.Database, app, fmt.Sprintf("%s: no watcher took a copy of %s for a day", app, status.Database), status.CloudError)
			}
			if status.CheckedAt != nil && config.Bucket != nil && time.Since(*status.CheckedAt) > checkLate {
				add("check-late/"+app+"/"+status.Database, app, fmt.Sprintf("%s: the restore check of %s is late", app, status.Database), "The last one ran "+status.CheckedAt.UTC().Format("Jan 2 15:04 UTC")+". One should run every day.")
			}
		}
	}
	for app, state := range containers {
		// An app stopped on purpose crashes no more.
		if w.apps.stoppedOnPurpose(app) {
			delete(w.restarts, app)
			continue
		}
		if w.crashing(app, state.restarts) {
			add("crash/"+app, app, app+" keeps crashing", fmt.Sprintf("Its containers restarted %d times. See why: %s", state.restarts, appCommand(app, "logs")))
		}
	}
	if percent := diskPercent(w.apps.dir); w.diskFull(percent) {
		add("disk", "", fmt.Sprintf("the disk is %d%% full", percent), "Backups and deploys stop when it is full.")
	}
	if w.missed >= watcherMisses {
		add("watchers", "", "no watcher is reachable", fmt.Sprintf("The last %d reports reached none of them. Nobody notices when this server goes away.", w.missed))
	}
	return problems
}

// crashing notes the restarts of app and says whether it keeps crashing.
// An app that did stays a problem until a whole window passed without a
// restart.
func (w *watch) crashing(app string, restarts int) bool {
	seen := append(w.restarts[app], restarts)
	if len(seen) > crashWindow {
		seen = seen[len(seen)-crashWindow:]
	}
	w.restarts[app] = seen
	// A new container counts from zero again.
	since := max(restarts-slices.Min(seen), 0)
	if _, open := w.open["crash/"+app]; open {
		return since > 0
	}
	return since >= crashRestarts
}

// diskFull says the disk is almost full, and stays so until it has clearly
// more room again.
func (w *watch) diskFull(percent int) bool {
	if _, open := w.open["disk"]; open {
		return percent >= diskFine
	}
	return percent >= diskFull
}

// diskPercent is how full the file system of dir is, 0 when unknown.
func diskPercent(dir string) int {
	var stat syscall.Statfs_t
	if syscall.Statfs(dir, &stat) != nil || stat.Blocks == 0 {
		return 0
	}
	return int(100 * (stat.Blocks - stat.Bavail) / stat.Blocks)
}

// alert sends what is new among the problems and what is over, once each.
// A problem no destination took alerts again in the next round.
func (w *watch) alert(ctx context.Context, config Config, problems map[string]alert.Message) {
	for key, message := range problems {
		if _, open := w.open[key]; open {
			continue
		}
		message.Event = event(key)
		slog.Warn("alert", "title", message.Title, "text", message.Text)
		if sendAlert(ctx, config, message) {
			w.open[key] = message
		}
	}
	for key, message := range w.open {
		if _, still := problems[key]; still {
			continue
		}
		message.OK, message.Title, message.Text, message.Event = true, "over: "+message.Title, "", event(key)
		slog.Info("alert", "title", message.Title)
		if sendAlert(ctx, config, message) {
			delete(w.open, key)
		}
	}
}

// sendAlert sends message to every destination and says whether one took
// it. Without destinations the log is the alert.
func sendAlert(ctx context.Context, config Config, message alert.Message) bool {
	sent := len(config.Alerts) == 0
	for _, destination := range config.Alerts {
		err := alert.Send(ctx, destination, message)
		if err != nil {
			slog.Error("an alert did not go out", "kind", destination.Kind, "error", err)
			continue
		}
		sent = true
	}
	return sent
}
