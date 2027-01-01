package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

func manifestFileName() string {
	return build.Name + ".yml"
}

var initThing = Thing{
	Name: "init",
	Does: "Write " + manifestFileName() + ": where and how an app runs",
	Actions: []Action{
		{
			AnyServer: true,
			Does:      "Write " + manifestFileName() + ": asks where and how the app runs",
			Flags: []Flag{
				flagApp,
				flagServer,
				{"build", "<how>", strings.Join(protocol.Builds, ", ")},
				{"build-file", "<path>", "the Dockerfile or the compose file, like deploy/compose.yml"},
				{"image", "<image>", "the image to run, like ghcr.io/you/shop:${" + protocol.CommitVar + "}"},
				{"volume", "<folders>", "comma-separated folders to keep, like /app/data"},
				{"domain", "<domain>", "comma-separated domains, like example.com,www.example.com"},
				{"backups", "<schedule>", "backup schedule: hourly, 15m, daily, or off"},
				{"keep", "<time>", "how long to keep backups, like 7d"},
				{"files", "<yes|no>", "back up files in volumes too"},
				{"repo", "<repo>", "the git repo to deploy from (defaults to origin)"},
				{"branch", "<branch>", "deploy each push to this branch"},
				{"tag", "<pattern>", "deploy each new version tag, like v*"},
				{"file", "<name>", "file to write, like " + environmentFile("staging")},
				{"catalog", "<name>", "open-source app from the catalog, like umami"},
				{"dir", "<folder>", "folder for the catalog app (defaults to its name, . is here)"},
				{"force", "", "overwrite compose.yml and " + manifestFileName() + " when using --catalog"},
				flagYes,
				flagJSON,
			},
			Run: initManifest,
		},
	},
}

type initResult struct {
	File     string            `json:"file"`
	Manifest protocol.Manifest `json:"manifest"`
	Catalog  string            `json:"catalog,omitempty"`
	Compose  string            `json:"compose,omitempty"`
	Secrets  []string          `json:"secrets,omitempty"`
	Updated  bool              `json:"updated,omitempty"`
}

const catalogComposeFile = "compose.yml"

var initBackupChoices = []string{"hourly", "15m", "daily", "off"}

func environmentFile(environment string) string {
	return build.Name + "." + environment + ".yml"
}

func environmentOf(file string) string {
	name := strings.TrimSuffix(strings.TrimPrefix(file, build.Name+"."), "yml")
	return strings.TrimSuffix(name, ".")
}

type initRun struct {
	*Call
	dir      string
	file     string
	existed  bool
	catalog  string
	compose  []byte
	manifest protocol.Manifest
	before   []byte
}

func (r *initRun) path() string { return filepath.Join(r.dir, r.file) }

func initManifest(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	file := cmp.Or(c.Flag("file"), manifestFileName())
	if filepath.Base(file) != file {
		return fmt.Errorf("--file %s: run `%s init` in that folder, or name a file here like %s", file, build.Name, environmentFile("staging"))
	}
	r := &initRun{Call: c, dir: ".", file: file, catalog: strings.TrimSpace(c.Flag("catalog"))}
	if !protocol.IsManifestFile(r.file, manifestFileName()) {
		return fmt.Errorf("--file %s: name it %s or like %s", r.file, manifestFileName(), environmentFile("staging"))
	}
	on, ok := onTerminal(ctx)
	asks := ok && !c.Yes()
	var err error
	if r.catalog == "" && c.given("dir") {
		return errors.New("--dir goes with --catalog. Run init in the app's folder")
	}
	if r.catalog != "" {
		switch {
		case c.given("dir"):
			if r.dir = c.Flag("dir"); checkFolder(r.dir) != nil {
				return fmt.Errorf("--dir %s: use a folder inside this one, or .", r.dir)
			}
		case asks:
			if r.dir, err = askChecked(ctx, on, "Which folder? A dot is this one:", r.catalog, checkFolder); err != nil {
				return err
			}
		default:
			r.dir = r.catalog
		}
	}
	if err := checkFolderPath(r.dir); err != nil {
		return err
	}
	if r.compose, err = r.prepareCatalog(); err != nil {
		return err
	}
	if asks && !c.given("file") {
		if err := r.pickFile(ctx, on); err != nil {
			return err
		}
	}
	if err := r.prefill(ctx); err != nil {
		return err
	}
	if r.catalog != "" {
		r.manifest.From = protocol.Source{Kind: protocol.BuildCompose, Value: catalogComposeFile}
	}
	if err := r.takeFlags(ctx); err != nil {
		return err
	}
	if asks {
		if err := r.ask(ctx, on); err != nil {
			return err
		}
	}
	return r.write(ctx, c.Stdout)
}

func (r *initRun) pickFile(ctx context.Context, on tty) error {
	if _, err := os.Stat(r.path()); err != nil {
		return nil
	}
	index, err := on.pick(ctx, r.file+" is here already. What do you want?", []terminal.Choice{
		{Name: "Edit it"},
		{Name: "Add an environment", Hint: terminal.Muted.Render("the same code with its own domain, data and env, like staging")},
	}, 0)
	if err != nil || index == 0 {
		return err
	}
	name, err := askChecked(ctx, on, "Name of the environment:", "staging", protocol.CheckName)
	r.file = environmentFile(name)
	return err
}

func (r *initRun) prefill(ctx context.Context) error {
	existing, existed, err := readExistingManifest(r.path())
	if err != nil {
		return err
	}
	r.manifest, r.existed = existing, existed
	if existed {
		return nil
	}
	environment := environmentOf(r.file)
	base, found, err := readExistingManifest(filepath.Join(r.dir, manifestFileName()))
	if found && environment != "" {
		if shared := slices.IndexFunc(base.Volumes, path.IsAbs); shared >= 0 && !r.given("volume") {
			return fmt.Errorf("%s keeps its data in %s on the server, and %s would write there too. Pass --volume with folders of its own", manifestFileName(), base.Volumes[shared], environment)
		}
		r.manifest = base
		r.manifest.App = base.App + "-" + environment
		r.manifest.Domains, r.manifest.ServiceDomains = []string{}, nil
		r.manifest.Follow = &protocol.ManifestFollow{}
		return nil
	}
	if err != nil && environment != "" {
		return err
	}
	r.manifest = protocol.Manifest{
		App:     sanitizeAppName(cmp.Or(r.catalog, folderBase(r.dir)) + "-" + environment),
		From:    protocol.Source{Kind: protocol.BuildRailpack},
		Domains: []string{},
		Backups: "hourly",
		Follow:  &protocol.ManifestFollow{},
	}
	switch file := firstFile(r.dir, "compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml"); {
	case file != "":
		r.manifest.From = protocol.Source{Kind: protocol.BuildCompose, Value: file}
	case firstFile(r.dir, "Dockerfile") != "":
		r.manifest.From = protocol.Source{Kind: protocol.BuildDockerfile, Value: "Dockerfile"}
	}
	return nil
}

func setManifestSource(m *protocol.Manifest, kind string) {
	switch kind {
	case protocol.BuildDockerfile:
		m.From = protocol.Source{Kind: kind, Value: "Dockerfile"}
	case protocol.BuildCompose:
		m.From = protocol.Source{Kind: kind, Value: "compose.yml"}
	default:
		m.From = protocol.Source{Kind: kind}
	}
}

func folderBase(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	return filepath.Base(abs)
}

func firstFile(dir string, names ...string) string {
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return name
		}
	}
	return ""
}

func (r *initRun) takeFlags(ctx context.Context) error {
	m := &r.manifest
	m.App, m.Server = cmp.Or(r.App(), m.App), cmp.Or(r.Server(), m.Server)
	m.Backups, m.Keep = cmp.Or(r.Flag("backups"), m.Backups), cmp.Or(r.Flag("keep"), m.Keep)
	if r.given("build") && r.Flag("build") != m.Kind() {
		setManifestSource(m, r.Flag("build"))
		m.ServiceDomains = nil
	}
	if r.given("build-file") {
		switch m.Kind() {
		case protocol.BuildDockerfile, protocol.BuildCompose:
			m.From.Value = r.Flag("build-file")
		default:
			return errors.New("--build-file goes with --build dockerfile or --build compose")
		}
	}
	if r.given("image") {
		m.From = protocol.Source{Kind: protocol.BuildImage, Value: r.Flag("image")}
	}
	if r.given("volume") && m.Kind() == protocol.BuildCompose {
		return errors.New("--volume does not go with compose:. Write the volumes in the compose file")
	}
	if m.Backups == "off" && (r.given("keep") || r.given("files")) {
		return errors.New("--keep and --files do not go with backups: off")
	}
	if r.given("volume") {
		m.Volumes = keptFolders(r.Flag("volume"))
	}
	if r.given("domain") {
		m.Domains = commaList(strings.ToLower(r.Flag("domain")))
	}
	if r.given("files") {
		files := r.Flag("files") == "yes"
		if !files && r.Flag("files") != "no" {
			return errors.New("--files takes yes or no")
		}
		m.Files = &files
	}
	if r.given("branch") || r.given("tag") {
		repo := r.Flag("repo")
		if repo == "" && m.Follow != nil {
			repo = m.Follow.Repo
		}
		m.Follow = &protocol.ManifestFollow{Repo: cmp.Or(repo, originRepo(ctx, repoSourceDir(r.dir))), Branch: r.Flag("branch"), Tag: r.Flag("tag")}
	} else if r.given("repo") {
		return errors.New("--repo goes with --branch or --tag")
	}
	r.fit()
	return nil
}

func (r *initRun) fit() {
	m := &r.manifest
	switch {
	case m.Kind() == protocol.BuildCompose:
		m.Volumes = nil
	case m.Volumes == nil:
		m.Volumes = protocol.Volumes{}
	}
	if m.Backups == "off" {
		m.Keep, m.Files = "", nil
		return
	}
	m.Keep = cmp.Or(m.Keep, "7d")
	if m.Files == nil {
		m.Files = new(bool)
	}
}

func repoSourceDir(dir string) string {
	if _, err := os.Stat(dir); err != nil {
		return "."
	}
	return dir
}

func checkFolderPath(dir string) error {
	if dir == "." {
		return nil
	}
	part := ""
	for _, name := range strings.Split(filepath.Clean(dir), string(filepath.Separator)) {
		part = filepath.Join(part, name)
		info, err := os.Lstat(part)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("--dir %s goes through the symlink %s", dir, part)
		}
	}
	return nil
}

func originRepo(ctx context.Context, dir string) string {
	origin, _ := gitOutput(ctx, "-C", dir, "remote", "get-url", "origin")
	if !daemon.ValidRepo(origin) {
		return ""
	}
	return daemon.HTTPSRepo(origin)
}

func keptFolders(raw string) protocol.Volumes {
	volumes := protocol.Volumes{}
	for _, folder := range commaList(raw) {
		if !strings.Contains(folder, ":") && path.IsAbs(folder) {
			source := "./" + path.Base(folder)
			if slices.ContainsFunc(volumes, func(volume string) bool { return strings.HasPrefix(volume, source+":") }) {
				source = "." + path.Clean(folder)
			}
			folder = source + ":" + folder
		}
		volumes = append(volumes, folder)
	}
	return volumes
}

func commaList(raw string) []string {
	list := []string{}
	for part := range strings.SplitSeq(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			list = append(list, part)
		}
	}
	return list
}

func (r *initRun) ask(ctx context.Context, on tty) error {
	for _, step := range []func(context.Context, tty) error{r.askPlace, r.askBuild, r.askVolumes, r.askDomains, r.askBackups, r.askFollow} {
		if err := step(ctx, on); err != nil {
			return err
		}
		r.fit()
	}
	return nil
}

func (r *initRun) askPlace(ctx context.Context, on tty) (err error) {
	m := &r.manifest
	if !r.given("app") {
		if m.App, err = askChecked(ctx, on, "App name:", m.App, protocol.CheckName); err != nil {
			return err
		}
	}
	if !r.given("server") {
		m.Server, err = askInitServer(ctx, on, m.Server)
	}
	return err
}

var buildChoices = []terminal.Choice{
	{Name: protocol.BuildRailpack, Hint: "no Dockerfile needed: Node, Python, PHP, Go, Ruby, static sites and more"},
	{Name: protocol.BuildDockerfile, Hint: "your Dockerfile, one container"},
	{Name: protocol.BuildCompose, Hint: "your compose file: a database, a worker, several services"},
	{Name: protocol.BuildImage, Hint: "an image your CI or someone else built"},
}

func (r *initRun) askBuild(ctx context.Context, on tty) error {
	m := &r.manifest
	if r.catalog != "" {
		return nil
	}
	kind := m.Kind()
	if !r.given("build") {
		before := kind
		choices := make([]terminal.Choice, len(buildChoices))
		for i, choice := range buildChoices {
			choices[i] = terminal.Choice{Name: choice.Name, Hint: terminal.Muted.Render(choice.Hint)}
		}
		index, err := on.pick(ctx, "How does it run?", choices, max(slices.Index(protocol.Builds, before), 0))
		if err != nil {
			return err
		}
		picked := protocol.Builds[index]
		if picked != before {
			setManifestSource(m, picked)
			m.ServiceDomains = nil
		}
		kind = picked
	}
	if kind == "" && r.given("build") {
		kind = r.Flag("build")
	}
	var err error
	switch kind {
	case protocol.BuildImage:
		if r.given("image") {
			return nil
		}
		m.From.Value, err = askChecked(ctx, on, "Which image? ${"+protocol.CommitVar+"} is this commit, ${"+protocol.TagVar+"} the release tag:", cmp.Or(m.From.Value, "ghcr.io/you/"+m.App+":${"+protocol.CommitVar+"}"), protocol.CheckImage)
	case protocol.BuildDockerfile:
		if r.given("build-file") {
			return nil
		}
		m.From.Value, err = askChecked(ctx, on, "Which Dockerfile?", cmp.Or(m.From.Value, "Dockerfile"), checkSubpath)
	case protocol.BuildCompose:
		if r.given("build-file") {
			return nil
		}
		m.From.Value, err = askChecked(ctx, on, "Which compose file?", cmp.Or(m.From.Value, "compose.yml"), checkSubpath)
	}
	return err
}

func checkFolder(name string) error {
	if name == "." {
		return nil
	}
	return checkSubpath(name)
}

func checkSubpath(name string) error {
	_, err := protocol.CleanSubpath(name)
	return err
}

func (r *initRun) askVolumes(ctx context.Context, on tty) error {
	m := &r.manifest
	if m.Kind() == protocol.BuildCompose || r.given("volume") {
		return nil
	}
	answer, err := askChecked(ctx, on, "Folders to keep between deploys, like /app/data (comma-separated, empty for none):", strings.Join(m.Volumes, ", "), func(raw string) error {
		_, err := protocol.CleanVolumes(keptFolders(raw))
		return err
	})
	m.Volumes = keptFolders(answer)
	return err
}

func (r *initRun) askDomains(ctx context.Context, on tty) error {
	if r.given("domain") {
		return nil
	}
	answer, err := askChecked(ctx, on, "Domains (comma-separated, empty for none):", strings.Join(r.manifest.Domains, ", "), func(raw string) error {
		return protocol.CheckDomains(commaList(strings.ToLower(raw)))
	})
	r.manifest.Domains = commaList(strings.ToLower(answer))
	return err
}

func (r *initRun) askBackups(ctx context.Context, on tty) (err error) {
	m := &r.manifest
	if !r.given("backups") {
		if m.Backups, err = pickInit(ctx, on, "Backups:", initBackupChoices, m.Backups); err != nil {
			return err
		}
	}
	if m.Backups == "off" {
		return nil
	}
	if !r.given("keep") {
		if m.Keep, err = askChecked(ctx, on, "Keep backups for:", cmp.Or(m.Keep, "7d"), protocol.CheckKeep); err != nil {
			return err
		}
	}
	if r.given("files") {
		return nil
	}
	cursor := 0
	if m.Files != nil && *m.Files {
		cursor = 1
	}
	index, err := on.pick(ctx, "What to back up:", []terminal.Choice{{Name: "Databases"}, {Name: "Databases and files", Hint: terminal.Muted.Render("uploads and everything else in the kept folders")}}, cursor)
	files := index == 1
	m.Files = &files
	return err
}

func (r *initRun) askFollow(ctx context.Context, on tty) error {
	if r.given("branch") || r.given("tag") {
		return nil
	}
	follow := *r.manifest.Follow
	cursor := 0
	if follow.Branch != "" {
		cursor = 1
	}
	if follow.Tag != "" {
		cursor = 2
	}
	index, err := on.pick(ctx, "When to deploy:", []terminal.Choice{
		{Name: "By hand", Hint: terminal.Muted.Render("with " + build.Name + " app deploy")},
		{Name: "On every push to a branch"},
		{Name: "On every new version tag", Hint: terminal.Muted.Render("like v1.2.0")},
	}, cursor)
	if err != nil {
		return err
	}
	r.manifest.Follow = &protocol.ManifestFollow{}
	if index == 0 {
		return nil
	}
	repo, err := askChecked(ctx, on, "Which repo?", cmp.Or(follow.Repo, originRepo(ctx, repoSourceDir(r.dir))), daemon.CheckRepo)
	if err != nil {
		return err
	}
	next := &protocol.ManifestFollow{Repo: repo}
	if index == 1 {
		branch, _ := gitOutput(ctx, "-C", repoSourceDir(r.dir), "branch", "--show-current")
		next.Branch, err = askChecked(ctx, on, "Which branch?", cmp.Or(follow.Branch, branch, "main"), daemon.CheckBranch)
	} else {
		next.Tag, err = askChecked(ctx, on, "Which tags? * is the version number:", cmp.Or(follow.Tag, "v*"), protocol.CheckTag)
	}
	r.manifest.Follow = next
	return err
}

func (r *initRun) prepareCatalog() ([]byte, error) {
	if r.catalog == "" {
		return nil, nil
	}
	if r.given("build") || r.given("build-file") || r.given("image") {
		return nil, errors.New("--catalog brings its own compose.yml: leave out --build, --build-file and --image")
	}
	compose, ok := catalog.Compose(r.catalog)
	if !ok {
		return nil, fmt.Errorf("the catalog has no %s: see them with `%s catalog`", r.catalog, build.Name)
	}
	if err := checkRegularOrMissing(filepath.Join(r.dir, catalogComposeFile)); err != nil {
		return nil, err
	}
	if there := firstFile(r.dir, catalogComposeFile, r.file); there != "" && !r.On("force") {
		return nil, fmt.Errorf("%s already exists: pass --force to overwrite it", filepath.Join(r.dir, there))
	}
	return compose, nil
}

func checkRegularOrMissing(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
		return fmt.Errorf("%s must be a regular file, not a symlink or directory", path)
	}
	return nil
}

func readExistingManifest(path string) (protocol.Manifest, bool, error) {
	if err := checkRegularOrMissing(path); err != nil {
		return protocol.Manifest{}, false, err
	}
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return protocol.Manifest{}, false, nil
	}
	if err != nil {
		return protocol.Manifest{}, false, err
	}
	m, err := protocol.ParseManifest(body)
	if err != nil {
		return protocol.Manifest{}, false, fmt.Errorf("%s: %w", path, err)
	}
	return m, true, nil
}

func askChecked(ctx context.Context, on tty, question, value string, check func(string) error) (string, error) {
	for {
		answer, err := on.input(ctx, question, value)
		if err != nil {
			return "", err
		}
		if err := check(answer); err != nil {
			warn(on.out, err.Error())
			value = answer
			continue
		}
		return answer, nil
	}
}

func askInitServer(ctx context.Context, on tty, fallback string) (string, error) {
	servers, _ := loadServers()
	if len(servers) == 0 {
		return askChecked(ctx, on, "Server name:", fallback, protocol.CheckName)
	}
	return pickInit(ctx, on, "Server:", servers, fallback)
}

func pickInit(ctx context.Context, on tty, question string, options []string, fallback string) (string, error) {
	if fallback != "" && !slices.Contains(options, fallback) {
		options = append([]string{fallback}, options...)
	}
	choices := make([]terminal.Choice, 0, len(options))
	for _, option := range options {
		choices = append(choices, terminal.Choice{Name: option})
	}
	index, err := on.pick(ctx, question, choices, max(slices.Index(options, fallback), 0))
	if err != nil {
		return "", err
	}
	return options[index], nil
}

func (r *initRun) write(ctx context.Context, stdout io.Writer) error {
	formatted, err := protocol.FormatManifest(r.manifest)
	if err != nil {
		return err
	}
	if r.before, err = os.ReadFile(r.path()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if r.manifest, err = protocol.ParseManifest(formatted); err != nil {
		return err
	}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return err
	}
	result := initResult{File: r.path(), Manifest: r.manifest, Catalog: r.catalog, Updated: r.existed}
	if r.catalog != "" {
		rendered, secrets := renderCatalogCompose(r.compose, r.manifest.Domains)
		result.Compose, result.Secrets = filepath.Join(r.dir, catalogComposeFile), secrets
		if err := os.WriteFile(result.Compose, rendered, 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(r.path(), formatted, 0o644); err != nil {
		return err
	}
	if r.JSON() {
		return printJSON(stdout, result)
	}
	return r.printSummary(ctx, stdout, result)
}

func (r *initRun) printSummary(ctx context.Context, stdout io.Writer, result initResult) error {
	verb, commitVerb := "Wrote", "add"
	if r.existed {
		verb, commitVerb = "Updated", "update"
	}
	done(stdout, "%s %s", verb, result.File)
	if r.catalog != "" {
		done(stdout, "Wrote %s (from catalog %s)", result.Compose, r.catalog)
	}
	if gone := lostLines(r.before, r.manifest); gone != "" {
		fmt.Fprintln(stdout, terminal.Warn(gone+" of the old "+r.file+" are gone. `git diff` shows them."))
	}
	files := []string{r.file}
	if name := r.manifest.SourceFile(); name != "" && firstFile(r.dir, name) == "" {
		fmt.Fprintln(stdout, terminal.Warn(name+" is not here yet. Write it before you deploy."))
	} else if name != "" {
		files = append(files, name)
	}
	if len(result.Secrets) > 0 {
		fmt.Fprintln(stdout)
		note(stdout, "Set required secrets before deploying:")
		for _, name := range result.Secrets {
			fmt.Fprintln(stdout, "  "+command(stdout, secretLine(name, r.manifest.App, r.manifest.Server)))
		}
	}
	changed, unstaged, steps, manifestPath := files, files, []string{}, r.path()
	inDir := r.dir != "." && r.dir != ""
	if _, err := gitOutput(ctx, "-C", r.dir, "rev-parse", "--git-dir"); err != nil {
		if inDir {
			steps = append(steps, "cd "+runner.ShellWord(r.dir))
		}
		steps, manifestPath = append(steps, "git init"), r.file
	} else if changed, unstaged, err = changedFiles(ctx, r.dir, files); err != nil {
		return err
	} else if inDir {
		steps = append(steps, "cd "+runner.ShellWord(r.dir))
		changed, err = relativeFiles(r.dir, changed)
		if err != nil {
			return err
		}
		unstaged, err = relativeFiles(r.dir, unstaged)
		if err != nil {
			return err
		}
		manifestPath = r.file
	}
	fmt.Fprintln(stdout)
	if len(changed) > 0 {
		steps = append(steps, commitLine(commitVerb, changed, unstaged))
		hint(stdout, "Commit it:", strings.Join(steps, " && "))
	}
	deploy := build.Name + " app deploy"
	if r.file != manifestFileName() {
		deploy += " --file " + runner.ShellWord(manifestPath)
	}
	hint(stdout, "Then deploy:", deploy)
	return nil
}

func relativeFiles(dir string, files []string) ([]string, error) {
	rel := make([]string, len(files))
	for i, file := range files {
		var err error
		if rel[i], err = filepath.Rel(dir, file); err != nil {
			return nil, err
		}
	}
	return rel, nil
}

func lostLines(before []byte, now protocol.Manifest) string {
	lost := []string{}
	old, err := protocol.ParseManifest(before)
	if err == nil && len(old.Volumes) > 0 && now.Volumes == nil {
		lost = append(lost, "volumes ("+strings.Join(old.Volumes, ", ")+")")
	}
	if err == nil && len(old.ServiceDomains) > 0 && now.ServiceDomains == nil {
		lost = append(lost, "service_domains")
	}
	if bytes.HasPrefix(before, []byte("#")) || bytes.Contains(before, []byte("\n#")) || bytes.Contains(before, []byte(" #")) {
		lost = append(lost, "comments")
	}
	return strings.Join(lost, " and ")
}

func sanitizeAppName(raw string) string {
	clean := []rune(strings.ToLower(raw))
	for i, letter := range clean {
		if (letter < 'a' || letter > 'z') && (letter < '0' || letter > '9') {
			clean[i] = '-'
		}
	}
	name := strings.Trim(string(clean[:min(len(clean), 63)]), "-")
	if !protocol.ValidName(name) {
		return ""
	}
	return name
}

func renderCatalogCompose(compose []byte, domains []string) ([]byte, []string) {
	secrets := catalog.Secrets(compose)
	for _, address := range []struct{ name, before string }{{catalog.URLVar, "https://"}, {catalog.DomainVar, ""}} {
		place := []byte("${" + address.name + "}")
		if !bytes.Contains(compose, place) {
			continue
		}
		if len(domains) == 0 {
			secrets = append(secrets, address.name)
			continue
		}
		compose = bytes.ReplaceAll(compose, place, []byte("${"+address.name+":-"+address.before+domains[0]+"}"))
	}
	return compose, secrets
}

func secretLine(name, app, server string) string {
	set := build.Name + " env set " + name + " --app " + app + " --server " + server
	switch {
	case name == catalog.URLVar || name == catalog.DomainVar || name == "ADMIN_PASSWORD":
		return set
	case strings.HasSuffix(name, "_HEX16"):
		return "openssl rand -hex 16 | " + set
	}
	return "openssl rand -hex 32 | " + set
}
