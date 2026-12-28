package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

func manifestFileName() string {
	return build.Name + ".yml"
}

var initThing = Thing{
	Name: "init",
	Does: "Create or edit " + manifestFileName() + " (use --catalog for a ready dev app)",
	Actions: []Action{
		{
			AnyServer: true,
			Does:      "Create or edit " + manifestFileName() + " (use --catalog for a ready dev app)",
			Flags: []Flag{
				flagApp,
				flagServer,
				{"domain", "<domain>", "comma-separated domains, like example.com,www.example.com"},
				{"backups", "<schedule>", "backup schedule: hourly, 15m, daily, or off"},
				{"catalog", "<name>", "ready dev app from the catalog, like umami"},
				{"dir", "<path>", "target directory (defaults to .)"},
				{"force", "", "overwrite existing compose.yml when using --catalog"},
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

var initBackupChoices = []string{"hourly", "15m", "daily", "off"}

func initManifest(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	dir := cmp.Or(c.Flag("dir"), ".")
	catalogSlug := strings.TrimSpace(c.Flag("catalog"))
	compose, composePath, err := prepareInitCatalog(dir, catalogSlug, c.On("force"))
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(dir, manifestFileName())
	existing, existed, err := readExistingManifest(manifestPath)
	if err != nil {
		return err
	}
	manifest, err := collectInitManifest(ctx, c, dir, catalogSlug, existing, existed)
	if err != nil {
		return err
	}
	return writeInitFiles(c.Stdout, manifestPath, manifest, catalogSlug, compose, composePath, existed, c.JSON())
}

func runInitForFile(ctx context.Context, on tty, manifestPath string, stdout io.Writer) error {
	dir := filepath.Dir(manifestPath)
	existing, existed, err := readExistingManifest(manifestPath)
	if err != nil {
		return err
	}
	defaultApp := cmp.Or(existing.App, defaultInitAppName(dir, ""))
	defaultBackups := cmp.Or(existing.Backups, "hourly")
	manifest := existing
	manifest.App, err = askInitApp(ctx, on, defaultApp)
	if err != nil {
		return err
	}
	manifest.Server, err = askInitServer(ctx, on, existing.Server)
	if err != nil {
		return err
	}
	manifest.Domains, err = askInitDomains(ctx, on, existing.Domains)
	if err != nil {
		return err
	}
	manifest.Backups, err = askInitBackups(ctx, on, defaultBackups)
	if err != nil {
		return err
	}
	return writeInitFiles(stdout, manifestPath, manifest, "", nil, "", existed, false)
}

var composeFileNames = []string{"compose.yml", "compose.yaml", "docker-compose.yml", "docker-compose.yaml"}

func prepareInitCatalog(dir, slug string, force bool) ([]byte, string, error) {
	if slug == "" {
		return nil, "", nil
	}
	compose, ok := catalog.Compose(slug)
	if !ok {
		return nil, "", fmt.Errorf("the catalog has no %s: see them with `%s catalog`", slug, build.Name)
	}
	composePath := filepath.Join(dir, "compose.yml")
	for _, name := range composeFileNames {
		candidate := filepath.Join(dir, name)
		info, err := os.Lstat(candidate)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, "", fmt.Errorf("%s is a symlink: remove it first", candidate)
		}
		if name != "compose.yml" {
			return nil, "", fmt.Errorf("%s already exists and would take precedence over compose.yml: remove it first", candidate)
		}
		if !force {
			return nil, "", fmt.Errorf("%s already exists: pass --force to overwrite it", candidate)
		}
	}
	return compose, composePath, nil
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

func collectInitManifest(ctx context.Context, c *Call, dir, catalogSlug string, existing protocol.Manifest, existed bool) (protocol.Manifest, error) {
	manifest := existing
	defaultApp := cmp.Or(c.App(), existing.App, defaultInitAppName(dir, catalogSlug))
	defaultServer := cmp.Or(c.Server(), existing.Server)
	defaultDomains := existing.Domains
	if c.given("domain") {
		defaultDomains = parseCommaDomains(c.Flag("domain"))
	}
	defaultBackups := existing.Backups
	if c.given("backups") {
		defaultBackups = c.Flag("backups")
	} else if !existed && defaultBackups == "" {
		defaultBackups = "hourly"
	}
	if on, ok := onTerminal(ctx); ok && !c.Yes() {
		return promptInitManifest(ctx, on, c, manifest, defaultApp, defaultServer, defaultDomains, defaultBackups)
	}
	manifest.App = defaultApp
	manifest.Server = defaultServer
	manifest.Domains = defaultDomains
	manifest.Backups = defaultBackups
	if manifest.App == "" {
		return protocol.Manifest{}, errors.New("app name is required: pass --app <name>")
	}
	if manifest.Server == "" {
		return protocol.Manifest{}, errors.New("server name is required: pass --server <server>")
	}
	return manifest, nil
}

func promptInitManifest(ctx context.Context, on tty, c *Call, manifest protocol.Manifest, defaultApp, defaultServer string, defaultDomains []string, defaultBackups string) (protocol.Manifest, error) {
	var err error
	manifest.App = defaultApp
	if !c.given("app") {
		if manifest.App, err = askInitApp(ctx, on, defaultApp); err != nil {
			return protocol.Manifest{}, err
		}
	}
	manifest.Server = defaultServer
	if !c.given("server") {
		if manifest.Server, err = askInitServer(ctx, on, defaultServer); err != nil {
			return protocol.Manifest{}, err
		}
	}
	manifest.Domains = defaultDomains
	if !c.given("domain") {
		if manifest.Domains, err = askInitDomains(ctx, on, defaultDomains); err != nil {
			return protocol.Manifest{}, err
		}
	}
	manifest.Backups = defaultBackups
	if !c.given("backups") {
		if manifest.Backups, err = askInitBackups(ctx, on, cmp.Or(defaultBackups, "hourly")); err != nil {
			return protocol.Manifest{}, err
		}
	}
	return manifest, nil
}

func askInitApp(ctx context.Context, on tty, fallback string) (string, error) {
	value := fallback
	for {
		answer, err := on.input(ctx, "App name:", value)
		if err != nil {
			return "", err
		}
		if err := protocol.CheckName(answer); err != nil {
			warn(on.out, err.Error())
			value = answer
			continue
		}
		return answer, nil
	}
}

func askInitServer(ctx context.Context, on tty, fallback string) (string, error) {
	servers, _ := loadServers()
	if len(servers) > 0 {
		return pickInitServer(ctx, on, servers, fallback)
	}
	value := fallback
	for {
		answer, err := on.input(ctx, "Server name:", value)
		if err != nil {
			return "", err
		}
		if err := protocol.CheckName(answer); err != nil {
			warn(on.out, err.Error())
			value = answer
			continue
		}
		return answer, nil
	}
}

func pickInitServer(ctx context.Context, on tty, servers []string, fallback string) (string, error) {
	options := slices.Clone(servers)
	if fallback != "" && !slices.Contains(options, fallback) {
		options = append([]string{fallback}, options...)
	}
	choices := make([]terminal.Choice, 0, len(options))
	cursor := 0
	for i, name := range options {
		if name == fallback {
			cursor = i
		}
		choices = append(choices, terminal.Choice{Name: name})
	}
	index, err := on.pick(ctx, "Server:", choices, cursor)
	if err != nil {
		return "", err
	}
	return options[index], nil
}

func askInitDomains(ctx context.Context, on tty, existing []string) ([]string, error) {
	value := strings.Join(existing, ", ")
	for {
		answer, err := on.input(ctx, "Domains (comma-separated, optional):", value)
		if err != nil {
			return nil, err
		}
		domains := parseCommaDomains(answer)
		if err := validateInitDomains(domains); err != nil {
			warn(on.out, err.Error())
			value = answer
			continue
		}
		return domains, nil
	}
}

func validateInitDomains(domains []string) error {
	seen := map[string]bool{}
	for _, d := range domains {
		if !protocol.ValidDomain(d) {
			return fmt.Errorf("%q is not a valid domain", d)
		}
		if seen[d] {
			return fmt.Errorf("%s is listed twice", d)
		}
		seen[d] = true
	}
	return nil
}

func askInitBackups(ctx context.Context, on tty, fallback string) (string, error) {
	options := slices.Clone(initBackupChoices)
	if fallback != "" && !slices.Contains(options, fallback) {
		options = append([]string{fallback}, options...)
	}
	choices := make([]terminal.Choice, 0, len(options))
	cursor := 0
	for i, each := range options {
		if each == fallback {
			cursor = i
		}
		choices = append(choices, terminal.Choice{Name: each})
	}
	index, err := on.pick(ctx, "Backups:", choices, cursor)
	if err != nil {
		return "", err
	}
	return options[index], nil
}

func writeInitFiles(stdout io.Writer, manifestPath string, manifest protocol.Manifest, catalogSlug string, compose []byte, composePath string, existed, asJSON bool) error {
	formatted, err := protocol.FormatManifest(manifest)
	if err != nil {
		return err
	}
	normalized, err := protocol.ParseManifest(formatted)
	if err != nil {
		return err
	}
	if dir := filepath.Dir(manifestPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := checkRegularOrMissing(manifestPath); err != nil {
		return err
	}
	var secrets []string
	if catalogSlug != "" {
		if err := checkRegularOrMissing(composePath); err != nil {
			return err
		}
		rendered, needed := renderCatalogCompose(compose, normalized.Domains)
		if err := os.WriteFile(composePath, rendered, 0o644); err != nil {
			return err
		}
		secrets = needed
	}
	if err := os.WriteFile(manifestPath, formatted, 0o644); err != nil {
		return err
	}
	if asJSON {
		return printJSON(stdout, initResult{
			File:     manifestPath,
			Manifest: normalized,
			Catalog:  catalogSlug,
			Compose:  composePath,
			Secrets:  secrets,
			Updated:  existed,
		})
	}
	printInitSummary(stdout, manifestPath, normalized, catalogSlug, composePath, secrets, existed)
	return nil
}

func printInitSummary(stdout io.Writer, manifestPath string, manifest protocol.Manifest, catalogSlug, composePath string, secrets []string, existed bool) {
	verb := "Wrote"
	commitVerb := "add"
	if existed {
		verb = "Updated"
		commitVerb = "update"
	}
	done(stdout, "%s %s", verb, manifestPath)
	filesToAdd := manifestPath
	if catalogSlug != "" {
		done(stdout, "Wrote %s (from catalog %s)", composePath, catalogSlug)
		filesToAdd = manifestPath + " " + composePath
	} else if !hasAnyComposeFile(filepath.Dir(manifestPath)) {
		fmt.Fprintln(stdout, terminal.Warn("No compose.yml found (stateless deploy): files inside the container reset on next deploy. Add compose.yml with volumes: to persist SQLite or uploads."))
	}
	if len(secrets) > 0 {
		fmt.Fprintln(stdout)
		note(stdout, "Set required secrets before deploying:")
		for _, name := range secrets {
			fmt.Fprintln(stdout, "  "+command(stdout, build.Name+" env set "+name+" --app "+manifest.App+" --server "+manifest.Server))
		}
	}
	fmt.Fprintln(stdout)
	hint(stdout, "Commit it:", fmt.Sprintf("git add %s && git commit -m \"%s %s\"", filesToAdd, commitVerb, filepath.Base(manifestPath)))
	hint(stdout, "Then deploy:", build.Name+" app deploy")
}

func defaultInitAppName(dir, catalogSlug string) string {
	if catalogSlug != "" {
		return sanitizeAppName(catalogSlug)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	return sanitizeAppName(filepath.Base(abs))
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

func hasAnyComposeFile(dir string) bool {
	for _, name := range composeFileNames {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func renderCatalogCompose(compose []byte, domains []string) ([]byte, []string) {
	rendered := bytes.ReplaceAll(compose, []byte("${VERSION}"), []byte("${VERSION:-latest}"))
	secrets := catalog.Secrets(compose)
	if len(domains) > 0 {
		primary := domains[0]
		rendered = bytes.ReplaceAll(rendered, []byte("${APP_URL}"), []byte("${APP_URL:-https://"+primary+"}"))
		rendered = bytes.ReplaceAll(rendered, []byte("${APP_DOMAIN}"), []byte("${APP_DOMAIN:-"+primary+"}"))
		return rendered, secrets
	}
	if bytes.Contains(rendered, []byte("${APP_URL}")) && !slices.Contains(secrets, catalog.URLVar) {
		secrets = append(secrets, catalog.URLVar)
	}
	if bytes.Contains(rendered, []byte("${APP_DOMAIN}")) && !slices.Contains(secrets, catalog.DomainVar) {
		secrets = append(secrets, catalog.DomainVar)
	}
	slices.Sort(secrets)
	return rendered, secrets
}

func parseCommaDomains(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		d := strings.ToLower(strings.TrimSpace(part))
		if d != "" {
			out = append(out, d)
		}
	}
	return out
}
