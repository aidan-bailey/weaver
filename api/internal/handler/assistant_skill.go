package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// AssistantSkillHandler serves the assistant's skills: the collections of the
// four scopes and the by-ID routes (edit, delete, versions, restore).
type AssistantSkillHandler struct {
	skills *service.AssistantSkillService
}

// NewAssistantSkillHandler creates a new AssistantSkillHandler.
func NewAssistantSkillHandler(s *service.AssistantSkillService) *AssistantSkillHandler {
	return &AssistantSkillHandler{skills: s}
}

// ScopeRoutes returns the collection routes of one scope, to mount at
// .../assistant-skills. A namespace scope reads the chi param {slug} from the
// enclosing path, a project scope {projectKey} (its namespace is the one
// middleware.Namespace put in the context).
func (h *AssistantSkillHandler) ScopeRoutes(scope string) func(chi.Router) {
	return func(r chi.Router) {
		r.Get("/", h.list(scope))
		r.Post("/", h.create(scope))
	}
}

// Routes registers the by-ID routes on a router mounted at /assistant-skills.
func (h *AssistantSkillHandler) Routes(r chi.Router) {
	r.Get("/{skillId}", h.Get)
	r.Patch("/{skillId}", h.Update)
	r.Delete("/{skillId}", h.Delete)
	r.Get("/{skillId}/versions", h.ListVersions)
	r.Get("/{skillId}/versions/{version}", h.GetVersion)
	r.Post("/{skillId}/versions/{version}/restore", h.Restore)
}

// --- DTOs ---

// assistantSkillRequest is a skill's text. Create takes all three; Update
// keeps a field that is omitted.
type assistantSkillRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Body        *string `json:"body"`
}

type assistantSkillResponse struct {
	ID            uuid.UUID  `json:"id"`
	Scope         string     `json:"scope"`
	Namespace     string     `json:"namespace,omitempty"`
	ProjectKey    string     `json:"project_key,omitempty"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	Body          string     `json:"body"`
	Version       int        `json:"version"`
	CreatedBy     *uuid.UUID `json:"created_by"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	UpdatedBy     *uuid.UUID `json:"updated_by"`
	UpdatedByName *string    `json:"updated_by_name"`
}

func toAssistantSkillResponse(v *service.AssistantSkillView) assistantSkillResponse {
	s := v.Skill
	return assistantSkillResponse{
		ID: s.ID, Scope: s.Scope, Namespace: v.Namespace, ProjectKey: v.ProjectKey,
		Name: s.Name, Description: s.Description, Body: s.Body, Version: s.Version,
		CreatedBy: s.CreatedBy, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
		UpdatedBy: s.UpdatedBy, UpdatedByName: s.UpdatedByName,
	}
}

// assistantSkillVersionResponse omits the body from list entries; the
// single-version route fills it.
type assistantSkillVersionResponse struct {
	Version      int        `json:"version"`
	Name         string     `json:"name"`
	Description  string     `json:"description"`
	Body         string     `json:"body,omitempty"`
	RestoredFrom *int       `json:"restored_from"`
	EditedBy     *uuid.UUID `json:"edited_by"`
	EditedByName *string    `json:"edited_by_name"`
	EditedAt     time.Time  `json:"edited_at"`
}

func toAssistantSkillVersionResponse(v *model.AssistantSkillVersion) assistantSkillVersionResponse {
	return assistantSkillVersionResponse{
		Version: v.Version, Name: v.Name, Description: v.Description, Body: v.Body,
		RestoredFrom: v.RestoredFrom, EditedBy: v.EditedBy, EditedByName: v.EditedByName, EditedAt: v.EditedAt,
	}
}

// --- handlers ---

func (h *AssistantSkillHandler) scopeRef(r *http.Request, scope string) service.AssistantSkillScopeRef {
	return service.AssistantSkillScopeRef{
		Scope:      scope,
		Namespace:  chi.URLParam(r, "slug"),
		ProjectKey: chi.URLParam(r, "projectKey"),
	}
}

func (h *AssistantSkillHandler) list(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		views, err := h.skills.List(r.Context(), model.AuthInfoFromContext(r.Context()), h.scopeRef(r, scope))
		if err != nil {
			handleAssistantSkillError(w, r, err, "failed to list assistant skills")
			return
		}
		out := make([]assistantSkillResponse, len(views))
		for i := range views {
			out[i] = toAssistantSkillResponse(&views[i])
		}
		writeData(w, http.StatusOK, out)
	}
}

func (h *AssistantSkillHandler) create(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req, ok := decodeAssistantSkillRequest(w, r)
		if !ok {
			return
		}
		v, err := h.skills.Create(r.Context(), model.AuthInfoFromContext(r.Context()), h.scopeRef(r, scope),
			service.AssistantSkillInput{Name: stringOrEmpty(req.Name), Description: stringOrEmpty(req.Description), Body: stringOrEmpty(req.Body)})
		if err != nil {
			handleAssistantSkillError(w, r, err, "failed to create assistant skill")
			return
		}
		writeData(w, http.StatusCreated, toAssistantSkillResponse(v))
	}
}

// Get handles GET /api/v1/assistant-skills/{skillId}.
func (h *AssistantSkillHandler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := skillID(w, r)
	if !ok {
		return
	}
	v, err := h.skills.Get(r.Context(), model.AuthInfoFromContext(r.Context()), id)
	if err != nil {
		handleAssistantSkillError(w, r, err, "failed to get assistant skill")
		return
	}
	writeData(w, http.StatusOK, toAssistantSkillResponse(v))
}

// Update handles PATCH /api/v1/assistant-skills/{skillId}.
func (h *AssistantSkillHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := skillID(w, r)
	if !ok {
		return
	}
	req, ok := decodeAssistantSkillRequest(w, r)
	if !ok {
		return
	}
	v, err := h.skills.Update(r.Context(), model.AuthInfoFromContext(r.Context()), id,
		service.AssistantSkillPatch{Name: req.Name, Description: req.Description, Body: req.Body})
	if err != nil {
		handleAssistantSkillError(w, r, err, "failed to update assistant skill")
		return
	}
	writeData(w, http.StatusOK, toAssistantSkillResponse(v))
}

// Delete handles DELETE /api/v1/assistant-skills/{skillId}.
func (h *AssistantSkillHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := skillID(w, r)
	if !ok {
		return
	}
	if err := h.skills.Delete(r.Context(), model.AuthInfoFromContext(r.Context()), id); err != nil {
		handleAssistantSkillError(w, r, err, "failed to delete assistant skill")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListVersions handles GET /api/v1/assistant-skills/{skillId}/versions.
func (h *AssistantSkillHandler) ListVersions(w http.ResponseWriter, r *http.Request) {
	id, ok := skillID(w, r)
	if !ok {
		return
	}
	vs, err := h.skills.ListVersions(r.Context(), model.AuthInfoFromContext(r.Context()), id)
	if err != nil {
		handleAssistantSkillError(w, r, err, "failed to list assistant skill versions")
		return
	}
	out := make([]assistantSkillVersionResponse, len(vs))
	for i := range vs {
		vs[i].Body = ""
		out[i] = toAssistantSkillVersionResponse(&vs[i])
	}
	writeData(w, http.StatusOK, out)
}

// GetVersion handles GET /api/v1/assistant-skills/{skillId}/versions/{version}.
func (h *AssistantSkillHandler) GetVersion(w http.ResponseWriter, r *http.Request) {
	id, version, ok := skillVersionParams(w, r)
	if !ok {
		return
	}
	v, err := h.skills.GetVersion(r.Context(), model.AuthInfoFromContext(r.Context()), id, version)
	if err != nil {
		handleAssistantSkillError(w, r, err, "failed to get assistant skill version")
		return
	}
	writeData(w, http.StatusOK, toAssistantSkillVersionResponse(v))
}

// Restore handles POST /api/v1/assistant-skills/{skillId}/versions/{version}/restore.
func (h *AssistantSkillHandler) Restore(w http.ResponseWriter, r *http.Request) {
	id, version, ok := skillVersionParams(w, r)
	if !ok {
		return
	}
	v, err := h.skills.Restore(r.Context(), model.AuthInfoFromContext(r.Context()), id, version)
	if err != nil {
		handleAssistantSkillError(w, r, err, "failed to restore assistant skill version")
		return
	}
	writeData(w, http.StatusOK, toAssistantSkillResponse(v))
}

// --- helpers ---

func decodeAssistantSkillRequest(w http.ResponseWriter, r *http.Request) (assistantSkillRequest, bool) {
	var req assistantSkillRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return req, false
	}
	return req, true
}

func stringOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func skillID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	return parseUUIDParam(w, r, "skillId", "skillId must be a skill id")
}

func skillVersionParams(w http.ResponseWriter, r *http.Request) (uuid.UUID, int, bool) {
	id, ok := skillID(w, r)
	if !ok {
		return uuid.Nil, 0, false
	}
	version, err := strconv.Atoi(chi.URLParam(r, "version"))
	if err != nil || version < 1 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "version must be a positive number")
		return uuid.Nil, 0, false
	}
	return id, version, true
}

// handleAssistantSkillError maps a skill service error to a response. A
// repository name clash (ErrAlreadyExists) is a conflict like ErrConflict.
func handleAssistantSkillError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
	case errors.Is(err, model.ErrForbidden):
		writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err)
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrConflict), errors.Is(err, model.ErrAlreadyExists):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
