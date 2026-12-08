package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// MemoryServicer is the part of service.MemoryService the handler uses.
type MemoryServicer interface {
	List(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, includeDeleted bool) (*service.MemorySet, error)
	Get(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*model.MemoryVersion, error)
	Put(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path, content string, meta model.MemoryWriteMeta) (*model.MemoryVersion, bool, error)
	Delete(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string, meta model.MemoryWriteMeta) error
	Versions(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string, cursor *uuid.UUID, limit int) (*service.MemoryVersionPage, error)
	Version(ctx context.Context, info *model.AuthInfo, repoID, versionID uuid.UUID) (*model.MemoryVersion, error)
	Facts(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*service.MemoryFileFacts, error)
	Graph(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*service.MemoryGraph, error)
	RetryFailedFacts(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (int, error)
	RequestFactsRebuild(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) error
	Proposals(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) ([]service.MemoryProposalView, error)
	AcceptProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) ([]model.MemoryVersion, error)
	RejectProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) error
	RegenerateProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) error
	Search(ctx context.Context, info *model.AuthInfo, query string, repoID *uuid.UUID, limit int) (*service.MemorySearchResult, error)
}

// MemoryHandler serves a repository's memory files under
// /api/v1/repositories/{repoId}/memories. The service decides who may read
// and write.
type MemoryHandler struct {
	svc MemoryServicer
}

// NewMemoryHandler creates a MemoryHandler.
func NewMemoryHandler(svc MemoryServicer) *MemoryHandler {
	return &MemoryHandler{svc: svc}
}

type memoryFileJSON struct {
	Path        string  `json:"path"`
	Version     int     `json:"version"`
	VersionID   string  `json:"version_id"`
	Content     string  `json:"content"`
	ContentHash *string `json:"content_hash"`
	Author      string  `json:"author"`
	UpdatedAt   string  `json:"updated_at"`
	// InvalidFacts is 0 when the file has none, or when facts are off.
	InvalidFacts int `json:"invalid_facts"`
}

// memoryDeletedJSON is a deleted file: its tombstone version, with no content.
type memoryDeletedJSON struct {
	Path      string `json:"path"`
	Version   int    `json:"version"`
	VersionID string `json:"version_id"`
	Author    string `json:"author"`
	DeletedAt string `json:"deleted_at"`
}

// memoryListResponse is the live files. EverWritten is always sent, false
// included: Loom reads a reply without it as an older Weaver's. DeletedFiles
// is nil, and its key absent, unless include_deleted=true was asked, then a
// non-nil slice. Facts is null when Graphiti is not configured.
type memoryListResponse struct {
	Files          []memoryFileJSON       `json:"files"`
	Index          string                 `json:"index"`
	IndexTruncated bool                   `json:"index_truncated"`
	CanWrite       bool                   `json:"can_write"`
	EverWritten    bool                   `json:"ever_written"`
	DeletedFiles   *[]memoryDeletedJSON   `json:"deleted_files,omitempty"`
	Facts          *memoryFactsStatusJSON `json:"facts"`
	OpenProposals  int                    `json:"open_proposals"`
	IndexSource    string                 `json:"index_source"`
}

type memoryUserJSON struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type memoryVersionJSON struct {
	ID            string          `json:"id"`
	Path          string          `json:"path"`
	Version       int             `json:"version"`
	Deleted       bool            `json:"deleted"`
	ContentHash   *string         `json:"content_hash"`
	Author        string          `json:"author"`
	User          *memoryUserJSON `json:"user"`
	LoomWorkspace *string         `json:"loom_workspace"`
	LoomSession   *string         `json:"loom_session"`
	Agent         *string         `json:"agent"`
	CreatedAt     string          `json:"created_at"`
}

// memoryVersionContentJSON is a single read: the version and its content,
// null on a tombstone.
type memoryVersionContentJSON struct {
	memoryVersionJSON
	Content *string `json:"content"`
}

type memoryHistoryResponse struct {
	Versions   []memoryVersionJSON `json:"versions"`
	NextCursor *string             `json:"next_cursor"`
}

type memorySearchRepoJSON struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	NamespaceSlug string `json:"namespace_slug"`
}

// memorySearchResultJSON is one matching file, shown as the version that
// matched. User, Agent and DeletedAt are null when unknown or not deleted.
type memorySearchResultJSON struct {
	Repository     memorySearchRepoJSON `json:"repository"`
	Path           string               `json:"path"`
	VersionID      string               `json:"version_id"`
	Version        int                  `json:"version"`
	CurrentVersion int                  `json:"current_version"`
	Status         string               `json:"status"`
	Author         string               `json:"author"`
	User           *memoryUserJSON      `json:"user"`
	Agent          *string              `json:"agent"`
	CreatedAt      string               `json:"created_at"`
	DeletedAt      *string              `json:"deleted_at"`
	Snippet        string               `json:"snippet"`
}

// memoryFactHitJSON is one matching fact, shown as its file-independent
// status: CurrentIn lists the paths of the live files that hold it.
type memoryFactHitJSON struct {
	ID            string                 `json:"id"`
	Kind          string                 `json:"kind"`
	Fact          string                 `json:"fact"`
	Valid         bool                   `json:"valid"`
	CurrentIn     []string               `json:"current_in"`
	Repository    memorySearchRepoJSON   `json:"repository"`
	InvalidatedBy *memoryFactSourceJSON  `json:"invalidated_by"`
	ReplacedBy    []memoryFactRefJSON    `json:"replaced_by"`
	Sources       []memoryFactSourceJSON `json:"sources"`
}

// memoryFactSearchJSON is the facts section of a search: Mode names how the
// facts were ranked ("off" when the fact search is unavailable).
type memoryFactSearchJSON struct {
	Mode      string              `json:"mode"`
	Results   []memoryFactHitJSON `json:"results"`
	Truncated bool                `json:"truncated"`
}

type memorySearchResponse struct {
	Results   []memorySearchResultJSON `json:"results"`
	Truncated bool                     `json:"truncated"`
	Facts     memoryFactSearchJSON     `json:"facts"`
}

func toMemoryFactSearchJSON(f service.MemoryFactResults) memoryFactSearchJSON {
	out := memoryFactSearchJSON{Mode: f.Mode, Results: make([]memoryFactHitJSON, 0, len(f.Hits)), Truncated: f.Truncated}
	for i := range f.Hits {
		hit := &f.Hits[i]
		mf := &hit.Fact
		j := memoryFactHitJSON{
			ID: mf.ID.String(), Kind: service.MemoryFactKindMemory, Fact: mf.Fact, Valid: mf.Valid,
			CurrentIn:  append(make([]string, 0, len(hit.CurrentIn)), hit.CurrentIn...),
			Repository: memorySearchRepoJSON{ID: hit.RepoID.String(), Name: hit.RepoName, NamespaceSlug: hit.NamespaceSlug},
			ReplacedBy: make([]memoryFactRefJSON, 0, len(mf.ReplacedBy)),
			Sources:    make([]memoryFactSourceJSON, 0, len(mf.Sources)),
		}
		if mf.InvalidatedBy != nil {
			inv := toMemoryFactSourceJSON(*mf.InvalidatedBy)
			j.InvalidatedBy = &inv
		}
		for _, r := range mf.ReplacedBy {
			j.ReplacedBy = append(j.ReplacedBy, memoryFactRefJSON{ID: r.ID.String(), Fact: r.Fact})
		}
		for _, src := range mf.Sources {
			j.Sources = append(j.Sources, toMemoryFactSourceJSON(src))
		}
		out.Results = append(out.Results, j)
	}
	return out
}

// memoryWriteRequest is a PUT body; DELETE takes the same metadata.
type memoryWriteRequest struct {
	Content       *string `json:"content"`
	LoomWorkspace *string `json:"loom_workspace"`
	LoomSession   *string `json:"loom_session"`
	Agent         *string `json:"agent"`
}

func (req memoryWriteRequest) meta() model.MemoryWriteMeta {
	return model.MemoryWriteMeta{LoomWorkspace: req.LoomWorkspace, LoomSession: req.LoomSession, Agent: req.Agent}
}

func memoryTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func toMemoryVersionJSON(v *model.MemoryVersion) memoryVersionJSON {
	out := memoryVersionJSON{
		ID: v.ID.String(), Path: v.Path, Version: v.Version, Deleted: v.Deleted, ContentHash: v.ContentHash,
		Author: v.Author, LoomWorkspace: v.LoomWorkspace, LoomSession: v.LoomSession, Agent: v.Agent,
		CreatedAt: memoryTime(v.CreatedAt),
	}
	if v.UserID != nil {
		u := &memoryUserJSON{ID: v.UserID.String()}
		if v.UserDisplayName != nil {
			u.DisplayName = *v.UserDisplayName
		}
		out.User = u
	}
	return out
}

func toMemoryVersionContentJSON(v *model.MemoryVersion) memoryVersionContentJSON {
	return memoryVersionContentJSON{memoryVersionJSON: toMemoryVersionJSON(v), Content: v.Content}
}

// handleMemoryError maps a service error to its status: not found 404 (bare
// for the repository itself, so its text never tells missing from
// forbidden), validation 400, forbidden 403, conflict 409, anything else a
// logged 500.
func handleMemoryError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrNotFound):
		if key, _ := model.ErrorKey(err); key != "" {
			writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
			return
		}
		writeError(w, http.StatusNotFound, CodeNotFound, "repository not found")
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrForbidden):
		writeErrorFromService(w, http.StatusForbidden, CodeForbidden, err)
	case errors.Is(err, model.ErrConflict):
		writeErrorFromService(w, http.StatusConflict, CodeConflict, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}

func writeMemoryVersionNotFound(w http.ResponseWriter) {
	writeErrorKeyed(w, http.StatusNotFound, CodeNotFound, "memory_version_not_found", "memory version not found", nil)
}

// begin returns the caller and the repository from the request. It has
// already answered, and returns false, when either is missing: a malformed
// repository ID is a 404, the same as an unknown one.
func (h *MemoryHandler) begin(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, uuid.UUID, bool) {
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

// decodeMemoryBody reads an optional JSON body; an empty body is the zero
// request. It has answered, and returns false, on a malformed body.
func decodeMemoryBody(w http.ResponseWriter, r *http.Request) (memoryWriteRequest, bool) {
	var req memoryWriteRequest
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "could not read request body")
		return req, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return req, true
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid JSON body")
		return req, false
	}
	return req, true
}

// List handles GET /api/v1/repositories/{repoId}/memories, with
// ?include_deleted=true to add the deleted files.
func (h *MemoryHandler) List(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	includeDeleted := r.URL.Query().Get("include_deleted") == "true"
	set, err := h.svc.List(r.Context(), info, id, includeDeleted)
	if err != nil {
		handleMemoryError(w, r, err, "listing repository memories")
		return
	}
	files := make([]memoryFileJSON, 0, len(set.Files))
	for _, f := range set.Files {
		content := ""
		if f.Content != nil {
			content = *f.Content
		}
		files = append(files, memoryFileJSON{
			Path: f.Path, Version: f.Version, VersionID: f.ID.String(), Content: content,
			ContentHash: f.ContentHash, Author: f.Author, UpdatedAt: memoryTime(f.CreatedAt),
			InvalidFacts: set.InvalidFacts[f.Path],
		})
	}
	resp := memoryListResponse{
		Files: files, Index: set.Index, IndexTruncated: set.IndexTruncated, CanWrite: set.CanWrite,
		EverWritten: set.EverWritten, OpenProposals: set.OpenProposals, IndexSource: set.IndexSource,
	}
	if st := set.Facts; st != nil {
		resp.Facts = &memoryFactsStatusJSON{
			Available: st.Available, CaughtUp: st.CaughtUp,
			VersionsTotal: st.VersionsTotal, VersionsDone: st.VersionsDone, Failed: st.Failed,
		}
	}
	if includeDeleted {
		deleted := make([]memoryDeletedJSON, 0, len(set.Deleted))
		for _, d := range set.Deleted {
			deleted = append(deleted, memoryDeletedJSON{
				Path: d.Path, Version: d.Version, VersionID: d.ID.String(), Author: d.Author, DeletedAt: memoryTime(d.CreatedAt),
			})
		}
		resp.DeletedFiles = &deleted
	}
	writeData(w, http.StatusOK, resp)
}

// GetFile handles GET /api/v1/repositories/{repoId}/memories/file?path=.
func (h *MemoryHandler) GetFile(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	v, err := h.svc.Get(r.Context(), info, id, r.URL.Query().Get("path"))
	if err != nil {
		handleMemoryError(w, r, err, "getting a repository memory")
		return
	}
	writeData(w, http.StatusOK, toMemoryVersionContentJSON(v))
}

// PutFile handles PUT /api/v1/repositories/{repoId}/memories/file?path=:
// 201 when a version was created, 200 when the content was unchanged.
func (h *MemoryHandler) PutFile(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	req, ok := decodeMemoryBody(w, r)
	if !ok {
		return
	}
	if req.Content == nil {
		writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "memory_content_invalid", "content is required", nil)
		return
	}
	v, created, err := h.svc.Put(r.Context(), info, id, r.URL.Query().Get("path"), *req.Content, req.meta())
	if err != nil {
		handleMemoryError(w, r, err, "writing a repository memory")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeData(w, status, toMemoryVersionContentJSON(v))
}

// DeleteFile handles DELETE /api/v1/repositories/{repoId}/memories/file?path=,
// with optional metadata in the body.
func (h *MemoryHandler) DeleteFile(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	req, ok := decodeMemoryBody(w, r)
	if !ok {
		return
	}
	if err := h.svc.Delete(r.Context(), info, id, r.URL.Query().Get("path"), req.meta()); err != nil {
		handleMemoryError(w, r, err, "deleting a repository memory")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListVersions handles GET /api/v1/repositories/{repoId}/memories/versions?path=&cursor=&limit=.
// An unparsable limit is passed as 0 (the default); a malformed cursor is a
// version that does not exist.
func (h *MemoryHandler) ListVersions(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var cursor *uuid.UUID
	if c := q.Get("cursor"); c != "" {
		parsed, err := uuid.Parse(c)
		if err != nil {
			writeMemoryVersionNotFound(w)
			return
		}
		cursor = &parsed
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, err := h.svc.Versions(r.Context(), info, id, q.Get("path"), cursor, limit)
	if err != nil {
		handleMemoryError(w, r, err, "listing repository memory versions")
		return
	}
	resp := memoryHistoryResponse{Versions: make([]memoryVersionJSON, 0, len(page.Versions))}
	for i := range page.Versions {
		resp.Versions = append(resp.Versions, toMemoryVersionJSON(&page.Versions[i]))
	}
	if page.NextCursor != nil {
		next := page.NextCursor.String()
		resp.NextCursor = &next
	}
	writeData(w, http.StatusOK, resp)
}

// GetVersion handles GET /api/v1/repositories/{repoId}/memories/versions/{versionId}.
func (h *MemoryHandler) GetVersion(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	versionID, err := uuid.Parse(chi.URLParam(r, "versionId"))
	if err != nil {
		writeMemoryVersionNotFound(w)
		return
	}
	v, err := h.svc.Version(r.Context(), info, id, versionID)
	if err != nil {
		handleMemoryError(w, r, err, "getting a repository memory version")
		return
	}
	writeData(w, http.StatusOK, toMemoryVersionContentJSON(v))
}

// Search handles GET /api/v1/memories/search?q=&repository_id=&limit=: the
// memory files of every repository the caller can read, or of one. The
// service clamps the limit; an absent one is passed as 0, the default.
func (h *MemoryHandler) Search(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	params := r.URL.Query()
	query := strings.TrimSpace(params.Get("q"))
	if query == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "q is required")
		return
	}
	if !utf8.ValidString(query) || strings.ContainsRune(query, 0) {
		writeError(w, http.StatusBadRequest, CodeValidationError, "q must be valid UTF-8 text without NUL bytes")
		return
	}
	if len(query) > service.MemorySearchMaxQueryBytes {
		writeError(w, http.StatusBadRequest, CodeValidationError,
			"q must be at most "+strconv.Itoa(service.MemorySearchMaxQueryBytes)+" bytes")
		return
	}
	var repoID *uuid.UUID
	if raw := params.Get("repository_id"); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "repository_id must be a UUID")
			return
		}
		repoID = &parsed
	}
	limit := 0
	if raw := params.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, CodeValidationError, "limit must be an integer")
			return
		}
		limit = n
	}
	res, err := h.svc.Search(r.Context(), info, query, repoID, limit)
	if err != nil {
		handleMemoryError(w, r, err, "searching repository memories")
		return
	}
	resp := memorySearchResponse{
		Results: make([]memorySearchResultJSON, 0, len(res.Hits)), Truncated: res.Truncated,
		Facts: toMemoryFactSearchJSON(res.Facts),
	}
	for i := range res.Hits {
		hit := &res.Hits[i]
		v := toMemoryVersionJSON(&hit.Version)
		out := memorySearchResultJSON{
			Repository: memorySearchRepoJSON{ID: hit.RepoID.String(), Name: hit.RepoName, NamespaceSlug: hit.NamespaceSlug},
			Path:       v.Path, VersionID: v.ID, Version: v.Version, CurrentVersion: hit.CurrentVersion,
			Status: hit.Status, Author: v.Author, User: v.User, Agent: v.Agent, CreatedAt: v.CreatedAt,
			Snippet: hit.Snippet,
		}
		if hit.DeletedAt != nil {
			d := memoryTime(*hit.DeletedAt)
			out.DeletedAt = &d
		}
		resp.Results = append(resp.Results, out)
	}
	writeData(w, http.StatusOK, resp)
}
