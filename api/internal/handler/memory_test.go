package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// fakeMemory records the arguments of the last call and returns canned results.
type fakeMemory struct {
	calls   int
	repo    uuid.UUID
	path    string
	content string
	meta    model.MemoryWriteMeta
	cursor  *uuid.UUID
	limit   int
	version uuid.UUID

	includeDeleted bool

	query      string
	searchRepo *uuid.UUID
	search     *service.MemorySearchResult

	set     *service.MemorySet
	v       *model.MemoryVersion
	created bool
	page    *service.MemoryVersionPage
	err     error

	facts   *service.MemoryFileFacts
	graph   *service.MemoryGraph
	retried int

	proposals  []service.MemoryProposalView
	accepted   []model.MemoryVersion
	proposalID uuid.UUID
	proposalOp string // "reject" or "regenerate", the last one asked for
}

func (f *fakeMemory) List(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID, includeDeleted bool) (*service.MemorySet, error) {
	f.calls++
	f.repo, f.includeDeleted = repoID, includeDeleted
	return f.set, f.err
}

func (f *fakeMemory) Get(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID, path string) (*model.MemoryVersion, error) {
	f.calls++
	f.repo, f.path = repoID, path
	return f.v, f.err
}

func (f *fakeMemory) Put(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID, path, content string, meta model.MemoryWriteMeta) (*model.MemoryVersion, bool, error) {
	f.calls++
	f.repo, f.path, f.content, f.meta = repoID, path, content, meta
	return f.v, f.created, f.err
}

func (f *fakeMemory) Delete(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID, path string, meta model.MemoryWriteMeta) error {
	f.calls++
	f.repo, f.path, f.meta = repoID, path, meta
	return f.err
}

func (f *fakeMemory) Versions(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID, path string, cursor *uuid.UUID, limit int) (*service.MemoryVersionPage, error) {
	f.calls++
	f.repo, f.path, f.cursor, f.limit = repoID, path, cursor, limit
	return f.page, f.err
}

func (f *fakeMemory) Version(_ context.Context, _ *model.AuthInfo, repoID, versionID uuid.UUID) (*model.MemoryVersion, error) {
	f.calls++
	f.repo, f.version = repoID, versionID
	return f.v, f.err
}

func (f *fakeMemory) Facts(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID, path string) (*service.MemoryFileFacts, error) {
	f.calls++
	f.repo, f.path = repoID, path
	return f.facts, f.err
}

func (f *fakeMemory) Graph(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID) (*service.MemoryGraph, error) {
	f.calls++
	f.repo = repoID
	return f.graph, f.err
}

func (f *fakeMemory) RetryFailedFacts(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID) (int, error) {
	f.calls++
	f.repo = repoID
	return f.retried, f.err
}

func (f *fakeMemory) RequestFactsRebuild(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID) error {
	f.calls++
	f.repo = repoID
	return f.err
}

func (f *fakeMemory) Proposals(_ context.Context, _ *model.AuthInfo, repoID uuid.UUID) ([]service.MemoryProposalView, error) {
	f.calls++
	f.repo = repoID
	return f.proposals, f.err
}

func (f *fakeMemory) AcceptProposal(_ context.Context, _ *model.AuthInfo, repoID, id uuid.UUID) ([]model.MemoryVersion, error) {
	f.calls++
	f.repo, f.proposalID, f.proposalOp = repoID, id, "accept"
	return f.accepted, f.err
}

func (f *fakeMemory) RejectProposal(_ context.Context, _ *model.AuthInfo, repoID, id uuid.UUID) error {
	f.calls++
	f.repo, f.proposalID, f.proposalOp = repoID, id, "reject"
	return f.err
}

func (f *fakeMemory) RegenerateProposal(_ context.Context, _ *model.AuthInfo, repoID, id uuid.UUID) error {
	f.calls++
	f.repo, f.proposalID, f.proposalOp = repoID, id, "regenerate"
	return f.err
}

func (f *fakeMemory) Search(_ context.Context, _ *model.AuthInfo, query string, repoID *uuid.UUID, limit int) (*service.MemorySearchResult, error) {
	f.calls++
	f.query, f.searchRepo, f.limit = query, repoID, limit
	return f.search, f.err
}

// serveMemory sends a request through a chi router wired like main.go, with
// a user in the context unless noAuth.
func serveMemory(f *fakeMemory, method, target, body string, noAuth bool) *httptest.ResponseRecorder {
	h := NewMemoryHandler(f)
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if !noAuth {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), &model.AuthInfo{UserID: uuid.New()}))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Route("/api/v1/"+PathRepositories+"/{repoId}/"+PathMemories, func(r chi.Router) {
		r.Get("/", h.List)
		r.Get("/file", h.GetFile)
		r.Put("/file", h.PutFile)
		r.Delete("/file", h.DeleteFile)
		r.Get("/versions", h.ListVersions)
		r.Get("/versions/{versionId}", h.GetVersion)
		r.Get("/facts", h.Facts)
		r.Get("/graph", h.Graph)
		r.Post("/facts/retry", h.RetryFacts)
		r.Get("/proposals", h.Proposals)
		r.Post("/proposals/{proposalId}/accept", h.AcceptProposal)
		r.Post("/proposals/{proposalId}/reject", h.RejectProposal)
		r.Post("/proposals/{proposalId}/regenerate", h.RegenerateProposal)
	})
	r.Post("/api/v1/admin/"+PathRepositories+"/{repoId}/"+PathMemories+"/rebuild", h.RebuildFacts)
	r.Get("/api/v1/"+PathMemories+"/search", h.Search)
	var rd *strings.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	var req *http.Request
	if rd != nil {
		req = httptest.NewRequest(method, target, rd)
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func memBase(repo uuid.UUID) string { return "/api/v1/repositories/" + repo.String() + "/memories" }

func decodeData(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body.String(), err)
	}
	return body.Data
}

func sampleVersion(content *string) *model.MemoryVersion {
	hash := "abc"
	ws, name := "weaver", "Loom Agent"
	uid := uuid.New()
	return &model.MemoryVersion{
		ID: uuid.New(), Path: "a.md", Version: 3, Content: content, ContentHash: &hash,
		Author: model.MemoryAuthorClaude, UserID: &uid, UserDisplayName: &name, LoomWorkspace: &ws,
		CreatedAt: time.Date(2026, 12, 3, 19, 0, 0, 0, time.FixedZone("x", 2*3600)),
	}
}

func TestMemoryHandler_List(t *testing.T) {
	c := "---\nname: A\n---\n"
	f := &fakeMemory{set: &service.MemorySet{Files: []model.MemoryVersion{*sampleVersion(&c)}, Index: "- [A](a.md)\n"}}
	repo := uuid.New()
	rec := serveMemory(f, http.MethodGet, memBase(repo), "", false)
	if rec.Code != http.StatusOK || f.repo != repo {
		t.Fatalf("status %d, repo %v", rec.Code, f.repo)
	}
	data := decodeData(t, rec)
	if data["index"] != "- [A](a.md)\n" || data["index_truncated"] != false {
		t.Errorf("index fields: %v", data)
	}
	files := data["files"].([]any)
	file := files[0].(map[string]any)
	for k, want := range map[string]any{
		"path": "a.md", "version": float64(3), "content": c, "content_hash": "abc", "author": "claude",
		"updated_at": "2026-12-03T17:00:00Z",
	} {
		if file[k] != want {
			t.Errorf("file[%s] = %v, want %v", k, file[k], want)
		}
	}
	if file["version_id"] == nil {
		t.Errorf("version_id missing")
	}
}

func TestMemoryHandler_ListCanWrite(t *testing.T) {
	for _, want := range []bool{true, false} {
		f := &fakeMemory{set: &service.MemorySet{CanWrite: want}}
		rec := serveMemory(f, http.MethodGet, memBase(uuid.New()), "", false)
		if got := decodeData(t, rec)["can_write"]; got != want {
			t.Errorf("can_write = %v, want %v", got, want)
		}
	}
}

// ever_written is always sent, false included: Loom reads a reply without
// it as an older Weaver's and skips its one-time import.
func TestMemoryHandler_ListEverWritten(t *testing.T) {
	for _, want := range []bool{false, true} {
		f := &fakeMemory{set: &service.MemorySet{EverWritten: want}}
		rec := serveMemory(f, http.MethodGet, memBase(uuid.New()), "", false)
		got, ok := decodeData(t, rec)["ever_written"]
		if !ok || got != want {
			t.Errorf("ever_written = %v (present %v), want %v", got, ok, want)
		}
	}
}

func tombstone(path string) model.MemoryVersion {
	v := *sampleVersion(nil)
	v.Path, v.Deleted, v.Content = path, true, nil
	return v
}

func TestMemoryHandler_ListIncludeDeleted(t *testing.T) {
	f := &fakeMemory{set: &service.MemorySet{Deleted: []model.MemoryVersion{tombstone("gone.md")}}}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"?include_deleted=true", "", false)
	if rec.Code != http.StatusOK || !f.includeDeleted {
		t.Fatalf("status %d, includeDeleted %v", rec.Code, f.includeDeleted)
	}
	deleted := decodeData(t, rec)["deleted_files"].([]any)
	if len(deleted) != 1 {
		t.Fatalf("deleted_files = %v", deleted)
	}
	d := deleted[0].(map[string]any)
	for k, want := range map[string]any{"path": "gone.md", "version": float64(3), "author": "claude", "deleted_at": "2026-12-03T17:00:00Z"} {
		if d[k] != want {
			t.Errorf("deleted_files[0][%s] = %v, want %v", k, d[k], want)
		}
	}
	if d["version_id"] == nil {
		t.Errorf("version_id missing")
	}
	if _, has := d["content"]; has {
		t.Errorf("a tombstone entry carries content")
	}
}

func TestMemoryHandler_ListIncludeDeletedEmptyIsArray(t *testing.T) {
	f := &fakeMemory{set: &service.MemorySet{}}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"?include_deleted=true", "", false)
	if !strings.Contains(rec.Body.String(), `"deleted_files":[]`) {
		t.Errorf("body = %s, want an empty deleted_files array", rec.Body.String())
	}
}

func TestMemoryHandler_ListNoDeletedKeyByDefault(t *testing.T) {
	for _, q := range []string{"", "?include_deleted=1", "?include_deleted=false"} {
		f := &fakeMemory{set: &service.MemorySet{}}
		rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+q, "", false)
		if _, has := decodeData(t, rec)["deleted_files"]; has || f.includeDeleted {
			t.Errorf("%q: deleted_files present = %v, includeDeleted = %v, want neither", q, has, f.includeDeleted)
		}
	}
}

func TestMemoryHandler_ListFilesNeverTombstones(t *testing.T) {
	c := "live"
	f := &fakeMemory{set: &service.MemorySet{
		Files:   []model.MemoryVersion{*sampleVersion(&c)},
		Deleted: []model.MemoryVersion{tombstone("gone.md")},
	}}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"?include_deleted=true", "", false)
	files := decodeData(t, rec)["files"].([]any)
	if len(files) != 1 || files[0].(map[string]any)["path"] != "a.md" {
		t.Errorf("files = %v, want only the live file", files)
	}
}

func TestMemoryHandler_ListEmptyIsArray(t *testing.T) {
	f := &fakeMemory{set: &service.MemorySet{}}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New()), "", false)
	if !strings.Contains(rec.Body.String(), `"files":[]`) {
		t.Errorf("body = %s, want an empty files array", rec.Body.String())
	}
}

func TestMemoryHandler_GetFile(t *testing.T) {
	c := "hello"
	f := &fakeMemory{v: sampleVersion(&c)}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/file?path=sub/a.md", "", false)
	if rec.Code != http.StatusOK || f.path != "sub/a.md" {
		t.Fatalf("status %d, path %q", rec.Code, f.path)
	}
	data := decodeData(t, rec)
	user := data["user"].(map[string]any)
	if data["content"] != "hello" || user["display_name"] != "Loom Agent" || data["loom_workspace"] != "weaver" ||
		data["created_at"] != "2026-12-03T17:00:00Z" || data["deleted"] != false {
		t.Errorf("data = %v", data)
	}
	if v, ok := data["loom_session"]; !ok || v != nil {
		t.Errorf("loom_session should be null, got %v (present %v)", v, ok)
	}
}

func TestMemoryHandler_UserNullWhenGone(t *testing.T) {
	c := "x"
	v := sampleVersion(&c)
	v.UserID, v.UserDisplayName = nil, nil
	rec := serveMemory(&fakeMemory{v: v}, http.MethodGet, memBase(uuid.New())+"/file?path=a.md", "", false)
	if u, ok := decodeData(t, rec)["user"]; !ok || u != nil {
		t.Errorf("user = %v, want null", u)
	}
}

func TestMemoryHandler_PutCreated(t *testing.T) {
	c := "body"
	f := &fakeMemory{v: sampleVersion(&c), created: true}
	rec := serveMemory(f, http.MethodPut, memBase(uuid.New())+"/file?path=a.md",
		`{"content":"body","loom_workspace":"weaver","loom_session":"s1","agent":"claude-code"}`, false)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if f.path != "a.md" || f.content != "body" || *f.meta.LoomWorkspace != "weaver" || *f.meta.LoomSession != "s1" || *f.meta.Agent != "claude-code" {
		t.Errorf("service got path %q content %q meta %+v", f.path, f.content, f.meta)
	}
	if decodeData(t, rec)["content"] != "body" {
		t.Errorf("response lacks content")
	}
}

func TestMemoryHandler_PutUnchanged(t *testing.T) {
	c := "body"
	f := &fakeMemory{v: sampleVersion(&c), created: false}
	rec := serveMemory(f, http.MethodPut, memBase(uuid.New())+"/file?path=a.md", `{"content":"body"}`, false)
	if rec.Code != http.StatusOK {
		t.Errorf("status %d, want 200", rec.Code)
	}
	if f.meta.LoomWorkspace != nil || f.meta.Agent != nil {
		t.Errorf("absent metadata should reach the service as nil: %+v", f.meta)
	}
}

func TestMemoryHandler_PutMissingContent(t *testing.T) {
	f := &fakeMemory{}
	rec := serveMemory(f, http.MethodPut, memBase(uuid.New())+"/file?path=a.md", `{}`, false)
	if rec.Code != http.StatusBadRequest || errorKeyOf(t, rec) != "memory_content_invalid" || f.calls != 0 {
		t.Errorf("status %d key %q calls %d", rec.Code, errorKeyOf(t, rec), f.calls)
	}
	rec = serveMemory(f, http.MethodPut, memBase(uuid.New())+"/file?path=a.md", `{"content":`, false)
	if rec.Code != http.StatusBadRequest || f.calls != 0 {
		t.Errorf("malformed JSON: status %d calls %d", rec.Code, f.calls)
	}
}

func TestMemoryHandler_DeleteNoBody(t *testing.T) {
	f := &fakeMemory{}
	rec := serveMemory(f, http.MethodDelete, memBase(uuid.New())+"/file?path=a.md", "", false)
	if rec.Code != http.StatusNoContent || f.path != "a.md" {
		t.Errorf("status %d path %q", rec.Code, f.path)
	}
}

func TestMemoryHandler_DeleteWithMeta(t *testing.T) {
	f := &fakeMemory{}
	rec := serveMemory(f, http.MethodDelete, memBase(uuid.New())+"/file?path=a.md", `{"agent":"claude-code"}`, false)
	if rec.Code != http.StatusNoContent || f.meta.Agent == nil || *f.meta.Agent != "claude-code" {
		t.Errorf("status %d meta %+v", rec.Code, f.meta)
	}
	rec = serveMemory(&fakeMemory{}, http.MethodDelete, memBase(uuid.New())+"/file?path=a.md", `{bad`, false)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("malformed body: status %d", rec.Code)
	}
}

func TestMemoryHandler_ListVersions(t *testing.T) {
	next := uuid.New()
	f := &fakeMemory{page: &service.MemoryVersionPage{
		Versions:   []model.MemoryVersion{*sampleVersion(nil)},
		NextCursor: &next,
	}}
	cursor := uuid.New()
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/versions?path=a.md&cursor="+cursor.String()+"&limit=abc", "", false)
	if rec.Code != http.StatusOK || f.cursor == nil || *f.cursor != cursor || f.limit != 0 || f.path != "a.md" {
		t.Fatalf("status %d cursor %v limit %d path %q", rec.Code, f.cursor, f.limit, f.path)
	}
	data := decodeData(t, rec)
	if data["next_cursor"] != next.String() {
		t.Errorf("next_cursor = %v", data["next_cursor"])
	}
	entry := data["versions"].([]any)[0].(map[string]any)
	if _, ok := entry["content"]; ok {
		t.Errorf("history entry carries content")
	}
}

func TestMemoryHandler_ListVersionsLimitAndNoCursor(t *testing.T) {
	f := &fakeMemory{page: &service.MemoryVersionPage{}}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/versions?path=a.md&limit=20", "", false)
	if rec.Code != http.StatusOK || f.limit != 20 || f.cursor != nil {
		t.Errorf("status %d limit %d cursor %v", rec.Code, f.limit, f.cursor)
	}
	data := decodeData(t, rec)
	if v, ok := data["next_cursor"]; !ok || v != nil {
		t.Errorf("next_cursor = %v, want null", v)
	}
	if !strings.Contains(rec.Body.String(), `"versions":[]`) {
		t.Errorf("versions should be an empty array: %s", rec.Body.String())
	}
}

func TestMemoryHandler_ListVersionsBadCursor(t *testing.T) {
	f := &fakeMemory{}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/versions?path=a.md&cursor=nope", "", false)
	if rec.Code != http.StatusNotFound || errorKeyOf(t, rec) != "memory_version_not_found" || f.calls != 0 {
		t.Errorf("status %d key %q calls %d", rec.Code, errorKeyOf(t, rec), f.calls)
	}
}

func TestMemoryHandler_GetVersionTombstone(t *testing.T) {
	v := sampleVersion(nil)
	v.Deleted, v.ContentHash = true, nil
	f := &fakeMemory{v: v}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/versions/"+v.ID.String(), "", false)
	if rec.Code != http.StatusOK || f.version != v.ID {
		t.Fatalf("status %d version %v", rec.Code, f.version)
	}
	data := decodeData(t, rec)
	if c, ok := data["content"]; !ok || c != nil || data["deleted"] != true {
		t.Errorf("content = %v (present %v), deleted = %v", c, ok, data["deleted"])
	}
}

func TestMemoryHandler_GetVersionBadID(t *testing.T) {
	f := &fakeMemory{}
	rec := serveMemory(f, http.MethodGet, memBase(uuid.New())+"/versions/nope", "", false)
	if rec.Code != http.StatusNotFound || errorKeyOf(t, rec) != "memory_version_not_found" || f.calls != 0 {
		t.Errorf("status %d key %q", rec.Code, errorKeyOf(t, rec))
	}
}

func TestMemoryHandler_Errors(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		key    string
	}{
		{"repo not found", model.ErrNotFound, http.StatusNotFound, ""},
		{"file not found", model.NewKeyedError(model.ErrNotFound, "memory_file_not_found", "m", nil), http.StatusNotFound, "memory_file_not_found"},
		{"validation", model.NewKeyedError(model.ErrValidation, "memory_path_invalid", "m", nil), http.StatusBadRequest, "memory_path_invalid"},
		{"forbidden", model.NewKeyedError(model.ErrForbidden, "memory_write_forbidden", "m", nil), http.StatusForbidden, "memory_write_forbidden"},
		{"conflict", model.NewKeyedError(model.ErrConflict, "memory_file_limit_reached", "m", nil), http.StatusConflict, "memory_file_limit_reached"},
		{"other", errors.New("boom"), http.StatusInternalServerError, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := serveMemory(&fakeMemory{err: c.err}, http.MethodPut, memBase(uuid.New())+"/file?path=a.md", `{"content":"x"}`, false)
			if rec.Code != c.status || errorKeyOf(t, rec) != c.key {
				t.Errorf("status %d key %q; want %d %q", rec.Code, errorKeyOf(t, rec), c.status, c.key)
			}
			if c.name == "repo not found" && !strings.Contains(rec.Body.String(), "repository not found") {
				t.Errorf("body = %s", rec.Body.String())
			}
			if c.name == "other" && strings.Contains(rec.Body.String(), "boom") {
				t.Errorf("internal error text leaked: %s", rec.Body.String())
			}
		})
	}
}

func TestMemoryHandler_EveryRouteMapsErrors(t *testing.T) {
	repo := uuid.New()
	for _, r := range []struct{ method, target, body string }{
		{http.MethodGet, memBase(repo), ""},
		{http.MethodGet, memBase(repo) + "/file?path=a.md", ""},
		{http.MethodDelete, memBase(repo) + "/file?path=a.md", ""},
		{http.MethodGet, memBase(repo) + "/versions?path=a.md", ""},
		{http.MethodGet, memBase(repo) + "/versions/" + uuid.NewString(), ""},
	} {
		rec := serveMemory(&fakeMemory{err: model.ErrNotFound}, r.method, r.target, r.body, false)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s %s: status %d, want 404", r.method, r.target, rec.Code)
		}
	}
}

func TestMemoryHandler_BadRepoIDAndNoAuth(t *testing.T) {
	f := &fakeMemory{}
	if rec := serveMemory(f, http.MethodGet, "/api/v1/repositories/nope/memories", "", false); rec.Code != http.StatusNotFound {
		t.Errorf("bad repo id: status %d", rec.Code)
	}
	if rec := serveMemory(f, http.MethodGet, memBase(uuid.New()), "", true); rec.Code != http.StatusUnauthorized {
		t.Errorf("no auth: status %d", rec.Code)
	}
	if f.calls != 0 {
		t.Errorf("service called %d times", f.calls)
	}
}

func searchHits() []model.MemorySearchHit {
	repo := uuid.New()
	user, name, agent := uuid.New(), "Loom Agent", "claude-code"
	deletedAt := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	mk := func(path string, version int, userID *uuid.UUID, userName, agent *string) model.MemoryVersion {
		return model.MemoryVersion{
			ID: uuid.New(), Path: path, Version: version, Author: model.MemoryAuthorClaude,
			UserID: userID, UserDisplayName: userName, Agent: agent,
			CreatedAt: time.Date(2026, 12, 3, 19, 0, 0, 0, time.FixedZone("x", 2*3600)),
		}
	}
	return []model.MemorySearchHit{
		{Version: mk("feedback/a.md", 4, &user, &name, &agent), RepoID: repo, RepoName: "weaver", NamespaceSlug: "aidan",
			CurrentVersion: 4, Status: "current", Snippet: "a **rollback**"},
		{Version: mk("b.md", 2, &user, &name, nil), RepoID: repo, RepoName: "weaver", NamespaceSlug: "aidan",
			CurrentVersion: 5, Status: "superseded", Snippet: "b"},
		{Version: mk("c.md", 3, nil, nil, nil), RepoID: repo, RepoName: "weaver", NamespaceSlug: "aidan",
			CurrentVersion: 3, Status: "deleted", DeletedAt: &deletedAt, Snippet: "c"},
	}
}

func TestMemoryHandler_Search(t *testing.T) {
	hits := searchHits()
	f := &fakeMemory{search: &service.MemorySearchResult{Hits: hits}}
	rec := serveMemory(f, http.MethodGet, "/api/v1/memories/search?q=%20migration%20rollback%20", "", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if f.query != "migration rollback" || f.searchRepo != nil || f.limit != 0 {
		t.Errorf("service got query %q repo %v limit %d", f.query, f.searchRepo, f.limit)
	}
	data := decodeData(t, rec)
	if data["truncated"] != false {
		t.Errorf("truncated = %v", data["truncated"])
	}
	results := data["results"].([]any)
	if len(results) != 3 {
		t.Fatalf("results = %d", len(results))
	}

	r0 := results[0].(map[string]any)
	repo := r0["repository"].(map[string]any)
	if repo["id"] != hits[0].RepoID.String() || repo["name"] != "weaver" || repo["namespace_slug"] != "aidan" {
		t.Errorf("repository = %v", repo)
	}
	user := r0["user"].(map[string]any)
	if user["display_name"] != "Loom Agent" || user["id"] != hits[0].Version.UserID.String() {
		t.Errorf("user = %v", user)
	}
	for k, want := range map[string]any{
		"path": "feedback/a.md", "version_id": hits[0].Version.ID.String(), "version": float64(4),
		"current_version": float64(4), "status": "current", "author": "claude", "agent": "claude-code",
		"created_at": "2026-12-03T17:00:00Z", "deleted_at": nil, "snippet": "a **rollback**",
	} {
		if got, ok := r0[k]; !ok || got != want {
			t.Errorf("results[0][%q] = %v (present %v), want %v", k, got, ok, want)
		}
	}

	r1 := results[1].(map[string]any)
	if r1["status"] != "superseded" || r1["version"] != float64(2) || r1["current_version"] != float64(5) {
		t.Errorf("superseded = %v", r1)
	}
	if v, ok := r1["agent"]; !ok || v != nil {
		t.Errorf("agent = %v (present %v), want null", v, ok)
	}

	r2 := results[2].(map[string]any)
	if r2["status"] != "deleted" {
		t.Errorf("status = %v", r2["status"])
	}
	if s, ok := r2["deleted_at"].(string); !ok || s != "2026-12-04T09:00:00Z" {
		t.Errorf("deleted_at = %v", r2["deleted_at"])
	}
	if v, ok := r2["user"]; !ok || v != nil {
		t.Errorf("user = %v (present %v), want null", v, ok)
	}
}

func TestMemoryHandler_SearchEmptyIsArray(t *testing.T) {
	f := &fakeMemory{search: &service.MemorySearchResult{}}
	rec := serveMemory(f, http.MethodGet, "/api/v1/memories/search?q=x", "", false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"results":[]`) {
		t.Errorf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func TestMemoryHandler_SearchFacts(t *testing.T) {
	repo, factID, replID, vA, vB := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f := &fakeMemory{search: &service.MemorySearchResult{Facts: service.MemoryFactResults{
		Mode: service.MemoryFactModeHybrid, Truncated: true,
		Hits: []service.MemoryFactHit{{
			MemoryFactStatus: service.MemoryFactStatus{
				Fact: service.MemoryFact{
					ID: factID, Fact: "dev DB is shared", Valid: false,
					Sources:       []service.MemoryFactSource{{Path: "feedback-db.md", Version: 1, VersionID: vA}},
					InvalidatedBy: &service.MemoryFactSource{Path: "db-setup.md", Version: 1, VersionID: vB},
					ReplacedBy:    []service.MemoryFactRef{{ID: replID, Fact: "tests: run on a worktree DB"}},
				},
				CurrentIn: []string{},
			},
			RepoID: repo, RepoName: "weaver", NamespaceSlug: "aidan",
		}},
	}}}
	rec := serveMemory(f, http.MethodGet, "/api/v1/memories/search?q=dev+db", "", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	facts := decodeData(t, rec)["facts"].(map[string]any)
	if facts["mode"] != "hybrid" || facts["truncated"] != true {
		t.Errorf("facts = %v", facts)
	}
	results := facts["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("results = %d", len(results))
	}
	r0 := results[0].(map[string]any)
	for k, want := range map[string]any{
		"id": factID.String(), "kind": "memory", "fact": "dev DB is shared", "valid": false,
	} {
		if r0[k] != want {
			t.Errorf("results[0][%q] = %v, want %v", k, r0[k], want)
		}
	}
	if cur, ok := r0["current_in"].([]any); !ok || len(cur) != 0 {
		t.Errorf("current_in = %v", r0["current_in"])
	}
	rp := r0["repository"].(map[string]any)
	if rp["id"] != repo.String() || rp["name"] != "weaver" || rp["namespace_slug"] != "aidan" {
		t.Errorf("repository = %v", rp)
	}
	inv := r0["invalidated_by"].(map[string]any)
	if inv["path"] != "db-setup.md" || inv["version"] != float64(1) || inv["version_id"] != vB.String() {
		t.Errorf("invalidated_by = %v", inv)
	}
	rb := r0["replaced_by"].([]any)[0].(map[string]any)
	if rb["id"] != replID.String() || rb["fact"] != "tests: run on a worktree DB" {
		t.Errorf("replaced_by = %v", rb)
	}
	src := r0["sources"].([]any)[0].(map[string]any)
	if src["path"] != "feedback-db.md" || src["version_id"] != vA.String() {
		t.Errorf("sources = %v", src)
	}
}

func TestMemoryHandler_SearchFactsEmptyArrays(t *testing.T) {
	f := &fakeMemory{search: &service.MemorySearchResult{Facts: service.MemoryFactResults{Mode: service.MemoryFactModeOff}}}
	rec := serveMemory(f, http.MethodGet, "/api/v1/memories/search?q=x", "", false)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"facts":{"mode":"off","results":[],"truncated":false}`) {
		t.Errorf("status %d body %s", rec.Code, rec.Body.String())
	}

	f = &fakeMemory{search: &service.MemorySearchResult{Facts: service.MemoryFactResults{
		Mode: service.MemoryFactModeKeyword,
		Hits: []service.MemoryFactHit{{
			MemoryFactStatus: service.MemoryFactStatus{Fact: service.MemoryFact{ID: uuid.New(), Fact: "f", Valid: true}},
			RepoID:           uuid.New(), RepoName: "weaver", NamespaceSlug: "aidan",
		}},
	}}}
	rec = serveMemory(f, http.MethodGet, "/api/v1/memories/search?q=x", "", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"current_in":[]`, `"sources":[]`, `"replaced_by":[]`, `"invalidated_by":null`} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s: %s", want, body)
		}
	}
}

func TestMemoryHandler_SearchPassesRepoAndLimit(t *testing.T) {
	id := uuid.New()
	f := &fakeMemory{search: &service.MemorySearchResult{Truncated: true}}
	rec := serveMemory(f, http.MethodGet, "/api/v1/memories/search?q=x&repository_id="+id.String()+"&limit=5", "", false)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if f.searchRepo == nil || *f.searchRepo != id || f.limit != 5 {
		t.Errorf("service got repo %v limit %d", f.searchRepo, f.limit)
	}
	if decodeData(t, rec)["truncated"] != true {
		t.Errorf("truncated not true: %s", rec.Body.String())
	}
}

func TestMemoryHandler_SearchBadParams(t *testing.T) {
	for _, c := range []struct{ name, query string }{
		{"missing q", ""},
		{"blank q", "q=%20%20"},
		{"q too long", "q=" + strings.Repeat("a", service.MemorySearchMaxQueryBytes+1)},
		{"bad repository_id", "q=x&repository_id=nope"},
		{"bad limit", "q=x&limit=abc"},
		{"NUL byte in q", "q=%00abc"},
		{"invalid UTF-8 in q", "q=%FF"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeMemory{search: &service.MemorySearchResult{}}
			rec := serveMemory(f, http.MethodGet, "/api/v1/memories/search?"+c.query, "", false)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Code != CodeValidationError {
				t.Errorf("code %q (%v), body %s", body.Error.Code, err, rec.Body.String())
			}
			if f.calls != 0 {
				t.Errorf("service called %d times", f.calls)
			}
		})
	}
}

func TestMemoryHandler_SearchQueryAtLimitAccepted(t *testing.T) {
	f := &fakeMemory{search: &service.MemorySearchResult{}}
	rec := serveMemory(f, http.MethodGet, "/api/v1/memories/search?q="+strings.Repeat("a", service.MemorySearchMaxQueryBytes), "", false)
	if rec.Code != http.StatusOK || f.calls != 1 {
		t.Errorf("status %d calls %d", rec.Code, f.calls)
	}
}

func TestMemoryHandler_SearchNotFound(t *testing.T) {
	rec := serveMemory(&fakeMemory{err: model.ErrNotFound}, http.MethodGet, "/api/v1/memories/search?q=x", "", false)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status %d", rec.Code)
	}
}

func TestMemoryHandler_SearchNoAuth(t *testing.T) {
	f := &fakeMemory{}
	rec := serveMemory(f, http.MethodGet, "/api/v1/memories/search?q=x", "", true)
	if rec.Code != http.StatusUnauthorized || f.calls != 0 {
		t.Errorf("status %d calls %d", rec.Code, f.calls)
	}
}
