package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var followThing = Thing{Name: "follow", Does: "Auto-deploy on every new commit or container image", Actions: []Action{
	{Reads: true, Does: "Show what each app follows (a git branch or image tag)", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: follow},
	{Name: "add", Needs: []string{"app", "server"}, Does: "Auto-deploy each new commit on a branch, or each new image under a tag", Flags: []Flag{
		{"repo", "<url>", "git repository URL, like git@github.com:you/shop.git"},
		{"branch", "<name>", "branch to deploy, like main"},
		{"path", "<dir>", "only deploy this subfolder of the repo, like apps/web"},
		{"image", "<ref>", "auto-deploy each new image under this tag, like ghcr.io/you/shop:main"},
		flagApp, flagServer,
	}, Check: checkFollow, Run: followSet},
	{Name: "rm", Needs: []string{"app", "server"}, Confirm: "simple", Does: "Stop auto-deploying and remove the deploy key (keeps it while previews are on)", Flags: []Flag{flagApp, flagServer, flagYes}, Run: followRm},
}}

func follow(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []appFollow{}
	err := eachApp(ctx, c, func(server, app string) error {
		var f daemon.Follow
		if err := sshJSON(ctx, server, []string{"follow", "show", app}, nil, &f); err != nil {
			return err
		}
		list = append(list, appFollow{Server: server, App: app, Repo: shownRepo(f.Repo), Branch: f.Branch, Path: f.Path, Image: f.Image, Problem: f.Problem})
		return nil
	})
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(c, "follows"))
	}
	for _, each := range list {
		printAppFollow(stdout, each)
	}
	if len(list) > 0 {
		hint(stdout, "Follow a branch with", build.Name+" follow add --repo <url> --branch <name> "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	}
	return nil
}

func printAppFollow(stdout io.Writer, each appFollow) {
	fmt.Fprintln(stdout, terminal.Heading(each.App, " on "+each.Server))
	switch {
	case each.Image != "":
		fmt.Fprintln(stdout, "  the image "+each.Image)
	case each.Branch != "":
		line := "  the branch " + each.Branch + " of " + each.Repo
		if each.Path != "" {
			line += " (path " + each.Path + ")"
		}
		fmt.Fprintln(stdout, line)
	default:
		note(stdout, "Follows nothing. You deploy it.")
	}
	if each.Problem != "" {
		fmt.Fprintln(stdout, terminal.Item(terminal.Warn(each.Problem), ""))
	}
}

type appFollow struct {
	Server  string `json:"server"`
	App     string `json:"app"`
	Repo    string `json:"repo,omitempty"`
	Branch  string `json:"branch,omitempty"`
	Path    string `json:"path,omitempty"`
	Image   string `json:"image,omitempty"`
	Problem string `json:"problem,omitempty"`
}

var (
	followBranchLine = build.Name + " follow add --repo <url> --branch <name> --app <app> --server <server>"
	followImageLine  = build.Name + " follow add --image <ref> --app <app> --server <server>"
)

func checkFollow(c *Call) error {
	repo := strings.TrimSpace(c.Flag("repo"))
	branch := c.Flag("branch")
	subdir := c.Flag("path")
	image := c.Flag("image")
	switch {
	case image != "" && (repo != "" || branch != "" || subdir != "" || c.given("path")):
		return fmt.Errorf("follow add takes --image, or --repo and --branch, not both. Type: `%s`, or `%s`", followBranchLine, followImageLine)
	case image == "" && (repo == "" || branch == ""):
		return fmt.Errorf("follow add needs --repo and --branch, or --image. Type: `%s`, or `%s`", followBranchLine, followImageLine)
	}
	if image == "" {
		if err := daemon.CheckRepo(repo); err != nil {
			return err
		}
	}
	if subdir != "" {
		if _, err := daemon.CleanFollowPath(subdir); err != nil {
			return err
		}
	}
	return nil
}

func followSet(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	repo := strings.TrimSpace(c.Flag("repo"))
	branch := c.Flag("branch")
	subdir, err := daemon.CleanFollowPath(c.Flag("path"))
	if err != nil {
		return err
	}
	if subdir == "" && c.given("path") {
		subdir = "."
	}
	image := c.Flag("image")
	app := c.App()
	if image != "" {
		return onApp(ctx, c, app, func(server string) error { return startFollowImage(ctx, server, app, image, stdout) })
	}
	return onApp(ctx, c, app, func(server string) error {
		return startFollow(ctx, server, app, daemon.SSHRepo(repo), branch, subdir, stdout)
	})
}

func followRm(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Stop %s on %s from following? You deploy it yourself then.", app, c.Server())); err != nil {
		return err
	}
	return onApp(ctx, c, app, func(server string) error { return unfollow(ctx, server, app, stdout) })
}

func startFollow(ctx context.Context, server, app, repo, branch, subdir string, stdout io.Writer) error {
	payload := map[string]string{"repo": repo, "branch": branch}
	if subdir != "" {
		payload["path"] = subdir
	}
	body, _ := json.Marshal(payload)
	var f daemon.Follow
	if err := sshJSON(ctx, server, []string{"follow", "set", app}, strings.NewReader(string(body)), &f); err != nil {
		return err
	}
	if err := ensureDeployKey(ctx, server, app, repo, f.PublicKey, "follow rm", stdout); err != nil {
		return err
	}
	var check struct {
		Head string `json:"head"`
	}
	if err := sshJSON(ctx, server, []string{"follow", "check", app}, nil, &check); err != nil {
		var said exitCode
		if !errors.As(err, &said) {
			printError(stdout, err)
		}
		retryDeployKeyHint(stdout, server, app, "follow rm")
		return errReported
	}
	shownPath := f.Path
	if shownPath == "" && subdir != "." {
		shownPath = subdir
	}
	target := branch
	if shownPath != "" {
		target += " (path " + shownPath + ")"
	}
	done(stdout, "%s follows %s. It deploys %s within a minute, then each new commit", app, target, check.Head[:min(len(check.Head), 7)])
	note(stdout, "Whoever can push to "+branch+" deploys to "+server+". A deploy that fails alerts.")
	return nil
}

func ensureDeployKey(ctx context.Context, server, app, repo, pubKey, rmCmd string, stdout io.Writer) error {
	if addDeployKey(ctx, server, repo, pubKey, stdout) {
		return nil
	}
	fmt.Fprintln(stdout, "Add this read-only deploy key to "+shownRepo(repo)+":")
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, terminal.Item(pubKey, ""))
	fmt.Fprintln(stdout)
	if owner := githubRepo(repo); owner != "" {
		fmt.Fprintln(stdout, terminal.Muted.Render("On GitHub: https://github.com/"+owner+"/settings/keys/new. Leave Allow write access off."))
	}
	if on, ok := onTerminal(ctx); ok {
		added := &terminal.Confirm{Question: "Is it added?", No: "Not added yet."}
		if err := on.ask(ctx, added); err != nil || !added.Yes {
			retryDeployKeyHint(stdout, server, app, rmCmd)
			return errReported
		}
	}
	return nil
}

func retryDeployKeyHint(stdout io.Writer, server, app, rmCmd string) {
	hint(stdout, server+" tries again every minute, and alerts once while it cannot read it. Stop with", build.Name+" "+rmCmd+" --app "+app+" --server "+server)
}

func addDeployKey(ctx context.Context, server, repo, key string, stdout io.Writer) bool {
	owner := githubRepo(repo)
	if owner == "" || exec.CommandContext(ctx, "gh", "auth", "status").Run() != nil {
		return false
	}
	file, err := os.CreateTemp("", build.Name+"-deploy-key-*.pub")
	if err != nil {
		return false
	}
	defer os.Remove(file.Name())
	_, err = file.WriteString(key + "\n")
	if errors.Join(err, file.Close()) != nil {
		return false
	}
	step(stdout, "adding a read-only deploy key to %s with gh", owner)
	add := exec.CommandContext(ctx, "gh", "repo", "deploy-key", "add", file.Name(), "--repo", owner, "--title", build.Name+" on "+server)
	if out, err := add.CombinedOutput(); err != nil {
		fmt.Fprintln(stdout, terminal.Muted.Render("gh did not add it: "+strings.TrimSpace(string(out))))
		return false
	}
	return true
}

func unfollow(ctx context.Context, server, app string, stdout io.Writer) error {
	var f daemon.Follow
	if err := sshJSON(ctx, server, []string{"follow", "rm", app}, nil, &f); err != nil {
		return err
	}
	if f.Image != "" {
		done(stdout, "%s no longer follows %s", app, f.Image)
		return nil
	}
	if f.KeyKept {
		done(stdout, "%s no longer follows %s", app, f.Branch)
		note(stdout, "Previews still use the deploy key, so keep it.")
		return nil
	}
	done(stdout, "%s no longer follows %s. The deploy key is gone from %s", app, f.Branch, server)
	if owner := githubRepo(shownRepo(f.Repo)); owner != "" {
		note(stdout, "Remove it from the repo too: https://github.com/"+owner+"/settings/keys")
	}
	return nil
}

func shownRepo(repo string) string {
	if repo == "" || daemon.ValidRepo(repo) {
		return repo
	}
	return "<hidden: it held a password or token>"
}

func githubRepo(repo string) string {
	for _, prefix := range []string{"git@github.com:", "ssh://git@github.com/", "https://github.com/"} {
		if rest, ok := strings.CutPrefix(repo, prefix); ok {
			return strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
		}
	}
	return ""
}

func onServerFollow(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	dir := daemon.StateDir()
	if len(args) != 2 {
		return usageError("usage: on-server follow show|set|check|rm <app>")
	}
	switch args[0] {
	case "show":
		f, err := daemon.FollowingOnServer(dir, args[1])
		return respond(stdout, f, err)
	case "set":
		return onServerFollowSet(dir, args[1], stdin, stdout)
	case "check":
		head, err := daemon.CheckFollowOnServer(ctx, dir, args[1])
		return respond(stdout, map[string]string{"head": head}, err)
	case "rm":
		f, err := daemon.UnfollowOnServer(dir, args[1])
		return respond(stdout, f, err)
	}
	return usageError("usage: on-server follow show|set|check|rm <app>")
}

func onServerFollowSet(dir, app string, stdin io.Reader, stdout io.Writer) error {
	var want struct{ Repo, Branch, Path, Image string }
	if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&want); err != nil {
		return fmt.Errorf("read the repo: %w", err)
	}
	if want.Image != "" {
		if want.Path != "" {
			return respond(stdout, nil, errors.New("--path goes with --repo and --branch, not --image"))
		}
		f, err := daemon.FollowImageOnServer(dir, app, want.Image)
		return respond(stdout, f, err)
	}
	f, err := daemon.FollowOnServer(dir, app, want.Repo, want.Branch, want.Path)
	return respond(stdout, f, err)
}
