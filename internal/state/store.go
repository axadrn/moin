package state

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

const (
	topCacheTTL            = 5 * time.Second
	maxServerBackupLookups = 4
)

var (
	statusTimeout     = 15 * time.Second
	backupStepTimeout = 20 * time.Second
	refreshTimeout    = 45 * time.Second
	cacheTTL          = 30 * time.Second
)

type cached[T any] struct {
	value T
	at    time.Time
}

func (c cached[T]) freshFor(now time.Time, ttl time.Duration) bool {
	return !c.at.IsZero() && now.Sub(c.at) < ttl
}

type Store struct {
	opts Options

	mu              sync.Mutex
	generation      uint64
	refreshing      map[string]chan struct{}
	pendingChanges  map[string]PendingState
	knownDeploys    map[string]int
	overview        cached[Overview]
	backupsOverview cached[Overview]
	cloud           cached[CloudView]
	appEnv          map[string]cached[[]string]
	appDomains      map[string]cached[[]DomainView]
	appHistory      map[string]cached[[]DeployView]
	appSettings     map[string]cached[AppSettings]
	appBackups      map[string]cached[AppBackups]
	serverAccess    map[string]cached[ServerAccess]
	serverBucket    map[string]cached[BucketView]
	serverTop       map[string]cached[ServerTopView]
	serverHistory   map[string]cached[[]HistoryEntryView]
	catalogLoaded   bool
	catalog         []CatalogEntry
}

func NewStore(opts Options) *Store {
	return &Store{
		opts:           opts,
		refreshing:     map[string]chan struct{}{},
		pendingChanges: map[string]PendingState{},
		knownDeploys:   map[string]int{},
		appEnv:         map[string]cached[[]string]{},
		appDomains:     map[string]cached[[]DomainView]{},
		appHistory:     map[string]cached[[]DeployView]{},
		appSettings:    map[string]cached[AppSettings]{},
		appBackups:     map[string]cached[AppBackups]{},
		serverAccess:   map[string]cached[ServerAccess]{},
		serverBucket:   map[string]cached[BucketView]{},
		serverTop:      map[string]cached[ServerTopView]{},
		serverHistory:  map[string]cached[[]HistoryEntryView]{},
	}
}

func PendingChangeFor(words []string) (kind string, clears bool) {
	if len(words) < 2 {
		return "", false
	}
	switch words[0] + " " + words[1] {
	case "env set", "env rm":
		return "env", false
	case "domain add", "domain rm":
		return "domains", false
	case "password set", "password rm":
		return "password", false
	case "app restart", "app start", "app deploy", "app rollback", "app update", "app rm":
		return "", true
	default:
		return "", false
	}
}

func (s *Store) RecordPendingChange(server, app, kind string) {
	if server == "" || app == "" || kind == "" {
		return
	}
	key := server + "/" + app
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pendingChanges[key]
	if deploy := s.knownDeploys[key]; deploy > p.Deploy {
		p.Deploy = deploy
	}
	p.Record(kind)
	s.pendingChanges[key] = p
}

func (s *Store) ClearPendingChanges(server, app string) {
	if server == "" || app == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pendingChanges, server+"/"+app)
}

func (s *Store) applyAppPendingLocked(app *AppView) {
	key := app.Server + "/" + app.Name
	p, ok := s.pendingChanges[key]
	if !ok {
		return
	}
	if p.Deploy > 0 && app.Deploy > p.Deploy {
		delete(s.pendingChanges, key)
		return
	}
	kinds := slices.Clone(app.PendingChanges)
	for _, kind := range p.Kinds {
		if !slices.Contains(kinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	app.PendingChanges = kinds
	app.PendingCount = max(app.PendingCount, p.Count)
	app.NeedsRestart = true
}

func (s *Store) applyAppListPendingLocked(apps []AppView) []AppView {
	if len(apps) == 0 {
		return apps
	}
	cloned := slices.Clone(apps)
	for i := range cloned {
		s.applyAppPendingLocked(&cloned[i])
	}
	return cloned
}

func (s *Store) applyOverviewPendingLocked(out *Overview) {
	if len(out.Servers) > 0 {
		servers := slices.Clone(out.Servers)
		for i := range servers {
			servers[i].Apps = s.applyAppListPendingLocked(servers[i].Apps)
		}
		out.Servers = servers
	}
	out.Apps = s.applyAppListPendingLocked(out.Apps)
}

func (s *Store) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	s.overview = cached[Overview]{}
	s.backupsOverview = cached[Overview]{}
	s.cloud = cached[CloudView]{}
	clear(s.appEnv)
	clear(s.appDomains)
	clear(s.appHistory)
	clear(s.appSettings)
	clear(s.appBackups)
	clear(s.serverAccess)
	clear(s.serverBucket)
	clear(s.serverTop)
	clear(s.serverHistory)
}

func (s *Store) startRefreshLocked(key string, fn func(context.Context)) {
	if _, busy := s.refreshing[key]; busy {
		return
	}
	done := make(chan struct{})
	s.refreshing[key] = done
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.refreshing, key)
			s.mu.Unlock()
			close(done)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
		defer cancel()
		fn(ctx)
	}()
}

func cloneSlice[E any](s []E) []E {
	return slices.Clone(s)
}

func cloneAppSettings(in AppSettings) AppSettings {
	out := in
	out.Networks = slices.Clone(in.Networks)
	out.Errors = slices.Clone(in.Errors)
	if in.Preview != nil {
		p := *in.Preview
		p.Items = slices.Clone(p.Items)
		out.Preview = &p
	}
	return out
}

func cloneServerAccess(in ServerAccess) ServerAccess {
	out := in
	out.Keys = slices.Clone(in.Keys)
	out.Alerts = slices.Clone(in.Alerts)
	out.Registries = slices.Clone(in.Registries)
	out.Networks = slices.Clone(in.Networks)
	out.Errors = slices.Clone(in.Errors)
	return out
}

func cloneServerTop(in ServerTopView) ServerTopView {
	out := in
	out.Apps = slices.Clone(in.Apps)
	return out
}

func cachedMap[T any](s *Store, m map[string]cached[T], key string, clone func(T) T) (T, bool) {
	s.mu.Lock()
	hit, ok := m[key]
	s.mu.Unlock()
	if !ok || hit.at.IsZero() {
		var zero T
		return zero, false
	}
	if clone != nil {
		return clone(hit.value), true
	}
	return hit.value, true
}

func readMapCache[T any](
	s *Store,
	m map[string]cached[T],
	key, refreshKey string,
	ttl time.Duration,
	now time.Time,
	clone func(T) T,
	refresh func(context.Context),
) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hit, ok := m[key]
	if !ok || hit.at.IsZero() {
		var zero T
		return zero, false
	}
	if !hit.freshFor(now, ttl) {
		s.startRefreshLocked(refreshKey, refresh)
	}
	if clone != nil {
		return clone(hit.value), true
	}
	return hit.value, true
}

func loadMap[T any](
	ctx context.Context,
	s *Store,
	m map[string]cached[T],
	key, refreshKey string,
	ttl time.Duration,
	force bool,
	clone func(T) T,
	fetch func(context.Context, time.Time) (T, error),
) (T, error) {
	now := time.Now()
	if !force {
		refresh := func(bgCtx context.Context) {
			_, _ = loadMap(bgCtx, s, m, key, refreshKey, ttl, true, clone, fetch)
		}
		if val, ok := readMapCache(s, m, key, refreshKey, ttl, now, clone, refresh); ok {
			return val, nil
		}
	}
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	s.mu.Lock()
	gen := s.generation
	s.mu.Unlock()

	val, err := fetch(ctx, now)
	if err != nil {
		return val, err
	}
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	stored := val
	if clone != nil {
		stored = clone(val)
	}
	s.mu.Lock()
	if s.generation == gen {
		m[key] = cached[T]{value: stored, at: now}
	}
	s.mu.Unlock()
	return val, nil
}

func checkApp(server, app string) error {
	if err := protocol.CheckName(server); err != nil {
		return err
	}
	return protocol.CheckName(app)
}

func (s *Store) CachedAppBackups(server, app string) (AppBackups, bool) {
	return cachedMap(s, s.appBackups, server+"/"+app, nil)
}

func (s *Store) CachedAppEnv(server, app string) ([]string, bool) {
	return cachedMap(s, s.appEnv, server+"/"+app, cloneSlice[string])
}

func (s *Store) CachedAppDomains(server, app string) ([]DomainView, bool) {
	return cachedMap(s, s.appDomains, server+"/"+app, cloneSlice[DomainView])
}

func (s *Store) CachedAppHistory(server, app string) ([]DeployView, bool) {
	return cachedMap(s, s.appHistory, server+"/"+app, cloneSlice[DeployView])
}

func (s *Store) CachedAppSettings(server, app string) (AppSettings, bool) {
	return cachedMap(s, s.appSettings, server+"/"+app, cloneAppSettings)
}

func (s *Store) CachedServerAccess(server string) (ServerAccess, bool) {
	return cachedMap(s, s.serverAccess, server, cloneServerAccess)
}

func (s *Store) CachedServerBucket(server string) (BucketView, bool) {
	return cachedMap(s, s.serverBucket, server, nil)
}

func (s *Store) CachedServerTop(server string) (ServerTopView, bool) {
	return cachedMap(s, s.serverTop, server, cloneServerTop)
}

func (s *Store) CachedServerHistory(server string) ([]HistoryEntryView, bool) {
	return cachedMap(s, s.serverHistory, server, cloneSlice[HistoryEntryView])
}

func (s *Store) CachedOverview(withBackups bool) (Overview, bool) {
	s.mu.Lock()
	hit := s.overview
	if withBackups {
		hit = s.backupsOverview
	}
	if hit.at.IsZero() {
		s.mu.Unlock()
		return Overview{}, false
	}
	out := hit.value
	s.applyOverviewPendingLocked(&out)
	s.mu.Unlock()
	return out, true
}

func (s *Store) CachedCloud() (CloudView, bool) {
	s.mu.Lock()
	hit := s.cloud
	s.mu.Unlock()
	if hit.at.IsZero() {
		return CloudView{}, false
	}
	return hit.value, true
}

func (s *Store) ServerNames() []string {
	if s.opts.Servers == nil {
		return nil
	}
	list, err := s.opts.Servers()
	if err != nil {
		return nil
	}
	return list
}

func ReadJSON(ctx context.Context, binary string, out any, args ...string) error {
	if binary == "" {
		return fmt.Errorf("missing %s binary", build.Name)
	}
	askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	cmd := exec.CommandContext(askCtx, binary, append(args, "--json")...)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return json.Unmarshal(stdout.Bytes(), out)
}

func (s *Store) readJSON(ctx context.Context, out any, args ...string) error {
	return ReadJSON(ctx, s.opts.Binary, out, args...)
}

func (s *Store) tryCachedOverview(withBackups bool, now time.Time) (Overview, bool) {
	key := "overview"
	if withBackups {
		key = "overview:backups"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	hit := s.overview
	if withBackups {
		hit = s.backupsOverview
	}
	if hit.at.IsZero() {
		return Overview{}, false
	}
	if !hit.freshFor(now, cacheTTL) {
		s.startRefreshLocked(key, func(bgCtx context.Context) {
			s.fetchOverview(bgCtx, withBackups)
		})
	}
	out := hit.value
	s.applyOverviewPendingLocked(&out)
	return out, true
}

func (s *Store) Overview(ctx context.Context, withBackups, force bool) Overview {
	if !force {
		if out, ok := s.tryCachedOverview(withBackups, time.Now()); ok {
			return out
		}
	}
	return s.fetchOverview(ctx, withBackups)
}

func (s *Store) syncDeploysLocked(apps []AppView) {
	for _, app := range apps {
		key := app.Server + "/" + app.Name
		if app.Deploy > 0 {
			s.knownDeploys[key] = app.Deploy
		}
		p, ok := s.pendingChanges[key]
		if !ok {
			continue
		}
		switch {
		case p.Deploy > 0 && app.Deploy > p.Deploy:
			delete(s.pendingChanges, key)
		case p.Deploy == 0 && app.Deploy > 0:
			p.Deploy = app.Deploy
			s.pendingChanges[key] = p
		}
	}
}

func (s *Store) fetchOverview(ctx context.Context, withBackups bool) Overview {
	now := time.Now()
	s.mu.Lock()
	gen := s.generation
	s.mu.Unlock()

	out := Overview{CheckedAt: now}
	if err := ctx.Err(); err != nil {
		out.Error = err.Error()
		return out
	}
	if s.opts.Servers == nil {
		return out
	}
	servers, err := s.opts.Servers()
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if len(servers) == 0 || s.opts.Status == nil {
		return out
	}
	type serverResult struct {
		name   string
		status daemon.Status
		err    error
	}
	results := make([]serverResult, len(servers))
	var wg sync.WaitGroup
	for i, name := range servers {
		wg.Go(func() {
			askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
			defer cancel()
			st, err := s.opts.Status(askCtx, name)
			results[i] = serverResult{name: name, status: st, err: err}
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		out.Error = err.Error()
		return out
	}

	for _, res := range results {
		sv := ServerViewFromStatus(res.name, res.status, res.err, s.opts.Latest, s.opts.Unreachable)
		out.Servers = append(out.Servers, sv)
		out.Apps = append(out.Apps, sv.Apps...)
		out.Needs = append(out.Needs, sv.Needs...)
	}

	if withBackups && s.opts.Backups != nil && len(out.Apps) > 0 {
		backupCtx, cancel := context.WithTimeout(ctx, backupStepTimeout)
		out.Backups = s.backups(backupCtx, out.Apps, now)
		cancel()
	}
	if err := ctx.Err(); err != nil {
		out.Error = err.Error()
		return out
	}

	s.mu.Lock()
	s.syncDeploysLocked(out.Apps)
	if s.generation == gen {
		if withBackups {
			s.backupsOverview = cached[Overview]{value: out, at: now}
		} else {
			s.overview = cached[Overview]{value: out, at: now}
		}
	}
	s.applyOverviewPendingLocked(&out)
	s.mu.Unlock()
	return out
}

func ServerViewFromStatus(name string, status daemon.Status, err error, latest string, unreachable func(error) string) ServerView {
	sv := ServerView{
		Name:   name,
		Latest: latest,
	}
	if err != nil {
		sv.Error = err.Error()
		sv.OtherVersion = strings.Contains(err.Error(), "another "+build.Name+" version")
		if unreachable != nil {
			short := unreachable(err)
			if short == "other version" {
				sv.OtherVersion = true
			}
			sv.Error = short
		}
		cmd := ""
		if sv.OtherVersion {
			cmd = build.Name + " server update --server " + name
		}
		sv.Needs = append(sv.Needs, NeedView{
			Server:  name,
			Text:    name + ": " + err.Error(),
			Command: cmd,
		})
		sv.NeedsCount = len(sv.Needs)
		return sv
	}
	sv.Online = true
	sv.Version = status.Version
	sv.Outdated = build.NewerVersion(latest, status.Version)
	sv.Cloud = status.Cloud
	sv.PublicSSH = status.PublicSSH
	sv.Tailscale = !status.PublicSSH
	sv.Tunnel = status.Tunnel
	sv.AppCount = len(status.Apps)
	for _, n := range status.AllNeeds(name) {
		sv.Needs = append(sv.Needs, NeedView{Server: name, Text: n.Text, Command: n.Command, Soft: n.Soft})
		if !n.Soft {
			sv.NeedsCount++
		}
	}
	for _, app := range status.Apps {
		sv.Apps = append(sv.Apps, AppViewFromStatus(name, app))
	}
	return sv
}

func AppViewFromStatus(server string, app daemon.AppStatus) AppView {
	return AppView{
		Server:         server,
		Name:           app.Name,
		Deploy:         app.Deploy,
		State:          app.State(),
		Running:        app.Running,
		Stopped:        app.Stopped,
		NeedsRestart:   app.NeedsRestart,
		PendingChanges: slices.Clone(app.PendingChanges),
		PendingCount:   app.PendingCount,
		Addresses:      app.Addresses,
		Password:       app.Password,
		Catalog:        app.Catalog,
		Version:        app.Version,
		Origin:         app.Origin,
		PreviewOf:      app.PreviewOf,
	}
}

func TunnelLabel(tunnel *bool) string {
	switch {
	case tunnel == nil:
		return "unknown"
	case *tunnel:
		return "on"
	default:
		return "off"
	}
}

func BackupDestination(bucket BucketView, cloud bool) string {
	cloudName := build.Name + " cloud"
	switch {
	case bucket.Name != "" && cloud:
		return bucket.Name + " + " + cloudName
	case cloud:
		return cloudName
	case bucket.Name != "":
		return bucket.Name
	default:
		return "off"
	}
}

func BackupTarget(where string) string {
	low := strings.ToLower(where)
	hasBucket := strings.Contains(low, "bucket")
	hasCloud := strings.Contains(low, "cloud")
	switch {
	case hasBucket && hasCloud:
		return "both"
	case hasCloud:
		return "cloud"
	case hasBucket:
		return "bucket"
	default:
		return ""
	}
}

func SummarizeWhere(snapshots []SnapshotView) (string, string) {
	hasBucket, hasCloud := false, false
	for _, snap := range snapshots {
		switch snap.Target {
		case "both":
			hasBucket, hasCloud = true, true
		case "cloud":
			hasCloud = true
		case "bucket":
			hasBucket = true
		}
	}
	cloudName := build.Name + " cloud"
	switch {
	case hasBucket && hasCloud:
		return "bucket + " + cloudName, "both"
	case hasCloud:
		return cloudName, "cloud"
	case hasBucket:
		return "bucket", "bucket"
	default:
		return "", ""
	}
}

func BackupViewFromDatabase(server, app string, db protocol.DatabaseBackup, now time.Time, checkFn func(protocol.DatabaseBackup, time.Time) string) BackupView {
	bv := BackupView{
		Server:        server,
		App:           app,
		Database:      db.Database,
		Kind:          db.Kind,
		Error:         db.Error,
		CloudError:    db.CloudError,
		CheckedBackup: db.CheckedBackup,
		CheckError:    db.CheckError,
	}
	if checkFn != nil {
		bv.CheckLine = checkFn(db, now)
	}
	seen := map[string]int{}
	for _, b := range db.Backups {
		where := b.Where
		target := BackupTarget(where)
		if where == "" {
			where = "bucket"
			target = "bucket"
		}
		if idx, ok := seen[b.ID]; ok {
			prev := &bv.Snapshots[idx]
			if prev.Target != target && target != "" {
				prev.Where = "bucket + " + build.Name + " cloud"
				prev.Target = "both"
			}
			if b.Size > prev.Size {
				prev.Size = b.Size
			}
			continue
		}
		seen[b.ID] = len(bv.Snapshots)
		bv.Snapshots = append(bv.Snapshots, SnapshotView{
			ID:      b.ID,
			Where:   where,
			Target:  target,
			At:      b.At,
			Ago:     human.Ago(b.At, now),
			Size:    b.Size,
			Checked: b.ID == db.CheckedBackup && db.CheckError == "",
		})
	}
	bv.Count = len(bv.Snapshots)
	bv.Where, bv.Target = SummarizeWhere(bv.Snapshots)
	for _, u := range db.Undos {
		bv.Undos = append(bv.Undos, UndoView{
			ID:   u.ID,
			At:   u.At,
			Ago:  human.Ago(u.At, now),
			Size: u.Size,
		})
	}
	for _, c := range db.Checks {
		bv.Checks = append(bv.Checks, CheckView{
			At:     c.At,
			Ago:    human.Ago(c.At, now),
			Backup: c.Backup,
			Error:  c.Error,
		})
	}
	if len(db.Backups) > 0 {
		bv.LatestID = db.Backups[0].ID
		bv.LatestAgo = human.Ago(db.Backups[0].At, now)
	} else if db.BackedUpAt != nil {
		bv.LatestAgo = human.Ago(*db.BackedUpAt, now)
	}
	if db.CheckedAt != nil {
		bv.CheckedAgo = human.Ago(*db.CheckedAt, now)
	}
	return bv
}

func (s *Store) AppEnv(ctx context.Context, server, app string, force bool) ([]string, error) {
	if err := checkApp(server, app); err != nil {
		return nil, err
	}
	key := server + "/" + app
	return loadMap(ctx, s, s.appEnv, key, "appenv:"+key, cacheTTL, force, cloneSlice[string], func(ctx context.Context, _ time.Time) ([]string, error) {
		var list []struct {
			Names []string `json:"names"`
		}
		if err := s.readJSON(ctx, &list, "env", "--app", app, "--server", server); err != nil {
			return nil, err
		}
		var names []string
		for _, entry := range list {
			names = append(names, entry.Names...)
		}
		return names, nil
	})
}

func (s *Store) AppDomains(ctx context.Context, server, app string, force bool) ([]DomainView, error) {
	if err := checkApp(server, app); err != nil {
		return nil, err
	}
	key := server + "/" + app
	return loadMap(ctx, s, s.appDomains, key, "appdomains:"+key, cacheTTL, force, cloneSlice[DomainView], func(ctx context.Context, _ time.Time) ([]DomainView, error) {
		var list []struct {
			Domains []daemon.Domain `json:"domains"`
		}
		if err := s.readJSON(ctx, &list, "domain", "--app", app, "--server", server); err != nil {
			return nil, err
		}
		var domains []DomainView
		for _, entry := range list {
			for _, d := range entry.Domains {
				domains = append(domains, DomainView{Domain: d.Domain, Service: d.Service})
			}
		}
		return domains, nil
	})
}

func (s *Store) AppHistory(ctx context.Context, server, app string, force bool) ([]DeployView, error) {
	if err := checkApp(server, app); err != nil {
		return nil, err
	}
	key := server + "/" + app
	return loadMap(ctx, s, s.appHistory, key, "apphistory:"+key, cacheTTL, force, cloneSlice[DeployView], func(ctx context.Context, now time.Time) ([]DeployView, error) {
		var list []struct {
			Deploys []daemon.DeployRecord `json:"deploys"`
		}
		if err := s.readJSON(ctx, &list, "app", "history", "--app", app, "--server", server); err != nil {
			return nil, err
		}
		var history []DeployView
		for _, entry := range list {
			for _, d := range entry.Deploys {
				history = append(history, deployView(d, now))
			}
		}
		return history, nil
	})
}

func deployView(d daemon.DeployRecord, now time.Time) DeployView {
	took := ""
	if !d.Ended.IsZero() {
		took = human.Duration(d.Ended.Sub(d.At))
	}
	from := d.Source
	if d.From > 0 {
		from = fmt.Sprintf("rollback to v%d", d.From)
	}
	return DeployView{
		Number: d.Number,
		When:   human.Ago(d.At, now),
		From:   from,
		Status: d.Status,
		Live:   d.Live,
		Took:   took,
		What:   d.What(),
	}
}

func (s *Store) AppSettings(ctx context.Context, server, app string, force bool) (AppSettings, error) {
	if err := checkApp(server, app); err != nil {
		return AppSettings{}, err
	}
	key := server + "/" + app
	return loadMap(ctx, s, s.appSettings, key, "appsettings:"+key, cacheTTL, force, cloneAppSettings, func(ctx context.Context, _ time.Time) (AppSettings, error) {
		var settings AppSettings
		var mu sync.Mutex
		addErr := func(label string, err error) {
			if err == nil {
				return
			}
			mu.Lock()
			settings.Errors = append(settings.Errors, label+": "+err.Error())
			mu.Unlock()
		}

		var wg sync.WaitGroup
		wg.Go(func() {
			var list []struct {
				Password bool   `json:"password"`
				User     string `json:"user"`
			}
			if err := s.readJSON(ctx, &list, "password", "--app", app, "--server", server); err != nil {
				addErr("password", err)
				return
			}
			if len(list) > 0 {
				settings.Password = PasswordView{Enabled: list[0].Password, User: list[0].User}
			}
		})
		wg.Go(func() {
			var list []struct {
				Repo    string `json:"repo"`
				Branch  string `json:"branch"`
				Path    string `json:"path"`
				Image   string `json:"image"`
				Problem string `json:"problem"`
			}
			if err := s.readJSON(ctx, &list, "follow", "--app", app, "--server", server); err != nil {
				addErr("follow", err)
				return
			}
			if len(list) > 0 {
				f := list[0]
				settings.Follow = FollowView{Repo: f.Repo, Branch: f.Branch, Path: f.Path, Image: f.Image, Problem: f.Problem}
			}
		})
		wg.Go(func() {
			var list []struct {
				Repo     string               `json:"repo"`
				Domain   string               `json:"domain"`
				Base     string               `json:"base"`
				Problem  string               `json:"problem"`
				Previews []daemon.PreviewItem `json:"previews"`
			}
			if err := s.readJSON(ctx, &list, "preview", "--app", app, "--server", server); err != nil {
				addErr("previews", err)
				return
			}
			if len(list) == 0 {
				return
			}
			p := list[0]
			if p.Domain == "" && p.Repo == "" && p.Problem == "" && len(p.Previews) == 0 {
				return
			}
			items := make([]PreviewItemView, 0, len(p.Previews))
			for _, item := range p.Previews {
				items = append(items, PreviewItemView{
					App:     item.App,
					Branch:  item.Branch,
					Domain:  item.Domain,
					Commit:  item.Commit,
					Running: item.Running,
				})
			}
			settings.Preview = &PreviewView{
				Repo:    p.Repo,
				Domain:  p.Domain,
				Base:    p.Base,
				Problem: p.Problem,
				Items:   items,
			}
		})
		wg.Go(func() {
			var list []struct {
				Networks []daemon.NetworkApps `json:"networks"`
			}
			if err := s.readJSON(ctx, &list, "network", "--server", server); err != nil {
				addErr("networks", err)
				return
			}
			for _, entry := range list {
				settings.Networks = append(settings.Networks, filterAppNetworks(entry.Networks, app)...)
			}
		})
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return AppSettings{}, err
		}
		return settings, nil
	})
}

func networkViews(networks []daemon.NetworkApps) []NetworkView {
	out := make([]NetworkView, 0, len(networks))
	for _, n := range networks {
		apps := make([]NetworkAppView, 0, len(n.Apps))
		for _, a := range n.Apps {
			apps = append(apps, NetworkAppView{App: a.App, Service: a.Service, Answers: a.Answers})
		}
		out = append(out, NetworkView{Name: n.Name, Apps: apps})
	}
	return out
}

func filterAppNetworks(networks []daemon.NetworkApps, app string) []NetworkView {
	var out []NetworkView
	for _, n := range networkViews(networks) {
		apps := slices.DeleteFunc(n.Apps, func(a NetworkAppView) bool { return a.App != app })
		if len(apps) > 0 {
			out = append(out, NetworkView{Name: n.Name, Apps: apps})
		}
	}
	return out
}

func (s *Store) ServerAccess(ctx context.Context, server string, force bool) (ServerAccess, error) {
	if err := protocol.CheckName(server); err != nil {
		return ServerAccess{}, err
	}
	return loadMap(ctx, s, s.serverAccess, server, "serveraccess:"+server, cacheTTL, force, cloneServerAccess, func(ctx context.Context, _ time.Time) (ServerAccess, error) {
		var access ServerAccess
		var mu sync.Mutex
		addErr := func(label string, err error) {
			if err == nil {
				return
			}
			mu.Lock()
			access.Errors = append(access.Errors, label+": "+err.Error())
			mu.Unlock()
		}

		var wg sync.WaitGroup
		wg.Go(func() {
			var list []struct {
				Keys []daemon.Key `json:"keys"`
			}
			if err := s.readJSON(ctx, &list, "key", "--server", server); err != nil {
				addErr("keys", err)
				return
			}
			for _, entry := range list {
				for _, k := range entry.Keys {
					access.Keys = append(access.Keys, KeyView{Name: k.Name, Fingerprint: k.Fingerprint})
				}
			}
		})
		wg.Go(func() {
			var list []struct {
				Alerts []string `json:"alerts"`
			}
			if err := s.readJSON(ctx, &list, "alert", "--server", server); err != nil {
				addErr("alerts", err)
				return
			}
			for _, entry := range list {
				access.Alerts = append(access.Alerts, entry.Alerts...)
			}
		})
		wg.Go(func() {
			var list []struct {
				Registries []daemon.Registry `json:"registries"`
			}
			if err := s.readJSON(ctx, &list, "registry", "--server", server); err != nil {
				addErr("registries", err)
				return
			}
			for _, entry := range list {
				for _, r := range entry.Registries {
					access.Registries = append(access.Registries, RegistryView{Registry: r.Registry, User: r.User})
				}
			}
		})
		wg.Go(func() {
			var list []struct {
				Networks []daemon.NetworkApps `json:"networks"`
			}
			if err := s.readJSON(ctx, &list, "network", "--server", server); err != nil {
				addErr("networks", err)
				return
			}
			for _, entry := range list {
				access.Networks = append(access.Networks, networkViews(entry.Networks)...)
			}
		})
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return ServerAccess{}, err
		}
		return access, nil
	})
}

func bucketViewFrom(check daemon.BucketCheck, key *daemon.BackupKey) BucketView {
	bv := BucketView{
		Cloud: check.Cloud,
		Error: check.Error,
	}
	if check.Bucket != nil {
		bv.Name = check.Bucket.Bucket
		bv.Endpoint = check.Bucket.Endpoint
		bv.Locked = check.Bucket.Locked
	}
	if key != nil {
		bv.KeyPublic = key.Public
		bv.KeyConfirmed = key.Confirmed
	}
	return bv
}

func (s *Store) ServerBucket(ctx context.Context, server string, force bool) (BucketView, error) {
	if err := protocol.CheckName(server); err != nil {
		return BucketView{}, err
	}
	return loadMap(ctx, s, s.serverBucket, server, "serverbucket:"+server, cacheTTL, force, nil, func(ctx context.Context, _ time.Time) (BucketView, error) {
		if s.opts.Bucket != nil {
			askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
			check, key, err := s.opts.Bucket(askCtx, server)
			cancel()
			if err != nil {
				return BucketView{}, err
			}
			return bucketViewFrom(check, key), nil
		}
		var ans struct {
			Servers []struct {
				daemon.BucketCheck
				BackupKey *daemon.BackupKey `json:"backup_key"`
			} `json:"servers"`
		}
		if err := s.readJSON(ctx, &ans, "backup", "--server", server); err != nil {
			return BucketView{}, err
		}
		if len(ans.Servers) == 0 {
			return BucketView{}, nil
		}
		return bucketViewFrom(ans.Servers[0].BucketCheck, ans.Servers[0].BackupKey), nil
	})
}

func (s *Store) ServerTop(ctx context.Context, server string, force bool) (ServerTopView, error) {
	if err := protocol.CheckName(server); err != nil {
		return ServerTopView{}, err
	}
	return loadMap(ctx, s, s.serverTop, server, "servertop:"+server, topCacheTTL, force, cloneServerTop, func(ctx context.Context, _ time.Time) (ServerTopView, error) {
		var list []ServerTopView
		if err := s.readJSON(ctx, &list, "top", "--server", server); err != nil {
			return ServerTopView{}, err
		}
		if len(list) == 0 {
			return ServerTopView{Server: server, Apps: []AppTopView{}}, nil
		}
		top := list[0]
		if top.Apps == nil {
			top.Apps = []AppTopView{}
		}
		if top.Error != "" {
			return top, errors.New(top.Error)
		}
		return top, nil
	})
}

func (s *Store) ServerHistory(ctx context.Context, server string, force bool) ([]HistoryEntryView, error) {
	if err := protocol.CheckName(server); err != nil {
		return nil, err
	}
	return loadMap(ctx, s, s.serverHistory, server, "serverhistory:"+server, cacheTTL, force, cloneSlice[HistoryEntryView], func(ctx context.Context, now time.Time) ([]HistoryEntryView, error) {
		var entries []HistoryEntryView
		if err := s.readJSON(ctx, &entries, "history", "--server", server, "--limit", "50"); err != nil {
			return nil, err
		}
		for i := range entries {
			if !entries[i].At.IsZero() {
				entries[i].Ago = human.Ago(entries[i].At, now)
			}
		}
		return entries, nil
	})
}

func (s *Store) AppBackups(ctx context.Context, server, app string, force bool) AppBackups {
	if err := checkApp(server, app); err != nil {
		return AppBackups{Error: err.Error()}
	}
	key := server + "/" + app
	out, err := loadMap(ctx, s, s.appBackups, key, "appbackups:"+key, cacheTTL, force, nil, func(ctx context.Context, now time.Time) (AppBackups, error) {
		var ans struct {
			Apps []struct {
				Schedule  daemon.BackupSchedule     `json:"schedule"`
				Databases []protocol.DatabaseBackup `json:"databases"`
			} `json:"apps"`
		}
		var ab AppBackups
		if err := s.readJSON(ctx, &ans, "backup", "--app", app, "--server", server); err != nil {
			ab.Error = err.Error()
			return ab, err
		}
		if err := ctx.Err(); err != nil {
			ab.Error = err.Error()
			return ab, err
		}
		if len(ans.Apps) == 0 {
			return ab, nil
		}
		ab.Every = ans.Apps[0].Schedule.Every
		ab.Keep = ans.Apps[0].Schedule.Keep
		ab.Files = ans.Apps[0].Schedule.Files
		dbs := ans.Apps[0].Databases
		for i := range dbs {
			if len(dbs[i].Backups) > 0 && (dbs[i].BackedUpAt == nil || dbs[i].Backups[0].At.After(*dbs[i].BackedUpAt)) {
				newest := dbs[i].Backups[0].At
				dbs[i].BackedUpAt = &newest
			}
		}
		ab.Backups = s.backupViews(server, app, dbs, now)
		return ab, nil
	})
	if err != nil && out.Error == "" {
		out.Error = err.Error()
	}
	return out
}

func (s *Store) Catalog(ctx context.Context) ([]CatalogEntry, error) {
	s.mu.Lock()
	if s.catalogLoaded {
		out := s.catalog
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()

	var list []CatalogEntry
	if err := s.readJSON(ctx, &list, "catalog"); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.catalog = list
	s.catalogLoaded = true
	s.mu.Unlock()
	return list, nil
}

func (s *Store) tryCachedCloud(now time.Time) (CloudView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	hit := s.cloud
	if hit.at.IsZero() {
		return CloudView{}, false
	}
	if !hit.freshFor(now, cacheTTL) {
		s.startRefreshLocked("cloud", func(bgCtx context.Context) {
			s.Cloud(bgCtx, true)
		})
	}
	return hit.value, true
}

func (s *Store) Cloud(ctx context.Context, force bool) CloudView {
	now := time.Now()
	if !force {
		if view, ok := s.tryCachedCloud(now); ok {
			return view
		}
	}
	s.mu.Lock()
	gen := s.generation
	s.mu.Unlock()

	view := ParseCloud(ctx, s.opts.Binary)
	if err := ctx.Err(); err != nil {
		if view.Error == "" {
			view.Error = err.Error()
		}
		return view
	}
	s.mu.Lock()
	if s.generation == gen {
		s.cloud = cached[CloudView]{value: view, at: now}
	}
	s.mu.Unlock()
	return view
}

type rawCloudDomain struct {
	Name       string           `json:"name"`
	State      string           `json:"state"`
	OK         bool             `json:"ok"`
	CheckedAt  *time.Time       `json:"checked_at,omitempty"`
	Checked    string           `json:"checked,omitempty"`
	StatusCode int              `json:"status_code,omitempty"`
	Uptime     *CloudUptimeView `json:"uptime,omitempty"`
}

type rawCloudServer struct {
	Name     string           `json:"name"`
	OK       bool             `json:"ok"`
	Silent   bool             `json:"silent,omitempty"`
	State    string           `json:"state,omitempty"`
	Reported string           `json:"reported,omitempty"`
	Version  string           `json:"version,omitempty"`
	Apps     int              `json:"apps,omitempty"`
	Domains  []rawCloudDomain `json:"domains,omitempty"`
}

type rawCloudOutage struct {
	Server    string     `json:"server"`
	Domain    string     `json:"domain,omitempty"`
	Reason    string     `json:"reason,omitempty"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	Active    bool       `json:"active"`
}

type rawCloudBackup struct {
	ID       string    `json:"id"`
	Server   string    `json:"server"`
	App      string    `json:"app"`
	Database string    `json:"database"`
	Size     int64     `json:"size"`
	At       time.Time `json:"at"`
}

type rawCloudStatusPage struct {
	Slug    string   `json:"slug"`
	Title   string   `json:"title"`
	Domains []string `json:"domains"`
	Enabled bool     `json:"enabled"`
}

type rawCloudHeartbeat struct {
	Name         string     `json:"name"`
	EverySeconds int        `json:"every_seconds"`
	GraceSeconds int        `json:"grace_seconds"`
	LastPing     *time.Time `json:"last_ping,omitempty"`
	Down         bool       `json:"down"`
	DownSince    *time.Time `json:"down_since,omitempty"`
}

type rawCloudResponse struct {
	Servers []struct {
		Server string `json:"server"`
		Cloud  bool   `json:"cloud"`
		Error  string `json:"error,omitempty"`
	} `json:"servers"`
	Cloud *struct {
		Mail              string               `json:"mail"`
		Status            string               `json:"status"`
		Plan              string               `json:"plan"`
		TrialDaysLeft     int                  `json:"trial_days_left,omitempty"`
		Billing           string               `json:"billing"`
		Storage           int64                `json:"storage"`
		StorageLimit      int64                `json:"storage_limit"`
		StorageBytes      int64                `json:"storage_bytes"`
		StorageLimitBytes int64                `json:"storage_limit_bytes"`
		KeepBackups       int                  `json:"keep_backups"`
		Servers           []rawCloudServer     `json:"servers"`
		Outages           []rawCloudOutage     `json:"outages"`
		Backups           []rawCloudBackup     `json:"backups"`
		StatusPages       []rawCloudStatusPage `json:"status_pages"`
		Heartbeats        []rawCloudHeartbeat  `json:"heartbeats"`
	} `json:"cloud"`
}

func ParseCloud(ctx context.Context, binary string) CloudView {
	var ans rawCloudResponse
	view := CloudView{
		Outages:     []CloudOutageView{},
		Backups:     []CloudBackupView{},
		StatusPages: []CloudStatusPageView{},
		Heartbeats:  []CloudHeartbeatView{},
	}
	if err := ReadJSON(ctx, binary, &ans, "cloud"); err != nil {
		view.Message = "Could not read " + build.Name + " cloud status."
		view.Error = err.Error()
		return view
	}
	indexByName := map[string]int{}
	for _, srv := range ans.Servers {
		indexByName[srv.Server] = len(view.Servers)
		view.Servers = append(view.Servers, CloudServerView{
			Name:  srv.Server,
			Cloud: srv.Cloud,
			Error: srv.Error,
		})
	}
	if ans.Cloud == nil {
		view.Message = "Not signed in to " + build.Name + " cloud. Connect a server to sign in."
		return view
	}
	c := ans.Cloud
	view.SignedIn = true
	view.Mail = c.Mail
	view.Status = c.Status
	view.Plan = c.Plan
	view.TrialDaysLeft = c.TrialDaysLeft
	view.Billing = c.Billing
	view.Storage = c.Storage
	view.StorageLimit = c.StorageLimit
	view.StorageBytes = cmp.Or(c.StorageBytes, c.Storage)
	view.StorageLimitBytes = cmp.Or(c.StorageLimitBytes, c.StorageLimit)
	view.KeepBackups = c.KeepBackups
	view.Servers = mergeCloudServers(view.Servers, indexByName, c.Servers)
	view.Outages = cloudOutagesFromRaw(c.Outages)
	view.Backups = cloudBackupsFromRaw(c.Backups)
	view.StatusPages = cloudStatusPagesFromRaw(c.StatusPages)
	view.Heartbeats = cloudHeartbeatsFromRaw(c.Heartbeats)
	return view
}

func cloudDomainsFromRaw(raw []rawCloudDomain) []CloudDomainView {
	var domains []CloudDomainView
	for _, d := range raw {
		item := CloudDomainView{
			Name:       d.Name,
			State:      d.State,
			OK:         d.OK,
			Checked:    d.Checked,
			StatusCode: d.StatusCode,
		}
		if d.CheckedAt != nil {
			item.CheckedAt = *d.CheckedAt
		}
		if d.Uptime != nil {
			u := *d.Uptime
			item.Uptime = &u
		}
		domains = append(domains, item)
	}
	return domains
}

func mergeCloudServers(servers []CloudServerView, indexByName map[string]int, raw []rawCloudServer) []CloudServerView {
	for _, srv := range raw {
		idx, ok := indexByName[srv.Name]
		if !ok {
			idx = len(servers)
			indexByName[srv.Name] = idx
			servers = append(servers, CloudServerView{Name: srv.Name})
		}
		entry := &servers[idx]
		entry.Cloud = true
		entry.OK = srv.OK
		entry.Silent = srv.Silent
		entry.State = srv.State
		entry.Reported = srv.Reported
		entry.Version = srv.Version
		entry.Apps = srv.Apps
		entry.Domains = cloudDomainsFromRaw(srv.Domains)
	}
	return servers
}

func cloudOutagesFromRaw(raw []rawCloudOutage) []CloudOutageView {
	out := make([]CloudOutageView, 0, len(raw))
	for _, o := range raw {
		out = append(out, CloudOutageView{
			Server:    o.Server,
			Domain:    o.Domain,
			Reason:    o.Reason,
			StartedAt: o.StartedAt,
			EndedAt:   o.EndedAt,
			Active:    o.Active,
		})
	}
	slices.SortStableFunc(out, func(a, b CloudOutageView) int {
		switch {
		case a.Active == b.Active:
			return 0
		case a.Active:
			return -1
		default:
			return 1
		}
	})
	return out
}

func cloudBackupsFromRaw(raw []rawCloudBackup) []CloudBackupView {
	out := make([]CloudBackupView, 0, len(raw))
	for _, b := range raw {
		out = append(out, CloudBackupView{
			ID:       b.ID,
			Server:   b.Server,
			App:      b.App,
			Database: b.Database,
			Size:     b.Size,
			At:       b.At,
		})
	}
	return out
}

func cloudStatusPagesFromRaw(raw []rawCloudStatusPage) []CloudStatusPageView {
	out := make([]CloudStatusPageView, 0, len(raw))
	base := strings.TrimRight(build.CloudURL(), "/")
	for _, p := range raw {
		pageURL := ""
		if p.Slug != "" {
			pageURL = build.StatusPageURL(base, p.Slug)
		}
		out = append(out, CloudStatusPageView{
			Slug:    p.Slug,
			Title:   p.Title,
			URL:     pageURL,
			Domains: slices.Clone(p.Domains),
			Enabled: p.Enabled,
		})
	}
	return out
}

func copyNonZeroTime(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	v := *t
	return &v
}

func cloudHeartbeatsFromRaw(raw []rawCloudHeartbeat) []CloudHeartbeatView {
	out := make([]CloudHeartbeatView, 0, len(raw))
	for _, hb := range raw {
		lastPing := copyNonZeroTime(hb.LastPing)
		downSince := copyNonZeroTime(hb.DownSince)
		var pingTime time.Time
		if lastPing != nil {
			pingTime = *lastPing
		}
		out = append(out, CloudHeartbeatView{
			Name:         hb.Name,
			State:        HeartbeatState(pingTime, hb.Down),
			EverySeconds: hb.EverySeconds,
			GraceSeconds: hb.GraceSeconds,
			LastPing:     lastPing,
			DownSince:    downSince,
		})
	}
	return out
}

type backupResult struct {
	list []protocol.DatabaseBackup
	err  error
}

func (s *Store) appBackupResult(ctx context.Context, sem chan struct{}, app AppView) backupResult {
	if err := ctx.Err(); err != nil {
		return backupResult{err: err}
	}
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return backupResult{err: ctx.Err()}
	}
	askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	var said bytes.Buffer
	list, err := s.opts.Backups(askCtx, app.Server, app.Name, &said)
	return backupResult{list: list, err: err}
}

func (s *Store) backups(ctx context.Context, apps []AppView, now time.Time) []BackupView {
	limits := make(map[string]chan struct{})
	for _, app := range apps {
		if _, ok := limits[app.Server]; !ok {
			limits[app.Server] = make(chan struct{}, maxServerBackupLookups)
		}
	}
	results := make([]backupResult, len(apps))
	var wg sync.WaitGroup
	for i, app := range apps {
		sem := limits[app.Server]
		wg.Go(func() {
			results[i] = s.appBackupResult(ctx, sem, app)
		})
	}
	wg.Wait()

	var out []BackupView
	for i, app := range apps {
		res := results[i]
		if res.err != nil {
			out = append(out, BackupView{
				Server: app.Server,
				App:    app.Name,
				Error:  res.err.Error(),
			})
			continue
		}
		out = append(out, s.backupViews(app.Server, app.Name, res.list, now)...)
	}
	return out
}

func (s *Store) backupViews(server, app string, list []protocol.DatabaseBackup, now time.Time) []BackupView {
	out := make([]BackupView, 0, len(list))
	for _, db := range list {
		out = append(out, BackupViewFromDatabase(server, app, db, now, s.opts.Check))
	}
	return out
}
