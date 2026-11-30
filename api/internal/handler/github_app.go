package handler

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// GitHubAppHandler serves the GitHub App admin endpoints and the namespace
// endpoints behind the repository picker.
type GitHubAppHandler struct {
	svc *service.GitHubAppService
}

// NewGitHubAppHandler creates a GitHubAppHandler.
func NewGitHubAppHandler(svc *service.GitHubAppService) *GitHubAppHandler {
	return &GitHubAppHandler{svc: svc}
}

// AdminGet handles GET /api/v1/admin/github-app
func (h *GitHubAppHandler) AdminGet(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	view, err := h.svc.AdminView(r.Context(), info)
	if err != nil {
		handleGitHubAppError(w, r, err, "failed to load github app")
		return
	}
	writeData(w, http.StatusOK, view)
}

// AdminReconcile handles POST /api/v1/admin/github-app/installations/reconcile
func (h *GitHubAppHandler) AdminReconcile(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	view, err := h.svc.AdminReconcile(r.Context(), info)
	if err != nil {
		handleGitHubAppError(w, r, err, "failed to reconcile github app installations")
		return
	}
	writeData(w, http.StatusOK, view)
}

// AdminGrant handles PUT /api/v1/admin/github-app/installations/{installationId}/namespaces/{slug}
func (h *GitHubAppHandler) AdminGrant(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	id, ok := parseInstallationID(w, r)
	if !ok {
		return
	}
	if err := h.svc.Grant(r.Context(), info, id, chi.URLParam(r, "slug")); err != nil {
		handleGitHubAppError(w, r, err, "failed to grant github app installation")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AdminRevoke handles DELETE /api/v1/admin/github-app/installations/{installationId}/namespaces/{slug}
func (h *GitHubAppHandler) AdminRevoke(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	id, ok := parseInstallationID(w, r)
	if !ok {
		return
	}
	if err := h.svc.Revoke(r.Context(), info, id, chi.URLParam(r, "slug")); err != nil {
		handleGitHubAppError(w, r, err, "failed to revoke github app installation")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListNamespaceInstallations handles GET /api/v1/namespaces/{slug}/github-installations
func (h *GitHubAppHandler) ListNamespaceInstallations(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	insts, err := h.svc.ListNamespaceInstallations(r.Context(), info, chi.URLParam(r, "slug"))
	if err != nil {
		handleGitHubAppError(w, r, err, "failed to list namespace github installations")
		return
	}
	writeData(w, http.StatusOK, insts)
}

// ListInstallationRepos handles GET /api/v1/namespaces/{slug}/github-installations/{installationId}/repositories
func (h *GitHubAppHandler) ListInstallationRepos(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	id, ok := parseInstallationID(w, r)
	if !ok {
		return
	}
	list, err := h.svc.ListInstallationRepos(r.Context(), info, chi.URLParam(r, "slug"), id)
	if err != nil {
		handleGitHubAppError(w, r, err, "failed to list installation repositories")
		return
	}
	writeData(w, http.StatusOK, list)
}

func parseInstallationID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	return parseUUIDParam(w, r, "installationId", "invalid installation id")
}

func handleGitHubAppError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, model.ErrForbidden):
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
