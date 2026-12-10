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

// LabelHandler serves the label collections of the four scopes, the labels
// that reach an item, and the by-ID routes (edit, delete).
type LabelHandler struct {
	labels *service.LabelService
}

// NewLabelHandler creates a new LabelHandler.
func NewLabelHandler(s *service.LabelService) *LabelHandler {
	return &LabelHandler{labels: s}
}

// ScopeRoutes returns the collection routes of one scope, to mount at
// .../labels. The namespace and repository scopes read the chi params {slug}
// and {repoId} from the enclosing path, the project scope {projectKey} (its
// namespace is the one middleware.Namespace put in the context).
func (h *LabelHandler) ScopeRoutes(scope string) func(chi.Router) {
	return func(r chi.Router) {
		r.Get("/", h.list(scope))
		r.Post("/", h.create(scope))
	}
}

// Routes registers the by-ID routes on a router mounted at /labels.
func (h *LabelHandler) Routes(r chi.Router) {
	r.Patch("/{labelId}", h.Update)
	r.Delete("/{labelId}", h.Delete)
}

// --- DTOs ---

// labelRequest is a label's text. Create takes a name and a colour; Update
// keeps a field that is omitted.
type labelRequest struct {
	Name        *string `json:"name"`
	Color       *string `json:"color"`
	Description *string `json:"description"`
}

type labelResponse struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Color          string     `json:"color"`
	Description    string     `json:"description"`
	Scope          string     `json:"scope"`
	Namespace      string     `json:"namespace,omitempty"`
	ProjectKey     string     `json:"project_key,omitempty"`
	RepositoryID   *uuid.UUID `json:"repository_id,omitempty"`
	RepositoryName string     `json:"repository_name,omitempty"`
	ItemCount      int        `json:"item_count"`
	CanManage      bool       `json:"can_manage"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

func toLabelResponse(v service.LabelView) labelResponse {
	l := v.Label
	resp := labelResponse{
		ID: l.ID, Name: l.Name, Color: l.Color, Description: l.Description, Scope: l.Scope,
		ItemCount: l.ItemCount, CanManage: v.CanManage, CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
	}
	switch l.Scope {
	case model.LabelScopeNamespace:
		resp.Namespace = l.NamespaceSlug
	case model.LabelScopeProject:
		resp.ProjectKey = l.ProjectKey
	case model.LabelScopeRepository:
		resp.RepositoryID, resp.RepositoryName = l.RepositoryID, l.RepositoryName
	}
	return resp
}

func toLabelResponses(views []service.LabelView) []labelResponse {
	out := make([]labelResponse, len(views))
	for i, v := range views {
		out[i] = toLabelResponse(v)
	}
	return out
}

// --- handlers ---

// scopeRef reads a collection route's scope from the URL. It reports false,
// after writing the response, for a repository id that is not one.
func (h *LabelHandler) scopeRef(w http.ResponseWriter, r *http.Request, scope string) (service.LabelScopeRef, bool) {
	ref := service.LabelScopeRef{
		Scope:      scope,
		Namespace:  chi.URLParam(r, "slug"),
		ProjectKey: chi.URLParam(r, "projectKey"),
	}
	if scope == model.LabelScopeRepository {
		id, ok := parseUUIDParam(w, r, "repoId", "repoId must be a repository id")
		if !ok {
			return ref, false
		}
		ref.RepositoryID = id
	}
	return ref, true
}

// caller returns the authenticated caller, or writes a 401.
func (h *LabelHandler) caller(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, bool) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return nil, false
	}
	return info, true
}

func (h *LabelHandler) list(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ok := h.caller(w, r)
		if !ok {
			return
		}
		ref, ok := h.scopeRef(w, r, scope)
		if !ok {
			return
		}
		views, err := h.labels.List(r.Context(), info, ref)
		if err != nil {
			handleLabelError(w, r, err, "failed to list labels")
			return
		}
		writeData(w, http.StatusOK, toLabelResponses(views))
	}
}

// ListForItem handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/labels:
// the labels the item may carry.
func (h *LabelHandler) ListForItem(w http.ResponseWriter, r *http.Request) {
	info, ok := h.caller(w, r)
	if !ok {
		return
	}
	number, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	views, err := h.labels.List(r.Context(), info, service.LabelScopeRef{
		Scope: model.LabelScopeProject, ProjectKey: chi.URLParam(r, "projectKey"), ItemNumber: number,
	})
	if err != nil {
		handleLabelError(w, r, err, "failed to list the labels of a work item")
		return
	}
	writeData(w, http.StatusOK, toLabelResponses(views))
}

func (h *LabelHandler) create(scope string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		info, ok := h.caller(w, r)
		if !ok {
			return
		}
		ref, ok := h.scopeRef(w, r, scope)
		if !ok {
			return
		}
		req, ok := decodeLabelRequest(w, r)
		if !ok {
			return
		}
		v, err := h.labels.Create(r.Context(), info, ref, service.LabelInput{
			Name: stringOrEmpty(req.Name), Color: stringOrEmpty(req.Color), Description: stringOrEmpty(req.Description),
		})
		if err != nil {
			handleLabelError(w, r, err, "failed to create label")
			return
		}
		writeData(w, http.StatusCreated, toLabelResponse(*v))
	}
}

// Update handles PATCH /api/v1/labels/{labelId}.
func (h *LabelHandler) Update(w http.ResponseWriter, r *http.Request) {
	info, ok := h.caller(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "labelId", "labelId must be a label id")
	if !ok {
		return
	}
	req, ok := decodeLabelRequest(w, r)
	if !ok {
		return
	}
	v, err := h.labels.Update(r.Context(), info, id, service.LabelPatch{Name: req.Name, Color: req.Color, Description: req.Description})
	if err != nil {
		handleLabelError(w, r, err, "failed to update label")
		return
	}
	writeData(w, http.StatusOK, toLabelResponse(*v))
}

// Delete handles DELETE /api/v1/labels/{labelId}.
func (h *LabelHandler) Delete(w http.ResponseWriter, r *http.Request) {
	info, ok := h.caller(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "labelId", "labelId must be a label id")
	if !ok {
		return
	}
	if err := h.labels.Delete(r.Context(), info, id); err != nil {
		handleLabelError(w, r, err, "failed to delete label")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- helpers ---

func decodeLabelRequest(w http.ResponseWriter, r *http.Request) (labelRequest, bool) {
	var req labelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return req, false
	}
	return req, true
}

// handleLabelError maps a label service error to a response. A name the
// duplicate rule refuses (ErrAlreadyExists) is a conflict like ErrConflict.
func handleLabelError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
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
