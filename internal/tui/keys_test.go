package tui

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/charmbracelet/x/ansi"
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

func TestEnterFocusesDetailInsteadOfLaunchingLogs(t *testing.T) {
	m := testModel()
	m.pressed("enter")
	if !m.focusDetail {
		t.Fatal("enter on Apps did not focus the detail pane")
	}
	if m.run != nil {
		t.Fatal("enter on Apps blindly launched a command")
	}
	m.pressed("esc")
	if m.focusDetail {
		t.Fatal("esc on detail pane did not return focus to master list")
	}
	m.pressed("right")
	if !m.focusDetail {
		t.Fatal("right arrow did not focus the detail pane")
	}
	m.pressed("left")
	if m.focusDetail {
		t.Fatal("left arrow did not return focus to master list")
	}
}

func TestConfirmIsCopyOnlyNeverInserts(t *testing.T) {
	prev := copyText
	defer func() { copyText = prev }()

	var copied string
	copyText = func(text string) error {
		copied = text
		return nil
	}

	m := testModel()
	j := &job{
		command: runner.Command{Words: []string{"app", "rm"}, Flags: []runner.Flag{{Name: "app", Value: "<app>"}, {Name: "server", Value: "<server>"}}},
		flags:   map[string]string{"app": "umami", "server": "prod-01"},
	}
	target := confirmTarget(j)
	if target != "umami" {
		t.Fatalf("confirmTarget returned %q, want %q", target, "umami")
	}
	m.confirmRun(j, target)
	if m.asking == nil {
		t.Fatal("confirmRun did not open confirm overlay")
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	input, ok := m.asking.part.(*terminal.Input)
	if !ok {
		t.Fatalf("confirm part is %T, want *terminal.Input", m.asking.part)
	}
	if input.Value != "" {
		t.Fatalf("tab auto-inserted %q into confirm input", input.Value)
	}

	m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if copied != "umami" {
		t.Fatalf("ctrl+y copied %q, want %q", copied, "umami")
	}
	if input.Value != "" {
		t.Fatalf("ctrl+y inserted %q into confirm input instead of copy only", input.Value)
	}
	if !m.asking.copied {
		t.Fatal("ctrl+y did not mark confirm overlay as copied")
	}

	overlay := ansi.Strip(m.View().Content)
	if !strings.Contains(overlay, "$ "+build.Name+" app rm") {
		t.Errorf("confirm overlay missing live CLI preview")
	}
	if strings.Contains(strings.ToLower(overlay), "insert") {
		t.Errorf("confirm overlay still mentions insert")
	}
	if !strings.Contains(overlay, "copied") {
		t.Errorf("confirm overlay missing copied status")
	}
}
