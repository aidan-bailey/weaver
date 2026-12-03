package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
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

// AgentSessionHandler serves a work item's loom agent session, the namespace
// loom workspace list, and the admin loom status.
type AgentSessionHandler struct {
	svc *service.AgentSessionService
}

// NewAgentSessionHandler creates an AgentSessionHandler.
func NewAgentSessionHandler(svc *service.AgentSessionService) *AgentSessionHandler {
	return &AgentSessionHandler{svc: svc}
}

type agentSessionResponse struct {
	ID                 uuid.UUID  `json:"id"`
	WorkItemID         uuid.UUID  `json:"work_item_id"`
	SourceRepositoryID *uuid.UUID `json:"source_repository_id"`
	LoomWorkspace      string     `json:"loom_workspace"`
	LoomSessionID      *int64     `json:"loom_session_id"`
	Title              string     `json:"title"`
	StartedBy          *uuid.UUID `json:"started_by"`
	Status             string     `json:"status"`
	SessionGroup       *string    `json:"session_group"`
	Verdict            *string    `json:"verdict"`
	WaitReason         *string    `json:"wait_reason"`
	SyncedAt           *time.Time `json:"synced_at"`
	SyncError          *string    `json:"sync_error"`
	EndedAt            *time.Time `json:"ended_at"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

func toAgentSessionResponse(s *model.LoomSession) agentSessionResponse {
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	return agentSessionResponse{
		ID: s.ID, WorkItemID: s.WorkItemID, SourceRepositoryID: s.SourceRepositoryID, LoomWorkspace: s.LoomWorkspace,
		LoomSessionID: s.LoomSessionID, Title: s.Title, StartedBy: s.StartedBy, Status: s.Status,
		SessionGroup: s.SessionGroup, Verdict: s.Verdict, WaitReason: s.WaitReason, SyncedAt: utc(s.SyncedAt),
		SyncError: s.SyncError, EndedAt: utc(s.EndedAt), CreatedAt: s.CreatedAt.UTC(), UpdatedAt: s.UpdatedAt.UTC(),
	}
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
// row plus where the item lives and whether the user's project role may
// answer the agent (a viewer sees the row but cannot reply).
type needsYouAgentSessionResponse struct {
	activeAgentSessionResponse
	ProjectKey    string `json:"project_key"`
	ProjectName   string `json:"project_name"`
	NamespaceSlug string `json:"namespace_slug"`
	NamespaceName string `json:"namespace_name"`
	CanAnswer     bool   `json:"can_answer"`
}

func toNeedsYouAgentSessionResponse(s *model.NeedsYouLoomSession) needsYouAgentSessionResponse {
	return needsYouAgentSessionResponse{
		activeAgentSessionResponse: toActiveAgentSessionResponse(&s.ActiveLoomSession),
		ProjectKey:                 s.ProjectKey, ProjectName: s.ProjectName,
		NamespaceSlug: s.NamespaceSlug, NamespaceName: s.NamespaceName,
		CanAnswer: service.CanAnswerAgent(s.Role),
	}
}

type agentSessionViewResponse struct {
	Session   agentSessionResponse `json:"session"`
	Loom      json.RawMessage      `json:"loom"`
	LoomError string               `json:"loom_error,omitempty"`
}

type startAgentSessionRequest struct {
	SourceRepositoryID *string `json:"source_repository_id"`
	Instructions       string  `json:"instructions"`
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
	writeData(w, http.StatusOK, agentSessionViewResponse{
		Session: toAgentSessionResponse(view.Session), Loom: view.Loom, LoomError: view.LoomError,
	})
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
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	rows, err := h.svc.ListNeedsYou(r.Context(), info)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to list waiting agent sessions")
		return
	}
	out := make([]needsYouAgentSessionResponse, 0, len(rows))
	for i := range rows {
		out = append(out, toNeedsYouAgentSessionResponse(&rows[i]))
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
	in := service.StartAgentInput{Instructions: req.Instructions}
	if req.SourceRepositoryID != nil {
		id, ok := parseOptionalUUID(w, req.SourceRepositoryID, "invalid source_repository_id")
		if !ok {
			return
		}
		in.SourceRepositoryID = &id
	}
	row, err := h.svc.Start(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, in)
	if err != nil {
		handleAgentSessionError(w, r, err, "failed to start agent session")
		return
	}
	writeData(w, http.StatusCreated, map[string]any{"session": toAgentSessionResponse(row)})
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

// Send handles POST …/agent-session/send
func (h *AgentSessionHandler) Send(w http.ResponseWriter, r *http.Request) {
	info, itemNumber, ok := agentRequest(w, r)
	if !ok {
		return
	}
	body, ok := agentRelayBody(w, r)
	if !ok {
		return
	}
	if err := h.svc.Send(r.Context(), info, chi.URLParam(r, "projectKey"), itemNumber, body); err != nil {
		handleAgentSessionError(w, r, err, "failed to send to agent session")
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
