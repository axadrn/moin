package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"github.com/axadrn/moin/protocol"
)

type Deploy struct {
	App      string
	Source   io.Reader
	Folder   string
	Manifest string
	Message  string
	Image    string
	NoBackup bool
}

type Result struct {
	App                string          `json:"app"`
	Deploy             int             `json:"deploy"`
	From               int             `json:"from,omitempty"`
	Addresses          []string        `json:"addresses"`
	Databases          []string        `json:"databases,omitempty"`
	Published          []PublishedPort `json:"published,omitempty"`
	PublicAddresses    []string        `json:"public_addresses,omitempty"`
	CertificatePending []string        `json:"certificate_pending,omitempty"`
	DeployKey          string          `json:"deploy_key,omitempty"`
	FollowRepo         string          `json:"follow_repo,omitempty"`
}

func DeployOnServer(ctx context.Context, dir string, d Deploy, out io.Writer) (Result, error) {
	if err := protocol.CheckName(d.App); err != nil {
		return Result{}, err
	}
	a := newApps(dir)
	start := a.newStart(d.App)
	file, err := a.receiveSource(d.Source)
	if err != nil {
		return Result{}, err
	}
	defer os.Remove(file)
	start.SourceFile, start.Folder, start.Manifest, start.Message = file, d.Folder, d.Manifest, d.Message
	start.Source, start.NoBackup = "computer", d.NoBackup
	if d.Image != "" {
		image, err := a.pinImage(ctx, d.App, d.Image)
		if err != nil {
			return Result{}, err
		}
		start.Image, start.ImageName = image, d.Image
	}
	before := a.live(d.App)
	result, err := a.deployOnServer(ctx, newBackups(a), start, out)
	if err != nil {
		return result, err
	}
	logf := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
	result.CertificatePending = a.waitForNewCertificates(ctx, before, result.Addresses, verifyCertificate, logf)
	return result, nil
}

func ApplyOnServer(ctx context.Context, dir, app string, out io.Writer) (Result, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return Result{}, err
	}
	return a.deployOnServer(ctx, newBackups(a), a.newStart(app), out)
}

func StopOnServer(ctx context.Context, dir, app string) error {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return err
	}
	return a.stop(ctx, app)
}

func RemoveOnServer(ctx context.Context, dir, app string) ([]string, error) {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return nil, err
	}
	return a.remove(ctx, app)
}

func LogsOnServer(ctx context.Context, dir, app string, tail int, follow bool, out io.Writer) error {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return err
	}
	args := []string{"compose", "-p", app, "logs", "--no-color", "--timestamps", "--tail", strconv.Itoa(min(max(tail, 1), 10000))}
	if follow {
		args = append(args, "--follow")
	}
	return runTo(ctx, out, os.Stderr, nil, "docker", args...)
}

func ExecOnServer(ctx context.Context, dir, app, service string, tty bool, argv []string, stdin io.Reader, stdout, stderr io.Writer) error {
	a := newApps(dir)
	if err := a.mustHave(app); err != nil {
		return err
	}
	if len(argv) == 0 || argv[0] == "" {
		return errors.New("no command")
	}
	if a.stoppedOnPurpose(app) {
		return fmt.Errorf("%s is stopped. Start it with `%s`", app, appCommand(app, "app", "start"))
	}
	detected := a.live(app)
	if service == "" {
		service = detected.Service
	}
	if !protocol.ValidService(service) {
		return fmt.Errorf("%q is not a service name", service)
	}
	args := a.composeArgs(app, a.composeJSON(app), "exec")
	if !tty {
		args = append(args, "-T")
	}
	args = append(append(args, service), argv...)
	return runTo(ctx, stdout, stderr, stdin, "docker", args...)
}

func (a *apps) newStart(app string) protocol.DeployStart {
	return protocol.DeployStart{App: app, Source: "apply"}
}

func (a *apps) deployOnServer(ctx context.Context, b *backups, start protocol.DeployStart, out io.Writer) (Result, error) {
	logf := func(format string, args ...any) { fmt.Fprintf(out, format+"\n", args...) }
	detected, err := a.runDeploy(ctx, b, &start, logf)
	if err != nil {
		return Result{App: start.App, Deploy: start.Number}, err
	}
	result := Result{App: start.App, Deploy: start.Number, From: start.FromNumber, Addresses: a.addresses(detected)}
	for _, database := range detected.Databases {
		result.Databases = append(result.Databases, database.Engine())
	}
	slices.Sort(result.Databases)
	result.Databases = slices.Compact(result.Databases)
	result.Published = a.published(ctx)[start.App]
	if f, ok := a.following(start.App); ok && f.Repo != "" {
		if key, err := a.ensureDeployKey(start.App); err == nil {
			result.DeployKey = key
			result.FollowRepo = f.Repo
		}
	}
	return result, nil
}

func (a *apps) addresses(detected protocol.Detected) []string {
	list := []string{}
	for _, domain := range a.reachable(detected) {
		list = append(list, "https://"+domain)
	}
	return list
}

func (a *apps) reachable(detected protocol.Detected) []string {
	list := slices.Clone(detected.Domains)
	for _, service := range slices.Sorted(maps.Keys(detected.ServiceDomains)) {
		list = append(list, detected.ServiceDomains[service]...)
	}
	if detected.Instant != "" && !tunnelOn() {
		list = append(list, detected.Instant)
	}
	return list
}

func (a *apps) receiveSource(source io.Reader) (string, error) {
	if err := os.MkdirAll(a.tempDir(), 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(a.tempDir(), "source-*.tar.gz")
	if err != nil {
		return "", err
	}
	written, err := io.Copy(file, io.LimitReader(source, maxSourceSize+1))
	file.Close()
	if err == nil && written > maxSourceSize {
		err = fmt.Errorf("larger than %d MB", maxSourceSize>>20)
	}
	if err != nil {
		os.Remove(file.Name())
		return "", fmt.Errorf("receive the source: %w", err)
	}
	return file.Name(), nil
}

func (a *apps) pinImage(ctx context.Context, app, image string) (string, error) {
	id, err := a.output(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", "--", image)
	if err != nil {
		return "", fmt.Errorf("image %s is not on the server: %w", image, err)
	}
	id = strings.TrimPrefix(strings.TrimSpace(id), "sha256:")
	pinned := app + ":" + id[:12]
	if _, err := a.output(ctx, "docker", "tag", "--", image, pinned); err != nil {
		return "", err
	}
	return pinned, nil
}

func runTo(ctx context.Context, stdout, stderr io.Writer, stdin io.Reader, name string, args ...string) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Stdin, command.Stdout, command.Stderr = stdin, stdout, stderr
	return command.Run()
}

var ErrNoApp = errors.New("no such app on this server")

func (a *apps) mustHave(app string) error {
	if err := protocol.CheckName(app); err != nil {
		return err
	}
	state, err := a.load(app)
	if err != nil {
		return err
	}
	if state.Current == 0 {
		return fmt.Errorf("%w: %s", ErrNoApp, app)
	}
	return nil
}

func (a *apps) nextNumber(app string) int {
	return slices.Max(append(a.deploys(app), 0)) + 1
}

func (a *apps) deploys(app string) []int {
	entries, _ := os.ReadDir(a.deploysDir(app))
	numbers := []int{}
	for _, entry := range entries {
		if n, err := strconv.Atoi(entry.Name()); err == nil && n > 0 {
			numbers = append(numbers, n)
		}
	}
	slices.Sort(numbers)
	return numbers
}

func (a *apps) hasApps() bool {
	for _, app := range a.names() {
		if len(a.deploys(app)) > 0 {
			return true
		}
	}
	return false
}

func firstIPv4() string {
	for _, address := range publicAddresses() {
		if ip, err := netip.ParseAddr(address); err == nil && ip.Is4() {
			return address
		}
	}
	return ""
}
