package handler

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type ghihStore struct {
	issues   []model.GitHubIssue
	hasMore  bool
	counts   model.GitHubIssueCounts
	comments map[uuid.UUID][]model.GitHubIssueComment
	listF    model.GitHubIssueFilter
	listIDs  []uuid.UUID
	listErr  error
	opts     model.GitHubIssueFilterOptions
	optsIDs  []uuid.UUID

	countsF    model.GitHubIssueFilter
	workCounts model.GitHubIssueWorkCounts
	work       map[uuid.UUID]string
	items      map[uuid.UUID][]model.GitHubIssueItem
}

func (s *ghihStore) FilterOptions(_ context.Context, ids []uuid.UUID) (model.GitHubIssueFilterOptions, error) {
	s.optsIDs = ids
	return s.opts, nil
}

func (s *ghihStore) List(_ context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error) {
	s.listIDs, s.listF = scope.RepoIDs, f
	return slices.Clone(s.issues), s.hasMore, s.listErr
}

func (s *ghihStore) Counts(_ context.Context, _ model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueCounts, error) {
	s.countsF = f
	return s.counts, nil
}

func (s *ghihStore) WorkCounts(context.Context, model.GitHubIssueScope, model.GitHubIssueFilter) (model.GitHubIssueWorkCounts, error) {
	return s.workCounts, nil
}

func (s *ghihStore) WorkByIssues(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID]string, error) {
	return s.work, nil
}

func (s *ghihStore) ItemsByIssues(context.Context, uuid.UUID, []uuid.UUID) (map[uuid.UUID][]model.GitHubIssueItem, error) {
	return s.items, nil
}

func (s *ghihStore) GetByRepoAndNumber(_ context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error) {
	for i := range s.issues {
		if s.issues[i].SourceRepositoryID == repoID && s.issues[i].Number == number {
			return &s.issues[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func (s *ghihStore) ListComments(_ context.Context, issueID uuid.UUID) ([]model.GitHubIssueComment, error) {
	return s.comments[issueID], nil
}

type ghihSyncs struct {
	states map[uuid.UUID]model.IssueSyncState
}

func (s *ghihSyncs) States(context.Context, []uuid.UUID) (map[uuid.UUID]model.IssueSyncState, error) {
	return s.states, nil
}

func (s *ghihSyncs) RequestSync(_ context.Context, ids []uuid.UUID, _ time.Duration) (int64, error) {
	return int64(len(ids)), nil
}

type ghihRepos struct{ repos []model.SourceRepo }

func (r ghihRepos) ListByProject(context.Context, uuid.UUID) ([]model.SourceRepo, error) {
	return r.repos, nil
}

// ghihSettings is the issue sync settings the handler's service reads.
type ghihSettings struct {
	s   model.IssueSyncSettings
	err error
}

func (g *ghihSettings) Effective(context.Context) (model.IssueSyncSettings, error) {
	return g.s, g.err
}

const ghihToken = "enc-token-do-not-leak"

type ghihEnv struct {
	store    *ghihStore
	syncs    *ghihSyncs
	settings *ghihSettings
	members  *mockProjectMemberRepo
	project  *model.Project
	repo     model.SourceRepo
	router   http.Handler
}

func newGHIHEnv(t *testing.T) *ghihEnv {
	t.Helper()
	fullName := "acme/api"
	token := ghihToken
	e := &ghihEnv{
		store:    &ghihStore{comments: map[uuid.UUID][]model.GitHubIssueComment{}},
		syncs:    &ghihSyncs{states: map[uuid.UUID]model.IssueSyncState{}},
		settings: &ghihSettings{s: model.IssueSyncSettings{Enabled: true, Interval: 5 * time.Minute, AnonInterval: 30 * time.Minute}},
		members:  newMockProjectMemberRepo(),
		project:  &model.Project{ID: uuid.New(), Key: "TEST", Name: "Test"},
		repo: model.SourceRepo{
			ID: uuid.New(), Name: "api", FullName: &fullName, TokenEnc: &token,
			Provider: model.SourceRepoProviderGitHub,
		},
	}
	projects := newMockProjectRepo()
	if err := projects.Create(context.Background(), e.project); err != nil {
		t.Fatal(err)
	}
	h := NewGitHubIssueHandler(service.NewGitHubIssueService(service.GitHubIssueDeps{
		Issues:   e.store,
		Syncs:    e.syncs,
		Repos:    ghihRepos{repos: []model.SourceRepo{e.repo}},
		Projects: projects,
		Members:  e.members,
		Settings: e.settings,
	}))
	r := chi.NewRouter()
	r.Route("/api/v1/{namespace}/projects/{projectKey}/"+PathIssues, func(r chi.Router) {
		r.Get("/", h.List)
		r.Get("/summary", h.Summary)
		r.Get("/filters", h.Filters)
		r.Post("/sync", h.Sync)
		r.Get("/{repoId}/{number}", h.Get)
	})
	e.router = r
	return e
}

func (e *ghihEnv) user(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	if role != "" {
		_ = e.members.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: info.UserID, Role: role})
	}
	return info
}

func (e *ghihEnv) do(method, path string, info *model.AuthInfo) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/acme/projects/TEST/issues"+path, nil)
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func (e *ghihEnv) issue(number int, labels []model.GitHubLabel) model.GitHubIssue {
	reason := "completed"
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))
	return model.GitHubIssue{
		ID: uuid.New(), SourceRepositoryID: e.repo.ID, Number: number,
		Title: "Issue", Body: "body text", State: model.GitHubIssueStateClosed, StateReason: &reason,
		Author: model.GitHubIssueUser{Login: "amy", AvatarURL: "https://a/amy.png"}, Labels: labels,
		CommentCount: 2, HTMLURL: "https://github.com/acme/api/issues/1",
		GitHubCreatedAt: created, GitHubUpdatedAt: created.Add(time.Hour),
	}
}

func decodeMap(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	return m
}

func TestGitHubIssueHandler_List_ShapeAndCursor(t *testing.T) {
	e := newGHIHEnv(t)
	first := e.issue(2, nil)
	second := e.issue(1, []model.GitHubLabel{{Name: "bug", Color: "d73a4a"}})
	second.Assignees = []model.GitHubIssueUser{{Login: "bob", AvatarURL: "https://a/bob.png"}}
	title := "v1"
	second.MilestoneTitle = &title
	e.store.issues = []model.GitHubIssue{first, second}
	e.store.hasMore = true

	w := e.do(http.MethodGet, "/", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	body := decodeMap(t, w)
	data := body["data"].([]any)
	if len(data) != 2 {
		t.Fatalf("got %d issues", len(data))
	}
	i0 := data[0].(map[string]any)
	repo := i0["repository"].(map[string]any)
	if repo["name"] != "api" || repo["full_name"] != "acme/api" || repo["id"] != e.repo.ID.String() {
		t.Errorf("repository = %v", repo)
	}
	if len(repo) != 3 {
		t.Errorf("repository has extra fields: %v", repo)
	}
	if labels, ok := i0["labels"].([]any); !ok || len(labels) != 0 {
		t.Errorf("labels = %#v, want []", i0["labels"])
	}
	if assignees, ok := i0["assignees"].([]any); !ok || len(assignees) != 0 {
		t.Errorf("assignees = %#v, want []", i0["assignees"])
	}
	if i0["milestone"] != nil || i0["closed_at"] != nil {
		t.Errorf("milestone/closed_at = %v/%v, want null", i0["milestone"], i0["closed_at"])
	}
	if i0["number"] != float64(2) || i0["state"] != "closed" || i0["state_reason"] != "completed" || i0["comment_count"] != float64(2) {
		t.Errorf("issue = %v", i0)
	}
	if i0["created_at"] != "2026-01-02T02:04:05Z" || i0["updated_at"] != "2026-01-02T03:04:05Z" {
		t.Errorf("times = %v / %v, want UTC", i0["created_at"], i0["updated_at"])
	}
	if author := i0["author"].(map[string]any); author["login"] != "amy" || author["avatar_url"] != "https://a/amy.png" {
		t.Errorf("author = %v", author)
	}
	i1 := data[1].(map[string]any)
	if l := i1["labels"].([]any); len(l) != 1 || l[0].(map[string]any)["name"] != "bug" || l[0].(map[string]any)["color"] != "d73a4a" {
		t.Errorf("labels = %v", i1["labels"])
	}
	if a := i1["assignees"].([]any); len(a) != 1 || a[0].(map[string]any)["login"] != "bob" {
		t.Errorf("assignees = %v", i1["assignees"])
	}
	if i1["milestone"] != "v1" {
		t.Errorf("milestone = %v", i1["milestone"])
	}
	meta := body["meta"].(map[string]any)
	if meta["cursor"] != second.ID.String() || meta["has_more"] != true {
		t.Errorf("meta = %v", meta)
	}

	// The last page: rows, but no cursor, since nothing follows.
	e.store.hasMore = false
	w = e.do(http.MethodGet, "/", e.user(model.ProjectRoleViewer))
	body = decodeMap(t, w)
	if d, ok := body["data"].([]any); !ok || len(d) != 2 {
		t.Errorf("data = %#v, want the two issues", body["data"])
	}
	meta = body["meta"].(map[string]any)
	if meta["cursor"] != "" || meta["has_more"] != false {
		t.Errorf("last-page meta = %v, want an empty cursor", meta)
	}

	e.store.issues = nil
	w = e.do(http.MethodGet, "/", e.user(model.ProjectRoleViewer))
	body = decodeMap(t, w)
	if d, ok := body["data"].([]any); !ok || len(d) != 0 {
		t.Errorf("data = %#v, want []", body["data"])
	}
	meta = body["meta"].(map[string]any)
	if meta["cursor"] != "" || meta["has_more"] != false {
		t.Errorf("empty meta = %v", meta)
	}
}

func TestGitHubIssueHandler_List_PassesFilters(t *testing.T) {
	e := newGHIHEnv(t)
	cursor := uuid.New()
	w := e.do(http.MethodGet, "/?state=closed&repository="+e.repo.ID.String()+"&label=bug&assignee=amy&q=login&limit=500&cursor="+cursor.String(), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	f := e.store.listF
	if f.State != "closed" || f.Label != "bug" || f.Assignee != "amy" || f.Query != "login" || f.Limit != 100 {
		t.Errorf("filter = %+v", f)
	}
	if f.RepositoryID == nil || *f.RepositoryID != e.repo.ID {
		t.Errorf("repository = %v", f.RepositoryID)
	}
	if f.Cursor == nil || *f.Cursor != cursor {
		t.Errorf("cursor = %v", f.Cursor)
	}
}

func TestGitHubIssueHandler_List_BadParams(t *testing.T) {
	e := newGHIHEnv(t)
	u := e.user(model.ProjectRoleMember)
	for _, q := range []string{"repository=x", "cursor=x", "limit=0"} {
		if w := e.do(http.MethodGet, "/?"+q, u); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", q, w.Code)
		}
		if w := e.do(http.MethodGet, "/summary?"+q, u); q == "repository=x" && w.Code != http.StatusBadRequest {
			t.Errorf("summary %s: status %d, want 400", q, w.Code)
		}
	}
	w := e.do(http.MethodGet, "/?state=weird", u)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("state=weird: status %d, want 400", w.Code)
	}
	errBody := decodeMap(t, w)["error"].(map[string]any)
	if errBody["error_key"] != "issue_state_invalid" {
		t.Errorf("error = %v, want error_key issue_state_invalid", errBody)
	}
}

func TestGitHubIssueHandler_List_RepositoryOutsideProject(t *testing.T) {
	e := newGHIHEnv(t)
	w := e.do(http.MethodGet, "/?repository="+uuid.New().String(), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusNotFound {
		t.Errorf("status %d, want 404", w.Code)
	}
}

// A number-looking query is a text search that matches nothing, not an error.
func TestGitHubIssueHandler_List_OverflowingNumberQueryIsNotAnError(t *testing.T) {
	e := newGHIHEnv(t)
	w := e.do(http.MethodGet, "/?q=%2399999999999999999999", e.user(model.ProjectRoleMember))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if e.store.listF.Query != "#99999999999999999999" {
		t.Errorf("query = %q", e.store.listF.Query)
	}
}

func TestGitHubIssueHandler_List_StoreError(t *testing.T) {
	e := newGHIHEnv(t)
	e.store.listErr = errors.New("db down")
	w := e.do(http.MethodGet, "/", e.user(model.ProjectRoleMember))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "db down") {
		t.Errorf("500 leaks the cause: %s", w.Body.String())
	}
}

func TestGitHubIssueHandler_Get(t *testing.T) {
	e := newGHIHEnv(t)
	iss := e.issue(7, nil)
	e.store.issues = []model.GitHubIssue{iss}
	t0 := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	e.store.comments[iss.ID] = []model.GitHubIssueComment{
		{ID: uuid.New(), Author: model.GitHubIssueUser{Login: "bob", AvatarURL: "https://a/bob.png"}, Body: "first", HTMLURL: "https://c/1", GitHubCreatedAt: t0, GitHubUpdatedAt: t0},
		{ID: uuid.New(), Author: model.GitHubIssueUser{Login: "amy"}, Body: "second", GitHubCreatedAt: t0.Add(time.Hour), GitHubUpdatedAt: t0.Add(time.Hour)},
	}

	w := e.do(http.MethodGet, "/"+e.repo.ID.String()+"/7", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["body"] != "body text" || data["number"] != float64(7) || data["id"] != iss.ID.String() {
		t.Errorf("data = %v", data)
	}
	if data["repository"].(map[string]any)["name"] != "api" {
		t.Errorf("repository = %v", data["repository"])
	}
	comments := data["comments"].([]any)
	if len(comments) != 2 {
		t.Fatalf("comments = %v", comments)
	}
	c0 := comments[0].(map[string]any)
	if c0["body"] != "first" || c0["html_url"] != "https://c/1" || c0["created_at"] != "2026-02-01T00:00:00Z" || c0["author"].(map[string]any)["login"] != "bob" {
		t.Errorf("comment 0 = %v", c0)
	}
	if comments[1].(map[string]any)["body"] != "second" {
		t.Errorf("comments not oldest first: %v", comments)
	}

	e.store.comments = map[uuid.UUID][]model.GitHubIssueComment{}
	w = e.do(http.MethodGet, "/"+e.repo.ID.String()+"/7", e.user(model.ProjectRoleViewer))
	data = decodeMap(t, w)["data"].(map[string]any)
	if c, ok := data["comments"].([]any); !ok || len(c) != 0 {
		t.Errorf("comments = %#v, want []", data["comments"])
	}
}

func TestGitHubIssueHandler_Get_BadNumber(t *testing.T) {
	e := newGHIHEnv(t)
	u := e.user(model.ProjectRoleMember)
	for _, n := range []string{"abc", "0", "-1", "1.5", "2147483648", "99999999999"} {
		w := e.do(http.MethodGet, "/"+e.repo.ID.String()+"/"+n, u)
		if w.Code != http.StatusBadRequest {
			t.Errorf("number %q: status %d, want 400", n, w.Code)
			continue
		}
		if msg := decodeMap(t, w)["error"].(map[string]any)["message"]; msg != "invalid issue number" {
			t.Errorf("number %q: message %v", n, msg)
		}
	}
	if w := e.do(http.MethodGet, "/not-a-uuid/1", u); w.Code != http.StatusBadRequest {
		t.Errorf("bad repo id: status %d, want 400", w.Code)
	}
	// The largest number the column holds is a lookup, so a miss is 404.
	if w := e.do(http.MethodGet, "/"+e.repo.ID.String()+"/2147483647", u); w.Code != http.StatusNotFound {
		t.Errorf("max number: status %d, want 404", w.Code)
	}
}

func TestGitHubIssueHandler_Get_NotFound(t *testing.T) {
	e := newGHIHEnv(t)
	e.store.issues = []model.GitHubIssue{e.issue(1, nil)}
	u := e.user(model.ProjectRoleMember)
	if w := e.do(http.MethodGet, "/"+e.repo.ID.String()+"/99", u); w.Code != http.StatusNotFound {
		t.Errorf("unknown issue: status %d, want 404", w.Code)
	}
	w := e.do(http.MethodGet, "/"+uuid.New().String()+"/1", u)
	if w.Code != http.StatusNotFound {
		t.Fatalf("repository outside the project: status %d, want 404", w.Code)
	}
	if e := decodeMap(t, w)["error"].(map[string]any); e["code"] != CodeNotFound || e["message"] != "not found" {
		t.Errorf("error = %v", e)
	}
}

func TestGitHubIssueHandler_CustomerAndOutsiderGet404(t *testing.T) {
	e := newGHIHEnv(t)
	e.store.issues = []model.GitHubIssue{e.issue(1, nil)}
	routes := []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/summary"},
		{http.MethodGet, "/filters"},
		{http.MethodPost, "/sync"},
		{http.MethodGet, "/" + e.repo.ID.String() + "/1"},
	}
	for name, info := range map[string]*model.AuthInfo{
		"customer": e.user(model.ProjectRoleCustomer),
		"outsider": e.user(""),
	} {
		for _, rt := range routes {
			if w := e.do(rt.method, rt.path, info); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: status %d, want 404", name, rt.method, rt.path, w.Code)
			}
		}
	}
}

func TestGitHubIssueHandler_Unauthenticated(t *testing.T) {
	e := newGHIHEnv(t)
	for _, rt := range []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/summary"},
		{http.MethodGet, "/filters"},
		{http.MethodPost, "/sync"},
		{http.MethodGet, "/" + e.repo.ID.String() + "/1"},
	} {
		if w := e.do(rt.method, rt.path, nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: status %d, want 401", rt.method, rt.path, w.Code)
		}
	}
}

func TestGitHubIssueHandler_Summary(t *testing.T) {
	e := newGHIHEnv(t)
	e.store.counts = model.GitHubIssueCounts{Open: 7, Closed: 31}
	u := e.user(model.ProjectRoleViewer)

	w := e.do(http.MethodGet, "/summary?state=all", u)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if c := data["counts"].(map[string]any); c["open"] != float64(7) || c["closed"] != float64(31) {
		t.Errorf("counts = %v", c)
	}
	repos := data["repositories"].([]any)
	if len(repos) != 1 {
		t.Fatalf("repositories = %v", repos)
	}
	r0 := repos[0].(map[string]any)
	if r0["id"] != e.repo.ID.String() || r0["name"] != "api" || r0["full_name"] != "acme/api" {
		t.Errorf("repository = %v", r0)
	}
	sync := r0["sync"].(map[string]any)
	if sync["status"] != model.IssueSyncPending || sync["error"] != nil || sync["last_synced_at"] != nil || sync["caught_up"] != false {
		t.Errorf("sync for a repository without a row = %v", sync)
	}

	key := model.SourceRepoErrIssuesForbidden
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("x", -7200))
	e.syncs.states[e.repo.ID] = model.IssueSyncState{Status: model.IssueSyncError, ErrorKey: &key, LastSyncedAt: &at, CaughtUp: true}
	sync = decodeMap(t, e.do(http.MethodGet, "/summary", u))["data"].(map[string]any)["repositories"].([]any)[0].(map[string]any)["sync"].(map[string]any)
	if sync["status"] != "error" || sync["error"] != key || sync["last_synced_at"] != "2026-03-04T07:06:07Z" || sync["caught_up"] != true {
		t.Errorf("sync = %v", sync)
	}
}

func TestGitHubIssueHandler_Summary_SyncEnabled(t *testing.T) {
	e := newGHIHEnv(t)
	u := e.user(model.ProjectRoleViewer)
	for _, on := range []bool{true, false} {
		e.settings.s.Enabled = on
		w := e.do(http.MethodGet, "/summary", u)
		if w.Code != http.StatusOK {
			t.Fatalf("enabled=%v: status %d: %s", on, w.Code, w.Body.String())
		}
		data := decodeMap(t, w)["data"].(map[string]any)
		if data["sync_enabled"] != on {
			t.Errorf("enabled=%v: sync_enabled = %v", on, data["sync_enabled"])
		}
		if repos := data["repositories"].([]any); len(repos) != 1 {
			t.Errorf("enabled=%v: repositories = %v, want the repository listed either way", on, repos)
		}
	}
}

func TestGitHubIssueHandler_Summary_SettingsErrorIs500(t *testing.T) {
	e := newGHIHEnv(t)
	e.settings.err = errors.New("db down")
	w := e.do(http.MethodGet, "/summary", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "db down") {
		t.Fatalf("status %d, body %s; want 500 without the cause", w.Code, w.Body.String())
	}
}

func TestGitHubIssueHandler_Summary_NoSettingsReadsAsEnabled(t *testing.T) {
	e := newGHIHEnv(t)
	h := NewGitHubIssueHandler(service.NewGitHubIssueService(service.GitHubIssueDeps{
		Issues: e.store, Syncs: e.syncs, Repos: ghihRepos{}, Projects: mustProjects(t, e.project), Members: e.members,
	}))
	r := chi.NewRouter()
	r.Get("/api/v1/{namespace}/projects/{projectKey}/issues/summary", h.Summary)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/acme/projects/TEST/issues/summary", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.user(model.ProjectRoleMember)))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if data := decodeMap(t, w)["data"].(map[string]any); data["sync_enabled"] != true {
		t.Errorf("sync_enabled = %v, want true when the service has no settings", data["sync_enabled"])
	}
}

func TestGitHubIssueHandler_Summary_NoRepositoriesIsEmptyList(t *testing.T) {
	e := newGHIHEnv(t)
	h := NewGitHubIssueHandler(service.NewGitHubIssueService(service.GitHubIssueDeps{
		Issues: e.store, Syncs: e.syncs, Repos: ghihRepos{}, Projects: mustProjects(t, e.project), Members: e.members,
	}))
	r := chi.NewRouter()
	r.Get("/api/v1/{namespace}/projects/{projectKey}/issues/summary", h.Summary)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/acme/projects/TEST/issues/summary", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.user(model.ProjectRoleMember)))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	data := decodeMap(t, w)["data"].(map[string]any)
	if repos, ok := data["repositories"].([]any); !ok || len(repos) != 0 {
		t.Errorf("repositories = %#v, want []", data["repositories"])
	}
}

func TestGitHubIssueHandler_Filters_NoRepositoriesIsEmptyLists(t *testing.T) {
	e := newGHIHEnv(t)
	h := NewGitHubIssueHandler(service.NewGitHubIssueService(service.GitHubIssueDeps{
		Issues: e.store, Syncs: e.syncs, Repos: ghihRepos{}, Projects: mustProjects(t, e.project), Members: e.members,
	}))
	r := chi.NewRouter()
	r.Get("/api/v1/{namespace}/projects/{projectKey}/issues/filters", h.Filters)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/acme/projects/TEST/issues/filters", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.user(model.ProjectRoleMember)))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"labels":[]`) || !strings.Contains(body, `"assignees":[]`) {
		t.Errorf("body = %s, want empty labels and assignees", body)
	}
}

func mustProjects(t *testing.T, p *model.Project) *mockProjectRepo {
	t.Helper()
	m := newMockProjectRepo()
	if err := m.Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestGitHubIssueHandler_Sync(t *testing.T) {
	e := newGHIHEnv(t)
	w := e.do(http.MethodPost, "/sync", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusAccepted {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["requested"] != float64(1) {
		t.Errorf("data = %v", data)
	}
}

func TestGitHubIssueHandler_NeverSerializesTheToken(t *testing.T) {
	e := newGHIHEnv(t)
	e.store.issues = []model.GitHubIssue{e.issue(1, nil)}
	u := e.user(model.ProjectRoleMember)
	for _, rt := range []struct{ method, path string }{
		{http.MethodGet, "/"},
		{http.MethodGet, "/summary"},
		{http.MethodPost, "/sync"},
		{http.MethodGet, "/" + e.repo.ID.String() + "/1"},
	} {
		w := e.do(rt.method, rt.path, u)
		if w.Code >= 400 {
			t.Fatalf("%s %s: status %d", rt.method, rt.path, w.Code)
		}
		body := strings.ToLower(w.Body.String())
		if strings.Contains(body, ghihToken) || strings.Contains(body, "token") {
			t.Errorf("%s %s leaks the token: %s", rt.method, rt.path, w.Body.String())
		}
	}
}

func TestGitHubIssueHandler_RepositoryWithoutFullNameIsNull(t *testing.T) {
	e := newGHIHEnv(t)
	e.repo.FullName = nil
	h := NewGitHubIssueHandler(service.NewGitHubIssueService(service.GitHubIssueDeps{
		Issues: e.store, Syncs: e.syncs, Repos: ghihRepos{repos: []model.SourceRepo{e.repo}},
		Projects: mustProjects(t, e.project), Members: e.members,
	}))
	r := chi.NewRouter()
	r.Get("/api/v1/{namespace}/projects/{projectKey}/issues/summary", h.Summary)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/acme/projects/TEST/issues/summary", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.user(model.ProjectRoleMember)))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	repo := decodeMap(t, w)["data"].(map[string]any)["repositories"].([]any)[0].(map[string]any)
	if v, ok := repo["full_name"]; !ok || v != nil {
		t.Errorf("full_name = %#v, want null", v)
	}
}

func TestGitHubIssueHandler_Filters(t *testing.T) {
	e := newGHIHEnv(t)
	e.store.opts = model.GitHubIssueFilterOptions{
		Labels:    []model.GitHubLabel{{Name: "bug", Color: "d73a4a"}},
		Assignees: []model.GitHubIssueUser{{Login: "octo", AvatarURL: "https://a/o.png"}},
	}
	w := e.do(http.MethodGet, "/filters?repository="+e.repo.ID.String(), e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{
		`"labels":[{"name":"bug","color":"d73a4a"}]`,
		`"assignees":[{"login":"octo","avatar_url":"https://a/o.png"}]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %s: %s", want, body)
		}
	}
	if data := decodeMap(t, w)["data"].(map[string]any); len(data) != 2 {
		t.Errorf("data = %v, want only labels and assignees", data)
	}
	if len(e.store.optsIDs) != 1 || e.store.optsIDs[0] != e.repo.ID {
		t.Errorf("store ids = %v", e.store.optsIDs)
	}
}

func TestGitHubIssueHandler_Filters_EmptyIsArrays(t *testing.T) {
	e := newGHIHEnv(t)
	w := e.do(http.MethodGet, "/filters", e.user(model.ProjectRoleMember))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if !strings.Contains(body, `"labels":[]`) || !strings.Contains(body, `"assignees":[]`) || strings.Contains(body, "null") {
		t.Errorf("body = %s, want empty arrays and no null", body)
	}
}

func TestGitHubIssueHandler_Filters_BadAndForeignRepository(t *testing.T) {
	e := newGHIHEnv(t)
	u := e.user(model.ProjectRoleMember)
	if w := e.do(http.MethodGet, "/filters?repository=nope", u); w.Code != http.StatusBadRequest {
		t.Errorf("bad repository: status %d, want 400", w.Code)
	}
	if w := e.do(http.MethodGet, "/filters?repository="+uuid.New().String(), u); w.Code != http.StatusNotFound {
		t.Errorf("foreign repository: status %d, want 404", w.Code)
	}
}

func TestIssues_WorkAndItemsInResponse(t *testing.T) {
	e := newGHIHEnv(t)
	linked, bare := e.issue(2, nil), e.issue(1, nil)
	e.store.issues = []model.GitHubIssue{linked, bare}
	e.store.work = map[uuid.UUID]string{linked.ID: model.GitHubIssueWorkInProgress}
	e.store.items = map[uuid.UUID][]model.GitHubIssueItem{linked.ID: {
		{ItemNumber: 7, DisplayID: "TEST-7", Title: "Fix it", Status: "doing", Category: "in_progress"},
		{ItemNumber: 9, DisplayID: "TEST-9", Title: "Dropped", Status: "dropped", Category: "cancelled"},
	}}
	const withItems = `"work":"in_progress","items":[` +
		`{"display_id":"TEST-7","item_number":7,"title":"Fix it","status":"doing","status_category":"in_progress"},` +
		`{"display_id":"TEST-9","item_number":9,"title":"Dropped","status":"dropped","status_category":"cancelled"}]`
	const without = `"work":"none","items":[]`
	viewer := e.user(model.ProjectRoleViewer)

	w := e.do(http.MethodGet, "/", viewer)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	for _, want := range []string{withItems, without} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("list lacks %s:\n%s", want, w.Body.String())
		}
	}
	for number, want := range map[string]string{"2": withItems, "1": without} {
		w = e.do(http.MethodGet, "/"+e.repo.ID.String()+"/"+number, viewer)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
			t.Errorf("issue %s: status %d, lacks %s:\n%s", number, w.Code, want, w.Body.String())
		}
	}
}

func TestIssues_WorkParam(t *testing.T) {
	e := newGHIHEnv(t)
	viewer := e.user(model.ProjectRoleViewer)
	for _, path := range []string{"/", "/summary"} {
		if w := e.do(http.MethodGet, path+"?work=in_progress", viewer); w.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", path, w.Code, w.Body.String())
		}
	}
	if e.store.listF.Work != "in_progress" || e.store.countsF.Work != "in_progress" {
		t.Errorf("work reached the store as %q and %q", e.store.listF.Work, e.store.countsF.Work)
	}
	for _, path := range []string{"/", "/summary"} {
		w := e.do(http.MethodGet, path+"?work=started", viewer)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"error_key":"issue_work_invalid"`) {
			t.Errorf("%s: status %d: %s", path, w.Code, w.Body.String())
		}
	}
}

func TestSummary_WorkCountsInResponse(t *testing.T) {
	e := newGHIHEnv(t)
	e.store.counts = model.GitHubIssueCounts{Open: 5, Closed: 2}
	e.store.workCounts = model.GitHubIssueWorkCounts{None: 4, Todo: 3, InProgress: 2, Done: 1}
	w := e.do(http.MethodGet, "/summary", e.user(model.ProjectRoleViewer))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	for key, want := range map[string]map[string]any{
		"work_counts": {"none": 4.0, "todo": 3.0, "in_progress": 2.0, "done": 1.0},
		"counts":      {"open": 5.0, "closed": 2.0},
	} {
		if got, _ := data[key].(map[string]any); !maps.Equal(got, want) {
			t.Errorf("%s = %v, want %v", key, data[key], want)
		}
	}
	if data["sync_enabled"] != true {
		t.Errorf("sync_enabled = %v", data["sync_enabled"])
	}
}
