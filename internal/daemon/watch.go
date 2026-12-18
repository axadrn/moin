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

const (
	watchEvery    = time.Minute
	crashWindow   = 10
	crashRestarts = 3
	diskFull      = 90
	diskFine      = 85
	watcherMisses = 5
	checkLate     = 2 * day
	cloudLate     = day
)

type watch struct {
	apps     *apps
	open     map[string]alert.Message
	restarts map[string][]int
	missed   int
	saved    []byte
}

type watchState struct {
	Open     map[string]alert.Message `json:"open"`
	Restarts map[string][]int         `json:"restarts"`
	Missed   int                      `json:"missed"`
}

func newWatch(a *apps) *watch {
	w := &watch{apps: a, open: map[string]alert.Message{}, restarts: map[string][]int{}}
	if err := w.read(); err != nil {
		slog.Error("read the open alerts", "error", err)
	}
	return w
}

func (w *watch) stateDir() string { return filepath.Dir(w.apps.dir) }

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
	if _, _, err := loadSecurity(filepath.Dir(w.apps.dir)); err != nil && mistake == nil {
		problems["security"] = alert.Message{Server: config.Name, Title: "what is closed cannot be read", Text: err.Error() + ". Nothing closes or opens until it is fixed."}
	}
	maps.Copy(problems, tailnetAlerts(ctx, filepath.Dir(w.apps.dir), config.Name))
	w.report(ctx, config, containers, statuses, problems)
	w.alert(ctx, config, problems)
	w.save()
}

type appContainers struct {
	running  bool
	restarts int
}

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

func (w *watch) newReport(ctx context.Context, config Config, containers map[string]appContainers, statuses map[string][]protocol.DatabaseBackup, problems map[string]alert.Message) report.Report {
	r := report.Report{Server: config.Name, Version: build.Version, EverySeconds: int(watchEvery.Seconds()), Apps: []report.App{}}
	r.Knocks = knocksReport(filepath.Dir(w.apps.dir))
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

func (w *watch) send(ctx context.Context, config Config, watcher Watcher) error {
	containers := w.apps.containers(ctx)
	statuses := w.apps.backups.statuses(ctx)
	r := w.newReport(ctx, config, containers, statuses, w.problems(config, containers, statuses))
	return report.Send(ctx, watcher.URL, watcher.Token, r)
}

func (w *watch) reportApp(app string, containers appContainers, statuses []protocol.DatabaseBackup) report.App {
	detected := w.apps.live(app)
	a := report.App{Name: app, Release: w.apps.current(app), Running: containers.running, Domains: w.apps.reachable(detected), Databases: []report.Database{}}
	a.Stopped = !a.Running && w.apps.stoppedOnPurpose(app)
	for _, status := range statuses {
		a.Databases = append(a.Databases, reportDatabase(status))
	}
	return a
}

var shownByDatabase = []string{"backup", "bucket", "check", "cloud-copy", "watchers"}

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

func event(key string) string {
	kind, _, _ := strings.Cut(key, "/")
	return kind
}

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

func (w *watch) problems(config Config, containers map[string]appContainers, statuses map[string][]protocol.DatabaseBackup) map[string]alert.Message {
	problems := map[string]alert.Message{}
	add := func(key, app, title, text string) {
		problems[key] = alert.Message{Server: config.Name, App: app, Title: title, Text: text}
	}
	noBucket := noBucket(config.Name).Error()
	for app, databases := range statuses {
		for _, status := range databases {
			switch {
			case status.Error == "" || status.Error == noBucket:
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

func (w *watch) crashing(app string, restarts int) bool {
	seen := append(w.restarts[app], restarts)
	if len(seen) > crashWindow {
		seen = seen[len(seen)-crashWindow:]
	}
	w.restarts[app] = seen
	since := max(restarts-slices.Min(seen), 0)
	if _, open := w.open["crash/"+app]; open {
		return since > 0
	}
	return since >= crashRestarts
}

func (w *watch) diskFull(percent int) bool {
	if _, open := w.open["disk"]; open {
		return percent >= diskFine
	}
	return percent >= diskFull
}

func diskPercent(dir string) int {
	var stat syscall.Statfs_t
	if syscall.Statfs(dir, &stat) != nil || stat.Blocks == 0 {
		return 0
	}
	return int(100 * (stat.Blocks - stat.Bavail) / stat.Blocks)
}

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
