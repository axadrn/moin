package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var previewThing = Thing{Name: "preview", Does: "Automatic preview deploys for every git branch", Actions: []Action{
	{Reads: true, Does: "List active branch previews for your apps", Flags: []Flag{flagApp, flagServer, flagJSON}, Run: previews},
	{Name: "add", Needs: []string{"app", "server"}, Does: "Deploy up to 10 non-base branches to their own preview domains", Flags: []Flag{
		{"domain", "<preview-domain>", "base domain for previews, like preview.example.com"},
		{"repo", "<url>", "git repository URL, like git@github.com:you/shop.git (defaults to followed repo)"},
		{"base", "<branch>", "branch to skip (defaults to followed branch, or main)"},
		flagApp, flagServer,
	}, Check: checkPreviewAdd, Run: previewAdd},
	{Name: "rm", Needs: []string{"app", "server"}, Confirm: "simple", Does: "Turn off branch previews and delete all live previews and their volumes", Flags: []Flag{flagApp, flagServer, flagYes}, Run: previewRm},
}}

type appPreview struct {
	Server   string               `json:"server"`
	App      string               `json:"app"`
	Repo     string               `json:"repo,omitempty"`
	Domain   string               `json:"domain,omitempty"`
	Base     string               `json:"base,omitempty"`
	Problem  string               `json:"problem,omitempty"`
	Previews []daemon.PreviewItem `json:"previews"`
}

func previews(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []appPreview{}
	err := eachApp(ctx, c, func(server, app string) error {
		var status daemon.PreviewStatus
		if err := sshJSON(ctx, server, []string{"preview", "show", app}, nil, &status); err != nil {
			return err
		}
		if status.PreviewOf != "" && c.App() == "" {
			return nil
		}
		items := status.Previews
		if items == nil {
			items = []daemon.PreviewItem{}
		}
		list = append(list, appPreview{
			Server:   server,
			App:      app,
			Repo:     shownRepo(status.Repo),
			Domain:   status.Domain,
			Base:     status.Base,
			Problem:  status.Problem,
			Previews: items,
		})
		return nil
	})
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(c, "previews"))
		return nil
	}
	for _, each := range list {
		printAppPreview(stdout, each)
	}
	hint(stdout, "Enable branch previews with", build.Name+" preview add --domain <preview-domain> --repo <url> "+listTarget(list[0].Server, list[0].App, len(list) > 1))
	return nil
}

func printAppPreview(stdout io.Writer, each appPreview) {
	fmt.Fprintln(stdout, terminal.Heading(each.App, " on "+each.Server))
	if each.Domain == "" {
		note(stdout, "Previews are off.")
	} else {
		fmt.Fprintln(stdout, "  *."+each.Domain+" from "+each.Repo+" (base "+each.Base+")")
		if len(each.Previews) == 0 {
			note(stdout, "No active branch previews yet.")
		}
		for _, item := range each.Previews {
			fmt.Fprintln(stdout, terminal.Item(item.Branch, previewItemDetail(item)))
		}
	}
	if each.Problem != "" {
		fmt.Fprintln(stdout, terminal.Item(terminal.Warn(each.Problem), ""))
	}
}

func previewItemDetail(item daemon.PreviewItem) string {
	state := "stopped"
	if item.Running {
		state = "running"
	}
	detail := "https://" + item.Domain
	if item.Commit != "" {
		detail += " (" + item.Commit[:min(len(item.Commit), 7)] + ")"
	}
	return detail + " · " + state
}

var previewAddLine = build.Name + " preview add --domain <preview-domain> --repo <url> --app <app> --server <server>"

func checkPreviewAdd(c *Call) error {
	domain := strings.TrimSpace(c.Flag("domain"))
	repo := strings.TrimSpace(c.Flag("repo"))
	if domain == "" {
		return fmt.Errorf("preview add needs --domain. Type: `%s`", previewAddLine)
	}
	if repo != "" {
		if err := daemon.CheckRepo(repo); err != nil {
			return err
		}
	}
	return nil
}

func previewAdd(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	domain := strings.ToLower(strings.TrimSpace(c.Flag("domain")))
	repo := strings.TrimSpace(c.Flag("repo"))
	if repo != "" {
		repo = daemon.SSHRepo(repo)
	}
	base := strings.TrimSpace(c.Flag("base"))
	app := c.App()
	return onApp(ctx, c, app, func(server string) error {
		return startPreview(ctx, server, app, repo, domain, base, stdout)
	})
}

func startPreview(ctx context.Context, server, app, repo, domain, base string, stdout io.Writer) error {
	payload := map[string]string{"domain": domain}
	if repo != "" {
		payload["repo"] = repo
	}
	if base != "" {
		payload["base"] = base
	}
	body, _ := json.Marshal(payload)
	var p daemon.Preview
	if err := sshJSON(ctx, server, []string{"preview", "set", app}, strings.NewReader(string(body)), &p); err != nil {
		return err
	}
	if err := ensurePreviewAccess(ctx, server, app, p, repo, stdout); err != nil {
		return err
	}
	done(stdout, "%s previews branches on *.%s (skipping %s). New or updated branches deploy within a minute", app, p.Domain, p.Base)
	note(stdout, "Point wildcard DNS *."+p.Domain+" to "+server+". Whoever can push a branch deploys a preview.")
	return nil
}

func ensurePreviewAccess(ctx context.Context, server, app string, p daemon.Preview, repo string, stdout io.Writer) error {
	var check struct {
		Branches map[string]string `json:"branches"`
	}
	if sshAnswer(ctx, server, []string{"preview", "check", app}, nil, io.Discard, &check) == nil {
		return nil
	}
	effectiveRepo := p.Repo
	if effectiveRepo == "" {
		effectiveRepo = repo
	}
	if err := ensureDeployKey(ctx, server, app, effectiveRepo, p.PublicKey, "preview rm", stdout); err != nil {
		return err
	}
	if err := sshJSON(ctx, server, []string{"preview", "check", app}, nil, &check); err != nil {
		var said exitCode
		if !errors.As(err, &said) {
			printError(stdout, err)
		}
		retryDeployKeyHint(stdout, server, app, "preview rm")
		return errReported
	}
	return nil
}

func previewRm(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	app := c.App()
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Stop previews for %s on %s and delete every live preview and its volumes? The main app and its volumes stay.", app, c.Server())); err != nil {
		return err
	}
	return onApp(ctx, c, app, func(server string) error {
		var p daemon.Preview
		if err := sshJSON(ctx, server, []string{"preview", "rm", app}, nil, &p); err != nil {
			return err
		}
		done(stdout, "Previews for %s are off and all preview apps and their volumes are gone from %s", app, server)
		return nil
	})
}

func onServerPreview(ctx context.Context, dir string, args []string, stdin io.Reader, stdout io.Writer) error {
	switch {
	case len(args) == 2 && args[0] == "show":
		status, err := daemon.PreviewsOnServer(ctx, dir, args[1])
		return respond(stdout, status, err)
	case len(args) == 2 && args[0] == "set":
		var want struct {
			Repo   string `json:"repo"`
			Domain string `json:"domain"`
			Base   string `json:"base"`
		}
		if err := json.NewDecoder(io.LimitReader(stdin, 64<<10)).Decode(&want); err != nil {
			return fmt.Errorf("read the preview settings: %w", err)
		}
		p, err := daemon.PreviewAddOnServer(dir, args[1], want.Repo, want.Domain, want.Base)
		return respond(stdout, p, err)
	case len(args) == 2 && args[0] == "check":
		branches, err := daemon.PreviewCheckOnServer(ctx, dir, args[1])
		return respond(stdout, map[string]any{"branches": branches}, err)
	case len(args) == 2 && args[0] == "rm":
		p, err := daemon.PreviewRmOnServer(ctx, dir, args[1])
		return respond(stdout, p, err)
	}
	return usageError("usage: on-server preview show|set|check|rm <app>")
}
