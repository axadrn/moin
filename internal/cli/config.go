package cli

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// settingsFile is the settings of this laptop, one per line, a name and
// its value, like git's config. You may edit it by hand:
//
//	picker off
func settingsFile() (string, error) {
	dir, err := configDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config"), nil
}

// readSetting is the value of one setting, "" when it is not set.
func readSetting(name string) (string, error) {
	file, err := settingsFile()
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	for line := range strings.Lines(string(body)) {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == name {
			return fields[1], err
		}
	}
	return "", err
}

// writeSetting sets one setting. The other lines stay as they are.
func writeSetting(name, value string) error {
	file, err := settingsFile()
	if err != nil {
		return err
	}
	body, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var lines []string
	for line := range strings.Lines(string(body)) {
		if fields := strings.Fields(line); len(fields) == 0 || fields[0] != name {
			lines = append(lines, strings.TrimSuffix(line, "\n"))
		}
	}
	lines = append(lines, name+" "+value)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// configCommand is `moin config set`: a setting of this laptop. The one
// there is: --picker off, so a missing --app or --server stops with the
// command to type instead of asking.
func configCommand(args []string, stdout io.Writer) error {
	flags := newFlags("config set", "config set --picker <on|off>")
	picker := flags.String("picker", "", flags.does("picker"))
	if len(args) == 0 || args[0] != "set" {
		return flags.wrong()
	}
	if err := flags.parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() > 0 || (*picker != "on" && *picker != "off") {
		return flags.wrong()
	}
	if err := writeSetting("picker", *picker); err != nil {
		return err
	}
	if *picker == "off" {
		done(stdout, "The picker is off. A missing --app or --server stops with the command to type")
		return nil
	}
	done(stdout, "The picker is on. On a terminal, a missing --app or --server is asked")
	return nil
}
