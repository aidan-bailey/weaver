package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// fakeRepoCode records the arguments of the last call and returns canned results.
type fakeRepoCode struct {
	calls int
	repo  uuid.UUID
	info  *model.AuthInfo
	ref   string
	path  string
	query string

	recursive bool
	rng       model.CodeFileRange
	opts      model.CodeSearchOptions

	branches *service.RepoCodeBranches
	at       *service.RepoCodeAt
	tree     *model.CodeTree
	file     *model.CodeFile
	search   *model.CodeSearchResult
	err      error

	symbolName string
	symbolQ    model.CodeSymbolQuery
	overview   *model.CodeSymbolOverview
	matches    *model.CodeSymbolMatches
	references *model.CodeSymbolReferences

	base, head string
	compare    *service.RepoCodeCompare
}

func (f *fakeRepoCode) Compare(_ context.Context, info *model.AuthInfo, id uuid.UUID, base, head string) (*service.RepoCodeCompare, error) {
	f.calls++
	f.info, f.repo, f.base, f.head = info, id, base, head
	return f.compare, f.err
}

func (f *fakeRepoCode) Branches(_ context.Context, info *model.AuthInfo, id uuid.UUID) (*service.RepoCodeBranches, error) {
	f.calls++
	f.info, f.repo = info, id
	return f.branches, f.err
}

func (f *fakeRepoCode) Tree(_ context.Context, info *model.AuthInfo, id uuid.UUID, ref, path string, recursive bool) (*service.RepoCodeAt, *model.CodeTree, error) {
	f.calls++
	f.info, f.repo, f.ref, f.path, f.recursive = info, id, ref, path, recursive
	return f.at, f.tree, f.err
}

func (f *fakeRepoCode) File(_ context.Context, info *model.AuthInfo, id uuid.UUID, ref, path string, rng model.CodeFileRange) (*service.RepoCodeAt, *model.CodeFile, error) {
	f.calls++
	f.info, f.repo, f.ref, f.path, f.rng = info, id, ref, path, rng
	return f.at, f.file, f.err
}

func (f *fakeRepoCode) Search(_ context.Context, info *model.AuthInfo, id uuid.UUID, ref, query string, opts model.CodeSearchOptions) (*service.RepoCodeAt, *model.CodeSearchResult, error) {
	f.calls++
	f.info, f.repo, f.ref, f.query, f.opts = info, id, ref, query, opts
	return f.at, f.search, f.err
}

func (f *fakeRepoCode) Symbols(_ context.Context, info *model.AuthInfo, id uuid.UUID, path string) (*service.RepoCodeAt, *model.CodeSymbolOverview, error) {
	f.calls++
	f.info, f.repo, f.path = info, id, path
	return f.at, f.overview, f.err
}

func (f *fakeRepoCode) FindSymbols(_ context.Context, info *model.AuthInfo, id uuid.UUID, q model.CodeSymbolQuery) (*service.RepoCodeAt, *model.CodeSymbolMatches, error) {
	f.calls++
	f.info, f.repo, f.symbolQ = info, id, q
	return f.at, f.matches, f.err
}

func (f *fakeRepoCode) SymbolReferences(_ context.Context, info *model.AuthInfo, id uuid.UUID, name, path string) (*service.RepoCodeAt, *model.CodeSymbolReferences, error) {
	f.calls++
	f.info, f.repo, f.symbolName, f.path = info, id, name, path
	return f.at, f.references, f.err
}

func repoCodeAt() *service.RepoCodeAt {
	synced := time.Date(2026, 12, 3, 9, 30, 0, 0, time.FixedZone("x", 2*3600))
	return &service.RepoCodeAt{Ref: "main", Commit: "abc123", SyncedAt: &synced}
}

// serveRepoCode sends a GET through a chi router wired like main.go, with info
// in the context (none when nil).
func serveRepoCode(f *fakeRepoCode, info *model.AuthInfo, target string) *httptest.ResponseRecorder {
	h := NewRepoCodeHandler(f)
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if info != nil {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Route("/api/v1/"+PathRepositories+"/{repoId}", func(r chi.Router) {
		r.Get("/branches", h.Branches)
		r.Get("/tree", h.Tree)
		r.Get("/file", h.File)
		r.Get("/compare", h.Compare)
		r.Get("/search", h.Search)
		r.Get("/symbols", h.Symbols)
		r.Get("/symbols/find", h.FindSymbols)
		r.Get("/symbols/references", h.SymbolReferences)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

func repoCodeData(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding %s: %v", w.Body, err)
	}
	return resp.Data
}

func repoCodeURL(id uuid.UUID, route string) string {
	return "/api/v1/" + PathRepositories + "/" + id.String() + "/" + route
}

func TestRepoCodeHandler_File(t *testing.T) {
	id := uuid.New()
	info := &model.AuthInfo{UserID: uuid.New()}
	f := &fakeRepoCode{at: repoCodeAt(), file: &model.CodeFile{
		Size: 12, Content: "# Weaver\n", TotalLines: 40, StartLine: 1, EndLine: 1,
	}}
	w := serveRepoCode(f, info, repoCodeURL(id, "file")+"?path=README.md&ref=main&start_line=1&end_line=1")
	data := repoCodeData(t, w)

	want := map[string]any{
		"ref": "main", "commit": "abc123", "path": "README.md", "size": float64(12),
		"binary": false, "content": "# Weaver\n", "total_lines": float64(40),
		"start_line": float64(1), "end_line": float64(1), "truncated": false,
		"synced_at": "2026-12-03T07:30:00Z",
	}
	if len(data) != len(want) {
		t.Errorf("data has %d fields, want %d: %v", len(data), len(want), data)
	}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("%s = %v, want %v", k, data[k], v)
		}
	}
	if f.repo != id || f.info != info || f.ref != "main" || f.path != "README.md" {
		t.Errorf("service got repo=%v info=%v ref=%q path=%q", f.repo, f.info, f.ref, f.path)
	}
	if f.rng != (model.CodeFileRange{StartLine: 1, EndLine: 1}) {
		t.Errorf("range = %+v", f.rng)
	}
}

func TestRepoCodeHandler_File_BinaryOmitsContent(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), file: &model.CodeFile{Size: 2048, Binary: true}}
	data := repoCodeData(t, serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "file")+"?path=a.png"))
	if _, ok := data["content"]; ok {
		t.Errorf("binary file carries content: %v", data["content"])
	}
	if data["binary"] != true {
		t.Errorf("binary = %v", data["binary"])
	}
}

func TestRepoCodeHandler_File_EmptyTextFileKeepsContent(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), file: &model.CodeFile{}}
	data := repoCodeData(t, serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "file")+"?path=empty.txt"))
	if c, ok := data["content"]; !ok || c != "" {
		t.Errorf("content = %v (present %v), want empty string", c, ok)
	}
}

func TestRepoCodeHandler_Branches(t *testing.T) {
	id := uuid.New()
	synced := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	f := &fakeRepoCode{branches: &service.RepoCodeBranches{
		DefaultBranch: "main",
		Branches:      []model.CodeBranch{{Name: "main", Commit: "c1"}, {Name: "dev", Commit: "c2"}},
		Tags:          []model.CodeBranch{{Name: "v1", Commit: "t1"}},
		Truncated:     true,
		SyncedAt:      &synced,
	}}
	data := repoCodeData(t, serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(id, "branches")))
	if len(data) != 5 || data["default_branch"] != "main" || data["synced_at"] != "2026-12-03T09:00:00Z" {
		t.Errorf("data = %v", data)
	}
	bs, _ := data["branches"].([]any)
	if len(bs) != 2 {
		t.Fatalf("branches = %v", data["branches"])
	}
	b1 := bs[1].(map[string]any)
	if len(b1) != 2 || b1["name"] != "dev" || b1["commit"] != "c2" {
		t.Errorf("branch = %v", b1)
	}
	if data["truncated"] != true {
		t.Errorf("truncated = %v, want true", data["truncated"])
	}
	ts, _ := data["tags"].([]any)
	if len(ts) != 1 {
		t.Fatalf("tags = %v", data["tags"])
	}
	if t0 := ts[0].(map[string]any); len(t0) != 2 || t0["name"] != "v1" || t0["commit"] != "t1" {
		t.Errorf("tag = %v", t0)
	}
	if f.repo != id {
		t.Errorf("repo = %v", f.repo)
	}
}

func TestRepoCodeHandler_Branches_EmptyIsArray(t *testing.T) {
	f := &fakeRepoCode{branches: &service.RepoCodeBranches{DefaultBranch: "main"}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "branches"))
	data := repoCodeData(t, w)
	if bs, ok := data["branches"].([]any); !ok || len(bs) != 0 {
		t.Errorf("branches = %#v, want []", data["branches"])
	}
	if ts, ok := data["tags"].([]any); !ok || len(ts) != 0 {
		t.Errorf("tags = %#v, want []", data["tags"])
	}
	if data["truncated"] != false {
		t.Errorf("truncated = %#v, want false", data["truncated"])
	}
	if v, ok := data["synced_at"]; !ok || v != nil {
		t.Errorf("synced_at = %#v, want null", v)
	}
}

func TestRepoCodeHandler_Tree(t *testing.T) {
	size := int64(7)
	f := &fakeRepoCode{at: repoCodeAt(), tree: &model.CodeTree{
		Path: "docs",
		Entries: []model.CodeTreeEntry{
			{Path: "src", Type: model.CodeEntryDir},
			{Path: "README.md", Type: model.CodeEntryFile, Size: &size},
		},
		Truncated: true,
	}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "tree")+"?ref=dev&path=docs&recursive=true")
	data := repoCodeData(t, w)
	if data["ref"] != "main" || data["commit"] != "abc123" || data["path"] != "docs" ||
		data["truncated"] != true || data["synced_at"] != "2026-12-03T07:30:00Z" {
		t.Errorf("data = %v", data)
	}
	es := data["entries"].([]any)
	if len(es) != 2 {
		t.Fatalf("entries = %v", es)
	}
	dir, file := es[0].(map[string]any), es[1].(map[string]any)
	if _, ok := dir["size"]; ok || dir["type"] != "dir" || dir["path"] != "src" {
		t.Errorf("dir entry = %v", dir)
	}
	if file["size"] != float64(7) || file["type"] != "file" {
		t.Errorf("file entry = %v", file)
	}
	if f.ref != "dev" || f.path != "docs" || !f.recursive {
		t.Errorf("service got ref=%q path=%q recursive=%v", f.ref, f.path, f.recursive)
	}
}

func TestRepoCodeHandler_Tree_Defaults(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), tree: &model.CodeTree{}}
	data := repoCodeData(t, serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "tree")+"?recursive=yes"))
	if f.ref != "" || f.path != "" || f.recursive {
		t.Errorf("service got ref=%q path=%q recursive=%v, want zero values", f.ref, f.path, f.recursive)
	}
	if es, ok := data["entries"].([]any); !ok || len(es) != 0 {
		t.Errorf("entries = %#v, want []", data["entries"])
	}
}

func TestRepoCodeHandler_Search(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), search: &model.CodeSearchResult{
		Matches:   []model.CodeMatch{{Path: "a.go", Line: 3, Text: "func Foo()"}},
		Truncated: true,
	}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "search")+"?q=Foo%5C(&ref=main&path=src&regex=true&ignore_case=1")
	data := repoCodeData(t, w)
	if len(data) != 5 || data["ref"] != "main" || data["commit"] != "abc123" ||
		data["truncated"] != true || data["synced_at"] != "2026-12-03T07:30:00Z" {
		t.Errorf("data = %v", data)
	}
	ms := data["matches"].([]any)
	m := ms[0].(map[string]any)
	if len(ms) != 1 || len(m) != 3 || m["path"] != "a.go" || m["line"] != float64(3) || m["text"] != "func Foo()" {
		t.Errorf("matches = %v", ms)
	}
	if f.query != `Foo\(` || f.ref != "main" {
		t.Errorf("service got query=%q ref=%q", f.query, f.ref)
	}
	if want := (model.CodeSearchOptions{Path: "src", Regex: true, IgnoreCase: true}); f.opts != want {
		t.Errorf("opts = %+v, want %+v", f.opts, want)
	}
}

func TestRepoCodeHandler_Search_FlagsDefaultFalse(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), search: &model.CodeSearchResult{}}
	data := repoCodeData(t, serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "search")+"?q=x&regex=false&ignore_case=0"))
	if f.opts != (model.CodeSearchOptions{}) {
		t.Errorf("opts = %+v, want zero", f.opts)
	}
	if ms, ok := data["matches"].([]any); !ok || len(ms) != 0 {
		t.Errorf("matches = %#v, want []", data["matches"])
	}
}

func TestRepoCodeHandler_Search_Context(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), search: &model.CodeSearchResult{Matches: []model.CodeMatch{
		{Path: "a.go", Line: 1, Text: "package a", Before: []string{}, After: []string{"", "func A() {}"}},
		// A service result without context slices still shapes as [].
		{Path: "b.go", Line: 9, Text: "x"},
	}}}
	w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "search")+"?q=a&context=2")
	data := repoCodeData(t, w)
	if f.opts.Context != 2 {
		t.Errorf("service got context %d, want 2", f.opts.Context)
	}
	ms := data["matches"].([]any)
	if len(ms) != 2 {
		t.Fatalf("matches = %v", ms)
	}
	m0, m1 := ms[0].(map[string]any), ms[1].(map[string]any)
	if len(m0) != 5 || m0["path"] != "a.go" || m0["line"] != float64(1) || m0["text"] != "package a" {
		t.Errorf("match 0 = %v", m0)
	}
	if before, ok := m0["context_before"].([]any); !ok || len(before) != 0 {
		t.Errorf("context_before = %#v, want []", m0["context_before"])
	}
	if after, ok := m0["context_after"].([]any); !ok || len(after) != 2 || after[0] != "" || after[1] != "func A() {}" {
		t.Errorf("context_after = %#v, want [\"\", \"func A() {}\"]", m0["context_after"])
	}
	for _, k := range []string{"context_before", "context_after"} {
		if v, ok := m1[k].([]any); !ok || len(v) != 0 {
			t.Errorf("match 1 %s = %#v, want []", k, m1[k])
		}
	}
	if !contains(w.Body.String(), `"context_before":[]`) {
		t.Errorf("body lacks an empty context_before array: %s", w.Body)
	}
}

func TestRepoCodeHandler_Search_NoContextOmitsFields(t *testing.T) {
	for _, target := range []string{"?q=a", "?q=a&context=0", "?q=a&context="} {
		t.Run(target, func(t *testing.T) {
			f := &fakeRepoCode{at: repoCodeAt(), search: &model.CodeSearchResult{Matches: []model.CodeMatch{{Path: "a.go", Line: 3, Text: "a"}}}}
			w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "search")+target)
			data := repoCodeData(t, w)
			if f.opts.Context != 0 {
				t.Errorf("service got context %d, want 0", f.opts.Context)
			}
			m := data["matches"].([]any)[0].(map[string]any)
			if len(m) != 3 || contains(w.Body.String(), "context_") {
				t.Errorf("match = %v, body %s; want no context fields", m, w.Body)
			}
		})
	}
}

func TestRepoCodeHandler_BadParams(t *testing.T) {
	info := &model.AuthInfo{UserID: uuid.New()}
	id := uuid.New()
	tests := []struct {
		name    string
		target  string
		status  int
		wantKey string
	}{
		{"file without path", repoCodeURL(id, "file"), 400, "invalid_path"},
		{"start_line not a number", repoCodeURL(id, "file") + "?path=a&start_line=abc", 400, "invalid_line_range"},
		{"end_line zero", repoCodeURL(id, "file") + "?path=a&end_line=0", 400, "invalid_line_range"},
		{"end_line negative", repoCodeURL(id, "file") + "?path=a&end_line=-2", 400, "invalid_line_range"},
		{"search without q", repoCodeURL(id, "search"), 400, "invalid_query"},
		{"context over the limit", repoCodeURL(id, "search") + "?q=a&context=9", 400, "invalid_query"},
		{"context one over the limit", repoCodeURL(id, "search") + "?q=a&context=6", 400, "invalid_query"},
		{"context not a number", repoCodeURL(id, "search") + "?q=a&context=x", 400, "invalid_query"},
		{"context negative", repoCodeURL(id, "search") + "?q=a&context=-1", 400, "invalid_query"},
		{"malformed uuid branches", "/api/v1/repositories/not-a-uuid/branches", 404, ""},
		{"malformed uuid tree", "/api/v1/repositories/not-a-uuid/tree", 404, ""},
		{"malformed uuid file", "/api/v1/repositories/not-a-uuid/file?path=a", 404, ""},
		{"malformed uuid search", "/api/v1/repositories/not-a-uuid/search?q=a", 404, ""},
		{"compare without head", repoCodeURL(id, "compare") + "?base=main", 400, "invalid_ref"},
		{"compare with an empty head", repoCodeURL(id, "compare") + "?head=", 400, "invalid_ref"},
		{"malformed uuid compare", "/api/v1/repositories/not-a-uuid/compare?head=x", 404, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRepoCode{}
			w := serveRepoCode(f, info, tt.target)
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.status, w.Body)
			}
			if got := errorKeyOf(t, w); got != tt.wantKey {
				t.Errorf("error_key = %q, want %q", got, tt.wantKey)
			}
			if f.calls != 0 {
				t.Errorf("service called %d times", f.calls)
			}
		})
	}
}

func TestRepoCodeHandler_NoAuthInfo(t *testing.T) {
	f := &fakeRepoCode{}
	w := serveRepoCode(f, nil, repoCodeURL(uuid.New(), "branches"))
	if w.Code != http.StatusUnauthorized || f.calls != 0 {
		t.Errorf("status = %d, calls = %d", w.Code, f.calls)
	}
}

func TestRepoCodeHandler_StatusCodes(t *testing.T) {
	keyed := func(sentinel error, key string) error {
		return model.NewKeyedError(sentinel, key, "english message", nil)
	}
	tests := []struct {
		key      string
		err      error
		status   int
		wantKeyd bool
	}{
		{"ref_not_found", keyed(model.ErrNotFound, "ref_not_found"), 404, true},
		{"path_not_found", keyed(model.ErrNotFound, "path_not_found"), 404, true},
		{"no access", model.ErrNotFound, 404, false},
		{"invalid_ref", keyed(model.ErrValidation, "invalid_ref"), 400, true},
		{"invalid_path", keyed(model.ErrValidation, "invalid_path"), 400, true},
		{"invalid_query", keyed(model.ErrValidation, "invalid_query"), 400, true},
		{"file_too_large", keyed(model.ErrValidation, "file_too_large"), 400, true},
		{"invalid_line_range", keyed(model.ErrValidation, "invalid_line_range"), 400, true},
		{"repo_not_mirrored", keyed(model.ErrConflict, "repo_not_mirrored"), 409, true},
		{"mirror_not_ready", keyed(model.ErrConflict, "mirror_not_ready"), 409, true},
		{"mirror_unavailable", keyed(model.ErrUnavailable, "mirror_unavailable"), 503, true},
		{"mirror_busy", keyed(model.ErrUnavailable, "mirror_busy"), 503, true},
		{"no_merge_base", keyed(model.ErrConflict, "no_merge_base"), 409, true},
	}
	routes := []string{"branches", "tree", "file?path=a", "search?q=a", "compare?head=x"}
	for _, tt := range tests {
		for _, route := range routes {
			t.Run(tt.key+"/"+route, func(t *testing.T) {
				f := &fakeRepoCode{err: tt.err}
				w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), route))
				if w.Code != tt.status {
					t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.status, w.Body)
				}
				want := ""
				if tt.wantKeyd {
					want = tt.key
				}
				if got := errorKeyOf(t, w); got != want {
					t.Errorf("error_key = %q, want %q", got, want)
				}
			})
		}
	}

	t.Run("unkeyed error is a 500 without internals", func(t *testing.T) {
		f := &fakeRepoCode{err: errors.New("exec: git: /var/mirrors/secret.git exploded")}
		w := serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "tree"))
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d", w.Code)
		}
		if body := w.Body.String(); contains(body, "secret") || contains(body, "exploded") || errorKeyOf(t, w) != "" {
			t.Errorf("body leaks internals: %s", body)
		}
	})
}

// A caller must not be able to tell a repository that does not exist from one
// they may not read, or from a malformed ID: the three 404 bodies are the same.
func TestRepoCodeHandler_NotFoundBodiesRevealNothing(t *testing.T) {
	info := &model.AuthInfo{UserID: uuid.New()}
	for _, route := range []string{"branches", "tree", "file?path=a", "search?q=a", "compare?head=x"} {
		t.Run(route, func(t *testing.T) {
			// What the service returns for a repository that is deleted or
			// missing, and for one the caller cannot read.
			missing := serveRepoCode(&fakeRepoCode{err: fmt.Errorf("loading source repository: %w", model.ErrNotFound)}, info, repoCodeURL(uuid.New(), route))
			outsider := serveRepoCode(&fakeRepoCode{err: model.ErrNotFound}, info, repoCodeURL(uuid.New(), route))
			malformed := serveRepoCode(&fakeRepoCode{}, info, "/api/v1/"+PathRepositories+"/not-a-uuid/"+route)
			for name, w := range map[string]*httptest.ResponseRecorder{"missing": missing, "outsider": outsider, "malformed": malformed} {
				if w.Code != http.StatusNotFound {
					t.Fatalf("%s: status = %d, body %s", name, w.Code, w.Body)
				}
			}
			if outsider.Body.String() != missing.Body.String() {
				t.Errorf("outsider body %s != missing body %s", outsider.Body, missing.Body)
			}
			if outsider.Body.String() != malformed.Body.String() {
				t.Errorf("outsider body %s != malformed body %s", outsider.Body, malformed.Body)
			}
		})
	}
}

func TestRepoCodeHandler_Tree_EchoesTheCleanedPath(t *testing.T) {
	f := &fakeRepoCode{at: repoCodeAt(), tree: &model.CodeTree{Path: "src"}}
	data := repoCodeData(t, serveRepoCode(f, &model.AuthInfo{UserID: uuid.New()}, repoCodeURL(uuid.New(), "tree")+"?path=src/"))
	if data["path"] != "src" {
		t.Errorf("path = %v, want src", data["path"])
	}
	if f.path != "src/" {
		t.Errorf("service got path %q, want the raw request path", f.path)
	}
}

// repoCodeJSONEqual checks the response's data against want, a JSON object,
// exactly: field names, values, and [] where want has it.
func repoCodeJSONEqual(t *testing.T, w *httptest.ResponseRecorder, want string) {
	t.Helper()
	got := repoCodeData(t, w)
	var wantData map[string]any
	if err := json.Unmarshal([]byte(want), &wantData); err != nil {
		t.Fatalf("bad want: %v", err)
	}
	if !reflect.DeepEqual(got, wantData) {
		gotJSON, _ := json.Marshal(got)
		t.Errorf("data = %s\nwant %s", gotJSON, want)
	}
}

func TestRepoCodeHandler_Compare(t *testing.T) {
	synced := time.Date(2026, 12, 3, 9, 30, 0, 0, time.FixedZone("x", 2*3600))
	authored := time.Date(2026, 1, 2, 3, 0, 0, 0, time.FixedZone("y", 3*3600))
	f := &fakeRepoCode{compare: &service.RepoCodeCompare{
		Base:      service.RepoCodeRev{Ref: "main", Commit: "b1"},
		Head:      service.RepoCodeRev{Commit: "h1"},
		MergeBase: "m1",
		Commits: model.CodeCommitList{Truncated: true, Commits: []model.CodeCommit{
			{Hash: "h1", Author: "Ada", AuthoredAt: authored, Subject: "work"},
		}},
		Diff: model.CodeDiff{Truncated: true, Files: []model.CodeDiffFile{
			{Path: "b.go", OldPath: "a.go", Status: "R", Added: 1, Removed: 2,
				Hunks: []model.CodeDiffHunk{{Header: "@@ -1 +1 @@", Lines: []string{"-x", "+y"}, Cut: []int{1}}}},
			{Path: "big.txt", Status: "A", Added: 9000, Omitted: model.CodeDiffOmittedLines},
			{Path: "img.png", Status: "M", Binary: true},
		}},
		SyncedAt: &synced,
	}}
	info := &model.AuthInfo{UserID: uuid.New()}
	id := uuid.New()
	w := serveRepoCode(f, info, repoCodeURL(id, "compare")+"?base=main&head=h1")
	repoCodeJSONEqual(t, w, `{
		"base": {"ref": "main", "commit": "b1"},
		"head": {"ref": "", "commit": "h1"},
		"merge_base": "m1",
		"commits": [{"hash": "h1", "author": "Ada", "authored_at": "2026-01-02T00:00:00Z", "subject": "work"}],
		"commits_truncated": true,
		"files": [
			{"path": "b.go", "old_path": "a.go", "status": "R", "binary": false, "added": 1, "removed": 2,
			 "hunks": [{"header": "@@ -1 +1 @@", "lines": ["-x", "+y"], "cut": [1]}], "omitted": ""},
			{"path": "big.txt", "old_path": "", "status": "A", "binary": false, "added": 9000, "removed": 0,
			 "hunks": [], "omitted": "lines"},
			{"path": "img.png", "old_path": "", "status": "M", "binary": true, "added": 0, "removed": 0,
			 "hunks": [], "omitted": ""}
		],
		"files_truncated": true,
		"synced_at": "2026-12-03T07:30:00Z"
	}`)
	if f.calls != 1 || f.info != info || f.repo != id || f.base != "main" || f.head != "h1" {
		t.Errorf("service got calls=%d repo=%v base=%q head=%q, want one call for main and h1", f.calls, f.repo, f.base, f.head)
	}
}

// An empty list is [] on every level, never null, so a client can iterate
// without a check.
func TestRepoCodeHandler_Compare_EmptyListsAreArrays(t *testing.T) {
	info := &model.AuthInfo{UserID: uuid.New()}
	f := &fakeRepoCode{compare: &service.RepoCodeCompare{
		Base: service.RepoCodeRev{Ref: "main", Commit: "b1"}, Head: service.RepoCodeRev{Ref: "main", Commit: "b1"}, MergeBase: "b1",
	}}
	repoCodeJSONEqual(t, serveRepoCode(f, info, repoCodeURL(uuid.New(), "compare")+"?head=main"), `{
		"base": {"ref": "main", "commit": "b1"}, "head": {"ref": "main", "commit": "b1"}, "merge_base": "b1",
		"commits": [], "commits_truncated": false, "files": [], "files_truncated": false, "synced_at": null
	}`)
	if f.base != "" {
		t.Errorf("base = %q, want \"\" (the default branch) when the request leaves it out", f.base)
	}

	f.compare.Diff.Files = []model.CodeDiffFile{{Path: "a", Status: "M", Hunks: []model.CodeDiffHunk{{Header: "@@ -1 +1 @@"}}}}
	data := repoCodeData(t, serveRepoCode(f, info, repoCodeURL(uuid.New(), "compare")+"?head=main"))
	hunk := data["files"].([]any)[0].(map[string]any)["hunks"].([]any)[0].(map[string]any)
	if fmt.Sprint(hunk["lines"]) != "[]" || fmt.Sprint(hunk["cut"]) != "[]" || hunk["lines"] == nil || hunk["cut"] == nil {
		t.Errorf("hunk = %v, want lines and cut as []", hunk)
	}
}
