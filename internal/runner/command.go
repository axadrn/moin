package runner

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
)

type Command struct {
	Words   []string `json:"words"`
	Does    string   `json:"does"`
	Asks    []Ask    `json:"asks,omitempty"`
	Flags   []Flag   `json:"flags,omitempty"`
	Reads   bool     `json:"reads,omitempty"`
	Review  bool     `json:"review,omitempty"`
	Confirm string   `json:"confirm,omitempty"`
}

type Ask struct {
	Question string `json:"question"`
	Value    string `json:"value,omitempty"`
	Split    bool   `json:"split,omitempty"`
}

type Flag struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	Does  string `json:"does"`
}

func (c Command) Name() string {
	return strings.Join(append([]string{build.Name}, c.Words...), " ")
}

func Match(commands []Command, words []string) (Command, bool) {
	found := -1
	for i, command := range commands {
		var matched bool
		if len(command.Words) == 0 {
			matched = len(words) == 0 || strings.HasPrefix(words[0], "-")
		} else {
			matched = len(command.Words) <= len(words) && slices.Equal(words[:len(command.Words)], command.Words)
		}
		if matched && (found < 0 || len(command.Words) > len(commands[found].Words)) {
			found = i
		}
	}
	if found < 0 {
		return Command{}, false
	}
	return commands[found], true
}

func ValidateArgs(commands []Command, args []string) (Command, error) {
	if len(args) > 0 {
		switch args[0] {
		case "web":
			return Command{}, fmt.Errorf("%s web cannot run inside itself", build.Name)
		case "here":
			return Command{}, errors.New("here is only for a server over SSH")
		case "daemon":
			return Command{}, errors.New("daemon is only for a server")
		}
	}
	command, ok := Match(commands, args)
	if !ok {
		return Command{}, fmt.Errorf("unknown command: %s", ShellLine(args))
	}
	flags := make(map[string]Flag, len(command.Flags))
	for _, flag := range command.Flags {
		flags[flag.Name] = flag
	}
	rest := args[len(command.Words):]
	writeFlag := false
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" && !strings.HasPrefix(arg, "--") {
			return Command{}, fmt.Errorf("use --flag instead of %s", arg)
		}
		if !strings.HasPrefix(arg, "--") {
			continue
		}
		raw := strings.TrimPrefix(arg, "--")
		name, value, hasEq := strings.Cut(raw, "=")
		flag, known := flags[name]
		if !known {
			return Command{}, fmt.Errorf("unknown flag --%s for %s", name, command.Name())
		}
		if flag.Value == "" {
			if hasEq {
				return Command{}, fmt.Errorf("flag --%s takes no value", name)
			}
			if name == "write" {
				writeFlag = true
			}
			continue
		}
		if !hasEq {
			i++
			if i >= len(rest) {
				return Command{}, fmt.Errorf("flag --%s needs a value", name)
			}
			value = rest[i]
		}
		if value == "-" {
			return Command{}, fmt.Errorf("flag --%s cannot use - here; name a file instead", name)
		}
	}
	if slices.Equal(command.Words, []string{"app", "sql"}) && writeFlag {
		command.Reads = false
		command.Confirm = "type"
	}
	return command, nil
}

func ShellWords(text string) ([]string, error) {
	var words []string
	var word strings.Builder
	quote, started, escaped := rune(0), false, false
	for _, each := range text {
		switch {
		case escaped:
			word.WriteRune(each)
			escaped = false
		case each == '\\' && quote != '\'':
			escaped, started = true, true
		case quote != 0 && each == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(each)
		case each == '\'' || each == '"':
			quote, started = each, true
		case each == ' ' || each == '\t':
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(each)
			started = true
		}
	}
	if quote != 0 || escaped {
		return nil, errors.New("a quote is not closed: " + text)
	}
	if started {
		words = append(words, word.String())
	}
	return words, nil
}

func ShellLine(args []string) string {
	words := []string{build.Name}
	for _, arg := range args {
		if arg == "" || strings.ContainsAny(arg, " \t\"'$`\\*?;&|<>()") {
			arg = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		}
		words = append(words, arg)
	}
	return strings.Join(words, " ")
}
