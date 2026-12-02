package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/style"
)

// statusTimeout is how long `moin` waits for all servers together.
const statusTimeout = 15 * time.Second

// configDir is moin's folder on your laptop, ~/.config/moin.
func configDir() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, build.Name), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", build.Name), nil
}

// serversFile lists the servers you deployed to, one per line: its name,
// and after it the address moin connects to when that is another one,
// like its tailnet name once `moin secure` closed public SSH.
func serversFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "servers"), nil
}

// readServers reads the servers file: the names, and the addresses of
// those moin connects to elsewhere. None when it is not there.
func readServers() ([]string, map[string]string, error) {
	file, err := serversFile()
	if err != nil {
		return nil, nil, err
	}
	body, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, map[string]string{}, nil
	}
	servers, addresses := parseServers(string(body))
	return servers, addresses, err
}

// loadServers reads the names of the servers file.
func loadServers() ([]string, error) {
	servers, _, err := readServers()
	return servers, err
}

// serverAddress is where moin connects to server, "" for where ssh
// would: its name.
func serverAddress(server string) string {
	_, addresses, _ := readServers()
	return addresses[server]
}

// savedServer is the server of your list that name means.
func savedServer(name string) string {
	servers, _ := loadServers()
	return matchServer(servers, name)
}

// matchServer is the server of servers that name means: name itself, or
// for a name without user@ the one server with that host, like
// root@my-server for my-server. Any other name stays as it is.
func matchServer(servers []string, name string) string {
	if slices.Contains(servers, name) || strings.Contains(name, "@") {
		return name
	}
	var found []string
	for _, server := range servers {
		if _, host, ok := strings.Cut(server, "@"); ok && host == name {
			found = append(found, server)
		}
	}
	if len(found) == 1 {
		return found[0]
	}
	return name
}

// parseServers reads one server per line, its name and maybe its
// address. Blank lines and # comments are skipped, a name twice counts
// once.
func parseServers(text string) ([]string, map[string]string) {
	var servers []string
	addresses := map[string]string{}
	for line := range strings.Lines(text) {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") || slices.Contains(servers, fields[0]) {
			continue
		}
		servers = append(servers, fields[0])
		if len(fields) > 1 {
			addresses[fields[0]] = fields[1]
		}
	}
	return servers, addresses
}

// addServer puts server in the servers file, once.
func addServer(server string) error {
	servers, err := loadServers()
	if err != nil || slices.Contains(servers, server) {
		return err
	}
	return saveServers(append(servers, server))
}

// setAddress has moin connect to server at address from now on. The
// server keeps its name, in the list and everywhere else.
func setAddress(server, address string) error {
	servers, addresses, err := readServers()
	if err != nil {
		return err
	}
	if !slices.Contains(servers, server) {
		servers = append(servers, server)
	}
	addresses[server] = address
	return writeServers(servers, addresses)
}

// saveServers writes the servers file with these names. A server keeps
// its address.
func saveServers(servers []string) error {
	_, addresses, err := readServers()
	if err != nil {
		return err
	}
	return writeServers(servers, addresses)
}

// writeServers writes the servers file.
func writeServers(servers []string, addresses map[string]string) error {
	file, err := serversFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	var text strings.Builder
	for _, server := range servers {
		text.WriteString(strings.TrimSpace(server + " " + addresses[server]))
		text.WriteString("\n")
	}
	return os.WriteFile(file, []byte(text.String()), 0o600)
}

// servers is `moin servers`, the servers you deployed to with their
// watchers, and `servers add|rm <server>`.
func servers(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 && args[0] == "add" {
		return addServerCommand(ctx, args[1:], stdin, stdout)
	}
	if len(args) > 0 && args[0] == "rm" {
		return removeServerCommand(args[1:], stdin, stdout)
	}
	flags := newFlags("servers", "servers [--json], or servers add|rm <server>").withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return flags.wrong()
	}
	list, err := loadServers()
	if err != nil {
		return err
	}
	rows := askServers(ctx, list)
	rememberApps(rows)
	latest := knownLatest()
	if flags.json() {
		return printJSON(stdout, overviewJSON(rows, latest))
	}
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "No servers yet.")
		hint(stdout, "Your first deploy adds one:", build.Name+" deploy <server>")
		return nil
	}
	lines := [][]string{}
	var outdated []string
	for _, row := range rows {
		if row.err != nil {
			lines = append(lines, []string{style.Bold.Render(row.server), badge(stdout, style.Badge(style.StatusFailed, unreachable(row.err)), unreachable(row.err)), "", style.Muted.Render(explain(row.err))})
			continue
		}
		watchers := style.Warning.Render("none: nobody notices when it is gone")
		if len(row.status.Watchers) > 0 {
			watchers = strings.Join(row.status.Watchers, " ")
		}
		runs := build.Name + " " + row.status.Version
		if build.NewerVersion(latest, row.status.Version) {
			runs = style.Muted.Render(runs + " · outdated")
			outdated = append(outdated, outdatedLine(stdout, row.server, latest))
		}
		lines = append(lines, []string{style.Bold.Render(row.server), runs, strconv.Itoa(len(row.status.Apps)), watchers})
	}
	table(stdout, []string{"SERVER", "RUNS", "APPS", "WATCHERS"}, lines)
	if len(outdated) > 0 {
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, strings.Join(outdated, "\n"))
	}
	return nil
}

// outdatedLine says that server runs an older moin than latest, the
// newest release, and how to update it.
func outdatedLine(w io.Writer, server, latest string) string {
	return style.Muted.Render(server+" is outdated, newest "+latest+". Update it with ") + command(w, strings.Join(updateCommands(server, latest), " && "))
}

// updateCommands update server to latest, in their order. `moin update
// <server>` puts this CLI's version there, so a CLI older than latest
// updates itself first.
func updateCommands(server, latest string) []string {
	if build.NewerVersion(latest, build.Version) {
		return []string{build.Name + " update", build.Name + " update " + server}
	}
	return []string{build.Name + " update " + server}
}

// addServerCommand is `moin servers add <server>`, as on a new laptop. It
// asks the server first, so a typo is not added. A server without moin
// gets it, after a yes, with no app: then it runs the firewall, the
// knocks and the reports, and no proxy.
func addServerCommand(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("servers add", "servers add <server> [--yes]").withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	name, err := flags.oneArg()
	if err != nil {
		return err
	}
	server := savedServer(name)
	if err := setUp(ctx, server, "", flags.yes(), stdin, stdout); err != nil {
		return err
	}
	status, err := serverStatus(ctx, server)
	if err != nil {
		return err
	}
	rememberApps([]serverRow{{server: server, status: status}})
	if err := addServer(server); err != nil {
		return err
	}
	done(stdout, "Added %s, with %s. `%s` shows it now", server, counted(len(status.Apps), "app"), build.Name)
	return nil
}

// removeServerCommand is `moin servers rm <server>`: moin forgets the
// server. Nothing changes on it.
func removeServerCommand(args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("servers rm", "servers rm <server>")
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := flags.serverArgs(stdin, 0)
	if err != nil {
		return err
	}
	list, err := loadServers()
	if err != nil {
		return err
	}
	if !slices.Contains(list, server) {
		return fmt.Errorf("%s is not in your list: see it with `%s servers`", server, build.Name)
	}
	if err := saveServers(slices.DeleteFunc(list, func(s string) bool { return s == server })); err != nil {
		return err
	}
	apps := loadApps()
	updateApps(apps, server, nil)
	_ = saveApps(apps)
	done(stdout, "%s forgot %s. Nothing changed on the server", build.Name, server)
	return nil
}

// serverStatus asks one server what runs there.
func serverStatus(ctx context.Context, server string) (daemon.Status, error) {
	var status daemon.Status
	err := sshJSON(ctx, server, []string{"apps"}, nil, &status)
	return status, err
}

// serverRow is one server in the table of `moin`: what it said, or why it
// did not answer.
type serverRow struct {
	server string
	status daemon.Status
	err    error
}

// overview is `moin` alone and `moin apps`: every server of the list and
// its apps, asked in parallel, each with one SSH call.
func overview(ctx context.Context, name string, args []string, stdout io.Writer) error {
	flags := newFlags(name, strings.TrimSpace(name+" [--json]")).withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return flags.wrong()
	}
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 && !flags.json() {
		welcome(stdout)
		return nil
	}
	rows := askServers(ctx, servers)
	rememberApps(rows)
	latest := knownLatest()
	if flags.json() {
		return printJSON(stdout, overviewJSON(rows, latest))
	}
	printApps(stdout, rows)
	printNeeds(stdout, rows, latest)
	return nil
}

// welcome is `moin` before the first deploy: what moin is, and the
// three steps to an app on a server.
func welcome(w io.Writer) {
	fmt.Fprintln(w, style.Mark.Render(build.Name)+"  your app on your server. Backups checked every day.")
	fmt.Fprintln(w)
	steps := [][3]string{
		{"1", "cd my-app", "the app's folder, a git repository"},
		{"2", build.Name + " deploy <server>", "any server you can ssh to, like ssh my-server"},
		{"3", build.Name, "your apps, live, with their backups"},
	}
	for _, step := range steps {
		fmt.Fprintln(w, "  "+style.Muted.Render(step[0])+"  "+command(w, step[1])+strings.Repeat(" ", max(22-len(step[1]), 1))+style.Muted.Render(step[2]))
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, style.Muted.Render("All commands: ")+command(w, build.Name+" help")+style.Muted.Render("   Docs: https://moin.run/docs"))
}

// printNeeds says under the table what needs you, one thing each: a
// server that does not answer, an app that does not run, a server open
// to the internet, watched by nobody or older than latest, the newest
// release. The command that settles it follows on the next line.
func printNeeds(stdout io.Writer, rows []serverRow, latest string) {
	var lines []string
	for _, row := range rows {
		if row.err != nil {
			lines = append(lines, style.Danger.Render(style.SymbolFailed)+" "+commands(stdout, explain(row.err)))
			continue
		}
		for _, app := range row.status.Apps {
			switch {
			case app.Stopped:
				lines = append(lines, style.Muted.Render(app.Name+" is stopped. Start it with ")+command(stdout, build.Name+" start "+app.Name))
			case !app.Running:
				lines = append(lines, needLine(stdout, app.Name+" crashed. Its logs say why.", build.Name+" logs "+app.Name))
			}
		}
		for _, need := range row.status.Needs {
			if need.Soft {
				lines = append(lines, style.Muted.Render(need.Text)+"\n  "+command(stdout, need.Command))
				continue
			}
			lines = append(lines, needLine(stdout, need.Text, need.Command))
		}
		if row.status.PublicSSH {
			lines = append(lines, needLine(stdout, row.server+": port 22 is open to the internet.", build.Name+" secure "+row.server))
		}
		if len(row.status.Watchers) == 0 {
			lines = append(lines, needLine(stdout, row.server+" reports to no watcher. Nobody notices when it is gone.", build.Name+" watcher connect "+row.server)+"\n  "+style.Muted.Render("Or run your own: https://moin.run/docs/watcher"))
		}
		if build.NewerVersion(latest, row.status.Version) {
			lines = append(lines, outdatedLine(stdout, row.server, latest))
		}
		if row.status.KnocksToday > 0 {
			lines = append(lines, style.Muted.Render(row.server+": "+human.Knocks(row.status.KnocksToday)))
		}
	}
	if len(lines) == 0 {
		return
	}
	fmt.Fprintln(stdout)
	for _, line := range lines {
		fmt.Fprintln(stdout, line)
	}
}

// needLine is one thing that needs you, in amber, and the command that
// settles it under it.
func needLine(w io.Writer, text, next string) string {
	return style.Warning.Render("!") + " " + text + "\n  " + command(w, next)
}

// askServers asks every server at once and waits for all, at most
// statusTimeout. A server that does not answer comes back with its error.
func askServers(ctx context.Context, servers []string) []serverRow {
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	rows := make([]serverRow, len(servers))
	var wait sync.WaitGroup
	for i, server := range servers {
		wait.Go(func() {
			status, err := quietStatus(ctx, server)
			rows[i] = serverRow{server: server, status: status, err: err}
		})
	}
	wait.Wait()
	return rows
}

// quietStatus is serverStatus without a password prompt and without what
// ssh says on stderr, which would mix into the table.
func quietStatus(ctx context.Context, server string) (daemon.Status, error) {
	var status daemon.Status
	err := quietJSON(ctx, server, []string{"apps"}, &status)
	if ctx.Err() != nil {
		return daemon.Status{}, errors.New("no answer in time")
	}
	return status, err
}

// printApps writes the table of servers and their apps.
func printApps(stdout io.Writer, rows []serverRow) {
	lines := [][]string{}
	for _, row := range rows {
		if row.err != nil {
			lines = append(lines, []string{style.Bold.Render(row.server), "", "", badge(stdout, style.Badge(style.StatusFailed, unreachable(row.err)), unreachable(row.err)), ""})
			continue
		}
		if len(row.status.Apps) == 0 {
			lines = append(lines, []string{style.Bold.Render(row.server), style.Muted.Render("no apps"), "", "", ""})
		}
		for _, app := range row.status.Apps {
			domain := strings.Join(app.Addresses, " ")
			if app.Password {
				domain += "  " + style.Muted.Render("password on")
			}
			deploy := "v" + strconv.Itoa(app.Release)
			if app.Catalog != "" {
				deploy += "  " + style.Muted.Render(app.Catalog+" "+app.Version)
			}
			lines = append(lines, []string{style.Bold.Render(row.server), app.Name, deploy, appState(stdout, app), domain})
		}
	}
	table(stdout, []string{"SERVER", "APP", "DEPLOY", "STATE", "DOMAIN"}, lines)
}

// serverJSON is one server in `moin --json`. Latest is the newest
// release moin knows, "" when it does not; Outdated is true when the
// server runs an older one.
type serverJSON struct {
	Server   string             `json:"server"`
	Version  string             `json:"version,omitempty"`
	Latest   string             `json:"latest"`
	Outdated bool               `json:"outdated"`
	Error    string             `json:"error,omitempty"`
	Apps     []daemon.AppStatus `json:"apps"`
	Watchers []string           `json:"watchers"`
	// PublicSSH: port 22 is open to the internet.
	PublicSSH   bool  `json:"public_ssh"`
	KnocksToday int64 `json:"knocks_today"`
}

// overviewJSON is the table of `moin` for scripts, with latest, the
// newest release.
func overviewJSON(rows []serverRow, latest string) []serverJSON {
	list := []serverJSON{}
	for _, row := range rows {
		entry := serverJSON{Server: row.server, Version: row.status.Version, Latest: latest, Outdated: build.NewerVersion(latest, row.status.Version), Apps: row.status.Apps, Watchers: row.status.Watchers, PublicSSH: row.status.PublicSSH, KnocksToday: row.status.KnocksToday}
		if row.err != nil {
			entry.Error = explain(row.err)
		}
		if entry.Apps == nil {
			entry.Apps = []daemon.AppStatus{}
		}
		if entry.Watchers == nil {
			entry.Watchers = []string{}
		}
		list = append(list, entry)
	}
	return list
}
