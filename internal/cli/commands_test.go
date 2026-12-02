package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// `moin help` reads like testdata/help.txt. Change both together.
func TestHelp(t *testing.T) {
	t.Setenv("CLICOLOR_FORCE", "")
	var stdout, stderr strings.Builder
	if code := Run([]string{"help"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	want, err := os.ReadFile("testdata/help.txt")
	if err != nil {
		t.Fatal(err)
	}
	if stdout.String() != string(want) {
		t.Errorf("moin help changed. Got:\n%s", stdout.String())
	}
}

// `moin help --json` is the table of commands.
func TestHelpJSON(t *testing.T) {
	var stdout, stderr strings.Builder
	if code := Run([]string{"help", "--json"}, strings.NewReader(""), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	var groups []commandGroup
	if err := json.Unmarshal([]byte(stdout.String()), &groups); err != nil {
		t.Fatal(err)
	}
	if len(groups) != len(commandTable) || groups[1].Commands[0].Words != "deploy" {
		t.Errorf("not the table of commands:\n%s", stdout.String())
	}
}

// The flags of each command in the table are the flags in the code, with
// the same text, and each takes a value when the table says so.
func TestCommandTableHasTheFlagsOfTheCode(t *testing.T) {
	for _, group := range commandTable {
		for _, row := range group.Commands {
			args := append(strings.Fields(row.Words), "--help")
			err := run(context.Background(), args, strings.NewReader(""), new(strings.Builder))
			if row.Words == "" {
				err = overview(context.Background(), "", []string{"--help"}, new(strings.Builder))
			}
			var help helpError
			if !errors.As(err, &help) {
				t.Errorf("moin %s --help: %v, want its help", row.Words, err)
				continue
			}
			var inCode []commandFlag
			help.flags.VisitAll(func(each *flag.Flag) {
				if isShortForm(help.flags, each) {
					return
				}
				value := "<value>"
				if isBool, ok := each.Value.(interface{ IsBoolFlag() bool }); ok && isBool.IsBoolFlag() {
					value = ""
				}
				inCode = append(inCode, commandFlag{each.Name, value, each.Usage})
			})
			var inTable []commandFlag
			for _, each := range row.Flags {
				if each.Value != "" {
					each.Value = "<value>"
				}
				inTable = append(inTable, each)
			}
			byName := func(a, b commandFlag) int { return strings.Compare(a.Name, b.Name) }
			slices.SortFunc(inCode, byName)
			slices.SortFunc(inTable, byName)
			if !slices.Equal(inCode, inTable) {
				t.Errorf("moin %s: the table has the flags\n%v\nthe code has\n%v", row.Words, inTable, inCode)
			}
		}
	}
}

// isShortForm reports whether a flag is the short form of a long one,
// like -s of --server: one letter, with the text of the long one.
func isShortForm(flags *flagSet, each *flag.Flag) bool {
	if len(each.Name) != 1 {
		return false
	}
	short := false
	flags.VisitAll(func(other *flag.Flag) {
		if len(other.Name) > 1 && other.Name[:1] == each.Name && other.Usage == each.Usage {
			short = true
		}
	})
	return short
}

// The docs of the CLI and the table of commands say the same: every
// command and flag of the table is in cli.md, and every command cli.md
// shows, with its flags, is in the table.
func TestCommandTableMatchesTheDocs(t *testing.T) {
	text, err := os.ReadFile("../../cloud/content/docs/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	docs := string(text)
	// What cli.md shows you type: `moin …` in the text, and lines of
	// its code blocks that start with moin.
	shown := regexp.MustCompile("`(moin(?: [^`]*)?)`").FindAllStringSubmatch(docs, -1)
	for _, line := range regexp.MustCompile(`(?m)^[ \t]*(moin(?: .*)?)$`).FindAllStringSubmatch(docs, -1) {
		shown = append(shown, line)
	}
	for _, group := range commandTable {
		for _, row := range group.Commands {
			if !slices.ContainsFunc(shown, func(match []string) bool { return startsWith(strings.Fields(match[1])[1:], row.Words) }) {
				t.Errorf("cli.md shows no `moin %s`", row.Words)
			}
			for _, each := range row.Flags {
				// The flag as a whole word: --app is not --apps.
				named := regexp.MustCompile(`(^|[^a-z0-9-])` + flagName(each.Name) + `($|[^a-z0-9-])`)
				if !named.MatchString(docs) {
					t.Errorf("cli.md does not name %s of moin %s", flagName(each.Name), row.Words)
				}
			}
		}
	}
	isWord := regexp.MustCompile(`^[a-z]+$`)
	for _, match := range shown {
		typed := strings.Fields(match[1])[1:]
		if len(typed) > 0 && !isWord.MatchString(typed[0]) && !strings.HasPrefix(typed[0], "-") {
			// Not a command, like `moin v1.2.4 is out`.
			continue
		}
		// The flags of the longest command typed: `moin env set` has the
		// flags of env set, not those of env or of `moin` alone.
		longest, flags := -1, []string{}
		for _, group := range commandTable {
			for _, row := range group.Commands {
				words := len(strings.Fields(row.Words))
				if !startsWith(typed, row.Words) || words < longest {
					continue
				}
				if words > longest {
					longest, flags = words, nil
				}
				for _, each := range row.Flags {
					flags = append(flags, flagName(each.Name))
				}
			}
		}
		// A word must be a command. `moin` alone and `moin --json` are known.
		known := longest > 0 || len(typed) == 0 || strings.HasPrefix(typed[0], "-")
		if !known {
			t.Errorf("cli.md shows `%s`, which is not in the table of commands", match[1])
			continue
		}
		for _, word := range typed {
			if word == "--" {
				// What follows is the command in the container.
				break
			}
			if strings.HasPrefix(word, "--") && !slices.Contains(flags, word) {
				t.Errorf("cli.md shows `%s`, but %s is not a flag of it in the table", match[1], word)
			}
		}
	}
}

// startsWith reports whether typed starts with the words of a command.
func startsWith(typed []string, words string) bool {
	command := strings.Fields(words)
	return len(typed) >= len(command) && slices.Equal(typed[:len(command)], command)
}

// flagName is a flag as you type it: --server, or -o for a one-letter one.
func flagName(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}
