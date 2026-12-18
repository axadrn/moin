package cli

import (
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/tui"
	"github.com/axadrn/moin/internal/ui/terminal"
)

func TestTheTUIRunsEveryCommand(t *testing.T) {
	commands := tuiCommands()
	index := 0
	for _, thing := range things {
		for _, action := range thing.Actions {
			name := strings.TrimSpace(thing.Name + " " + action.Name)
			if index >= len(commands) || strings.Join(commands[index].Words, " ") != name {
				t.Fatalf("the TUI's commands do not follow the table at moin %s", name)
			}
			command := commands[index]
			index++
			for _, need := range action.Needs {
				if need != "app" && need != "server" || !slices.ContainsFunc(command.Flags, func(flag tui.Flag) bool { return flag.Name == need }) {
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
	}
	if index != len(commands) {
		t.Errorf("the TUI has %d commands, the table %d", len(commands), index)
	}
	for _, line := range tui.Shortcuts() {
		words := strings.Fields(line)
		found := slices.IndexFunc(commands, func(command tui.Command) bool {
			return len(command.Words) > 0 && slices.Equal(command.Words, words[:min(len(command.Words), len(words))]) && (len(words) == len(command.Words) || strings.HasPrefix(words[len(command.Words)], "--"))
		})
		if found < 0 {
			t.Errorf("a TUI key runs %q, which is not in the table", line)
			continue
		}
		for _, flag := range words[len(commands[found].Words):] {
			if !slices.ContainsFunc(commands[found].Flags, func(each tui.Flag) bool { return "--"+each.Name == flag }) {
				t.Errorf("a TUI key runs %q, but %s is not a flag of it", line, flag)
			}
		}
	}
}

func TestOnlyReadingCommandsRunWithoutAReview(t *testing.T) {
	reading := []string{"", "server", "app", "app history", "app logs", "app sql", "app compose", "env", "domain", "network", "password", "follow", "catalog", "backup", "backup download", "key", "registry", "alert", "cloud", "version", "help"}
	for _, thing := range things {
		for _, action := range thing.Actions {
			name := strings.TrimSpace(thing.Name + " " + action.Name)
			if action.Reads != slices.Contains(reading, name) {
				t.Errorf("moin %s: Reads is %v. A command that changes nothing reads, every other one does not", name, action.Reads)
			}
		}
	}
}

func TestTheTUIAnswersOnTheWire(t *testing.T) {
	runs, _ := fakeServer(t, "")
	questions, asked := io.Pipe()
	answered, answers := io.Pipe()
	go func() {
		var question terminal.Question
		if json.NewDecoder(questions).Decode(&question) == nil && question.Confirm != nil {
			json.NewEncoder(answers).Encode(terminal.Answer{Yes: true})
		}
	}()
	ctx := context.WithValue(soon(t), terminalKey{}, tty{out: io.Discard, wire: &wire{questions: json.NewEncoder(asked), answers: json.NewDecoder(answered)}})
	err := run(ctx, []string{"app", "rm", "--app", "shop", "--server", "prod"}, strings.NewReader(""), io.Discard)
	if err != nil || !strings.Contains(readFile(t, runs), "here rm shop") {
		t.Errorf("err = %v, ran %q: a yes on the wire removes it", err, readFile(t, runs))
	}
}
