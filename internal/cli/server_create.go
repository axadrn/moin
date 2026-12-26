package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/netutil"
	"github.com/axadrn/moin/internal/provider"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

var (
	sshWaitTimeout     = 3 * time.Minute
	sshWaitInterval    = 3 * time.Second
	newProvider        = provider.New
	setupCreatedServer = addServerTarget
	waitSSH            = waitForSSH
)

var defaultSSHKeyFiles = []string{
	"~/.ssh/id_ed25519.pub",
	"~/.ssh/id_ecdsa.pub",
	"~/.ssh/id_rsa.pub",
}

type createdServer struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Place    string `json:"place"`
	Size     string `json:"size"`
	ID       string `json:"id"`
	IP       string `json:"ip"`
	Target   string `json:"target"`
}

func createServer(ctx context.Context, c *Call) error {
	if len(c.Args) > 0 {
		return c.wrong()
	}
	log := c.Stdout
	if c.JSON() {
		log = colors(os.Stderr)
		ctx = onStderr(ctx, c.Stdin)
	}
	provName, err := resolveProvider(ctx, c.Flag("provider"))
	if err != nil {
		return err
	}
	pubKey, keyPath, err := resolveSSHKey(ctx, c.Flag("key"))
	if err != nil {
		return err
	}
	if name := c.Flag("name"); name != "" {
		if err := checkNewServerName(name); err != nil {
			return err
		}
	}
	if c.Flag("key") == "" {
		step(log, "using SSH key %s", keyPath)
	}
	if !isDefaultSSHKey(keyPath) {
		note(log, "Using custom SSH key "+keyPath+". Load its private key with ssh-add or ~/.ssh/config so ssh can log in.")
	}
	token, err := readProviderToken(ctx, c.Stdin, provName)
	if err != nil {
		return err
	}
	prov, err := newProvider(provName, token)
	if err != nil {
		return err
	}
	place, err := pickPlace(ctx, prov, provName, c.Flag("place"), log)
	if err != nil {
		return err
	}
	size, err := pickSize(ctx, prov, provName, place.ID, c.Flag("size"), log)
	if err != nil {
		return err
	}
	name, err := resolveNewServerName(ctx, provName, place.ID, size.ID, c.Flag("name"))
	if err != nil {
		return err
	}
	if err := confirm(ctx, c.Yes(), createServerQuestion(name, provName, place, size)); err != nil {
		return err
	}
	created, target, err := provisionServer(ctx, prov, provName, name, place, size, pubKey, log)
	if err != nil {
		return err
	}
	res, err := setupCreatedServer(ctx, target, name, true, c.Stdin, log)
	if err != nil {
		return err
	}
	return printCreatedServer(c, provName, place.ID, size.ID, created, res)
}

func createServerQuestion(name, provName string, place provider.Place, size provider.Size) string {
	if size.Price != "" {
		return fmt.Sprintf("Create %s on %s in %s (%s, %s)?", name, provName, place.ID, size.ID, size.Price)
	}
	return fmt.Sprintf("Create %s on %s in %s (%s)?", name, provName, place.ID, size.ID)
}

func provisionServer(ctx context.Context, prov provider.Provider, provName, name string, place provider.Place, size provider.Size, pubKey string, log io.Writer) (provider.Created, string, error) {
	var created provider.Created
	err := task(log, fmt.Sprintf("creating %s on %s", name, provName), func() error {
		var createErr error
		created, createErr = prov.Create(ctx, provider.Spec{
			Name:   name,
			Place:  place.ID,
			Size:   size.ID,
			SSHKey: pubKey,
		})
		return createErr
	})
	if err == nil {
		created.IP, err = validateCreatedIP(created.IP)
	}
	if err != nil {
		if created.ID != "" {
			warn(log, fmt.Sprintf("%s was created on %s (ID %s). Check or delete it in %s before trying again", name, provName, created.ID, provName))
		} else {
			warn(log, fmt.Sprintf("Look for %s in %s before you try again. It may already be there.", name, provName))
		}
		return provider.Created{}, "", err
	}
	target := "root@" + created.IP
	step(log, "%s created at %s", name, created.IP)
	err = task(log, "waiting for SSH on "+created.IP, func() error {
		return waitSSH(ctx, target)
	})
	if err != nil {
		return provider.Created{}, "", fmt.Errorf("SSH on %s did not answer in time: %w. Finish setup later with `%s server add %s --name %s`", created.IP, err, build.Name, target, name)
	}
	return created, target, nil
}

func printCreatedServer(c *Call, provName, placeID, sizeID string, created provider.Created, res addedServer) error {
	if c.JSON() {
		return printJSON(c.Stdout, createdServer{
			Name:     res.name,
			Provider: provName,
			Place:    placeID,
			Size:     sizeID,
			ID:       created.ID,
			IP:       created.IP,
			Target:   res.target,
		})
	}
	done(c.Stdout, "%s (%s) runs %s now. Deploy an app from its folder: `%s app deploy --app <app> --server %s`", res.name, created.IP, build.Name, build.Name, res.name)
	hint(c.Stdout, "Lock down SSH to Tailscale with", build.Name+" server secure --server "+res.name)
	return nil
}

func resolveProvider(ctx context.Context, given string) (string, error) {
	given = strings.ToLower(strings.TrimSpace(given))
	if given != "" {
		if slices.Contains(provider.Names, given) {
			return given, nil
		}
		return "", fmt.Errorf("unknown provider %q. Choose one of: %s", given, strings.Join(provider.Names, ", "))
	}
	on, ok := onTerminal(ctx)
	if !ok {
		return "", fmt.Errorf("pick a provider with --provider (%s)", strings.Join(provider.Names, ", "))
	}
	choices := make([]terminal.Choice, 0, len(provider.Names))
	for _, name := range provider.Names {
		env := provider.EnvVar(name)
		hintText := env
		if os.Getenv(env) != "" {
			hintText = env + " set"
		}
		choices = append(choices, terminal.Choice{Name: name, Hint: terminal.Muted.Render(hintText)})
	}
	index, err := on.pick(ctx, "Which provider?", choices, 0)
	if err != nil {
		return "", err
	}
	return provider.Names[index], nil
}

func resolveSSHKey(ctx context.Context, given string) (pub, path string, err error) {
	if given != "" {
		return readPublicKeyFile(given)
	}
	for _, candidate := range defaultSSHKeyFiles {
		file, err := fromHome(candidate)
		if err != nil {
			continue
		}
		body, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if _, err := daemon.PlainKey(string(body)); err == nil {
			return strings.TrimSpace(string(body)), candidate, nil
		}
	}
	on, ok := onTerminal(ctx)
	if !ok {
		return "", "", errors.New("no public SSH key found in ~/.ssh: pass one with --key <file.pub>, or create one with `ssh-keygen -t ed25519`")
	}
	answer, err := on.input(ctx, "Which public SSH key file?", "~/.ssh/id_ed25519.pub")
	if err != nil {
		return "", "", err
	}
	if answer == "" {
		return "", "", errors.New("no public SSH key, nothing changed")
	}
	return readPublicKeyFile(answer)
}

func isDefaultSSHKey(path string) bool {
	resolved, err := fromHome(path)
	if err != nil {
		return false
	}
	for _, candidate := range defaultSSHKeyFiles {
		def, err := fromHome(candidate)
		if err == nil && filepath.Clean(resolved) == filepath.Clean(def) {
			return true
		}
	}
	return false
}

func readPublicKeyFile(given string) (pub, path string, err error) {
	file, err := fromHome(given)
	if err != nil {
		return "", "", err
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return "", "", err
	}
	if _, err := daemon.PlainKey(string(body)); err != nil {
		return "", "", fmt.Errorf("%s is not a public SSH key: pass the .pub file, like ~/.ssh/id_ed25519.pub, never the private key", file)
	}
	return strings.TrimSpace(string(body)), given, nil
}

func readProviderToken(ctx context.Context, stdin io.Reader, provName string) (string, error) {
	envVar := provider.EnvVar(provName)
	if token := strings.TrimSpace(os.Getenv(envVar)); token != "" {
		return token, nil
	}
	token, err := readSecret(ctx, stdin, fmt.Sprintf("%s API token (%s):", provName, envVar))
	if err != nil {
		return "", err
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", fmt.Errorf("missing %s API token: set %s or pipe it on stdin", provName, envVar)
	}
	return token, nil
}

func pickPlace(ctx context.Context, prov provider.Provider, provName, given string, log io.Writer) (provider.Place, error) {
	var places []provider.Place
	err := task(log, "fetching locations from "+provName, func() error {
		var fetchErr error
		places, fetchErr = prov.Places(ctx)
		return fetchErr
	})
	if err != nil {
		return provider.Place{}, err
	}
	if len(places) == 0 {
		return provider.Place{}, fmt.Errorf("%s returned no available locations", provName)
	}
	if given != "" {
		if p, ok := findByID(places, func(p provider.Place) string { return p.ID }, given); ok {
			return p, nil
		}
		return provider.Place{}, fmt.Errorf("unknown place %q for %s. Available: %s", given, provName, joinIDs(places, 8, func(p provider.Place) string { return p.ID }))
	}
	on, ok := onTerminal(ctx)
	if !ok {
		return provider.Place{}, fmt.Errorf("pick a location with --place (%s)", joinIDs(places, 8, func(p provider.Place) string { return p.ID }))
	}
	choices := make([]terminal.Choice, 0, len(places))
	for _, p := range places {
		choices = append(choices, terminal.Choice{Name: p.ID, Hint: terminal.Muted.Render(p.Name)})
	}
	index, err := on.pick(ctx, "Which location?", choices, 0)
	if err != nil {
		return provider.Place{}, err
	}
	return places[index], nil
}

func pickSize(ctx context.Context, prov provider.Provider, provName, placeID, given string, log io.Writer) (provider.Size, error) {
	var sizes []provider.Size
	err := task(log, "fetching server sizes for "+placeID, func() error {
		var fetchErr error
		sizes, fetchErr = prov.Sizes(ctx, placeID)
		return fetchErr
	})
	if err != nil {
		return provider.Size{}, err
	}
	if len(sizes) == 0 {
		return provider.Size{}, fmt.Errorf("%s returned no available sizes for %s", provName, placeID)
	}
	if given != "" {
		if s, ok := findByID(sizes, func(s provider.Size) string { return s.ID }, given); ok {
			return s, nil
		}
		return provider.Size{}, fmt.Errorf("unknown size %q for %s in %s. Available: %s", given, provName, placeID, joinIDs(sizes, 8, func(s provider.Size) string { return s.ID }))
	}
	on, ok := onTerminal(ctx)
	if !ok {
		return provider.Size{}, fmt.Errorf("pick a size with --size (%s)", joinIDs(sizes, 8, func(s provider.Size) string { return s.ID }))
	}
	choices := make([]terminal.Choice, 0, len(sizes))
	for _, s := range sizes {
		hintText := s.Label
		if s.Price != "" {
			hintText += " · " + s.Price
		}
		choices = append(choices, terminal.Choice{Name: s.ID, Hint: terminal.Muted.Render(hintText)})
	}
	index, err := on.pick(ctx, "Which size?", choices, 0)
	if err != nil {
		return provider.Size{}, err
	}
	return sizes[index], nil
}

func resolveNewServerName(ctx context.Context, provName, placeID, sizeID, given string) (string, error) {
	if given == "" {
		on, ok := onTerminal(ctx)
		if !ok {
			return "", fmt.Errorf("the new server needs a name: `%s server create --provider %s --place %s --size %s --name <name>`", build.Name, provName, placeID, sizeID)
		}
		var err error
		if given, err = on.input(ctx, "Name for this server, like web-1?", ""); err != nil {
			return "", err
		}
	}
	if err := checkNewServerName(given); err != nil {
		return "", err
	}
	return given, nil
}

func checkNewServerName(name string) error {
	if err := protocol.CheckName(name); err != nil {
		return err
	}
	return nameFree(name, "")
}

func validateCreatedIP(raw string) (string, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("provider returned an invalid IP address %q", raw)
	}
	if !netutil.IsPublicIP(addr) {
		return "", fmt.Errorf("provider returned an unusable IP address %q", raw)
	}
	return addr.Unmap().String(), nil
}

func findByID[T any](items []T, id func(T) string, want string) (T, bool) {
	for _, item := range items {
		if strings.EqualFold(id(item), want) {
			return item, true
		}
	}
	var zero T
	return zero, false
}

func joinIDs[T any](items []T, limit int, id func(T) string) string {
	ids := make([]string, 0, min(len(items), limit))
	for i := 0; i < len(items) && i < limit; i++ {
		ids = append(ids, id(items[i]))
	}
	if len(items) > limit {
		return strings.Join(ids, ", ") + ", ..."
	}
	return strings.Join(ids, ", ")
}

func lastErrorLine(text string) string {
	last := ""
	for line := range strings.Lines(text) {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			last = trimmed
		}
	}
	return last
}

func waitForSSH(ctx context.Context, target string) error {
	waitCtx, cancel := context.WithTimeout(ctx, sshWaitTimeout)
	defer cancel()
	lastErr := ""
	for waitCtx.Err() == nil {
		var stderr bytes.Buffer
		cmd := exec.CommandContext(waitCtx, "ssh",
			"-o", "BatchMode=yes",
			"-o", "StrictHostKeyChecking=accept-new",
			"-o", "ConnectTimeout=5",
			"-o", "ControlPath=none",
			"--", target, "true",
		)
		cmd.Stderr = &stderr
		if cmd.Run() == nil {
			return nil
		}
		if line := lastErrorLine(stderr.String()); line != "" {
			lastErr = line
		}
		select {
		case <-waitCtx.Done():
		case <-time.After(sshWaitInterval):
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if lastErr != "" {
		return fmt.Errorf("timed out waiting for SSH (%s)", lastErr)
	}
	return errors.New("timed out waiting for SSH")
}
