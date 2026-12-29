package cli

import (
	"os"
	"path/filepath"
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
			checkActionHelp(t, thing, action)
		}
	}
}

func checkActionHelp(t *testing.T, thing Thing, action Action) {
	t.Helper()
	words := strings.Fields(thing.Name + " " + action.Name)
	if action.Does == "" {
		t.Errorf("moin %s: the action says nothing in Does", strings.Join(words, " "))
	}
	asked := 0
	for _, each := range strings.Fields(action.Args) {
		if each != "--" {
			asked++
		}
	}
	if len(action.Asks) != asked {
		t.Errorf("moin %s: %d values to ask, %d questions in Asks", strings.Join(words, " "), asked, len(action.Asks))
	}
	for _, flag := range []string{"--help", "-h"} {
		var stdout, stderr strings.Builder
		code := Run(append(slices.Clone(words), flag), strings.NewReader(""), &stdout, &stderr)
		if code != 0 || !strings.Contains(stdout.String(), action.Does) {
			t.Errorf("moin %s %s: exit %d, said %q %q", strings.Join(words, " "), flag, code, stdout.String(), stderr.String())
		}
	}
}

func TestCommandTableMatchesTheDocs(t *testing.T) {
	text, err := os.ReadFile("../../site/content/docs/cli.md")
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
			checkActionDocumented(t, docs, shown, thing, action)
		}
	}
	isWord := regexp.MustCompile(`^[a-z]+$`)
	for _, match := range shown {
		typed := strings.Fields(match[1])[1:]
		if len(typed) > 0 && !isWord.MatchString(typed[0]) && !strings.HasPrefix(typed[0], "-") {
			continue
		}
		checkDocCommandValid(t, match[1], typed)
	}
}

func checkActionDocumented(t *testing.T, docs string, shown [][]string, thing Thing, action Action) {
	t.Helper()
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

func checkDocCommandValid(t *testing.T, raw string, typed []string) {
	t.Helper()
	longest, flags := matchDocCommandFlags(typed)
	known := longest > 0 || len(typed) == 0 || strings.HasPrefix(typed[0], "-")
	if !known {
		t.Errorf("cli.md shows `%s`, which is not in the table of commands", raw)
		return
	}
	for _, word := range typed {
		if word == "--" {
			break
		}
		if strings.HasPrefix(word, "--") && !slices.Contains(flags, word) {
			t.Errorf("cli.md shows `%s`, but %s is not a flag of it in the table", raw, word)
		}
	}
}

func matchDocCommandFlags(typed []string) (int, []string) {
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
	return longest, flags
}

func startsWith(typed []string, words string) bool {
	command := strings.Fields(words)
	return len(typed) >= len(command) && slices.Equal(typed[:len(command)], command)
}

func TestDaemonHintsNameRealCommands(t *testing.T) {
	files, err := filepath.Glob("../daemon/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no daemon files: %v", err)
	}
	hint := regexp.MustCompile(`(?:appCommand|serverCommand)\(\w+(?:\.\w+)*, "([a-z]+)"(?:, "([a-z]+)")?`)
	found := 0
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range hint.FindAllStringSubmatch(string(body), -1) {
			found++
			if !hasCommand(match[1], match[2]) {
				t.Errorf("%s tells people to run `moin %s %s`, which does not exist", file, match[1], match[2])
			}
		}
	}
	if found == 0 {
		t.Fatal("found no hints: the pattern no longer matches the code")
	}
}

func TestCatalogTextsNameRealCommands(t *testing.T) {
	files, err := filepath.Glob("../../catalog/*/app.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no catalog texts: %v", err)
	}
	command := regexp.MustCompile("`moin ([a-z]+)(?: ([a-z]+))?")
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range command.FindAllStringSubmatch(string(body), -1) {
			if !hasCommand(match[1], match[2]) {
				t.Errorf("%s tells people to run `moin %s %s`, which does not exist", file, match[1], match[2])
			}
		}
	}
}

func hasCommand(thing, action string) bool {
	return slices.ContainsFunc(things, func(each Thing) bool {
		return each.Name == thing && slices.ContainsFunc(each.Actions, func(a Action) bool { return a.Name == action })
	})
}
