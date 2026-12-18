package cli

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/daemon"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var keyThing = Thing{Name: "key", Does: "The SSH keys that may log in as root", Actions: []Action{
	{Does: "The SSH keys that may log in as root", Flags: []Flag{flagServer, flagJSON}, Run: keys},
	{Name: "add", Args: "<file.pub>", Asks: []Ask{{"Which public key file?", "~/.ssh/id_ed25519.pub"}}, Needs: []string{"server"}, Does: "Let one more key in, named after its person", Flags: []Flag{
		{"name", "<person>", "who the key is for, like anna; one key per name. Asked on a terminal"},
		flagServer,
	}, Run: addKey},
	{Name: "rm", Args: "<key>", Asks: []Ask{{"Which key, by its name or fingerprint?", ""}}, Needs: []string{"server"}, Does: "Take a key out, by its name or fingerprint. Then it says what to change", Flags: []Flag{flagServer, flagYes}, Run: removeKey},
}}

func keys(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	list := []serverKeys{}
	err := eachServer(ctx, c, []string{"keys"}, func(server string, keys []daemon.Key) {
		list = append(list, serverKeys{Server: server, Keys: keys})
	})
	if err != nil {
		return err
	}
	if c.JSON() {
		return printJSON(stdout, list)
	}
	if len(list) == 0 {
		noServers(stdout)
		return nil
	}
	unnamed := ""
	for _, each := range list {
		fmt.Fprintln(stdout, terminal.Heading(each.Server, ""))
		for _, key := range each.Keys {
			name := key.Name
			if name == "" {
				name = terminal.Muted.Render("unknown")
				unnamed = cmp.Or(unnamed, each.Server)
			}
			fmt.Fprintln(stdout, terminal.Item(name, key.Fingerprint))
		}
	}
	if unnamed != "" {
		hint(stdout, "A key without a name: take it out, then add it again with --name.", build.Name+" key rm <fingerprint> --server "+unnamed)
		return nil
	}
	hint(stdout, "Each key may log in as root and run "+build.Name+". Add one with", build.Name+" key add anna.pub --name anna --server "+listedServer(list[0].Server, len(list)))
	return nil
}

type serverKeys struct {
	Server string       `json:"server"`
	Keys   []daemon.Key `json:"keys"`
}

func addKey(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	name := c.Flag("name")
	server, file := c.Server(), c.Args[0]
	on, ok := onTerminal(ctx)
	if rest, found := strings.CutPrefix(file, "~/"); found {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		file = filepath.Join(home, rest)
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
	case name == "" && !ok:
		return fmt.Errorf("a key needs a name, the person it is for: `%s key add <file.pub> --name <person> --server %s`", build.Name, server)
	case name == "":
		if name, err = on.input(ctx, "Whose key is it, like anna?", ""); err != nil {
			return err
		}
	}
	if !daemon.ValidKeyName(name) {
		return fmt.Errorf("%q cannot name a key: letters, digits, dots, dashes and underscores", name)
	}
	var keys []daemon.Key
	if err := sshJSON(ctx, server, []string{"keys"}, nil, &keys); err != nil {
		return err
	}
	if at := slices.IndexFunc(keys, func(key daemon.Key) bool { return key.Fingerprint == pub.Fingerprint }); at >= 0 {
		if keys[at].Name == "" {
			return fmt.Errorf("that key is on %s already, as unknown. To name it, take it out first: `%s key rm <fingerprint> --server %s`, then add it again", server, build.Name, server)
		}
		return fmt.Errorf("that key is on %s already, as %s", server, keys[at].Name)
	}
	var key daemon.Key
	if err := sshJSON(ctx, server, []string{"keys", "set", "--name", name}, bytes.NewReader(body), &key); err != nil {
		return err
	}
	done(stdout, "%s may log in to %s as root now", keyName(key), server)
	return nil
}

func removeKey(ctx context.Context, c *Call) error {
	stdout := c.Stdout
	server, name := c.Server(), c.Args[0]
	var keys []daemon.Key
	if err := sshJSON(ctx, server, []string{"keys"}, nil, &keys); err != nil {
		return err
	}
	key, err := daemon.FindKey(keys, name, server, "rm <fingerprint>")
	if err != nil {
		return err
	}
	if err := confirm(ctx, c.Yes(), fmt.Sprintf("Remove the key %s from %s? It can no longer log in.", keyWithFingerprint(key), server)); err != nil {
		return err
	}
	if err := sshJSON(ctx, server, []string{"keys", "rm", key.Fingerprint}, nil, &key); err != nil {
		return err
	}
	done(stdout, "%s can no longer log in to %s", keyName(key), server)
	printWhatToChange(stdout)
	return nil
}

func keyWithFingerprint(key daemon.Key) string {
	if key.Name == "" {
		return key.Fingerprint
	}
	return key.Name + " (" + key.Fingerprint + ")"
}

func printWhatToChange(stdout io.Writer) {
	note(stdout, build.Name+" cannot take back what this key could read. Change what matters:")
	for _, each := range []string{
		"the env values of the apps",
		"the bucket's secret key",
		"your backup key",
		"the registry token and the token of " + cloudName,
		"their access to your tailnet",
		"their " + cloudName + " sessions",
	} {
		note(stdout, "- "+each)
	}
	note(stdout, "How: https://moin.run/docs/teams#someone-leaves")
}

func keyName(key daemon.Key) string {
	if key.Name == "" {
		return "The key " + key.Fingerprint
	}
	return key.Name
}
