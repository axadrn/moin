package terminal

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestInput(t *testing.T) {
	for _, test := range []struct {
		keys   []string
		paste  string
		value  string
		secret string
	}{
		{[]string{"enter"}, "s3cret\n", "s3cret", "s3cret"},
		{[]string{"s", "3", "c", "r", "e", "t", "esc"}, "", "s3cret", "s3cret"},
	} {
		i := Input{Question: "Token:", Hidden: true}
		if test.paste != "" {
			i.Update(tea.PasteMsg{Content: test.paste})
		}
		if strings.Contains(i.View().Content, test.secret) {
			t.Errorf("a hidden value shows: %q", i.View().Content)
		}
		press(&i, test.keys...)
		if i.Value != test.value || strings.Contains(i.View().Content, test.secret) || strings.Contains(i.Line(), test.secret) {
			t.Errorf("%v: value %q, view %q, line %q", test.keys, i.Value, i.View().Content, i.Line())
		}
	}
}

func TestInputMultilinePaste(t *testing.T) {
	i := Input{Question: "Paste .env lines:", Hidden: true, Multiline: true}
	i.Update(tea.PasteMsg{Content: "PORT=3000\r\nAPI_KEY=hunter22\rSECRET=top\r\n"})
	if i.Value != "PORT=3000\nAPI_KEY=hunter22\nSECRET=top\n" {
		t.Fatalf("Value = %q, want normalized newlines", i.Value)
	}
	view := i.View().Content
	if !strings.Contains(view, "3 lines pasted") {
		t.Errorf("view = %q, want 3 lines pasted", view)
	}
	for _, secret := range []string{"3000", "hunter22", "top"} {
		if strings.Contains(view, secret) {
			t.Errorf("multiline hidden view leaked %q: %q", secret, view)
		}
	}
	press(&i, "enter")
	if !i.Done() || i.Stopped() {
		t.Fatalf("enter did not finish multiline input: done=%v stopped=%v", i.Done(), i.Stopped())
	}
	line := i.Line()
	if !strings.Contains(line, "hidden") || strings.Contains(line, "hunter22") {
		t.Errorf("Line() = %q, want hidden without secret", line)
	}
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
