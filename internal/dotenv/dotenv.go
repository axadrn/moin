package dotenv

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

func Parse(text string) (map[string]string, error) {
	env := map[string]string{}
	for number, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		key = strings.TrimSpace(key)
		if !ok || !validKey(key) {
			return nil, fmt.Errorf("line %d is not KEY=value", number+1)
		}
		if _, twice := env[key]; twice {
			return nil, fmt.Errorf("line %d sets a key a second time", number+1)
		}
		value, err := unquote(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", number+1, err)
		}
		env[key] = value
	}
	return env, nil
}

func validKey(key string) bool {
	for index, char := range key {
		letter := char == '_' || (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z')
		digit := char >= '0' && char <= '9'
		if !letter && !(digit && index > 0) {
			return false
		}
	}
	return key != ""
}

func unquote(value string) (string, error) {
	switch {
	case strings.HasPrefix(value, "'"):
		end := strings.Index(value[1:], "'")
		if end < 0 {
			return "", fmt.Errorf("the ' is not closed")
		}
		return value[1 : end+1], nil
	case strings.HasPrefix(value, `"`):
		var out strings.Builder
		for index := 1; index < len(value); index++ {
			switch char := value[index]; {
			case char == '"':
				return out.String(), nil
			case char == '\\' && index+1 < len(value):
				index++
				switch next := value[index]; next {
				case 'n':
					out.WriteByte('\n')
				case 'r':
					out.WriteByte('\r')
				case 't':
					out.WriteByte('\t')
				default:
					out.WriteByte(next)
				}
			default:
				out.WriteByte(char)
			}
		}
		return "", fmt.Errorf(`the " is not closed`)
	}
	if index := strings.Index(value, " #"); index >= 0 {
		value = strings.TrimSpace(value[:index])
	}
	return value, nil
}

func Format(env map[string]string) string {
	var text strings.Builder
	for _, key := range slices.Sorted(maps.Keys(env)) {
		text.WriteString(key + `="` + quote(env[key]) + "\"\n")
	}
	return text.String()
}

var quote = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "\n", `\n`, "\r", `\r`).Replace

type Change struct {
	Added    []string `json:"added"`
	Replaced []string `json:"replaced"`
	Removed  []string `json:"removed"`
}

func Diff(old, next map[string]string) Change {
	change := Change{Added: []string{}, Replaced: []string{}, Removed: []string{}}
	for _, key := range slices.Sorted(maps.Keys(next)) {
		value, ok := old[key]
		switch {
		case !ok:
			change.Added = append(change.Added, key)
		case value != next[key]:
			change.Replaced = append(change.Replaced, key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(old)) {
		if _, ok := next[key]; !ok {
			change.Removed = append(change.Removed, key)
		}
	}
	return change
}

func (c Change) None() bool {
	return len(c.Added)+len(c.Replaced)+len(c.Removed) == 0
}

func (c Change) String() string {
	var parts []string
	for _, part := range []struct {
		verb string
		keys []string
	}{{"adds", c.Added}, {"replaces", c.Replaced}, {"removes", c.Removed}} {
		if len(part.keys) > 0 {
			parts = append(parts, part.verb+" "+strings.Join(part.keys, ", "))
		}
	}
	if len(parts) == 0 {
		return "changes nothing"
	}
	return strings.Join(parts, "; ")
}

func Load(path string) error {
	text, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	env, err := Parse(string(text))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for key, value := range env {
		if _, set := os.LookupEnv(key); !set {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return nil
}
