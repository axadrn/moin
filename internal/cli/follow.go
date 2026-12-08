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

// follow is `moin follow`, what each app follows: a branch or an image.
// `moin follow set --repo <url> --branch <name>` makes the server deploy
// each new commit of the branch, read with a deploy key made on the
// server. `moin follow set --image <ref>` deploys each new image under
// that tag instead. `moin follow rm` stops it.
func follow(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 {
		switch args[0] {
		case "set":
			return followSet(ctx, args[1:], stdin, stdout)
		case "rm":
			return followRm(ctx, args[1:], stdin, stdout)
		}
	}
	flags := newFlags("follow", "follow [--app <app>] [--server <server>] [--json], or follow set|rm --app <app> --server <server>").withApp().withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	list := []appFollow{}
	err := eachApp(ctx, flags, func(server, app string) error {
		var f daemon.Follow
		if err := sshJSON(ctx, server, []string{"follow", "show", app}, nil, &f); err != nil {
			return err
		}
		list = append(list, appFollow{Server: server, App: app, Repo: shownRepo(f.Repo), Branch: f.Branch, Image: f.Image, Problem: f.Problem})
		return nil
	})
	if err != nil {
		return err
	}
	if flags.json() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(flags, "follows"))
	}
	for _, each := range list {
		fmt.Fprintln(stdout, terminal.Heading(each.App, " on "+each.Server))
		switch {
		case each.Image != "":
			fmt.Fprintln(stdout, "  the image "+each.Image)
		case each.Branch != "":
			fmt.Fprintln(stdout, "  the branch "+each.Branch+" of "+each.Repo)
		default:
			note(stdout, "Follows nothing. You deploy it.")
		}
		if each.Problem != "" {
			fmt.Fprintln(stdout, terminal.Item(terminal.Warn(each.Problem), ""))
		}
	}
	if len(list) > 0 {
		hint(stdout, "Follow a branch with", build.Name+" follow set --repo <url> --branch <name> "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	}
	return nil
}

// appFollow is what one app on one server follows, for `moin follow`:
// the branch of a repo, an image, or nothing. Problem is what went wrong
// last, empty while all is well.
type appFollow struct {
	Server  string `json:"server"`
	App     string `json:"app"`
	Repo    string `json:"repo,omitempty"`
	Branch  string `json:"branch,omitempty"`
	Image   string `json:"image,omitempty"`
	Problem string `json:"problem,omitempty"`
}

// The two forms of `moin follow set`, written out.
var (
	followBranchLine = build.Name + " follow set --repo <url> --branch <name> --app <app> --server <server>"
	followImageLine  = build.Name + " follow set --image <ref> --app <app> --server <server>"
)

// followSet is `moin follow set`: the repo and the branch, or the image,
// both written out. Nothing is read from the folder you are in.
func followSet(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("follow set", "follow set --repo <url> --branch <name> --app <app> --server <server>, or follow set --image <ref> --app <app> --server <server>").withApp()
	repo := flags.String("repo", "", flags.does("repo"))
	branch := flags.String("branch", "", flags.does("branch"))
	image := flags.String("image", "", flags.does("image"))
	if err := flags.parse(args); err != nil {
		return err
	}
	*repo = strings.TrimSpace(*repo)
	switch {
	case *image != "" && (*repo != "" || *branch != ""):
		return fmt.Errorf("follow set takes --image, or --repo and --branch, not both. Type: `%s`, or `%s`", followBranchLine, followImageLine)
	case *image == "" && (*repo == "" || *branch == ""):
		return fmt.Errorf("follow set needs --repo and --branch, or --image. Type: `%s`, or `%s`", followBranchLine, followImageLine)
	}
	if *image == "" && !daemon.ValidRepo(*repo) {
		return daemon.ErrRepoWithSecret
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	if *image != "" {
		return onApp(ctx, flags, app, func(server string) error { return startFollowImage(ctx, server, app, *image, stdout) })
	}
	return onApp(ctx, flags, app, func(server string) error {
		return startFollow(ctx, server, app, daemon.SSHRepo(*repo), *branch, stdin, stdout)
	})
}

// followRm is `moin follow rm`: the app follows nothing any more, after
// a question.
func followRm(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("follow rm", "follow rm --app <app> --server <server> [--yes]").withApp().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	app, _, err := appFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	if err := confirm(ctx, flags.yes(), fmt.Sprintf("Stop %s on %s from following? You deploy it yourself then.", app, flags.serverNamed())); err != nil {
		return err
	}
	return onApp(ctx, flags, app, func(server string) error { return unfollow(ctx, server, app, stdout) })
}

// startFollow sets the follow on the server, puts its deploy key in the
// repo and reads the branch once.
func startFollow(ctx context.Context, server, app, repo, branch string, stdin io.Reader, stdout io.Writer) error {
	body, _ := json.Marshal(map[string]string{"repo": repo, "branch": branch})
	var f daemon.Follow
	if err := sshJSON(ctx, server, []string{"follow", "set", app}, strings.NewReader(string(body)), &f); err != nil {
		return err
	}
	if !addDeployKey(ctx, server, repo, f.PublicKey, stdout) {
		fmt.Fprintln(stdout, "Add this read-only deploy key to "+shownRepo(repo)+":")
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, terminal.Item(f.PublicKey, ""))
		fmt.Fprintln(stdout)
		if owner := githubRepo(repo); owner != "" {
			fmt.Fprintln(stdout, terminal.Muted.Render("On GitHub: https://github.com/"+owner+"/settings/keys/new. Leave Allow write access off."))
		}
		if on, ok := onTerminal(ctx); ok {
			// The server follows already: a no only means it cannot read
			// the repo yet.
			added := &terminal.Confirm{Question: "Is it added?", No: "Not added yet."}
			if err := on.ask(ctx, added); err != nil || !added.Yes {
				tryAgain(stdout, server, app)
				return errReported
			}
		}
	}
	var check struct {
		Head string `json:"head"`
	}
	err := sshJSON(ctx, server, []string{"follow", "check", app}, nil, &check)
	if err != nil {
		// The server said why already, unless ssh failed.
		var said exitCode
		if !errors.As(err, &said) {
			printError(stdout, err)
		}
		tryAgain(stdout, server, app)
		return errReported
	}
	done(stdout, "%s follows %s. It deploys %s within a minute, then each new commit", app, branch, check.Head[:min(len(check.Head), 7)])
	note(stdout, "Whoever can push to "+branch+" deploys to "+server+". A deploy that fails alerts.")
	return nil
}

// tryAgain says that the server keeps trying to read the repo, and how
// to stop it.
func tryAgain(stdout io.Writer, server, app string) {
	hint(stdout, server+" tries again every minute, and alerts once while it cannot read it. Stop with", build.Name+" follow rm --app "+app+" --server "+server)
}

// addDeployKey adds the key to the repo with gh, when gh is installed
// and logged in and the repo is on GitHub. It says whether it did.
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

// unfollow stops the follow and says to remove the deploy key.
func unfollow(ctx context.Context, server, app string, stdout io.Writer) error {
	var f daemon.Follow
	if err := sshJSON(ctx, server, []string{"follow", "rm", app}, nil, &f); err != nil {
		return err
	}
	if f.Image != "" {
		done(stdout, "%s no longer follows %s", app, f.Image)
		return nil
	}
	done(stdout, "%s no longer follows %s. The deploy key is gone from %s", app, f.Branch, server)
	if owner := githubRepo(shownRepo(f.Repo)); owner != "" {
		note(stdout, "Remove it from the repo too: https://github.com/"+owner+"/settings/keys")
	}
	return nil
}

// shownRepo is repo to print: as it is, or hidden when it is none of
// the forms of a repo address without a password or a token, like one
// saved before moin refused those.
func shownRepo(repo string) string {
	if repo == "" || daemon.ValidRepo(repo) {
		return repo
	}
	return "<hidden: it held a password or token>"
}

// githubRepo is owner/name of a repo on GitHub, "" for any other.
func githubRepo(repo string) string {
	for _, prefix := range []string{"git@github.com:", "ssh://git@github.com/", "https://github.com/"} {
		if rest, ok := strings.CutPrefix(repo, prefix); ok {
			return strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
		}
	}
	return ""
}

// hereFollow is `here follow show <app>`, what it follows, `here follow
// set <app>` with the repo and the branch, or the image, as JSON on
// stdin, `here follow check <app>` and `here follow rm <app>`. Each has
// its verb, so a CLI and a server of different versions never take one
// for another.
func hereFollow(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	dir := daemon.StateDir()
	switch {
	case len(args) == 2 && args[0] == "show":
		f, err := daemon.FollowingHere(dir, args[1])
		return respond(stdout, f, err)
	case len(args) == 2 && args[0] == "set":
		var want struct{ Repo, Branch, Image string }
		if err := json.NewDecoder(stdin).Decode(&want); err != nil {
			return fmt.Errorf("read the repo: %w", err)
		}
		if want.Image != "" {
			f, err := daemon.FollowImageHere(dir, args[1], want.Image)
			return respond(stdout, f, err)
		}
		f, err := daemon.FollowHere(dir, args[1], want.Repo, want.Branch)
		return respond(stdout, f, err)
	case len(args) == 2 && args[0] == "check":
		head, err := daemon.CheckFollowHere(ctx, dir, args[1])
		return respond(stdout, map[string]string{"head": head}, err)
	case len(args) == 2 && args[0] == "rm":
		f, err := daemon.UnfollowHere(dir, args[1])
		return respond(stdout, f, err)
	}
	return usageError("usage: here follow show|set|check|rm <app>")
}
