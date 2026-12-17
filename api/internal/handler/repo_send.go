package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// repoSendMaxBody caps a request to send; its three fields are short.
const repoSendMaxBody = 4 << 10

// RepoSendServicer is the part of service.RepoSendService the handler uses.
type RepoSendServicer interface {
	State(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, branch string) (*service.RepoSendState, error)
	Request(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, in service.RepoSendInput) (*model.RepoSend, error)
}

// RepoSendHandler serves how a branch of a repository's hosted copy stands
// against GitHub's, and requests to send it, under
// /api/v1/repositories/{repoId}/send. The service decides who may do either.
type RepoSendHandler struct {
	svc RepoSendServicer
}

// NewRepoSendHandler creates a RepoSendHandler.
func NewRepoSendHandler(svc RepoSendServicer) *RepoSendHandler {
	return &RepoSendHandler{svc: svc}
}

type repoSendUserJSON struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type repoSendJSON struct {
	ID          string            `json:"id"`
	State       string            `json:"state"`
	Commit      string            `json:"commit"`
	ErrorKey    *string           `json:"error_key"`
	Detail      *string           `json:"detail,omitempty"` // only for a caller who may send, and only when not empty
	RequestedBy *repoSendUserJSON `json:"requested_by"`     // null once the user is gone
	RequestedAt string            `json:"requested_at"`
	FinishedAt  *string           `json:"finished_at"`
}

type repoSendStateResponse struct {
	Branch           string               `json:"branch"`
	Commit           *string              `json:"commit"`
	UpstreamCommit   *string              `json:"upstream_commit"`
	Relation         *string              `json:"relation"`
	Ahead            int                  `json:"ahead"`
	Behind           int                  `json:"behind"`
	Commits          []repoCodeCommitJSON `json:"commits"`
	CommitsTruncated bool                 `json:"commits_truncated"`
	SyncedAt         *string              `json:"synced_at"`
	MaySend          bool                 `json:"may_send"`
	Blocked          *string              `json:"blocked"`
	Send             *repoSendJSON        `json:"send"`
}

type repoSendRequest struct {
	Branch         string  `json:"branch"`
	Commit         string  `json:"commit"`
	UpstreamCommit *string `json:"upstream_commit"`
}

// repoSendString is s as a JSON string, or null when s is empty.
func repoSendString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// newRepoSendJSON shapes a send for the wire. withDetail says whether the
// caller may see GitHub's words (detail), which only a caller who may send does.
func newRepoSendJSON(s *model.RepoSend, withDetail bool) *repoSendJSON {
	out := &repoSendJSON{
		ID:          s.ID.String(),
		State:       s.State,
		Commit:      s.Commit,
		ErrorKey:    s.ErrorKey,
		RequestedAt: s.RequestedAt.UTC().Format(time.RFC3339),
		FinishedAt:  repoCodeTime(s.FinishedAt),
	}
	if withDetail {
		out.Detail = repoSendString(s.Detail)
	}
	if s.RequestedBy != nil {
		out.RequestedBy = &repoSendUserJSON{ID: s.RequestedBy.String(), DisplayName: s.RequestedByName}
	}
	return out
}

// handleRepoSendError answers as the code routes do, and a refusal for a caller
// who may read the repository but not send (model.ErrForbidden) with a 403.
func handleRepoSendError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	if errors.Is(err, model.ErrForbidden) {
		writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err)
		return
	}
	handleRepoCodeError(w, r, err, logMsg)
}

// State handles GET /api/v1/repositories/{repoId}/send?branch=.
func (h *RepoSendHandler) State(w http.ResponseWriter, r *http.Request) {
	info, id, ok := beginRepoRequest(w, r)
	if !ok {
		return
	}
	branch := r.URL.Query().Get("branch")
	if branch == "" {
		writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "invalid_ref", "branch is required", nil)
		return
	}
	st, err := h.svc.State(r.Context(), info, id, branch)
	if err != nil {
		handleRepoSendError(w, r, err, "repository send state")
		return
	}
	commits := make([]repoCodeCommitJSON, 0, len(st.Commits))
	for _, c := range st.Commits {
		commits = append(commits, repoCodeCommitJSON{
			Hash: c.Hash, Author: c.Author, AuthoredAt: c.AuthoredAt.UTC().Format(time.RFC3339), Subject: c.Subject,
		})
	}
	resp := repoSendStateResponse{
		Branch:           st.Branch,
		Commit:           repoSendString(st.Commit),
		UpstreamCommit:   repoSendString(st.UpstreamCommit),
		Relation:         repoSendString(st.Relation),
		Ahead:            st.Ahead,
		Behind:           st.Behind,
		Commits:          commits,
		CommitsTruncated: st.CommitsTruncated,
		SyncedAt:         repoCodeTime(st.SyncedAt),
		MaySend:          st.MaySend,
		Blocked:          repoSendString(st.Blocked),
	}
	if st.Send != nil {
		resp.Send = newRepoSendJSON(st.Send, st.MaySend)
	}
	writeData(w, http.StatusOK, resp)
}

// Send handles POST /api/v1/repositories/{repoId}/send.
func (h *RepoSendHandler) Send(w http.ResponseWriter, r *http.Request) {
	info, id, ok := beginRepoRequest(w, r)
	if !ok {
		return
	}
	var req repoSendRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, repoSendMaxBody)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	send, err := h.svc.Request(r.Context(), info, id, service.RepoSendInput{
		Branch: req.Branch, Commit: req.Commit, UpstreamCommit: req.UpstreamCommit,
	})
	if err != nil {
		handleRepoSendError(w, r, err, "repository send")
		return
	}
	// The caller has just been allowed to send, so detail is theirs to see.
	writeData(w, http.StatusAccepted, newRepoSendJSON(send, true))
}
