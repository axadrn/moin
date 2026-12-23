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
			command := runner.Command{
				Words:   strings.Fields(thing.Name + " " + action.Name),
				Does:    action.Does,
				Reads:   action.Reads,
				Confirm: action.Confirm,
			}
			command.Review = !action.Reads && !slices.Contains(action.Flags, flagYes)
			for _, flag := range action.Flags {
				if flag != flagJSON && flag != flagYes {
					command.Flags = append(command.Flags, runner.Flag{Name: flag.Name, Value: flag.Value, Does: flag.Does})
				}
			}
			split, asked := false, 0
			for _, word := range strings.Fields(action.Args) {
				if word == "--" {
					split = true
					continue
				}
				ask := action.Asks[asked]
				asked++
				if split || strings.HasPrefix(word, "[") {
					command.Asks = append(command.Asks, runner.Ask{Question: ask.Question, Value: ask.Value, Split: split})
				}
			}
			commands = append(commands, command)
		}
	}
	return commands
}
