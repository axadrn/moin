package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
)

type wire struct {
	out       *os.File
	in        *os.File
	questions *json.Encoder
	answers   *json.Decoder
}

func openWire() *wire {
	if build.Getenv("ASK") == "" {
		return nil
	}
	os.Unsetenv(build.Env("ASK"))
	out, in := os.NewFile(3, "questions"), os.NewFile(4, "answers")
	if !isPipe(out) || !isPipe(in) {
		return nil
	}
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	return &wire{out: out, in: in, questions: json.NewEncoder(out), answers: json.NewDecoder(in)}
}

func isPipe(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeNamedPipe != 0
}

func (w *wire) pass(cmd *exec.Cmd) {
	cmd.ExtraFiles = []*os.File{w.out, w.in}
	cmd.Env = append(os.Environ(), build.Env("ASK")+"=1")
}

func (w *wire) ask(part terminal.Part) error {
	if err := w.questions.Encode(terminal.Asked(part)); err != nil {
		return err
	}
	var answer terminal.Answer
	if err := w.answers.Decode(&answer); err != nil {
		return err
	}
	if p, ok := part.(*terminal.Picker); ok && !answer.Stopped {
		if answer.Picked < 1 || answer.Picked > len(p.Choices) {
			return fmt.Errorf("choice %d is out of range", answer.Picked)
		}
	}
	part.Take(answer)
	if answer.Stopped {
		return terminal.ErrStopped
	}
	return nil
}
