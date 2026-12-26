package dotenv

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

func Parse(text string) (map[string]string, error) {
	text, err := normalize(text)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for pos, line := 0, 1; pos < len(text); {
		end := lineEnd(text, pos)
		rawLine := strings.TrimLeft(text[pos:end], " \t")
		if rawLine == "" || strings.HasPrefix(rawLine, "#") {
			pos = nextLine(text, end)
			line++
			continue
		}
		key, valueStart, hadSpace, ok := splitAssignment(text, pos, end)
		if !ok {
			return nil, fmt.Errorf("line %d is not KEY=value", line)
		}
		if _, twice := env[key]; twice {
			return nil, fmt.Errorf("line %d sets a key a second time", line)
		}
		value, nextPos, nextLineNum, err := parseValue(text, valueStart, end, line, hadSpace)
		if err != nil {
			return nil, err
		}
		env[key] = value
		pos = nextPos
		line = nextLineNum
	}
	return env, nil
}

func normalize(text string) (string, error) {
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if nul := strings.IndexByte(text, 0); nul >= 0 {
		return "", fmt.Errorf("line %d contains a NUL byte", strings.Count(text[:nul], "\n")+1)
	}
	return text, nil
}

func lineEnd(text string, start int) int {
	if offset := strings.IndexByte(text[start:], '\n'); offset >= 0 {
		return start + offset
	}
	return len(text)
}

func nextLine(text string, end int) int {
	if end < len(text) {
		return end + 1
	}
	return end
}

func splitAssignment(text string, pos, end int) (string, int, bool, bool) {
	raw := text[pos:end]
	eq := strings.IndexByte(raw, '=')
	if eq < 0 {
		return "", 0, false, false
	}
	key := strings.TrimLeft(raw[:eq], " \t")
	if strings.HasPrefix(key, "export ") || strings.HasPrefix(key, "export\t") {
		key = strings.TrimLeft(key[len("export"):], " \t")
	}
	key = strings.TrimRight(key, " \t")
	if !ValidKey(key) {
		return "", 0, false, false
	}
	afterEq := pos + eq + 1
	valueStart := afterEq
	for valueStart < end && (text[valueStart] == ' ' || text[valueStart] == '\t') {
		valueStart++
	}
	return key, valueStart, valueStart > afterEq, true
}

func ValidKey(key string) bool {
	for index, char := range key {
		letter := char == '_' || (char >= 'A' && char <= 'Z') || (char >= 'a' && char <= 'z')
		digit := char >= '0' && char <= '9'
		if !letter && !(digit && index > 0) {
			return false
		}
	}
	return key != ""
}

func parseValue(text string, start, end, line int, hadSpace bool) (string, int, int, error) {
	if start >= end {
		return "", nextLine(text, end), line + 1, nil
	}
	switch text[start] {
	case '\'':
		return parseSingleQuoted(text, start, line)
	case '"':
		return parseDoubleQuoted(text, start, line)
	default:
		return parseUnquoted(text[start:end], hadSpace), nextLine(text, end), line + 1, nil
	}
}

func parseUnquoted(raw string, hadSpace bool) string {
	value := strings.Trim(raw, " \t")
	if strings.HasPrefix(value, "#") && (hadSpace || len(value) == 1 || value[1] == ' ' || value[1] == '\t') {
		return ""
	}
	for i := 1; i < len(value); i++ {
		if value[i] == '#' && (value[i-1] == ' ' || value[i-1] == '\t') {
			return strings.TrimRight(value[:i], " \t")
		}
	}
	return value
}

func parseSingleQuoted(text string, start, startLine int) (string, int, int, error) {
	relEnd := strings.IndexByte(text[start+1:], '\'')
	if relEnd < 0 {
		return "", 0, 0, fmt.Errorf("line %d: the ' is not closed", startLine)
	}
	value := text[start+1 : start+1+relEnd]
	closeLine := startLine + strings.Count(value, "\n")
	next, err := finishQuotedLine(text, start+1+relEnd+1, closeLine)
	return value, next, closeLine + 1, err
}

func parseDoubleQuoted(text string, start, startLine int) (string, int, int, error) {
	var out strings.Builder
	line := startLine
	for i := start + 1; i < len(text); i++ {
		char := text[i]
		if char == '"' {
			next, err := finishQuotedLine(text, i+1, line)
			return out.String(), next, line + 1, err
		}
		if escaped, ok := nextEscape(text, i); ok {
			out.WriteByte(escaped)
			i++
			continue
		}
		if char == '\n' {
			line++
		}
		out.WriteByte(char)
	}
	return "", 0, 0, fmt.Errorf(`line %d: the " is not closed`, startLine)
}

func nextEscape(text string, index int) (byte, bool) {
	if text[index] != '\\' || index+1 >= len(text) {
		return 0, false
	}
	switch text[index+1] {
	case 'n':
		return '\n', true
	case 'r':
		return '\r', true
	case 't':
		return '\t', true
	case '"', '\\', '$':
		return text[index+1], true
	default:
		return 0, false
	}
}

func finishQuotedLine(text string, start, line int) (int, error) {
	end := lineEnd(text, start)
	tail := strings.TrimLeft(text[start:end], " \t")
	if tail != "" && !strings.HasPrefix(tail, "#") {
		return 0, fmt.Errorf("line %d has extra text after the closing quote", line)
	}
	return nextLine(text, end), nil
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
