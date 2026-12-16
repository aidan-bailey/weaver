package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// AssistantScreenMaxBody caps the body of POST /assistant/screens. A screen at
// the 256 KiB cap fits after JSON escaping even when every byte is a "<",
// which Go's encoder writes as the six bytes \u003c (1.5 MiB), so the service,
// not this cap, refuses an oversized screen with its keyed error.
const AssistantScreenMaxBody = 2 << 20

// handleAssistantScreenError writes err as handleAssistantError does, except
// that a keyed forbidden error keeps its key: the tool tells the model why. A
// forbidden error without a key (the assistant gate's) reads "insufficient
// permissions", as on the other assistant routes.
func handleAssistantScreenError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	if key, _ := model.ErrorKey(err); key != "" && errors.Is(err, model.ErrForbidden) {
		writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err)
		return
	}
	handleAssistantError(w, r, err, logMsg)
}

type assistantScreenRequest struct {
	Title string `json:"title"`
	HTML  string `json:"html"`
}

// ShowScreen handles POST /api/v1/assistant/screens: a chat's own key stores a
// screen on its chat. The caller mounts it with middleware.MaxBodySize
// (AssistantScreenMaxBody).
func (h *AssistantHandler) ShowScreen(w http.ResponseWriter, r *http.Request) {
	var req assistantScreenRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, AssistantScreenMaxBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		// The encoder writes at most six bytes per byte, so a screen within
		// its own cap never makes a body this large: an html over that cap
		// does, and so can a huge title or unknown key, which get the same
		// answer.
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, service.ErrAssistantScreenTooLarge)
		return
	}
	if err != nil || dec.Decode(&struct{}{}) != io.EOF {
		writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "assistant_screen_body_invalid", "invalid request body", nil)
		return
	}
	s, err := h.svc.ShowScreen(r.Context(), model.AuthInfoFromContext(r.Context()), req.Title, req.HTML)
	if err != nil {
		handleAssistantScreenError(w, r, err, "assistant show screen")
		return
	}
	writeData(w, http.StatusCreated, s)
}

// ListScreens handles GET /api/v1/assistant/conversations/{conversationId}/screens:
// the chat's screens, oldest first, without their html.
func (h *AssistantHandler) ListScreens(w http.ResponseWriter, r *http.Request) {
	withConversationID(func(w http.ResponseWriter, r *http.Request, conv uuid.UUID) {
		screens, err := h.svc.ListScreens(r.Context(), model.AuthInfoFromContext(r.Context()), conv)
		if err != nil {
			handleAssistantScreenError(w, r, err, "assistant list screens")
			return
		}
		writeData(w, http.StatusOK, screens)
	})(w, r)
}

// Screen handles GET /api/v1/assistant/conversations/{conversationId}/screens/{screenId}:
// one screen with its html.
func (h *AssistantHandler) Screen(w http.ResponseWriter, r *http.Request) {
	withConversationID(func(w http.ResponseWriter, r *http.Request, conv uuid.UUID) {
		id, ok := parseUUIDParam(w, r, "screenId", "screenId must be a screen id")
		if !ok {
			return
		}
		s, err := h.svc.Screen(r.Context(), model.AuthInfoFromContext(r.Context()), conv, id)
		if err != nil {
			handleAssistantScreenError(w, r, err, "assistant get screen")
			return
		}
		writeData(w, http.StatusOK, s)
	})(w, r)
}
