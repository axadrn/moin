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

var serverThing = Thing{Name: "server", Does: "Your servers", Actions: []Action{
	{Reads: true, Does: "Your servers, and if " + cloudName + " watches them", Flags: []Flag{flagJSON}, Run: listServersCommand},
	{Name: "add", Args: "<user@host>", Asks: []Ask{{"Which server, as user@host?", ""}}, Does: "Add a server. A new one gets " + build.Name + " and a name", Flags: []Flag{
		{"name", "<name>", "the name of a new server, like web-1; asked on a terminal"},
		flagYes,
	}, Run: addServer},
	{Name: "rm", Needs: []string{"server"}, Does: "Forget one. Nothing changes on it", Flags: []Flag{flagServer, flagYes}, Run: removeServer},
	{Name: "secure", Needs: []string{"server"}, Does: "SSH only over Tailscale. A firewall for the rest", Flags: []Flag{
		{"tunnel", "off", "off: the web on ports 80 and 443 again, not through the tunnel"},
		flagServer,
	}, Run: secure},
	{Name: "update", Needs: []string{"server"}, Does: "Update only this server, to this CLI's version", Flags: []Flag{flagServer}, Run: updateServerCommand},
}}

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
	if err != nil {
		return nil, err
	}
	return parseServers(file, string(body))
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
	return "", fmt.Errorf("no server by that name on this laptop.%s Add it: `%s server add <user@host>`", yours, build.Name)
}

func parseServers(file, text string) ([]serverLine, error) {
	var lines []serverLine
	number := 0
	for each := range strings.Lines(text) {
		number++
		fields := strings.Fields(each)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		if len(fields) != 3 {
			return nil, fmt.Errorf("%s line %d has the old form `%s`. Remove that line, then add the server again: `%s server add %s`", file, number, strings.Join(fields, " "), build.Name, fields[0])
		}
		line := serverLine{name: fields[0], target: fields[1]}
		if fields[2] != "-" {
			line.address = fields[2]
		}
		if !slices.ContainsFunc(lines, func(old serverLine) bool { return old.name == line.name }) {
			lines = append(lines, line)
		}
	}
	return lines, nil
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

func listServersCommand(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	if len(c.Args) > 0 {
		return c.wrong()
	}
	list, err := loadServers()
	if err != nil {
		return err
	}
	rows := askServers(ctx, list)
	latest := knownLatest()
	if c.JSON() {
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
		if row.status.Cloud {
			watchers = cloudName
		}
		runs := build.Name + " " + row.status.Version
		if build.NewerVersion(latest, row.status.Version) {
			runs = terminal.Muted.Render(runs + " · outdated")
			outdated = append(outdated, outdatedLine(stdout, row.server, latest))
		}
		lines = append(lines, []string{terminal.Bold.Render(row.server), runs, strconv.Itoa(len(row.status.Apps)), watchers})
	}
	table(stdout, []string{"SERVER", "RUNS", "APPS", "WATCHER"}, lines)
	if len(outdated) > 0 {
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, strings.Join(outdated, "\n"))
	}
	return nil
}

func outdatedLine(w io.Writer, server, latest string) string {
	return terminal.Muted.Render(server+" is outdated, newest "+latest+". Update it with ") + command(w, build.Name+" update")
}

func addServer(ctx context.Context, c *Call) error {
	stdin, stdout := c.Stdin, c.Stdout
	name := c.Flag("name")
	word := c.Args[0]
	lines, err := readServers()
	if err != nil {
		return err
	}
	line, server := serverLine{target: word}, word
	if index := slices.IndexFunc(lines, func(each serverLine) bool { return each.target == word }); index >= 0 {
		line, server = lines[index], lines[index].name
	} else if known, ok := findServer(word); ok {
		return fmt.Errorf("%s is the name of a server here, reached at %s. Add another server by its address: `%s server add <user@host>`", word, known.target, build.Name)
	}
	info, err := probe(ctx, server)
	if err != nil {
		return err
	}
	if info.version != "" && info.version != build.Version {
		if build.IsRelease(info.version) && build.NewerVersion(oldestServer, info.version) {
			return fmt.Errorf("%s runs %s %s, too old for this CLI. Download %s %s from %s/tag/%s, run its `update --server %s`, then `%s server add %s` again", line.target, build.Name, info.version, build.Name, oldestServer, build.Releases, oldestServer, line.target, build.Name, line.target)
		}
		if build.NewerVersion(info.version, build.Version) {
			return fmt.Errorf("%s runs %s %s, newer than this CLI. Run `%s update`, then add it again: `%s server add %s`", line.target, build.Name, info.version, build.Name, build.Name, line.target)
		}
		if err := confirm(ctx, c.Yes(), fmt.Sprintf("%s runs %s %s. Update it to %s?", line.target, build.Name, info.version, build.Version)); err != nil {
			return err
		}
		if err := updateServer(ctx, server, info, stdin, stdout); err != nil {
			return err
		}
		info.version = build.Version
	}
	var status daemon.Status
	if info.version != "" {
		if err := sshJSON(ctx, server, []string{"apps"}, nil, &status); err != nil {
			return err
		}
	}
	switch {
	case status.Name != "" && !daemon.ValidServerName(status.Name):
		return fmt.Errorf("the server calls itself %q, which cannot name a server. Fix name: in its /etc/%s/config.yml", status.Name, build.Name)
	case status.Name == "":
		if name, err = askName(ctx, line.target, name); err != nil {
			return err
		}
	case name != "" && name != status.Name:
		return fmt.Errorf("this server is called %s. Its name stays: `%s server add %s` without --name", status.Name, build.Name, line.target)
	default:
		name = status.Name
	}
	if err := nameFree(name, line.target); err != nil {
		return err
	}
	if !info.docker || status.Name == "" {
		if err := setUp(ctx, server, name, info, c.Yes(), stdin, stdout); err != nil {
			return err
		}
	}
	if reach := tailnetAddress(ctx, server); reach != "" {
		line.address = reach
	}
	old := line.name
	line.name = name
	if err := saveServer(line); err != nil {
		return err
	}
	if old != "" && old != line.name {
		_ = forgetServer(old)
	}
	if info.version == "" {
		done(stdout, "%s runs %s now. Deploy an app from its folder: `%s app deploy --app <app> --server %s`", line.name, build.Name, build.Name, line.name)
		return nil
	}
	done(stdout, "This is %s, with %s. `%s` shows it now", line.name, human.Counted(len(status.Apps), "app", "apps"), build.Name)
	return nil
}

func askName(ctx context.Context, target, given string) (string, error) {
	on, ok := onTerminal(ctx)
	if given == "" && !ok {
		return "", fmt.Errorf("the new server needs a name: `%s server add %s --name <name>`", build.Name, target)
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
		return fmt.Errorf("you have a server named %s already, at %s. The same one at a new address: `%s server rm --server %s` first. Another server: add it with another name", name, line.target, build.Name, name)
	}
	return nil
}

func removeServer(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	server := c.Server()
	if _, ok := onTerminal(ctx); !c.Yes() && !ok {
		return fmt.Errorf("this forgets %s on this laptop. Without a terminal, add --yes. Type: `%s server rm --server %s --yes`", server, build.Name, server)
	}
	if err := confirm(ctx, c.Yes(), "Forget "+server+" on this laptop?"); err != nil {
		return err
	}
	if err := forgetServer(server); err != nil {
		return err
	}
	done(stdout, "%s forgot %s. Nothing changed on the server", build.Name, server)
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

func quietStatus(ctx context.Context, server string) (daemon.Status, error) {
	var status daemon.Status
	err := quietJSON(ctx, server, []string{"apps"}, &status)
	if ctx.Err() != nil {
		return daemon.Status{}, errors.New("no answer in time")
	}
	return status, err
}
