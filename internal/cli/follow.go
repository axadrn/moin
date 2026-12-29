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
	{Reads: true, Does: "Show what each app follows (a branch or tags)", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: follow},
}}

func follow(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []appFollow{}
	err := eachApp(ctx, c, func(server, app string) error {
		var f daemon.Follow
		if err := sshJSON(ctx, server, []string{"follow", "show", app}, nil, &f); err != nil {
			return err
		}
		list = append(list, appFollow{Server: server, App: app, Repo: shownRepo(f.Repo), Branch: f.Branch, Tag: f.Tag, Path: f.Path, Commit: f.Commit, Version: f.Version, Waiting: f.Waiting.Image, Problem: f.Problem})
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
	line := "  the branch " + each.Branch
	switch {
	case each.Tag != "":
		line = "  the newest tag like " + each.Tag
	case each.Branch == "":
		note(stdout, "Follows nothing. You deploy it with `"+build.Name+" app deploy`.")
		return
	}
	line += " of " + each.Repo
	if each.Path != "" {
		line += " (folder " + each.Path + ")"
	}
	fmt.Fprintln(stdout, line)
	if each.Waiting != "" {
		note(stdout, "Waits for the image "+each.Waiting+". The version before it keeps running.")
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
	Tag     string `json:"tag,omitempty"`
	Path    string `json:"path,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Version string `json:"version,omitempty"`
	Waiting string `json:"waiting,omitempty"`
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
	hint(stdout, server+" tries again every 15 seconds, and alerts once when it cannot read it for 5 minutes. To stop, set follow: off in "+manifestFileName()+", commit it and run", build.Name+" app deploy")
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
