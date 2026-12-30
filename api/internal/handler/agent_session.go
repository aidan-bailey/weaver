package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// agentRelayMaxBody caps a send or answer body relayed to loom.
const agentRelayMaxBody = 256 << 10

// agentMessagePattern is loom's id of a sent message. It goes into loom's URL
// path, so nothing else is passed on.
var agentMessagePattern = regexp.MustCompile(`^[0-9a-fA-F]{16}$`)

// landHeadPattern is a full commit hash: SHA-1 or SHA-256, lowercase hex.
var landHeadPattern = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// AgentSessionHandler serves a work item's loom agent session, the namespace
// loom workspace list, and the admin loom status.
type AgentSessionHandler struct {
	svc *service.AgentSessionService
	// heartbeat is how often the live-update stream sends a ping, so a proxy
	// does not close it for being idle.
	heartbeat time.Duration
}

// agentStreamHeartbeat is the live-update stream's ping interval.
const agentStreamHeartbeat = 15 * time.Second

// NewAgentSessionHandler creates an AgentSessionHandler.
func NewAgentSessionHandler(svc *service.AgentSessionService) *AgentSessionHandler {
	return &AgentSessionHandler{svc: svc, heartbeat: agentStreamHeartbeat}
}

type agentSessionResponse struct {
	ID                 uuid.UUID  `json:"id"`
	WorkItemID         uuid.UUID  `json:"work_item_id"`
	SourceRepositoryID *uuid.UUID `json:"source_repository_id"`
	LoomWorkspace      string     `json:"loom_workspace"`
	LoomSessionID      *int64     `json:"loom_session_id"`
	Title              string     `json:"title"`
	Model              *string    `json:"model"`
	Effort             *string    `json:"effort"`
	StartedBy          *uuid.UUID `json:"started_by"`
	Status             string     `json:"status"`
	SessionGroup       *string    `json:"session_group"`
	Verdict            *string    `json:"verdict"`
	WaitReason         *string    `json:"wait_reason"`
	StatusSince        *string    `json:"status_since"`
	StatusLabel        *string    `json:"status_label"`
	SyncedAt           *time.Time `json:"synced_at"`
	SyncError          *string    `json:"sync_error"`
	EndedAt            *time.Time `json:"ended_at"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	CloseRequestedAt   *time.Time `json:"close_requested_at"`
	CloseStep          *string    `json:"close_step"`
	CloseError         *string    `json:"close_error"`
	CloseSkipJobs      bool       `json:"close_skip_jobs"`
	CloseWrapUpSentAt  *time.Time `json:"close_wrap_up_sent_at"`
	CloseSkipWrapUp    bool       `json:"close_skip_wrap_up"`
	ArchivedAt         *time.Time `json:"archived_at"`
	// Branch is the git branch the session worked on, null until it is known.
	// MergedAt and MergeCommit are when and by which commit that branch was
	// merged into the repository's default branch, null until a merge is seen.
	// The three keys are always present.
	Branch      *string    `json:"branch"`
	MergedAt    *time.Time `json:"merged_at"`
	MergeCommit *string    `json:"merge_commit"`
	// Usage is what the session has used as loom last reported it; null when
	// loom reported none. The key is always present.
	Usage *model.LoomSessionUsage `json:"usage"`
	// Where the session's work went, besides Branch. The keys are always present,
	// null when unset. Ahead is the commits ahead of the base, null unless counted at Head.
	Head   *string             `json:"head"`
	Ahead  *int                `json:"ahead"`
	PR     *agentSessionPR     `json:"pr"`
	Landed *agentSessionLanded `json:"landed"`
	Pushed *agentSessionPushed `json:"pushed"`
	// Agent is the session agent the session runs or ran as, null for a plain
	// session. The key is always present; a deleted agent still names its sessions.
	Agent *agentSessionAgent `json:"agent"`
}

// agentSessionAgent is the session agent a session runs as; Icon is empty when it has none.
type agentSessionAgent struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Icon string `json:"icon"`
}

// agentSessionPR is the session's pull request; URL is null when loom sent none.
type agentSessionPR struct {
	Number int     `json:"number"`
	URL    *string `json:"url"`
}

// agentSessionLanded is where a confirmed land put the branch.
type agentSessionLanded struct {
	Base string    `json:"base"`
	Head string    `json:"head"`
	At   time.Time `json:"at"`
}

// agentSessionPushed is the last push to origin, Weaver's or loom's (lastPush); after Weaver's own Push, Head is
// null until a read after it records it.
type agentSessionPushed struct {
	At   time.Time `json:"at"`
	Head *string   `json:"head"`
}

func toAgentSessionResponse(s *model.LoomSession) agentSessionResponse {
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	out := agentSessionResponse{
		ID: s.ID, WorkItemID: s.WorkItemID, SourceRepositoryID: s.SourceRepositoryID, LoomWorkspace: s.LoomWorkspace,
		LoomSessionID: s.LoomSessionID, Title: s.Title, Model: s.Model, Effort: s.Effort, StartedBy: s.StartedBy, Status: s.Status,
		SessionGroup: s.SessionGroup, Verdict: s.Verdict, WaitReason: s.WaitReason, StatusSince: s.StatusSince, StatusLabel: s.StatusLabel, SyncedAt: utc(s.SyncedAt),
		SyncError: s.SyncError, EndedAt: utc(s.EndedAt), CreatedAt: s.CreatedAt.UTC(), UpdatedAt: s.UpdatedAt.UTC(),
		CloseRequestedAt: utc(s.CloseRequestedAt), CloseStep: s.CloseStep, CloseError: s.CloseError,
		CloseSkipJobs: s.CloseSkipJobs, CloseWrapUpSentAt: utc(s.CloseWrapUpSentAt), CloseSkipWrapUp: s.CloseSkipWrapUp, ArchivedAt: utc(s.ArchivedAt),
		Usage: s.Usage, Branch: s.Branch, MergedAt: utc(s.MergedAt), MergeCommit: s.MergeCommit,
		Head: s.HeadCommit, Ahead: s.UsableAhead(),
	}
	if s.PRNumber != nil {
		out.PR = &agentSessionPR{Number: *s.PRNumber, URL: s.PRURL}
	}
	if s.LandedBase != nil && s.LandedHead != nil && s.LandedAt != nil {
		out.Landed = &agentSessionLanded{Base: *s.LandedBase, Head: *s.LandedHead, At: s.LandedAt.UTC()}
	}
	out.Pushed = lastPush(s)
	if s.Agent != nil {
		out.Agent = &agentSessionAgent{Key: s.Agent.Key, Name: s.Agent.Name, Icon: s.Agent.Icon}
	}
	return out
}

// lastPush is where the branch last went to origin: Weaver's own Push (pushed_at, with the head
// a later read settled on) or loom's push-on-commit (its push block's head and time, stored apart),
// whichever is later. Loom's counts only with its time, so a push block whose time loom sent
// unreadable never hides Weaver's record or stands alone. Nil for a branch never pushed.
func lastPush(s *model.LoomSession) *agentSessionPushed {
	loomPushed := s.LoomPushHead != nil && s.LoomPushAt != nil
	if loomPushed && (s.PushedAt == nil || s.LoomPushAt.After(*s.PushedAt)) {
		return &agentSessionPushed{At: s.LoomPushAt.UTC(), Head: s.LoomPushHead}
	}
	if s.PushedAt != nil {
		return &agentSessionPushed{At: s.PushedAt.UTC(), Head: s.PushedHead}
	}
	return nil
}

// activeAgentSessionResponse is a row of the Agents page: the session with
// its work item's number and title and its repository's display name (the
// full name when set, else the name; null when the repository is gone).
type activeAgentSessionResponse struct {
	agentSessionResponse
	ItemNumber     int     `json:"item_number"`
	ItemTitle      string  `json:"item_title"`
	RepositoryName *string `json:"repository_name"`
}

func toActiveAgentSessionResponse(s *model.ActiveLoomSession) activeAgentSessionResponse {
	repo := s.RepoFullName
	if repo == nil {
		repo = s.RepoName
	}
	return activeAgentSessionResponse{
		agentSessionResponse: toAgentSessionResponse(&s.LoomSession),
		ItemNumber:           s.ItemNumber, ItemTitle: s.ItemTitle, RepositoryName: repo,
	}
}

// needsYouAgentSessionResponse is a row of the Feed's Need yous: the active
// row plus where the item lives and whether the caller may answer the agent
// (a viewer sees the row but cannot reply, unless they are a system admin).
type needsYouAgentSessionResponse struct {
	activeAgentSessionResponse
	ProjectKey    string `json:"project_key"`
	ProjectName   string `json:"project_name"`
	NamespaceSlug string `json:"namespace_slug"`
	NamespaceName string `json:"namespace_name"`
	CanAnswer     bool   `json:"can_answer"`
}

func toNeedsYouAgentSessionResponse(s *model.NeedsYouLoomSession, info *model.AuthInfo) needsYouAgentSessionResponse {
	return needsYouAgentSessionResponse{
		activeAgentSessionResponse: toActiveAgentSessionResponse(&s.ActiveLoomSession),
		ProjectKey:                 s.ProjectKey, ProjectName: s.ProjectName,
		NamespaceSlug: s.NamespaceSlug, NamespaceName: s.NamespaceName,
		CanAnswer: service.CanAnswerAgent(info, s.Role),
	}
}

type agentSessionViewResponse struct {
	// Session is null only when the item has no session row and a queued start
	// to show.
	Session   *agentSessionResponse `json:"session"`
	Loom      json.RawMessage       `json:"loom"`
	LoomError string                `json:"loom_error,omitempty"`
	// QueuedStart is always present: null unless a start is pending (waiting,
	// retrying or confirming), or one failed since.
	QueuedStart *queuedStartResponse `json:"queued_start"`
	// PullRequest is always present: null unless the session has one, its open
	// one else its newest.
	PullRequest *agentSessionPullRequestResponse `json:"pull_request"`
}

// agentSessionPullRequestResponse is the part of a pull request the Agent tab
// links to.
type agentSessionPullRequestResponse struct {
	RepositoryID   uuid.UUID `json:"repository_id"`
	RepositoryName string    `json:"repository_name"`
	Number         int       `json:"number"`
	State          string    `json:"state"`
	Title          string    `json:"title"`
}

// toAgentSessionViewResponse is the view as the route answers it: a nil
// session is null, with the rest of the response as it is.
func toAgentSessionViewResponse(view *service.AgentSessionView) agentSessionViewResponse {
	out := agentSessionViewResponse{Loom: view.Loom, LoomError: view.LoomError,
		QueuedStart: toQueuedStartResponse(view.QueuedStart, view.QueuedWaitingFor)}
	if view.Session != nil {
		session := toAgentSessionResponse(view.Session)
		out.Session = &session
	}
	if pr := view.PullRequest; pr != nil {
		out.PullRequest = &agentSessionPullRequestResponse{RepositoryID: pr.RepositoryID, RepositoryName: pr.RepositoryName,
			Number: pr.Number, State: pr.State, Title: pr.Title}
	}
	return out
}

// queuedStartResponse is the part of a queued start the Agent tab shows.
// WaitingFor is "closed" (the session it follows), "ready" (that session to be
// ready), "loom" (loom's answer, or the backoff after a failure) or "confirm"
// (its own session being confirmed); absent for a failed start. ErrorParams
// are the params of a failed start's error key, absent when it has none.
// Reason is the error key of the last transient failure, null when none holds
// (a later read reached the session and blanked it). The times are RFC 3339
// UTC.
type queuedStartResponse struct {
	State         string            `json:"state"`
	ToStatus      string            `json:"to_status"`
	RequestedAt   time.Time         `json:"requested_at"`
	Error         *string           `json:"error"`
	ErrorParams   map[string]string `json:"error_params,omitempty"`
	WaitingFor    string            `json:"waiting_for,omitempty"`
	Reason        *string           `json:"reason"`
	NextAttemptAt *time.Time        `json:"next_attempt_at"`
	RetryUntil    *time.Time        `json:"retry_until"`
}

func toQueuedStartResponse(q *model.AgentQueuedStart, waitingFor string) *queuedStartResponse {
	if q == nil {
		return nil
	}
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	reason := q.RetryError
	if reason != nil && *reason == "" {
		reason = nil
	}
	return &queuedStartResponse{State: q.State, ToStatus: q.ToStatus, RequestedAt: q.CreatedAt.UTC(), Error: q.Error,
		ErrorParams: q.ErrorParams, WaitingFor: waitingFor, Reason: reason, NextAttemptAt: utc(q.NextAttemptAt), RetryUntil: utc(q.RetryUntil)}
}

// agentChatResponse is one archived chat's index row.
type agentChatResponse struct {
	ID             uuid.UUID  `json:"id"`
	Kind           string     `json:"kind"`
	LoomChatID     string     `json:"loom_chat_id"`
	ConversationID string     `json:"conversation_id"`
	Entrypoint     *string    `json:"entrypoint"`
	AgentType      *string    `json:"agent_type"`
	Description    *string    `json:"description"`
	IsCurrent      bool       `json:"is_current"`
	StartedAt      *time.Time `json:"started_at"`
	UpdatedAt      *time.Time `json:"updated_at"`
	Bytes          int64      `json:"bytes"`
	TurnCount      int        `json:"turn_count"`
}

// agentArchiveZipResponse describes a stored chats zip.
type agentArchiveZipResponse struct {
	Bytes int64 `json:"bytes"`
}

// agentArchiveResponse is one archived session with its chats and zip (null
// when none was stored).
type agentArchiveResponse struct {
	Session agentSessionResponse     `json:"session"`
	Chats   []agentChatResponse      `json:"chats"`
	Zip     *agentArchiveZipResponse `json:"zip"`
}

func toAgentArchiveResponse(a *service.AgentArchive) agentArchiveResponse {
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	out := agentArchiveResponse{Session: toAgentSessionResponse(&a.Session), Chats: make([]agentChatResponse, 0, len(a.Chats))}
	for _, c := range a.Chats {
		out.Chats = append(out.Chats, agentChatResponse{
			ID: c.ID, Kind: c.Kind, LoomChatID: c.LoomChatID, ConversationID: c.ConversationID,
			Entrypoint: c.Entrypoint, AgentType: c.AgentType, Description: c.Description, IsCurrent: c.IsCurrent,
			StartedAt: utc(c.StartedAt), UpdatedAt: utc(c.UpdatedAtLoom), Bytes: c.LoomBytes, TurnCount: c.TurnCount,
		})
	}
	if a.Session.ArchiveZipKey != nil {
		zip := &agentArchiveZipResponse{}
		if a.Session.ArchiveZipBytes != nil {
			zip.Bytes = *a.Session.ArchiveZipBytes
		}
		out.Zip = zip
	}
	return out
}

// agentDocumentSessionResponse is the part of a session the Documents tab
// names its documents by.
type agentDocumentSessionResponse struct {
	ID        uuid.UUID  `json:"id"`
	Title     string     `json:"title"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at"`
}

// agentStoredDocumentResponse is one stored document, without its body.
type agentStoredDocumentResponse struct {
	ID            uuid.UUID  `json:"id"`
	Kind          string     `json:"kind"`
	Path          string     `json:"path"`
	Title         string     `json:"title"`
	LoomUpdatedAt *time.Time `json:"loom_updated_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	Cut           bool       `json:"cut"`
	Bytes         int64      `json:"bytes"`
}

type agentSessionDocumentsResponse struct {
	Session   agentDocumentSessionResponse  `json:"session"`
	Documents []agentStoredDocumentResponse `json:"documents"`
}

func toAgentSessionDocumentsResponse(a *service.AgentSessionDocuments) agentSessionDocumentsResponse {
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	out := agentSessionDocumentsResponse{
		Session: agentDocumentSessionResponse{
			ID: a.Session.ID, Title: a.Session.Title, CreatedAt: a.Session.CreatedAt.UTC(), EndedAt: utc(a.Session.EndedAt),
		},
		Documents: make([]agentStoredDocumentResponse, 0, len(a.Documents)),
	}
	for _, d := range a.Documents {
		out.Documents = append(out.Documents, agentStoredDocumentResponse{
			ID: d.ID, Kind: d.Kind, Path: d.Path, Title: d.Title, LoomUpdatedAt: utc(d.LoomUpdatedAt),
			UpdatedAt: d.UpdatedAt.UTC(), Cut: d.Cut, Bytes: d.Bytes,
		})
	}
	return out
}

type startAgentSessionRequest struct {
	SourceRepositoryID *string `json:"source_repository_id"`
	Instructions       string  `json:"instructions"`
	// Account is loom's name for the account to run on; "" or absent leaves
	// it to the workspace's default.
	Account string `json:"account"`
	// Model and Effort are loom's values for the session's model and effort;
	// "" or absent leaves each to the workspace's setting.
	Model  string `json:"model"`
	Effort string `json:"effort"`
	// Env names the variables to give the session. Absent (or null) gives the
	// repository's default names; [] gives none.
	Env *[]string `json:"env"`
	// Agent is the key of the session agent to run as; "" or absent runs as
	// none. Its model, effort and account are the defaults of the three above.
	Agent string `json:"agent"`
}

// agentEnvOptionResponse is a variable the Start dialog offers: never its value.
type agentEnvOptionResponse struct {
	Name    string `json:"name"`
	Secret  bool   `json:"secret"`
	Owner   string `json:"owner"` // namespace, project or repository
	Default bool   `json:"default"`
}

// agentLaunchOptionsResponse is loom's launch defaults and the variables in
// reach of a session.
type agentLaunchOptionsResponse struct {
	loom.LaunchDefaults
	Env        []agentEnvOptionResponse      `json:"env"`
	Repository agentLaunchRepositoryResponse `json:"repository"`
	// Agents are the session agents a start may name; always an array.
	Agents []agentLaunchAgentResponse `json:"agents"`
}

// agentLaunchAgentResponse is a session agent the Start dialog offers. Model,
// Effort, Account and PermissionMode are null when the agent leaves them to
// the workspace. It carries no instructions.
type agentLaunchAgentResponse struct {
	Key            string  `json:"key"`
	Name           string  `json:"name"`
	Description    string  `json:"description"`
	Icon           string  `json:"icon"`
	Model          *string `json:"model"`
	Effort         *string `json:"effort"`
	Account        *string `json:"account"`
	PermissionMode *string `json:"permission_mode"`
}

// agentLaunchRepositoryResponse is the repository a session started now would
// run in; Home is true when it is the project's home repository, not the
// item's linked one. It names its fields, never the model.SourceRepo.
type agentLaunchRepositoryResponse struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	FullName string    `json:"full_name"`
	Home     bool      `json:"home"`
}

// Get handles GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session
func (h *AgentSessionHandler) Get(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	view, err := h.svc.Get(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to get agent session")
		return
	}
	writeData(w, http.StatusOK, toAgentSessionViewResponse(view))
}

// ListProject handles GET /api/v1/{namespace}/projects/{projectKey}/agent-sessions:
// each work item's latest session, for the Board and List views.
func (h *AgentSessionHandler) ListProject(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	rows, err := h.svc.ListForProject(r.Context(), info, chi.URLParam(r, "projectKey"))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to list agent sessions")
		return
	}
	out := make([]agentSessionResponse, 0, len(rows))
	for i := range rows {
		out = append(out, toAgentSessionResponse(&rows[i]))
	}
	writeData(w, http.StatusOK, out)
}

// ListActive handles GET /api/v1/{namespace}/projects/{projectKey}/agent-sessions/active:
// the project's active sessions with their item and repository, for the Agents page.
func (h *AgentSessionHandler) ListActive(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	rows, err := h.svc.ListActiveForProject(r.Context(), info, chi.URLParam(r, "projectKey"))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to list active agent sessions")
		return
	}
	out := make([]activeAgentSessionResponse, 0, len(rows))
	for i := range rows {
		out = append(out, toActiveAgentSessionResponse(&rows[i]))
	}
	writeData(w, http.StatusOK, out)
}

// ListNeedsYou handles GET /api/v1/user/agent-sessions/needs-you: the agent
// sessions waiting on the caller across their projects, for the Feed.
func (h *AgentSessionHandler) ListNeedsYou(w http.ResponseWriter, r *http.Request) {
	h.listUserSessions(w, r, h.svc.ListNeedsYou, "failed to list waiting agent sessions")
}

// ListMine handles GET /api/v1/user/agent-sessions: the caller's active agent sessions across their projects, for the Agents dock.
func (h *AgentSessionHandler) ListMine(w http.ResponseWriter, r *http.Request) {
	h.listUserSessions(w, r, h.svc.ListMine, "failed to list agent sessions")
}

// listUserSessions answers a request for one of the caller's cross-project
// session lists with the needs-you row shape. failMsg is the 500 message.
func (h *AgentSessionHandler) listUserSessions(w http.ResponseWriter, r *http.Request,
	list func(context.Context, *model.AuthInfo) ([]model.NeedsYouLoomSession, error), failMsg string) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	rows, err := list(r.Context(), info)
	if err != nil {
		handleAgentSessionError(w, r, err, failMsg)
		return
	}
	out := make([]needsYouAgentSessionResponse, 0, len(rows))
	for i := range rows {
		out = append(out, toNeedsYouAgentSessionResponse(&rows[i], info))
	}
	writeData(w, http.StatusOK, out)
}

// Start handles POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session
func (h *AgentSessionHandler) Start(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	var req startAgentSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	in := service.StartAgentInput{
		Instructions: req.Instructions, Account: req.Account, Model: req.Model, Effort: req.Effort,
		AllowHomeRepo: true, // a person chose to start this by hand
		Agent:         req.Agent,
	}
	if req.SourceRepositoryID != nil {
		id, ok := parseOptionalUUID(w, req.SourceRepositoryID, "invalid source_repository_id")
		if !ok {
			return
		}
		in.SourceRepositoryID = &id
	}
	if req.Env != nil {
		in.Env, in.EnvPicked = *req.Env, true
	}
	row, err := h.svc.Start(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, in)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to start agent session")
		return
	}
	writeData(w, http.StatusCreated, map[string]any{"session": toAgentSessionResponse(row)})
}

// LaunchOptions handles GET …/agent-session/launch-options?source_repository_id=<uuid>:
// loom's accounts, models and efforts with their defaults, and plan usage, for
// the item's repository's workspace, for the Start dialog's pickers.
func (h *AgentSessionHandler) LaunchOptions(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	var repoID *uuid.UUID
	if v := r.URL.Query().Get("source_repository_id"); v != "" {
		id, ok := parseOptionalUUID(w, &v, "invalid source_repository_id")
		if !ok {
			return
		}
		repoID = &id
	}
	opts, err := h.svc.LaunchOptions(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, repoID)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read loom launch defaults")
		return
	}
	resp := agentLaunchOptionsResponse{
		LaunchDefaults: opts.LaunchDefaults, Env: make([]agentEnvOptionResponse, 0, len(opts.Env)),
		Repository: agentLaunchRepositoryResponse{ID: opts.Repo.ID, Name: opts.Repo.Name, Home: opts.HomeRepo},
		Agents:     make([]agentLaunchAgentResponse, 0, len(opts.Agents)),
	}
	if opts.Repo.FullName != nil {
		resp.Repository.FullName = *opts.Repo.FullName
	}
	for _, o := range opts.Env {
		resp.Env = append(resp.Env, agentEnvOptionResponse{Name: o.Name, Secret: o.Secret, Owner: o.Scope, Default: o.Default})
	}
	for i := range opts.Agents {
		a := &opts.Agents[i]
		resp.Agents = append(resp.Agents, agentLaunchAgentResponse{
			Key: a.Key, Name: a.Name, Description: a.Description, Icon: a.Icon,
			Model: a.Model, Effort: a.Effort, Account: a.Account, PermissionMode: a.PermissionMode,
		})
	}
	writeData(w, http.StatusOK, resp)
}

// Turns handles GET …/agent-session/turns
func (h *AgentSessionHandler) Turns(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	raw, err := h.svc.Turns(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, r.URL.Query())
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read agent session turns")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// agentStreamItem is the data of a session or turns frame: which item to
// re-read, and nothing of its session. The browser re-reads through the routes
// that check its access, so the stream carries no session data.
type agentStreamItem struct {
	Namespace  string `json:"namespace"`
	ProjectKey string `json:"project_key"`
	ItemNumber int    `json:"item_number"`
}

// Stream handles GET …/agent-session/stream: a server-sent event stream that
// tells the browser when this item's agent session or its conversation may
// have changed. It sends `ready` and `live` frames carrying whether Weaver's
// connection to loom is live (when it is not, the page polls), and `session`
// and `turns` frames naming the item, which the page answers by re-reading the
// session and its turns. A `: ping` comment goes out every heartbeat. The
// stream ends when the client leaves or the feed stops.
func (h *AgentSessionHandler) Stream(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	projectKey := chi.URLParam(r, "projectKey")
	// Subscribe before reading Live, so a flip in between arrives as a
	// LiveChanged on the first Take.
	sub, err := h.svc.Subscribe(r.Context(), info, projectKey, itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to subscribe to agent session changes")
		return
	}
	defer sub.Close()
	item := agentStreamItem{Namespace: chi.URLParam(r, "namespace"), ProjectKey: projectKey, ItemNumber: itemNumber}

	rc := http.NewResponseController(w)
	// The server's WriteTimeout would cut a long-lived stream.
	if err := rc.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		log.Ctx(r.Context()).Warn().Err(err).Msg("clearing the agent session stream's write deadline")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // disable nginx buffering
	w.WriteHeader(http.StatusOK)

	send := func(event string, data any) error {
		b, err := json.Marshal(data)
		if err != nil {
			return fmt.Errorf("encoding agent session stream frame: %w", err)
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return fmt.Errorf("writing agent session stream frame: %w", err)
		}
		return nil
	}
	type liveData struct {
		Live bool `json:"live"`
	}
	if send("ready", liveData{sub.Live()}) != nil || rc.Flush() != nil {
		return
	}
	ping := time.NewTicker(h.heartbeat)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.Done():
			return
		case <-sub.Wake():
			p := sub.Take()
			if p.LiveChanged && send("live", liveData{p.Live}) != nil {
				return
			}
			if p.Session && send("session", item) != nil {
				return
			}
			if p.Turns && send("turns", item) != nil {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
		}
		if rc.Flush() != nil {
			return
		}
	}
}

// Mockup handles GET …/agent-session/mockup: the companion's page, as loom
// answers it. Nothing here logs the body.
func (h *AgentSessionHandler) Mockup(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	raw, err := h.svc.Mockup(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read agent session mockup")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// Diff handles GET …/agent-session/diff: the session's changes, as loom
// answers them. Nothing here logs the body.
func (h *AgentSessionHandler) Diff(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	raw, err := h.svc.Diff(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, r.URL.Query().Get("against"))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read agent session diff")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// Commands handles GET …/agent-session/commands: the session's slash commands,
// as loom answers them.
func (h *AgentSessionHandler) Commands(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	raw, err := h.svc.Commands(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read agent session commands")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// Document handles GET …/agent-session/document?plan=&doc=: one document of the
// session's flow (its design or its plan), as loom answers it. Nothing here
// logs the body.
func (h *AgentSessionHandler) Document(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	raw, err := h.svc.Document(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, q.Get("plan"), q.Get("doc"))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read agent session document")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// JobLog handles GET …/agent-session/jobs/{job}/log?after=: a window of one of
// the session's job logs, as loom answers it. job must be positive and after,
// when present, a non-negative byte offset; loom is not asked otherwise.
// Nothing here logs the body.
func (h *AgentSessionHandler) JobLog(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	job, err := strconv.ParseInt(chi.URLParam(r, "job"), 10, 64)
	if err != nil || job <= 0 {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid job")
		return
	}
	after := ""
	if q := r.URL.Query(); q.Has("after") {
		n, err := strconv.ParseInt(q.Get("after"), 10, 64)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, CodeValidationError, "invalid after")
			return
		}
		after = strconv.FormatInt(n, 10)
	}
	raw, err := h.svc.JobLog(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, job, after)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read agent job log")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// Land handles POST …/agent-session/land: it lands the session's branch on
// its base and answers loom's {base, head, already, notices} unchanged. The
// body is optional; {"head"} names the commit the caller reviewed, and loom
// refuses the land if the branch has moved since.
func (h *AgentSessionHandler) Land(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	head, ok := landRequestHead(w, r)
	if !ok {
		return
	}
	raw, err := h.svc.Land(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, head)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to land agent session")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// Push handles POST …/agent-session/push: loom commits every uncommitted change
// in the session's worktree and pushes its branch to origin, and the answer is
// loom's {notices} unchanged. It takes no body.
func (h *AgentSessionHandler) Push(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	raw, err := h.svc.Push(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to push agent session")
		return
	}
	writeData(w, http.StatusOK, raw)
}

// landRequestHead reads a land's optional body and returns its head, "" when
// there is none. It writes the 400 itself when the body is not a single JSON
// object with only a head, or its head is not a full lowercase hex commit hash.
func landRequestHead(w http.ResponseWriter, r *http.Request) (string, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentRelayMaxBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return "", false
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return "", true
	}
	var req struct {
		Head string `json:"head"`
	}
	// Unknown fields are refused: a typo such as "hed" would otherwise land
	// with no head check at all.
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if body[0] != '{' || dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF || (req.Head != "" && !landHeadPattern.MatchString(req.Head)) {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return "", false
	}
	return req.Head, true
}

// Send handles POST …/agent-session/send. It answers with what became of the
// message: {id, command, interrupted?, refused?}.
func (h *AgentSessionHandler) Send(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	req, ok := sendRequestBody(w, r)
	if !ok {
		return
	}
	result, err := h.svc.Send(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber,
		service.AgentSend{Text: req.Text, Mode: req.Mode, Tags: req.Tags, Attachments: req.Attachments, Namespace: chi.URLParam(r, "namespace")})
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to send to agent session")
		return
	}
	writeData(w, http.StatusOK, result)
}

type agentSendRequest struct {
	Text string                  `json:"text"`
	Mode string                  `json:"mode"`
	Tags []model.AssistantTagRef `json:"tags"`
	// Strings, so that the service answers a malformed id as it does any
	// other file that can't be sent.
	Attachments []string `json:"attachments"`
}

// sendRequestBody decodes a send's body. On false it has answered 400: the
// body is over agentRelayMaxBody or is not a JSON object.
func sendRequestBody(w http.ResponseWriter, r *http.Request) (agentSendRequest, bool) {
	var req agentSendRequest
	body, ok := agentRelayBody(w, r)
	if !ok {
		return req, false
	}
	// null would decode into the struct without an error.
	if !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) || json.Unmarshal(body, &req) != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return req, false
	}
	return req, true
}

// Tags handles GET …/agent-session/tags?q=: what the @ popup of the agent's
// chat offers.
func (h *AgentSessionHandler) Tags(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	found, err := h.svc.SearchTags(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber,
		chi.URLParam(r, "namespace"), r.URL.Query().Get("q"))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to search tags")
		return
	}
	writeData(w, http.StatusOK, found)
}

type agentInterruptResponse struct {
	Interrupted bool `json:"interrupted"`
}

// Interrupt handles POST …/agent-session/interrupt: it stops the running turn.
func (h *AgentSessionHandler) Interrupt(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	interrupted, err := h.svc.Interrupt(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to interrupt agent session")
		return
	}
	writeData(w, http.StatusOK, agentInterruptResponse{Interrupted: interrupted})
}

// agentMessageRequest is agentRequest for a route that names a message. On
// false it has answered.
func agentMessageRequest(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, int, string, bool) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return nil, 0, "", false
	}
	msg := chi.URLParam(r, "msg")
	if !agentMessagePattern.MatchString(msg) {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid message id")
		return nil, 0, "", false
	}
	return info, itemNumber, msg, true
}

// CancelMessage handles POST …/agent-session/messages/{msg}/cancel
func (h *AgentSessionHandler) CancelMessage(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, msg, ok := agentMessageRequest(w, r)
	if !ok {
		return
	}
	if err := h.svc.CancelMessage(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, msg); err != nil {
		handleAgentSessionError(w, r, err, "failed to cancel agent message")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MessageNow handles POST …/agent-session/messages/{msg}/now: it sends a
// waiting message now.
func (h *AgentSessionHandler) MessageNow(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, msg, ok := agentMessageRequest(w, r)
	if !ok {
		return
	}
	interrupted, err := h.svc.MessageNow(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, msg)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to send agent message now")
		return
	}
	writeData(w, http.StatusOK, agentInterruptResponse{Interrupted: interrupted})
}

// Answer handles POST …/agent-session/asks/{ask}/answer
func (h *AgentSessionHandler) Answer(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	body, ok := agentRelayBody(w, r)
	if !ok {
		return
	}
	err := h.svc.Answer(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, chi.URLParam(r, "ask"), body)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to answer agent session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Close handles POST …/agent-session/close: it marks the session closing and
// the sync task carries the close out. The body is optional; {"skip_wrap_up":
// true} closes without waiting for the agent's wrap-up.
func (h *AgentSessionHandler) Close(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	opts, ok := closeRequestOptions(w, r)
	if !ok {
		return
	}
	view, err := h.svc.Close(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, opts)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to close agent session")
		return
	}
	writeData(w, http.StatusAccepted, toAgentSessionViewResponse(view))
}

// closeRequestOptions reads a close's optional body. It writes the 400 itself
// when the body is not a single JSON object holding only a boolean
// skip_wrap_up.
func closeRequestOptions(w http.ResponseWriter, r *http.Request) (service.AgentCloseOptions, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentRelayMaxBody))
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return service.AgentCloseOptions{}, false
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return service.AgentCloseOptions{}, true
	}
	var req struct {
		SkipWrapUp bool `json:"skip_wrap_up"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if body[0] != '{' || dec.Decode(&req) != nil || dec.Decode(&struct{}{}) != io.EOF {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return service.AgentCloseOptions{}, false
	}
	return service.AgentCloseOptions{SkipWrapUp: req.SkipWrapUp}, true
}

// CopyNow handles POST …/agent-session/close/copy-now: a closing session stops
// waiting for its loom jobs.
func (h *AgentSessionHandler) CopyNow(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	view, err := h.svc.CopyNow(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to copy agent session chats now")
		return
	}
	writeData(w, http.StatusAccepted, toAgentSessionViewResponse(view))
}

// SkipWrapUp handles POST …/agent-session/close/skip-wrap-up: a closing
// session stops waiting for the agent's wrap-up.
func (h *AgentSessionHandler) SkipWrapUp(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	view, err := h.svc.SkipWrapUp(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to skip agent session wrap-up")
		return
	}
	writeData(w, http.StatusAccepted, toAgentSessionViewResponse(view))
}

// ListArchives handles GET …/agent-session/archives
func (h *AgentSessionHandler) ListArchives(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	archives, err := h.svc.ListArchives(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to list agent session archives")
		return
	}
	out := make([]agentArchiveResponse, 0, len(archives))
	for i := range archives {
		out = append(out, toAgentArchiveResponse(&archives[i]))
	}
	writeData(w, http.StatusOK, out)
}

// ArchivedChat handles GET …/agent-session/archives/{sessionId}/chats/{chatId}:
// the stored chat file as it is, without the data envelope.
func (h *AgentSessionHandler) ArchivedChat(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	sessionID, ok := parseUUIDParam(w, r, "sessionId", "invalid session ID")
	if !ok {
		return
	}
	chatID, ok := parseUUIDParam(w, r, "chatId", "invalid chat ID")
	if !ok {
		return
	}
	rc, err := h.svc.ArchivedChat(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, sessionID, chatID)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read archived agent chat")
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, rc); err != nil {
		log.Ctx(r.Context()).Warn().Err(err).Msg("streaming archived agent chat")
	}
}

// ListDocuments handles GET …/agent-session/documents: the item's sessions
// with the documents Weaver has stored.
func (h *AgentSessionHandler) ListDocuments(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	sessions, err := h.svc.ListDocuments(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to list agent session documents")
		return
	}
	out := make([]agentSessionDocumentsResponse, 0, len(sessions))
	for i := range sessions {
		out = append(out, toAgentSessionDocumentsResponse(&sessions[i]))
	}
	writeData(w, http.StatusOK, out)
}

// StoredDocument handles GET …/agent-session/documents/{documentId}: the
// stored document as loom gave it, without the data envelope.
func (h *AgentSessionHandler) StoredDocument(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	documentID, ok := parseUUIDParam(w, r, "documentId", "invalid document ID")
	if !ok {
		return
	}
	rc, err := h.svc.StoredDocument(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, documentID)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read stored agent document")
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, rc); err != nil {
		log.Ctx(r.Context()).Warn().Err(err).Msg("streaming stored agent document")
	}
}

// ArchiveZip handles GET …/agent-session/archives/{sessionId}/zip
func (h *AgentSessionHandler) ArchiveZip(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	sessionID, ok := parseUUIDParam(w, r, "sessionId", "invalid session ID")
	if !ok {
		return
	}
	rc, size, title, err := h.svc.ArchiveZip(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, sessionID)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to read agent session archive zip")
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+archiveZipName(title)+`"`)
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, rc); err != nil {
		log.Ctx(r.Context()).Warn().Err(err).Msg("streaming agent session archive zip")
	}
}

// archiveZipName is the download name for a session's chats zip: the title
// with everything but [A-Za-z0-9._-] mapped to "-".
func archiveZipName(title string) string {
	if title == "" {
		title = "agent-session"
	}
	var b strings.Builder
	for _, c := range title {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
			b.WriteRune(c)
		default:
			b.WriteByte('-')
		}
	}
	return b.String() + "-chats.zip"
}

// LoomWorkspaces handles GET /api/v1/namespaces/{slug}/loom/workspaces
func (h *AgentSessionHandler) LoomWorkspaces(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	ws, err := h.svc.LoomWorkspaces(r.Context(), info, chi.URLParam(r, "slug"))
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to list loom workspaces")
		return
	}
	if ws == nil {
		ws = []loom.Workspace{}
	}
	writeData(w, http.StatusOK, ws)
}

type loomStatusResponse struct {
	Configured bool `json:"configured"`
	Reachable  bool `json:"reachable"`
	AgentUser  struct {
		Email  string `json:"email"`
		Found  bool   `json:"found"`
		Active bool   `json:"active"`
	} `json:"agent_user"`
	Error string `json:"error,omitempty"`
}

// AdminStatus handles GET /api/v1/admin/loom
func (h *AgentSessionHandler) AdminStatus(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	st, err := h.svc.AdminStatus(r.Context(), info)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to get loom status")
		return
	}
	var resp loomStatusResponse
	resp.Configured, resp.Reachable, resp.Error = st.Configured, st.Reachable, st.Error
	resp.AgentUser.Email, resp.AgentUser.Found, resp.AgentUser.Active = st.AgentUser.Email, st.AgentUser.Found, st.AgentUser.Active
	writeData(w, http.StatusOK, resp)
}

// agentRequest reads the caller and the item number, writing the error
// response when either is missing.
func agentRequest(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, int, bool) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return nil, 0, false
	}
	itemNumber, ok := parseItemNumber(w, r)
	if !ok {
		return nil, 0, false
	}
	return info, itemNumber, true
}

// agentRelayBody reads a body to relay to loom, which must be one JSON value.
func agentRelayBody(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentRelayMaxBody))
	if err != nil || !json.Valid(body) {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return nil, false
	}
	return json.RawMessage(body), true
}

func handleAgentSessionError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
	case errors.Is(err, model.ErrForbidden):
		if key, _ := model.ErrorKey(err); key != "" {
			writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err) // e.g. agent_not_assignee
			return
		}
		writeError(w, http.StatusForbidden, CodeForbidden, "insufficient permissions")
	case errors.Is(err, model.ErrUnprocessable):
		writeErrorFromService(w, http.StatusUnprocessableEntity, CodeValidationError, err)
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrConflict):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	case errors.Is(err, model.ErrUnavailable):
		log.Ctx(r.Context()).Warn().Err(err).Msg(logMsg)
		writeErrorFromService(w, http.StatusServiceUnavailable, CodeUnavailable, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
