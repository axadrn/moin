package state

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/protocol"
)

const (
	statusTimeout = 15 * time.Second
	cacheTTL      = 30 * time.Second
)

type cached[T any] struct {
	value T
	at    time.Time
}

func (c cached[T]) fresh(now time.Time) bool {
	return !c.at.IsZero() && now.Sub(c.at) < cacheTTL
}

type pendingState struct {
	Kinds []string
	Count int
}

func (p *pendingState) record(kind string) {
	if kind == "" {
		return
	}
	if !slices.Contains(p.Kinds, kind) {
		p.Kinds = append(p.Kinds, kind)
	}
	p.Count++
}

type Store struct {
	opts Options

	mu              sync.Mutex
	gen             uint64
	refreshing      map[string]bool
	pendingChanges  map[string]pendingState
	overview        cached[Overview]
	backupsOverview cached[Overview]
	cloud           cached[CloudView]
	servers         map[string]cached[ServerDetail]
	apps            map[string]cached[AppDetail]
	appEnv          map[string]cached[[]string]
	appDomains      map[string]cached[[]DomainView]
	appHistory      map[string]cached[[]DeployView]
	appSettings     map[string]cached[AppSettings]
	appBackups      map[string]cached[AppBackups]
	serverAccess    map[string]cached[ServerAccess]
	serverBucket    map[string]cached[BucketView]
	catalogLoaded   bool
	catalog         []CatalogEntry
}

func NewStore(opts Options) *Store {
	return &Store{
		opts:           opts,
		refreshing:     map[string]bool{},
		pendingChanges: map[string]pendingState{},
		servers:        map[string]cached[ServerDetail]{},
		apps:           map[string]cached[AppDetail]{},
		appEnv:         map[string]cached[[]string]{},
		appDomains:     map[string]cached[[]DomainView]{},
		appHistory:     map[string]cached[[]DeployView]{},
		appSettings:    map[string]cached[AppSettings]{},
		appBackups:     map[string]cached[AppBackups]{},
		serverAccess:   map[string]cached[ServerAccess]{},
		serverBucket:   map[string]cached[BucketView]{},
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
	p.record(kind)
	s.pendingChanges[key] = p
}

func (s *Store) ClearPendingChanges(server, app string) {
	if server == "" || app == "" {
		return
	}
	key := server + "/" + app
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pendingChanges, key)
}

func (s *Store) applyAppPendingLocked(app *AppView) {
	p, ok := s.pendingChanges[app.Server+"/"+app.Name]
	if !ok {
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

func (s *Store) applyServerPendingLocked(sv *ServerView) {
	if len(sv.Apps) == 0 {
		return
	}
	apps := slices.Clone(sv.Apps)
	for i := range apps {
		s.applyAppPendingLocked(&apps[i])
	}
	sv.Apps = apps
}

func (s *Store) applyOverviewPendingLocked(out *Overview) {
	if len(out.Servers) > 0 {
		servers := slices.Clone(out.Servers)
		for i := range servers {
			s.applyServerPendingLocked(&servers[i])
		}
		out.Servers = servers
	}
	if len(out.Apps) > 0 {
		apps := slices.Clone(out.Apps)
		for i := range apps {
			s.applyAppPendingLocked(&apps[i])
		}
		out.Apps = apps
	}
}

func (s *Store) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	s.overview = cached[Overview]{}
	s.backupsOverview = cached[Overview]{}
	s.cloud = cached[CloudView]{}
	s.servers = map[string]cached[ServerDetail]{}
	s.apps = map[string]cached[AppDetail]{}
	s.appEnv = map[string]cached[[]string]{}
	s.appDomains = map[string]cached[[]DomainView]{}
	s.appHistory = map[string]cached[[]DeployView]{}
	s.appSettings = map[string]cached[AppSettings]{}
	s.appBackups = map[string]cached[AppBackups]{}
	s.serverAccess = map[string]cached[ServerAccess]{}
	s.serverBucket = map[string]cached[BucketView]{}
}

func (s *Store) startRefreshLocked(key string, fn func(context.Context)) {
	if s.refreshing[key] {
		return
	}
	s.refreshing[key] = true
	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.refreshing, key)
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
		defer cancel()
		fn(ctx)
	}()
}

func (s *Store) CachedAppDetail(server, app string) (AppDetail, bool) {
	key := server + "/" + app
	s.mu.Lock()
	hit, ok := s.apps[key]
	abHit, abOK := s.appBackups[key]
	if !ok || hit.at.IsZero() {
		s.mu.Unlock()
		return AppDetail{}, false
	}
	detail := hit.value
	s.applyAppPendingLocked(&detail.App)
	s.mu.Unlock()
	if abOK && !abHit.at.IsZero() && abHit.value.Error == "" {
		detail.Every = abHit.value.Every
		detail.Keep = abHit.value.Keep
		detail.Backups = abHit.value.Backups
		detail.BackupsLoaded = true
	}
	return detail, true
}

func (s *Store) CachedAppBackups(server, app string) (AppBackups, bool) {
	key := server + "/" + app
	s.mu.Lock()
	hit, ok := s.appBackups[key]
	s.mu.Unlock()
	if !ok || hit.at.IsZero() {
		return AppBackups{}, false
	}
	return hit.value, true
}

func (s *Store) CachedAppEnv(server, app string) ([]string, bool) {
	key := server + "/" + app
	s.mu.Lock()
	hit, ok := s.appEnv[key]
	s.mu.Unlock()
	if !ok || hit.at.IsZero() {
		return nil, false
	}
	return slices.Clone(hit.value), true
}

func (s *Store) CachedAppDomains(server, app string) ([]DomainView, bool) {
	key := server + "/" + app
	s.mu.Lock()
	hit, ok := s.appDomains[key]
	s.mu.Unlock()
	if !ok || hit.at.IsZero() {
		return nil, false
	}
	return slices.Clone(hit.value), true
}

func (s *Store) CachedAppHistory(server, app string) ([]DeployView, bool) {
	key := server + "/" + app
	s.mu.Lock()
	hit, ok := s.appHistory[key]
	s.mu.Unlock()
	if !ok || hit.at.IsZero() {
		return nil, false
	}
	return slices.Clone(hit.value), true
}

func (s *Store) CachedAppSettings(server, app string) (AppSettings, bool) {
	key := server + "/" + app
	s.mu.Lock()
	hit, ok := s.appSettings[key]
	s.mu.Unlock()
	if !ok || hit.at.IsZero() {
		return AppSettings{}, false
	}
	out := hit.value
	out.Networks = slices.Clone(out.Networks)
	out.Errors = slices.Clone(out.Errors)
	return out, true
}

func (s *Store) CachedServerAccess(server string) (ServerAccess, bool) {
	s.mu.Lock()
	hit, ok := s.serverAccess[server]
	s.mu.Unlock()
	if !ok || hit.at.IsZero() {
		return ServerAccess{}, false
	}
	out := hit.value
	out.Keys = slices.Clone(out.Keys)
	out.Alerts = slices.Clone(out.Alerts)
	out.Registries = slices.Clone(out.Registries)
	out.Networks = slices.Clone(out.Networks)
	out.Errors = slices.Clone(out.Errors)
	return out, true
}

func (s *Store) CachedServerBucket(server string) (BucketView, bool) {
	s.mu.Lock()
	hit, ok := s.serverBucket[server]
	s.mu.Unlock()
	if !ok || hit.at.IsZero() {
		return BucketView{}, false
	}
	return hit.value, true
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

func (s *Store) CachedServerDetail(server string) (ServerDetail, bool) {
	s.mu.Lock()
	hit, ok := s.servers[server]
	if !ok || hit.at.IsZero() {
		s.mu.Unlock()
		return ServerDetail{}, false
	}
	detail := hit.value
	s.applyServerPendingLocked(&detail.Server)
	s.mu.Unlock()
	return detail, true
}

func (s *Store) serverList() ([]string, error) {
	if s.opts.Servers == nil {
		return nil, nil
	}
	return s.opts.Servers()
}

func (s *Store) ServerNames() []string {
	list, err := s.serverList()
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
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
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

func (s *Store) Overview(ctx context.Context, withBackups, force bool) Overview {
	now := time.Now()
	if !force {
		key := "overview"
		if withBackups {
			key = "overview:backups"
		}
		s.mu.Lock()
		hit := s.overview
		if withBackups {
			hit = s.backupsOverview
		}
		if !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked(key, func(bgCtx context.Context) {
					s.fetchOverview(bgCtx, withBackups)
				})
			}
			out := hit.value
			s.applyOverviewPendingLocked(&out)
			s.mu.Unlock()
			return out
		}
		s.mu.Unlock()
	}
	return s.fetchOverview(ctx, withBackups)
}

func (s *Store) fetchOverview(ctx context.Context, withBackups bool) Overview {
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	out := Overview{CheckedAt: now}
	servers, err := s.serverList()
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

	for _, res := range results {
		sv := ServerViewFromStatus(res.name, res.status, res.err, s.opts.Latest, s.opts.Unreachable)
		out.Servers = append(out.Servers, sv)
		out.Apps = append(out.Apps, sv.Apps...)
		out.Needs = append(out.Needs, sv.Needs...)
	}

	if withBackups && s.opts.Backups != nil && len(out.Apps) > 0 {
		out.Backups = s.backups(ctx, out.Apps, now)
	}

	s.mu.Lock()
	if s.gen == gen {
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

func (s *Store) cachedServerView(ctx context.Context, server string, force bool) (ServerView, bool) {
	overview := s.Overview(ctx, false, force)
	for _, sv := range overview.Servers {
		if sv.Name == server {
			return sv, true
		}
	}
	return ServerView{}, false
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
		need := NeedView{Server: name, Text: n.Text, Command: n.Command, Soft: n.Soft}
		sv.Needs = append(sv.Needs, need)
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
		Count:         len(db.Backups),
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

func (s *Store) ServerDetail(ctx context.Context, server string, force bool) (ServerDetail, error) {
	if err := protocol.CheckName(server); err != nil {
		return ServerDetail{}, err
	}
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.servers[server]
		if ok && !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("server:"+server, func(bgCtx context.Context) {
					_, _ = s.fetchServerDetail(bgCtx, server, false)
				})
			}
			detail := hit.value
			s.applyServerPendingLocked(&detail.Server)
			s.mu.Unlock()
			return detail, nil
		}
		s.mu.Unlock()
	}
	return s.fetchServerDetail(ctx, server, force)
}

func (s *Store) fetchServerDetail(ctx context.Context, server string, force bool) (ServerDetail, error) {
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	detail := ServerDetail{
		Server: ServerView{Name: server, Latest: s.opts.Latest},
	}
	sv, found := s.cachedServerView(ctx, server, force)
	if !found && s.opts.Status != nil {
		askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
		st, err := s.opts.Status(askCtx, server)
		cancel()
		sv = ServerViewFromStatus(server, st, err, s.opts.Latest, s.opts.Unreachable)
	}
	detail.Server = sv
	if !sv.Online {
		return detail, nil
	}

	var mu sync.Mutex
	addErr := func(label string, err error) {
		if err == nil {
			return
		}
		mu.Lock()
		detail.Errors = append(detail.Errors, label+": "+err.Error())
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		var list []struct {
			Server string       `json:"server"`
			Keys   []daemon.Key `json:"keys"`
		}
		if err := s.readJSON(ctx, &list, "key", "--server", server); err != nil {
			addErr("keys", err)
			return
		}
		for _, entry := range list {
			for _, k := range entry.Keys {
				detail.Keys = append(detail.Keys, KeyView{Name: k.Name, Fingerprint: k.Fingerprint})
			}
		}
	})
	wg.Go(func() {
		var list []struct {
			Server string   `json:"server"`
			Alerts []string `json:"alerts"`
		}
		if err := s.readJSON(ctx, &list, "alert", "--server", server); err != nil {
			addErr("alerts", err)
			return
		}
		for _, entry := range list {
			detail.Alerts = append(detail.Alerts, entry.Alerts...)
		}
	})
	wg.Go(func() {
		var list []struct {
			Server     string            `json:"server"`
			Registries []daemon.Registry `json:"registries"`
		}
		if err := s.readJSON(ctx, &list, "registry", "--server", server); err != nil {
			addErr("registries", err)
			return
		}
		for _, entry := range list {
			for _, r := range entry.Registries {
				detail.Registries = append(detail.Registries, RegistryView{Registry: r.Registry, User: r.User})
			}
		}
	})
	wg.Go(func() {
		var list []struct {
			Server   string               `json:"server"`
			Networks []daemon.NetworkApps `json:"networks"`
		}
		if err := s.readJSON(ctx, &list, "network", "--server", server); err != nil {
			addErr("networks", err)
			return
		}
		for _, entry := range list {
			for _, n := range entry.Networks {
				nv := NetworkView{Name: n.Name}
				for _, a := range n.Apps {
					nv.Apps = append(nv.Apps, NetworkAppView{App: a.App, Service: a.Service, Answers: a.Answers})
				}
				detail.Networks = append(detail.Networks, nv)
			}
		}
	})
	wg.Go(func() {
		if s.opts.Bucket != nil {
			askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
			check, key, err := s.opts.Bucket(askCtx, server)
			cancel()
			if err != nil {
				addErr("backups", err)
				return
			}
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
			detail.Bucket = bv
			return
		}
		var ans struct {
			Servers []struct {
				Server string `json:"server"`
				daemon.BucketCheck
				BackupKey *daemon.BackupKey `json:"backup_key"`
			} `json:"servers"`
		}
		if err := s.readJSON(ctx, &ans, "backup", "--server", server); err != nil {
			addErr("backups", err)
			return
		}
		if len(ans.Servers) == 0 {
			return
		}
		top := ans.Servers[0]
		bv := BucketView{
			Cloud: top.Cloud,
			Error: top.Error,
		}
		if top.Bucket != nil {
			bv.Name = top.Bucket.Bucket
			bv.Endpoint = top.Bucket.Endpoint
			bv.Locked = top.Bucket.Locked
		}
		if top.BackupKey != nil {
			bv.KeyPublic = top.BackupKey.Public
			bv.KeyConfirmed = top.BackupKey.Confirmed
		}
		detail.Bucket = bv
	})
	wg.Wait()

	s.mu.Lock()
	if s.gen == gen {
		s.servers[server] = cached[ServerDetail]{value: detail, at: now}
	}
	s.applyServerPendingLocked(&detail.Server)
	s.mu.Unlock()
	return detail, nil
}

func (s *Store) AppDetail(ctx context.Context, server, app string, force bool) (AppDetail, error) {
	if err := protocol.CheckName(server); err != nil {
		return AppDetail{}, err
	}
	if err := protocol.CheckName(app); err != nil {
		return AppDetail{}, err
	}
	key := server + "/" + app
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.apps[key]
		if ok && !hit.at.IsZero() {
			abHit, abOK := s.appBackups[key]
			if !hit.fresh(now) {
				s.startRefreshLocked("app:"+key, func(bgCtx context.Context) {
					_, _ = s.fetchAppDetail(bgCtx, server, app, false)
				})
			}
			detail := hit.value
			s.applyAppPendingLocked(&detail.App)
			s.mu.Unlock()
			if abOK && !abHit.at.IsZero() && abHit.value.Error == "" {
				detail.Every = abHit.value.Every
				detail.Keep = abHit.value.Keep
				detail.Backups = abHit.value.Backups
				detail.BackupsLoaded = true
			}
			return detail, nil
		}
		s.mu.Unlock()
	}
	return s.fetchAppDetail(ctx, server, app, force)
}

func (s *Store) fetchAppDetail(ctx context.Context, server, app string, force bool) (AppDetail, error) {
	key := server + "/" + app
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	detail := AppDetail{
		App: AppView{Server: server, Name: app},
	}
	sv, found := s.cachedServerView(ctx, server, force)
	if !found && s.opts.Status != nil {
		askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
		st, err := s.opts.Status(askCtx, server)
		cancel()
		sv = ServerViewFromStatus(server, st, err, s.opts.Latest, s.opts.Unreachable)
	}
	if !sv.Online {
		detail.ServerError = sv.Error
		return detail, nil
	}
	detail.ServerOnline = true
	appFound := false
	for _, each := range sv.Apps {
		if each.Name == app {
			detail.App = each
			appFound = true
			break
		}
	}
	if !appFound {
		return detail, fmt.Errorf("%s does not run %s", server, app)
	}

	var mu sync.Mutex
	addErr := func(label string, err error) {
		if err == nil {
			return
		}
		mu.Lock()
		detail.Errors = append(detail.Errors, label+": "+err.Error())
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		var list []struct {
			Domains []daemon.Domain `json:"domains"`
		}
		if err := s.readJSON(ctx, &list, "domain", "--app", app, "--server", server); err != nil {
			addErr("domains", err)
			return
		}
		for _, entry := range list {
			for _, d := range entry.Domains {
				detail.Domains = append(detail.Domains, DomainView{Domain: d.Domain, Service: d.Service})
			}
		}
	})
	wg.Go(func() {
		var list []struct {
			Names []string `json:"names"`
		}
		if err := s.readJSON(ctx, &list, "env", "--app", app, "--server", server); err != nil {
			addErr("env", err)
			return
		}
		for _, entry := range list {
			detail.EnvNames = append(detail.EnvNames, entry.Names...)
		}
	})
	wg.Go(func() {
		var list []struct {
			Deploys []daemon.DeployRecord `json:"deploys"`
		}
		if err := s.readJSON(ctx, &list, "app", "history", "--app", app, "--server", server); err != nil {
			addErr("history", err)
			return
		}
		for _, entry := range list {
			for _, d := range entry.Deploys {
				took := ""
				if !d.Ended.IsZero() {
					took = human.Duration(d.Ended.Sub(d.At))
				}
				from := d.Source
				if d.From > 0 {
					from = fmt.Sprintf("rollback to v%d", d.From)
				}
				detail.History = append(detail.History, DeployView{
					Number: d.Number,
					When:   human.Ago(d.At, now),
					From:   from,
					Status: d.Status,
					Live:   d.Live,
					Took:   took,
					What:   d.What(),
				})
			}
		}
	})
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
			detail.Password = PasswordView{Enabled: list[0].Password, User: list[0].User}
		}
	})
	wg.Go(func() {
		var list []struct {
			Repo    string `json:"repo"`
			Branch  string `json:"branch"`
			Image   string `json:"image"`
			Problem string `json:"problem"`
		}
		if err := s.readJSON(ctx, &list, "follow", "--app", app, "--server", server); err != nil {
			addErr("follow", err)
			return
		}
		if len(list) > 0 {
			f := list[0]
			detail.Follow = FollowView{Repo: f.Repo, Branch: f.Branch, Image: f.Image, Problem: f.Problem}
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
			for _, n := range entry.Networks {
				var apps []NetworkAppView
				for _, a := range n.Apps {
					if a.App == app {
						apps = append(apps, NetworkAppView{App: a.App, Service: a.Service, Answers: a.Answers})
					}
				}
				if len(apps) > 0 {
					detail.Networks = append(detail.Networks, NetworkView{Name: n.Name, Apps: apps})
				}
			}
		}
	})
	wg.Wait()

	s.mu.Lock()
	if abHit, abOK := s.appBackups[key]; abOK && !abHit.at.IsZero() && abHit.value.Error == "" {
		detail.Every = abHit.value.Every
		detail.Keep = abHit.value.Keep
		detail.Backups = abHit.value.Backups
		detail.BackupsLoaded = true
	}
	if s.gen == gen {
		s.apps[key] = cached[AppDetail]{value: detail, at: now}
	}
	s.applyAppPendingLocked(&detail.App)
	s.mu.Unlock()
	return detail, nil
}

func (s *Store) AppEnv(ctx context.Context, server, app string, force bool) ([]string, error) {
	if err := protocol.CheckName(server); err != nil {
		return nil, err
	}
	if err := protocol.CheckName(app); err != nil {
		return nil, err
	}
	key := server + "/" + app
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.appEnv[key]
		if ok && !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("appenv:"+key, func(bgCtx context.Context) {
					_, _ = s.fetchAppEnv(bgCtx, server, app)
				})
			}
			out := slices.Clone(hit.value)
			s.mu.Unlock()
			return out, nil
		}
		s.mu.Unlock()
	}
	return s.fetchAppEnv(ctx, server, app)
}

func (s *Store) fetchAppEnv(ctx context.Context, server, app string) ([]string, error) {
	key := server + "/" + app
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	names, err := s.readAppEnv(ctx, server, app)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.gen == gen {
		s.appEnv[key] = cached[[]string]{value: slices.Clone(names), at: now}
	}
	s.mu.Unlock()
	return names, nil
}

func (s *Store) readAppEnv(ctx context.Context, server, app string) ([]string, error) {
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
}

func (s *Store) AppDomains(ctx context.Context, server, app string, force bool) ([]DomainView, error) {
	if err := protocol.CheckName(server); err != nil {
		return nil, err
	}
	if err := protocol.CheckName(app); err != nil {
		return nil, err
	}
	key := server + "/" + app
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.appDomains[key]
		if ok && !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("appdomains:"+key, func(bgCtx context.Context) {
					_, _ = s.fetchAppDomains(bgCtx, server, app)
				})
			}
			out := slices.Clone(hit.value)
			s.mu.Unlock()
			return out, nil
		}
		s.mu.Unlock()
	}
	return s.fetchAppDomains(ctx, server, app)
}

func (s *Store) fetchAppDomains(ctx context.Context, server, app string) ([]DomainView, error) {
	key := server + "/" + app
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	domains, err := s.readAppDomains(ctx, server, app)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.gen == gen {
		s.appDomains[key] = cached[[]DomainView]{value: slices.Clone(domains), at: now}
	}
	s.mu.Unlock()
	return domains, nil
}

func (s *Store) readAppDomains(ctx context.Context, server, app string) ([]DomainView, error) {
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
}

func (s *Store) AppHistory(ctx context.Context, server, app string, force bool) ([]DeployView, error) {
	if err := protocol.CheckName(server); err != nil {
		return nil, err
	}
	if err := protocol.CheckName(app); err != nil {
		return nil, err
	}
	key := server + "/" + app
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.appHistory[key]
		if ok && !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("apphistory:"+key, func(bgCtx context.Context) {
					_, _ = s.fetchAppHistory(bgCtx, server, app)
				})
			}
			out := slices.Clone(hit.value)
			s.mu.Unlock()
			return out, nil
		}
		s.mu.Unlock()
	}
	return s.fetchAppHistory(ctx, server, app)
}

func (s *Store) fetchAppHistory(ctx context.Context, server, app string) ([]DeployView, error) {
	key := server + "/" + app
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	history, err := s.readAppHistory(ctx, server, app, now)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.gen == gen {
		s.appHistory[key] = cached[[]DeployView]{value: slices.Clone(history), at: now}
	}
	s.mu.Unlock()
	return history, nil
}

func (s *Store) readAppHistory(ctx context.Context, server, app string, now time.Time) ([]DeployView, error) {
	var list []struct {
		Deploys []daemon.DeployRecord `json:"deploys"`
	}
	if err := s.readJSON(ctx, &list, "app", "history", "--app", app, "--server", server); err != nil {
		return nil, err
	}
	var history []DeployView
	for _, entry := range list {
		for _, d := range entry.Deploys {
			took := ""
			if !d.Ended.IsZero() {
				took = human.Duration(d.Ended.Sub(d.At))
			}
			from := d.Source
			if d.From > 0 {
				from = fmt.Sprintf("rollback to v%d", d.From)
			}
			history = append(history, DeployView{
				Number: d.Number,
				When:   human.Ago(d.At, now),
				From:   from,
				Status: d.Status,
				Live:   d.Live,
				Took:   took,
				What:   d.What(),
			})
		}
	}
	return history, nil
}

func (s *Store) AppSettings(ctx context.Context, server, app string, force bool) (AppSettings, error) {
	if err := protocol.CheckName(server); err != nil {
		return AppSettings{}, err
	}
	if err := protocol.CheckName(app); err != nil {
		return AppSettings{}, err
	}
	key := server + "/" + app
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.appSettings[key]
		if ok && !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("appsettings:"+key, func(bgCtx context.Context) {
					_, _ = s.fetchAppSettings(bgCtx, server, app)
				})
			}
			out := hit.value
			out.Networks = slices.Clone(out.Networks)
			out.Errors = slices.Clone(out.Errors)
			s.mu.Unlock()
			return out, nil
		}
		s.mu.Unlock()
	}
	return s.fetchAppSettings(ctx, server, app)
}

func (s *Store) fetchAppSettings(ctx context.Context, server, app string) (AppSettings, error) {
	key := server + "/" + app
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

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
			Image   string `json:"image"`
			Problem string `json:"problem"`
		}
		if err := s.readJSON(ctx, &list, "follow", "--app", app, "--server", server); err != nil {
			addErr("follow", err)
			return
		}
		if len(list) > 0 {
			f := list[0]
			settings.Follow = FollowView{Repo: f.Repo, Branch: f.Branch, Image: f.Image, Problem: f.Problem}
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
			for _, n := range entry.Networks {
				var apps []NetworkAppView
				for _, a := range n.Apps {
					if a.App == app {
						apps = append(apps, NetworkAppView{App: a.App, Service: a.Service, Answers: a.Answers})
					}
				}
				if len(apps) > 0 {
					settings.Networks = append(settings.Networks, NetworkView{Name: n.Name, Apps: apps})
				}
			}
		}
	})
	wg.Wait()

	s.mu.Lock()
	if s.gen == gen {
		s.appSettings[key] = cached[AppSettings]{value: settings, at: now}
	}
	s.mu.Unlock()
	return settings, nil
}

func (s *Store) ServerAccess(ctx context.Context, server string, force bool) (ServerAccess, error) {
	if err := protocol.CheckName(server); err != nil {
		return ServerAccess{}, err
	}
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.serverAccess[server]
		if ok && !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("serveraccess:"+server, func(bgCtx context.Context) {
					_, _ = s.fetchServerAccess(bgCtx, server)
				})
			}
			out := hit.value
			out.Keys = slices.Clone(out.Keys)
			out.Alerts = slices.Clone(out.Alerts)
			out.Registries = slices.Clone(out.Registries)
			out.Networks = slices.Clone(out.Networks)
			out.Errors = slices.Clone(out.Errors)
			s.mu.Unlock()
			return out, nil
		}
		s.mu.Unlock()
	}
	return s.fetchServerAccess(ctx, server)
}

func (s *Store) fetchServerAccess(ctx context.Context, server string) (ServerAccess, error) {
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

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
			Server string       `json:"server"`
			Keys   []daemon.Key `json:"keys"`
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
			Server string   `json:"server"`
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
			Server     string            `json:"server"`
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
			Server   string               `json:"server"`
			Networks []daemon.NetworkApps `json:"networks"`
		}
		if err := s.readJSON(ctx, &list, "network", "--server", server); err != nil {
			addErr("networks", err)
			return
		}
		for _, entry := range list {
			for _, n := range entry.Networks {
				nv := NetworkView{Name: n.Name}
				for _, a := range n.Apps {
					nv.Apps = append(nv.Apps, NetworkAppView{App: a.App, Service: a.Service, Answers: a.Answers})
				}
				access.Networks = append(access.Networks, nv)
			}
		}
	})
	wg.Wait()

	s.mu.Lock()
	if s.gen == gen {
		s.serverAccess[server] = cached[ServerAccess]{value: access, at: now}
	}
	s.mu.Unlock()
	return access, nil
}

func (s *Store) ServerBucket(ctx context.Context, server string, force bool) (BucketView, error) {
	if err := protocol.CheckName(server); err != nil {
		return BucketView{}, err
	}
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.serverBucket[server]
		if ok && !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("serverbucket:"+server, func(bgCtx context.Context) {
					_, _ = s.fetchServerBucket(bgCtx, server)
				})
			}
			out := hit.value
			s.mu.Unlock()
			return out, nil
		}
		s.mu.Unlock()
	}
	return s.fetchServerBucket(ctx, server)
}

func (s *Store) fetchServerBucket(ctx context.Context, server string) (BucketView, error) {
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	bv, err := s.readServerBucket(ctx, server)
	if err != nil {
		return BucketView{}, err
	}
	s.mu.Lock()
	if s.gen == gen {
		s.serverBucket[server] = cached[BucketView]{value: bv, at: now}
	}
	s.mu.Unlock()
	return bv, nil
}

func (s *Store) readServerBucket(ctx context.Context, server string) (BucketView, error) {
	if s.opts.Bucket != nil {
		askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
		check, key, err := s.opts.Bucket(askCtx, server)
		cancel()
		if err != nil {
			return BucketView{}, err
		}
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
		return bv, nil
	}
	var ans struct {
		Servers []struct {
			Server string `json:"server"`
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
	top := ans.Servers[0]
	bv := BucketView{
		Cloud: top.Cloud,
		Error: top.Error,
	}
	if top.Bucket != nil {
		bv.Name = top.Bucket.Bucket
		bv.Endpoint = top.Bucket.Endpoint
		bv.Locked = top.Bucket.Locked
	}
	if top.BackupKey != nil {
		bv.KeyPublic = top.BackupKey.Public
		bv.KeyConfirmed = top.BackupKey.Confirmed
	}
	return bv, nil
}

func (s *Store) AppBackups(ctx context.Context, server, app string, force bool) AppBackups {
	if err := protocol.CheckName(server); err != nil {
		return AppBackups{Error: err.Error()}
	}
	if err := protocol.CheckName(app); err != nil {
		return AppBackups{Error: err.Error()}
	}
	key := server + "/" + app
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit, ok := s.appBackups[key]
		if ok && !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("appbackups:"+key, func(bgCtx context.Context) {
					s.fetchAppBackups(bgCtx, server, app)
				})
			}
			s.mu.Unlock()
			return hit.value
		}
		s.mu.Unlock()
	}
	return s.fetchAppBackups(ctx, server, app)
}

func (s *Store) fetchAppBackups(ctx context.Context, server, app string) AppBackups {
	key := server + "/" + app
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	var ans struct {
		Apps []struct {
			Schedule  daemon.BackupSchedule `json:"schedule"`
			Databases []struct {
				protocol.DatabaseBackup
				Backups []struct {
					ID    string    `json:"id"`
					At    time.Time `json:"at"`
					Size  int64     `json:"size"`
					Where string    `json:"where"`
				} `json:"backups"`
			} `json:"databases"`
		} `json:"apps"`
	}
	out := AppBackups{}
	if err := s.readJSON(ctx, &ans, "backup", "--app", app, "--server", server); err != nil {
		out.Error = err.Error()
	} else if len(ans.Apps) > 0 {
		out.Every = ans.Apps[0].Schedule.Every
		out.Keep = ans.Apps[0].Schedule.Keep
		var dbs []protocol.DatabaseBackup
		for _, raw := range ans.Apps[0].Databases {
			db := raw.DatabaseBackup
			db.Backups = nil
			for _, b := range raw.Backups {
				db.Backups = append(db.Backups, protocol.Backup{ID: b.ID, At: b.At, Size: b.Size, Where: b.Where})
			}
			if len(db.Backups) > 0 && (db.BackedUpAt == nil || db.Backups[0].At.After(*db.BackedUpAt)) {
				newest := db.Backups[0].At
				db.BackedUpAt = &newest
			}
			dbs = append(dbs, db)
		}
		out.Backups = s.backupViews(server, app, dbs, now)
	}

	s.mu.Lock()
	if s.gen == gen {
		s.appBackups[key] = cached[AppBackups]{value: out, at: now}
	}
	s.mu.Unlock()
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
	s.mu.Lock()
	s.catalog = list
	s.catalogLoaded = true
	s.mu.Unlock()
	return list, nil
}

func (s *Store) Cloud(ctx context.Context, force bool) CloudView {
	now := time.Now()
	if !force {
		s.mu.Lock()
		hit := s.cloud
		if !hit.at.IsZero() {
			if !hit.fresh(now) {
				s.startRefreshLocked("cloud", func(bgCtx context.Context) {
					s.fetchCloud(bgCtx)
				})
			}
			s.mu.Unlock()
			return hit.value
		}
		s.mu.Unlock()
	}
	return s.fetchCloud(ctx)
}

func (s *Store) fetchCloud(ctx context.Context) CloudView {
	now := time.Now()
	s.mu.Lock()
	gen := s.gen
	s.mu.Unlock()

	view := ParseCloud(ctx, s.opts.Binary)
	s.mu.Lock()
	if s.gen == gen {
		s.cloud = cached[CloudView]{value: view, at: now}
	}
	s.mu.Unlock()
	return view
}

func ParseCloud(ctx context.Context, binary string) CloudView {
	var ans struct {
		Servers []struct {
			Server string `json:"server"`
			Cloud  bool   `json:"cloud"`
			Error  string `json:"error,omitempty"`
		} `json:"servers"`
		Cloud *struct {
			Mail              string `json:"mail"`
			Status            string `json:"status"`
			Plan              string `json:"plan"`
			TrialDaysLeft     int    `json:"trial_days_left,omitempty"`
			Billing           string `json:"billing"`
			Storage           int64  `json:"storage"`
			StorageLimit      int64  `json:"storage_limit"`
			StorageBytes      int64  `json:"storage_bytes"`
			StorageLimitBytes int64  `json:"storage_limit_bytes"`
			KeepBackups       int    `json:"keep_backups"`
			Servers           []struct {
				Name     string `json:"name"`
				OK       bool   `json:"ok"`
				Silent   bool   `json:"silent,omitempty"`
				State    string `json:"state,omitempty"`
				Reported string `json:"reported,omitempty"`
				Version  string `json:"version,omitempty"`
				Apps     int    `json:"apps,omitempty"`
				Domains  []struct {
					Name       string     `json:"name"`
					State      string     `json:"state"`
					OK         bool       `json:"ok"`
					CheckedAt  *time.Time `json:"checked_at,omitempty"`
					Checked    string     `json:"checked,omitempty"`
					StatusCode int        `json:"status_code,omitempty"`
				} `json:"domains,omitempty"`
			} `json:"servers"`
			Outages []struct {
				Server    string     `json:"server"`
				Domain    string     `json:"domain,omitempty"`
				Reason    string     `json:"reason,omitempty"`
				StartedAt time.Time  `json:"started_at"`
				EndedAt   *time.Time `json:"ended_at,omitempty"`
				Active    bool       `json:"active"`
			} `json:"outages"`
			Backups []struct {
				ID       string    `json:"id"`
				Server   string    `json:"server"`
				App      string    `json:"app"`
				Database string    `json:"database"`
				Size     int64     `json:"size"`
				At       time.Time `json:"at"`
			} `json:"backups"`
		} `json:"cloud"`
	}
	if err := ReadJSON(ctx, binary, &ans, "cloud"); err != nil {
		return CloudView{
			SignedIn: false,
			Message:  "Could not read " + build.Name + " cloud status.",
			Outages:  []CloudOutageView{},
			Backups:  []CloudBackupView{},
			Error:    err.Error(),
		}
	}
	view := CloudView{Outages: []CloudOutageView{}, Backups: []CloudBackupView{}}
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
		view.SignedIn = false
		view.Message = "Not signed in to " + build.Name + " cloud. Connect a server to sign in."
		return view
	}
	view.SignedIn = true
	view.Mail = ans.Cloud.Mail
	view.Status = ans.Cloud.Status
	view.Plan = ans.Cloud.Plan
	view.TrialDaysLeft = ans.Cloud.TrialDaysLeft
	view.Billing = ans.Cloud.Billing
	view.Storage = ans.Cloud.Storage
	view.StorageLimit = ans.Cloud.StorageLimit
	view.StorageBytes = ans.Cloud.StorageBytes
	if view.StorageBytes == 0 {
		view.StorageBytes = ans.Cloud.Storage
	}
	view.StorageLimitBytes = ans.Cloud.StorageLimitBytes
	if view.StorageLimitBytes == 0 {
		view.StorageLimitBytes = ans.Cloud.StorageLimit
	}
	view.KeepBackups = ans.Cloud.KeepBackups
	for _, srv := range ans.Cloud.Servers {
		var domains []CloudDomainView
		for _, d := range srv.Domains {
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
			domains = append(domains, item)
		}
		if idx, ok := indexByName[srv.Name]; ok {
			view.Servers[idx].Cloud = true
			view.Servers[idx].OK = srv.OK
			view.Servers[idx].Silent = srv.Silent
			view.Servers[idx].State = srv.State
			view.Servers[idx].Reported = srv.Reported
			view.Servers[idx].Version = srv.Version
			view.Servers[idx].Apps = srv.Apps
			view.Servers[idx].Domains = domains
			continue
		}
		indexByName[srv.Name] = len(view.Servers)
		view.Servers = append(view.Servers, CloudServerView{
			Name:     srv.Name,
			Cloud:    true,
			OK:       srv.OK,
			Silent:   srv.Silent,
			State:    srv.State,
			Reported: srv.Reported,
			Version:  srv.Version,
			Apps:     srv.Apps,
			Domains:  domains,
		})
	}
	for _, o := range ans.Cloud.Outages {
		view.Outages = append(view.Outages, CloudOutageView{
			Server:    o.Server,
			Domain:    o.Domain,
			Reason:    o.Reason,
			StartedAt: o.StartedAt,
			EndedAt:   o.EndedAt,
			Active:    o.Active,
		})
	}
	slices.SortStableFunc(view.Outages, func(a, b CloudOutageView) int {
		switch {
		case a.Active == b.Active:
			return 0
		case a.Active:
			return -1
		default:
			return 1
		}
	})
	for _, b := range ans.Cloud.Backups {
		view.Backups = append(view.Backups, CloudBackupView{
			ID:       b.ID,
			Server:   b.Server,
			App:      b.App,
			Database: b.Database,
			Size:     b.Size,
			At:       b.At,
		})
	}
	return view
}

func (s *Store) backups(ctx context.Context, apps []AppView, now time.Time) []BackupView {
	type result struct {
		list []protocol.DatabaseBackup
		err  error
	}
	results := make([]result, len(apps))
	var wg sync.WaitGroup
	for i, app := range apps {
		wg.Go(func() {
			askCtx, cancel := context.WithTimeout(ctx, statusTimeout)
			defer cancel()
			var said bytes.Buffer
			list, err := s.opts.Backups(askCtx, app.Server, app.Name, &said)
			results[i] = result{list: list, err: err}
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
	var out []BackupView
	for _, db := range list {
		out = append(out, BackupViewFromDatabase(server, app, db, now, s.opts.Check))
	}
	return out
}
