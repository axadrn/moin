package cli

import (
	"context"
	"fmt"
	"io"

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

func shownRepo(repo string) string {
	if repo == "" || daemon.ValidRepo(repo) {
		return repo
	}
	return "<hidden: it held a password or token>"
}

func onServerFollow(args []string, stdout io.Writer) error {
	dir := daemon.StateDir()
	if len(args) != 2 || args[0] != "show" {
		return usageError("usage: on-server follow show <app>")
	}
	f, err := daemon.FollowingOnServer(dir, args[1])
	return respond(stdout, f, err)
}
