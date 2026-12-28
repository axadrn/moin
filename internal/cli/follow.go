package cli

import (
	"context"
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

var followThing = Thing{Name: "follow", Does: "Show what each app auto-deploys from", Actions: []Action{
	{Reads: true, Does: "Show what each app follows (a git branch or image tag)", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: follow},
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
		hint(stdout, "Edit follow in "+manifestFileName()+" and run", build.Name+" app deploy")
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

func ensureDeployKey(ctx context.Context, server, repo, pubKey string, stdout io.Writer) error {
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
			retryDeployKeyHint(stdout, server)
			return errReported
		}
	}
	return nil
}

func retryDeployKeyHint(stdout io.Writer, server string) {
	hint(stdout, server+" tries again every minute, and alerts once while it cannot read it. To stop, remove follow from "+manifestFileName()+" and run", build.Name+" app deploy")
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

func onServerFollow(args []string, stdout io.Writer) error {
	dir := daemon.StateDir()
	if len(args) != 2 || args[0] != "show" {
		return usageError("usage: on-server follow show <app>")
	}
	f, err := daemon.FollowingOnServer(dir, args[1])
	return respond(stdout, f, err)
}
