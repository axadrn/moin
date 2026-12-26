package cli

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/axadrn/moin/catalog"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
)

func checkDeploy(c *Call) error {
	image := c.Flag("image")
	catalogApp := c.Flag("catalog")
	domain := c.Flag("domain")
	if image != "" && catalogApp != "" {
		return errors.New("app deploy takes --image or --catalog, not both")
	}
	if domain != "" && catalogApp == "" {
		return fmt.Errorf("--domain goes with --catalog. Give your own app a domain with `%s domain add`", build.Name)
	}
	if _, ok := catalog.Compose(catalogApp); catalogApp != "" && !ok {
		return fmt.Errorf("the catalog has no %s: see them with `%s catalog`", catalogApp, build.Name)
	}
	suggested := newAppName(image, catalogApp)
	c.newApp = &suggested
	return nil
}

func deploy(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	noBackup := c.On("no-backup")
	force := c.On("force")
	image := c.Flag("image")
	catalogApp := c.Flag("catalog")
	domain := c.Flag("domain")
	app := c.App()
	server := c.Server()
	log := stdout
	if c.JSON() {
		log = colors(os.Stderr)
	}
	from, err := deploySource(ctx, image, catalogApp, log)
	if err != nil {
		return err
	}
	var pushed *bool
	if image == "" && catalogApp == "" {
		upstream, ok := onRemote(ctx)
		pushed = &ok
		if upstream != "" && !ok && !c.JSON() {
			fmt.Fprintln(log, terminal.Warn(from+" is not on "+upstream+" yet. Deploying it anyway."))
		}
	}
	fmt.Fprintf(log, "%s · %s → %s\n", terminal.Bold.Render(app), from, server)
	if err := checkServer(ctx, server); err != nil {
		return err
	}
	folder := ""
	if catalogApp == "" {
		prefix, _ := gitOutput(ctx, "rev-parse", "--show-prefix")
		folder = cmp.Or(strings.TrimSuffix(prefix, "/"), ".")
	}
	if err := forward(ctx, server, app, folder, catalogApp, force, c.line(app, server, 0)+" --force"); err != nil {
		return err
	}
	if image != "" {
		if err := bringImage(ctx, server, image, log); err != nil {
			return err
		}
	}
	result, err := runDeploy(ctx, server, app, folder, image, catalogApp, domain, noBackup, log)
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, struct {
			daemon.Result
			Pushed *bool `json:"pushed,omitempty"`
		}{result, pushed})
	}
	return finishDeploy(ctx, server, result, stdin, stdout)
}

func finishDeploy(ctx context.Context, server string, result daemon.Result, stdin io.Reader, stdout io.Writer) error {
	bucketReady := true
	if len(result.Databases) > 0 {
		var bucket *daemon.Bucket
		err := sshJSON(ctx, server, []string{"bucket"}, nil, &bucket)
		bucketReady = err != nil || bucket != nil
	}
	printLive(stdout, result, server, bucketReady)
	for _, port := range result.Published {
		fmt.Fprintln(stdout, terminal.Warn(port.Text()+"."))
	}
	if result.Deploy != 1 {
		return nil
	}
	if status, err := quietStatus(ctx, server); err == nil && !status.Cloud {
		fmt.Fprintln(stdout)
		note(stdout, "Nobody watches "+server+" yet. If it dies at 3 a.m., your users tell you first.")
		fmt.Fprintln(stdout, "  "+command(stdout, build.Name+" cloud connect --server "+server)+"   "+terminal.Muted.Render("30 days free. No card."))
	}
	return offerClose(ctx, server, stdin, stdout)
}

func newAppName(image, catalogApp string) string {
	name := catalogApp
	if image != "" {
		name, _, _ = strings.Cut(image, "@")
		name = name[strings.LastIndex(name, "/")+1:]
		name, _, _ = strings.Cut(name, ":")
	} else if catalogApp == "" {
		folder, _ := os.Getwd()
		name = filepath.Base(folder)
	}
	clean := []rune(strings.ToLower(name))
	for index, letter := range clean {
		if (letter < 'a' || letter > 'z') && (letter < '0' || letter > '9') {
			clean[index] = '-'
		}
	}
	return strings.Trim(string(clean[:min(len(clean), 63)]), "-")
}

func deploySource(ctx context.Context, image, catalogApp string, stdout io.Writer) (string, error) {
	if catalogApp != "" {
		return "catalog " + catalogApp, nil
	}
	commit, err := gitOutput(ctx, "rev-parse", "--short", "HEAD")
	if err != nil && image != "" {
		return "", errors.New("app deploy --image needs a git repo with at least one commit (for compose.yml and settings)")
	}
	if err != nil {
		return "", errors.New("app deploy sends committed files from this folder: run it inside a git repo with a commit, or use --catalog")
	}
	if dirty, _ := gitOutput(ctx, "status", "--porcelain"); dirty != "" {
		fmt.Fprintln(stdout, terminal.Muted.Render("Changes that are not committed stay here: "+build.Name+" sends "+commit+"."))
	}
	if image != "" {
		return commit + " with image " + image, nil
	}
	return commit, nil
}

func onRemote(ctx context.Context) (remote string, ok bool) {
	branch, _ := gitOutput(ctx, "branch", "--show-current")
	if remote, _ := gitOutput(ctx, "config", "branch."+branch+".remote"); remote != "" {
		return remote, exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", "HEAD", "@{upstream}").Run() == nil
	}
	return "", false
}

func forward(ctx context.Context, server, app, folder, catalogApp string, force bool, again string) error {
	status, err := serverStatus(ctx, server)
	if err != nil {
		return err
	}
	index := slices.IndexFunc(status.Apps, func(each daemon.AppStatus) bool { return each.Name == app })
	if index < 0 {
		return nil
	}
	live := status.Apps[index]
	if live.Branch != "" {
		return fmt.Errorf("%s follows %s on %s. Push to deploy, or stop following first: `%s follow rm --app %s --server %s`", app, live.Branch, server, build.Name, app, server)
	}
	if force {
		return nil
	}
	if catalogApp != "" {
		return catalogReplace(server, app, catalogApp, live, again)
	}
	switch {
	case live.Folder != "" && live.Folder != folder:
		return fmt.Errorf("%s on %s was deployed from %s. This folder is %s. cd to %s, or: `%s`",
			app, server, folderName(live.Folder), folderName(folder), folderName(live.Folder), again)
	case live.Commit != "":
		if exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", live.Commit, "HEAD").Run() == nil {
			return nil
		}
		return fmt.Errorf("%s runs %s of %s, deployed %s. This folder does not have it: another app's code, an older copy, or history that was rewritten (rebase, squash, amend). git pull, or deploy the right folder. If you rewrote it on purpose: `%s`",
			server, live.Commit[:min(len(live.Commit), 7)], app, human.Ago(live.Deployed, time.Now()), again)
	case live.Catalog != "":
		return fmt.Errorf("%s on %s runs the catalog app %s. Deploying this folder replaces it: `%s`", app, server, live.Catalog, again)
	case live.Image != "":
		return fmt.Errorf("%s on %s runs the image %s. Deploying this folder replaces it: `%s`", app, server, live.Image, again)
	}
	return nil
}

func catalogReplace(server, app, catalogApp string, live daemon.AppStatus, again string) error {
	switch {
	case live.Catalog == catalogApp:
		return fmt.Errorf("%s on %s already runs the catalog app %s. Update it with `%s app update --app %s --server %s`, or deploy again with: `%s`",
			app, server, live.Catalog, build.Name, app, server, again)
	case live.Catalog != "":
		return fmt.Errorf("%s on %s runs the catalog app %s. Deploying catalog %s replaces it: `%s`", app, server, live.Catalog, catalogApp, again)
	case live.Image != "":
		return fmt.Errorf("%s on %s runs the image %s. Deploying catalog %s replaces it: `%s`", app, server, live.Image, catalogApp, again)
	default:
		return fmt.Errorf("%s already exists on %s. Deploying catalog %s replaces it: `%s`", app, server, catalogApp, again)
	}
}

func folderName(folder string) string {
	if folder == "." {
		return "the root of the repo"
	}
	return folder
}

func runDeploy(ctx context.Context, server, app, folder, image, catalogApp, domain string, noBackup bool, stdout io.Writer) (daemon.Result, error) {
	args := []string{"deploy", app}
	if folder != "" {
		args = append(args, "--folder", folder)
	}
	if noBackup {
		args = append(args, "--no-backup")
	}
	if image != "" {
		args = append(args, "--image", image)
	}
	if catalogApp != "" {
		args = append(args, "--catalog", catalogApp)
	}
	if domain != "" {
		args = append(args, "--domain", domain)
	}
	var source io.Reader
	if catalogApp == "" {
		message, _ := gitOutput(ctx, "log", "-1", "--format=%s")
		args = append(args, "--message", message)
		archive := exec.CommandContext(ctx, "git", "archive", "--format=tar.gz", "HEAD")
		pipe, err := archive.StdoutPipe()
		if err != nil {
			return daemon.Result{}, err
		}
		if err := archive.Start(); err != nil {
			return daemon.Result{}, err
		}
		defer archive.Wait()
		defer pipe.Close()
		source = pipe
	}
	return streamDeploy(ctx, server, args, source, stdout, "sending the source")
}

func streamDeploy(ctx context.Context, server string, args []string, stdin io.Reader, stdout io.Writer, first string) (daemon.Result, error) {
	out, err := sshLog(ctx, server, onServerLine(args...), stdin, stdout, first)
	var code exitCode
	if errors.As(err, &code) {
		return daemon.Result{}, fmt.Errorf("it did not work on %s: the lines above say why", server)
	}
	if err != nil {
		return daemon.Result{}, err
	}
	var result daemon.Result
	return result, readAnswer(server, out, &result)
}

func printLive(stdout io.Writer, result daemon.Result, server string, bucket bool) {
	fmt.Fprintln(stdout)
	if len(result.Addresses) == 0 {
		done(stdout, "%s v%d runs. It has no domain yet: `%s domain add <domain> --app %s --server %s`", result.App, result.Deploy, build.Name, result.App, server)
		return
	}
	done(stdout, "%s v%d is live: %s", result.App, result.Deploy, result.Addresses[0])
	for _, address := range result.Addresses[1:] {
		note(stdout, "also "+address)
	}
	for _, address := range result.CertificatePending {
		note(stdout, "No certificate yet for "+address+". It comes by itself once its DNS points at this server.")
	}
	switch {
	case len(result.Databases) == 0:
	case !bucket:
		hint(stdout, strings.Join(result.Databases, " and ")+" found. No backup yet:", build.Name+" backup set --server "+server+" --bucket <name>")
	default:
		hint(stdout, strings.Join(result.Databases, " and ")+" found. See its backups:", build.Name+" backup --app "+result.App+" --server "+server)
	}
}

func sendImage(ctx context.Context, server, image string) error {
	save := exec.CommandContext(ctx, "docker", "save", "--", image)
	save.Stderr = os.Stderr
	pipe, err := save.StdoutPipe()
	if err != nil {
		return err
	}
	if err := save.Start(); err != nil {
		return fmt.Errorf("docker save %s: %w", image, err)
	}
	loadErr := sshRun(ctx, server, shellJoin([]string{"docker", "load"}), pipe, io.Discard, os.Stderr)
	pipe.Close()
	saveErr := save.Wait()
	if loadErr != nil {
		return loadErr
	}
	if saveErr != nil {
		return fmt.Errorf("docker save %s: %w. Is the image on this computer? See `docker images`", image, saveErr)
	}
	return nil
}

type serverInfo struct {
	arch    string
	docker  bool
	version string
}

func probe(ctx context.Context, server string) (serverInfo, error) {
	line := "uname -m; command -v docker >/dev/null && echo docker; " + remoteBinary + " version 2>/dev/null | head -n 1; true"
	out, err := sshCommand(ctx, server, line, false).Output()
	if err != nil {
		return serverInfo{}, sshError(server, line, err)
	}
	info := serverInfo{}
	for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch {
		case i == 0:
			info.arch = goArch(line)
		case line == "docker":
			info.docker = true
		case strings.HasPrefix(line, build.Name+" "):
			info.version = strings.TrimPrefix(line, build.Name+" ")
		}
	}
	return info, nil
}

func goArch(machine string) string {
	switch strings.TrimSpace(machine) {
	case "x86_64", "amd64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return ""
}

func checkServer(ctx context.Context, server string) error {
	info, err := probe(ctx, server)
	switch {
	case err != nil:
		return err
	case info.version == "" || !info.docker:
		return noMoin(server)
	case info.version != build.Version:
		return otherVersion(server)
	}
	return nil
}

func setUp(ctx context.Context, server, name string, info serverInfo, yes bool, stdin io.Reader, stdout io.Writer) error {
	if info.version == "" && info.arch == "" {
		return fmt.Errorf("%s is not a 64-bit Intel or ARM server, which %s needs", server, build.Name)
	}
	if err := confirm(ctx, yes, fmt.Sprintf("Set up %s on %s?", build.Name, server)); err != nil {
		return err
	}
	if !info.docker {
		if _, err := sshLog(ctx, server, shellJoin([]string{"sh", "-c", "curl -fsSL https://get.docker.com | sh"}), nil, stdout, "installing Docker"); err != nil {
			return fmt.Errorf("install Docker on %s: %w", server, err)
		}
	}
	if info.version == "" {
		err := task(stdout, "installing "+build.Name+" "+build.Version, func() error {
			return installMoin(ctx, server, info.arch)
		})
		if err != nil {
			return err
		}
	}
	return task(stdout, "starting the daemon: backups, checks, reports", func() error {
		return sshRun(ctx, server, onServerLine("setup", name), nil, io.Discard, os.Stderr)
	})
}

func installMoin(ctx context.Context, server, arch string) error {
	body, err := moinFor(ctx, arch)
	if err != nil {
		return err
	}
	if err := sshRun(ctx, server, shellJoin([]string{"sh", "-c", installScript(body)}), bytes.NewReader(body), io.Discard, os.Stderr); err != nil {
		return fmt.Errorf("put %s on %s: %w", build.Name, server, err)
	}
	return nil
}

func moinFor(ctx context.Context, arch string) ([]byte, error) {
	if build.IsRelease(build.Version) {
		return daemon.FetchRelease(ctx, build.Version, "linux", arch)
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != arch {
		return nil, fmt.Errorf("this build of %s is %s/%s and cannot run on a linux/%s server. Use a release, or build it for linux/%s", build.Name, runtime.GOOS, runtime.GOARCH, arch, arch)
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(self)
}

func installScript(body []byte) string {
	sum := sha256.Sum256(body)
	return strings.Join([]string{
		"set -e",
		"new=" + shellJoin([]string{remoteBinary + ".new"}),
		"want=" + shellJoin([]string{build.Name + " " + build.Version}),
		`trap 'rm -f "$new"' EXIT`,
		"mkdir -p " + shellJoin([]string{path.Dir(remoteBinary)}),
		`cat > "$new"`,
		`printf '%s  %s\n' ` + shellJoin([]string{hex.EncodeToString(sum[:])}) + ` "$new" | sha256sum -c >/dev/null 2>&1 || { echo "the upload arrived incomplete, nothing changed" >&2; exit 1; }`,
		`chmod 755 "$new"`,
		`got=$("$new" version | head -n 1)`,
		`[ "$got" = "$want" ] || { echo "the new binary says $got, not $want, nothing changed" >&2; exit 1; }`,
		"sync",
		`mv "$new" ` + shellJoin([]string{remoteBinary}),
	}, "\n") + "\n"
}

func gitOutput(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	return strings.TrimSpace(string(out)), err
}
