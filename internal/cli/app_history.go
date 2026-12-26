package cli

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var deployName = regexp.MustCompile(`^v[0-9]+$`)

func history(ctx context.Context, c *Call) error {
	if n := len(c.Args); n > 0 && deployName.MatchString(c.Args[n-1]) {
		number, _ := strconv.Atoi(strings.TrimPrefix(c.Args[0], "v"))
		return showDeployLog(ctx, c, number)
	}
	stdout := c.Stdout
	list := []appDeploys{}
	err := eachApp(ctx, c, func(server, app string) error {
		var records []daemon.DeployRecord
		if err := sshJSON(ctx, server, []string{"deploys", app}, nil, &records); err != nil {
			return err
		}
		list = append(list, appDeploys{Server: server, App: app, Deploys: records})
		return nil
	})
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, noApps(c, "deploys"))
	}
	for index, each := range list {
		if index > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintln(stdout, terminal.Heading(each.App, " on "+each.Server))
		printDeploys(stdout, each.Server, each.App, each.Deploys, time.Now())
	}
	return nil
}

func showDeployLog(ctx context.Context, c *Call, number int) error {
	app, err := needApp(ctx, c)
	if err != nil {
		return err
	}
	return onApp(ctx, c, app, func(server string) error {
		var deploy daemon.DeployLog
		if err := sshJSON(ctx, server, []string{"deploys", app, strconv.Itoa(number)}, nil, &deploy); err != nil {
			return err
		}
		if c.JSON() {
			return printJSON(c.Stdout, deploy)
		}
		printDeployLog(c.Stdout, deploy)
		return nil
	})
}

type appDeploys struct {
	Server  string                `json:"server"`
	App     string                `json:"app"`
	Deploys []daemon.DeployRecord `json:"deploys"`
}

func printDeploys(stdout io.Writer, server, app string, list []daemon.DeployRecord, now time.Time) {
	rows := [][]string{}
	for _, deploy := range list {
		took := ""
		if !deploy.Ended.IsZero() {
			took = human.Duration(deploy.Ended.Sub(deploy.At))
		}
		rows = append(rows, []string{"v" + strconv.Itoa(deploy.Number), human.Ago(deploy.At, now), deployFrom(deploy), deployState(stdout, deploy), took, deploy.What()})
	}
	table(stdout, []string{"DEPLOY", "WHEN", "FROM", "STATE", "TOOK", "WHAT"}, rows)
	if len(list) > 0 && list[0].Status == "failed" {
		hint(stdout, "Why it failed:", fmt.Sprintf("%s app history v%d --app %s --server %s", build.Name, list[0].Number, app, server))
	}
}

func printDeployLog(stdout io.Writer, deploy daemon.DeployLog) {
	line := []string{terminal.Bold.Render("v" + strconv.Itoa(deploy.Number))}
	for _, part := range []string{deployFrom(deploy.DeployRecord), deploy.What(), deployState(stdout, deploy.DeployRecord)} {
		if part != "" {
			line = append(line, part)
		}
	}
	fmt.Fprintln(stdout, strings.Join(line, " · "))
	if deploy.Log == "" {
		fmt.Fprintln(stdout, terminal.Muted.Render("No log."))
		return
	}
	fmt.Fprint(stdout, deploy.Log)
}

func deployFrom(deploy daemon.DeployRecord) string {
	if deploy.From > 0 {
		return fmt.Sprintf("rollback to v%d", deploy.From)
	}
	return deploy.Source
}

func deployState(w io.Writer, deploy daemon.DeployRecord) string {
	switch {
	case deploy.Live:
		return badge(w, terminal.State("live"), "live")
	case deploy.Status == "failed":
		return badge(w, terminal.State("failed"), "failed")
	case deploy.Status == "running":
		return badge(w, terminal.Badge(terminal.StatusRunning, "running"), "running")
	}
	return deploy.Status
}

func onServerDeploys(dir string, args []string, stdout io.Writer) error {
	flags := newOnServerFlags("on-server deploys", "on-server deploys <app> [n]")
	if err := flags.parse(args); err != nil {
		return err
	}
	switch flags.NArg() {
	case 1:
		value, err := daemon.DeploysOnServer(dir, flags.Arg(0))
		return respond(stdout, value, err)
	case 2:
		number, err := strconv.Atoi(flags.Arg(1))
		if err != nil {
			return flags.wrong()
		}
		value, err := daemon.DeployLogOnServer(dir, flags.Arg(0), number)
		return respond(stdout, value, err)
	}
	return flags.wrong()
}
