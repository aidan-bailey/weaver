package handler

import (
	"context"
	"encoding/json"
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

// PullRequestHandler serves a project's pull requests.
type PullRequestHandler struct {
	svc *service.PullRequestService
}

// NewPullRequestHandler creates a PullRequestHandler.
func NewPullRequestHandler(svc *service.PullRequestService) *PullRequestHandler {
	return &PullRequestHandler{svc: svc}
}

// pullRequestRepoResponse is the part of a repository a pull request response
// shows, built field by field: model.SourceRepo carries the encrypted access
// token and must never be encoded itself.
type pullRequestRepoResponse struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	FullName *string   `json:"full_name"`
}

type pullRequestAuthorResponse struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"display_name"`
	AvatarURL   *string   `json:"avatar_url"`
	Kind        string    `json:"kind"`
	AgentIcon   string    `json:"agent_icon,omitempty"`
}

// pullRequestBase is what a pull request row and a pull request page share.
type pullRequestBase struct {
	ID              uuid.UUID                  `json:"id"`
	Repository      pullRequestRepoResponse    `json:"repository"`
	Number          int                        `json:"number"`
	State           string                     `json:"state"`
	Title           string                     `json:"title"`
	Author          *pullRequestAuthorResponse `json:"author"`
	HeadBranch      string                     `json:"head_branch"`
	BaseBranch      string                     `json:"base_branch"`
	OpenedCommit    *string                    `json:"opened_commit"`
	HeadCommit      *string                    `json:"head_commit"`
	MergeBase       *string                    `json:"merge_base"`
	LandedCommit    *string                    `json:"landed_commit"`
	BranchDeletedAt *time.Time                 `json:"branch_deleted_at"`
	ClosedAt        *time.Time                 `json:"closed_at"`
	ClosedBy        *uuid.UUID                 `json:"closed_by"`
	MergedAt        *time.Time                 `json:"merged_at"`
	CreatedAt       time.Time                  `json:"created_at"`
	UpdatedAt       time.Time                  `json:"updated_at"`
	// GitHub is null for a repository that is not GitHub's and while pull
	// requests do not reach GitHub.
	GitHub *pullRequestGitHubResponse `json:"github"`
}

// pullRequestGitHubResponse is a pull request's state on GitHub. Number and
// URL are null until GitHub's pull request exists. Error is the key of the
// failure that last stopped a step. Detail is GitHub's own words about it,
// which only a caller who may write the pull request is sent, and a list row
// never carries.
type pullRequestGitHubResponse struct {
	Number         *int       `json:"number"`
	URL            *string    `json:"url"`
	Head           *string    `json:"head"`
	Mergeable      *bool      `json:"mergeable"`
	MergeableState *string    `json:"mergeable_state"`
	Error          *string    `json:"error"`
	Detail         *string    `json:"detail"`
	SyncedAt       *time.Time `json:"synced_at"`
}

// toPullRequestGitHub is the github block of p, nil when githubOn is false or
// the repository is not GitHub's. A detail of "" is left null.
func toPullRequestGitHub(p *model.PullRequest, githubOn, withDetail bool) *pullRequestGitHubResponse {
	if !githubOn || p.RepositoryProvider != model.SourceRepoProviderGitHub {
		return nil
	}
	g := &pullRequestGitHubResponse{
		Number:         p.GitHubNumber,
		URL:            p.GitHubURL,
		Head:           p.GitHubHead,
		Mergeable:      p.GitHubMergeable,
		MergeableState: p.GitHubMergeableState,
		Error:          p.GitHubErrorKey,
		SyncedAt:       utcPtr(p.GitHubSyncedAt),
	}
	if withDetail && p.GitHubErrorDetail != "" {
		g.Detail = &p.GitHubErrorDetail
	}
	return g
}

// pullRequestRowResponse is a list row: no description, items or session.
type pullRequestRowResponse struct {
	pullRequestBase
	CommentCount int `json:"comment_count"`
}

type pullRequestItemResponse struct {
	ItemNumber  int    `json:"item_number"`
	DisplayID   string `json:"display_id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	SessionItem bool   `json:"session_item"`
}

// pullRequestSessionResponse is the pull request's session. Head is the
// commit loom last reported for it, which can be ahead of the mirror's.
type pullRequestSessionResponse struct {
	ID      uuid.UUID  `json:"id"`
	Title   string     `json:"title"`
	Status  string     `json:"status"`
	EndedAt *time.Time `json:"ended_at"`
	Head    *string    `json:"head"`
}

type pullRequestResponse struct {
	pullRequestBase
	Description string                      `json:"description"`
	Items       []pullRequestItemResponse   `json:"items"`
	Session     *pullRequestSessionResponse `json:"session"`
}

type openablePullRequestRef struct {
	RepositoryID uuid.UUID `json:"repository_id"`
	Number       int       `json:"number"`
}

type openableSessionRepoResponse struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// openableSessionResponse is a session of an item that has a branch and a
// repository, as the Open dialog lists it.
type openableSessionResponse struct {
	ID              uuid.UUID                   `json:"id"`
	Title           string                      `json:"title"`
	Branch          string                      `json:"branch"`
	Repository      openableSessionRepoResponse `json:"repository"`
	CreatedAt       time.Time                   `json:"created_at"`
	EndedAt         *time.Time                  `json:"ended_at"`
	OpenPullRequest *openablePullRequestRef     `json:"open_pull_request"`
}

func toPullRequestBase(p *model.PullRequest, githubOn bool) pullRequestBase {
	b := pullRequestBase{
		ID:              p.ID,
		Repository:      pullRequestRepoResponse{ID: p.RepositoryID, Name: p.RepositoryName, FullName: p.RepositoryFullName},
		Number:          p.Number,
		State:           p.State,
		Title:           p.Title,
		HeadBranch:      p.HeadBranch,
		BaseBranch:      p.BaseBranch,
		OpenedCommit:    p.OpenedCommit,
		HeadCommit:      p.HeadCommit,
		MergeBase:       p.MergeBase,
		LandedCommit:    p.LandedCommit,
		BranchDeletedAt: utcPtr(p.BranchDeletedAt),
		ClosedAt:        utcPtr(p.ClosedAt),
		ClosedBy:        p.ClosedBy,
		MergedAt:        utcPtr(p.MergedAt),
		CreatedAt:       p.CreatedAt.UTC(),
		UpdatedAt:       p.UpdatedAt.UTC(),
		GitHub:          toPullRequestGitHub(p, githubOn, false),
	}
	if p.AuthorID != nil {
		a := &pullRequestAuthorResponse{ID: *p.AuthorID, AvatarURL: avatarURL(p.AuthorAvatarURL, *p.AuthorID, 0),
			Kind: userKind(p.AuthorKind), AgentIcon: p.AuthorAgentIcon}
		if p.AuthorName != nil {
			a.DisplayName = *p.AuthorName
		}
		b.Author = a
	}
	return b
}

func toPullRequestRowResponse(p *model.PullRequest, githubOn bool) pullRequestRowResponse {
	return pullRequestRowResponse{pullRequestBase: toPullRequestBase(p, githubOn), CommentCount: p.CommentCount}
}

func toPullRequestResponse(d *service.PullRequestDetail, githubOn bool) pullRequestResponse {
	items := make([]pullRequestItemResponse, len(d.Items))
	for i, it := range d.Items {
		items[i] = pullRequestItemResponse{
			ItemNumber: it.ItemNumber, DisplayID: it.DisplayID, Title: it.Title, Status: it.Status, SessionItem: it.SessionItem,
		}
	}
	resp := pullRequestResponse{
		pullRequestBase: toPullRequestBase(&d.PullRequest, githubOn),
		Description:     d.Description,
		Items:           items,
	}
	resp.GitHub = toPullRequestGitHub(&d.PullRequest, githubOn, d.MayWrite)
	if s := d.Session; s != nil {
		resp.Session = &pullRequestSessionResponse{
			ID: s.ID, Title: s.Title, Status: s.Status, EndedAt: utcPtr(s.EndedAt), Head: s.HeadCommit,
		}
	}
	return resp
}

func toOpenableSessionResponse(o *service.OpenableSession) openableSessionResponse {
	resp := openableSessionResponse{
		ID:        o.Session.ID,
		Title:     o.Session.Title,
		CreatedAt: o.Session.CreatedAt.UTC(),
		EndedAt:   utcPtr(o.Session.EndedAt),
	}
	if o.Session.Branch != nil {
		resp.Branch = *o.Session.Branch
	}
	if o.Session.SourceRepositoryID != nil {
		resp.Repository = openableSessionRepoResponse{ID: *o.Session.SourceRepositoryID, Name: o.RepositoryName}
	}
	if o.OpenPullRequest != nil {
		resp.OpenPullRequest = &openablePullRequestRef{RepositoryID: o.OpenPullRequest.RepositoryID, Number: o.OpenPullRequest.Number}
	}
	return resp
}

// parsePullRequestRoute reads {repoId} and {number}. It writes the 400 and
// returns false when either is invalid.
func parsePullRequestRoute(w http.ResponseWriter, r *http.Request) (uuid.UUID, int, bool) {
	repoID, ok := parseUUIDParam(w, r, "repoId", "invalid repository ID")
	if !ok {
		return uuid.Nil, 0, false
	}
	// The column is a 32-bit INTEGER, so a larger number would reach the
	// database as a range error instead of a miss.
	number, err := strconv.Atoi(chi.URLParam(r, "number"))
	if err != nil || number < 1 || number > math.MaxInt32 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid pull request number")
		return uuid.Nil, 0, false
	}
	return repoID, number, true
}

// handlePullRequestError maps a service error to its status: a missing
// pull request 404, forbidden 403, validation 400, a conflict 409, an
// unavailable mirror 503 and anything else a logged 500.
func handlePullRequestError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		if key, _ := model.ErrorKey(err); key != "" {
			// A key says what is missing (a commit, a file) to a caller who can already read the pull request.
			writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
			return
		}
		writeError(w, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, model.ErrForbidden):
		if key, _ := model.ErrorKey(err); key != "" {
			// A key says why (an API key may not merge); a bare forbidden stays generic.
			writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err)
			return
		}
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrConflict), errors.Is(err, model.ErrAlreadyExists):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	case errors.Is(err, model.ErrUnavailable):
		if key, _ := model.ErrorKey(err); key != "" {
			if secs := repoCodeRetryAfter(key); secs != "" {
				w.Header().Set("Retry-After", secs)
			}
		}
		log.Ctx(r.Context()).Warn().Err(err).Msg(logMsg)
		writeErrorFromService(w, http.StatusServiceUnavailable, CodeUnavailable, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}

// List handles GET /api/v1/{namespace}/projects/{projectKey}/pull-requests
func (h *PullRequestHandler) List(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	q := r.URL.Query()
	in := service.PullRequestListInput{State: q.Get("state")}
	if v := q.Get("repository"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid repository parameter")
			return
		}
		in.RepositoryID = &id
	}
	var msg string
	in.Cursor, in.Limit, msg = parseCursorLimit(q, model.MaxPullRequestPageLimit)
	if msg != "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, msg)
		return
	}
	page, err := h.svc.List(r.Context(), info, chi.URLParam(r, "projectKey"), in)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to list pull requests")
		return
	}
	rows := make([]pullRequestRowResponse, len(page.PullRequests))
	for i := range page.PullRequests {
		rows[i] = toPullRequestRowResponse(&page.PullRequests[i], h.svc.GitHubEnabled())
	}
	cursor := "" // the last row's ID, only when more rows follow
	if page.HasMore && len(page.PullRequests) > 0 {
		cursor = page.PullRequests[len(page.PullRequests)-1].ID.String()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": rows,
		"meta": map[string]any{"cursor": cursor, "has_more": page.HasMore},
	})
}

type openPullRequestRequest struct {
	SessionID   string `json:"session_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

// Open handles POST /api/v1/{namespace}/projects/{projectKey}/pull-requests
func (h *PullRequestHandler) Open(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	var req openPullRequestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	sessionID, err := uuid.Parse(req.SessionID)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid session_id")
		return
	}
	detail, err := h.svc.Open(r.Context(), info, chi.URLParam(r, "projectKey"), service.OpenPullRequestInput{
		SessionID: sessionID, Title: req.Title, Description: req.Description,
	})
	if err != nil {
		handlePullRequestError(w, r, err, "failed to open pull request")
		return
	}
	writeData(w, http.StatusCreated, toPullRequestResponse(detail, h.svc.GitHubEnabled()))
}

// agentPullRequestResponse is a pull request plus whether it was already open
// and its web URL, "" when the server has no base URL.
type agentPullRequestResponse struct {
	pullRequestResponse
	AlreadyOpen bool   `json:"already_open"`
	URL         string `json:"url"`
	// GitHubURL is the link of the GitHub pull request, null until it exists.
	GitHubURL *string `json:"github_url"`
}

type openAgentPullRequestRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

// OpenForAgentSession handles POST /api/v1/user/agent-pull-request: it opens a
// pull request for the running session the caller's own API key belongs to. It
// answers 201 for a new pull request and 200 when the session already had one
// open.
func (h *PullRequestHandler) OpenForAgentSession(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	// The caller is resolved before the body is read: a caller that is not a
	// live session's key gets the same 404 whatever it sends.
	sess, err := h.svc.AgentSession(r.Context(), info)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to open a pull request for the agent session")
		return
	}
	var req openAgentPullRequestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	res, err := h.svc.OpenForResolvedSession(r.Context(), info, sess, service.AgentPullRequestInput{Title: req.Title, Description: req.Description})
	if err != nil {
		handlePullRequestError(w, r, err, "failed to open a pull request for the agent session")
		return
	}
	status := http.StatusCreated
	if res.AlreadyOpen {
		status = http.StatusOK
	}
	writeData(w, status, agentPullRequestResponse{
		pullRequestResponse: toPullRequestResponse(res.Detail, h.svc.GitHubEnabled()), AlreadyOpen: res.AlreadyOpen, URL: res.URL, GitHubURL: res.Detail.GitHubURL,
	})
}

// Get handles GET /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}
func (h *PullRequestHandler) Get(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	detail, err := h.svc.Get(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to get pull request")
		return
	}
	writeData(w, http.StatusOK, toPullRequestResponse(detail, h.svc.GitHubEnabled()))
}

// pullRequestCompareResponse is a pull request's compare: the repository
// compare's fields, whether the commits were already on the base, and, for a
// merged one, whether the landed commit has reached the mirror's base
// (null when unknown or not merged).
type pullRequestCompareResponse struct {
	repoCodeCompareResponse
	AlreadyInBase bool  `json:"already_in_base"`
	LandedInBase  *bool `json:"landed_in_base"`
}

// Compare handles GET /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/compare
func (h *PullRequestHandler) Compare(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	res, err := h.svc.Compare(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to compare pull request")
		return
	}
	writeData(w, http.StatusOK, pullRequestCompareResponse{
		repoCodeCompareResponse: newRepoCodeCompareResponse(&res.RepoCodeCompare),
		AlreadyInBase:           res.AlreadyInBase,
		LandedInBase:            res.LandedInBase,
	})
}

// ListForItem handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/pull-requests
func (h *PullRequestHandler) ListForItem(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	prs, err := h.svc.ListForItem(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to list an item's pull requests")
		return
	}
	rows := make([]pullRequestRowResponse, len(prs))
	for i := range prs {
		rows[i] = toPullRequestRowResponse(&prs[i], h.svc.GitHubEnabled())
	}
	writeData(w, http.StatusOK, rows)
}

// OpenableSessions handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/pull-requests/sessions
func (h *PullRequestHandler) OpenableSessions(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	sessions, err := h.svc.OpenableSessions(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to list an item's openable sessions")
		return
	}
	out := make([]openableSessionResponse, len(sessions))
	for i := range sessions {
		out[i] = toOpenableSessionResponse(&sessions[i])
	}
	writeData(w, http.StatusOK, out)
}

type updatePullRequestRequest struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
}

// Update handles PATCH /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}
func (h *PullRequestHandler) Update(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	var req updatePullRequestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	detail, err := h.svc.Update(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number,
		service.UpdatePullRequestInput{Title: req.Title, Description: req.Description})
	if err != nil {
		handlePullRequestError(w, r, err, "failed to update pull request")
		return
	}
	writeData(w, http.StatusOK, toPullRequestResponse(detail, h.svc.GitHubEnabled()))
}

// Close handles POST /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/close
func (h *PullRequestHandler) Close(w http.ResponseWriter, r *http.Request) {
	h.changeState(w, r, h.svc.Close, "failed to close pull request")
}

// RetryGitHub handles POST /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/github/retry.
// It clears the pull request's stored GitHub error and asks for a sync, and
// answers 202 with the pull request: the retry itself is the worker's.
func (h *PullRequestHandler) RetryGitHub(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	detail, err := h.svc.RetryGitHub(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to retry a pull request's GitHub step")
		return
	}
	writeData(w, http.StatusAccepted, toPullRequestResponse(detail, h.svc.GitHubEnabled()))
}

// Reopen handles POST /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/reopen
func (h *PullRequestHandler) Reopen(w http.ResponseWriter, r *http.Request) {
	h.changeState(w, r, h.svc.Reopen, "failed to reopen pull request")
}

// mergePullRequestResponse is the pull request after a merge. Land is always
// null: the key stays, from when loom landed merges, so no client breaks on
// its absence. ItemMoves is what the merge did with the
// linked items whose workflow names a merged status; it is an empty array,
// never null, when there were none.
type mergePullRequestResponse struct {
	pullRequestResponse
	Land      json.RawMessage    `json:"land"`
	ItemMoves []itemMoveResponse `json:"item_moves"`
}

// itemMoveResponse is one entry of item_moves. Status is the status's name and
// StatusName its display name in the item's workflow, left out when unknown.
// Reason is "" for a move that was made, else "no_transition", a keyed error's
// key, or "failed".
type itemMoveResponse struct {
	Item       string                  `json:"item"`
	Status     string                  `json:"status"`
	StatusName string                  `json:"status_name,omitempty"`
	Moved      bool                    `json:"moved"`
	Reason     string                  `json:"reason"`
	Warnings   []model.WorkItemWarning `json:"warnings"`
}

func toMergePullRequestResponse(res *service.PullRequestMerge, githubOn bool) mergePullRequestResponse {
	moves := make([]itemMoveResponse, 0, len(res.ItemMoves))
	for _, m := range res.ItemMoves {
		warnings := m.Warnings
		if warnings == nil {
			warnings = []model.WorkItemWarning{}
		}
		moves = append(moves, itemMoveResponse{Item: m.DisplayID, Status: m.Status, StatusName: m.StatusName, Moved: m.Moved, Reason: m.Reason, Warnings: warnings})
	}
	return mergePullRequestResponse{pullRequestResponse: toPullRequestResponse(res.Detail, githubOn), Land: res.Land, ItemMoves: moves}
}

// Merge handles POST /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/merge.
// The body is {"head": "<commit>"}, the head the caller reviewed; it is
// required. The merge is GitHub's, and only a signed-in person may ask for it.
func (h *PullRequestHandler) Merge(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	head, ok := landRequestHead(w, r)
	if !ok {
		return
	}
	if head == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	res, err := h.svc.Merge(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number, head)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to merge pull request")
		return
	}
	writeData(w, http.StatusOK, toMergePullRequestResponse(res, h.svc.GitHubEnabled()))
}

func (h *PullRequestHandler) changeState(
	w http.ResponseWriter, r *http.Request,
	change func(context.Context, *model.AuthInfo, string, uuid.UUID, int) (*service.PullRequestDetail, error),
	logMsg string,
) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	detail, err := change(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number)
	if err != nil {
		handlePullRequestError(w, r, err, logMsg)
		return
	}
	writeData(w, http.StatusOK, toPullRequestResponse(detail, h.svc.GitHubEnabled()))
}

type linkPullRequestItemRequest struct {
	ItemNumber int `json:"item_number"`
}

// LinkItem handles POST /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/items.
// It answers the pull request with 201 for a new link and 200 for one that
// existed.
func (h *PullRequestHandler) LinkItem(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	var req linkPullRequestItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ItemNumber <= 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "item_number must be a positive number")
		return
	}
	projectKey := chi.URLParam(r, "projectKey")
	created, pr, err := h.svc.LinkItem(r.Context(), info, projectKey, repoID, number, req.ItemNumber)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to link an item to a pull request")
		return
	}
	detail, err := h.svc.Get(r.Context(), info, projectKey, repoID, number)
	if err != nil {
		// The link is stored, so the caller is not told it failed: a retry
		// would answer that the item is already linked. It gets the pull
		// request as loaded before the link, with no items and no session:
		// the read that fills them is the one that failed.
		log.Ctx(r.Context()).Warn().Err(err).Str("pull_request_id", pr.ID.String()).
			Msg("link item: could not re-read the pull request after linking")
		detail = &service.PullRequestDetail{PullRequest: *pr, MayWrite: true}
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeData(w, status, toPullRequestResponse(detail, h.svc.GitHubEnabled()))
}

// UnlinkItem handles DELETE /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/items/{itemNumber}
func (h *PullRequestHandler) UnlinkItem(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return
	}
	if err := h.svc.UnlinkItem(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number, itemNumber); err != nil {
		handlePullRequestError(w, r, err, "failed to unlink an item from a pull request")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type pullRequestEventResponse struct {
	ID        uuid.UUID                  `json:"id"`
	EventType string                     `json:"event_type"`
	Actor     *pullRequestAuthorResponse `json:"actor"`
	Metadata  map[string]any             `json:"metadata"`
	CreatedAt time.Time                  `json:"created_at"`
}

func toPullRequestEventResponse(e *model.PullRequestEvent) pullRequestEventResponse {
	resp := pullRequestEventResponse{
		ID: e.ID, EventType: e.EventType, Metadata: e.Metadata, CreatedAt: e.CreatedAt.UTC(),
	}
	if resp.Metadata == nil {
		resp.Metadata = map[string]any{}
	}
	if e.ActorID != nil {
		a := &pullRequestAuthorResponse{ID: *e.ActorID, AvatarURL: avatarURL(e.ActorAvatarURL, *e.ActorID, 0),
			Kind: userKind(e.ActorKind), AgentIcon: e.ActorAgentIcon}
		if e.ActorName != nil {
			a.DisplayName = *e.ActorName
		}
		resp.Actor = a
	}
	return resp
}

// Events handles GET /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/events
func (h *PullRequestHandler) Events(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	repoID, number, ok := parsePullRequestRoute(w, r)
	if !ok {
		return
	}
	events, err := h.svc.ListEvents(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to list pull request events")
		return
	}
	out := make([]pullRequestEventResponse, len(events))
	for i := range events {
		out[i] = toPullRequestEventResponse(&events[i])
	}
	writeData(w, http.StatusOK, out)
}

type pullRequestCommentResponse struct {
	ID        uuid.UUID                  `json:"id"`
	Author    *pullRequestAuthorResponse `json:"author"`
	Body      string                     `json:"body"`
	EditCount int                        `json:"edit_count"`
	CreatedAt time.Time                  `json:"created_at"`
	UpdatedAt time.Time                  `json:"updated_at"`
}

func toPullRequestCommentResponse(c *model.PullRequestComment) pullRequestCommentResponse {
	resp := pullRequestCommentResponse{
		ID: c.ID, Body: c.Body, EditCount: c.EditCount, CreatedAt: c.CreatedAt.UTC(), UpdatedAt: c.UpdatedAt.UTC(),
	}
	if c.AuthorID != nil {
		a := &pullRequestAuthorResponse{ID: *c.AuthorID, AvatarURL: avatarURL(c.AuthorAvatarURL, *c.AuthorID, 0),
			Kind: userKind(c.AuthorKind), AgentIcon: c.AuthorAgentIcon}
		if c.AuthorName != nil {
			a.DisplayName = *c.AuthorName
		}
		resp.Author = a
	}
	return resp
}

type pullRequestCommentRequest struct {
	Body string `json:"body"`
}

// commentRequest authenticates the caller and reads {repoId}, {number} and
// the JSON body when withBody is set, answering the 401 or 400 itself.
func commentRequest(w http.ResponseWriter, r *http.Request, withBody bool) (info *model.AuthInfo, repoID uuid.UUID, number int, body string, ok bool) {
	info = model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return nil, uuid.Nil, 0, "", false
	}
	repoID, number, ok = parsePullRequestRoute(w, r)
	if !ok {
		return nil, uuid.Nil, 0, "", false
	}
	if withBody {
		var req pullRequestCommentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
			return nil, uuid.Nil, 0, "", false
		}
		body = req.Body
	}
	return info, repoID, number, body, true
}

// ListComments handles GET /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/comments
func (h *PullRequestHandler) ListComments(w http.ResponseWriter, r *http.Request) {
	info, repoID, number, _, ok := commentRequest(w, r, false)
	if !ok {
		return
	}
	comments, err := h.svc.ListComments(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to list pull request comments")
		return
	}
	out := make([]pullRequestCommentResponse, len(comments))
	for i := range comments {
		out[i] = toPullRequestCommentResponse(&comments[i])
	}
	writeData(w, http.StatusOK, out)
}

// CreateComment handles POST /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/comments
func (h *PullRequestHandler) CreateComment(w http.ResponseWriter, r *http.Request) {
	info, repoID, number, body, ok := commentRequest(w, r, true)
	if !ok {
		return
	}
	c, err := h.svc.CreateComment(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number, body)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to create pull request comment")
		return
	}
	writeData(w, http.StatusCreated, toPullRequestCommentResponse(c))
}

// UpdateComment handles PATCH /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/comments/{commentId}
func (h *PullRequestHandler) UpdateComment(w http.ResponseWriter, r *http.Request) {
	info, repoID, number, body, ok := commentRequest(w, r, true)
	if !ok {
		return
	}
	commentID, ok := parseUUIDParam(w, r, "commentId", "invalid comment ID")
	if !ok {
		return
	}
	c, err := h.svc.UpdateComment(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number, commentID, body)
	if err != nil {
		handlePullRequestError(w, r, err, "failed to update pull request comment")
		return
	}
	writeData(w, http.StatusOK, toPullRequestCommentResponse(c))
}

// DeleteComment handles DELETE /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/comments/{commentId}
func (h *PullRequestHandler) DeleteComment(w http.ResponseWriter, r *http.Request) {
	info, repoID, number, _, ok := commentRequest(w, r, false)
	if !ok {
		return
	}
	commentID, ok := parseUUIDParam(w, r, "commentId", "invalid comment ID")
	if !ok {
		return
	}
	if err := h.svc.DeleteComment(r.Context(), info, chi.URLParam(r, "projectKey"), repoID, number, commentID); err != nil {
		handlePullRequestError(w, r, err, "failed to delete pull request comment")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
