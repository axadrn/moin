package daemon

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

type Status struct {
	Name      string      `json:"name"`
	Version   string      `json:"version"`
	Apps      []AppStatus `json:"apps"`
	Cloud     bool        `json:"cloud"`
	Needs     []Need      `json:"needs,omitempty"`
	PublicSSH bool        `json:"public_ssh"`
	SSHPorts  []int       `json:"ssh_ports,omitempty"`
	Tunnel    *bool       `json:"tunnel"`
}

const NoCloud = "none: nobody notices when it is gone"

type Need struct {
	Text    string `json:"text"`
	Command string `json:"command"`
	Soft    bool   `json:"soft,omitempty"`
}

type AppStatus struct {
	Name           string    `json:"name"`
	Deploy         int       `json:"deploy"`
	Running        bool      `json:"running"`
	Stopped        bool      `json:"stopped,omitempty"`
	NeedsRestart   bool      `json:"needs_restart,omitempty"`
	PendingChanges []string  `json:"pending_changes,omitempty"`
	PendingCount   int       `json:"pending_count,omitempty"`
	Addresses      []string  `json:"addresses"`
	Password       bool      `json:"password,omitempty"`
	Commit         string    `json:"commit,omitempty"`
	Folder         string    `json:"folder,omitempty"`
	Deployed       time.Time `json:"deployed,omitzero"`
	Build          string    `json:"build,omitempty"`
	BuildFile      string    `json:"build_file,omitempty"`
	Image          string    `json:"image,omitempty"`
	Volumes        []string  `json:"volumes,omitempty"`
	Repo           string    `json:"repo,omitempty"`
	Branch         string    `json:"branch,omitempty"`
	Tag            string    `json:"tag,omitempty"`
	Manifest       string    `json:"manifest,omitempty"`
	Waiting        string    `json:"waiting,omitempty"`
	Problem        string    `json:"problem,omitempty"`
	Origin         string    `json:"origin,omitempty"`
}

func PendingSummary(kinds []string, count int) string {
	if count <= 0 {
		count = len(kinds)
	}
	if count <= 0 {
		return ""
	}
	word := "changes"
	if count == 1 {
		word = "change"
	}
	if len(kinds) == 0 {
		return fmt.Sprintf("%d pending %s", count, word)
	}
	return fmt.Sprintf("%d pending %s (%s)", count, word, strings.Join(kinds, ", "))
}

func (a AppStatus) State() string {
	switch {
	case a.Running:
		return "running"
	case a.Stopped:
		return "stopped"
	}
	return "crashed"
}

func (s Status) AllNeeds(server string) []Need {
	var needs []Need
	for _, app := range s.Apps {
		if app.State() == "crashed" {
			needs = append(needs, Need{Text: app.Name + " crashed. Its logs say why.", Command: build.Name + " app logs --app " + app.Name + " --server " + server})
		}
		if need, ok := appRestartNeed(app, server); ok {
			needs = append(needs, need)
		}
	}
	needs = append(needs, s.Needs...)
	if s.PublicSSH {
		needs = append(needs, Need{Text: server + ": " + SSHPortOpenText(s.SSHPorts), Command: build.Name + " server secure --server " + server})
	}
	return needs
}

func appRestartNeed(app AppStatus, server string) (Need, bool) {
	if !app.NeedsRestart && app.PendingCount <= 0 && len(app.PendingChanges) == 0 {
		return Need{}, false
	}
	summary := PendingSummary(app.PendingChanges, app.PendingCount)
	if summary == "" {
		summary = PendingSummary([]string{"env"}, 1)
	}
	return Need{
		Text:    app.Name + " has " + summary + ". Restart to apply.",
		Command: build.Name + " app restart --app " + app.Name + " --server " + server,
		Soft:    true,
	}, true
}

func StatusOnServer(ctx context.Context, dir string) Status {
	a := newApps(dir)
	status := Status{Version: build.Version, Apps: []AppStatus{}}
	status.PublicSSH = PublicSSHOnServer(ctx)
	status.SSHPorts = sshPorts()
	if closed, _, err := loadSecurity(); err == nil {
		tunnel := closed.TunnelToken != ""
		status.Tunnel = &tunnel
	}
	config, err := readConfig()
	status.Cloud = config.Cloud != nil
	status.Name = config.Name
	config = named(config)
	known := err == nil
	if known {
		statuses := newBackups(a).statuses(ctx)
		status.Needs = append(backupKeyNeeds(config, statuses), backupNeeds(config, statuses)...)
		status.Needs = append(status.Needs, tailnetStatusNeeds(ctx, config.Name)...)
		status.Needs = append(status.Needs, bucketNeeds(config)...)
	}
	published := a.published(ctx)
	for _, app := range a.names() {
		entry, ok := a.appStatus(ctx, app)
		if !ok {
			continue
		}
		if known {
			status.Needs = append(status.Needs, publishedStatusNeeds(config.Name, app, published[app])...)
		}
		status.Apps = append(status.Apps, entry)
	}
	status.Needs = append(status.Needs, a.certificateStatusNeeds(ctx)...)
	return status
}

func publishedStatusNeeds(server, app string, ports []PublishedPort) []Need {
	needs := make([]Need, 0, len(ports))
	for _, port := range ports {
		needs = append(needs, Need{Text: app + ": " + port.Text(), Command: serverCommand(server, "server", "secure")})
	}
	return needs
}

func (a *apps) appStatus(ctx context.Context, app string) (AppStatus, bool) {
	number := a.current(app)
	if number == 0 {
		return AppStatus{}, false
	}
	detected := a.live(app)
	record := a.record(app, number)
	entry := AppStatus{
		Name:      app,
		Deploy:    number,
		Running:   a.running(ctx, app),
		Addresses: a.addresses(detected),
		Password:  a.hasPassword(app),
		Commit:    record.Commit,
		Folder:    record.Folder,
		Deployed:  record.At,
		Manifest:  detected.Manifest,
		Build:     detected.Kind,
		BuildFile: detected.File,
		Image:     detected.Image,
		Volumes:   detected.Volumes,
		Origin:    a.appOrigin(app),
	}
	if f, ok := a.following(app); ok {
		entry.Repo, entry.Branch, entry.Tag, entry.Waiting, entry.Problem = f.Repo, f.Branch, f.Tag, f.Waiting.Image, f.Problem
	}
	state, _ := a.load(app)
	entry.Stopped = !entry.Running && state.Stopped
	entry.PendingChanges = slices.Clone(state.PendingChanges)
	entry.PendingCount = state.PendingCount
	entry.NeedsRestart = state.NeedsRestart || state.PendingCount > 0 || len(state.PendingChanges) > 0
	return entry, true
}

func backupKeyNeeds(config Config, statuses map[string][]protocol.DatabaseBackup) []Need {
	backedUp := false
	for _, databases := range statuses {
		backedUp = backedUp || slices.ContainsFunc(databases, func(database protocol.DatabaseBackup) bool { return database.BackedUpAt != nil })
	}
	switch {
	case config.Bucket == nil && !backedUp:
		return nil
	case config.BackupKey == nil:
		return []Need{{Text: config.Name + ": no backup key of yours. When the server is gone, nobody can read its backups.", Command: serverCommand(config.Name, "backup", "set", "--new-key")}}
	case !config.BackupKey.Confirmed:
		return []Need{{Text: config.Name + ": your backup key is not confirmed. Without it nobody can read the backups when the server is gone.", Command: serverCommand(config.Name, "backup", "confirm")}}
	}
	return nil
}

func bucketNeeds(config Config) []Need {
	if config.Bucket == nil || config.Bucket.Locked {
		return nil
	}
	return []Need{{Text: config.Name + ": the bucket is not locked. A hacked server could delete its backups.", Command: serverCommand(config.Name, "backup"), Soft: true}}
}

func backupNeeds(config Config, statuses map[string][]protocol.DatabaseBackup) []Need {
	var needs []Need
	for _, app := range slices.Sorted(maps.Keys(statuses)) {
		databases := statuses[app]
		if len(databases) == 0 || config.backupsOff(app) {
			continue
		}
		backedUp := slices.ContainsFunc(databases, func(database protocol.DatabaseBackup) bool { return database.BackedUpAt != nil })
		if config.Bucket == nil && !backedUp {
			needs = append(needs, Need{Text: app + ": no backup yet.", Command: serverCommand(config.Name, "backup", "set", "--bucket", "<name>")})
			continue
		}
		needs = append(needs, failedCheckNeeds(config.Name, app, databases)...)
	}
	return needs
}

func failedCheckNeeds(server, app string, databases []protocol.DatabaseBackup) []Need {
	var needs []Need
	for _, database := range databases {
		if database.CheckError == "" {
			continue
		}
		what := "today's backup"
		if len(databases) > 1 {
			what += " of " + database.Database
		}
		proven := "Last proven backup: none yet."
		if at, ok := protocol.BackupTime(database.CheckedBackup); ok {
			proven = "Last proven backup: " + human.Date(at) + "."
		}
		needs = append(needs, Need{Text: app + ": " + what + " is not proven. " + proven, Command: build.Name + " backup --app " + app + " --server " + server})
	}
	return needs
}

func (a *apps) running(ctx context.Context, app string) bool {
	ids, err := a.output(ctx, "docker", "compose", "-p", app, "ps", "--status", "running", "--quiet")
	return err == nil && strings.TrimSpace(ids) != ""
}
