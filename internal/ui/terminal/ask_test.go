package terminal

import (
	"io"
	"regexp"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// plain is text without its colors.
func plain(text string) string {
	return regexp.MustCompile("\x1b\\[[0-9;:]*m").ReplaceAllString(text, "")
}

// turns hands out one answer per question: each read gives the next
// one, then the end, which ends the question's input.
type turns struct {
	answers []string
	ended   bool
}

func (t *turns) Read(b []byte) (int, error) {
	if t.ended || len(t.answers) == 0 {
		t.ended = false
		return 0, io.EOF
	}
	n := copy(b, t.answers[0])
	t.answers, t.ended = t.answers[1:], true
	return n, nil
}

// press sends keys to a part: a name like "down", "enter" or "esc", or
// text.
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

// Ask runs one question after the other on the same input, each until it
// is done, and says when one was stopped.
func TestAsk(t *testing.T) {
	in := &turns{answers: []string{"ada\r", "y", "\x1b[B\r", "\x1b"}}
	name := &Input{Question: "Name?"}
	sure := &Confirm{Question: "Sure?"}
	which := &Picker{Question: "Which?", Choices: []Choice{{Name: "a"}, {Name: "b"}}}
	for _, part := range []Part{name, sure, which} {
		if err := Ask(t.Context(), in, io.Discard, part); err != nil {
			t.Fatalf("%T: %v", part, err)
		}
	}
	if name.Value != "ada" || !sure.Yes || which.Picked() != 1 {
		t.Errorf("answers: %q, %v, %d", name.Value, sure.Yes, which.Picked())
	}
	if err := Ask(t.Context(), in, io.Discard, &Input{Question: "Name?"}); err != ErrStopped {
		t.Errorf("esc: %v, want ErrStopped", err)
	}
}
