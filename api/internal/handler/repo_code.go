package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// RepoCodeServicer is the part of service.RepoCodeService the handler uses.
type RepoCodeServicer interface {
	Branches(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*service.RepoCodeBranches, error)
	Tree(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, path string, recursive bool) (*service.RepoCodeAt, *model.CodeTree, error)
	File(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, path string, rng model.CodeFileRange) (*service.RepoCodeAt, *model.CodeFile, error)
	Search(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, ref, query string, opts model.CodeSearchOptions) (*service.RepoCodeAt, *model.CodeSearchResult, error)
}

// RepoCodeHandler serves code read from a repository's mirror under
// /api/v1/repositories/{repoId}. The service decides who may read.
type RepoCodeHandler struct {
	svc RepoCodeServicer
}

// NewRepoCodeHandler creates a RepoCodeHandler.
func NewRepoCodeHandler(svc RepoCodeServicer) *RepoCodeHandler {
	return &RepoCodeHandler{svc: svc}
}

type repoCodeBranchJSON struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

type repoCodeBranchesResponse struct {
	DefaultBranch string               `json:"default_branch"`
	Branches      []repoCodeBranchJSON `json:"branches"`
	Tags          []repoCodeBranchJSON `json:"tags"`
	Truncated     bool                 `json:"truncated"`
	SyncedAt      *string              `json:"synced_at"`
}

type repoCodeEntryJSON struct {
	Path string `json:"path"`
	Type string `json:"type"`
	Size *int64 `json:"size,omitempty"`
}

type repoCodeTreeResponse struct {
	Ref       string              `json:"ref"`
	Commit    string              `json:"commit"`
	Path      string              `json:"path"`
	Entries   []repoCodeEntryJSON `json:"entries"`
	Truncated bool                `json:"truncated"`
	SyncedAt  *string             `json:"synced_at"`
}

type repoCodeFileResponse struct {
	Ref        string  `json:"ref"`
	Commit     string  `json:"commit"`
	Path       string  `json:"path"`
	Size       int64   `json:"size"`
	Binary     bool    `json:"binary"`
	Content    *string `json:"content,omitempty"` // absent for a binary file
	TotalLines int     `json:"total_lines"`
	StartLine  int     `json:"start_line"`
	EndLine    int     `json:"end_line"`
	Truncated  bool    `json:"truncated"`
	SyncedAt   *string `json:"synced_at"`
}

type repoCodeMatchJSON struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
	// Set, [] included, only when the request asks for context; absent otherwise.
	ContextBefore []string `json:"context_before,omitzero"`
	ContextAfter  []string `json:"context_after,omitzero"`
}

type repoCodeSearchResponse struct {
	Ref       string              `json:"ref"`
	Commit    string              `json:"commit"`
	Matches   []repoCodeMatchJSON `json:"matches"`
	Truncated bool                `json:"truncated"`
	SyncedAt  *string             `json:"synced_at"`
}

// repoCodeTime formats a sync time as RFC 3339 UTC; nil stays null.
func repoCodeTime(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// repoCodeFlag reads a boolean query parameter: "true" and "1" are true,
// anything else (absent included) is false.
func repoCodeFlag(r *http.Request, name string) bool {
	v := r.URL.Query().Get(name)
	return v == "true" || v == "1"
}

// handleRepoCodeError maps a service error to its status: not found 404,
// validation 400, conflict 409, unavailable 503, anything else a logged 500.
func handleRepoCodeError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		if key, _ := model.ErrorKey(err); key != "" {
			// ref_not_found and path_not_found: the caller already has access.
			writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
			return
		}
		// Anything else is about the repository itself, and its text would
		// tell a missing repository from one the caller may not read.
		writeError(w, http.StatusNotFound, CodeNotFound, "repository not found")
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

// begin returns the caller and the repository from the request. It has
// already answered, and returns false, when either is missing: a malformed
// repository ID is a 404, the same as an unknown one.
func (h *RepoCodeHandler) begin(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, uuid.UUID, bool) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return nil, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "repoId"))
	if err != nil {
		writeError(w, http.StatusNotFound, CodeNotFound, "repository not found")
		return nil, uuid.Nil, false
	}
	return info, id, true
}

// Branches handles GET /api/v1/repositories/{repoId}/branches.
func (h *RepoCodeHandler) Branches(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	res, err := h.svc.Branches(r.Context(), info, id)
	if err != nil {
		handleRepoCodeError(w, r, err, "repository branches")
		return
	}
	branches := make([]repoCodeBranchJSON, 0, len(res.Branches))
	for _, b := range res.Branches {
		branches = append(branches, repoCodeBranchJSON{Name: b.Name, Commit: b.Commit})
	}
	tags := make([]repoCodeBranchJSON, 0, len(res.Tags))
	for _, t := range res.Tags {
		tags = append(tags, repoCodeBranchJSON{Name: t.Name, Commit: t.Commit})
	}
	writeData(w, http.StatusOK, repoCodeBranchesResponse{
		DefaultBranch: res.DefaultBranch,
		Branches:      branches,
		Tags:          tags,
		Truncated:     res.Truncated,
		SyncedAt:      repoCodeTime(res.SyncedAt),
	})
}

// Tree handles GET /api/v1/repositories/{repoId}/tree?ref=&path=&recursive=.
func (h *RepoCodeHandler) Tree(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	at, tree, err := h.svc.Tree(r.Context(), info, id, q.Get("ref"), q.Get("path"), repoCodeFlag(r, "recursive"))
	if err != nil {
		handleRepoCodeError(w, r, err, "repository tree")
		return
	}
	entries := make([]repoCodeEntryJSON, 0, len(tree.Entries))
	for _, e := range tree.Entries {
		entries = append(entries, repoCodeEntryJSON{Path: e.Path, Type: e.Type, Size: e.Size})
	}
	writeData(w, http.StatusOK, repoCodeTreeResponse{
		Ref: at.Ref, Commit: at.Commit, Path: tree.Path,
		Entries: entries, Truncated: tree.Truncated, SyncedAt: repoCodeTime(at.SyncedAt),
	})
}

// File handles GET /api/v1/repositories/{repoId}/file?path=&ref=&start_line=&end_line=.
func (h *RepoCodeHandler) File(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	path := q.Get("path")
	if path == "" {
		writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "invalid_path", "path is required", nil)
		return
	}
	var rng model.CodeFileRange
	for _, p := range []struct {
		name string
		dst  *int
	}{{"start_line", &rng.StartLine}, {"end_line", &rng.EndLine}} {
		s := q.Get(p.name)
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "invalid_line_range", p.name+" must be a positive number", nil)
			return
		}
		*p.dst = n
	}
	at, file, err := h.svc.File(r.Context(), info, id, q.Get("ref"), path, rng)
	if err != nil {
		handleRepoCodeError(w, r, err, "repository file")
		return
	}
	resp := repoCodeFileResponse{
		Ref: at.Ref, Commit: at.Commit, Path: path,
		Size: file.Size, Binary: file.Binary,
		TotalLines: file.TotalLines, StartLine: file.StartLine, EndLine: file.EndLine,
		Truncated: file.Truncated, SyncedAt: repoCodeTime(at.SyncedAt),
	}
	if !file.Binary {
		resp.Content = &file.Content
	}
	writeData(w, http.StatusOK, resp)
}

// Search handles GET /api/v1/repositories/{repoId}/search?q=&ref=&path=&regex=&ignore_case=&context=.
// context, 0 to model.MaxCodeSearchContext and 0 when absent, is the number
// of lines before and after each match to return with it.
func (h *RepoCodeHandler) Search(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	query := q.Get("q")
	if query == "" {
		writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "invalid_query", "q is required", nil)
		return
	}
	lines := 0
	if s := q.Get("context"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > model.MaxCodeSearchContext {
			writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "invalid_query",
				"context must be a number from 0 to "+strconv.Itoa(model.MaxCodeSearchContext), nil)
			return
		}
		lines = n
	}
	at, res, err := h.svc.Search(r.Context(), info, id, q.Get("ref"), query, model.CodeSearchOptions{
		Path:       q.Get("path"),
		Regex:      repoCodeFlag(r, "regex"),
		IgnoreCase: repoCodeFlag(r, "ignore_case"),
		Context:    lines,
	})
	if err != nil {
		handleRepoCodeError(w, r, err, "repository search")
		return
	}
	matches := make([]repoCodeMatchJSON, 0, len(res.Matches))
	for _, m := range res.Matches {
		mj := repoCodeMatchJSON{Path: m.Path, Line: m.Line, Text: m.Text}
		if lines > 0 {
			// Non-nil, so a match at a file's edge still shows its [] side.
			mj.ContextBefore = append([]string{}, m.Before...)
			mj.ContextAfter = append([]string{}, m.After...)
		}
		matches = append(matches, mj)
	}
	writeData(w, http.StatusOK, repoCodeSearchResponse{
		Ref: at.Ref, Commit: at.Commit,
		Matches: matches, Truncated: res.Truncated, SyncedAt: repoCodeTime(at.SyncedAt),
	})
}
