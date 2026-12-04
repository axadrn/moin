package daemon

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

// Status is what runs on this server, for `moin` and `moin apps` on your
// laptop.
type Status struct {
	// Name is the server's own name, "" for a server that has none yet or
	// a moin before it said it. The laptop follows it.
	Name     string      `json:"name"`
	Version  string      `json:"version"`
	Apps     []AppStatus `json:"apps"`
	Watchers []string    `json:"watchers"`
	// Needs is what on this server needs you now.
	Needs []Need `json:"needs,omitempty"`
	// PublicSSH: port 22 is open to the internet.
	PublicSSH bool `json:"public_ssh"`
	// Tunnel: the web comes through a Cloudflare Tunnel, not on ports 80
	// and 443. A server before beta.41 says nothing: nil.
	Tunnel *bool `json:"tunnel"`
	// KnocksToday is how many connections the firewall dropped today.
	KnocksToday int64 `json:"knocks_today"`
}

// Need is one thing that needs you, and the command that settles it.
type Need struct {
	Text    string `json:"text"`
	Command string `json:"command"`
	// Soft is a note, not a problem: nothing is broken, but it could be
	// safer.
	Soft bool `json:"soft,omitempty"`
}

// AppStatus is one app: its live release, whether its containers run, and
// its addresses.
type AppStatus struct {
	Name    string `json:"name"`
	Release int    `json:"release"`
	Running bool   `json:"running"`
	// Stopped: it does not run because you stopped it, with `moin stop`.
	Stopped   bool     `json:"stopped,omitempty"`
	Addresses []string `json:"addresses"`
	// Password: the app asks every visitor for its password.
	Password bool `json:"password,omitempty"`
	// Catalog is the catalog app it runs, "" for your own; Version its
	// VERSION, like latest or 2.15.1.
	Catalog string `json:"catalog,omitempty"`
	Version string `json:"version,omitempty"`
	// Commit is the commit the live release runs, and Deployed when that
	// release started. A deploy from a folder checks that the folder has
	// this commit. "" for a release without one, like a catalog app.
	Commit string `json:"commit,omitempty"`
	// Folder is the folder of the repo the live release came from, like
	// apps/web, or "." for the root of the repo. A deploy from a folder
	// checks it is the same. "" for a release from before moin kept it.
	Folder   string    `json:"folder,omitempty"`
	Deployed time.Time `json:"deployed,omitzero"`
	// Image is the image the live release runs, as you named it, "" for
	// one moin built.
	Image string `json:"image,omitempty"`
	// Branch is the branch the app follows, "" when it follows none.
	Branch string `json:"branch,omitempty"`
}

// StatusHere looks at every app on this server.
func StatusHere(ctx context.Context, dir string) Status {
	a := newApps(dir)
	status := Status{Version: build.Version, Apps: []AppStatus{}, Watchers: []string{}}
	if watchers, err := WatchersHere(); err == nil && watchers != nil {
		status.Watchers = watchers
	}
	status.PublicSSH = PublicSSHHere(ctx, dir)
	// Without its config the server can't tell whether a tunnel runs.
	if closed, _, err := loadSecurity(dir); err == nil {
		tunnel := closed.TunnelToken != ""
		status.Tunnel = &tunnel
	}
	status.KnocksToday = knocksToday(dir)
	config, err := readConfig()
	// The name it was given, never the hostname: the laptop takes no guess.
	status.Name = config.Name
	config = named(config)
	// Without its config the server knows no name for the commands.
	known := err == nil
	if known {
		statuses := a.backups.statuses(ctx)
		status.Needs = append(backupKeyNeeds(config, statuses), backupNeeds(config, statuses)...)
		status.Needs = append(status.Needs, tailnetStatusNeeds(ctx, dir, config.Name)...)
		status.Needs = append(status.Needs, bucketNeeds(config)...)
		status.Needs = append(status.Needs, goneScheduleNeeds(config, statuses)...)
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

// backupKeyNeeds says what your backup key needs: a server with a bucket,
// or one whose copies a watcher took, is one fire away from copies nobody
// can read when only the server itself could open them.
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
	case config.BackupKey.Old():
		return []Need{{Text: config.Name + ": your backup key is of the old kind. New copies open only with the server's key until you make a new one.", Command: serverCommand(config.Name, "backups", "set", "--new-key")}}
	case !config.BackupKey.Confirmed:
		return []Need{{Text: config.Name + ": your backup key is not confirmed. Without it nobody can read the copies when the server is gone.", Command: serverCommand(config.Name, "backups", "confirm")}}
	}
	return nil
}

// bucketNeeds is a soft note for a bucket that is not locked, as the last
// check found it: a hacked server could delete the copies in it.
func bucketNeeds(config Config) []Need {
	if config.Bucket == nil || config.Bucket.Locked {
		return nil
	}
	return []Need{{Text: config.Name + ": the bucket is not locked. A hacked server could delete its copies.", Command: serverCommand(config.Name, "backups"), Soft: true}}
}

// goneScheduleNeeds says, for each app with a database, that the server's
// own schedule from before counts no more, while config.yml still has
// one, with the command that sets it for the app. An app that set the
// same values itself needs nothing.
func goneScheduleNeeds(config Config, statuses map[string][]protocol.DatabaseBackup) []Need {
	gone := config.Backups.Gone
	if gone == (Schedule{}) {
		return nil
	}
	var needs []Need
	for _, app := range slices.Sorted(maps.Keys(statuses)) {
		own := config.Backups.Apps[app]
		var flags []string
		if gone.Every != "" && own.Every == "" {
			flags = append(flags, "--every", gone.Every)
		}
		if gone.Keep != "" && own.Keep == "" {
			flags = append(flags, "--keep", gone.Keep)
		}
		if len(statuses[app]) == 0 || len(flags) == 0 {
			continue
		}
		needs = append(needs, Need{
			Text:    app + ": the server-wide backup schedule is no longer used. Set it per app.",
			Command: strings.Join(append([]string{ourName, "backups", "set", "--app", app, "--server", cmp.Or(config.Name, "<server>")}, flags...), " "),
		})
	}
	return needs
}

// backupNeeds says what the backups of the apps need: an app with a
// database on a server without a bucket has no copy at all, unless a
// watcher took one, and a copy no check has proven may not come back
// either. They come from what the daemon wrote down, by app.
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

// running reports whether at least one container of the app runs.
func (a *apps) running(ctx context.Context, app string) bool {
	ids, err := a.output(ctx, "docker", "compose", "-p", a.projectOf(app), "ps", "--status", "running", "--quiet")
	return err == nil && strings.TrimSpace(ids) != ""
}
