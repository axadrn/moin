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
	"syscall"
	"time"
	"unicode"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/provider"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/protocol"
)

var flagForce = Flag{"force", "", "forget even if apps still run or the server is unreachable"}

var serverThing = Thing{Name: "server", Does: "Manage your servers", Actions: []Action{
	{Reads: true, Does: "List your servers and their " + cloudName + " status", Flags: []Flag{flagJSON}, Run: listServersCommand},
	{Name: "add", Args: "<user@host>", Asks: []Ask{{"Which server, as user@host?", ""}}, Does: "Add a server over SSH and set up " + build.Name, Flags: []Flag{
		{"name", "<name>", "name for a new server, like web-1 (asked if omitted)"},
		flagYes,
	}, Run: addServer},
	{Name: "create", Does: "Create a server in your cloud provider account and set up " + build.Name, Flags: []Flag{
		{"provider", "<provider>", "provider: " + strings.Join(provider.Names, ", ") + " (asked if omitted)"},
		{"name", "<name>", "name for the new server, like web-1 (asked if omitted)"},
		{"place", "<place>", "provider region or location (asked if omitted)"},
		{"size", "<size>", "server size or plan (asked if omitted)"},
		{"key", "<file.pub>", "public SSH key file (defaults to ~/.ssh/id_ed25519.pub, id_ecdsa.pub, or id_rsa.pub)"},
		flagYes,
		flagJSON,
	}, Run: createServer},
	{Name: "rm", Needs: []string{"server"}, Confirm: "type", Does: "Remove a server from this computer (nothing changes on the server)", Flags: []Flag{flagForce, flagServer, flagYes}, Run: removeServer},
	{Name: "secure", Needs: []string{"server"}, Does: "Lock down SSH to Tailscale and turn on the firewall", Flags: []Flag{
		{"tunnel", "off", "set to off to reopen ports 80 and 443 without a Cloudflare Tunnel"},
		flagServer,
	}, Run: secure},
	{Name: "update", Needs: []string{"server"}, Does: "Update one server to match this CLI's version", Flags: []Flag{flagServer}, Run: updateServerCommand},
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
	names, err := loadServers()
	if err != nil {
		return "", err
	}
	if slices.Contains(names, name) {
		return name, nil
	}
	yours := ""
	if len(names) > 0 {
		yours = " Yours: " + strings.Join(names, ", ") + "."
	}
	return "", fmt.Errorf("no server by that name on this computer.%s Add it: `%s server add <user@host>`", yours, build.Name)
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
			return nil, fmt.Errorf("%s line %d: expected <name> <target> <address>, got %q", file, number, strings.Join(fields, " "))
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

func modifyServers(edit func([]serverLine) []serverLine) error {
	file, err := serversFile()
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(file+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	lines, err := readServers()
	if err != nil {
		return err
	}
	return writeServers(edit(lines))
}

func upsertServer(lines []serverLine, line serverLine) []serverLine {
	same := func(old serverLine) bool { return old.name == line.name || old.target == line.target }
	index := slices.IndexFunc(lines, same)
	lines = slices.DeleteFunc(lines, same)
	if index < 0 {
		index = len(lines)
	}
	return slices.Insert(lines, index, line)
}

func saveServer(line serverLine) error {
	return modifyServers(func(lines []serverLine) []serverLine {
		return upsertServer(lines, line)
	})
}

func setAddress(server, address string) error {
	return modifyServers(func(lines []serverLine) []serverLine {
		index := slices.IndexFunc(lines, func(line serverLine) bool { return line.name == server })
		if index >= 0 {
			lines[index].address = address
			return lines
		}
		return upsertServer(lines, serverLine{name: server, target: server, address: address})
	})
}

func writeServers(lines []serverLine) error {
	file, err := serversFile()
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var text strings.Builder
	for _, line := range lines {
		if line.target == "" || strings.IndexFunc(line.target, unicode.IsSpace) >= 0 {
			return fmt.Errorf("%q is not a server address: no spaces", line.target)
		}
		fmt.Fprintln(&text, line.name, line.target, cmp.Or(line.address, "-"))
	}
	temp, err := os.CreateTemp(dir, "servers.tmp-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	_, err = temp.WriteString(text.String())
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tempName, file)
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
			lines = append(lines, []string{terminal.Bold.Render(row.server), badge(stdout, terminal.Badge(terminal.StatusFailed, unreachable(row.err)), unreachable(row.err)), "", terminal.Muted.Render(row.err.Error())})
			continue
		}
		cloud := terminal.Warning.Render(daemon.NoCloud)
		if row.status.Cloud {
			cloud = cloudName
		}
		runs := build.Name + " " + row.status.Version
		if build.NewerVersion(latest, row.status.Version) {
			runs = terminal.Muted.Render(runs + " · outdated")
			outdated = append(outdated, outdatedLine(stdout, row.server, latest))
		}
		lines = append(lines, []string{terminal.Bold.Render(row.server), runs, strconv.Itoa(len(row.status.Apps)), cloud})
	}
	table(stdout, []string{"SERVER", "RUNS", "APPS", "CLOUD"}, lines)
	if len(outdated) > 0 {
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, strings.Join(outdated, "\n"))
	}
	return nil
}

func outdatedLine(w io.Writer, server, latest string) string {
	return terminal.Muted.Render(server+" is outdated, newest "+latest+". Update it with ") + command(w, build.Name+" update")
}

type addedServer struct {
	name   string
	target string
	fresh  bool
	apps   int
}

func addServer(ctx context.Context, c *Call) error {
	word := c.Args[0]
	if word == "" || strings.IndexFunc(word, unicode.IsSpace) >= 0 {
		return fmt.Errorf("%q is not a server address: no spaces", word)
	}
	res, err := addServerTarget(ctx, word, c.Flag("name"), c.Yes(), c.Stdin, c.Stdout)
	if err != nil {
		return err
	}
	if res.fresh {
		done(c.Stdout, "%s runs %s now. Deploy an app from its folder: `%s app deploy --app <app> --server %s`", res.name, build.Name, build.Name, res.name)
		return nil
	}
	done(c.Stdout, "This is %s, with %s. `%s` shows it now", res.name, human.Counted(res.apps, "app", "apps"), build.Name)
	return nil
}

func addServerTarget(ctx context.Context, word, name string, yes bool, stdin io.Reader, stdout io.Writer) (addedServer, error) {
	line, server, err := lookupAddTarget(word)
	if err != nil {
		return addedServer{}, err
	}
	info, err := probe(ctx, server)
	if err != nil {
		return addedServer{}, err
	}
	if err := matchServerVersion(ctx, server, line.target, &info, yes, stdout); err != nil {
		return addedServer{}, err
	}
	var status daemon.Status
	if info.version != "" {
		if err := sshJSON(ctx, server, []string{"apps"}, nil, &status); err != nil {
			return addedServer{}, err
		}
	}
	name, err = resolveAddedName(ctx, line.target, name, status)
	if err != nil {
		return addedServer{}, err
	}
	if err := nameFree(name, line.target); err != nil {
		return addedServer{}, err
	}
	if !info.docker || status.Name == "" {
		if err := setUp(ctx, server, name, info, yes, stdin, stdout); err != nil {
			return addedServer{}, err
		}
	}
	if reach := tailnetAddress(ctx, server); reach != "" {
		line.address = reach
	}
	line.name = name
	if err := saveServer(line); err != nil {
		return addedServer{}, err
	}
	return addedServer{name: line.name, target: line.target, fresh: info.version == "", apps: len(status.Apps)}, nil
}

func lookupAddTarget(word string) (serverLine, string, error) {
	lines, err := readServers()
	if err != nil {
		return serverLine{}, "", err
	}
	if index := slices.IndexFunc(lines, func(each serverLine) bool { return each.target == word }); index >= 0 {
		return lines[index], lines[index].name, nil
	}
	if known, ok := findServer(word); ok {
		return serverLine{}, "", fmt.Errorf("%s is the name of a server here, reached at %s. Add another server by its address: `%s server add <user@host>`", word, known.target, build.Name)
	}
	return serverLine{target: word}, word, nil
}

func matchServerVersion(ctx context.Context, server, target string, info *serverInfo, yes bool, stdout io.Writer) error {
	if info.version == "" || info.version == build.Version {
		return nil
	}
	if build.NewerVersion(info.version, build.Version) {
		return fmt.Errorf("%s runs %s %s, newer than this CLI. Run `%s update`, then add it again: `%s server add %s`", target, build.Name, info.version, build.Name, build.Name, target)
	}
	if err := confirm(ctx, yes, fmt.Sprintf("%s runs %s %s. Update it to %s?", target, build.Name, info.version, build.Version)); err != nil {
		return err
	}
	if err := updateServer(ctx, server, *info, stdout); err != nil {
		return err
	}
	info.version = build.Version
	return nil
}

func resolveAddedName(ctx context.Context, target, name string, status daemon.Status) (string, error) {
	if status.Name == "" {
		return askName(ctx, target, name)
	}
	if err := protocol.CheckName(status.Name); err != nil {
		return "", err
	}
	if name != "" && name != status.Name {
		return "", fmt.Errorf("this server is called %s. Its name stays: `%s server add %s` without --name", status.Name, build.Name, target)
	}
	return status.Name, nil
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
	return given, protocol.CheckName(given)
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
	if !c.On("force") {
		status, err := serverStatus(ctx, server)
		if err != nil && unreachable(err) == "unreachable" {
			return fmt.Errorf("%s is unreachable. Use --force if the server is gone: `%s server rm --server %s --force`", server, build.Name, server)
		}
		if err != nil {
			return fmt.Errorf("%w. Or forget it on this computer anyway: `%s server rm --server %s --force`", err, build.Name, server)
		}
		if len(status.Apps) > 0 {
			return fmt.Errorf("%s still has %s. Remove them first", server, human.Counted(len(status.Apps), "app", "apps"))
		}
	}
	if _, ok := onTerminal(ctx); !c.Yes() && !ok {
		extra := ""
		if c.On("force") {
			extra = " --force"
		}
		return fmt.Errorf("this forgets %s on this computer. Without a terminal, add --yes. Type: `%s server rm --server %s%s --yes`", server, build.Name, server, extra)
	}
	if err := confirm(ctx, c.Yes(), "Forget "+server+" on this computer?"); err != nil {
		return err
	}
	if err := forgetServer(server); err != nil {
		return err
	}
	done(stdout, "%s forgot %s. Nothing changed on the server", build.Name, server)
	return nil
}

func forgetServer(server string) error {
	return modifyServers(func(lines []serverLine) []serverLine {
		return slices.DeleteFunc(lines, func(line serverLine) bool { return line.name == server })
	})
}

var serverStatus = func(ctx context.Context, server string) (daemon.Status, error) {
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
