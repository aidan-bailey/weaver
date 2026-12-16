package handler

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// maxCIRunID is the largest run ID the API takes: JavaScript's largest safe
// integer, so a client that reads a run ID as a JSON number keeps it exact.
const maxCIRunID = 1<<53 - 1

// GitHubCIHandler serves the copy of GitHub Actions runs across the
// repositories the caller's projects use.
type GitHubCIHandler struct {
	ci *service.GitHubCIService
}

// NewGitHubCIHandler creates a new GitHubCIHandler.
func NewGitHubCIHandler(ci *service.GitHubCIService) *GitHubCIHandler {
	return &GitHubCIHandler{ci: ci}
}

// ciRepoResponse is the part of a repository a CI response shows. It is built
// field by field: model.SourceRepo carries the encrypted access token and must
// never be encoded itself.
type ciRepoResponse struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	FullName      *string   `json:"full_name"`
	DefaultBranch *string   `json:"default_branch"`
	NamespaceSlug string    `json:"namespace_slug"`
	NamespaceName string    `json:"namespace_name"`
}

func toCIRepoResponse(c *model.CIRepo) ciRepoResponse {
	return ciRepoResponse{
		ID: c.Repo.ID, Name: c.Repo.Name, FullName: c.Repo.FullName, DefaultBranch: c.Repo.DefaultBranch,
		NamespaceSlug: c.NamespaceSlug, NamespaceName: c.NamespaceName,
	}
}

type ciActorResponse struct {
	Login     string  `json:"login"`
	AvatarURL *string `json:"avatar_url"`
}

// ciRunResponse is a run as the list, the gate and one run's detail show it.
// RunID is an int64 and goes out as a JSON number: GitHub run IDs stay under
// 2^53, which JavaScript reads exactly.
type ciRunResponse struct {
	Repository ciRepoResponse   `json:"repository"`
	RunID      int64            `json:"run_id"`
	Name       string           `json:"name"`
	Title      string           `json:"title"`
	RunNumber  int              `json:"run_number"`
	RunAttempt int              `json:"run_attempt"`
	Event      string           `json:"event"`
	Status     string           `json:"status"`
	Conclusion *string          `json:"conclusion"`
	State      string           `json:"state"`
	HeadBranch *string          `json:"head_branch"`
	HeadSHA    string           `json:"head_sha"`
	Actor      *ciActorResponse `json:"actor"`
	HTMLURL    string           `json:"html_url"`
	CreatedAt  time.Time        `json:"created_at"`
	StartedAt  *time.Time       `json:"started_at"`
	UpdatedAt  time.Time        `json:"updated_at"`
	FailedJobs []string         `json:"failed_jobs"`
	JobsRead   bool             `json:"jobs_read"`
}

func toCIRunResponse(run *model.GitHubCIRun, repo *model.CIRepo) ciRunResponse {
	var actor *ciActorResponse
	if run.ActorLogin != nil {
		actor = &ciActorResponse{Login: *run.ActorLogin, AvatarURL: run.ActorAvatarURL}
	}
	failed := run.FailedJobs
	if failed == nil {
		failed = []string{}
	}
	return ciRunResponse{
		Repository: toCIRepoResponse(repo), RunID: run.RunID, Name: run.Name, Title: run.Title,
		RunNumber: run.RunNumber, RunAttempt: run.RunAttempt, Event: run.Event, Status: run.Status,
		Conclusion: run.Conclusion, State: model.CIState(run.Status, run.Conclusion), HeadBranch: run.HeadBranch,
		HeadSHA: run.HeadSHA, Actor: actor, HTMLURL: run.HTMLURL, CreatedAt: run.GitHubCreatedAt.UTC(),
		StartedAt: utcPtr(run.RunStartedAt), UpdatedAt: run.GitHubUpdatedAt.UTC(), FailedJobs: failed,
		JobsRead: run.JobsReadAt != nil,
	}
}

type ciStepResponse struct {
	Number      int        `json:"number"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Conclusion  *string    `json:"conclusion"`
	State       string     `json:"state"`
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

type ciLogResponse struct {
	State     string  `json:"state"`
	Excerpt   *string `json:"excerpt"`
	Truncated bool    `json:"truncated"`
}

type ciJobResponse struct {
	JobID       int64            `json:"job_id"`
	Name        string           `json:"name"`
	Status      string           `json:"status"`
	Conclusion  *string          `json:"conclusion"`
	State       string           `json:"state"`
	StartedAt   *time.Time       `json:"started_at"`
	CompletedAt *time.Time       `json:"completed_at"`
	HTMLURL     string           `json:"html_url"`
	Steps       []ciStepResponse `json:"steps"`
	Log         ciLogResponse    `json:"log"`
}

func toCIJobResponse(j *model.GitHubCIJob) ciJobResponse {
	steps := make([]ciStepResponse, len(j.Steps))
	for i, s := range j.Steps {
		steps[i] = ciStepResponse{
			Number: s.Number, Name: s.Name, Status: s.Status, Conclusion: s.Conclusion,
			State: model.CIState(s.Status, s.Conclusion), StartedAt: utcPtr(s.StartedAt), CompletedAt: utcPtr(s.CompletedAt),
		}
	}
	return ciJobResponse{
		JobID: j.JobID, Name: j.Name, Status: j.Status, Conclusion: j.Conclusion,
		State: model.CIState(j.Status, j.Conclusion), StartedAt: utcPtr(j.StartedAt), CompletedAt: utcPtr(j.CompletedAt),
		HTMLURL: j.HTMLURL, Steps: steps,
		Log: ciLogResponse{State: j.LogState, Excerpt: j.LogExcerpt, Truncated: j.LogTruncated},
	}
}

type ciRunDetailResponse struct {
	ciRunResponse
	Jobs []ciJobResponse `json:"jobs"`
}

type ciSyncResponse struct {
	Status       string     `json:"status"`
	Error        *string    `json:"error"` // an error key, translated as errors.<key>
	CaughtUp     bool       `json:"caught_up"`
	Anonymous    bool       `json:"anonymous"`
	Active       bool       `json:"active"`
	LastSyncedAt *time.Time `json:"last_synced_at"`
	ChangedAt    *time.Time `json:"changed_at"`
}

type ciSummaryRepoResponse struct {
	Repository ciRepoResponse  `json:"repository"`
	Sync       ciSyncResponse  `json:"sync"`
	Gate       []ciRunResponse `json:"gate"`
}

// parseCIRunID reads a GitHub run ID: a whole number from 1 to maxCIRunID.
func parseCIRunID(v string) (int64, bool) {
	if v == "" || v[0] < '0' || v[0] > '9' { // ParseInt would take a sign
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 || n > maxCIRunID {
		return 0, false
	}
	return n, true
}

// parseCIRunFilter reads the list's filters. It returns a message for the 400
// when one is invalid. The cursor is passed through: the repository decodes it.
func parseCIRunFilter(q url.Values) (model.GitHubCIRunFilter, string) {
	f := model.GitHubCIRunFilter{Branch: q.Get("branch"), State: q.Get("state"), Cursor: q.Get("cursor")}
	switch f.State {
	case "", model.CIStateRunning, model.CIStateFailed, model.CIStateSucceeded, model.CIStateCancelled:
	default:
		return f, "invalid state parameter"
	}
	if v := q.Get("repository"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return f, "invalid repository parameter"
		}
		f.RepositoryID = &id
	}
	ids := splitCSV(q.Get("run_id"))
	if len(ids) > model.MaxCIRunIDFilter {
		return f, "too many run_id values"
	}
	for _, v := range ids {
		id, ok := parseCIRunID(v)
		if !ok {
			return f, "invalid run_id parameter"
		}
		f.RunIDs = append(f.RunIDs, id)
	}
	var msg string
	if f.Limit, msg = parseLimit(q, model.MaxCIRunPageLimit); msg != "" {
		return f, msg
	}
	return f, ""
}

// List handles GET /api/v1/ci-runs
func (h *GitHubCIHandler) List(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	q := r.URL.Query()
	f, msg := parseCIRunFilter(q)
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}
	page, err := h.ci.List(r.Context(), info, parseScopeQuery(q), f)
	if err != nil {
		// Only the repository can judge the opaque cursor, and an unkeyed
		// validation error from it is the cursor's: answer as the other lists do.
		if key, _ := model.ErrorKey(err); f.Cursor != "" && key == "" && errors.Is(err, model.ErrValidation) {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid cursor parameter")
			return
		}
		handleCIError(w, r, err, "failed to list CI runs")
		return
	}
	items := make([]ciRunResponse, len(page.Runs))
	for i := range page.Runs {
		items[i] = toCIRunResponse(&page.Runs[i].Run, &page.Runs[i].Repo)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": items,
		"meta": map[string]any{"cursor": page.Cursor, "has_more": page.Cursor != ""},
	})
}

// Summary handles GET /api/v1/ci-runs/summary
func (h *GitHubCIHandler) Summary(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	q := r.URL.Query()
	var repositoryID *uuid.UUID
	if v := q.Get("repository"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid repository parameter")
			return
		}
		repositoryID = &id
	}
	summary, err := h.ci.Summary(r.Context(), info, parseScopeQuery(q), repositoryID)
	if err != nil {
		handleCIError(w, r, err, "failed to summarize CI")
		return
	}
	repos := make([]ciSummaryRepoResponse, len(summary.Repositories))
	for i := range summary.Repositories {
		rs := &summary.Repositories[i]
		gate := make([]ciRunResponse, len(rs.Gate))
		for j := range rs.Gate {
			gate[j] = toCIRunResponse(&rs.Gate[j], &rs.Repo)
		}
		repos[i] = ciSummaryRepoResponse{
			Repository: toCIRepoResponse(&rs.Repo),
			Sync: ciSyncResponse{
				Status: rs.Sync.Status, Error: rs.Sync.ErrorKey, CaughtUp: rs.Sync.CaughtUp,
				Anonymous: rs.Sync.Anonymous, Active: rs.Sync.Active,
				LastSyncedAt: utcPtr(rs.Sync.LastSyncedAt), ChangedAt: utcPtr(rs.Sync.ChangedAt),
			},
			Gate: gate,
		}
	}
	writeData(w, http.StatusOK, map[string]any{"repositories": repos, "sync_enabled": summary.SyncEnabled})
}

// Get handles GET /api/v1/ci-runs/{repoId}/{runId}
func (h *GitHubCIHandler) Get(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return
	}
	runID, ok := parseCIRunID(chi.URLParam(r, "runId"))
	if !ok {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid run ID")
		return
	}
	detail, err := h.ci.Get(r.Context(), info, repoID, runID)
	if err != nil {
		handleCIError(w, r, err, "failed to get CI run")
		return
	}
	jobs := make([]ciJobResponse, len(detail.Jobs))
	for i := range detail.Jobs {
		jobs[i] = toCIJobResponse(&detail.Jobs[i])
	}
	writeData(w, http.StatusOK, ciRunDetailResponse{
		ciRunResponse: toCIRunResponse(&detail.Run, &detail.Repo),
		Jobs:          jobs,
	})
}

// Sync handles POST /api/v1/ci-runs/sync
func (h *GitHubCIHandler) Sync(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	n, err := h.ci.RequestSync(r.Context(), info, parseScopeQuery(r.URL.Query()))
	if err != nil {
		handleCIError(w, r, err, "failed to request CI sync")
		return
	}
	writeData(w, http.StatusAccepted, map[string]int64{"queued": n})
}

func handleCIError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
