package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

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
	Symbols(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*service.RepoCodeAt, *model.CodeSymbolOverview, error)
	FindSymbols(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, q model.CodeSymbolQuery) (*service.RepoCodeAt, *model.CodeSymbolMatches, error)
	SymbolReferences(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name, path string) (*service.RepoCodeAt, *model.CodeSymbolReferences, error)
	Compare(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, base, head string) (*service.RepoCodeCompare, error)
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

// repoCodeRevJSON is one side of a comparison; ref is "" for a commit given
// by hash.
type repoCodeRevJSON struct {
	Ref    string `json:"ref"`
	Commit string `json:"commit"`
}

type repoCodeCommitJSON struct {
	Hash       string `json:"hash"`
	Author     string `json:"author"`
	AuthoredAt string `json:"authored_at"`
	Subject    string `json:"subject"`
}

// repoCodeHunkJSON and repoCodeDiffFileJSON are loom's diff shape, which the
// Agents workspace's Changes view draws; their lists are [] when empty.
type repoCodeHunkJSON struct {
	Header string   `json:"header"`
	Lines  []string `json:"lines"`
	Cut    []int    `json:"cut"`
}

type repoCodeDiffFileJSON struct {
	Path    string             `json:"path"`
	OldPath string             `json:"old_path"`
	Status  string             `json:"status"`
	Binary  bool               `json:"binary"`
	Added   int                `json:"added"`
	Removed int                `json:"removed"`
	Hunks   []repoCodeHunkJSON `json:"hunks"`
	Omitted string             `json:"omitted"`
}

type repoCodeCompareResponse struct {
	Base             repoCodeRevJSON        `json:"base"`
	Head             repoCodeRevJSON        `json:"head"`
	MergeBase        string                 `json:"merge_base"`
	Commits          []repoCodeCommitJSON   `json:"commits"`
	CommitsTruncated bool                   `json:"commits_truncated"`
	Files            []repoCodeDiffFileJSON `json:"files"`
	FilesTruncated   bool                   `json:"files_truncated"`
	SyncedAt         *string                `json:"synced_at"`
}

type repoCodeSymbolJSON struct {
	Name      string  `json:"name"`
	NamePath  string  `json:"name_path"`
	Kind      string  `json:"kind"`
	Path      string  `json:"path,omitempty"` // find results only
	StartLine int     `json:"start_line"`
	EndLine   int     `json:"end_line"`
	Body      *string `json:"body,omitempty"`
	// Omitted when empty; a member never carries a path.
	Children []repoCodeSymbolJSON `json:"children,omitempty"`
}

// repoCodeEnclosingJSON is the symbol that contains a reference.
type repoCodeEnclosingJSON struct {
	NamePath  string `json:"name_path"`
	Kind      string `json:"kind"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

type repoCodeReferenceJSON struct {
	Path          string                 `json:"path"`
	Line          int                    `json:"line"`
	Text          string                 `json:"text"`
	ContextBefore []string               `json:"context_before"`
	ContextAfter  []string               `json:"context_after"`
	Symbol        *repoCodeEnclosingJSON `json:"symbol,omitempty"`
}

type repoCodeSymbolsResponse struct {
	Ref       string               `json:"ref"`
	Commit    string               `json:"commit"`
	SyncedAt  *string              `json:"synced_at"`
	Path      string               `json:"path"`
	Symbols   []repoCodeSymbolJSON `json:"symbols"`
	Truncated bool                 `json:"truncated"`
}

type repoCodeFindResponse struct {
	Ref       string               `json:"ref"`
	Commit    string               `json:"commit"`
	SyncedAt  *string              `json:"synced_at"`
	Symbols   []repoCodeSymbolJSON `json:"symbols"`
	Truncated bool                 `json:"truncated"`
}

type repoCodeReferencesResponse struct {
	Ref        string                  `json:"ref"`
	Commit     string                  `json:"commit"`
	SyncedAt   *string                 `json:"synced_at"`
	References []repoCodeReferenceJSON `json:"references"`
	Truncated  bool                    `json:"truncated"`
}

// repoCodeRetryAfter is the Retry-After, in seconds, that goes with an error
// key: how long before a caller should ask again. "" is none.
func repoCodeRetryAfter(key string) string {
	switch key {
	case "code_intelligence_busy", "mirror_busy":
		return "10"
	case "code_intelligence_warming", "code_intelligence_not_ready", "code_graph_not_ready":
		return "30"
	}
	return ""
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
//
// A 503 or 409 whose key says to come back later carries Retry-After.
func handleRepoCodeError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	if key, _ := model.ErrorKey(err); key != "" {
		if secs := repoCodeRetryAfter(key); secs != "" {
			w.Header().Set("Retry-After", secs)
		}
	}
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
		ev := log.Ctx(r.Context()).Error()
		if errors.Is(err, context.Canceled) {
			ev = log.Ctx(r.Context()).Debug() // the client went away: nothing failed
		}
		ev.Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}

// begin returns the caller and the repository from the request. It has
// already answered, and returns false, when either is missing: a malformed
// repository ID is a 404, the same as an unknown one.
func (h *RepoCodeHandler) begin(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, uuid.UUID, bool) {
	return beginRepoRequest(w, r)
}

// beginRepoRequest is begin for any handler under /repositories/{repoId}.
func beginRepoRequest(w http.ResponseWriter, r *http.Request) (*model.AuthInfo, uuid.UUID, bool) {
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

// Compare handles GET /api/v1/repositories/{repoId}/compare?base=&head=. Each
// of base and head is a branch or tag name or a full commit hash; base ""
// is the default branch, and head is required.
func (h *RepoCodeHandler) Compare(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	head := q.Get("head")
	if head == "" {
		writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "invalid_ref", "head is required", nil)
		return
	}
	res, err := h.svc.Compare(r.Context(), info, id, q.Get("base"), head)
	if err != nil {
		handleRepoCodeError(w, r, err, "repository compare")
		return
	}
	writeData(w, http.StatusOK, newRepoCodeCompareResponse(res))
}

// newRepoCodeCompareResponse shapes a compare for the wire, as the repository
// and the pull request compare routes both send it.
func newRepoCodeCompareResponse(res *service.RepoCodeCompare) repoCodeCompareResponse {
	commits := make([]repoCodeCommitJSON, 0, len(res.Commits.Commits))
	for _, c := range res.Commits.Commits {
		commits = append(commits, repoCodeCommitJSON{
			Hash: c.Hash, Author: c.Author, AuthoredAt: c.AuthoredAt.UTC().Format(time.RFC3339), Subject: c.Subject,
		})
	}
	files := make([]repoCodeDiffFileJSON, 0, len(res.Diff.Files))
	for _, f := range res.Diff.Files {
		hunks := make([]repoCodeHunkJSON, 0, len(f.Hunks))
		for _, hk := range f.Hunks {
			hunks = append(hunks, repoCodeHunkJSON{
				Header: hk.Header,
				Lines:  append([]string{}, hk.Lines...),
				Cut:    append([]int{}, hk.Cut...),
			})
		}
		files = append(files, repoCodeDiffFileJSON{
			Path: f.Path, OldPath: f.OldPath, Status: f.Status, Binary: f.Binary,
			Added: f.Added, Removed: f.Removed, Hunks: hunks, Omitted: f.Omitted,
		})
	}
	return repoCodeCompareResponse{
		Base:             repoCodeRevJSON{Ref: res.Base.Ref, Commit: res.Base.Commit},
		Head:             repoCodeRevJSON{Ref: res.Head.Ref, Commit: res.Head.Commit},
		MergeBase:        res.MergeBase,
		Commits:          commits,
		CommitsTruncated: res.Commits.Truncated,
		Files:            files,
		FilesTruncated:   res.Diff.Truncated,
		SyncedAt:         repoCodeTime(res.SyncedAt),
	}
}

// maxSymbolNameBytes is the longest symbol name the symbol routes take.
const maxSymbolNameBytes = 512

// repoCodeSymbolName reads the name query parameter of a symbol route. It has
// already answered 400 invalid_symbol_name, and returns false, when the name
// is empty, over maxSymbolNameBytes, not valid UTF-8, or holds a control
// character (below U+0020, or DEL).
func repoCodeSymbolName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.URL.Query().Get("name")
	valid := name != "" && len(name) <= maxSymbolNameBytes && utf8.ValidString(name)
	for i := 0; valid && i < len(name); i++ {
		valid = name[i] >= 0x20 && name[i] != 0x7F
	}
	if !valid {
		writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "invalid_symbol_name",
			"name is required, at most 512 bytes, and without control characters", nil)
		return "", false
	}
	return name, true
}

// repoCodeSymbolPath reads the path query parameter of a symbol route that
// needs one. It has already answered 400 invalid_path, and returns false, when
// the path is absent.
func repoCodeSymbolPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	path := r.URL.Query().Get("path")
	if path == "" {
		writeErrorKeyed(w, http.StatusBadRequest, CodeValidationError, "invalid_path", "path is required", nil)
		return "", false
	}
	return path, true
}

// Symbols handles GET /api/v1/repositories/{repoId}/symbols?path=.
func (h *RepoCodeHandler) Symbols(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	path, ok := repoCodeSymbolPath(w, r)
	if !ok {
		return
	}
	at, res, err := h.svc.Symbols(r.Context(), info, id, path)
	if err != nil {
		handleRepoCodeError(w, r, err, "repository symbols")
		return
	}
	writeData(w, http.StatusOK, repoCodeSymbolsResponse{
		Ref: at.Ref, Commit: at.Commit, SyncedAt: repoCodeTime(at.SyncedAt),
		Path: res.Path, Symbols: repoCodeSymbolsJSON(res.Symbols, false), Truncated: res.Truncated,
	})
}

// FindSymbols handles GET /api/v1/repositories/{repoId}/symbols/find?name=&path=&body=&substring=.
func (h *RepoCodeHandler) FindSymbols(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	name, ok := repoCodeSymbolName(w, r)
	if !ok {
		return
	}
	at, res, err := h.svc.FindSymbols(r.Context(), info, id, model.CodeSymbolQuery{
		Name:      name,
		Path:      r.URL.Query().Get("path"),
		Body:      repoCodeFlag(r, "body"),
		Substring: repoCodeFlag(r, "substring"),
	})
	if err != nil {
		handleRepoCodeError(w, r, err, "repository symbol search")
		return
	}
	writeData(w, http.StatusOK, repoCodeFindResponse{
		Ref: at.Ref, Commit: at.Commit, SyncedAt: repoCodeTime(at.SyncedAt),
		Symbols: repoCodeSymbolsJSON(res.Symbols, true), Truncated: res.Truncated,
	})
}

// SymbolReferences handles GET /api/v1/repositories/{repoId}/symbols/references?name=&path=.
func (h *RepoCodeHandler) SymbolReferences(w http.ResponseWriter, r *http.Request) {
	info, id, ok := h.begin(w, r)
	if !ok {
		return
	}
	// The path is checked first, as a caller who sends neither learns of it first.
	path, ok := repoCodeSymbolPath(w, r)
	if !ok {
		return
	}
	name, ok := repoCodeSymbolName(w, r)
	if !ok {
		return
	}
	at, res, err := h.svc.SymbolReferences(r.Context(), info, id, name, path)
	if err != nil {
		handleRepoCodeError(w, r, err, "repository symbol references")
		return
	}
	refs := make([]repoCodeReferenceJSON, 0, len(res.References))
	for _, ref := range res.References {
		rj := repoCodeReferenceJSON{
			Path: ref.Path, Line: ref.Line, Text: ref.Text,
			// Non-nil, so a reference at a file's edge still shows its [] side.
			ContextBefore: append([]string{}, ref.Before...),
			ContextAfter:  append([]string{}, ref.After...),
		}
		if s := ref.Symbol; s != nil {
			rj.Symbol = &repoCodeEnclosingJSON{NamePath: s.NamePath, Kind: s.Kind, StartLine: s.StartLine, EndLine: s.EndLine}
		}
		refs = append(refs, rj)
	}
	writeData(w, http.StatusOK, repoCodeReferencesResponse{
		Ref: at.Ref, Commit: at.Commit, SyncedAt: repoCodeTime(at.SyncedAt),
		References: refs, Truncated: res.Truncated,
	})
}

// repoCodeSymbolsJSON shapes symbols for the response: the file path only on
// the top level and only when withPath, "children" only when there are some,
// and [] rather than null for none.
func repoCodeSymbolsJSON(symbols []model.CodeSymbol, withPath bool) []repoCodeSymbolJSON {
	out := make([]repoCodeSymbolJSON, 0, len(symbols))
	for _, s := range symbols {
		sj := repoCodeSymbolJSON{
			Name: s.Name, NamePath: s.NamePath, Kind: s.Kind,
			StartLine: s.StartLine, EndLine: s.EndLine, Body: s.Body,
			Children: repoCodeSymbolsJSON(s.Children, false),
		}
		if withPath {
			sj.Path = s.Path
		}
		out = append(out, sj)
	}
	return out
}
