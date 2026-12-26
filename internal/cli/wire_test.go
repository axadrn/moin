package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/axadrn/moin/internal/ui/terminal"
)

func TestWirePickerRejectsInvalidChoice(t *testing.T) {
	for _, bad := range []int{0, -1, 99} {
		var asked bytes.Buffer
		raw, _ := json.Marshal(terminal.Answer{Picked: bad})
		w := &wire{questions: json.NewEncoder(&asked), answers: json.NewDecoder(bytes.NewReader(raw))}
		p := &terminal.Picker{
			Question: "Which server?",
			Choices:  []terminal.Choice{{Name: "web-1"}, {Name: "web-2"}},
		}
		err := w.ask(p)
		if err == nil {
			t.Errorf("Picked=%d: expected error, got nil", bad)
		}
		if line := p.Line(); !strings.Contains(line, "Nothing picked") {
			t.Errorf("Picked=%d: Line() = %q", bad, line)
		}
	}

	var asked bytes.Buffer
	stopped, _ := json.Marshal(terminal.Answer{Stopped: true, Picked: 99})
	w := &wire{questions: json.NewEncoder(&asked), answers: json.NewDecoder(bytes.NewReader(stopped))}
	p := &terminal.Picker{
		Question: "Which server?",
		Choices:  []terminal.Choice{{Name: "web-1"}},
	}
	if err := w.ask(p); !errors.Is(err, terminal.ErrStopped) {
		t.Errorf("Stopped=true: err = %v, want ErrStopped", err)
	}
	if line := p.Line(); !strings.Contains(line, "Nothing picked") {
		t.Errorf("Stopped=true: Line() = %q", line)
	}

	asked.Reset()
	valid, _ := json.Marshal(terminal.Answer{Picked: 2})
	w = &wire{questions: json.NewEncoder(&asked), answers: json.NewDecoder(bytes.NewReader(valid))}
	p = &terminal.Picker{
		Question: "Which server?",
		Choices:  []terminal.Choice{{Name: "web-1"}, {Name: "web-2"}},
	}
	if err := w.ask(p); err != nil {
		t.Fatalf("Picked=2: unexpected err = %v", err)
	}
	if p.Picked() != 1 || !strings.Contains(p.Line(), "web-2") {
		t.Errorf("Picked=2: index=%d line=%q", p.Picked(), p.Line())
	}
}

func TestWireSecretPreservesSpaces(t *testing.T) {
	const pass = "  open sesame  "
	var answers bytes.Buffer
	enc := json.NewEncoder(&answers)
	_ = enc.Encode(terminal.Answer{Text: pass})
	_ = enc.Encode(terminal.Answer{Text: pass})

	var asked bytes.Buffer
	var out strings.Builder
	w := &wire{questions: json.NewEncoder(&asked), answers: json.NewDecoder(&answers)}
	ctx := context.WithValue(context.Background(), terminalKey{}, tty{out: colors(&out), wire: w})

	got, err := readPassword(ctx, strings.NewReader(""), "shop")
	if err != nil {
		t.Fatalf("readPassword: %v", err)
	}
	if got != pass {
		t.Errorf("readPassword = %q, want %q", got, pass)
	}
	if strings.Contains(out.String(), "open sesame") {
		t.Errorf("password leaked to output: %q", out.String())
	}
}
