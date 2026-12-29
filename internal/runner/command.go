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
	HasYes  bool     `json:"has_yes,omitempty"`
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

func AllowsDashFlag(words []string, flag string) bool {
	return slices.Equal(words, []string{"env", "set"}) && flag == "file"
}

func ReadsFolder(words []string) bool {
	return slices.Equal(words, []string{"init"}) || slices.Equal(words, []string{"app", "deploy"})
}

func Match(commands []Command, words []string) (Command, bool) {
	found := -1
	for i, command := range commands {
		matched := len(command.Words) <= len(words) && slices.Equal(words[:len(command.Words)], command.Words)
		if len(command.Words) == 0 {
			matched = len(words) == 0 || strings.HasPrefix(words[0], "-")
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
		case "on-server":
			return Command{}, errors.New("on-server is only for a server over SSH")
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
			continue
		}
		if !hasEq {
			i++
			if i >= len(rest) {
				return Command{}, fmt.Errorf("flag --%s needs a value", name)
			}
			value = rest[i]
		}
		if value == "-" && !AllowsDashFlag(command.Words, name) {
			return Command{}, fmt.Errorf("flag --%s cannot use - here; name a file instead", name)
		}
	}
	return command, nil
}

func isDoubleQuoteEscaped(r rune) bool {
	return r == '"' || r == '\\' || r == '$' || r == '`'
}

func ShellWords(text string) ([]string, error) {
	var words []string
	var word strings.Builder
	quote, started, escaped := rune(0), false, false
	for _, each := range text {
		switch {
		case escaped:
			if quote == '"' && !isDoubleQuoteEscaped(each) {
				word.WriteByte('\\')
			}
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

func isSafeShellArg(arg string) bool {
	if arg == "" {
		return false
	}
	for i := 0; i < len(arg); i++ {
		if !isSafeShellByte(arg[i]) {
			return false
		}
	}
	return true
}

func isSafeShellByte(b byte) bool {
	if (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') {
		return true
	}
	return strings.IndexByte("_@%+=:,./-", b) >= 0
}

func ShellLine(args []string) string {
	words := []string{build.Name}
	for _, arg := range args {
		words = append(words, ShellWord(arg))
	}
	return strings.Join(words, " ")
}

func ShellWord(word string) string {
	if isSafeShellArg(word) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
