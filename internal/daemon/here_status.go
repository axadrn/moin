package daemon

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

type Status struct {
	Name        string      `json:"name"`
	Version     string      `json:"version"`
	Apps        []AppStatus `json:"apps"`
	Watchers    []string    `json:"watchers"`
	Needs       []Need      `json:"needs,omitempty"`
	PublicSSH   bool        `json:"public_ssh"`
	Tunnel      *bool       `json:"tunnel"`
	KnocksToday int64       `json:"knocks_today"`
}

const NoWatcher = "none: nobody notices when it is gone"

type Need struct {
	Text    string `json:"text"`
	Command string `json:"command"`
	Soft    bool   `json:"soft,omitempty"`
}

type AppStatus struct {
	Name      string    `json:"name"`
	Release   int       `json:"release"`
	Running   bool      `json:"running"`
	Stopped   bool      `json:"stopped,omitempty"`
	Addresses []string  `json:"addresses"`
	Password  bool      `json:"password,omitempty"`
	Catalog   string    `json:"catalog,omitempty"`
	Version   string    `json:"version,omitempty"`
	Commit    string    `json:"commit,omitempty"`
	Folder    string    `json:"folder,omitempty"`
	Deployed  time.Time `json:"deployed,omitzero"`
	Image     string    `json:"image,omitempty"`
	Branch    string    `json:"branch,omitempty"`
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
			needs = append(needs, Need{Text: app.Name + " crashed. Its logs say why.", Command: build.Name + " logs --app " + app.Name + " --server " + server})
		}
	}
	needs = append(needs, s.Needs...)
	if s.PublicSSH {
		needs = append(needs, Need{Text: server + ": port 22 is open to the internet.", Command: build.Name + " secure --server " + server})
	}
	return needs
}

func StatusHere(ctx context.Context, dir string) Status {
	a := newApps(dir)
	status := Status{Version: build.Version, Apps: []AppStatus{}, Watchers: []string{}}
	if watchers, err := WatchersHere(); err == nil && watchers != nil {
		status.Watchers = watchers
	}
	status.PublicSSH = PublicSSHHere(ctx, dir)
	if closed, _, err := loadSecurity(dir); err == nil {
		tunnel := closed.TunnelToken != ""
		status.Tunnel = &tunnel
	}
	status.KnocksToday = knocksToday(dir)
	config, err := readConfig()
	status.Name = config.Name
	config = named(config)
	known := err == nil
	if known {
		statuses := a.backups.statuses(ctx)
		status.Needs = append(backupKeyNeeds(config, statuses), backupNeeds(config, statuses)...)
		status.Needs = append(status.Needs, tailnetStatusNeeds(ctx, dir, config.Name)...)
		status.Needs = append(status.Needs, bucketNeeds(config)...)
	}
	published := a.published(ctx)
	for _, app := range a.names() {
		release := a.current(app)
		if release == 0 {
			continue
		}
		detected := a.live(app)
		record := a.record(app, release)
		entry := AppStatus{
			Name:      app,
			Release:   release,
			Running:   a.running(ctx, app),
			Addresses: a.addresses(detected),
			Password:  a.hasPassword(app),
			Catalog:   record.Catalog,
			Commit:    record.Commit,
			Folder:    record.Folder,
			Deployed:  record.At,
			Image:     record.Image,
		}
		if f, ok := a.following(app); ok {
			entry.Branch = f.Branch
		}
		entry.Stopped = !entry.Running && a.stoppedOnPurpose(app)
		for _, port := range published[app] {
			if known {
				status.Needs = append(status.Needs, Need{Text: app + ": " + port.Text(), Command: serverCommand(config.Name, "secure")})
			}
		}
		if entry.Catalog != "" {
			env, _ := a.env(app)
			entry.Version = env[catalog.VersionVar]
		}
		status.Apps = append(status.Apps, entry)
	}
	return status
}

func backupKeyNeeds(config Config, statuses map[string][]protocol.DatabaseBackup) []Need {
	copied := false
	for _, databases := range statuses {
		copied = copied || slices.ContainsFunc(databases, func(database protocol.DatabaseBackup) bool { return database.CopiedAt != nil })
	}
	switch {
	case config.Bucket == nil && !copied:
		return nil
	case config.BackupKey == nil:
		return []Need{{Text: config.Name + ": no backup key of yours. When the server is gone, nobody can read its copies.", Command: serverCommand(config.Name, "backups", "set", "--new-key")}}
	case !config.BackupKey.Confirmed:
		return []Need{{Text: config.Name + ": your backup key is not confirmed. Without it nobody can read the copies when the server is gone.", Command: serverCommand(config.Name, "backups", "confirm")}}
	}
	return nil
}

func bucketNeeds(config Config) []Need {
	if config.Bucket == nil || config.Bucket.Locked {
		return nil
	}
	return []Need{{Text: config.Name + ": the bucket is not locked. A hacked server could delete its copies.", Command: serverCommand(config.Name, "backups"), Soft: true}}
}

func backupNeeds(config Config, statuses map[string][]protocol.DatabaseBackup) []Need {
	var needs []Need
	for _, app := range slices.Sorted(maps.Keys(statuses)) {
		databases := statuses[app]
		if len(databases) == 0 {
			continue
		}
		copied := slices.ContainsFunc(databases, func(database protocol.DatabaseBackup) bool { return database.CopiedAt != nil })
		if config.Bucket == nil && !copied {
			needs = append(needs, Need{Text: app + ": no backup yet.", Command: serverCommand(config.Name, "backups", "set", "--bucket", "<name>")})
			continue
		}
		for _, database := range databases {
			if database.CheckError == "" {
				continue
			}
			what := "today's backup"
			if len(databases) > 1 {
				what += " of " + database.Database
			}
			proven := "Last proven copy: none yet."
			if at, ok := protocol.CopyTime(database.CheckedCopy); ok {
				proven = "Last proven copy: " + at.UTC().Format("Jan 2 15:04 UTC") + "."
			}
			needs = append(needs, Need{Text: app + ": " + what + " is not proven. " + proven, Command: build.Name + " backups --app " + app + " --server " + config.Name})
		}
	}
	return needs
}

func (a *apps) running(ctx context.Context, app string) bool {
	ids, err := a.output(ctx, "docker", "compose", "-p", a.projectOf(app), "ps", "--status", "running", "--quiet")
	return err == nil && strings.TrimSpace(ids) != ""
}
