package tui

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
)

var arrows = map[string]string{"up": "↑", "down": "↓", "left": "←", "right": "→"}

func TestEveryModeShowsItsOwnKeys(t *testing.T) {
	var global []string
	for _, k := range append(globalKeys.keys, backgroundKeys.keys...) {
		global = append(global, k.keys...)
	}
	for _, each := range append(modes, globalKeys, backgroundKeys) {
		shown := strings.Join(footer(0, each), " ")
		var used []string
		for _, k := range each.keys {
			if !strings.Contains(shown, k.label) || !strings.Contains(shown, k.does) {
				t.Errorf("%s: the footer does not show %s %s", each.name, k.label, k.does)
			}
			for _, pressed := range k.keys {
				if slices.Contains(used, pressed) {
					t.Errorf("%s: %s is used twice", each.name, pressed)
				}
				if each.name != globalKeys.name && each.name != backgroundKeys.name && slices.Contains(global, pressed) {
					t.Errorf("%s: %s is a global key too", each.name, pressed)
				}
				if !strings.Contains(k.label, cmp.Or(arrows[pressed], pressed)) {
					t.Errorf("%s: the label %q does not show %s", each.name, k.label, pressed)
				}
				used = append(used, pressed)
			}
		}
	}
	for _, part := range []terminal.Part{&terminal.Picker{}, &terminal.Input{}} {
		keys := part.Keys()
		for index := 0; index < len(keys); index += 2 {
			if runes := []rune(keys[index]); len(runes) == 1 && unicode.IsLetter(runes[0]) {
				t.Errorf("%T types text, but binds the letter %s", part, keys[index])
			}
		}
	}
}

func TestThePaletteListsEveryCommand(t *testing.T) {
	commands := []runner.Command{{Does: "every server"}, {Words: []string{"app", "restart"}, Does: "start it again"}}
	m := newModel(context.Background(), CLI{Commands: commands})
	m.openPalette()
	p, ok := m.asking.part.(*terminal.Picker)
	if !ok || len(p.Choices) != len(commands) {
		t.Fatalf("the palette shows %v", m.asking)
	}
	for index, command := range commands {
		if p.Choices[index].Name != command.Name() {
			t.Errorf("row %d is %q, want %q", index, p.Choices[index].Name, command.Name())
		}
	}
}
