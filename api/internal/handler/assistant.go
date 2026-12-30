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
// middleware.RequireAdmin, and mounts ShowScreen (POST /screens) itself, with
// middleware.MaxBodySize(AssistantScreenMaxBody).
func (h *AssistantHandler) Routes(r chi.Router) {
	r.Get("/status", h.Status)
	r.Get("/conversation", h.Conversation)
	r.Delete("/conversation", h.NewChat)
	r.Post("/conversation/messages", h.Send)
	r.Get("/conversation/stream", h.Stream)
	r.Get("/skills", h.Skills)
	r.Get("/tags", h.Tags)
	r.Get("/agents", h.Agents)
	r.Post("/conversation/approvals/{approvalId}", h.Answer)
	r.Post("/conversation/interrupt", h.Interrupt)
	r.Post("/conversation/waiting/{waitingId}/cancel", h.CancelWaiting)
	r.Post("/conversation/waiting/{waitingId}/now", h.SendWaitingNow)
	r.Post("/conversation/waiting/{waitingId}/retry", h.RetryWaiting)

	// The General routes above are the pre-tabs API; the routes below take any
	// conversation by ID. The item routes come first so "items" never reads as
	// a conversation ID.
	r.Get("/conversations", h.ListConversations)
	r.Post("/conversations/items/open", h.OpenItem)
	r.Post("/conversations/items", h.CreateItem)
	r.Post("/conversations/temp", h.CreateTemp)
	r.Get("/conversations/{conversationId}", h.ConversationByID)
	r.Get("/conversations/{conversationId}/screens", h.ListScreens)
	r.Get("/conversations/{conversationId}/screens/{screenId}", h.Screen)
	r.Delete("/conversations/{conversationId}", h.NewChatByID)
	r.Post("/conversations/{conversationId}/messages", h.SendByID)
	r.Get("/conversations/{conversationId}/stream", h.StreamByID)
	r.Post("/conversations/{conversationId}/approvals/{approvalId}", h.AnswerByID)
	r.Post("/conversations/{conversationId}/interrupt", h.InterruptByID)
	r.Post("/conversations/{conversationId}/waiting/{waitingId}/cancel", h.CancelWaitingByID)
	r.Post("/conversations/{conversationId}/waiting/{waitingId}/now", h.SendWaitingNowByID)
	r.Post("/conversations/{conversationId}/waiting/{waitingId}/retry", h.RetryWaitingByID)
	r.Post("/conversations/{conversationId}/close", h.Close)
}

func handleAssistantError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrNotFound):
		writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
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

// assistantSkillSummary is a skill as the slash-command picker lists it:
// never the body.
type assistantSkillSummary struct {
	ID          uuid.UUID `json:"id"`
	Scope       string    `json:"scope"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Version     int       `json:"version"`
}

func toAssistantSkillSummaries(skills []model.AssistantSkill) []assistantSkillSummary {
	out := make([]assistantSkillSummary, len(skills))
	for i, s := range skills {
		out[i] = assistantSkillSummary{ID: s.ID, Scope: s.Scope, Name: s.Name, Description: s.Description, Version: s.Version}
	}
	return out
}

// Skills handles GET /api/v1/assistant/skills?namespace=<slug>&project=<key>:
// the skills the caller can invoke in that context.
func (h *AssistantHandler) Skills(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	eff, err := h.svc.SkillsInEffect(r.Context(), model.AuthInfoFromContext(r.Context()), q.Get("namespace"), q.Get("project"))
	if err != nil {
		handleAssistantError(w, r, err, "assistant skills")
		return
	}
	writeData(w, http.StatusOK, struct {
		Shared   []assistantSkillSummary `json:"shared"`
		Personal []assistantSkillSummary `json:"personal"`
	}{toAssistantSkillSummaries(eff.Shared), toAssistantSkillSummaries(eff.Personal)})
}

// Tags handles GET /api/v1/assistant/tags?q=&namespace=&project=: the @ popup's
// matches for q in that page context.
func (h *AssistantHandler) Tags(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := h.svc.SearchTags(r.Context(), model.AuthInfoFromContext(r.Context()), q.Get("q"), q.Get("namespace"), q.Get("project"))
	if err != nil {
		handleAssistantError(w, r, err, "assistant tags")
		return
	}
	writeData(w, http.StatusOK, res)
}

// Agents handles GET /api/v1/assistant/agents: the agents a chat can talk to,
// the Assistant first, then the rest by name.
func (h *AssistantHandler) Agents(w http.ResponseWriter, r *http.Request) {
	agents, err := h.svc.ListAgents(r.Context(), model.AuthInfoFromContext(r.Context()))
	if err != nil {
		handleAssistantError(w, r, err, "assistant agents")
		return
	}
	writeData(w, http.StatusOK, agents)
}

// conversationID parses the {conversationId} URL parameter, writing a 400 on
// failure.
func conversationID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	return parseUUIDParam(w, r, "conversationId", "conversationId must be a conversation id")
}

// withConversationID adapts a handler body that takes a conversation ID to a
// route with {conversationId} in its path.
func withConversationID(f func(http.ResponseWriter, *http.Request, uuid.UUID)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id, ok := conversationID(w, r); ok {
			f(w, r, id)
		}
	}
}

// withGeneral adapts a handler body that takes a conversation ID to a legacy
// route, which always means the caller's General conversation.
func (h *AssistantHandler) withGeneral(f func(http.ResponseWriter, *http.Request, uuid.UUID)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f(w, r, h.svc.GeneralID(model.AuthInfoFromContext(r.Context())))
	}
}

// Conversation handles GET /api/v1/assistant/conversation?before=<uuid>&limit=<n>.
func (h *AssistantHandler) Conversation(w http.ResponseWriter, r *http.Request) {
	h.withGeneral(h.conversation)(w, r)
}

// ConversationByID handles GET /api/v1/assistant/conversations/{conversationId}.
func (h *AssistantHandler) ConversationByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(h.conversation)(w, r)
}

func (h *AssistantHandler) conversation(w http.ResponseWriter, r *http.Request, conv uuid.UUID) {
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
	v, err := h.svc.Conversation(r.Context(), info, conv, before, limit)
	if err != nil {
		handleAssistantError(w, r, err, "assistant conversation")
		return
	}
	writeData(w, http.StatusOK, v)
}

type assistantSendRequest struct {
	Text    string                      `json:"text"`
	Context *model.AssistantPageContext `json:"context,omitempty"`
	Tags    []model.AssistantTagRef     `json:"tags,omitempty"`
	Picks   []model.AssistantPick       `json:"picks,omitempty"`
	// Mode (next_step, now or when_finished) lets the message wait while a turn runs.
	Mode string `json:"mode,omitempty"`
}

// Send handles POST /api/v1/assistant/conversation/messages.
func (h *AssistantHandler) Send(w http.ResponseWriter, r *http.Request) {
	h.withGeneral(func(w http.ResponseWriter, r *http.Request, conv uuid.UUID) { h.send(w, r, conv, false) })(w, r)
}

// SendByID handles POST /api/v1/assistant/conversations/{conversationId}/messages.
func (h *AssistantHandler) SendByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(func(w http.ResponseWriter, r *http.Request, conv uuid.UUID) { h.send(w, r, conv, true) })(w, r)
}

// send decodes a send. Picks are read only when withPicks is set: the General
// route's chat is the Assistant's and never has screens, so a body's picks
// there are dropped. A message that begins a turn answers 201 with the stored
// message; one that waits for the running turn, 202 with the waiting message.
func (h *AssistantHandler) send(w http.ResponseWriter, r *http.Request, conv uuid.UUID, withPicks bool) {
	var req assistantSendRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantMaxBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	info := model.AuthInfoFromContext(r.Context())
	in := service.AssistantSendInput{Text: req.Text, Context: req.Context, Tags: req.Tags, Mode: req.Mode}
	if withPicks {
		in.Picks = req.Picks
	}
	res, err := h.svc.SendMessage(r.Context(), info, conv, in)
	if err != nil {
		handleAssistantError(w, r, err, "assistant send")
		return
	}
	writeSendResult(w, res)
}

// writeSendResult answers a send, or a retry of one.
func writeSendResult(w http.ResponseWriter, res *service.AssistantSendResult) {
	if res.Waiting != nil {
		writeData(w, http.StatusAccepted, res.Waiting)
		return
	}
	writeData(w, http.StatusCreated, res.Message)
}

// Interrupt handles POST /api/v1/assistant/conversation/interrupt: it stops the
// running turn. interrupted is false when none ran.
func (h *AssistantHandler) Interrupt(w http.ResponseWriter, r *http.Request) {
	h.withGeneral(h.interrupt)(w, r)
}

// InterruptByID handles POST /api/v1/assistant/conversations/{conversationId}/interrupt.
func (h *AssistantHandler) InterruptByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(h.interrupt)(w, r)
}

func (h *AssistantHandler) interrupt(w http.ResponseWriter, r *http.Request, conv uuid.UUID) {
	interrupted, err := h.svc.Interrupt(r.Context(), model.AuthInfoFromContext(r.Context()), conv)
	if err != nil {
		handleAssistantError(w, r, err, "assistant interrupt")
		return
	}
	writeData(w, http.StatusOK, struct {
		Interrupted bool `json:"interrupted"`
	}{interrupted})
}

// withWaitingID adapts a handler body that takes a conversation ID and a waiting
// message's to one that takes the first, reading the other from {waitingId}.
func withWaitingID(f func(w http.ResponseWriter, r *http.Request, conv, id uuid.UUID)) func(http.ResponseWriter, *http.Request, uuid.UUID) {
	return func(w http.ResponseWriter, r *http.Request, conv uuid.UUID) {
		if id, ok := parseUUIDParam(w, r, "waitingId", "waitingId must be a waiting message id"); ok {
			f(w, r, conv, id)
		}
	}
}

// CancelWaiting handles POST /api/v1/assistant/conversation/waiting/{waitingId}/cancel:
// it takes back a message Claude Code doesn't have, or dismisses a failed one.
func (h *AssistantHandler) CancelWaiting(w http.ResponseWriter, r *http.Request) {
	h.withGeneral(withWaitingID(h.cancelWaiting))(w, r)
}

// CancelWaitingByID handles POST /api/v1/assistant/conversations/{conversationId}/waiting/{waitingId}/cancel.
func (h *AssistantHandler) CancelWaitingByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(withWaitingID(h.cancelWaiting))(w, r)
}

func (h *AssistantHandler) cancelWaiting(w http.ResponseWriter, r *http.Request, conv, id uuid.UUID) {
	if err := h.svc.CancelWaiting(r.Context(), model.AuthInfoFromContext(r.Context()), conv, id); err != nil {
		handleAssistantError(w, r, err, "assistant cancel waiting message")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SendWaitingNow handles POST /api/v1/assistant/conversation/waiting/{waitingId}/now:
// it stops the running turn, and the message goes next.
func (h *AssistantHandler) SendWaitingNow(w http.ResponseWriter, r *http.Request) {
	h.withGeneral(withWaitingID(h.sendWaitingNow))(w, r)
}

// SendWaitingNowByID handles POST /api/v1/assistant/conversations/{conversationId}/waiting/{waitingId}/now.
func (h *AssistantHandler) SendWaitingNowByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(withWaitingID(h.sendWaitingNow))(w, r)
}

func (h *AssistantHandler) sendWaitingNow(w http.ResponseWriter, r *http.Request, conv, id uuid.UUID) {
	if err := h.svc.SendWaitingNow(r.Context(), model.AuthInfoFromContext(r.Context()), conv, id); err != nil {
		handleAssistantError(w, r, err, "assistant send waiting message now")
		return
	}
	writeData(w, http.StatusOK, struct{}{})
}

// RetryWaiting handles POST /api/v1/assistant/conversation/waiting/{waitingId}/retry:
// it sends a failed message again and answers as Send does.
func (h *AssistantHandler) RetryWaiting(w http.ResponseWriter, r *http.Request) {
	h.withGeneral(withWaitingID(h.retryWaiting))(w, r)
}

// RetryWaitingByID handles POST /api/v1/assistant/conversations/{conversationId}/waiting/{waitingId}/retry.
func (h *AssistantHandler) RetryWaitingByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(withWaitingID(h.retryWaiting))(w, r)
}

func (h *AssistantHandler) retryWaiting(w http.ResponseWriter, r *http.Request, conv, id uuid.UUID) {
	res, err := h.svc.RetryWaiting(r.Context(), model.AuthInfoFromContext(r.Context()), conv, id)
	if err != nil {
		handleAssistantError(w, r, err, "assistant retry waiting message")
		return
	}
	writeSendResult(w, res)
}

type assistantAnswerRequest struct {
	Allow   bool `json:"allow"`
	ForChat bool `json:"for_chat"`
}

// Answer handles POST /api/v1/assistant/conversation/approvals/{approvalId}.
func (h *AssistantHandler) Answer(w http.ResponseWriter, r *http.Request) {
	h.withGeneral(h.answer)(w, r)
}

// AnswerByID handles POST /api/v1/assistant/conversations/{conversationId}/approvals/{approvalId}.
func (h *AssistantHandler) AnswerByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(h.answer)(w, r)
}

func (h *AssistantHandler) answer(w http.ResponseWriter, r *http.Request, conv uuid.UUID) {
	var req assistantAnswerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantMaxBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	info := model.AuthInfoFromContext(r.Context())
	err := h.svc.Answer(r.Context(), info, conv, chi.URLParam(r, "approvalId"),
		assistant.ApprovalAnswer{Allow: req.Allow, ForChat: req.ForChat})
	if err != nil {
		handleAssistantError(w, r, err, "assistant answer")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// NewChat handles DELETE /api/v1/assistant/conversation.
func (h *AssistantHandler) NewChat(w http.ResponseWriter, r *http.Request) {
	h.withGeneral(h.newChat)(w, r)
}

// NewChatByID handles DELETE /api/v1/assistant/conversations/{conversationId}.
func (h *AssistantHandler) NewChatByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(h.newChat)(w, r)
}

func (h *AssistantHandler) newChat(w http.ResponseWriter, r *http.Request, conv uuid.UUID) {
	info := model.AuthInfoFromContext(r.Context())
	if err := h.svc.NewChat(r.Context(), info, conv); err != nil {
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
	h.withGeneral(h.stream)(w, r)
}

// StreamByID handles GET /api/v1/assistant/conversations/{conversationId}/stream?after=<seq>.
func (h *AssistantHandler) StreamByID(w http.ResponseWriter, r *http.Request) {
	withConversationID(h.stream)(w, r)
}

func (h *AssistantHandler) stream(w http.ResponseWriter, r *http.Request, conv uuid.UUID) {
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
	backlog, live, cancel, err := h.svc.Subscribe(r.Context(), info, conv, after)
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

// ListConversations handles GET /api/v1/assistant/conversations: the caller's
// tabs, General first.
func (h *AssistantHandler) ListConversations(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.ListConversations(r.Context(), model.AuthInfoFromContext(r.Context()))
	if err != nil {
		handleAssistantError(w, r, err, "assistant conversations")
		return
	}
	writeData(w, http.StatusOK, v)
}

// OpenItem handles POST /api/v1/assistant/conversations/items/open: the
// caller's existing conversation on an item with the agent the body names
// (the Assistant without one), reopened if closed.
func (h *AssistantHandler) OpenItem(w http.ResponseWriter, r *http.Request) {
	h.openItem(w, r, false)
}

// CreateItem handles POST /api/v1/assistant/conversations/items: the caller's
// conversation on an item with the agent the body names, created if missing.
func (h *AssistantHandler) CreateItem(w http.ResponseWriter, r *http.Request) {
	h.openItem(w, r, true)
}

func (h *AssistantHandler) openItem(w http.ResponseWriter, r *http.Request, create bool) {
	var ref model.AssistantItemLookup
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantMaxBody)).Decode(&ref); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	if ref.Namespace == "" || ref.ProjectKey == "" || ref.ItemNumber <= 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "namespace, project_key and a positive item_number are required")
		return
	}
	v, err := h.svc.OpenItemConversation(r.Context(), model.AuthInfoFromContext(r.Context()), ref, create)
	if err != nil {
		handleAssistantError(w, r, err, "assistant open item conversation")
		return
	}
	writeData(w, http.StatusOK, v)
}

// CreateTemp handles POST /api/v1/assistant/conversations/temp: a new temp
// chat for the caller, which closing deletes.
func (h *AssistantHandler) CreateTemp(w http.ResponseWriter, r *http.Request) {
	v, err := h.svc.CreateTempConversation(r.Context(), model.AuthInfoFromContext(r.Context()))
	if err != nil {
		handleAssistantError(w, r, err, "assistant create temp conversation")
		return
	}
	writeData(w, http.StatusCreated, v)
}

// Close handles POST /api/v1/assistant/conversations/{conversationId}/close
// (for a temp chat it deletes the conversation).
func (h *AssistantHandler) Close(w http.ResponseWriter, r *http.Request) {
	conv, ok := conversationID(w, r)
	if !ok {
		return
	}
	if err := h.svc.CloseConversation(r.Context(), model.AuthInfoFromContext(r.Context()), conv); err != nil {
		handleAssistantError(w, r, err, "assistant close conversation")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
