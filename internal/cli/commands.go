package cli

import (
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/runner"
)

func cliCommands() []runner.Command {
	var commands []runner.Command
	for _, thing := range things {
		for _, action := range thing.Actions {
			commands = append(commands, runnerCommand(thing, action))
		}
	}
	return commands
}

func runnerCommand(thing Thing, action Action) runner.Command {
	hasYes := slices.Contains(action.Flags, flagYes)
	return runner.Command{
		Words:   strings.Fields(thing.Name + " " + action.Name),
		Does:    action.Does,
		Reads:   action.Reads,
		Review:  !action.Reads && !hasYes,
		HasYes:  hasYes,
		Confirm: action.Confirm,
		Flags:   runnerFlags(action.Flags),
		Asks:    runnerAsks(action),
	}
}

func runnerFlags(flags []Flag) []runner.Flag {
	var out []runner.Flag
	for _, f := range flags {
		if f == flagJSON || f == flagYes {
			continue
		}
		out = append(out, runner.Flag{Name: f.Name, Value: f.Value, Does: f.Does})
	}
	return out
}

func runnerAsks(action Action) []runner.Ask {
	var out []runner.Ask
	split, asked := false, 0
	for _, word := range strings.Fields(action.Args) {
		if word == "--" {
			split = true
			continue
		}
		ask := action.Asks[asked]
		asked++
		if split || strings.HasPrefix(word, "[") {
			out = append(out, runner.Ask{Question: ask.Question, Value: ask.Value, Split: split})
		}
	}
	return out
}
