package daemon

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/alert"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/protocol"
)

const maxPreviews = 10

var errPreviewStopped = errors.New("previews were changed or disabled")

func samePreviewConfig(now *Preview, p Preview) bool {
	return now != nil && now.Repo == p.Repo && now.Domain == p.Domain && now.Base == p.Base
}

type Preview struct {
	App           string            `json:"-"`
	Repo          string            `json:"repo,omitempty"`
	Domain        string            `json:"domain,omitempty"`
	Base          string            `json:"base,omitempty"`
	Branches      map[string]string `json:"branches,omitempty"`
	Problem       string            `json:"problem,omitempty"`
	ProblemBranch string            `json:"problem_branch,omitempty"`
	PublicKey     string            `json:"public_key,omitempty"`
}

type PreviewItem struct {
	App     string `json:"app"`
	Branch  string `json:"branch"`
	Domain  string `json:"domain"`
	Commit  string `json:"commit,omitempty"`
	Running bool   `json:"running"`
}

type PreviewStatus struct {
	App       string        `json:"app"`
	PreviewOf string        `json:"preview_of,omitempty"`
	Repo      string        `json:"repo,omitempty"`
	Domain    string        `json:"domain,omitempty"`
	Base      string        `json:"base,omitempty"`
	Problem   string        `json:"problem,omitempty"`
	Previews  []PreviewItem `json:"previews"`
}

func previewName(app, branch string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(branch) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	altered := slug != branch || slug == ""
	candidate := app + "-" + slug
	if !altered && len(candidate) <= 63 && protocol.ValidName(candidate) {
		return candidate
	}
	sum := sha256.Sum256([]byte(branch))
	suffix := fmt.Sprintf("%x", sum[:2])
	prefix := app
	if slug != "" {
		prefix = app + "-" + slug
	}
	maxPrefix := 63 - 1 - len(suffix)
	if len(prefix) > maxPrefix {
		prefix = prefix[:maxPrefix]
	}
	prefix = strings.TrimRight(prefix, "-")
	if prefix == "" {
		prefix = "p"
	}
	return prefix + "-" + suffix
}

func (a *apps) isPreview(app string) (bool, error) {
	state, err := a.load(app)
	if err != nil {
		return false, err
	}
	return state.PreviewOf != "", nil
}

func (a *apps) previewing(app string) (Preview, bool, error) {
	state, err := a.load(app)
	if err != nil {
		return Preview{}, false, err
	}
	if state.Preview == nil || state.PreviewOf != "" {
		return Preview{}, false, nil
	}
	p := *state.Preview
	p.App = app
	if p.Branches == nil {
		p.Branches = map[string]string{}
	} else {
		p.Branches = maps.Clone(p.Branches)
	}
	return p, true, nil
}

func (a *apps) previewAppsOf(parentApp string) []string {
	var list []string
	for _, name := range a.names() {
		if name == parentApp {
			continue
		}
		state, err := a.load(name)
		if err == nil && state.PreviewOf == parentApp {
			list = append(list, name)
		}
	}
	slices.Sort(list)
	return list
}

func PreviewsOnServer(ctx context.Context, dir, app string) (PreviewStatus, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return PreviewStatus{}, err
	}
	state, err := a.load(app)
	if err != nil {
		return PreviewStatus{}, err
	}
	status := PreviewStatus{App: app, PreviewOf: state.PreviewOf, Previews: []PreviewItem{}}
	if state.Preview == nil {
		return status, nil
	}
	p := state.Preview
	status.Repo = p.Repo
	status.Domain = p.Domain
	status.Base = p.Base
	status.Problem = p.Problem
	for _, previewApp := range a.previewAppsOf(app) {
		pState, err := a.load(previewApp)
		if err != nil || pState.Current == 0 {
			continue
		}
		host := previewApp + "." + p.Domain
		if len(pState.Domains) > 0 {
			host = pState.Domains[0].Domain
		}
		commit := p.Branches[pState.Branch]
		if commit == "" {
			commit = a.record(previewApp, pState.Current).Commit
		}
		status.Previews = append(status.Previews, PreviewItem{
			App:     previewApp,
			Branch:  pState.Branch,
			Domain:  host,
			Commit:  commit,
			Running: a.running(ctx, previewApp),
		})
	}
	slices.SortFunc(status.Previews, func(x, y PreviewItem) int { return cmp.Compare(x.Branch, y.Branch) })
	return status, nil
}

func PreviewAddOnServer(dir, app, repo, domain, base string) (Preview, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Preview{}, err
	}
	domain = strings.ToLower(strings.TrimSpace(domain))
	if !protocol.ValidDomain(domain) {
		return Preview{}, fmt.Errorf("%q is not a domain name, like preview.example.com", domain)
	}
	unlock, err := a.lockApp(app)
	if err != nil {
		return Preview{}, err
	}
	defer unlock()
	state, err := a.load(app)
	if err != nil {
		return Preview{}, err
	}
	if state.PreviewOf != "" {
		return Preview{}, fmt.Errorf("%s is a preview of %s", app, state.PreviewOf)
	}
	if hasDomain(state.Domains, domain) {
		return Preview{}, fmt.Errorf("%s is already a domain of %s: previews need their own domain, like preview.%s", domain, app, domain)
	}
	repo, base, err = resolvePreviewRepoBase(state, repo, base)
	if err != nil {
		return Preview{}, err
	}
	publicKey, err := a.ensureDeployKey(app)
	if err != nil {
		return Preview{}, err
	}
	p, err := a.savePreviewConfig(app, repo, domain, base)
	if err != nil {
		return Preview{}, err
	}
	p.App = app
	p.PublicKey = publicKey
	return p, nil
}

func hasDomain(domains []Domain, domain string) bool {
	for _, line := range domains {
		if line.Domain == domain {
			return true
		}
	}
	return false
}

func resolvePreviewRepoBase(state App, repo, base string) (string, string, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" && state.Preview != nil {
		repo = state.Preview.Repo
	}
	if repo == "" && state.Follow != nil {
		repo = state.Follow.Repo
	}
	if repo == "" {
		return "", "", errors.New("no repo: pass --repo <url>, or follow a repo first")
	}
	if err := CheckRepo(repo); err != nil {
		return "", "", err
	}
	base = strings.TrimSpace(base)
	if base == "" && state.Preview != nil {
		base = state.Preview.Base
	}
	if base == "" && state.Follow != nil {
		base = state.Follow.Branch
	}
	if base == "" {
		base = "main"
	}
	if !validBranch(base) {
		return "", "", fmt.Errorf("%q is not a branch name", base)
	}
	return repo, base, nil
}

func (a *apps) savePreviewConfig(app, repo, domain, base string) (Preview, error) {
	var p Preview
	err := a.change(app, func(s *App) error {
		old := s.Preview
		if old == nil || old.Repo != repo || old.Domain != domain || old.Base != base {
			branches := map[string]string{}
			if old != nil && old.Repo == repo && old.Domain == domain {
				branches = maps.Clone(old.Branches)
			}
			s.Preview = &Preview{Repo: repo, Domain: domain, Base: base, Branches: branches}
		}
		p = *s.Preview
		return nil
	})
	return p, err
}

func PreviewCheckOnServer(ctx context.Context, dir, app string) (map[string]string, error) {
	if err := protocol.CheckName(app); err != nil {
		return nil, err
	}
	a := newApps(dir)
	p, ok, err := a.previewing(app)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s has no previews", app)
	}
	return newFollower(a, newBackups(a)).heads(ctx, p)
}

func PreviewRmOnServer(ctx context.Context, dir, app string) (Preview, error) {
	if err := protocol.CheckName(app); err != nil {
		return Preview{}, err
	}
	a := newApps(dir)
	unlock, err := a.lockApp(app)
	if err != nil {
		return Preview{}, err
	}
	p, ok, err := a.previewing(app)
	if err != nil {
		unlock()
		return Preview{}, err
	}
	if !ok {
		unlock()
		return Preview{}, fmt.Errorf("%s has no previews", app)
	}
	err = a.stopPreviewing(app)
	unlock()
	if err != nil {
		return Preview{}, err
	}
	return p, a.removePreviewsOf(ctx, app)
}

func (a *apps) stopPreviewing(app string) error {
	removeKey := false
	err := a.change(app, func(state *App) error {
		state.Preview = nil
		removeKey = state.Follow == nil || state.Follow.Image != ""
		return nil
	})
	if err != nil {
		return err
	}
	if removeKey {
		return a.removeDeployKey(app)
	}
	return nil
}

func (a *apps) removePreview(ctx context.Context, parentApp, previewApp string) error {
	if err := protocol.CheckName(previewApp); err != nil {
		return err
	}
	unlock, err := a.lockApp(previewApp)
	if err != nil {
		return err
	}
	defer unlock()
	if !exists(a.appFile(previewApp)) {
		return nil
	}
	state, err := a.load(previewApp)
	if err != nil {
		return err
	}
	if parentApp == "" || state.PreviewOf != parentApp {
		return fmt.Errorf("%s is not a preview of %s", previewApp, parentApp)
	}
	if err := a.downProject(ctx, previewApp, "--volumes", "--rmi", "all", "--remove-orphans"); err != nil {
		return err
	}
	return errors.Join(removeIfExists(a.routesFile(previewApp)), os.RemoveAll(a.appDir(previewApp)))
}

func (a *apps) removePreviewsOf(ctx context.Context, parentApp string) error {
	var errs error
	for _, previewApp := range a.previewAppsOf(parentApp) {
		errs = errors.Join(errs, a.removePreview(ctx, parentApp, previewApp))
	}
	return errs
}

func (fw *follower) lsRemoteHeads(ctx context.Context, app, repo string) (map[string]string, error) {
	out, err := fw.git(ctx, Follow{App: app}, "ls-remote", "--heads", "--", repo)
	if err != nil {
		return nil, err
	}
	return parseHeads(out), nil
}

func parseHeads(out string) map[string]string {
	branches := map[string]string{}
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		commit, ref, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		branch, ok := strings.CutPrefix(ref, "refs/heads/")
		if !ok || !validBranch(branch) {
			continue
		}
		branches[branch] = commit
	}
	return branches
}

func (fw *follower) roundPreviews(ctx context.Context) {
	for _, app := range fw.apps.names() {
		if ctx.Err() != nil {
			return
		}
		p, ok, err := fw.apps.previewing(app)
		if err != nil {
			slog.Warn("preview: read app state", "app", app, "error", err)
			continue
		}
		if !ok {
			continue
		}
		next := fw.lookPreviews(ctx, p)
		if next.Problem == p.Problem && next.ProblemBranch == p.ProblemBranch && maps.Equal(next.Branches, p.Branches) {
			continue
		}
		if _, err := fw.savePreview(p, next); err != nil {
			slog.Error("preview", "app", p.App, "error", err)
		}
	}
}

func (fw *follower) previewHooks() (
	func(context.Context, Preview) (map[string]string, error),
	func(context.Context, Preview, string, string, string) (string, error),
	func(context.Context, string, string) error,
) {
	headsFn := fw.heads
	if headsFn == nil {
		headsFn = func(ctx context.Context, p Preview) (map[string]string, error) {
			return fw.lsRemoteHeads(ctx, p.App, p.Repo)
		}
	}
	deployFn := fw.deployPreview
	if deployFn == nil {
		deployFn = fw.deployPreviewBranch
	}
	removeFn := fw.removePreview
	if removeFn == nil {
		removeFn = fw.apps.removePreview
	}
	return headsFn, deployFn, removeFn
}

func wantedPreviewBranches(remote map[string]string, base string) []string {
	wanted := make([]string, 0, len(remote))
	for branch := range remote {
		if branch != base {
			wanted = append(wanted, branch)
		}
	}
	slices.Sort(wanted)
	if len(wanted) > maxPreviews {
		wanted = wanted[:maxPreviews]
	}
	return wanted
}

func (fw *follower) pruneRemovedPreviews(ctx context.Context, parentApp string, activeApps map[string]bool, removeFn func(context.Context, string, string) error) {
	for _, previewApp := range fw.apps.previewAppsOf(parentApp) {
		if activeApps[previewApp] {
			continue
		}
		if err := removeFn(ctx, parentApp, previewApp); err != nil {
			slog.Error("preview: remove", "app", previewApp, "of", parentApp, "error", err)
		}
	}
}

func (fw *follower) lookPreviews(ctx context.Context, p Preview) Preview {
	headsFn, deployFn, removeFn := fw.previewHooks()
	cannotRead := fmt.Sprintf("%s: %s cannot read %s", p.App, build.Name, p.Repo)
	remote, err := headsFn(ctx, p)
	if err != nil {
		if ctx.Err() != nil {
			return p
		}
		return fw.previewProblem(ctx, p, cannotRead, "", err)
	}
	if p.Problem == cannotRead {
		p = fw.previewOver(ctx, p)
	}
	wanted := wantedPreviewBranches(remote, p.Base)
	activeApps := make(map[string]bool, len(wanted))
	nextBranches := make(map[string]string, len(wanted))
	for _, branch := range wanted {
		activeApps[previewName(p.App, branch)] = true
		if commit, ok := p.Branches[branch]; ok {
			nextBranches[branch] = commit
		}
	}
	fw.pruneRemovedPreviews(ctx, p.App, activeApps, removeFn)
	if p.Problem != "" && p.ProblemBranch != "" && !slices.Contains(wanted, p.ProblemBranch) {
		p = fw.previewOver(ctx, p)
	}
	for _, branch := range wanted {
		if ctx.Err() != nil {
			p.Branches = nextBranches
			return p
		}
		var stop bool
		p, stop = fw.syncPreviewBranch(ctx, p, branch, remote[branch], nextBranches, deployFn, removeFn)
		if stop {
			p.Branches = nextBranches
			return p
		}
	}
	p.Branches = nextBranches
	return p
}

func (fw *follower) syncPreviewBranch(
	ctx context.Context,
	p Preview,
	branch, head string,
	nextBranches map[string]string,
	deployFn func(context.Context, Preview, string, string, string) (string, error),
	removeFn func(context.Context, string, string) error,
) (Preview, bool) {
	if p.Branches[branch] == head {
		return p, false
	}
	previewApp := previewName(p.App, branch)
	if fw.previewNameTaken(p.App, previewApp) {
		nextBranches[branch] = head
		title := fmt.Sprintf("%s: cannot preview %s because %s already exists", p.App, branch, previewApp)
		return fw.previewProblem(ctx, p, title, branch, fmt.Errorf("%s already exists and is not a preview of %s", previewApp, p.App)), false
	}
	commit, err := deployFn(ctx, p, branch, previewApp, previewApp+"."+p.Domain)
	if ctx.Err() != nil || errors.Is(err, errPreviewStopped) {
		return p, true
	}
	candidate, title := nextPreviewCandidate(p, nextBranches, branch, head, commit, err)
	saved, saveErr := fw.savePreview(p, candidate)
	if saveErr != nil {
		slog.Error("preview", "app", p.App, "error", saveErr)
	} else if !saved {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		if rmErr := removeFn(cleanCtx, p.App, previewApp); rmErr != nil {
			slog.Error("preview: remove", "app", previewApp, "of", p.App, "error", rmErr)
		}
		cancel()
		return p, true
	}
	if err != nil {
		if commit != "" {
			nextBranches[branch] = commit
		}
		return fw.previewProblem(ctx, p, title, branch, err), false
	}
	tried := cmp.Or(commit, head)
	nextBranches[branch] = tried
	slog.Info("preview: deployed", "app", previewApp, "of", p.App, "branch", branch, "commit", short(tried))
	if p.Problem != "" && (p.ProblemBranch == branch || p.ProblemBranch == "") {
		p = fw.previewOver(ctx, p)
	}
	return p, false
}

func nextPreviewCandidate(p Preview, nextBranches map[string]string, branch, head, commit string, err error) (Preview, string) {
	candidate := p
	candidate.Branches = maps.Clone(nextBranches)
	if err != nil {
		if commit != "" {
			candidate.Branches[branch] = commit
		}
		title := fmt.Sprintf("%s: the preview deploy of %s from %s failed", p.App, short(cmp.Or(commit, head)), branch)
		candidate.Problem = title
		candidate.ProblemBranch = branch
		return candidate, title
	}
	candidate.Branches[branch] = cmp.Or(commit, head)
	if p.Problem != "" && (p.ProblemBranch == branch || p.ProblemBranch == "") {
		candidate.Problem = ""
		candidate.ProblemBranch = ""
	}
	return candidate, ""
}

func (fw *follower) previewNameTaken(parentApp, previewApp string) bool {
	if !exists(fw.apps.appDir(previewApp)) {
		return false
	}
	existing, err := fw.apps.load(previewApp)
	return err != nil || existing.PreviewOf != parentApp
}

func (fw *follower) previewProblem(ctx context.Context, p Preview, title, branch string, err error) Preview {
	if p.Problem != title {
		if fw.alert != nil {
			fw.alert(ctx, alert.Message{Event: "deploy", App: p.App, Title: title, Text: err.Error()})
		}
		p.Problem = title
	}
	p.ProblemBranch = branch
	return p
}

func (fw *follower) previewOver(ctx context.Context, p Preview) Preview {
	if fw.alert != nil {
		fw.alert(ctx, alert.Message{Event: "deploy", App: p.App, Title: "over: " + p.Problem, OK: true})
	}
	p.Problem = ""
	p.ProblemBranch = ""
	return p
}

func (fw *follower) savePreview(p, next Preview) (bool, error) {
	next.PublicKey = ""
	unlock, err := fw.apps.lockApp(p.App)
	if err != nil {
		return false, err
	}
	defer unlock()
	state, err := fw.apps.load(p.App)
	if err != nil {
		return false, err
	}
	if state.Current == 0 || !samePreviewConfig(state.Preview, p) {
		return false, nil
	}
	state.Preview = &next
	return true, writeState(fw.apps.appFile(p.App), state)
}

func (fw *follower) deployPreviewBranch(ctx context.Context, p Preview, branch, previewApp, host string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err := os.MkdirAll(fw.apps.tempDir(), 0o700); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(fw.apps.tempDir(), tempName("clone-*"))
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	subdir, err := fw.apps.previewSubdir(p)
	if err != nil {
		return "", err
	}
	commit, message, source, err := fw.archivePreviewBranch(ctx, Follow{App: p.App}, p.Repo, branch, subdir, work)
	if err != nil {
		return commit, err
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	envBytes, hadEnv, password, err := fw.apps.readParentPreviewSettings(p)
	if err != nil {
		return "", err
	}
	if err := fw.apps.preparePreviewApp(p.App, previewApp, branch, host, envBytes, hadEnv, password); err != nil {
		return commit, err
	}
	start := fw.apps.newStart(previewApp)
	start.SourceFile = source
	start.Folder = subdir
	start.Message = message
	start.Commit = commit
	start.Source = "preview"
	start.NoBackup = true
	runFn := fw.runPreviewDeploy
	if runFn == nil {
		runFn = func(ctx context.Context, start protocol.DeployStart) (Result, error) {
			return fw.apps.deployOnServer(ctx, nil, start, io.Discard)
		}
	}
	result, err := runFn(ctx, start)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return commit, whyFailed(previewApp, result, err)
}

func (a *apps) previewSubdir(p Preview) (string, error) {
	state, err := a.load(p.App)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", errPreviewStopped
		}
		return "", err
	}
	if state.Current == 0 || !samePreviewConfig(state.Preview, p) {
		return "", errPreviewStopped
	}
	if state.Follow == nil || state.Follow.Image != "" || state.Follow.Repo != p.Repo {
		return "", nil
	}
	return CleanFollowPath(state.Follow.Path)
}

func (fw *follower) archivePreviewBranch(ctx context.Context, parent Follow, repo, branch, subdir, work string) (commit, message, source string, err error) {
	clone := filepath.Join(work, "src")
	if _, err = fw.git(ctx, parent, "clone", "--quiet", "--depth=1", "--single-branch", "--branch="+branch, "--", repo, clone); err != nil {
		return "", "", "", err
	}
	commit, err = fw.git(ctx, parent, "-C", clone, "rev-parse", "HEAD")
	if err != nil {
		return "", "", "", err
	}
	target := "HEAD"
	if subdir != "" {
		if _, err = fw.git(ctx, parent, "-C", clone, "rev-parse", "HEAD:"+subdir+"/"); err != nil {
			return commit, "", "", err
		}
		target = "HEAD:" + subdir
	}
	message, err = fw.git(ctx, parent, "-C", clone, "log", "-1", "--format=%s")
	if err != nil {
		return commit, "", "", err
	}
	source = filepath.Join(work, "source.tar.gz")
	if _, err = fw.git(ctx, parent, "-C", clone, "archive", "--format=tar.gz", "--output="+source, target); err != nil {
		return commit, message, "", err
	}
	return commit, message, source, nil
}

func (a *apps) readParentPreviewSettings(p Preview) ([]byte, bool, *Password, error) {
	unlock, err := a.lockApp(p.App)
	if err != nil {
		return nil, false, nil, err
	}
	defer unlock()
	state, err := a.load(p.App)
	if err != nil {
		return nil, false, nil, err
	}
	if state.Current == 0 || !samePreviewConfig(state.Preview, p) {
		return nil, false, nil, errPreviewStopped
	}
	envBytes, readErr := os.ReadFile(a.envFile(p.App))
	hadEnv := readErr == nil
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return nil, false, nil, readErr
	}
	var password *Password
	if state.Password != nil {
		copied := *state.Password
		password = &copied
	}
	return envBytes, hadEnv, password, nil
}

func (a *apps) preparePreviewApp(parentApp, previewApp, branch, host string, envBytes []byte, hadEnv bool, password *Password) error {
	unlock, err := a.lockApp(previewApp)
	if err != nil {
		return err
	}
	defer unlock()
	if exists(a.appDir(previewApp)) {
		state, err := a.load(previewApp)
		if err != nil {
			return err
		}
		if state.PreviewOf != parentApp {
			return fmt.Errorf("%s already exists and is not a preview of %s", previewApp, parentApp)
		}
	}
	if owner := a.domainOwner(host); owner != "" && owner != previewApp {
		return fmt.Errorf("%s belongs to %s already", host, owner)
	}
	if err := os.MkdirAll(a.appDir(previewApp), 0o700); err != nil {
		return err
	}
	if hadEnv {
		if err := writeWhole(a.envFile(previewApp), envBytes); err != nil {
			return err
		}
	} else if err := os.Remove(a.envFile(previewApp)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return a.change(previewApp, func(s *App) error {
		s.PreviewOf = parentApp
		s.Branch = branch
		s.Domains = []Domain{{Domain: host}}
		s.Password = password
		return nil
	})
}
