package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/tui"
)

func TestTheTUIRunsEveryCommand(t *testing.T) {
	commands := cliCommands()
	index := 0
	for _, thing := range things {
		for _, action := range thing.Actions {
			name := strings.TrimSpace(thing.Name + " " + action.Name)
			if index >= len(commands) || strings.Join(commands[index].Words, " ") != name {
				t.Fatalf("the TUI's commands do not follow the table at moin %s", name)
			}
			checkTUICommand(t, name, action, commands[index])
			index++
		}
	}
	if index != len(commands) {
		t.Errorf("the TUI has %d commands, the table %d", len(commands), index)
	}
	for _, line := range tui.Shortcuts() {
		checkTUIShortcut(t, commands, line)
	}
}

func checkTUICommand(t *testing.T, name string, action Action, command runner.Command) {
	t.Helper()
	if command.HasYes != slices.Contains(action.Flags, flagYes) {
		t.Errorf("moin %s: HasYes = %v, want %v", name, command.HasYes, slices.Contains(action.Flags, flagYes))
	}
	for _, need := range action.Needs {
		if need != "app" && need != "server" || !slices.ContainsFunc(command.Flags, func(flag runner.Flag) bool { return flag.Name == need }) {
			t.Errorf("moin %s needs %s, which the TUI cannot fill in", name, need)
		}
	}
	cliAsks := 0
	for _, word := range strings.Fields(action.Args) {
		if strings.HasPrefix(word, "<") && !strings.HasPrefix(action.Args, "-") {
			cliAsks++
		}
	}
	if cliAsks+len(command.Asks) != len(action.Asks) {
		t.Errorf("moin %s: %d words asked by the CLI and %d by the TUI, of %d", name, cliAsks, len(command.Asks), len(action.Asks))
	}
}

func checkTUIShortcut(t *testing.T, commands []runner.Command, line string) {
	t.Helper()
	words := strings.Fields(line)
	found := slices.IndexFunc(commands, func(command runner.Command) bool {
		return len(command.Words) > 0 && slices.Equal(command.Words, words[:min(len(command.Words), len(words))]) && (len(words) == len(command.Words) || strings.HasPrefix(words[len(command.Words)], "--"))
	})
	if found < 0 {
		t.Errorf("a TUI key runs %q, which is not in the table", line)
		return
	}
	for _, flag := range words[len(commands[found].Words):] {
		if !slices.ContainsFunc(commands[found].Flags, func(each runner.Flag) bool { return "--"+each.Name == flag }) {
			t.Errorf("a TUI key runs %q, but %s is not a flag of it", line, flag)
		}
	}
}

func TestOnlyReadingCommandsRunWithoutAReview(t *testing.T) {
	reading := []string{"", "server", "app", "app history", "app logs", "app sql", "app compose", "env", "domain", "network", "password", "follow", "preview", "catalog", "backup", "backup download", "key", "registry", "alert", "cloud", "cloud status", "cloud heartbeat", "top", "history", "version", "help"}
	for _, thing := range things {
		for _, action := range thing.Actions {
			name := strings.TrimSpace(thing.Name + " " + action.Name)
			if action.Reads != slices.Contains(reading, name) {
				t.Errorf("moin %s: Reads is %v. A command that changes nothing reads, every other one does not", name, action.Reads)
			}
		}
	}
}

func TestConfirmTiersPropagateToRunnerCommands(t *testing.T) {
	want := map[string]string{
		"app rm":             "type",
		"app rollback":       "type",
		"server rm":          "type",
		"backup restore":     "type",
		"cloud disconnect":   "type",
		"daemon uninstall":   "type",
		"app restart":        "simple",
		"app stop":           "simple",
		"env rm":             "simple",
		"domain rm":          "simple",
		"password rm":        "simple",
		"follow rm":          "simple",
		"preview rm":         "simple",
		"network rm":         "simple",
		"key rm":             "simple",
		"alert rm":           "simple",
		"registry rm":        "simple",
		"cloud status rm":    "simple",
		"cloud heartbeat rm": "simple",
	}
	commands := cliCommands()
	seen := map[string]string{}
	for _, cmd := range commands {
		name := strings.Join(cmd.Words, " ")
		if cmd.Confirm != "" {
			seen[name] = cmd.Confirm
		}
	}
	for name, tier := range want {
		if seen[name] != tier {
			t.Errorf("command %q confirm tier = %q, want %q", name, seen[name], tier)
		}
	}
	for name, tier := range seen {
		if want[name] != tier {
			t.Errorf("unexpected confirm tier on %q: %q", name, tier)
		}
	}
}
