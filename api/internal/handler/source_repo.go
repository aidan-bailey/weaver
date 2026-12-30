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

// SourceRepoHandler handles namespace repository catalog and project
// assignment endpoints.
type SourceRepoHandler struct {
	repos *service.SourceRepoService
}

// NewSourceRepoHandler creates a new SourceRepoHandler.
func NewSourceRepoHandler(repos *service.SourceRepoService) *SourceRepoHandler {
	return &SourceRepoHandler{repos: repos}
}

type createSourceRepoRequest struct {
	URL   string  `json:"url"`
	Name  *string `json:"name,omitempty"`
	Token *string `json:"token,omitempty"`
}

type updateSourceRepoRequest struct {
	Name          *string         `json:"name,omitempty"`
	Token         *string         `json:"token,omitempty"`
	LoomWorkspace json.RawMessage `json:"loom_workspace,omitempty"`
	// CodeIntelligence is a system administrator's switch; absent leaves it.
	CodeIntelligence *bool `json:"code_intelligence,omitempty"`
	// CodeGraph is a system administrator's switch; absent leaves it.
	CodeGraph *bool `json:"code_graph,omitempty"`
}

type sourceRepoIDRequest struct {
	RepositoryID string `json:"repository_id"`
}

// sourceRepoResponse is the API shape of a repository. The token is never
// included, only has_token.
type sourceRepoResponse struct {
	ID            uuid.UUID  `json:"id"`
	NamespaceID   uuid.UUID  `json:"namespace_id"`
	Name          string     `json:"name"`
	URL           string     `json:"url"`
	Provider      string     `json:"provider"`
	HasToken      bool       `json:"has_token"`
	Auth          string     `json:"auth,omitempty"` // "token", "app" or "none"; omitted where not computed
	FullName      *string    `json:"full_name"`
	Description   *string    `json:"description"`
	DefaultBranch *string    `json:"default_branch"`
	Visibility    *string    `json:"visibility"`
	Archived      *bool      `json:"archived"`
	Stars         *int       `json:"stars"`
	SyncStatus    string     `json:"sync_status"`
	SyncError     *string    `json:"sync_error"`
	LastSyncedAt  *time.Time `json:"last_synced_at"`
	LoomWorkspace *string    `json:"loom_workspace"`
	// CodeIntelligence says the repository's mirror is served to the code
	// intelligence service; false by default.
	CodeIntelligence bool `json:"code_intelligence"`
	// CodeGraph says a code graph is built of the repository; false by default.
	CodeGraph bool `json:"code_graph"`
	// Mirror is set on catalog and project responses and left out of work
	// item responses; status "none" means no project links the repository.
	Mirror *mirrorResponse `json:"mirror,omitempty"`
	// CloneURL is Weaver's git URL for the repository's copy; null where
	// hosting is off or the response is not annotated.
	CloneURL  *string   `json:"clone_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// mirrorResponse is the API shape of Weaver's copy of a repository (its mirror).
type mirrorResponse struct {
	Status        string     `json:"status"` // none, pending, syncing, ok or error
	Error         *string    `json:"error"`  // an error key, translated as errors.<key>
	DefaultBranch *string    `json:"default_branch"`
	HeadSHA       *string    `json:"head_sha"`
	BranchCount   *int       `json:"branch_count"`
	SizeBytes     *int64     `json:"size_bytes"`
	LastSyncedAt  *time.Time `json:"last_synced_at"`
	LastAttemptAt *time.Time `json:"last_attempt_at"`
}

func toMirrorResponse(m *model.SourceRepoMirror) *mirrorResponse {
	if m == nil {
		return nil
	}
	return &mirrorResponse{
		Status: m.Status, Error: m.ErrorKey, DefaultBranch: m.DefaultBranch, HeadSHA: m.HeadSHA,
		BranchCount: m.BranchCount, SizeBytes: m.SizeBytes,
		LastSyncedAt: utcPtr(m.LastSyncedAt), LastAttemptAt: utcPtr(m.LastAttemptAt),
	}
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func toSourceRepoResponse(r *model.SourceRepo) sourceRepoResponse {
	resp := sourceRepoResponse{
		ID:               r.ID,
		NamespaceID:      r.NamespaceID,
		Name:             r.Name,
		URL:              r.URL,
		Provider:         r.Provider,
		HasToken:         r.HasToken(),
		Auth:             r.AuthSource,
		FullName:         r.FullName,
		Description:      r.Description,
		DefaultBranch:    r.DefaultBranch,
		Visibility:       r.Visibility,
		Archived:         r.Archived,
		Stars:            r.Stars,
		SyncStatus:       r.SyncStatus,
		SyncError:        r.SyncError,
		LoomWorkspace:    r.LoomWorkspace,
		CodeIntelligence: r.CodeIntelligence,
		CodeGraph:        r.CodeGraph,
		Mirror:           toMirrorResponse(r.Mirror),
		CloneURL:         r.CloneURL,
		CreatedAt:        r.CreatedAt.UTC(),
		UpdatedAt:        r.UpdatedAt.UTC(),
	}
	if r.LastSyncedAt != nil {
		t := r.LastSyncedAt.UTC()
		resp.LastSyncedAt = &t
	}
	return resp
}

func toSourceRepoResponses(repos []model.SourceRepo) []sourceRepoResponse {
	resp := make([]sourceRepoResponse, len(repos))
	for i := range repos {
		resp[i] = toSourceRepoResponse(&repos[i])
	}
	return resp
}

// ListNamespace handles GET /api/v1/namespaces/{slug}/repositories
func (h *SourceRepoHandler) ListNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	includeArchived := r.URL.Query().Get("include_archived") == "true"
	repos, err := h.repos.ListNamespaceRepos(r.Context(), info, chi.URLParam(r, "slug"), includeArchived)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list source repositories")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponses(repos))
}

// CreateNamespace handles POST /api/v1/namespaces/{slug}/repositories
func (h *SourceRepoHandler) CreateNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	var req createSourceRepoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	repo, err := h.repos.CreateNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), service.CreateSourceRepoInput{
		URL: req.URL, Name: req.Name, Token: req.Token,
	})
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to create source repository")
		return
	}
	writeData(w, http.StatusCreated, toSourceRepoResponse(repo))
}

// GetNamespace handles GET /api/v1/namespaces/{slug}/repositories/{repoId}
func (h *SourceRepoHandler) GetNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	repo, err := h.repos.GetNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to get source repository")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponse(repo))
}

// UpdateNamespace handles PATCH /api/v1/namespaces/{slug}/repositories/{repoId}
func (h *SourceRepoHandler) UpdateNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	var req updateSourceRepoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	input := service.UpdateSourceRepoInput{Name: req.Name, Token: req.Token, CodeIntelligence: req.CodeIntelligence, CodeGraph: req.CodeGraph}
	if req.LoomWorkspace != nil {
		input.LoomWorkspaceSet = true
		if string(req.LoomWorkspace) != "null" {
			ws, ok := unmarshalField[string](w, req.LoomWorkspace, "loom_workspace")
			if !ok {
				return
			}
			input.LoomWorkspace = &ws
		}
	}
	repo, err := h.repos.UpdateNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID, input)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to update source repository")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponse(repo))
}

// DeleteNamespace handles DELETE /api/v1/namespaces/{slug}/repositories/{repoId}
func (h *SourceRepoHandler) DeleteNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	if err := h.repos.DeleteNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID); err != nil {
		handleSourceRepoError(w, r, err, "failed to delete source repository")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SyncNamespace handles POST /api/v1/namespaces/{slug}/repositories/{repoId}/sync
func (h *SourceRepoHandler) SyncNamespace(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	if err := h.repos.SyncNamespaceRepo(r.Context(), info, chi.URLParam(r, "slug"), repoID); err != nil {
		handleSourceRepoError(w, r, err, "failed to queue source repository sync")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// ListProject handles GET /api/v1/{namespace}/projects/{projectKey}/repositories
func (h *SourceRepoHandler) ListProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repos, err := h.repos.ListProjectRepos(r.Context(), info, chi.URLParam(r, "projectKey"))
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list project repositories")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponses(repos))
}

// ListAvailableProject handles GET /api/v1/{namespace}/projects/{projectKey}/repositories/available
func (h *SourceRepoHandler) ListAvailableProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repos, err := h.repos.ListAvailableProjectRepos(r.Context(), info, chi.URLParam(r, "projectKey"))
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list available repositories")
		return
	}
	writeData(w, http.StatusOK, toSourceRepoResponses(repos))
}

// AssignProject handles POST /api/v1/{namespace}/projects/{projectKey}/repositories
func (h *SourceRepoHandler) AssignProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := decodeRepositoryID(w, r)
	if !ok {
		return
	}
	repo, created, err := h.repos.AssignProjectRepo(r.Context(), info, chi.URLParam(r, "projectKey"), repoID)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to assign repository to project")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeData(w, status, toSourceRepoResponse(repo))
}

// UnassignProject handles DELETE /api/v1/{namespace}/projects/{projectKey}/repositories/{repoId}
func (h *SourceRepoHandler) UnassignProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	if err := h.repos.UnassignProjectRepo(r.Context(), info, chi.URLParam(r, "projectKey"), repoID); err != nil {
		handleSourceRepoError(w, r, err, "failed to unassign repository from project")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setHomeRepoRequest is the body of SetProjectHome. A missing or null
// source_repository_id clears the home repository.
type setHomeRepoRequest struct {
	SourceRepositoryID *string `json:"source_repository_id"`
}

// SetProjectHome handles PUT /api/v1/{namespace}/projects/{projectKey}/home-repository
func (h *SourceRepoHandler) SetProjectHome(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	var req setHomeRepoRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	var repoID *uuid.UUID
	if req.SourceRepositoryID != nil {
		id, ok := parseOptionalUUID(w, req.SourceRepositoryID, "invalid source_repository_id")
		if !ok {
			return
		}
		repoID = &id
	}
	project, err := h.repos.SetProjectHomeRepo(r.Context(), info, chi.URLParam(r, "projectKey"), repoID)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to set project home repository")
		return
	}
	writeData(w, http.StatusOK, toProjectResponse(project))
}

// decodeRepositoryID reads {"repository_id": "<uuid>"} from the body.
func decodeRepositoryID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	var req sourceRepoIDRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return uuid.Nil, false
	}
	id, err := uuid.Parse(req.RepositoryID)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid repository_id")
		return uuid.Nil, false
	}
	return id, true
}

func handleSourceRepoError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "repository not found")
	case errors.Is(err, model.ErrForbidden):
		if key, _ := model.ErrorKey(err); key != "" {
			writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err)
			return
		}
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrAlreadyExists), errors.Is(err, model.ErrConflict):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	case errors.Is(err, model.ErrUnprocessable):
		writeErrorFromService(w, http.StatusUnprocessableEntity, CodeValidationError, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
