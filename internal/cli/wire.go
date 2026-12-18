package cli

import (
	"encoding/json"
	"os"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
)

type wire struct {
	questions *json.Encoder
	answers   *json.Decoder
}

func openWire() *wire {
	if build.Getenv("ASK") == "" {
		return nil
	}
	os.Unsetenv(build.Env("ASK"))
	return &wire{json.NewEncoder(os.NewFile(3, "questions")), json.NewDecoder(os.NewFile(4, "answers"))}
}

func (w *wire) ask(part terminal.Part) error {
	if err := w.questions.Encode(terminal.Asked(part)); err != nil {
		return err
	}
	var answer terminal.Answer
	if err := w.answers.Decode(&answer); err != nil {
		return err
	}
	part.Take(answer)
	if answer.Stopped {
		return terminal.ErrStopped
	}
	return nil
}
