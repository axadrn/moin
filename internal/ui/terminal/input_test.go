package terminal

import (
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestInput(t *testing.T) {
	for _, test := range []struct {
		input Input
		keys  []string
		paste string
		value string
		line  string
	}{
		{Input{Question: "Registry:", Value: "ghcr.io"}, []string{"enter"}, "", "ghcr.io", "✓ Registry: ghcr.io"},
		{Input{Question: "User:"}, []string{"a", "d", "x", "backspace", "a", "enter"}, "", "ada", "✓ User: ada"},
		{Input{Question: "Token:", Hidden: true}, []string{"enter"}, "s3cret\n", "s3cret", "✓ Token: hidden"},
		{Input{Question: "Token:", Hidden: true}, []string{"s", "esc"}, "", "s", "Nothing changed."},
	} {
		i := test.input
		if test.paste != "" {
			i.Update(tea.PasteMsg{Content: test.paste})
		}
		if i.Hidden && strings.Contains(i.View().Content, i.Value) && i.Value != "" {
			t.Errorf("%s: a hidden value shows: %q", i.Question, i.View().Content)
		}
		press(&i, test.keys...)
		if i.Value != test.value || plain(i.Line()) != test.line {
			t.Errorf("%s %v: value %q, line %q; want %q, %q", i.Question, test.keys, i.Value, plain(i.Line()), test.value, test.line)
		}
	}
}

func plain(text string) string {
	return regexp.MustCompile("\x1b\\[[0-9;:]*m").ReplaceAllString(text, "")
}

func press(part Part, keys ...string) {
	special := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "up": tea.KeyUp, "down": tea.KeyDown, "backspace": tea.KeyBackspace}
	for _, key := range keys {
		msg := tea.KeyPressMsg{Text: key, Code: []rune(key)[0]}
		if code, ok := special[key]; ok {
			msg = tea.KeyPressMsg{Code: code}
		}
		part.Update(msg)
	}
}
