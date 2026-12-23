package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
)

func TestWebServiceHelperProcess(t *testing.T) {
	mode := os.Getenv("MOIN_WEB_SVC_TEST")
	if mode == "" {
		return
	}
	if build.Getenv("ASK") != "1" {
		os.Exit(2)
	}
	out, in := os.NewFile(3, "questions"), os.NewFile(4, "answers")
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	switch mode {
	case "change":
		fmt.Println("changing")
		_ = json.NewEncoder(out).Encode(terminal.Asked(&terminal.Confirm{Question: "Sure?"}))
		var ans terminal.Answer
		_ = json.NewDecoder(in).Decode(&ans)
		fmt.Printf("sure=%v\n", ans.Yes)
	case "read":
		fmt.Println("read-ok")
	}
	os.Exit(0)
}

func TestRunnerSingleChangeLockAndQuestion(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commands := []runner.Command{
		{Words: []string{"-test.run=TestWebServiceHelperProcess"}, Does: "Change", Reads: false},
		{Words: []string{"read"}, Does: "Read", Reads: true},
	}
	r := NewRunner(context.Background(), exe, commands)
	defer r.Close()

	t.Setenv("MOIN_WEB_SVC_TEST", "change")
	snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"})
	if err != nil {
		t.Fatal(err)
	}
	_, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	if _, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected ErrBusy for concurrent change, got %v", err)
	}

	answered := false
	ended := false
	deadline := time.After(5 * time.Second)
	for !ended {
		select {
		case ev, ok := <-events:
			if !ok {
				ended = true
				break
			}
			if ev.Kind == "question" && !answered {
				answered = true
				if err := r.Answer(snap.ID, terminal.Answer{Yes: true}); err != nil {
					t.Fatal(err)
				}
			}
			if ev.Ended {
				ended = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for run to finish")
		}
	}
	if !answered {
		t.Fatal("expected question event")
	}
}

func TestRunnerOnChangeRunsBeforeEndedEvent(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commands := []runner.Command{
		{Words: []string{"-test.run=TestWebServiceHelperProcess"}, Does: "Change", Reads: false},
	}
	r := NewRunner(context.Background(), exe, commands)
	defer r.Close()

	order := make(chan string, 4)
	var gotArgs []string
	var gotOK bool
	r.SetOnChange(func(args []string, ok bool) {
		gotArgs = args
		gotOK = ok
		time.Sleep(30 * time.Millisecond)
		order <- "onChange"
	})

	t.Setenv("MOIN_WEB_SVC_TEST", "read")
	snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"})
	if err != nil {
		t.Fatal(err)
	}
	_, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("event channel closed before ended event")
			}
			if ev.Ended {
				order <- "ended"
				first := <-order
				second := <-order
				if first != "onChange" || second != "ended" {
					t.Fatalf("event order = %s, %s; want onChange before ended", first, second)
				}
				if !gotOK || len(gotArgs) != 1 || gotArgs[0] != "-test.run=TestWebServiceHelperProcess" {
					t.Fatalf("onChange got args=%v ok=%v", gotArgs, gotOK)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for ended event")
		}
	}
}
