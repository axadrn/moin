package daemon

import (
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
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/report"
	"github.com/axadrn/moin/protocol"
)

const (
	watchEvery    = time.Minute
	crashWindow   = 10
	crashRestarts = 3
	diskFull      = 90
	diskFine      = 85
	cloudMisses   = 5
	checkLate     = 2 * day
	cloudLate     = day
)

type watch struct {
	apps     *apps
	backups  *backups
	open     map[string]alert.Message
	restarts map[string][]int
	missed   int
}

type watchState struct {
	Open     map[string]alert.Message `json:"open"`
	Restarts map[string][]int         `json:"restarts"`
	Missed   int                      `json:"missed"`
}

func newWatch(a *apps, b *backups) *watch {
	w := &watch{apps: a, backups: b, open: map[string]alert.Message{}, restarts: map[string][]int{}}
	if err := w.read(); err != nil {
		slog.Error("read the open problems", "error", err)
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
	rows, err := db.Query(`SELECT key, event, server, app, title, text, ok FROM problems`)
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
	if err := changeState(w.stateDir(), func(tx *sql.Tx) error { return insertWatch(tx, state) }); err != nil {
		slog.Error("write down the open problems", "error", err)
	}
}

func insertWatch(tx *sql.Tx, state watchState) error {
	if _, err := tx.Exec(`DELETE FROM problems`); err != nil {
		return err
	}
	for key, message := range state.Open {
		_, err := tx.Exec(`INSERT INTO problems (key, event, server, app, title, text, ok) VALUES (?, ?, ?, ?, ?, ?, ?)`,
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
	config, mistake := w.backups.configNow()
	w.apps.recoverDeploys(ctx)
	containers, containersErr := w.apps.containers(ctx)
	statuses := w.backups.statuses(ctx)
	problems := w.problems(config, containers, statuses)
	if mistake != nil {
		slog.Error("the config has a mistake: the last good one keeps working", "error", mistake)
		problems["config"] = alert.Message{Server: config.Name, Title: "the config has a mistake", Text: mistake.Error() + ". Nothing changed: the last good config keeps working."}
	}
	if _, _, err := loadSecurity(); err != nil && mistake == nil {
		problems["security"] = alert.Message{Server: config.Name, Title: "what is closed cannot be read", Text: err.Error() + ". Nothing closes or opens until it is fixed."}
	}
	maps.Copy(problems, tailnetProblems(ctx, config.Name))
	maps.Copy(problems, w.apps.certificateProblems(ctx, config.Name))
	if containersErr != nil {
		slog.Warn("could not inspect containers; skipping report", "error", containersErr)
		w.keepOpenCrashes(problems)
	} else {
		w.report(ctx, config, containers, statuses, problems)
	}
	w.alert(ctx, config, problems)
	w.save()
}

func (w *watch) keepOpenCrashes(problems map[string]alert.Message) {
	for key, message := range w.open {
		if event(key) == "crash" {
			problems[key] = message
		}
	}
}

type appContainers struct {
	running  bool
	restarts int
}

func (a *apps) containers(ctx context.Context) (map[string]appContainers, error) {
	var err error
	for range 2 {
		var found map[string]appContainers
		found, err = a.inspectContainers(ctx)
		if err == nil || ctx.Err() != nil {
			return found, err
		}
	}
	return nil, err
}

func (a *apps) inspectContainers(ctx context.Context) (map[string]appContainers, error) {
	found := map[string]appContainers{}
	ids, err := a.output(ctx, "docker", "ps", "-aq", "--filter", "label=com.docker.compose.project")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ids) == "" {
		return found, nil
	}
	format := `{{index .Config.Labels "com.docker.compose.project"}} {{.State.Status}} {{.State.ExitCode}} {{.RestartCount}}`
	out, err := a.output(ctx, "docker", append([]string{"inspect", "-f", format}, strings.Fields(ids)...)...)
	if err != nil {
		return nil, err
	}
	apps := map[string]bool{}
	for _, app := range a.names() {
		apps[app] = true
	}
	for line := range strings.Lines(out) {
		fields := strings.Fields(line)
		if len(fields) != 4 || !apps[fields[0]] {
			continue
		}
		app := fields[0]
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
	return found, nil
}

func (w *watch) report(ctx context.Context, config Config, containers map[string]appContainers, statuses map[string][]protocol.DatabaseBackup, problems map[string]alert.Message) {
	cloud := config.Cloud
	if cloud == nil {
		w.missed = 0
		return
	}
	r := w.newReport(ctx, config, containers, statuses, problems)
	if err := report.Send(ctx, cloud.URL, cloud.Token, r); err != nil {
		slog.Warn(build.Name+" cloud did not take the report", "error", err)
		w.missed++
		return
	}
	w.missed = 0
}

func (w *watch) newReport(ctx context.Context, config Config, containers map[string]appContainers, statuses map[string][]protocol.DatabaseBackup, problems map[string]alert.Message) report.Report {
	r := report.Report{Server: config.Name, Version: build.Version, EverySeconds: int(watchEvery.Seconds()), Apps: []report.App{}}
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

const maxReportNeeds = 50

func (w *watch) reportNeeds(ctx context.Context, config Config, statuses map[string][]protocol.DatabaseBackup) []report.Need {
	if config.Name == "" {
		return nil
	}
	var needs []report.Need
	for _, need := range backupKeyNeeds(config, statuses) {
		needs = append(needs, report.Need{Text: need.Text, Command: need.Command})
	}
	if PublicSSHOnServer(ctx) {
		needs = append(needs, report.Need{
			Text:    config.Name + ": " + SSHPortOpenText(sshPorts()),
			Command: serverCommand(config.Name, "server", "secure"),
		})
	}
	needs = append(needs, w.publishedPortNeeds(ctx, config.Name)...)
	if len(needs) > maxReportNeeds {
		return needs[:maxReportNeeds]
	}
	return needs
}

func (w *watch) publishedPortNeeds(ctx context.Context, server string) []report.Need {
	var needs []report.Need
	published := w.apps.published(ctx)
	for _, app := range w.apps.names() {
		if w.apps.current(app) == 0 {
			continue
		}
		for _, port := range published[app] {
			needs = append(needs, report.Need{
				Text:    app + ": " + port.Text(),
				Command: serverCommand(server, "server", "secure"),
			})
		}
	}
	return needs
}

func (w *watch) send(ctx context.Context, config Config, cloud Cloud) error {
	containers, err := w.apps.containers(ctx)
	if err != nil {
		return err
	}
	statuses := w.backups.statuses(ctx)
	r := w.newReport(ctx, config, containers, statuses, w.problems(config, containers, statuses))
	return report.Send(ctx, cloud.URL, cloud.Token, r)
}

func (w *watch) reportApp(app string, containers appContainers, statuses []protocol.DatabaseBackup) report.App {
	detected := w.apps.live(app)
	number := w.apps.current(app)
	a := report.App{Name: app, Deploy: number, Running: containers.running, Origin: w.apps.appOrigin(app, w.apps.record(app, number)), Domains: w.apps.reachable(detected), Databases: []report.Database{}}
	a.Stopped = !a.Running && w.apps.stoppedOnPurpose(app)
	for _, status := range statuses {
		a.Databases = append(a.Databases, reportDatabase(status))
	}
	return a
}

var shownByDatabase = []string{"backup", "bucket", "check", "cloud-backup", "cloud"}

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
	if status.BackedUpAt != nil {
		d.LastBackup = *status.BackedUpAt
	}
	if status.CheckedAt != nil {
		d.LastCheck = *status.CheckedAt
		d.CheckOK = status.CheckError == ""
	}
	d.CheckedBackup, _ = protocol.BackupTime(status.CheckedBackup)
	for _, c := range status.Checks {
		backupAt, _ := protocol.BackupTime(c.Backup)
		d.Checks = append(d.Checks, report.Check{
			At:     c.At,
			OK:     c.Error == "",
			Backup: backupAt,
			Error:  c.Error,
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
	noBucketText := noBucket(config.Name).Error()
	for app, databases := range statuses {
		addDatabaseProblems(add, app, noBucketText, config.Bucket != nil, databases)
	}
	for app, state := range containers {
		if w.apps.stoppedOnPurpose(app) {
			delete(w.restarts, app)
			continue
		}
		if w.crashing(app, state.restarts) {
			add("crash/"+app, app, app+" keeps crashing", fmt.Sprintf("Its containers restarted %d times. See why: %s", state.restarts, appCommand(app, "app", "logs")))
		}
	}
	if percent := diskPercent(w.apps.dir); w.diskFull(percent) {
		add("disk", "", fmt.Sprintf("the disk is %d%% full", percent), "Backups and deploys stop when it is full.")
	}
	if w.missed >= cloudMisses {
		add("cloud", "", build.Name+" cloud is not reachable", fmt.Sprintf("The last %d reports did not reach it. Nobody notices when this server goes away.", w.missed))
	}
	return problems
}

func addDatabaseProblems(add func(key, app, title, text string), app, noBucketText string, hasBucket bool, databases []protocol.DatabaseBackup) {
	for _, status := range databases {
		switch {
		case status.Error == "" || status.Error == noBucketText:
		case status.BucketDown:
			add("bucket", "", "the bucket takes no backups", status.Error)
		default:
			add("backup/"+app+"/"+status.Database, app, fmt.Sprintf("%s: the backup of %s fails", app, status.Database), status.Error)
		}
		if status.CheckError != "" {
			add("check/"+app+"/"+status.Database, app, fmt.Sprintf("%s: the restore check of %s failed", app, status.Database), status.CheckError)
		}
		if status.CloudFailingSince != nil && time.Since(*status.CloudFailingSince) > cloudLate {
			add("cloud-backup/"+app+"/"+status.Database, app, fmt.Sprintf("%s: %s cloud took no backup of %s for a day", app, build.Name, status.Database), status.CloudError)
		}
		if status.CheckedAt != nil && hasBucket && time.Since(*status.CheckedAt) > checkLate {
			add("check-late/"+app+"/"+status.Database, app, fmt.Sprintf("%s: the restore check of %s is late", app, status.Database), "The last one ran "+human.Date(*status.CheckedAt)+". One should run every day.")
		}
	}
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
