package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/terminal"
)

func TestRunnerHelperProcess(t *testing.T) {
	mode := os.Getenv("MOIN_RUNNER_TEST_MODE")
	if mode == "" {
		return
	}
	if build.Getenv("ASK") != "1" {
		fmt.Fprintln(os.Stderr, "missing ask env")
		os.Exit(2)
	}
	out, in := os.NewFile(3, "questions"), os.NewFile(4, "answers")
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	enc := json.NewEncoder(out)
	dec := json.NewDecoder(in)

	switch mode {
	case "asks":
		fmt.Println("\x1b[32mstarting\x1b[0m")
		if err := enc.Encode(terminal.Asked(&terminal.Picker{
			Question: "Which server?",
			Choices:  []terminal.Choice{{Name: "web-1"}, {Name: "web-2"}},
		})); err != nil {
			os.Exit(3)
		}
		var a1 terminal.Answer
		if err := dec.Decode(&a1); err != nil {
			os.Exit(4)
		}
		if err := enc.Encode(terminal.Asked(&terminal.Input{
			Question: "Secret?",
			Hidden:   true,
		})); err != nil {
			os.Exit(5)
		}
		var a2 terminal.Answer
		if err := dec.Decode(&a2); err != nil {
			os.Exit(6)
		}
		if err := enc.Encode(terminal.Asked(&terminal.Confirm{
			Question: "Continue?",
		})); err != nil {
			os.Exit(7)
		}
		var a3 terminal.Answer
		if err := dec.Decode(&a3); err != nil {
			os.Exit(8)
		}
		fmt.Printf("picked=%d secret=%s yes=%v\n", a1.Picked, a2.Text, a3.Yes)
	case "wait":
		fmt.Println("ready")
		time.Sleep(30 * time.Second)
	case "quick":
		fmt.Println("done")
	case "longline":
		fmt.Print(strings.Repeat("a", maxOutputLineBytes*3+123))
	case "slowdrain":
		pad := strings.Repeat("x", 500)
		for i := range 199 {
			fmt.Printf("line-%03d-%s\n", i, pad)
		}
		fmt.Println("SECRET=one-time-token-42")
	case "longutf8":
		fmt.Print(longUTF8Fixture())
	}
	os.Exit(0)
}

func longUTF8Fixture() string {
	return strings.Repeat("a", maxOutputLineBytes-1) + "✓" +
		strings.Repeat("b", maxOutputLineBytes-5) + "✓" +
		strings.Repeat("c", maxOutputLineBytes-4) + "Ü" +
		strings.Repeat("d", maxOutputLineBytes-5) + "🚀" +
		"end"
}

func TestProcessPipesAndQuestions(t *testing.T) {
	t.Setenv("MOIN_RUNNER_TEST_MODE", "asks")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proc, err := Start(context.Background(), exe, []string{"-test.run=TestRunnerHelperProcess"})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Drop()

	var outputs []string
	var questions []string
	var ended Event
	for ev := range proc.Events() {
		if ev.Ended {
			ended = ev
			break
		}
		if ev.Question == nil {
			outputs = append(outputs, ev.Output)
			continue
		}
		switch q := ev.Question.(type) {
		case *terminal.Picker:
			questions = append(questions, "picker:"+q.Question)
			if err := proc.Answer(terminal.Answer{Picked: 2}); err != nil {
				t.Fatal(err)
			}
		case *terminal.Input:
			questions = append(questions, "input:"+q.Question)
			if !q.Hidden {
				t.Fatal("expected hidden input")
			}
			if err := proc.Answer(terminal.Answer{Text: "s3cr3t"}); err != nil {
				t.Fatal(err)
			}
		case *terminal.Confirm:
			questions = append(questions, "confirm:"+q.Question)
			if err := proc.Answer(terminal.Answer{Yes: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if ended.Err != nil {
		t.Fatalf("unexpected error: %v", ended.Err)
	}
	if len(questions) != 3 || questions[0] != "picker:Which server?" || questions[1] != "input:Secret?" || questions[2] != "confirm:Continue?" {
		t.Fatalf("unexpected questions: %v", questions)
	}
	if len(outputs) != 2 || outputs[0] != "starting" || outputs[1] != "picked=2 secret=s3cr3t yes=true" {
		t.Fatalf("unexpected output: %v", outputs)
	}
}

func TestProcessCancel(t *testing.T) {
	t.Setenv("MOIN_RUNNER_TEST_MODE", "wait")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proc, err := Start(context.Background(), exe, []string{"-test.run=TestRunnerHelperProcess"})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Drop()

	sawReady := false
	for ev := range proc.Events() {
		if ev.Output == "ready" {
			sawReady = true
			proc.Cancel()
		}
		if ev.Ended {
			break
		}
	}
	if !sawReady {
		t.Fatal("did not receive output before cancel")
	}
	select {
	case <-proc.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("process did not exit after cancel")
	}
}

func TestProcessWorkDoesNotLeakGoroutines(t *testing.T) {
	t.Setenv("MOIN_RUNNER_TEST_MODE", "quick")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()

	before := runtime.NumGoroutine()
	for range 12 {
		proc, err := Start(parentCtx, exe, []string{"-test.run=TestRunnerHelperProcess"})
		if err != nil {
			t.Fatal(err)
		}
		for range proc.Events() {
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before+4 && time.Now().Before(deadline) {
		runtime.Gosched()
		time.Sleep(10 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+4 {
		t.Fatalf("goroutines leaked: before=%d after=%d", before, after)
	}
}

func TestProcessCapsLongSingleLine(t *testing.T) {
	t.Setenv("MOIN_RUNNER_TEST_MODE", "longline")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proc, err := Start(context.Background(), exe, []string{"-test.run=TestRunnerHelperProcess"})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Drop()

	var chunks []string
	total := 0
	for ev := range proc.Events() {
		if ev.Ended {
			if ev.Err != nil {
				t.Fatalf("unexpected error: %v", ev.Err)
			}
			break
		}
		if len(ev.Output) > maxOutputLineBytes {
			t.Fatalf("chunk length %d exceeds max %d", len(ev.Output), maxOutputLineBytes)
		}
		chunks = append(chunks, ev.Output)
		total += len(ev.Output)
	}
	wantTotal := maxOutputLineBytes*3 + 123
	if len(chunks) != 4 || total != wantTotal {
		t.Fatalf("chunks=%d total=%d, want chunks=4 total=%d", len(chunks), total, wantTotal)
	}
}

func TestProcessCancelKillsProcessGroup(t *testing.T) {
	prevGrace, prevDrain := killGrace, pipeDrainDelay
	killGrace = 150 * time.Millisecond
	pipeDrainDelay = 150 * time.Millisecond
	defer func() {
		killGrace = prevGrace
		pipeDrainDelay = prevDrain
	}()

	script := `trap "" INT TERM; sh -c 'trap "" INT TERM; exec sleep 30' & echo "pid=$!"; sleep 30`
	proc, err := Start(context.Background(), "/bin/sh", []string{"-c", script})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Drop()

	grandchildPID := 0
	var cancelAt time.Time
	for ev := range proc.Events() {
		if pidText, ok := strings.CutPrefix(ev.Output, "pid="); ok {
			pid, err := strconv.Atoi(strings.TrimSpace(pidText))
			if err != nil {
				t.Fatalf("parse pid %q: %v", pidText, err)
			}
			grandchildPID = pid
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			cancelAt = time.Now()
			proc.Cancel()
		}
		if ev.Ended {
			break
		}
	}
	if grandchildPID == 0 {
		t.Fatal("did not receive grandchild pid")
	}
	if elapsed := time.Since(cancelAt); elapsed > 3*time.Second {
		t.Fatalf("cancel took %s, expected prompt process-group kill", elapsed)
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(grandchildPID, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("grandchild pid %d still alive after process-group cancel", grandchildPID)
}

func TestProcessClosesPipesWhenDetachedGrandchildHoldsOutput(t *testing.T) {
	prevDrain := pipeDrainDelay
	pipeDrainDelay = 150 * time.Millisecond
	defer func() { pipeDrainDelay = prevDrain }()

	script := `sh -c 'exec sleep 5' & echo "pid=$!"; exit 0`
	start := time.Now()
	proc, err := Start(context.Background(), "/bin/sh", []string{"-c", script})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Drop()

	for ev := range proc.Events() {
		if pidText, ok := strings.CutPrefix(ev.Output, "pid="); ok {
			if pid, err := strconv.Atoi(strings.TrimSpace(pidText)); err == nil {
				t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			}
		}
		if ev.Ended {
			break
		}
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("process waited %s for grandchild holding stdout", elapsed)
	}
}

func TestProcessSlowConsumerReceivesFinalLineAfterExit(t *testing.T) {
	prevDrain := pipeDrainDelay
	pipeDrainDelay = 80 * time.Millisecond
	defer func() { pipeDrainDelay = prevDrain }()

	t.Setenv("MOIN_RUNNER_TEST_MODE", "slowdrain")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proc, err := Start(context.Background(), exe, []string{"-test.run=TestRunnerHelperProcess"})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Drop()

	var lines []string
	var ended Event
	for ev := range proc.Events() {
		if ev.Ended {
			ended = ev
			break
		}
		lines = append(lines, ev.Output)
		if len(lines) == 1 {
			time.Sleep(120 * time.Millisecond)
		} else if len(lines)%25 == 0 {
			time.Sleep(25 * time.Millisecond)
		}
	}
	if ended.Err != nil {
		t.Fatalf("unexpected error: %v", ended.Err)
	}
	if len(lines) != 200 {
		t.Fatalf("received %d lines, want 200", len(lines))
	}
	if last := lines[len(lines)-1]; last != "SECRET=one-time-token-42" {
		t.Fatalf("last line = %q, want %q", last, "SECRET=one-time-token-42")
	}
}

func TestProcessPreservesUTF8AcrossChunkBoundary(t *testing.T) {
	t.Setenv("MOIN_RUNNER_TEST_MODE", "longutf8")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proc, err := Start(context.Background(), exe, []string{"-test.run=TestRunnerHelperProcess"})
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Drop()

	var joined strings.Builder
	chunks := 0
	for ev := range proc.Events() {
		if ev.Ended {
			if ev.Err != nil {
				t.Fatalf("unexpected error: %v", ev.Err)
			}
			break
		}
		if len(ev.Output) > maxOutputLineBytes {
			t.Fatalf("chunk length %d exceeds max %d", len(ev.Output), maxOutputLineBytes)
		}
		if !utf8.ValidString(ev.Output) {
			t.Fatalf("chunk %d contains invalid UTF-8", chunks)
		}
		joined.WriteString(ev.Output)
		chunks++
	}
	want := longUTF8Fixture()
	if chunks < 4 {
		t.Fatalf("chunks = %d, expected multiple chunks", chunks)
	}
	if got := joined.String(); got != want {
		t.Fatalf("joined UTF-8 output mismatch: got len %d, want len %d", len(got), len(want))
	}
}

func TestValidateArgs(t *testing.T) {
	commands := []Command{
		{Words: []string{}, Does: "Overview", Reads: true},
		{Words: []string{"app", "logs"}, Does: "Logs", Reads: true, Flags: []Flag{
			{Name: "app", Value: "<app>"},
			{Name: "server", Value: "<server>"},
			{Name: "follow"},
		}},
		{Words: []string{"backup", "download"}, Does: "Download", Reads: true, Flags: []Flag{
			{Name: "out", Value: "<file|->"},
		}},
		{Words: []string{"app", "exec"}, Does: "Exec", Flags: []Flag{
			{Name: "app", Value: "<app>"},
			{Name: "server", Value: "<server>"},
		}},
	}
	if _, err := ValidateArgs(commands, []string{"app", "logs", "--app", "shop", "--server", "web-1", "--follow"}); err != nil {
		t.Fatalf("valid command rejected: %v", err)
	}
	if _, err := ValidateArgs(commands, []string{"app", "exec", "--app", "shop", "--", "ls", "-la"}); err != nil {
		t.Fatalf("valid command with -- rejected: %v", err)
	}
	rejected := [][]string{
		{"web"},
		{"on-server"},
		{"daemon"},
		{"app", "logs", "--unknown"},
		{"app", "logs", "--follow=true"},
		{"app", "logs", "--app"},
		{"backup", "download", "--out", "-"},
		{"backup", "download", "--out=-"},
		{"nope"},
	}
	for _, args := range rejected {
		if _, err := ValidateArgs(commands, args); err == nil {
			t.Errorf("expected %v to be rejected", args)
		}
	}
}
