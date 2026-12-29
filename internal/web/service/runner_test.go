package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/internal/web/model"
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
	case "two-questions":
		_ = json.NewEncoder(out).Encode(terminal.Asked(&terminal.Confirm{Question: "First?"}))
		var first terminal.Answer
		_ = json.NewDecoder(in).Decode(&first)
		fmt.Printf("first=%v\n", first.Yes)
		_ = json.NewEncoder(out).Encode(terminal.Asked(&terminal.Confirm{Question: "Second?"}))
		var second terminal.Answer
		_ = json.NewDecoder(in).Decode(&second)
		fmt.Printf("second=%v\n", second.Yes)
	case "read":
		fmt.Println("read-ok")
	case "slow-read":
		fmt.Println("streaming")
		time.Sleep(10 * time.Second)
	case "slow-change":
		fmt.Println("working")
		_ = json.NewEncoder(out).Encode(terminal.Asked(&terminal.Confirm{Question: "Continue?"}))
		var ans terminal.Answer
		_ = json.NewDecoder(in).Decode(&ans)
		fmt.Println("done-change")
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
	initSnap, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	if _, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected ErrBusy for concurrent change, got %v", err)
	}

	answered := false
	if initSnap.PendingID != "" {
		answered = true
		if err := r.Answer(snap.ID, initSnap.PendingID, terminal.Answer{Yes: true}); err != nil {
			t.Fatal(err)
		}
	}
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
				if ev.QuestionID == "" {
					t.Fatal("expected non-empty question_id on question event")
				}
				if err := r.Answer(snap.ID, ev.QuestionID, terminal.Answer{Yes: true}); err != nil {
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

func TestRunnerAnswerRejectsMissingAndStaleQuestionID(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commands := []runner.Command{
		{Words: []string{"-test.run=TestWebServiceHelperProcess"}, Does: "Two", Reads: false},
	}
	r := NewRunner(context.Background(), exe, commands)
	defer r.Close()

	t.Setenv("MOIN_WEB_SVC_TEST", "two-questions")
	snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	initSnap, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	q1ID := initSnap.PendingID
	if q1ID == "" {
		q1ID = waitForQuestionID(t, events)
	}
	if err := r.Answer(snap.ID, "", terminal.Answer{Yes: true}); !errors.Is(err, ErrStaleQuestion) {
		t.Fatalf("missing question_id err = %v, want ErrStaleQuestion", err)
	}
	if err := r.Answer(snap.ID, "999", terminal.Answer{Yes: true}); !errors.Is(err, ErrStaleQuestion) {
		t.Fatalf("wrong question_id err = %v, want ErrStaleQuestion", err)
	}
	if err := r.Answer(snap.ID, q1ID, terminal.Answer{Yes: true}); err != nil {
		t.Fatalf("answering q1: %v", err)
	}
	if err := r.Answer(snap.ID, q1ID, terminal.Answer{Yes: false}); !errors.Is(err, ErrStaleQuestion) {
		t.Fatalf("double-click q1 err = %v, want ErrStaleQuestion", err)
	}

	q2ID := waitForQuestionID(t, events)
	if q2ID == q1ID {
		t.Fatalf("q2ID = %q, want distinct from q1ID %q", q2ID, q1ID)
	}
	if err := r.Answer(snap.ID, q1ID, terminal.Answer{Yes: true}); !errors.Is(err, ErrStaleQuestion) {
		t.Fatalf("stale q1ID during q2 err = %v, want ErrStaleQuestion", err)
	}
	if err := r.Answer(snap.ID, q2ID, terminal.Answer{Yes: false}); err != nil {
		t.Fatalf("answering q2: %v", err)
	}

	waitForRunEnd(t, events)
	if err := r.Answer(snap.ID, q2ID, terminal.Answer{Yes: true}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("answer after end err = %v, want ErrNotFound", err)
	}
	finalSnap, _, finalUnsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer finalUnsub()
	if !containsSlice(finalSnap.Lines, "first=true") || !containsSlice(finalSnap.Lines, "second=false") {
		t.Fatalf("unexpected lines = %v, want first=true and second=false", finalSnap.Lines)
	}
}

func TestRunnerPrunesEndedRunsToLimit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commands := []runner.Command{
		{Words: []string{"-test.run=TestWebServiceHelperProcess"}, Does: "Read", Reads: true},
		{Words: []string{"-test.run=TestWebServiceHelperProcess", "-test.count=1"}, Does: "Change", Reads: false},
	}
	r := NewRunner(context.Background(), exe, commands)
	defer r.Close()

	t.Setenv("MOIN_WEB_SVC_TEST", "change")
	runningSnap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess", "-test.count=1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	runningInit, runningEvents, runningUnsub, err := r.Subscribe(runningSnap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer runningUnsub()
	runningQID := runningInit.PendingID
	if runningQID == "" {
		runningQID = waitForQuestionID(t, runningEvents)
	}

	t.Setenv("MOIN_WEB_SVC_TEST", "read")
	endedIDs := make([]string, 0, maxEndedRuns+5)
	for range maxEndedRuns + 5 {
		snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		initSnap, evs, unsub, err := r.Subscribe(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !initSnap.Ended {
			waitForRunEnd(t, evs)
		}
		unsub()
		endedIDs = append(endedIDs, snap.ID)
	}

	r.mu.Lock()
	total := len(r.runs)
	r.mu.Unlock()
	if total != maxEndedRuns+1 {
		t.Fatalf("len(r.runs) = %d, want %d (1 running + %d ended)", total, maxEndedRuns+1, maxEndedRuns)
	}
	if _, _, u, err := r.Subscribe(runningSnap.ID); err != nil {
		t.Fatalf("running run should never be pruned: %v", err)
	} else {
		u()
	}
	for _, oldID := range endedIDs[:5] {
		if _, _, _, err := r.Subscribe(oldID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("old ended run %s err = %v, want ErrNotFound", oldID, err)
		}
	}
	for _, keptID := range endedIDs[5:] {
		if _, _, u, err := r.Subscribe(keptID); err != nil {
			t.Fatalf("recent ended run %s should be kept: %v", keptID, err)
		} else {
			u()
		}
	}
	if err := r.Answer(runningSnap.ID, runningQID, terminal.Answer{Yes: true}); err != nil {
		t.Fatal(err)
	}
	waitForRunEnd(t, runningEvents)
}

func TestRunnerAutoCancelsIdleReadRunOnly(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commands := []runner.Command{
		{Words: []string{"-test.run=TestWebServiceHelperProcess"}, Does: "Read", Reads: true},
		{Words: []string{"-test.run=TestWebServiceHelperProcess", "-test.count=1"}, Does: "Change", Reads: false},
	}

	t.Run("read-cancels-after-disconnect", func(t *testing.T) {
		r := NewRunner(context.Background(), exe, commands)
		r.readIdleGrace = 80 * time.Millisecond
		defer r.Close()

		t.Setenv("MOIN_WEB_SVC_TEST", "slow-read")
		snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		initSnap, events, unsub, err := r.Subscribe(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !containsSlice(initSnap.Lines, "streaming") {
			waitForOutputLine(t, events, "streaming")
		}
		r.mu.Lock()
		entry := r.runs[snap.ID]
		done := entry.done
		r.mu.Unlock()
		unsub()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("read run was not auto-cancelled after last subscriber left")
		}
		r.mu.Lock()
		errText := entry.errText
		r.mu.Unlock()
		if errText == "" {
			t.Fatal("expected cancelled read run to report non-empty error")
		}
	})

	t.Run("read-survives-reconnect", func(t *testing.T) {
		r := NewRunner(context.Background(), exe, commands)
		r.readIdleGrace = time.Hour
		defer r.Close()

		t.Setenv("MOIN_WEB_SVC_TEST", "slow-read")
		snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		initSnap, events, unsub, err := r.Subscribe(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !containsSlice(initSnap.Lines, "streaming") {
			waitForOutputLine(t, events, "streaming")
		}
		unsub()

		r.mu.Lock()
		entry := r.runs[snap.ID]
		staleGen := entry.idleGen
		hasTimerBeforeReconnect := entry.idleTimer != nil
		done := entry.done
		r.mu.Unlock()
		if !hasTimerBeforeReconnect {
			t.Fatal("expected idle cancel timer after disconnect")
		}

		_, _, unsub2, err := r.Subscribe(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer unsub2()

		r.mu.Lock()
		hasTimerAfterReconnect := entry.idleTimer != nil
		currentGen := entry.idleGen
		r.mu.Unlock()
		if hasTimerAfterReconnect {
			t.Fatal("expected reconnect to stop idle cancel timer")
		}
		if currentGen == staleGen {
			t.Fatalf("expected idleGen to advance on reconnect, still %d", currentGen)
		}

		r.cancelIdleRead(entry, staleGen)

		r.mu.Lock()
		ended := entry.ended
		r.mu.Unlock()
		if ended {
			t.Fatal("read run should stay alive after subscriber reconnects within grace")
		}
		select {
		case <-done:
			t.Fatal("read run ended after stale idle cancel")
		default:
		}
		_ = r.Cancel(snap.ID)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for cancelled read run to finish")
		}
	})

	t.Run("change-never-auto-cancels", func(t *testing.T) {
		r := NewRunner(context.Background(), exe, commands)
		r.readIdleGrace = 50 * time.Millisecond
		defer r.Close()

		t.Setenv("MOIN_WEB_SVC_TEST", "slow-change")
		snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess", "-test.count=1"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		initSnap, events, unsub, err := r.Subscribe(snap.ID)
		if err != nil {
			t.Fatal(err)
		}
		qid := initSnap.PendingID
		if qid == "" {
			qid = waitForQuestionID(t, events)
		}
		r.mu.Lock()
		entry := r.runs[snap.ID]
		done := entry.done
		r.mu.Unlock()
		unsub()

		r.mu.Lock()
		hasTimer := entry.idleTimer != nil
		gen := entry.idleGen
		r.mu.Unlock()
		if hasTimer {
			t.Fatal("change run scheduled an idle cancel timer after disconnect")
		}
		r.cancelIdleRead(entry, gen)

		if err := r.Answer(snap.ID, qid, terminal.Answer{Yes: true}); err != nil {
			t.Fatalf("answering change run after disconnect: %v", err)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for change run to complete")
		}
		r.mu.Lock()
		errText := entry.errText
		lines := slices.Clone(entry.lines)
		r.mu.Unlock()
		if errText != "" {
			t.Fatalf("change run should finish without cancel error, got %q", errText)
		}
		if !containsSlice(lines, "done-change") {
			t.Fatalf("change run lines = %v, want done-change", lines)
		}
	})
}

func TestRunnerSubscriberOverflowDeliversSnapshot(t *testing.T) {
	r := NewRunner(context.Background(), "", nil)
	defer r.Close()
	entry := &runEntry{
		id:        "1",
		line:      "moin app logs",
		reads:     true,
		startedAt: time.Now(),
		subs:      map[*subscriber]struct{}{},
	}
	r.runs[entry.id] = entry

	_, events, unsub, err := r.Subscribe(entry.id)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	const totalLines = 400
	for i := range totalLines {
		r.appendOutput(entry, fmt.Sprintf("line-%03d", i))
	}

	var gotSnapshot bool
	var lines []string
	deadline := time.After(2 * time.Second)
	for !gotSnapshot || len(lines) < totalLines {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("events closed before snapshot resync")
			}
			if ev.Kind == "snapshot" && ev.Snapshot != nil {
				gotSnapshot = true
				lines = slices.Clone(ev.Snapshot.Lines)
			} else if gotSnapshot && ev.Kind == "output" {
				lines = append(lines, ev.Line)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %d lines after snapshot (gotSnapshot=%v, len=%d)", totalLines, gotSnapshot, len(lines))
		}
	}
	if len(lines) != totalLines {
		t.Fatalf("total lines = %d, want %d", len(lines), totalLines)
	}
	if lines[0] != "line-000" || lines[totalLines-1] != "line-399" {
		t.Fatalf("line range = %q..%q, want line-000..line-399", lines[0], lines[totalLines-1])
	}

	r.appendOutput(entry, "line-after")
	select {
	case ev := <-events:
		if ev.Kind != "output" || ev.Line != "line-after" {
			t.Fatalf("post-resync event = %+v, want output line-after", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for post-resync output event")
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
	var sawRunInCallback bool
	var endedInCallback bool
	r.SetOnChange(func(args []string, ok, changed bool) {
		r.mu.Lock()
		for _, entry := range r.runs {
			sawRunInCallback = true
			if entry.ended {
				endedInCallback = true
			}
		}
		r.mu.Unlock()
		gotArgs = args
		gotOK = ok
		gotChanged = changed
		order <- "onChange"
	})

	t.Setenv("MOIN_WEB_SVC_TEST", "read")
	snap, err := r.Start([]string{"-test.run=TestWebServiceHelperProcess"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	initSnap, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	if !initSnap.Ended {
		waitForEndedEvent(t, events)
	}
	order <- "ended"
	first := <-order
	second := <-order
	if first != "onChange" || second != "ended" {
		t.Fatalf("event order = %s, %s; want onChange before ended", first, second)
	}
	if !sawRunInCallback || endedInCallback {
		t.Fatalf("onChange state: sawRun=%v ended=%v, want true and false", sawRunInCallback, endedInCallback)
	}
	if !gotOK || !gotChanged || len(gotArgs) != 1 || gotArgs[0] != "-test.run=TestWebServiceHelperProcess" {
		t.Fatalf("onChange got args=%v ok=%v changed=%v", gotArgs, gotOK, gotChanged)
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
			initSnap, events, unsub, err := r.Subscribe(snap.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer unsub()
			if !initSnap.Ended {
				waitForEndedEvent(t, events)
			}
			if !gotOK {
				t.Fatalf("mode %s: ok = false, want true", mode)
			}
			if gotChanged {
				t.Fatalf("mode %s: changed = true, want false", mode)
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
	if strings.Contains(snap.Line, secret) || containsSlice(snap.Lines, secret) {
		t.Fatalf("secret leaked in initial snapshot: %+v", snap)
	}
	initSnap, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	if initSnap.Pending != nil {
		t.Fatalf("pre-supplied secret input should not have pending question: %+v", initSnap.Pending)
	}
	if strings.Contains(initSnap.Line, secret) || containsSlice(initSnap.Lines, secret) || strings.Contains(initSnap.Err, secret) {
		t.Fatalf("secret leaked in subscribe snapshot: %+v", initSnap)
	}
	if initSnap.Ended && initSnap.Err != "" {
		t.Fatalf("unexpected run error: %s", initSnap.Err)
	}

	ended := initSnap.Ended
	deadline := time.After(5 * time.Second)
	for !ended {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("event channel closed before ended event")
			}
			if ev.Kind == "question" {
				t.Fatalf("pre-supplied secret input should not emit question event: %+v", ev)
			}
			if strings.Contains(ev.Line, secret) || strings.Contains(ev.Err, secret) {
				t.Fatalf("secret leaked in event: %+v", ev)
			}
			if ev.Ended {
				if ev.Err != "" {
					t.Fatalf("unexpected run error: %s", ev.Err)
				}
				ended = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for secret run")
		}
	}

	finalSnap, _, finalUnsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer finalUnsub()
	if strings.Contains(finalSnap.Line, secret) || containsSlice(finalSnap.Lines, secret) || strings.Contains(finalSnap.Err, secret) {
		t.Fatalf("secret leaked in final snapshot: %+v", finalSnap)
	}
	if !containsSlice(finalSnap.Lines, "secret-saved") {
		t.Fatalf("expected secret-saved in final snapshot lines: %v", finalSnap.Lines)
	}
}

func TestRunnerSnapshotIncludesArgs(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=TestWebServiceHelperProcess", "-test.count=1"}
	commands := []runner.Command{
		{Words: args, Does: "Read", Reads: true},
	}
	r := NewRunner(context.Background(), exe, commands)
	defer r.Close()

	t.Setenv("MOIN_WEB_SVC_TEST", "read")
	startArgs := slices.Clone(args)
	snap, err := r.Start(startArgs, nil)
	if err != nil {
		t.Fatal(err)
	}
	startArgs[0] = "mutated"
	if !slices.Equal(snap.Args, args) {
		t.Fatalf("Start snapshot Args = %v, want %v", snap.Args, args)
	}

	initSnap, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()
	if !slices.Equal(initSnap.Args, args) {
		t.Fatalf("Subscribe snapshot Args = %v, want %v", initSnap.Args, args)
	}

	raw, err := json.Marshal(initSnap)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Args []string `json:"args"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(decoded.Args, args) {
		t.Fatalf("JSON snapshot args = %v, want %v", decoded.Args, args)
	}
	if !initSnap.Ended {
		waitForRunEnd(t, events)
	}
}

func waitForQuestionID(t *testing.T, events <-chan model.Event) string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("events closed while waiting for question")
			}
			if ev.Kind == "question" {
				if ev.QuestionID == "" {
					t.Fatal("question event missing QuestionID")
				}
				return ev.QuestionID
			}
		case <-deadline:
			t.Fatal("timed out waiting for question event")
		}
	}
}

func waitForOutputLine(t *testing.T, events <-chan model.Event, want string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatalf("events closed before output %q", want)
			}
			if ev.Kind == "output" && strings.Contains(ev.Line, want) {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for output %q", want)
		}
	}
}

func waitForEndedEvent(t *testing.T, events <-chan model.Event) model.Event {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("event channel closed before ended event")
			}
			if ev.Ended {
				return ev
			}
		case <-deadline:
			t.Fatal("timed out waiting for ended event")
		}
	}
}

func waitForRunEnd(t *testing.T, events <-chan model.Event) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-events:
			if !ok || ev.Ended {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for run to end")
		}
	}
}

func containsSlice(items []string, sub string) bool {
	return slices.ContainsFunc(items, func(item string) bool {
		return strings.Contains(item, sub)
	})
}

func TestRunnerOffersOnlyCommandsItCanRun(t *testing.T) {
	r := NewRunner(t.Context(), "", []runner.Command{{Words: []string{"app"}}, {Words: []string{"web"}}, {Words: []string{"daemon", "unlock"}}})
	offered := r.Commands()
	if len(offered) != 1 || offered[0].Words[0] != "app" {
		t.Fatalf("offered %+v, want only app", offered)
	}
}
