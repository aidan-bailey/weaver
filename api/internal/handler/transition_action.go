package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// TransitionActionHandler serves the agentic actions of a system workflow's
// transition, under /api/v1/admin/workflows/{workflowId}/transitions/{transitionId}/actions.
type TransitionActionHandler struct {
	actions *service.TransitionActionService
}

// NewTransitionActionHandler creates a new TransitionActionHandler.
func NewTransitionActionHandler(actions *service.TransitionActionService) *TransitionActionHandler {
	return &TransitionActionHandler{actions: actions}
}

// Routes registers the action routes on a router mounted at
// .../transitions/{transitionId}/actions, whose path supplies workflowId and
// transitionId.
func (h *TransitionActionHandler) Routes(r chi.Router) {
	r.Get("/", h.List)
	r.Post("/", h.Create)
	r.Put("/order", h.Reorder)
	r.Patch("/{actionId}", h.Update)
	r.Delete("/{actionId}", h.Delete)
}

// --- DTOs ---

type createTransitionActionRequest struct {
	ActionType          string   `json:"action_type"`
	Prompt              *string  `json:"prompt"`
	ContextFields       []string `json:"context_fields"`
	SessionPolicy       string   `json:"session_policy"`
	PostOutputAsComment *bool    `json:"post_output_as_comment"`
	AllowHomeRepo       *bool    `json:"allow_home_repo"`
	ContinueBranch      *bool    `json:"continue_branch"`
	Enabled             *bool    `json:"enabled"`
	SkillName           *string  `json:"skill_name"`
	Agent               *string  `json:"agent"`
}

// updateTransitionActionRequest is a partial update: an omitted field is
// kept, "prompt": "" clears the prompt, "skill_name": "" clears the skill and
// "context_fields": [] clears them. A request type of run_assistant_skill is
// the deprecated name of run_agent naming the Assistant.
type updateTransitionActionRequest struct {
	ActionType          *string  `json:"action_type"`
	Prompt              *string  `json:"prompt"`
	ContextFields       []string `json:"context_fields"`
	SessionPolicy       *string  `json:"session_policy"`
	PostOutputAsComment *bool    `json:"post_output_as_comment"`
	AllowHomeRepo       *bool    `json:"allow_home_repo"`
	ContinueBranch      *bool    `json:"continue_branch"`
	Enabled             *bool    `json:"enabled"`
	SkillName           *string  `json:"skill_name"`
	Agent               *string  `json:"agent"`
}

type reorderTransitionActionsRequest struct {
	ActionIDs []uuid.UUID `json:"action_ids"`
}

type transitionActionResponse struct {
	ID                  uuid.UUID  `json:"id"`
	TransitionID        uuid.UUID  `json:"transition_id"`
	ActionType          string     `json:"action_type"`
	Prompt              *string    `json:"prompt"`
	ContextFields       []string   `json:"context_fields"`
	SessionPolicy       string     `json:"session_policy"`
	PostOutputAsComment bool       `json:"post_output_as_comment"`
	SkillName           *string    `json:"skill_name"`
	Agent               *string    `json:"agent"`
	AllowHomeRepo       bool       `json:"allow_home_repo"`
	ContinueBranch      bool       `json:"continue_branch"`
	Enabled             bool       `json:"enabled"`
	Position            int        `json:"position"`
	CreatedBy           *uuid.UUID `json:"created_by"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

func toTransitionActionResponse(a *model.TransitionAction) transitionActionResponse {
	fields := a.ContextFields
	if fields == nil {
		fields = []string{}
	}
	return transitionActionResponse{
		ID:                  a.ID,
		TransitionID:        a.TransitionID,
		ActionType:          a.ActionType,
		Prompt:              a.Prompt,
		ContextFields:       fields,
		SessionPolicy:       a.SessionPolicy,
		PostOutputAsComment: a.PostOutputAsComment,
		SkillName:           a.SkillName,
		Agent:               a.Agent,
		AllowHomeRepo:       a.AllowHomeRepo,
		ContinueBranch:      a.ContinueBranch,
		Enabled:             a.Enabled,
		Position:            a.Position,
		CreatedBy:           a.CreatedBy,
		CreatedAt:           a.CreatedAt,
		UpdatedAt:           a.UpdatedAt,
	}
}

func toTransitionActionResponses(actions []model.TransitionAction) []transitionActionResponse {
	out := make([]transitionActionResponse, len(actions))
	for i := range actions {
		out[i] = toTransitionActionResponse(&actions[i])
	}
	return out
}

// --- Handlers ---

// List handles GET .../transitions/{transitionId}/actions
func (h *TransitionActionHandler) List(w http.ResponseWriter, r *http.Request) {
	workflowID, transitionID, ok := parseTransitionParams(w, r)
	if !ok {
		return
	}
	actions, err := h.actions.List(r.Context(), model.AuthInfoFromContext(r.Context()), workflowID, transitionID)
	if err != nil {
		handleTransitionActionError(w, r, err, "failed to list transition actions")
		return
	}
	writeData(w, http.StatusOK, toTransitionActionResponses(actions))
}

// Create handles POST .../transitions/{transitionId}/actions
func (h *TransitionActionHandler) Create(w http.ResponseWriter, r *http.Request) {
	workflowID, transitionID, ok := parseTransitionParams(w, r)
	if !ok {
		return
	}
	var req createTransitionActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	a, err := h.actions.Create(r.Context(), model.AuthInfoFromContext(r.Context()), workflowID, transitionID,
		service.CreateTransitionActionInput{
			ActionType:          req.ActionType,
			Prompt:              req.Prompt,
			ContextFields:       req.ContextFields,
			SessionPolicy:       req.SessionPolicy,
			PostOutputAsComment: req.PostOutputAsComment,
			AllowHomeRepo:       req.AllowHomeRepo,
			ContinueBranch:      req.ContinueBranch,
			Enabled:             req.Enabled,
			SkillName:           req.SkillName,
			Agent:               req.Agent,
		})
	if err != nil {
		handleTransitionActionError(w, r, err, "failed to create transition action")
		return
	}
	writeData(w, http.StatusCreated, toTransitionActionResponse(a))
}

// Update handles PATCH .../transitions/{transitionId}/actions/{actionId}
func (h *TransitionActionHandler) Update(w http.ResponseWriter, r *http.Request) {
	workflowID, transitionID, ok := parseTransitionParams(w, r)
	if !ok {
		return
	}
	actionID, ok := parseUUIDParam(w, r, "actionId", "invalid action ID")
	if !ok {
		return
	}
	var req updateTransitionActionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	a, err := h.actions.Update(r.Context(), model.AuthInfoFromContext(r.Context()), workflowID, transitionID, actionID,
		service.UpdateTransitionActionInput{
			ActionType:          req.ActionType,
			Prompt:              req.Prompt,
			ContextFields:       req.ContextFields,
			SessionPolicy:       req.SessionPolicy,
			PostOutputAsComment: req.PostOutputAsComment,
			AllowHomeRepo:       req.AllowHomeRepo,
			ContinueBranch:      req.ContinueBranch,
			Enabled:             req.Enabled,
			SkillName:           req.SkillName,
			Agent:               req.Agent,
		})
	if err != nil {
		handleTransitionActionError(w, r, err, "failed to update transition action")
		return
	}
	writeData(w, http.StatusOK, toTransitionActionResponse(a))
}

// Delete handles DELETE .../transitions/{transitionId}/actions/{actionId}
func (h *TransitionActionHandler) Delete(w http.ResponseWriter, r *http.Request) {
	workflowID, transitionID, ok := parseTransitionParams(w, r)
	if !ok {
		return
	}
	actionID, ok := parseUUIDParam(w, r, "actionId", "invalid action ID")
	if !ok {
		return
	}
	if err := h.actions.Delete(r.Context(), model.AuthInfoFromContext(r.Context()), workflowID, transitionID, actionID); err != nil {
		handleTransitionActionError(w, r, err, "failed to delete transition action")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Reorder handles PUT .../transitions/{transitionId}/actions/order with
// {"action_ids": [...]}, which must list each of the transition's actions once.
func (h *TransitionActionHandler) Reorder(w http.ResponseWriter, r *http.Request) {
	workflowID, transitionID, ok := parseTransitionParams(w, r)
	if !ok {
		return
	}
	var req reorderTransitionActionsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	actions, err := h.actions.Reorder(r.Context(), model.AuthInfoFromContext(r.Context()), workflowID, transitionID, req.ActionIDs)
	if err != nil {
		handleTransitionActionError(w, r, err, "failed to reorder transition actions")
		return
	}
	writeData(w, http.StatusOK, toTransitionActionResponses(actions))
}

// Options handles GET /api/v1/admin/workflows/transition-action-options: the
// rules an action is validated against.
func (h *TransitionActionHandler) Options(w http.ResponseWriter, r *http.Request) {
	opts, err := h.actions.Options(r.Context(), model.AuthInfoFromContext(r.Context()))
	if err != nil {
		handleTransitionActionError(w, r, err, "failed to load transition action options")
		return
	}
	writeData(w, http.StatusOK, opts)
}

func parseTransitionParams(w http.ResponseWriter, r *http.Request) (workflowID, transitionID uuid.UUID, ok bool) {
	if workflowID, ok = parseUUIDParam(w, r, "workflowId", "invalid workflow ID"); !ok {
		return
	}
	transitionID, ok = parseUUIDParam(w, r, "transitionId", "invalid transition ID")
	return
}

func handleTransitionActionError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrConflict):
		// An agent whose tool set the assistant container lacks: the save
		// answers as saving the agent itself does.
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	case errors.Is(err, model.ErrForbidden):
		writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
