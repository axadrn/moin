package daemon

import (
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
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

const (
	watchEvery    = time.Minute
	crashWindow   = 10
	crashRestarts = 3
	diskFull      = 90
	diskFine      = 85
	checkLate     = 2 * day
)

type watch struct {
	apps     *apps
	backups  *backups
	open     map[string]alert.Message
	restarts map[string][]int
}

type watchState struct {
	Open     map[string]alert.Message `json:"open"`
	Restarts map[string][]int         `json:"restarts"`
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
	err = db.QueryRow(`SELECT restarts FROM watch`).Scan(&restarts)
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
	state := watchState{Open: w.open, Restarts: w.restarts}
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
	_, err := tx.Exec(`INSERT INTO watch (restarts) VALUES (?)`, string(restarts))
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
		slog.Warn("could not inspect containers", "error", containersErr)
		w.keepOpenCrashes(problems)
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

var shownByDatabase = []string{"backup", "bucket", "check"}

func event(key string) string {
	kind, _, _ := strings.Cut(key, "/")
	return kind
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
