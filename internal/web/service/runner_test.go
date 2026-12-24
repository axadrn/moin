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
	case "noop":
		fmt.Println("Nothing changed.")
	case "first-deploy":
		fmt.Println("Saved. shop starts with it on its first deploy: moin app deploy")
	case "secret":
		for i := range 2 {
			_ = json.NewEncoder(out).Encode(terminal.Asked(&terminal.Input{Question: fmt.Sprintf("Secret %d:", i+1), Hidden: true}))
			var ans terminal.Answer
			_ = json.NewDecoder(in).Decode(&ans)
			if ans.Text != "super-secret-value" {
				os.Exit(3)
			}
		}
		fmt.Println("secret-saved")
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
	snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	if _, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil); !errors.Is(err, ErrBusy) {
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
	var gotChanged bool
	r.SetOnChange(func(args []string, ok, changed bool) {
		gotArgs = args
		gotOK = ok
		gotChanged = changed
		time.Sleep(30 * time.Millisecond)
		order <- "onChange"
	})

	t.Setenv("MOIN_WEB_SVC_TEST", "read")
	snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil)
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
				if !gotOK || !gotChanged || len(gotArgs) != 1 || gotArgs[0] != "-test.run=TestWebServiceHelperProcess" {
					t.Fatalf("onChange got args=%v ok=%v changed=%v", gotArgs, gotOK, gotChanged)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for ended event")
		}
	}
}

func TestRunnerOnChangeDetectsNoOpOutput(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commands := []runner.Command{
		{Words: []string{"-test.run=TestWebServiceHelperProcess"}, Does: "Change", Reads: false},
	}
	for _, mode := range []string{"noop", "first-deploy"} {
		t.Run(mode, func(t *testing.T) {
			r := NewRunner(context.Background(), exe, commands)
			defer r.Close()
			var gotOK, gotChanged bool
			r.SetOnChange(func(_ []string, ok, changed bool) {
				gotOK = ok
				gotChanged = changed
			})
			t.Setenv("MOIN_WEB_SVC_TEST", mode)
			snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil)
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
						if !gotOK {
							t.Fatalf("mode %s: ok = false, want true", mode)
						}
						if gotChanged {
							t.Fatalf("mode %s: changed = true, want false", mode)
						}
						return
					}
				case <-deadline:
					t.Fatal("timed out waiting for ended event")
				}
			}
		})
	}
}

func TestRunnerInputsBypassSnapshotLinesAndEvents(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commands := []runner.Command{
		{Words: []string{"-test.run=TestWebServiceHelperProcess"}, Does: "Secret", Reads: false},
	}
	r := NewRunner(context.Background(), exe, commands)
	defer r.Close()

	const secret = "super-secret-value"
	t.Setenv("MOIN_WEB_SVC_TEST", "secret")
	snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, []string{secret, secret})
	if err != nil {
		t.Fatal(err)
	}
	if containsString(snap.Line, secret) || containsSlice(snap.Lines, secret) {
		t.Fatalf("secret leaked in initial snapshot: %+v", snap)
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
			if ev.Kind == "question" {
				t.Fatalf("pre-supplied secret input should not emit question event: %+v", ev)
			}
			if containsString(ev.Line, secret) || containsString(ev.Err, secret) {
				t.Fatalf("secret leaked in event: %+v", ev)
			}
			if ev.Ended {
				if ev.Err != "" {
					t.Fatalf("unexpected run error: %s", ev.Err)
				}
				finalSnap, _, finalUnsub, err := r.Subscribe(snap.ID)
				if err != nil {
					t.Fatal(err)
				}
				defer finalUnsub()
				if containsString(finalSnap.Line, secret) || containsSlice(finalSnap.Lines, secret) {
					t.Fatalf("secret leaked in final snapshot: %+v", finalSnap)
				}
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for secret run")
		}
	}
}

func containsString(s, sub string) bool {
	return sub != "" && len(s) >= len(sub) && func() bool {
		for i := 0; i <= len(s)-len(sub); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	}()
}

func containsSlice(items []string, sub string) bool {
	for _, item := range items {
		if containsString(item, sub) {
			return true
		}
	}
	return false
}
