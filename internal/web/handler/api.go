package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/axadrn/moin/internal/ui/terminal"
	"github.com/axadrn/moin/internal/web/model"
	"github.com/axadrn/moin/internal/web/service"
)

func writeJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func (h *Handler) Commands(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, h.runner.Commands())
}

func (h *Handler) Run(w http.ResponseWriter, r *http.Request) {
	var req model.RunRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	snap, err := h.runner.Start(req.Args, req.Inputs)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, service.ErrBusy) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, snap)
}

func (h *Handler) Events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	id := r.PathValue("id")
	snap, ch, unsub, err := h.runner.Subscribe(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	if writeSSE(w, flusher, "snapshot", snap) != nil || snap.Ended {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if writeEvent(w, flusher, ev) != nil || ev.Ended {
				return
			}
		}
	}
}

func writeEvent(w http.ResponseWriter, flusher http.Flusher, ev model.Event) error {
	if ev.Kind == "snapshot" && ev.Snapshot != nil {
		return writeSSE(w, flusher, "snapshot", ev.Snapshot)
	}
	return writeSSE(w, flusher, ev.Kind, ev)
}

func writeSSE(w http.ResponseWriter, flusher http.Flusher, event string, payload any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

type answerRequest struct {
	terminal.Answer
	QuestionID string `json:"question_id"`
	ID         string `json:"id"`
}

func (h *Handler) Answer(w http.ResponseWriter, r *http.Request) {
	var req answerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid answer"})
		return
	}
	questionID := req.QuestionID
	if questionID == "" {
		questionID = req.ID
	}
	if err := h.runner.Answer(r.PathValue("id"), questionID, req.Answer); err != nil {
		status := http.StatusNotFound
		if errors.Is(err, service.ErrStaleQuestion) {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) Cancel(w http.ResponseWriter, r *http.Request) {
	if err := h.runner.Cancel(r.PathValue("id")); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *Handler) Stop(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
	if h.stop != nil {
		go h.stop()
	}
}
