package handler

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type itemSourceRepoResponse struct {
	sourceRepoResponse
	Assigned bool      `json:"assigned"`
	LinkedBy uuid.UUID `json:"linked_by"`
	LinkedAt time.Time `json:"linked_at"`
}

func toItemSourceRepoResponse(l *model.WorkItemSourceRepo) itemSourceRepoResponse {
	return itemSourceRepoResponse{
		sourceRepoResponse: toSourceRepoResponse(&l.SourceRepo),
		Assigned:           l.Assigned,
		LinkedBy:           l.LinkedBy,
		LinkedAt:           l.LinkedAt.UTC(),
	}
}

func parseItemNumber(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(chi.URLParam(r, "itemNumber"))
	if err != nil || n <= 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid item number")
		return 0, false
	}
	return n, true
}

// ListRepositories handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/repositories
func (h *WorkItemHandler) ListRepositories(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	links, err := h.items.ListItemRepos(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to list work item repositories")
		return
	}
	resp := make([]itemSourceRepoResponse, len(links))
	for i := range links {
		resp[i] = toItemSourceRepoResponse(&links[i])
	}
	writeData(w, http.StatusOK, resp)
}

// LinkRepository handles POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/repositories
func (h *WorkItemHandler) LinkRepository(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	repoID, ok := decodeRepositoryID(w, r)
	if !ok {
		return
	}
	link, created, err := h.items.LinkItemRepo(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, repoID)
	if err != nil {
		handleSourceRepoError(w, r, err, "failed to link repository")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeData(w, status, toItemSourceRepoResponse(link))
}

// UnlinkRepository handles DELETE /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/repositories/{repoId}
func (h *WorkItemHandler) UnlinkRepository(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	if err := h.items.UnlinkItemRepo(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, repoID); err != nil {
		handleSourceRepoError(w, r, err, "failed to unlink repository")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
