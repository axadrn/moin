package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/internal/web/model"
	"github.com/axadrn/moin/internal/web/service"
)

func TestWebHandlerHelperProcess(t *testing.T) {
	mode := os.Getenv("MOIN_WEB_HANDLER_TEST")
	if mode == "" {
		return
	}
	if build.Getenv("ASK") != "1" {
		os.Exit(2)
	}
	out, in := os.NewFile(3, "questions"), os.NewFile(4, "answers")
	syscall.CloseOnExec(3)
	syscall.CloseOnExec(4)
	if mode == "ask" {
		_ = json.NewEncoder(out).Encode(terminal.Asked(&terminal.Confirm{Question: "Proceed?"}))
		var ans terminal.Answer
		_ = json.NewDecoder(in).Decode(&ans)
		fmt.Printf("yes=%v\n", ans.Yes)
	}
	os.Exit(0)
}

func TestHandlerAnswerForwardsQuestionIDAndRejectsStale(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	commands := []runner.Command{
		{Words: []string{"-test.run=TestWebHandlerHelperProcess"}, Does: "Ask", Reads: false},
	}
	r := service.NewRunner(context.Background(), exe, commands)
	defer r.Close()
	h := New(r, service.NewStatus(model.Options{}, r), "csrf", nil)

	t.Setenv("MOIN_WEB_HANDLER_TEST", "ask")
	snap, err := r.Start([]string{"-test.run=TestWebHandlerHelperProcess"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	initSnap, events, unsub, err := r.Subscribe(snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	qid := initSnap.PendingID
	deadline := time.After(5 * time.Second)
	for qid == "" {
		select {
		case ev, ok := <-events:
			if !ok {
				t.Fatal("events closed before question")
			}
			if ev.Kind == "question" {
				qid = ev.QuestionID
			}
		case <-deadline:
			t.Fatal("timed out waiting for question")
		}
	}

	missingReq := httptest.NewRequest(http.MethodPost, "/api/runs/"+snap.ID+"/answer", strings.NewReader(`{"yes":true}`))
	missingReq.SetPathValue("id", snap.ID)
	missingRes := httptest.NewRecorder()
	h.Answer(missingRes, missingReq)
	if missingRes.Code != http.StatusConflict {
		t.Fatalf("missing question_id status = %d, want 409", missingRes.Code)
	}

	staleReq := httptest.NewRequest(http.MethodPost, "/api/runs/"+snap.ID+"/answer", strings.NewReader(`{"id":"999","yes":true}`))
	staleReq.SetPathValue("id", snap.ID)
	staleRes := httptest.NewRecorder()
	h.Answer(staleRes, staleReq)
	if staleRes.Code != http.StatusConflict {
		t.Fatalf("stale id status = %d, want 409", staleRes.Code)
	}

	okBody := fmt.Sprintf(`{"question_id":%q,"yes":true}`, qid)
	okReq := httptest.NewRequest(http.MethodPost, "/api/runs/"+snap.ID+"/answer", strings.NewReader(okBody))
	okReq.SetPathValue("id", snap.ID)
	okRes := httptest.NewRecorder()
	h.Answer(okRes, okReq)
	if okRes.Code != http.StatusOK {
		t.Fatalf("valid question_id status = %d, want 200: %s", okRes.Code, okRes.Body.String())
	}

	dupReq := httptest.NewRequest(http.MethodPost, "/api/runs/"+snap.ID+"/answer", strings.NewReader(okBody))
	dupReq.SetPathValue("id", snap.ID)
	dupRes := httptest.NewRecorder()
	h.Answer(dupRes, dupReq)
	if dupRes.Code != http.StatusConflict && dupRes.Code != http.StatusNotFound {
		t.Fatalf("duplicate answer status = %d, want 409 or 404", dupRes.Code)
	}
}
