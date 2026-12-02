package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/style"
)

// keys is `moin keys`: the SSH keys that may log in as root on each
// server, which is who may run moin there. --server narrows it to one.
// `keys add` and `keys rm` change them.
func keys(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) > 0 && args[0] == "add" {
		return addKey(ctx, args[1:], stdin, stdout)
	}
	if len(args) > 0 && args[0] == "rm" {
		return removeKey(ctx, args[1:], stdin, stdout)
	}
	flags := newFlags("keys", "keys [--server <server>] [--json], or keys add <file.pub> --name <person> --server <server>, or keys rm <name|fingerprint> --server <server>").withServer().withJSON()
	if err := flags.parse(args); err != nil {
		return err
	}
	list := []serverKeys{}
	err := eachServer(ctx, flags, []string{"keys"}, func(server string, keys []daemon.Key) {
		list = append(list, serverKeys{Server: server, Keys: keys})
	})
	if err != nil {
		return err
	}
	if flags.json() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No servers yet.")
		hint(stdout, "Add one:", build.Name+" servers add <user@host>")
		return nil
	}
	unnamed := ""
	for _, each := range list {
		fmt.Fprintln(stdout, style.Bold.Render(each.Server))
		for _, key := range each.Keys {
			name := key.Name
			if name == "" {
				name = style.Muted.Render("unknown")
				unnamed = cmp.Or(unnamed, each.Server)
			}
			fmt.Fprintln(stdout, "  "+name+"  "+style.Muted.Render(key.Fingerprint))
		}
	}
	if unnamed != "" {
		// The same key added again gets the name, on the line it has.
		hint(stdout, "A key without a name: add its file again with one.", build.Name+" keys add <file.pub> --name <person> --server "+unnamed)
		return nil
	}
	hint(stdout, "Each key may log in as root and run "+build.Name+". Add one with", build.Name+" keys add anna.pub --name anna --server "+listedServer(list[0].Server, len(list)))
	return nil
}

// serverKeys is the keys of one server, for `moin keys`.
type serverKeys struct {
	Server string       `json:"server"`
	Keys   []daemon.Key `json:"keys"`
}

// addKey adds the public key in a .pub file, named after the person it
// is for. The file and the name, left out, are asked on a terminal. The
// key of a file added again gets the new name; one that has a name asks
// first.
func addKey(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("keys add", "keys add <file.pub> --name <person> --server <server> [--yes]").withServer().withYes()
	name := flags.String("name", "", flags.does("name"))
	if err := flags.parse(args); err != nil {
		return err
	}
	server, rest, err := serverFlags(flags, 1)
	if err != nil {
		return err
	}
	var file string
	switch {
	case len(rest) == 1:
		file = rest[0]
	case !isTerminal(stdin):
		return flags.wrong()
	default:
		if file, err = askKeyFile(stdin, stdout); err != nil {
			return err
		}
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	pub, err := daemon.PlainKey(string(body))
	if err != nil {
		return fmt.Errorf("%s is not a public SSH key: pass the .pub file, like ~/.ssh/id_ed25519.pub, never the private key", file)
	}
	switch {
	case *name == "" && !isTerminal(stdin):
		return fmt.Errorf("a key needs a name, the person it is for: `%s keys add <file.pub> --name <person> --server %s`", build.Name, server)
	case *name == "":
		if *name, err = ask(stdin, stdout, "Whose key is it, like anna?", ""); err != nil {
			return err
		}
	}
	if !daemon.ValidKeyName(*name) {
		return fmt.Errorf("%q cannot name a key: letters, digits, dots, dashes and underscores", *name)
	}
	// The key may be on the server already: then it gets the new name.
	var keys []daemon.Key
	if err := sshJSON(ctx, server, []string{"keys"}, nil, &keys); err != nil {
		return err
	}
	at := slices.IndexFunc(keys, func(key daemon.Key) bool { return key.Fingerprint == pub.Fingerprint })
	// A name another key has stops on the server, without a question.
	taken := slices.ContainsFunc(keys, func(key daemon.Key) bool { return key.Name == *name && key.Fingerprint != pub.Fingerprint })
	if at >= 0 && !taken && keys[at].Name != "" && keys[at].Name != *name {
		if err := confirm(stdin, stdout, flags.yes(), fmt.Sprintf("%s is on %s already, as %s. Call it %s from now on?", pub.Fingerprint, server, keys[at].Name, *name)); err != nil {
			return err
		}
	}
	var key daemon.Key
	if err := sshJSON(ctx, server, []string{"keys", "set", "--name", *name}, bytes.NewReader(body), &key); err != nil {
		return err
	}
	if at >= 0 {
		was := pub.Fingerprint
		if keys[at].Name != "" {
			was = keys[at].Name + " (" + pub.Fingerprint + ")"
		}
		done(stdout, "The key %s is now called %s", was, key.Name)
		return nil
	}
	done(stdout, "%s may log in to %s as root now", keyName(key), server)
	return nil
}

// askKeyFile asks for the .pub file. Enter takes ~/.ssh/id_ed25519.pub,
// when it is there. A path that starts with ~/ is in your home folder.
func askKeyFile(stdin io.Reader, stdout io.Writer) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	suggested := "~/.ssh/id_ed25519.pub"
	if _, err := os.Stat(filepath.Join(home, ".ssh", "id_ed25519.pub")); err != nil {
		suggested = ""
	}
	file, err := ask(stdin, stdout, "Public key file:", suggested)
	if err != nil {
		return "", err
	}
	if file == "" {
		return "", errors.New("no file, nothing changed")
	}
	if rest, ok := strings.CutPrefix(file, "~/"); ok {
		file = filepath.Join(home, rest)
	}
	return file, nil
}

// removeKey removes a key by its name, the comment at its end, or its
// fingerprint. It never removes a key this laptop logs in with: you
// would lock yourself out. The server keeps root's last key.
func removeKey(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer) error {
	flags := newFlags("keys rm", "keys rm <name|fingerprint> --server <server> [--yes]").withServer().withYes()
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
	var keys []daemon.Key
	if err := sshJSON(ctx, server, []string{"keys"}, nil, &keys); err != nil {
		return err
	}
	own := laptopKeys(ctx, server)
	var matches []daemon.Key
	for _, key := range keys {
		if key.Fingerprint == name || key.Name == name {
			if own[key.Fingerprint] {
				return fmt.Errorf("%s is your own key: this laptop logs in to %s with it. Take it out from another laptop, with another key: `%s keys rm %s --server %s`", keyName(key), server, build.Name, key.Fingerprint, server)
			}
			matches = append(matches, key)
		}
	}
	// One key: it goes by its fingerprint, so a name that changes on the
	// way never takes another. More or none, the server says why.
	if len(matches) == 1 {
		name = matches[0].Fingerprint
	}
	if err := confirm(stdin, stdout, flags.yes(), fmt.Sprintf("Remove the key %s from %s? It can no longer log in.", rest[0], server)); err != nil {
		return err
	}
	var key daemon.Key
	if err := sshJSON(ctx, server, []string{"keys", "rm", name}, nil, &key); err != nil {
		return err
	}
	done(stdout, "%s can no longer log in to %s", keyName(key), server)
	printWhatToChange(stdout)
	return nil
}

// laptopKeys are the fingerprints of the keys this laptop may log in to
// server with: the keys of its SSH agent, and the .pub file of each
// identity file ssh names for it.
func laptopKeys(ctx context.Context, server string) map[string]bool {
	home, _ := os.UserHomeDir()
	expand := func(file string) string {
		if rest, ok := strings.CutPrefix(file, "~/"); ok {
			return filepath.Join(home, rest)
		}
		return file
	}
	// ssh -G prints the config ssh uses for server, without connecting.
	target, address := sshTarget(server)
	args := []string{"-G"}
	if address != "" {
		args = append(args, "-o", "HostName="+address)
	}
	config, _ := exec.CommandContext(ctx, "ssh", append(args, "--", target)...).Output()
	var public strings.Builder
	agent := exec.CommandContext(ctx, "ssh-add", "-L")
	for line := range strings.Lines(string(config)) {
		word, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch word {
		case "identityfile":
			body, _ := os.ReadFile(expand(value) + ".pub")
			public.WriteString(string(body) + "\n")
		case "identityagent":
			// none, or SSH_AUTH_SOCK as it is.
			if value != "none" && value != "SSH_AUTH_SOCK" && !strings.HasPrefix(value, "$") {
				agent.Env = append(os.Environ(), "SSH_AUTH_SOCK="+expand(value))
			}
		}
	}
	listed, _ := agent.Output()
	public.Write(listed)
	own := map[string]bool{}
	for line := range strings.Lines(public.String()) {
		if key, err := daemon.PlainKey(line); err == nil {
			own[key.Fingerprint] = true
		}
	}
	return own
}

// printWhatToChange lists what a key that is out could read as root,
// which no command takes back. The person may still have it.
func printWhatToChange(stdout io.Writer) {
	fmt.Fprintln(stdout, "  "+style.Muted.Render(build.Name+" cannot take back what this key could read. Change what matters:"))
	for _, each := range []string{
		"the env values of the apps",
		"the bucket's secret key",
		"your backup key",
		"the registry and watcher tokens",
		"their access to your tailnet",
		"their " + cloudName + " sessions",
	} {
		fmt.Fprintln(stdout, "  "+style.Muted.Render("- "+each))
	}
	fmt.Fprintln(stdout, "  "+style.Muted.Render("How: https://moin.run/docs/teams#someone-leaves"))
}

// keyName is the name of a key, or its fingerprint when it has none.
func keyName(key daemon.Key) string {
	if key.Name == "" {
		return "The key " + key.Fingerprint
	}
	return key.Name
}
