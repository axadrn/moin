package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/docsurl"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

var overviewThing = Thing{Name: "", Does: "Show all servers, apps, and anything that needs attention", Actions: []Action{
	{Reads: true, Does: "Show all servers, apps, and anything that needs attention", Flags: []Flag{flagJSON}, Run: overview},
}}

func overview(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	if len(c.Args) > 0 {
		return c.wrong()
	}
	if app := c.App(); app != "" {
		if err := protocol.CheckName(app); err != nil {
			return err
		}
	}
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 && !c.JSON() {
		welcome(stdout)
		return nil
	}
	if server := c.Server(); server != "" {
		servers = []string{server}
	}
	rows := askServers(ctx, servers)
	if app := c.App(); app != "" {
		for index := range rows {
			rows[index].status.Apps = slices.DeleteFunc(rows[index].status.Apps, func(each daemon.AppStatus) bool { return each.Name != app })
		}
		rows = slices.DeleteFunc(rows, func(row serverRow) bool { return row.err == nil && len(row.status.Apps) == 0 })
	}
	latest := knownLatest()
	if c.JSON() {
		return printJSON(stdout, overviewJSON(rows, latest))
	}
	if len(rows) == 0 {
		fmt.Fprintln(stdout, noApps(c, "apps"))
		return nil
	}
	printApps(stdout, rows)
	printNeeds(stdout, rows, latest)
	return nil
}

func welcome(w io.Writer) {
	fmt.Fprintln(w, terminal.Mark.Render(build.Name)+"  "+usageTagline)
	fmt.Fprintln(w)
	steps := [][]string{
		{"  " + terminal.Muted.Render("1"), command(w, build.Name+" server add <user@host>"), terminal.Muted.Render("any server you can ssh to. It gets " + build.Name + " and a name")},
		{"  " + terminal.Muted.Render("2"), command(w, "cd my-app"), terminal.Muted.Render("the app's folder, a git repository")},
		{"  " + terminal.Muted.Render("3"), command(w, build.Name+" app deploy --app my-app --server <name>"), terminal.Muted.Render("your app, live, with its backups")},
	}
	fmt.Fprintln(w, terminal.Table(nil, steps, 0))
	fmt.Fprintln(w)
	fmt.Fprintln(w, terminal.Muted.Render("All commands: ")+command(w, build.Name+" help")+terminal.Muted.Render("   Docs: "+docsurl.URL("docs")))
}

func printNeeds(stdout io.Writer, rows []serverRow, latest string) {
	var lines []string
	for _, row := range rows {
		lines = append(lines, serverNeedLines(stdout, row, latest)...)
	}
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(stdout)
	for _, line := range lines {
		fmt.Fprintln(stdout, line)
	}
}

func serverNeedLines(stdout io.Writer, row serverRow, latest string) []string {
	if row.err != nil {
		return []string{terminal.Failed(commands(stdout, row.err.Error()))}
	}
	var lines []string
	for _, app := range row.status.Apps {
		if app.Stopped {
			lines = append(lines, terminal.Muted.Render(app.Name+" is stopped. Start it with ")+command(stdout, build.Name+" app start --app "+app.Name+" --server "+row.server))
		}
	}
	for _, need := range row.status.AllNeeds(row.server) {
		if need.Soft {
			lines = append(lines, terminal.Muted.Render(need.Text)+"\n  "+command(stdout, need.Command))
			continue
		}
		lines = append(lines, needLine(stdout, need.Text, need.Command))
	}
	if !row.status.Cloud {
		lines = append(lines, needLine(stdout, row.server+" does not report to "+cloudName+". Nobody notices when it is gone.", build.Name+" cloud connect --server "+row.server))
	}
	if build.NewerVersion(latest, row.status.Version) {
		lines = append(lines, outdatedLine(stdout, row.server, latest))
	}
	return lines
}

func needLine(w io.Writer, text, next string) string {
	return terminal.Warn(text + "\n  " + command(w, next))
}

func printApps(stdout io.Writer, rows []serverRow) {
	lines := [][]string{}
	for _, row := range rows {
		if row.err != nil {
			status := unreachable(row.err)
			lines = append(lines, []string{terminal.Bold.Render(row.server), "", "", "", badge(stdout, terminal.Badge(terminal.StatusFailed, status), status), ""})
			continue
		}
		if len(row.status.Apps) == 0 {
			lines = append(lines, []string{terminal.Bold.Render(row.server), terminal.Muted.Render("no apps"), "", "", "", ""})
			continue
		}
		for _, app := range row.status.Apps {
			lines = append(lines, appOverviewRow(stdout, row.server, app))
		}
	}
	table(stdout, []string{"SERVER", "APP", "DEPLOY", "SOURCE", "STATE", "DOMAIN"}, lines)
}

func appOverviewRow(stdout io.Writer, server string, app daemon.AppStatus) []string {
	domain := strings.Join(app.Addresses, " ")
	if app.Password {
		domain += "  " + terminal.Muted.Render("password on")
	}
	deploy := "v" + strconv.Itoa(app.Deploy)
	if app.Catalog != "" {
		deploy += "  " + terminal.Muted.Render(app.Catalog+" "+app.Version)
	}
	return []string{terminal.Bold.Render(server), app.Name, deploy, terminal.Muted.Render(app.Origin), appState(stdout, app), domain}
}

type serverJSON struct {
	Server    string             `json:"server"`
	Version   string             `json:"version,omitempty"`
	Latest    string             `json:"latest"`
	Outdated  bool               `json:"outdated"`
	Error     string             `json:"error,omitempty"`
	Apps      []daemon.AppStatus `json:"apps"`
	Cloud     bool               `json:"cloud"`
	PublicSSH bool               `json:"public_ssh"`
	Tunnel    *bool              `json:"tunnel,omitempty"`
}

func overviewJSON(rows []serverRow, latest string) []serverJSON {
	list := []serverJSON{}
	for _, row := range rows {
		entry := serverJSON{Server: row.server, Version: row.status.Version, Latest: latest, Outdated: build.NewerVersion(latest, row.status.Version), Apps: row.status.Apps, Cloud: row.status.Cloud, PublicSSH: row.status.PublicSSH, Tunnel: row.status.Tunnel}
		if row.err != nil {
			entry.Error = row.err.Error()
		}
		if entry.Apps == nil {
			entry.Apps = []daemon.AppStatus{}
		}
		list = append(list, entry)
	}
	return list
}
