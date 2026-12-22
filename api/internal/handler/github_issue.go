package handler

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// GitHubIssueHandler serves a project's copy of its GitHub repositories'
// issues.
type GitHubIssueHandler struct {
	issues *service.GitHubIssueService
}

// NewGitHubIssueHandler creates a new GitHubIssueHandler.
func NewGitHubIssueHandler(issues *service.GitHubIssueService) *GitHubIssueHandler {
	return &GitHubIssueHandler{issues: issues}
}

// githubIssueRepoResponse is the part of a repository an issue response
// shows. It is built field by field: model.SourceRepo carries the encrypted
// access token and must never be encoded itself.
type githubIssueRepoResponse struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	FullName *string   `json:"full_name"`
}

func toGitHubIssueRepoResponse(r *model.SourceRepo) githubIssueRepoResponse {
	return githubIssueRepoResponse{ID: r.ID, Name: r.Name, FullName: r.FullName}
}

type githubIssueResponse struct {
	ID           uuid.UUID               `json:"id"`
	Repository   githubIssueRepoResponse `json:"repository"`
	Number       int                     `json:"number"`
	Title        string                  `json:"title"`
	State        string                  `json:"state"`
	StateReason  *string                 `json:"state_reason"`
	Author       model.GitHubIssueUser   `json:"author"`
	Labels       []model.GitHubLabel     `json:"labels"`
	Assignees    []model.GitHubIssueUser `json:"assignees"`
	Milestone    *string                 `json:"milestone"`
	CommentCount int                     `json:"comment_count"`
	HTMLURL      string                  `json:"html_url"`
	CreatedAt    time.Time               `json:"created_at"`
	UpdatedAt    time.Time               `json:"updated_at"`
	ClosedAt     *time.Time              `json:"closed_at"`
	// How far the project's linked items are, and those items.
	Work  string                    `json:"work"`
	Items []githubIssueItemResponse `json:"items"`
}

// githubIssueItemResponse is a work item linked to an issue.
type githubIssueItemResponse struct {
	DisplayID      string `json:"display_id"`
	ItemNumber     int    `json:"item_number"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	StatusCategory string `json:"status_category"`
}

type githubIssueDetailResponse struct {
	githubIssueResponse
	Body     string                       `json:"body"`
	Comments []githubIssueCommentResponse `json:"comments"`
}

type githubIssueCommentResponse struct {
	ID        uuid.UUID             `json:"id"`
	Author    model.GitHubIssueUser `json:"author"`
	Body      string                `json:"body"`
	HTMLURL   string                `json:"html_url"`
	CreatedAt time.Time             `json:"created_at"`
	UpdatedAt time.Time             `json:"updated_at"`
}

type githubIssueSyncResponse struct {
	Status       string     `json:"status"`
	Error        *string    `json:"error"` // an error key, translated as errors.<key>
	LastSyncedAt *time.Time `json:"last_synced_at"`
	CaughtUp     bool       `json:"caught_up"`
}

type githubIssueSummaryRepoResponse struct {
	githubIssueRepoResponse
	Sync githubIssueSyncResponse `json:"sync"`
}

func toGitHubIssueResponse(i *model.GitHubIssue, repo *model.SourceRepo) githubIssueResponse {
	labels := i.Labels
	if labels == nil {
		labels = []model.GitHubLabel{}
	}
	assignees := i.Assignees
	if assignees == nil {
		assignees = []model.GitHubIssueUser{}
	}
	items := make([]githubIssueItemResponse, len(i.Items))
	for n, item := range i.Items {
		items[n] = githubIssueItemResponse{
			DisplayID: item.DisplayID, ItemNumber: item.ItemNumber, Title: item.Title,
			Status: item.Status, StatusCategory: item.Category,
		}
	}
	return githubIssueResponse{
		Work: i.Work, Items: items,
		ID: i.ID, Repository: toGitHubIssueRepoResponse(repo), Number: i.Number, Title: i.Title,
		State: i.State, StateReason: i.StateReason, Author: i.Author, Labels: labels, Assignees: assignees,
		Milestone: i.MilestoneTitle, CommentCount: i.CommentCount, HTMLURL: i.HTMLURL,
		CreatedAt: i.GitHubCreatedAt.UTC(), UpdatedAt: i.GitHubUpdatedAt.UTC(), ClosedAt: utcPtr(i.ClosedAt),
	}
}

// parseGitHubIssueFilter reads the filters List and Summary share. It writes
// the 400 and returns false when one is invalid.
func parseGitHubIssueFilter(w http.ResponseWriter, r *http.Request) (model.GitHubIssueFilter, bool) {
	q := r.URL.Query()
	f := model.GitHubIssueFilter{
		State:    q.Get("state"),
		Work:     q.Get("work"),
		Label:    q.Get("label"),
		Assignee: q.Get("assignee"),
		Query:    q.Get("q"),
	}
	if v := q.Get("repository"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid repository parameter")
			return f, false
		}
		f.RepositoryID = &id
	}
	return f, true
}

// validIssueNumber reports whether n can be an issue number. The column is a
// 32-bit INTEGER, so a larger number would reach the database as a range error
// instead of a miss.
func validIssueNumber(n int) bool { return n >= 1 && n <= math.MaxInt32 }

// parseIssueNumber reads the {number} URL parameter. It writes the 400 and
// returns false when it is invalid.
func parseIssueNumber(w http.ResponseWriter, r *http.Request) (int, bool) {
	number, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || !validIssueNumber(number) {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid issue number")
		return 0, false
	}
	return number, true
}

// List handles GET /api/v1/{namespace}/projects/{projectKey}/issues
func (h *GitHubIssueHandler) List(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	f, ok := parseGitHubIssueFilter(w, r)
	if !ok {
		return
	}
	var msg string
	f.Cursor, f.Limit, msg = parseCursorLimit(r.URL.Query(), model.MaxGitHubIssuePageLimit)
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}
	page, err := h.issues.List(r.Context(), info, chi.URLParam(r, "projectKey"), f)
	if err != nil {
		handleGitHubIssueError(w, r, err, "failed to list github issues")
		return
	}
	items := make([]githubIssueResponse, len(page.Issues))
	for i := range page.Issues {
		repo := page.Repos[page.Issues[i].SourceRepositoryID]
		items[i] = toGitHubIssueResponse(&page.Issues[i], &repo)
	}
	cursor := "" // the last row's ID, only when more rows follow
	if page.HasMore && len(page.Issues) > 0 {
		cursor = page.Issues[len(page.Issues)-1].ID.String()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]any{"cursor": cursor, "has_more": page.HasMore},
	})
}

// Summary handles GET /api/v1/{namespace}/projects/{projectKey}/issues/summary
func (h *GitHubIssueHandler) Summary(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	f, ok := parseGitHubIssueFilter(w, r)
	if !ok {
		return
	}
	summary, err := h.issues.Summary(r.Context(), info, chi.URLParam(r, "projectKey"), f)
	if err != nil {
		handleGitHubIssueError(w, r, err, "failed to summarize github issues")
		return
	}
	repos := make([]githubIssueSummaryRepoResponse, len(summary.Repositories))
	for i := range summary.Repositories {
		rs := &summary.Repositories[i]
		repos[i] = githubIssueSummaryRepoResponse{
			githubIssueRepoResponse: toGitHubIssueRepoResponse(&rs.Repo),
			Sync: githubIssueSyncResponse{
				Status: rs.Sync.Status, Error: rs.Sync.ErrorKey,
				LastSyncedAt: utcPtr(rs.Sync.LastSyncedAt), CaughtUp: rs.Sync.CaughtUp,
			},
		}
	}
	writeData(w, http.StatusOK, map[string]any{
		"counts": map[string]int{"open": summary.Counts.Open, "closed": summary.Counts.Closed},
		"work_counts": map[string]int{
			"none": summary.WorkCounts.None, "todo": summary.WorkCounts.Todo,
			"in_progress": summary.WorkCounts.InProgress, "done": summary.WorkCounts.Done,
		},
		"repositories": repos,
		"sync_enabled": summary.SyncEnabled,
	})
}

// Filters handles GET /api/v1/{namespace}/projects/{projectKey}/issues/filters
func (h *GitHubIssueHandler) Filters(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	f, ok := parseGitHubIssueFilter(w, r)
	if !ok {
		return
	}
	opts, err := h.issues.FilterOptions(r.Context(), info, chi.URLParam(r, "projectKey"), f.RepositoryID)
	if err != nil {
		handleGitHubIssueError(w, r, err, "failed to list github issue filter options")
		return
	}
	labels := opts.Labels
	if labels == nil {
		labels = []model.GitHubLabel{}
	}
	assignees := opts.Assignees
	if assignees == nil {
		assignees = []model.GitHubIssueUser{}
	}
	writeData(w, http.StatusOK, map[string]any{"labels": labels, "assignees": assignees})
}

// Get handles GET /api/v1/{namespace}/projects/{projectKey}/issues/{repoId}/{number}
func (h *GitHubIssueHandler) Get(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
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
	detail, err := h.issues.Get(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number)
	if err != nil {
		handleGitHubIssueError(w, r, err, "failed to get github issue")
		return
	}
	comments := make([]githubIssueCommentResponse, len(detail.Comments))
	for i, c := range detail.Comments {
		comments[i] = githubIssueCommentResponse{
			ID: c.ID, Author: c.Author, Body: c.Body, HTMLURL: c.HTMLURL,
			CreatedAt: c.GitHubCreatedAt.UTC(), UpdatedAt: c.GitHubUpdatedAt.UTC(),
		}
	}
	writeData(w, http.StatusOK, githubIssueDetailResponse{
		githubIssueResponse: toGitHubIssueResponse(&detail.Issue, &detail.Repo),
		Body:                detail.Issue.Body,
		Comments:            comments,
	})
}

// Sync handles POST /api/v1/{namespace}/projects/{projectKey}/issues/sync
func (h *GitHubIssueHandler) Sync(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	n, err := h.issues.RequestSync(r.Context(), info, chi.URLParam(r, "projectKey"))
	if err != nil {
		handleGitHubIssueError(w, r, err, "failed to request github issue sync")
		return
	}
	writeData(w, http.StatusAccepted, map[string]int64{"requested": n})
}

func handleGitHubIssueError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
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
