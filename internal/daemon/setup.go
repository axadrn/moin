package daemon

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"

	"github.com/axadrn/moin/internal/build"
)

// daemonUnit is the systemd unit that runs `moin daemon`, the timers.
var daemonUnit = `[Unit]
Description=` + build.Name + ` daemon
After=network-online.target docker.service
Wants=network-online.target docker.service

[Service]
ExecStart=` + installedPath + ` daemon
Restart=always
RestartSec=2

[Install]
WantedBy=multi-user.target
`

// SetUpHere makes this server run the daemon: it writes name, the name
// you call the server, into the config when it has none yet, and installs
// and starts the systemd unit. Running it again changes nothing.
func SetUpHere(ctx context.Context, name string) error {
	if err := nameServer(name); err != nil {
		return err
	}
	if body, _ := os.ReadFile(unitFile); string(body) != daemonUnit {
		if err := writeWhole(unitFile, []byte(daemonUnit)); err != nil {
			return err
		}
		if err := os.Chmod(unitFile, 0o644); err != nil {
			return err
		}
		if out, err := exec.CommandContext(ctx, "systemctl", "daemon-reload").CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w: %s", err, out)
		}
	}
	out, err := exec.CommandContext(ctx, "systemctl", "enable", "--now", build.Name+"-daemon").CombinedOutput()
	if err != nil {
		return fmt.Errorf("start the %s daemon: %w: %s", build.Name, err, out)
	}
	return nil
}

// serverName is a name a server can have: it names the server's folder
// in the bucket and the server at its watchers. A name from before the
// strict rule (newServerName) keeps working.
var serverName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// newServerName is a name moin gives a server: lowercase letters, digits
// and dashes, at most 63, like a DNS label. So Tailscale shows the same
// name.
var newServerName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// CheckServerName says why name cannot be the new name of a server.
func CheckServerName(name string) error {
	if !newServerName.MatchString(name) {
		return fmt.Errorf("%q cannot name a server: lowercase letters, digits and dashes, at most 63, starting and ending with a letter or digit", name)
	}
	return nil
}

// nameServer writes name into the config of a server that has no name.
// A name it has stays: `moin servers rename` changes it.
func nameServer(name string) error {
	config, err := readConfig()
	if err != nil || config.Name != "" {
		return err
	}
	if err := CheckServerName(name); err != nil {
		return err
	}
	return changeConfig(func(config *Config) error {
		// A name another command gave it meanwhile stays.
		if config.Name == "" {
			config.Name = name
		}
		return nil
	})
}

// Renamed is what `moin servers rename` did: the server's new name, and
// the former names whose folders in the bucket still hold copies.
type Renamed struct {
	Name        string   `json:"name"`
	FormerNames []string `json:"former_names"`
	// Tailnet is true when the server took the new name in its tailnet
	// too. Tailscale says why the tailnet kept the old name, "" when it
	// took the new one or the server is in none. The rename itself counts.
	Tailnet   bool   `json:"tailnet,omitempty"`
	Tailscale string `json:"tailscale,omitempty"`
}

// RenameServerHere gives the server a new name, for the whole team. New
// copies go to the folder of the new name. A bucket has no rename, and a
// locked copy can't move: the old name goes to former_names, and its
// copies stay where they are until they expire. In a tailnet the server
// takes the new name there too.
func RenameServerHere(ctx context.Context, name string) (Renamed, error) {
	if err := CheckServerName(name); err != nil {
		return Renamed{}, err
	}
	renamed := Renamed{Name: name}
	err := changeConfig(func(config *Config) error {
		// A server without a name in its config has its hostname as name,
		// and its copies under it.
		if config.Name == name {
			return fmt.Errorf("this server is called %s already", name)
		}
		old := named(*config).Name
		config.Name = name
		// A name it had before is its own folder again.
		config.FormerNames = slices.DeleteFunc(config.FormerNames, func(former string) bool { return former == name })
		if config.Bucket != nil && old != "" && old != name && !slices.Contains(config.FormerNames, old) {
			config.FormerNames = append(config.FormerNames, old)
		}
		renamed.FormerNames = config.FormerNames
		return nil
	})
	if err != nil {
		return Renamed{}, err
	}
	if state, _ := tailscaleStatus(ctx); state == "Running" {
		if out, err := exec.CommandContext(ctx, "tailscale", "set", "--hostname="+name).CombinedOutput(); err != nil {
			renamed.Tailscale = lastLine(string(out))
		} else {
			renamed.Tailnet = true
		}
	}
	return renamed, nil
}
