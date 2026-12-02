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

// serversFile is your servers, one per line: the server's own name, how
// this laptop reaches it, which is what ssh gets, and the address ssh
// dials instead, like its tailnet address once `moin secure` closed
// public SSH, or "-" for none:
//
//	web-1 root@203.0.113.7 -
//	web-2 web-2 100.64.0.2
//
// The target is user@host, an IP, a tailnet name or an alias of your ssh
// config. A line from before has the word ssh reached it by alone, or the
// word and the address. The server's name is that word without its user:
// the first deploy named the server so.
func serversFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "servers"), nil
}

// serverLine is one server of the servers file.
type serverLine struct {
	name    string // the server's own name, like web-1
	target  string // what ssh gets, like root@203.0.113.7
	address string // where ssh dials instead, "" for where target says
}

// readServers reads the servers file. None when it is not there.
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

// loadServers reads the names of the servers file.
func loadServers() ([]string, error) {
	lines, err := readServers()
	var names []string
	for _, line := range lines {
		names = append(names, line.name)
	}
	return names, err
}

// findServer is the line of the servers file named name.
func findServer(name string) (serverLine, bool) {
	lines, _ := readServers()
	index := slices.IndexFunc(lines, func(line serverLine) bool { return line.name == name })
	if index < 0 {
		return serverLine{}, false
	}
	return lines[index], true
}

// knownServer is name when this laptop has a server of that name. Any
// other word stops: moin never takes it as a host to try. A word that is
// how this laptop reaches one, like root@203.0.113.7 for 203.0.113.7,
// stops with that server's name.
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
	// The target first: only then user@ and the name, like root@web-1.
	_, host, found := strings.Cut(name, "@")
	for _, matches := range []func(serverLine) bool{
		func(line serverLine) bool { return line.target == name },
		func(line serverLine) bool { return found && host == line.name },
	} {
		if index := slices.IndexFunc(lines, matches); index >= 0 {
			return "", calledOther{typed: name, name: lines[index].name}
		}
	}
	yours := ""
	if len(names) > 0 {
		yours = " Yours: " + strings.Join(names, ", ") + "."
	}
	// Never the word typed: it may hold a secret. Only your servers.
	return "", fmt.Errorf("no server by that name on this laptop.%s Add it: `%s servers add <user@host>`", yours, build.Name)
}

// calledOther is a value of --server that this laptop calls by another
// name: how it reaches the server, or the word it went by before.
type calledOther struct {
	typed, name string
}

func (e calledOther) Error() string {
	return fmt.Sprintf("%s is %s on this laptop", e.typed, e.name)
}

// line is the command to type, with the server's name. It is built from
// the command's own words, --app and --server, and <…> for anything
// else: it never replays what you typed, which may hold a secret, like a
// token.
func (e calledOther) line(args []string) string {
	words := commandWords(args)
	rest := args[len(words):]
	parts := append([]string{build.Name}, words...)
	app, others := "", 0
	for i := 0; i < len(rest); i++ {
		if rest[i] == "--" {
			// What follows is a command's own, like exec's: never a flag.
			others += len(rest) - i
			break
		}
		name, value, hasValue := strings.Cut(strings.TrimLeft(rest[i], "-"), "=")
		if !strings.HasPrefix(rest[i], "-") || (name != "app" && name != "server") {
			others++
			continue
		}
		if !hasValue && i+1 < len(rest) {
			value = rest[i+1]
			i++
		}
		if name == "app" && checkApp(value) == nil {
			app = value
		}
	}
	if app != "" {
		parts = append(parts, "--app", app)
	}
	parts = append(parts, "--server", e.name)
	if others > 0 {
		parts = append(parts, "<…>")
	}
	return strings.Join(parts, " ")
}

// commandWords are the first words of args that name a command of the
// table, like keys rm.
func commandWords(args []string) []string {
	longest := 0
	for _, group := range commandTable {
		for _, row := range group.Commands {
			fields := strings.Fields(row.Words)
			if len(fields) > longest && len(args) >= len(fields) && slices.Equal(args[:len(fields)], fields) {
				longest = len(fields)
			}
		}
	}
	return args[:longest]
}

// parseServers reads one server per line. Blank lines and # comments are
// skipped, a name twice counts once.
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

// saveServer puts line in the servers file. It takes the place of the
// line of the same name or the same target: one server, one line.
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

// setAddress has moin reach server at address from now on. The server
// keeps its name, in the list and everywhere else.
func setAddress(server, address string) error {
	line, ok := findServer(server)
	if !ok {
		line = serverLine{name: server, target: server}
	}
	line.address = address
	return saveServer(line)
}

// writeServers writes the servers file.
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

// servers is `moin servers`, your servers with their watchers, and
// `servers add|rm`.
func servers(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 && args[0] == "add" {
		return addServerCommand(ctx, args[1:], stdin, stdout)
	}
	if len(args) > 0 && args[0] == "rm" {
		return removeServerCommand(args[1:], stdin, stdout)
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
		fmt.Fprintln(stdout, "No servers yet.")
		hint(stdout, "Add one:", build.Name+" servers add <user@host>")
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
		return []string{build.Name + " update", build.Name + " update --server " + server}
	}
	return []string{build.Name + " update --server " + server}
}

// addServerCommand is `moin servers add <user@host|ip|tailnet name>`. It
// connects once. A server with moin says its own name, so a teammate
// types none. A new server gets moin, after a yes, and the name --name
// gives it or you type: moin never makes one up, not from an IP. With no
// app it runs the firewall, the knocks and the reports, and no proxy.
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
	// The word is how to reach the server, never its name. A server this
	// laptop reaches that way is asked again, at its address.
	lines, err := readServers()
	if err != nil {
		return err
	}
	line, server := serverLine{target: word}, word
	if index := slices.IndexFunc(lines, func(each serverLine) bool { return each.target == word }); index >= 0 {
		line, server = lines[index], lines[index].name
	} else if known, ok := findServer(word); ok {
		// ssh would go to the server of that name, maybe not the one meant.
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
		// A moin too old to say its name leaves the name out.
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
		// It has a name, but its moin does not say it.
		return fmt.Errorf("%s runs %s %s, which does not say its name. Whoever has it on their laptop updates it first: `%s update --server <name>`. Then add it again: `%s servers add %s`", line.target, build.Name, info.version, build.Name, build.Name, line.target)
	case status.Name == "":
		// A new server: it gets a name.
		if *name, err = askName(line.target, *name, stdin, stdout); err != nil {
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
	// A tailnet name changes with `servers rename`, the tailnet address
	// stays: this laptop keeps the address.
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
	done(stdout, "This is %s, with %s. `%s` shows it now", line.name, counted(len(status.Apps), "app"), build.Name)
	return nil
}

// askName is the name of a new server: given, or asked on a terminal.
// Without a terminal it stops with the command that names it.
func askName(target, given string, stdin io.Reader, stdout io.Writer) (string, error) {
	if given == "" && !isTerminal(stdin) {
		return "", fmt.Errorf("the new server needs a name: `%s servers add %s --name <name>`", build.Name, target)
	}
	if given == "" {
		var err error
		if given, err = ask(stdin, stdout, "Name for this server, like web-1?", ""); err != nil {
			return "", err
		}
	}
	return given, daemon.CheckServerName(given)
}

// nameFree fails when this laptop has another server called name: one
// name, one server, or a command could go to the wrong one.
func nameFree(name, target string) error {
	if line, ok := findServer(name); ok && line.target != target {
		return fmt.Errorf("you have a server named %s already, at %s. Another server: give one a new name for your whole team, `%s servers rename <new-name> --server %s`. The same one at a new address: `%s servers rm --server %s` first", name, line.target, build.Name, name, build.Name, name)
	}
	return nil
}

// removeServerCommand is `moin servers rm --server <server>`: moin
// forgets the server. Nothing changes on it.
func removeServerCommand(args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("servers rm", "servers rm --server <server> [--yes]").withServer().withYes()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, _, err := serverFlags(flags, 0)
	if err != nil {
		return err
	}
	if !flags.yes() && !isTerminal(stdin) {
		return fmt.Errorf("this forgets %s on this laptop. Without a terminal, add --yes. Type: `%s servers rm --server %s --yes`", server, build.Name, server)
	}
	if err := confirm(stdin, stdout, flags.yes(), "Forget "+server+" on this laptop?"); err != nil {
		return err
	}
	if err := forgetServer(server); err != nil {
		return err
	}
	done(stdout, "%s forgot %s. Nothing changed on the server", build.Name, server)
	return nil
}

// renameServerCommand is `moin servers rename <new-name> --server
// <server>`: a new name for the whole team. The server keeps it in its
// config and in its tailnet, and this laptop follows. Other laptops
// follow the next time they ask it (followName).
func renameServerCommand(ctx context.Context, args []string, stdout io.Writer) error {
	flags := newFlags("servers rename", "servers rename <new-name> --server <server>").withServer()
	if err := flags.parse(args); err != nil {
		return err
	}
	server, rest, err := serverFlags(flags, 1)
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
	// The rename changes the server's tailnet name, its tailnet address
	// stays. When ssh dials it by that name, this laptop moves to the
	// address first, while the old name still answers.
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
		fmt.Fprintln(stdout, style.Warning.Render("!")+" Tailscale kept its old name: "+renamed.Tailscale)
	}
	if reach != "" {
		fmt.Fprintln(stdout, "  "+style.Muted.Render(build.Name+" reaches "+name+" at "+reach+" from now on, its tailnet address."))
	}
	if len(renamed.FormerNames) > 0 {
		fmt.Fprintln(stdout, "  "+style.Muted.Render("Copies from before stay where they are, in "+strings.Join(renamed.FormerNames, "/ and ")+"/ in the bucket, until they expire. New ones go to "+name+"/."))
	}
	fmt.Fprintln(stdout, "  "+style.Muted.Render("Other laptops follow the next time they run `"+build.Name+"`, `"+build.Name+" servers` or `"+build.Name+" apps`."))
	return nil
}

// forgetServer takes server out of the servers file.
func forgetServer(server string) error {
	lines, err := readServers()
	if err != nil {
		return err
	}
	return writeServers(slices.DeleteFunc(lines, func(line serverLine) bool { return line.name == server }))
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
// its apps, asked in parallel, each with one SSH call. On `moin apps`,
// --app and --server narrow it.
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
		// Only the servers that run the app, and those that did not answer.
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

// welcome is `moin` before the first server: what moin is, and the
// three steps to an app on a server.
func welcome(w io.Writer) {
	fmt.Fprintln(w, style.Mark.Render(build.Name)+"  your app on your server. Backups checked every day.")
	fmt.Fprintln(w)
	steps := [][3]string{
		{"1", build.Name + " servers add <user@host>", "any server you can ssh to. It gets " + build.Name + " and a name"},
		{"2", "cd my-app", "the app's folder, a git repository"},
		{"3", build.Name + " deploy --app my-app --server <name>", "your app, live, with its backups"},
	}
	for _, step := range steps {
		fmt.Fprintln(w, "  "+style.Muted.Render(step[0])+"  "+command(w, step[1])+strings.Repeat(" ", max(42-len(step[1]), 1))+style.Muted.Render(step[2]))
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
				lines = append(lines, style.Muted.Render(app.Name+" is stopped. Start it with ")+command(stdout, build.Name+" start --app "+app.Name+" --server "+row.server))
			case !app.Running:
				lines = append(lines, needLine(stdout, app.Name+" crashed. Its logs say why.", build.Name+" logs --app "+app.Name+" --server "+row.server))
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
			lines = append(lines, needLine(stdout, row.server+": port 22 is open to the internet.", build.Name+" secure --server "+row.server))
		}
		if len(row.status.Watchers) == 0 {
			lines = append(lines, needLine(stdout, row.server+" reports to no watcher. Nobody notices when it is gone.", build.Name+" watcher connect --server "+row.server)+"\n  "+style.Muted.Render("Or run your own: https://moin.run/docs/watcher"))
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
	for i, row := range rows {
		if row.err == nil {
			rows[i].server = followName(row.server, row.status, os.Stderr)
		}
	}
	return rows
}

// followName follows a server that answers with another name than this
// laptop's, as after a rename on another laptop: its line takes the new
// name, and one line to said says so. It returns the name this laptop
// calls the server now.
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
	fmt.Fprintln(said, style.Muted.Render(server+" is called "+line.name+" now. This laptop follows."))
	return line.name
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
