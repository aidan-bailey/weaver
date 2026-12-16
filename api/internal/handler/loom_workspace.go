package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// LoomWorkspaceService is the part of *service.LoomWorkspaceService the
// handler calls.
type LoomWorkspaceService interface {
	State(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*service.LoomRepoState, error)
	RequestSetup(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*service.LoomRepoState, error)
	MoveOrigin(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID, target string) (*service.LoomRepoState, error)
}

// LoomWorkspaceHandler serves a repository's loom workspace: what it is
// cloned from, its set-up, and the origin move.
type LoomWorkspaceHandler struct {
	svc LoomWorkspaceService
}

// NewLoomWorkspaceHandler creates a LoomWorkspaceHandler.
func NewLoomWorkspaceHandler(svc LoomWorkspaceService) *LoomWorkspaceHandler {
	return &LoomWorkspaceHandler{svc: svc}
}

// loomSetupResponse is a pending, cloning or failed set-up; every key is
// always present, null when no set-up is wanted.
type loomSetupResponse struct {
	State  *string    `json:"state"`
	Error  *string    `json:"error"`
	Detail *string    `json:"detail"`
	At     *time.Time `json:"at"`
}

// loomRepoResponse is a repository's loom state. Workspace and Origin are
// null with no workspace.
type loomRepoResponse struct {
	Workspace *string           `json:"workspace"`
	Origin    *string           `json:"origin"`
	Setup     loomSetupResponse `json:"setup"`
	Warning   string            `json:"warning"`
}

func toLoomRepoResponse(s *service.LoomRepoState) loomRepoResponse {
	return loomRepoResponse{
		Workspace: s.Workspace,
		Origin:    s.Origin,
		Setup: loomSetupResponse{
			State: s.Setup.State, Error: s.Setup.Error, Detail: s.Setup.Detail, At: utcPtr(s.Setup.At),
		},
		Warning: s.Warning,
	}
}

// State handles GET /api/v1/namespaces/{slug}/repositories/{repoId}/loom
func (h *LoomWorkspaceHandler) State(w http.ResponseWriter, r *http.Request) {
	h.serve(w, r, "failed to read the repository's loom state", func(info *model.AuthInfo, repoID uuid.UUID) (*service.LoomRepoState, error) {
		return h.svc.State(r.Context(), info, chi.URLParam(r, "slug"), repoID)
	})
}

// Setup handles POST /api/v1/namespaces/{slug}/repositories/{repoId}/loom/setup
func (h *LoomWorkspaceHandler) Setup(w http.ResponseWriter, r *http.Request) {
	h.serve(w, r, "failed to request the repository's loom set-up", func(info *model.AuthInfo, repoID uuid.UUID) (*service.LoomRepoState, error) {
		return h.svc.RequestSetup(r.Context(), info, chi.URLParam(r, "slug"), repoID)
	})
}

type moveLoomOriginRequest struct {
	// Target is decoded loosely: a missing or non-string value reaches the
	// service as "", and the service's own check refuses it.
	Target any `json:"target"`
}

// MoveOrigin handles PUT /api/v1/namespaces/{slug}/repositories/{repoId}/loom/origin
func (h *LoomWorkspaceHandler) MoveOrigin(w http.ResponseWriter, r *http.Request) {
	var req moveLoomOriginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	target, _ := req.Target.(string)
	h.serve(w, r, "failed to move the repository's loom origin", func(info *model.AuthInfo, repoID uuid.UUID) (*service.LoomRepoState, error) {
		return h.svc.MoveOrigin(r.Context(), info, chi.URLParam(r, "slug"), repoID, target)
	})
}

// serve checks the caller and the repository ID, runs call and writes the
// state it returns.
func (h *LoomWorkspaceHandler) serve(w http.ResponseWriter, r *http.Request, logMsg string, call func(*model.AuthInfo, uuid.UUID) (*service.LoomRepoState, error)) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	state, err := call(info, repoID)
	if err != nil {
		handleAgentSessionError(w, r, err, logMsg)
		return
	}
	writeData(w, http.StatusOK, toLoomRepoResponse(state))
}
