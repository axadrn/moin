package cli

import (
	"context"
	"errors"
	"flag"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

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

func TestCommandTableMatchesTheDocs(t *testing.T) {
	text, err := os.ReadFile("../../cloud/content/docs/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	docs := string(text)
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
				named := regexp.MustCompile(`(^|[^a-z0-9-])--` + each.Name + `($|[^a-z0-9-])`)
				if !named.MatchString(docs) {
					t.Errorf("cli.md does not name --%s of moin %s", each.Name, row.Words)
				}
			}
		}
	}
	isWord := regexp.MustCompile(`^[a-z]+$`)
	for _, match := range shown {
		typed := strings.Fields(match[1])[1:]
		if len(typed) > 0 && !isWord.MatchString(typed[0]) && !strings.HasPrefix(typed[0], "-") {
			continue
		}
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
					flags = append(flags, "--"+each.Name)
				}
			}
		}
		known := longest > 0 || len(typed) == 0 || strings.HasPrefix(typed[0], "-")
		if !known {
			t.Errorf("cli.md shows `%s`, which is not in the table of commands", match[1])
			continue
		}
		for _, word := range typed {
			if word == "--" {
				break
			}
			if strings.HasPrefix(word, "--") && !slices.Contains(flags, word) {
				t.Errorf("cli.md shows `%s`, but %s is not a flag of it in the table", match[1], word)
			}
		}
	}
}

func startsWith(typed []string, words string) bool {
	command := strings.Fields(words)
	return len(typed) >= len(command) && slices.Equal(typed[:len(command)], command)
}
