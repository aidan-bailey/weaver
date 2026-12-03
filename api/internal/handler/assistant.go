package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

const (
	assistantMaxBody      = 64 << 10
	assistantDefaultLimit = 50
	assistantMaxLimit     = 100
)

// AssistantHandler serves the AI assistant panel's API (system admins only).
type AssistantHandler struct {
	svc       *service.AssistantService
	heartbeat time.Duration
}

// NewAssistantHandler creates an AssistantHandler; heartbeat is the SSE ping interval.
func NewAssistantHandler(svc *service.AssistantService, heartbeat time.Duration) *AssistantHandler {
	return &AssistantHandler{svc: svc, heartbeat: heartbeat}
}

// Routes mounts the handler under /api/v1/assistant; the caller adds
// middleware.RequireAdmin.
func (h *AssistantHandler) Routes(r chi.Router) {
	r.Get("/status", h.Status)
	r.Get("/conversation", h.Conversation)
	r.Delete("/conversation", h.NewChat)
	r.Post("/conversation/messages", h.Send)
	r.Get("/conversation/stream", h.Stream)
	r.Post("/conversation/approvals/{approvalId}", h.Answer)
}

func handleAssistantError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrConflict):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	case errors.Is(err, model.ErrUnavailable):
		log.Ctx(r.Context()).Warn().Err(err).Msg(logMsg)
		writeErrorFromService(w, http.StatusServiceUnavailable, CodeUnavailable, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}

// Status handles GET /api/v1/assistant/status.
func (h *AssistantHandler) Status(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.Status(r.Context(), model.AuthInfoFromContext(r.Context()))
	if err != nil {
		handleAssistantError(w, r, err, "assistant status")
		return
	}
	writeData(w, http.StatusOK, v)
}

// Conversation handles GET /api/v1/assistant/conversation?before=<uuid>&limit=<n>.
func (h *AssistantHandler) Conversation(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var before *uuid.UUID
	if s := q.Get("before"); s != "" {
		id, err := uuid.Parse(s)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "before must be a message id")
			return
		}
		before = &id
	}
	limit := assistantDefaultLimit
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, CodeValidationError, "limit must be a positive number")
			return
		}
		limit = min(n, assistantMaxLimit)
	}
	info := model.AuthInfoFromContext(r.Context())
	v, err := h.svc.Conversation(r.Context(), info, h.svc.GeneralID(info), before, limit)
	if err != nil {
		handleAssistantError(w, r, err, "assistant conversation")
		return
	}
	writeData(w, http.StatusOK, v)
}

type assistantSendRequest struct {
	Text    string                      `json:"text"`
	Context *model.AssistantPageContext `json:"context,omitempty"`
}

// Send handles POST /api/v1/assistant/conversation/messages.
func (h *AssistantHandler) Send(w http.ResponseWriter, r *http.Request) {
	var req assistantSendRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantMaxBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	info := model.AuthInfoFromContext(r.Context())
	m, err := h.svc.Send(r.Context(), info, h.svc.GeneralID(info), req.Text, req.Context)
	if err != nil {
		handleAssistantError(w, r, err, "assistant send")
		return
	}
	writeData(w, http.StatusCreated, m)
}

type assistantAnswerRequest struct {
	Allow   bool `json:"allow"`
	ForChat bool `json:"for_chat"`
}

// Answer handles POST /api/v1/assistant/conversation/approvals/{approvalId}.
func (h *AssistantHandler) Answer(w http.ResponseWriter, r *http.Request) {
	var req assistantAnswerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantMaxBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	info := model.AuthInfoFromContext(r.Context())
	err := h.svc.Answer(r.Context(), info, h.svc.GeneralID(info), chi.URLParam(r, "approvalId"),
		assistant.ApprovalAnswer{Allow: req.Allow, ForChat: req.ForChat})
	if err != nil {
		handleAssistantError(w, r, err, "assistant answer")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// NewChat handles DELETE /api/v1/assistant/conversation.
func (h *AssistantHandler) NewChat(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if err := h.svc.NewChat(r.Context(), info, h.svc.GeneralID(info)); err != nil {
		handleAssistantError(w, r, err, "assistant new chat")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Stream handles GET /api/v1/assistant/conversation/stream?after=<seq>: an SSE
// stream of the caller's events after seq, with a ping every heartbeat. It
// ends when the hub closes the subscription (a new chat or runner epoch);
// the client then reloads the conversation and reconnects after its last_seq.
func (h *AssistantHandler) Stream(w http.ResponseWriter, r *http.Request) {
	var after int64
	if s := r.URL.Query().Get("after"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, CodeValidationError, "after must be a sequence number")
			return
		}
		after = n
	}
	info := model.AuthInfoFromContext(r.Context())
	backlog, live, cancel, err := h.svc.Subscribe(r.Context(), info, h.svc.GeneralID(info), after)
	if err != nil {
		handleAssistantError(w, r, err, "assistant stream")
		return
	}
	defer cancel()

	rc := http.NewResponseController(w)
	// The server's WriteTimeout would cut a long-lived stream.
	if err := rc.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Ctx(r.Context()).Warn().Err(err).Msg("clearing the assistant stream's write deadline")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // disable nginx buffering
	w.WriteHeader(http.StatusOK)

	send := func(ev assistant.Event) error {
		b, err := json.Marshal(ev)
		if err != nil {
			return fmt.Errorf("encoding assistant event: %w", err)
		}
		if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.Seq, ev.Type, b); err != nil {
			return fmt.Errorf("writing assistant event: %w", err)
		}
		return nil
	}
	for _, ev := range backlog {
		if send(ev) != nil {
			return
		}
	}
	if rc.Flush() != nil {
		return
	}
	ping := time.NewTicker(h.heartbeat)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-live:
			if !ok || send(ev) != nil {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		}
		if rc.Flush() != nil {
			return
		}
	}
}
