package handler

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// githubIssueRefRequest addresses a copied issue in a request body.
type githubIssueRefRequest struct {
	RepositoryID string `json:"repository_id"`
	Number       int    `json:"number"`
}

// ref parses the address. A non-empty message says what is wrong with it.
func (req githubIssueRefRequest) ref() (model.GitHubIssueRef, string) {
	repoID, err := uuid.Parse(req.RepositoryID)
	if err != nil {
		return model.GitHubIssueRef{}, "invalid repository_id"
	}
	if !validIssueNumber(req.Number) {
		return model.GitHubIssueRef{}, "invalid issue number"
	}
	return model.GitHubIssueRef{RepositoryID: repoID, Number: req.Number}, ""
}

// itemGitHubIssueResponse is a work item's link to an issue. The issue's own
// fields are null, and labels empty, when its repository is not assigned to
// the item's project.
type itemGitHubIssueResponse struct {
	ID          uuid.UUID               `json:"id"`
	Repository  githubIssueRepoResponse `json:"repository"`
	Number      int                     `json:"number"`
	Title       *string                 `json:"title"`
	State       *string                 `json:"state"`
	StateReason *string                 `json:"state_reason"`
	Labels      []model.GitHubLabel     `json:"labels"`
	HTMLURL     *string                 `json:"html_url"`
	UpdatedAt   *time.Time              `json:"updated_at"`
	Assigned    bool                    `json:"assigned"`
	LinkedBy    *uuid.UUID              `json:"linked_by"`
	LinkedAt    time.Time               `json:"linked_at"`
}

func toItemGitHubIssueResponse(l *model.WorkItemGitHubIssue) itemGitHubIssueResponse {
	resp := itemGitHubIssueResponse{
		ID:         l.Issue.ID,
		Repository: githubIssueRepoResponse{ID: l.Issue.SourceRepositoryID, Name: l.RepoName, FullName: l.RepoFullName},
		Number:     l.Issue.Number,
		Labels:     []model.GitHubLabel{},
		Assigned:   l.Assigned,
		LinkedBy:   l.LinkedBy,
		LinkedAt:   l.LinkedAt.UTC(),
	}
	if !l.Assigned {
		return resp
	}
	issue := l.Issue
	updated := issue.GitHubUpdatedAt.UTC()
	resp.Title, resp.State, resp.StateReason = &issue.Title, &issue.State, issue.StateReason
	resp.HTMLURL, resp.UpdatedAt = &issue.HTMLURL, &updated
	if issue.Labels != nil {
		resp.Labels = issue.Labels
	}
	return resp
}

// ListGitHubIssues handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/issues
func (h *WorkItemHandler) ListGitHubIssues(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	links, err := h.items.ListItemIssues(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleGitHubIssueError(w, r, err, "failed to list work item github issues")
		return
	}
	resp := make([]itemGitHubIssueResponse, len(links))
	for i := range links {
		resp[i] = toItemGitHubIssueResponse(&links[i])
	}
	writeData(w, http.StatusOK, resp)
}

// LinkGitHubIssue handles POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/issues
func (h *WorkItemHandler) LinkGitHubIssue(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	var req githubIssueRefRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	ref, msg := req.ref()
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}
	link, created, err := h.items.LinkItemIssue(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, ref)
	if err != nil {
		handleGitHubIssueError(w, r, err, "failed to link github issue")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeData(w, status, toItemGitHubIssueResponse(link))
}

// UnlinkGitHubIssue handles DELETE /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/issues/{repoId}/{number}
func (h *WorkItemHandler) UnlinkGitHubIssue(w http.ResponseWriter, r *http.Request) {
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
	number, ok := parseIssueNumber(w, r)
	if !ok {
		return
	}
	ref := model.GitHubIssueRef{RepositoryID: repoID, Number: number}
	if err := h.items.UnlinkItemIssue(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, ref); err != nil {
		handleGitHubIssueError(w, r, err, "failed to unlink github issue")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
