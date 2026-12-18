package cli

import (
	"cmp"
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
	"github.com/axadrn/moin/internal/ui/terminal"
)

const statusTimeout = 15 * time.Second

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

func serversFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "servers"), nil
}

type serverLine struct {
	name    string
	target  string
	address string
}

func readServers() ([]serverLine, error) {
	file, err := serversFile()
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return parseServers(string(body)), err
}

func loadServers() ([]string, error) {
	lines, err := readServers()
	var names []string
	for _, line := range lines {
		names = append(names, line.name)
	}
	return names, err
}

func findServer(name string) (serverLine, bool) {
	lines, _ := readServers()
	index := slices.IndexFunc(lines, func(line serverLine) bool { return line.name == name })
	if index < 0 {
		return serverLine{}, false
	}
	return lines[index], true
}

func knownServer(name string) (string, error) {
	lines, err := readServers()
	if err != nil {
		return "", err
	}
	var names []string
	for _, line := range lines {
		names = append(names, line.name)
	}
	if slices.Contains(names, name) {
		return name, nil
	}
	yours := ""
	if len(names) > 0 {
		yours = " Yours: " + strings.Join(names, ", ") + "."
	}
	return "", fmt.Errorf("no server by that name on this laptop.%s Add it: `%s servers add <user@host>`", yours, build.Name)
}

func parseServers(text string) []serverLine {
	var lines []serverLine
	for each := range strings.Lines(text) {
		fields := strings.Fields(each)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		line := serverLine{name: fields[0], target: fields[0]}
		switch len(fields) {
		case 1, 2:
			if _, host, found := strings.Cut(fields[0], "@"); found {
				line.name = host
			}
			if len(fields) == 2 {
				line.address = fields[1]
			}
		default:
			line.target = fields[1]
			if fields[2] != "-" {
				line.address = fields[2]
			}
		}
		if !slices.ContainsFunc(lines, func(old serverLine) bool { return old.name == line.name }) {
			lines = append(lines, line)
		}
	}
	return lines
}

func saveServer(line serverLine) error {
	lines, err := readServers()
	if err != nil {
		return err
	}
	same := func(old serverLine) bool { return old.name == line.name || old.target == line.target }
	index := slices.IndexFunc(lines, same)
	lines = slices.DeleteFunc(lines, same)
	if index < 0 {
		index = len(lines)
	}
	return writeServers(slices.Insert(lines, index, line))
}

func setAddress(server, address string) error {
	line, ok := findServer(server)
	if !ok {
		line = serverLine{name: server, target: server}
	}
	line.address = address
	return saveServer(line)
}

func writeServers(lines []serverLine) error {
	file, err := serversFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	var text strings.Builder
	for _, line := range lines {
		fmt.Fprintln(&text, line.name, line.target, cmp.Or(line.address, "-"))
	}
	return os.WriteFile(file, []byte(text.String()), 0o600)
}

func servers(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 && args[0] == "add" {
		return addServerCommand(ctx, args[1:], stdin, stdout)
	}
	if len(args) > 0 && args[0] == "rm" {
		return removeServerCommand(ctx, args[1:], stdin, stdout)
	}
	if len(args) > 0 && args[0] == "rename" {
		return renameServerCommand(ctx, args[1:], stdout)
	}
	flags := newFlags("servers", "servers [--json], or servers add <user@host>, or servers rm|rename --server <server>").withJSON()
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
	latest := knownLatest()
	if flags.json() {
		return printJSON(stdout, overviewJSON(rows, latest))
	}
	if len(rows) == 0 {
		noServers(stdout)
		return nil
	}
	lines := [][]string{}
	var outdated []string
	for _, row := range rows {
		if row.err != nil {
			lines = append(lines, []string{terminal.Bold.Render(row.server), badge(stdout, terminal.Badge(terminal.StatusFailed, unreachable(row.err)), unreachable(row.err)), "", terminal.Muted.Render(explain(row.err))})
			continue
		}
		watchers := terminal.Warning.Render(daemon.NoWatcher)
		if len(row.status.Watchers) > 0 {
			watchers = strings.Join(row.status.Watchers, " ")
		}
		runs := build.Name + " " + row.status.Version
		if build.NewerVersion(latest, row.status.Version) {
			runs = terminal.Muted.Render(runs + " · outdated")
			outdated = append(outdated, outdatedLine(stdout, row.server, latest))
		}
		lines = append(lines, []string{terminal.Bold.Render(row.server), runs, strconv.Itoa(len(row.status.Apps)), watchers})
	}
	table(stdout, []string{"SERVER", "RUNS", "APPS", "WATCHERS"}, lines)
	if len(outdated) > 0 {
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, strings.Join(outdated, "\n"))
	}
	return nil
}

func outdatedLine(w io.Writer, server, latest string) string {
	return terminal.Muted.Render(server+" is outdated, newest "+latest+". Update it with ") + command(w, strings.Join(updateCommands(server, latest), " && "))
}

func updateCommands(server, latest string) []string {
	if build.NewerVersion(latest, build.Version) {
		return []string{build.Name + " update", build.Name + " update --server " + server}
	}
	return []string{build.Name + " update --server " + server}
}

func addServerCommand(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("servers add", "servers add <user@host|ip|tailnet name> [--name <name>] [--yes]").withYes()
	name := flags.String("name", "", flags.does("name"))
	if err := flags.parse(args); err != nil {
		return err
	}
	word, err := flags.oneArg()
	if err != nil {
		return err
	}
	lines, err := readServers()
	if err != nil {
		return err
	}
	line, server := serverLine{target: word}, word
	if index := slices.IndexFunc(lines, func(each serverLine) bool { return each.target == word }); index >= 0 {
		line, server = lines[index], lines[index].name
	} else if known, ok := findServer(word); ok {
		return fmt.Errorf("%s is the name of a server here, reached at %s. Add another server by its address: `%s servers add <user@host>`", word, known.target, build.Name)
	}
	info, err := probe(ctx, server)
	if err != nil {
		return err
	}
	if oldDaemon(info.version) {
		return oldDaemonError(server, info.version)
	}
	var status daemon.Status
	tooOld := false
	if info.version != "" {
		var said struct {
			daemon.Status
			Name *string `json:"name"`
		}
		if err := sshJSON(ctx, server, []string{"apps"}, nil, &said); err != nil {
			return err
		}
		status, tooOld = said.Status, said.Name == nil
		if !tooOld {
			status.Name = *said.Name
		}
	}
	switch {
	case status.Name != "" && !daemon.ValidServerName(status.Name):
		return fmt.Errorf("the server calls itself %q, which cannot name a server. Fix name: in its /etc/%s/config.yml", status.Name, build.Name)
	case tooOld:
		return fmt.Errorf("%s runs %s %s, which does not say its name. Whoever has it on their laptop updates it first: `%s update --server <name>`. Then add it again: `%s servers add %s`", line.target, build.Name, info.version, build.Name, build.Name, line.target)
	case status.Name == "":
		if *name, err = askName(ctx, line.target, *name); err != nil {
			return err
		}
	case *name != "" && *name != status.Name:
		return fmt.Errorf("this server is called %s. A new name for your whole team: `%s servers rename <new-name> --server %s`", status.Name, build.Name, status.Name)
	default:
		*name = status.Name
	}
	if err := nameFree(*name, line.target); err != nil {
		return err
	}
	if !info.docker || status.Name == "" {
		if err := setUp(ctx, server, *name, info, flags.yes(), stdin, stdout); err != nil {
			return err
		}
	}
	if info.version != "" {
		warnOtherVersion(stdout, *name, info.version)
	}
	if reach := tailnetAddress(ctx, server); reach != "" {
		line.address = reach
	}
	old := line.name
	line.name = *name
	if err := saveServer(line); err != nil {
		return err
	}
	if old != "" && old != line.name {
		_ = forgetServer(old)
	}
	if info.version == "" {
		done(stdout, "%s runs %s now. Deploy an app from its folder: `%s deploy --app <app> --server %s`", line.name, build.Name, build.Name, line.name)
		return nil
	}
	done(stdout, "This is %s, with %s. `%s` shows it now", line.name, human.Counted(len(status.Apps), "app", "apps"), build.Name)
	return nil
}

func askName(ctx context.Context, target, given string) (string, error) {
	on, ok := onTerminal(ctx)
	if given == "" && !ok {
		return "", fmt.Errorf("the new server needs a name: `%s servers add %s --name <name>`", build.Name, target)
	}
	if given == "" {
		var err error
		if given, err = on.input(ctx, "Name for this server, like web-1?", ""); err != nil {
			return "", err
		}
	}
	return given, daemon.CheckServerName(given)
}

func nameFree(name, target string) error {
	if line, ok := findServer(name); ok && line.target != target {
		return fmt.Errorf("you have a server named %s already, at %s. Another server: give one a new name for your whole team, `%s servers rename <new-name> --server %s`. The same one at a new address: `%s servers rm --server %s` first", name, line.target, build.Name, name, build.Name, name)
	}
	return nil
}

func removeServerCommand(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("servers rm", "servers rm --server <server> [--yes]").withServer().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(ctx, flags, 0)
	if err != nil {
		return err
	}
	if _, ok := onTerminal(ctx); !flags.yes() && !ok {
		return fmt.Errorf("this forgets %s on this laptop. Without a terminal, add --yes. Type: `%s servers rm --server %s --yes`", server, build.Name, server)
	}
	if err := confirm(ctx, flags.yes(), "Forget "+server+" on this laptop?"); err != nil {
		return err
	}
	if err := forgetServer(server); err != nil {
		return err
	}
	done(stdout, "%s forgot %s. Nothing changed on the server", build.Name, server)
	return nil
}

func renameServerCommand(ctx context.Context, args []string, stdout io.Writer) error {
	flags := newFlags("servers rename", "servers rename <new-name> --server <server>").withServer()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, rest, err := serverFlags(ctx, flags, 1)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return flags.wrong()
	}
	name := rest[0]
	if err := daemon.CheckServerName(name); err != nil {
		return err
	}
	if _, ok := findServer(name); ok {
		return fmt.Errorf("you have a server named %s already. Pick another name", name)
	}
	reach := tailnetAddress(ctx, server)
	if reach != "" {
		if err := setAddress(server, reach); err != nil {
			return err
		}
	}
	var renamed daemon.Renamed
	if err := sshJSON(ctx, server, []string{"servers", "rename", name}, nil, &renamed); err != nil {
		return err
	}
	line, _ := findServer(server)
	line.name = name
	if err := saveServer(line); err != nil {
		return err
	}
	done(stdout, "%s is called %s now, for your whole team", server, name)
	if renamed.Tailscale != "" {
		fmt.Fprintln(stdout, terminal.Warn("Tailscale kept its old name: "+renamed.Tailscale))
	}
	if reach != "" {
		note(stdout, build.Name+" reaches "+name+" at "+reach+" from now on, its tailnet address.")
	}
	if len(renamed.FormerNames) > 0 {
		note(stdout, "Copies from before stay where they are, in "+strings.Join(renamed.FormerNames, "/ and ")+"/ in the bucket, until they expire. New ones go to "+name+"/.")
	}
	note(stdout, "Other laptops follow the next time they run `"+build.Name+"`, `"+build.Name+" servers` or `"+build.Name+" apps`.")
	return nil
}

func forgetServer(server string) error {
	lines, err := readServers()
	if err != nil {
		return err
	}
	return writeServers(slices.DeleteFunc(lines, func(line serverLine) bool { return line.name == server }))
}

func serverStatus(ctx context.Context, server string) (daemon.Status, error) {
	var status daemon.Status
	err := sshJSON(ctx, server, []string{"apps"}, nil, &status)
	return status, err
}

type serverRow struct {
	server string
	status daemon.Status
	err    error
}

func overview(ctx context.Context, name string, args []string, stdout io.Writer) error {
	flags := newFlags(name, strings.TrimSpace(name+" [--json]")).withJSON()
	if name == "apps" {
		flags.usage = build.Name + " apps [--app <app>] [--server <server>] [--json]"
		flags.withApp()
	}
	if err := flags.parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return flags.wrong()
	}
	if app := flags.appNamed(); app != "" {
		if err := checkApp(app); err != nil {
			return err
		}
	}
	servers, err := loadServers()
	if err != nil {
		return err
	}
	if len(servers) == 0 && !flags.json() {
		welcome(stdout)
		return nil
	}
	if server := flags.serverNamed(); server != "" {
		servers = []string{server}
	}
	rows := askServers(ctx, servers)
	if app := flags.appNamed(); app != "" {
		for index := range rows {
			rows[index].status.Apps = slices.DeleteFunc(rows[index].status.Apps, func(each daemon.AppStatus) bool { return each.Name != app })
		}
		rows = slices.DeleteFunc(rows, func(row serverRow) bool { return row.err == nil && len(row.status.Apps) == 0 })
	}
	latest := knownLatest()
	if flags.json() {
		return printJSON(stdout, overviewJSON(rows, latest))
	}
	if len(rows) == 0 {
		fmt.Fprintln(stdout, noApps(flags, "apps"))
		return nil
	}
	printApps(stdout, rows)
	printNeeds(stdout, rows, latest)
	return nil
}

func welcome(w io.Writer) {
	fmt.Fprintln(w, terminal.Mark.Render(build.Name)+"  your app on your server. Backups checked every day.")
	fmt.Fprintln(w)
	steps := [][]string{
		{"  " + terminal.Muted.Render("1"), command(w, build.Name+" servers add <user@host>"), terminal.Muted.Render("any server you can ssh to. It gets " + build.Name + " and a name")},
		{"  " + terminal.Muted.Render("2"), command(w, "cd my-app"), terminal.Muted.Render("the app's folder, a git repository")},
		{"  " + terminal.Muted.Render("3"), command(w, build.Name+" deploy --app my-app --server <name>"), terminal.Muted.Render("your app, live, with its backups")},
	}
	fmt.Fprintln(w, terminal.Table(nil, steps, 0))
	fmt.Fprintln(w)
	fmt.Fprintln(w, terminal.Muted.Render("All commands: ")+command(w, build.Name+" help")+terminal.Muted.Render("   Docs: https://moin.run/docs"))
}

func printNeeds(stdout io.Writer, rows []serverRow, latest string) {
	var lines []string
	for _, row := range rows {
		if row.err != nil {
			lines = append(lines, terminal.Failed(commands(stdout, explain(row.err))))
			continue
		}
		for _, app := range row.status.Apps {
			if app.Stopped {
				lines = append(lines, terminal.Muted.Render(app.Name+" is stopped. Start it with ")+command(stdout, build.Name+" start --app "+app.Name+" --server "+row.server))
			}
		}
		for _, need := range row.status.AllNeeds(row.server) {
			if need.Soft {
				lines = append(lines, terminal.Muted.Render(need.Text)+"\n  "+command(stdout, need.Command))
				continue
			}
			lines = append(lines, needLine(stdout, need.Text, need.Command))
		}
		if len(row.status.Watchers) == 0 {
			lines = append(lines, needLine(stdout, row.server+" reports to no watcher. Nobody notices when it is gone.", build.Name+" watcher connect --server "+row.server)+"\n  "+terminal.Muted.Render("Or run your own: https://moin.run/docs/watcher"))
		}
		if build.NewerVersion(latest, row.status.Version) {
			lines = append(lines, outdatedLine(stdout, row.server, latest))
		}
		if row.status.KnocksToday > 0 {
			lines = append(lines, terminal.Muted.Render(row.server+": "+human.Knocks(row.status.KnocksToday)))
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

func needLine(w io.Writer, text, next string) string {
	return terminal.Warn(text + "\n  " + command(w, next))
}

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
	for i, row := range rows {
		if row.err == nil {
			rows[i].server = followName(row.server, row.status, os.Stderr)
		}
	}
	return rows
}

func followName(server string, status daemon.Status, said io.Writer) string {
	if status.Name == "" || status.Name == server || !daemon.ValidServerName(status.Name) {
		return server
	}
	line, ok := findServer(server)
	if !ok {
		return server
	}
	line.name = status.Name
	if other, ok := findServer(line.name); ok {
		printError(said, fmt.Errorf("%s calls itself %s, and you have a server %s already, at %s. The same server twice? Forget one: `%s servers rm --server %s`", server, line.name, line.name, other.target, build.Name, server))
		return server
	}
	if err := saveServer(line); err != nil {
		printError(said, err)
		return server
	}
	_ = forgetServer(server)
	fmt.Fprintln(said, terminal.Muted.Render(server+" is called "+line.name+" now. This laptop follows."))
	return line.name
}

func quietStatus(ctx context.Context, server string) (daemon.Status, error) {
	var status daemon.Status
	err := quietJSON(ctx, server, []string{"apps"}, &status)
	if ctx.Err() != nil {
		return daemon.Status{}, errors.New("no answer in time")
	}
	return status, err
}

func printApps(stdout io.Writer, rows []serverRow) {
	lines := [][]string{}
	for _, row := range rows {
		if row.err != nil {
			lines = append(lines, []string{terminal.Bold.Render(row.server), "", "", badge(stdout, terminal.Badge(terminal.StatusFailed, unreachable(row.err)), unreachable(row.err)), ""})
			continue
		}
		if len(row.status.Apps) == 0 {
			lines = append(lines, []string{terminal.Bold.Render(row.server), terminal.Muted.Render("no apps"), "", "", ""})
		}
		for _, app := range row.status.Apps {
			domain := strings.Join(app.Addresses, " ")
			if app.Password {
				domain += "  " + terminal.Muted.Render("password on")
			}
			deploy := "v" + strconv.Itoa(app.Release)
			if app.Catalog != "" {
				deploy += "  " + terminal.Muted.Render(app.Catalog+" "+app.Version)
			}
			lines = append(lines, []string{terminal.Bold.Render(row.server), app.Name, deploy, appState(stdout, app), domain})
		}
	}
	table(stdout, []string{"SERVER", "APP", "DEPLOY", "STATE", "DOMAIN"}, lines)
}

type serverJSON struct {
	Server      string             `json:"server"`
	Version     string             `json:"version,omitempty"`
	Latest      string             `json:"latest"`
	Outdated    bool               `json:"outdated"`
	Error       string             `json:"error,omitempty"`
	Apps        []daemon.AppStatus `json:"apps"`
	Watchers    []string           `json:"watchers"`
	PublicSSH   bool               `json:"public_ssh"`
	KnocksToday int64              `json:"knocks_today"`
}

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
