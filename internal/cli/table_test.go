package cli

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestEveryCommandAnswersHelp(t *testing.T) {
	for _, thing := range things {
		if thing.Does == "" {
			t.Errorf("moin %s: the thing says nothing in Does", thing.Name)
		}
		for _, action := range thing.Actions {
			words := strings.Fields(thing.Name + " " + action.Name)
			if action.Does == "" {
				t.Errorf("moin %s: the action says nothing in Does", strings.Join(words, " "))
			}
			asked := 0
			for _, each := range strings.Fields(action.Args) {
				if strings.HasPrefix(each, "<") && !strings.HasPrefix(action.Args, "-") {
					asked++
				}
			}
			if len(action.Asks) != asked {
				t.Errorf("moin %s: %d values to ask, %d questions in Asks", strings.Join(words, " "), asked, len(action.Asks))
			}
			for _, asks := range []string{"--help", "-h"} {
				var stdout, stderr strings.Builder
				code := Run(append(words, asks), strings.NewReader(""), &stdout, &stderr)
				if code != 0 || !strings.Contains(stdout.String(), action.Does) {
					t.Errorf("moin %s %s: exit %d, said %q %q", strings.Join(words, " "), asks, code, stdout.String(), stderr.String())
				}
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
	for _, thing := range things {
		for _, action := range thing.Actions {
			words := strings.TrimSpace(thing.Name + " " + action.Name)
			if !slices.ContainsFunc(shown, func(match []string) bool { return startsWith(strings.Fields(match[1])[1:], words) }) {
				t.Errorf("cli.md shows no `moin %s`", words)
			}
			for _, each := range action.Flags {
				named := regexp.MustCompile(`(^|[^a-z0-9-])--` + each.Name + `($|[^a-z0-9-])`)
				if !named.MatchString(docs) {
					t.Errorf("cli.md does not name --%s of moin %s", each.Name, words)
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
		for _, thing := range things {
			for _, action := range thing.Actions {
				words := strings.TrimSpace(thing.Name + " " + action.Name)
				count := len(strings.Fields(words))
				if !startsWith(typed, words) || count < longest {
					continue
				}
				if count > longest {
					longest, flags = count, nil
				}
				for _, each := range action.Flags {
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
