package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type srHandlerEnv struct {
	h         *SourceRepoHandler
	catalog   *srFakeCatalog
	publisher *srFakePublisher
	nsMembers *srFakeNSMembers
	members   *mockProjectMemberRepo
	ns        *model.Namespace
	project   *model.Project
	labels    *fakeLabelStore

	assignments *srFakeAssignments
}

func newSRHandlerEnv(t *testing.T) *srHandlerEnv {
	t.Helper()
	e := &srHandlerEnv{catalog: newSRFakeCatalog(), publisher: &srFakePublisher{},
		nsMembers: &srFakeNSMembers{roles: map[[2]uuid.UUID]string{}}, members: newMockProjectMemberRepo()}
	e.ns = &model.Namespace{ID: uuid.New(), Slug: "acme", DisplayName: "Acme"}
	projects := newMockProjectRepo()
	e.project = &model.Project{ID: uuid.New(), Key: "TEST", Name: "Test", NamespaceID: &e.ns.ID}
	projects.Create(context.Background(), e.project)

	assignments := newSRFakeAssignments(e.catalog)
	assignments.projects = projects
	e.assignments = assignments
	svc := service.NewSourceRepoService(service.SourceRepoDeps{
		Repos:       e.catalog,
		Assignments: assignments,
		Namespaces:  &srFakeNamespaces{bySlug: map[string]*model.Namespace{"acme": e.ns}},
		NSMembers:   e.nsMembers,
		Projects:    projects,
		Members:     e.members,
		Encryptor:   srFakeEncryptor{},
	})
	svc.SetPublisher(e.publisher)
	store := newFakeLabelStore()
	store.catalog, store.assignments = e.catalog, assignments
	// AssignRepo checks, as the real one does, that both are live and share a
	// namespace; seed registers each repository.
	store.projects[e.project.ID] = fakeLabelProject{NamespaceID: &e.ns.ID, Key: e.project.Key}
	e.labels = store
	svc.SetLabelOps(store, srNoStrips{})
	e.h = NewSourceRepoHandler(svc)
	return e
}

// srNoStrips records no events: the repositories of these tests carry no labels.
type srNoStrips struct{}

func (srNoStrips) RecordLabelsStripped(context.Context, *model.AuthInfo, []model.StrippedLabel) {}

func (e *srHandlerEnv) nsUser(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, info.UserID}] = role
	return info
}

func (e *srHandlerEnv) projectUser(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	e.members.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.project.ID, UserID: info.UserID, Role: role})
	return info
}

func (e *srHandlerEnv) seed(url string) *model.SourceRepo {
	r := &model.SourceRepo{ID: uuid.New(), NamespaceID: e.ns.ID, Name: url, URL: url,
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	e.catalog.Create(context.Background(), r)
	e.labels.repos[r.ID] = fakeLabelRepo{NamespaceID: r.NamespaceID, Name: r.Name}
	return r
}

// srRequest builds a request with chi URL params and optional auth.
func srRequest(method, target, body string, info *model.AuthInfo, params map[string]string) *http.Request {
	req := httptest.NewRequest(method, target, bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	if info != nil {
		ctx = model.ContextWithAuthInfo(ctx, info)
	}
	return req.WithContext(ctx)
}

func srData(t *testing.T, w *httptest.ResponseRecorder, v any) {
	t.Helper()
	var resp struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body.String())
	}
	if err := json.Unmarshal(resp.Data, v); err != nil {
		t.Fatalf("decode data: %v", err)
	}
}

func TestSourceRepoHandler_CreateNamespace_HidesToken(t *testing.T) {
	e := newSRHandlerEnv(t)
	w := httptest.NewRecorder()
	e.h.CreateNamespace(w, srRequest(http.MethodPost, "/api/v1/namespaces/acme/repositories",
		`{"url":"https://github.com/acme/api.git","token":"secret"}`, e.nsUser(model.NamespaceRoleOwner), map[string]string{"slug": "acme"}))

	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "enc(") || strings.Contains(w.Body.String(), "token_enc") {
		t.Fatalf("response leaks the token: %s", w.Body.String())
	}
	var got map[string]any
	srData(t, w, &got)
	if got["has_token"] != true || got["url"] != "https://github.com/acme/api" || got["sync_status"] != "pending" {
		t.Fatalf("unexpected body %v", got)
	}
	if got["full_name"] != nil {
		t.Fatalf("unsynced metadata must be null, got %v", got["full_name"])
	}
}

func TestSourceRepoHandler_CreateNamespace_GitHubShorthand(t *testing.T) {
	e := newSRHandlerEnv(t)
	w := httptest.NewRecorder()
	e.h.CreateNamespace(w, srRequest(http.MethodPost, "/", `{"url":"acme/api"}`,
		e.nsUser(model.NamespaceRoleOwner), map[string]string{"slug": "acme"}))
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var got map[string]any
	srData(t, w, &got)
	if got["url"] != "https://github.com/acme/api" || got["provider"] != "github" || got["name"] != "acme/api" {
		t.Fatalf("owner/repo must register the GitHub repository, got %v", got)
	}
}

func TestSourceRepoHandler_CreateNamespace_Errors(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		info   func(e *srHandlerEnv) *model.AuthInfo
		status int
		key    string
	}{
		{"invalid url", `{"url":"nope nope"}`, func(e *srHandlerEnv) *model.AuthInfo { return e.nsUser(model.NamespaceRoleOwner) }, http.StatusBadRequest, "repo_url_invalid"},
		{"bad json", `{`, func(e *srHandlerEnv) *model.AuthInfo { return e.nsUser(model.NamespaceRoleOwner) }, http.StatusBadRequest, ""},
		{"member forbidden", `{"url":"https://github.com/a/b"}`, func(e *srHandlerEnv) *model.AuthInfo { return e.nsUser(model.NamespaceRoleMember) }, http.StatusForbidden, ""},
		{"unauthenticated", `{"url":"https://github.com/a/b"}`, func(*srHandlerEnv) *model.AuthInfo { return nil }, http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newSRHandlerEnv(t)
			w := httptest.NewRecorder()
			e.h.CreateNamespace(w, srRequest(http.MethodPost, "/api/v1/namespaces/acme/repositories", tc.body, tc.info(e), map[string]string{"slug": "acme"}))
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if tc.key != "" && !strings.Contains(w.Body.String(), `"error_key":"`+tc.key+`"`) {
				t.Fatalf("missing error_key %s: %s", tc.key, w.Body.String())
			}
		})
	}
}

func TestSourceRepoHandler_CreateNamespace_DuplicateIs409(t *testing.T) {
	e := newSRHandlerEnv(t)
	e.seed("https://github.com/acme/api")
	w := httptest.NewRecorder()
	e.h.CreateNamespace(w, srRequest(http.MethodPost, "/", `{"url":"https://github.com/acme/api"}`,
		e.nsUser(model.NamespaceRoleOwner), map[string]string{"slug": "acme"}))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "repo_url_in_use") {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
}

func TestSourceRepoHandler_ListNamespace_IncludeArchived(t *testing.T) {
	e := newSRHandlerEnv(t)
	e.seed("https://github.com/a/live")
	old := e.seed("https://github.com/a/old")
	yes := true
	e.catalog.repos[old.ID].Archived = &yes
	info := e.nsUser(model.NamespaceRoleMember)

	for target, want := range map[string]int{"/?": 1, "/?include_archived=true": 2} {
		w := httptest.NewRecorder()
		e.h.ListNamespace(w, srRequest(http.MethodGet, target, "", info, map[string]string{"slug": "acme"}))
		var got []map[string]any
		srData(t, w, &got)
		if w.Code != http.StatusOK || len(got) != want {
			t.Fatalf("%s: status %d, %d repos, want %d", target, w.Code, len(got), want)
		}
	}
}

func TestSourceRepoHandler_UpdateGetDelete(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleAdmin)
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"name":"Renamed","token":"t"}`, info, params))
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["name"] != "Renamed" || got["has_token"] != true || len(e.publisher.subjects) != 1 {
		t.Fatalf("update: status %d body %v published %v", w.Code, got, e.publisher.subjects)
	}

	w = httptest.NewRecorder()
	e.h.DeleteNamespace(w, srRequest(http.MethodDelete, "/", "", info, params))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	w = httptest.NewRecorder()
	e.h.GetNamespace(w, srRequest(http.MethodGet, "/", "", info, params))
	if w.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d", w.Code)
	}

	w = httptest.NewRecorder()
	e.h.GetNamespace(w, srRequest(http.MethodGet, "/", "", info, map[string]string{"slug": "acme", "repoId": "not-a-uuid"}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", w.Code)
	}
}

func TestSourceRepoHandler_SyncNamespace(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleOwner)
	w := httptest.NewRecorder()
	e.h.SyncNamespace(w, srRequest(http.MethodPost, "/", "", info, map[string]string{"slug": "acme", "repoId": repo.ID.String()}))
	if w.Code != http.StatusAccepted || len(e.publisher.subjects) != 1 {
		t.Fatalf("status %d, published %v", w.Code, e.publisher.subjects)
	}

	e.catalog.repos[repo.ID].Provider = model.SourceRepoProviderGeneric
	w = httptest.NewRecorder()
	e.h.SyncNamespace(w, srRequest(http.MethodPost, "/", "", info, map[string]string{"slug": "acme", "repoId": repo.ID.String()}))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "repo_sync_unsupported") {
		t.Fatalf("generic: %d %s", w.Code, w.Body.String())
	}
}

func TestSourceRepoHandler_ProjectAssignment(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	admin := e.projectUser(model.ProjectRoleAdmin)
	params := map[string]string{"projectKey": "TEST"}
	body := `{"repository_id":"` + repo.ID.String() + `"}`

	w := httptest.NewRecorder()
	e.h.ListAvailableProject(w, srRequest(http.MethodGet, "/", "", admin, params))
	var available []map[string]any
	srData(t, w, &available)
	if w.Code != http.StatusOK || len(available) != 1 {
		t.Fatalf("available: %d %v", w.Code, available)
	}

	for i, want := range []int{http.StatusCreated, http.StatusOK} {
		w = httptest.NewRecorder()
		e.h.AssignProject(w, srRequest(http.MethodPost, "/", body, admin, params))
		if w.Code != want {
			t.Fatalf("assign #%d: %d, want %d: %s", i+1, w.Code, want, w.Body.String())
		}
	}

	w = httptest.NewRecorder()
	e.h.ListProject(w, srRequest(http.MethodGet, "/", "", e.projectUser(model.ProjectRoleViewer), params))
	var assigned []map[string]any
	srData(t, w, &assigned)
	if len(assigned) != 1 {
		t.Fatalf("assigned = %v", assigned)
	}

	unassign := map[string]string{"projectKey": "TEST", "repoId": repo.ID.String()}
	w = httptest.NewRecorder()
	e.h.UnassignProject(w, srRequest(http.MethodDelete, "/", "", admin, unassign))
	if w.Code != http.StatusNoContent {
		t.Fatalf("unassign: %d", w.Code)
	}
	w = httptest.NewRecorder()
	e.h.UnassignProject(w, srRequest(http.MethodDelete, "/", "", admin, unassign))
	if w.Code != http.StatusNotFound {
		t.Fatalf("second unassign: %d", w.Code)
	}

	w = httptest.NewRecorder()
	e.h.AssignProject(w, srRequest(http.MethodPost, "/", `{"repository_id":"nope"}`, admin, params))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid id: %d", w.Code)
	}
}

type srHFakeAuthSources map[string]bool

func (f srHFakeAuthSources) AuthSources(context.Context, uuid.UUID) (map[string]bool, error) {
	return f, nil
}

func (f srHFakeAuthSources) AuthSourcesFor(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]map[string]bool, error) {
	out := map[uuid.UUID]map[string]bool{}
	for _, id := range ids {
		out[id] = f
	}
	return out, nil
}

func TestSourceRepoHandler_ResponseCarriesAuth(t *testing.T) {
	e := newSRHandlerEnv(t)
	e.h.repos.SetAuthSources(srHFakeAuthSources{"acme": true})
	repo := e.seed("https://github.com/acme/api")

	w := httptest.NewRecorder()
	e.h.GetNamespace(w, srRequest(http.MethodGet, "/", "", e.nsUser(model.NamespaceRoleMember),
		map[string]string{"slug": "acme", "repoId": repo.ID.String()}))
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["auth"] != "app" {
		t.Fatalf("status = %d auth = %v", w.Code, got["auth"])
	}
}

func TestToSourceRepoResponse_OmitsEmptyAuth(t *testing.T) {
	b, err := json.Marshal(toSourceRepoResponse(&model.SourceRepo{ID: uuid.New()}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"auth"`) {
		t.Fatalf("auth present without an AuthSource: %s", b)
	}
}

func TestSourceRepoHandler_UpdateLoomWorkspace(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	info := e.nsUser(model.NamespaceRoleAdmin)
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"loom_workspace":"weaver"}`, info, params))
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["loom_workspace"] != "weaver" {
		t.Fatalf("set: status %d body %v", w.Code, got)
	}

	w = httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"name":"Renamed"}`, info, params))
	got = nil
	srData(t, w, &got)
	if got["loom_workspace"] != "weaver" {
		t.Fatalf("absent field must keep the mapping: %v", got)
	}

	w = httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"loom_workspace":null}`, info, params))
	got = nil
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["loom_workspace"] != nil {
		t.Fatalf("null must clear: status %d body %v", w.Code, got)
	}

	w = httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"loom_workspace":42}`, info, params))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("a non-string must be 400, got %d", w.Code)
	}
}

func (e *srHandlerEnv) sysAdmin() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), Email: "root@test.com", GlobalRole: model.RoleAdmin}
}

func TestUpdateNamespace_CodeIntelligence_SystemAdmin(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	for _, want := range []bool{true, false} {
		w := httptest.NewRecorder()
		e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"code_intelligence":`+strconv.FormatBool(want)+`}`, e.sysAdmin(), params))
		var got map[string]any
		srData(t, w, &got)
		if w.Code != http.StatusOK || got["code_intelligence"] != want {
			t.Fatalf("set %v: status %d body %v", want, w.Code, got)
		}
		if e.catalog.repos[repo.ID].CodeIntelligence != want {
			t.Fatalf("stored switch = %v, want %v", e.catalog.repos[repo.ID].CodeIntelligence, want)
		}
	}
}

func TestUpdateNamespace_CodeIntelligence_NamespaceAdminForbidden(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"name":"x","code_intelligence":true}`, e.nsUser(model.NamespaceRoleOwner), params))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"error_key":"code_intelligence_admin_only"`) {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if e.catalog.updateCalls != 0 {
		t.Fatalf("Update ran %d times for a refused request", e.catalog.updateCalls)
	}
	if got := e.catalog.repos[repo.ID]; got.Name != repo.Name || got.CodeIntelligence {
		t.Fatalf("a refused request changed the repository: %+v", got)
	}
}

func TestUpdateNamespace_CodeIntelligence_AbsentUnchanged(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	e.catalog.repos[repo.ID].CodeIntelligence = true
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"name":"x"}`, e.nsUser(model.NamespaceRoleAdmin), params))
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["code_intelligence"] != true || !e.catalog.repos[repo.ID].CodeIntelligence {
		t.Fatalf("status %d body %v", w.Code, got)
	}
}

func TestUpdateNamespace_CodeIntelligence_NotBoolean(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"code_intelligence":"yes"}`, e.sysAdmin(), params))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if e.catalog.updateCalls != 0 {
		t.Fatal("a malformed request reached the repository")
	}
}

func TestGetNamespace_CarriesCodeIntelligence(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}
	info := e.nsUser(model.NamespaceRoleMember)

	for _, want := range []bool{false, true} {
		e.catalog.repos[repo.ID].CodeIntelligence = want
		w := httptest.NewRecorder()
		e.h.GetNamespace(w, srRequest(http.MethodGet, "/", "", info, params))
		var got map[string]any
		srData(t, w, &got)
		v, present := got["code_intelligence"]
		if w.Code != http.StatusOK || !present || v != want {
			t.Fatalf("want %v: status %d body %v", want, w.Code, got)
		}
	}
}

func TestUpdateNamespace_CodeGraph_SystemAdmin(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	for _, want := range []bool{true, false} {
		w := httptest.NewRecorder()
		e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"code_graph":`+strconv.FormatBool(want)+`}`, e.sysAdmin(), params))
		var got map[string]any
		srData(t, w, &got)
		if w.Code != http.StatusOK || got["code_graph"] != want {
			t.Fatalf("set %v: status %d body %v", want, w.Code, got)
		}
		if e.catalog.repos[repo.ID].CodeGraph != want {
			t.Fatalf("stored switch = %v, want %v", e.catalog.repos[repo.ID].CodeGraph, want)
		}
	}
}

func TestUpdateNamespace_CodeGraph_NamespaceAdminForbidden(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"name":"x","code_graph":true}`, e.nsUser(model.NamespaceRoleOwner), params))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"error_key":"code_graph_admin_only"`) {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if e.catalog.updateCalls != 0 {
		t.Fatalf("Update ran %d times for a refused request", e.catalog.updateCalls)
	}
	if got := e.catalog.repos[repo.ID]; got.Name != repo.Name || got.CodeGraph {
		t.Fatalf("a refused request changed the repository: %+v", got)
	}
}

func TestUpdateNamespace_CodeGraph_AbsentUnchanged(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	e.catalog.repos[repo.ID].CodeGraph = true
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"name":"x"}`, e.nsUser(model.NamespaceRoleAdmin), params))
	var got map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || got["code_graph"] != true || !e.catalog.repos[repo.ID].CodeGraph {
		t.Fatalf("status %d body %v", w.Code, got)
	}
}

func TestUpdateNamespace_CodeGraph_NotBoolean(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}

	w := httptest.NewRecorder()
	e.h.UpdateNamespace(w, srRequest(http.MethodPatch, "/", `{"code_graph":"yes"}`, e.sysAdmin(), params))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if e.catalog.updateCalls != 0 {
		t.Fatal("a malformed request reached the repository")
	}
}

func TestGetNamespace_CarriesCodeGraph(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	params := map[string]string{"slug": "acme", "repoId": repo.ID.String()}
	info := e.nsUser(model.NamespaceRoleMember)

	for _, want := range []bool{false, true} {
		e.catalog.repos[repo.ID].CodeGraph = want
		w := httptest.NewRecorder()
		e.h.GetNamespace(w, srRequest(http.MethodGet, "/", "", info, params))
		var got map[string]any
		srData(t, w, &got)
		v, present := got["code_graph"]
		if w.Code != http.StatusOK || !present || v != want {
			t.Fatalf("want %v: status %d body %v", want, w.Code, got)
		}
	}
}

type srHFakeMirrors struct {
	statuses map[uuid.UUID]model.SourceRepoMirror
	wanted   map[uuid.UUID]bool
}

func (f srHFakeMirrors) Statuses(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) {
	out := map[uuid.UUID]model.SourceRepoMirror{}
	for _, id := range ids {
		if m, ok := f.statuses[id]; ok {
			out[id] = m
		}
	}
	return out, nil
}

func (f srHFakeMirrors) RequestSync(_ context.Context, id uuid.UUID) (bool, error) {
	return f.wanted[id], nil
}

func TestSourceRepoHandler_ListNamespace_MirrorField(t *testing.T) {
	e := newSRHandlerEnv(t)
	syncing := e.seed("https://github.com/a/syncing")
	none := e.seed("https://github.com/a/none")
	attempt := time.Date(2026, 12, 3, 10, 0, 0, 0, time.FixedZone("x", 3600))
	e.h.repos.SetMirrors(srHFakeMirrors{statuses: map[uuid.UUID]model.SourceRepoMirror{
		syncing.ID: {Status: model.MirrorStatusSyncing, HeadSHA: srHStr("abc123"), LastAttemptAt: &attempt},
		none.ID:    {Status: model.MirrorStatusNone},
	}})
	w := httptest.NewRecorder()
	e.h.ListNamespace(w, srRequest(http.MethodGet, "/", "", e.nsUser(model.NamespaceRoleMember), map[string]string{"slug": "acme"}))
	var got []map[string]any
	srData(t, w, &got)
	if w.Code != http.StatusOK || len(got) != 2 {
		t.Fatalf("status %d, %d repos", w.Code, len(got))
	}
	byURL := map[string]map[string]any{}
	for _, r := range got {
		byURL[r["url"].(string)] = r
	}
	m, ok := byURL[syncing.URL]["mirror"].(map[string]any)
	if !ok || m["status"] != "syncing" || m["head_sha"] != "abc123" || m["last_attempt_at"] != "2026-12-03T09:00:00Z" {
		t.Errorf("syncing repo mirror = %v, want status syncing, head abc123, UTC attempt time", byURL[syncing.URL]["mirror"])
	}
	if _, present := m["error"]; !present {
		t.Error("mirror.error key missing; want it present as null")
	}
	if n, ok := byURL[none.URL]["mirror"].(map[string]any); !ok || n["status"] != "none" {
		t.Errorf("unlinked repo mirror = %v, want status none", byURL[none.URL]["mirror"])
	}
}

func TestToSourceRepoResponse_OmitsMirrorWhenNotAnnotated(t *testing.T) {
	b, err := json.Marshal(toSourceRepoResponse(&model.SourceRepo{ID: uuid.New()}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"mirror"`) {
		t.Fatalf("mirror present without annotation: %s", b)
	}
}

func TestSourceRepoHandler_ListNamespace_CloneURLField(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	list := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		e.h.ListNamespace(w, srRequest(http.MethodGet, "/", "", e.nsUser(model.NamespaceRoleMember), map[string]string{"slug": "acme"}))
		var got []map[string]any
		srData(t, w, &got)
		if w.Code != http.StatusOK || len(got) != 1 {
			t.Fatalf("status %d, %d repos", w.Code, len(got))
		}
		return got[0]
	}

	got := list()
	if v, present := got["clone_url"]; !present || v != nil {
		t.Errorf("clone_url without a base = %v (present %v), want present as null", v, present)
	}

	e.h.repos.SetCloneURLBase("https://weaver.example/")
	want := "https://weaver.example/git/" + repo.ID.String() + "/" + url.PathEscape(repo.Name) + ".git"
	if got := list(); got["clone_url"] != want {
		t.Errorf("clone_url = %v, want %q", got["clone_url"], want)
	}
}

func TestToSourceRepoResponse_CloneURLIsNullWhenNotAnnotated(t *testing.T) {
	b, err := json.Marshal(toSourceRepoResponse(&model.SourceRepo{ID: uuid.New()}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"clone_url":null`) {
		t.Fatalf("clone_url not null without annotation: %s", b)
	}
	u := "https://w.example/git/x/y.git"
	b, _ = json.Marshal(toSourceRepoResponse(&model.SourceRepo{ID: uuid.New(), CloneURL: &u}))
	if !strings.Contains(string(b), `"clone_url":"`+u+`"`) {
		t.Fatalf("clone_url missing: %s", b)
	}
}

func TestSourceRepoHandler_SyncNamespace_GenericWanted(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://gitlab.com/a/b")
	e.catalog.repos[repo.ID].Provider = model.SourceRepoProviderGeneric
	e.h.repos.SetMirrors(srHFakeMirrors{wanted: map[uuid.UUID]bool{repo.ID: true}})
	w := httptest.NewRecorder()
	e.h.SyncNamespace(w, srRequest(http.MethodPost, "/", "", e.nsUser(model.NamespaceRoleOwner),
		map[string]string{"slug": "acme", "repoId": repo.ID.String()}))
	if w.Code != http.StatusAccepted || len(e.publisher.subjects) != 0 {
		t.Fatalf("status %d, published %v; want 202 with no metadata event", w.Code, e.publisher.subjects)
	}
}

func srHStr(s string) *string { return &s }

func TestSourceRepoHandler_SetProjectHome(t *testing.T) {
	e := newSRHandlerEnv(t)
	repo := e.seed("https://github.com/a/b")
	other := e.seed("https://github.com/a/c")
	owner := e.projectUser(model.ProjectRoleOwner)
	params := map[string]string{"projectKey": "TEST"}
	w := httptest.NewRecorder()
	e.h.AssignProject(w, srRequest(http.MethodPost, "/", `{"repository_id":"`+repo.ID.String()+`"}`, owner, params))
	if w.Code != http.StatusCreated {
		t.Fatalf("assign: %d %s", w.Code, w.Body.String())
	}
	put := func(body string, info *model.AuthInfo) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		e.h.SetProjectHome(w, srRequest(http.MethodPut, "/", body, info, params))
		return w
	}
	homeOf := func(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		var got map[string]any
		srData(t, w, &got)
		return got
	}

	t.Run("owner sets an assigned repository", func(t *testing.T) {
		w := put(`{"source_repository_id":"`+repo.ID.String()+`"}`, owner)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
		if got := homeOf(t, w)["home_source_repository_id"]; got != repo.ID.String() {
			t.Errorf("home_source_repository_id = %v, want %v", got, repo.ID)
		}
		if e.project.HomeSourceRepositoryID == nil || *e.project.HomeSourceRepositoryID != repo.ID {
			t.Errorf("stored home = %v, want %v", e.project.HomeSourceRepositoryID, repo.ID)
		}
	})

	t.Run("a repository the project does not use is 422", func(t *testing.T) {
		w := put(`{"source_repository_id":"`+other.ID.String()+`"}`, owner)
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "project_home_repo_not_assigned") {
			t.Fatalf("got %d: %s", w.Code, w.Body.String())
		}
		if e.project.HomeSourceRepositoryID == nil || *e.project.HomeSourceRepositoryID != repo.ID {
			t.Errorf("a refused request changed the home to %v", e.project.HomeSourceRepositoryID)
		}
	})

	t.Run("a concurrent unassign is the same 422", func(t *testing.T) {
		e.assignments.setHomeErr = model.ErrUnprocessable
		defer func() { e.assignments.setHomeErr = nil }()
		w := put(`{"source_repository_id":"`+repo.ID.String()+`"}`, owner)
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "project_home_repo_not_assigned") {
			t.Fatalf("got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("a member is forbidden", func(t *testing.T) {
		before := e.assignments.setHomeCalls
		w := put(`{"source_repository_id":"`+repo.ID.String()+`"}`, e.projectUser(model.ProjectRoleMember))
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
		if e.assignments.setHomeCalls != before {
			t.Error("a forbidden request reached SetHome")
		}
	})

	t.Run("a non-member is 404", func(t *testing.T) {
		before := e.assignments.setHomeCalls
		stranger := &model.AuthInfo{UserID: uuid.New(), Email: "s@test.com", GlobalRole: model.RoleUser}
		w := put(`{"source_repository_id":"`+repo.ID.String()+`"}`, stranger)
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
		if e.assignments.setHomeCalls != before {
			t.Error("a non-member's request reached SetHome")
		}
	})

	t.Run("unauthenticated is 401", func(t *testing.T) {
		if w := put(`{}`, nil); w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d", w.Code)
		}
	})

	t.Run("a malformed id is 400", func(t *testing.T) {
		if w := put(`{"source_repository_id":"nope"}`, owner); w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
		if w := put(`{`, owner); w.Code != http.StatusBadRequest {
			t.Fatalf("bad json: status = %d", w.Code)
		}
	})

	for name, body := range map[string]string{"null clears": `{"source_repository_id":null}`, "absent clears": `{}`} {
		t.Run(name, func(t *testing.T) {
			e.project.HomeSourceRepositoryID = &repo.ID
			w := put(body, owner)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			if _, present := homeOf(t, w)["home_source_repository_id"]; present {
				t.Errorf("home_source_repository_id still in %s", w.Body.String())
			}
			if e.project.HomeSourceRepositoryID != nil {
				t.Errorf("stored home = %v, want nil", e.project.HomeSourceRepositoryID)
			}
		})
	}

	t.Run("a soft-deleted repository is not a home", func(t *testing.T) {
		e.catalog.deleted[repo.ID] = true
		defer delete(e.catalog.deleted, repo.ID)
		w := put(`{"source_repository_id":"`+repo.ID.String()+`"}`, owner)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
	})
}

func TestToProjectResponse_HomeRepository(t *testing.T) {
	id := uuid.New()
	b, _ := json.Marshal(toProjectResponse(&model.Project{HomeSourceRepositoryID: &id}))
	var got map[string]any
	json.Unmarshal(b, &got)
	if got["home_source_repository_id"] != id.String() {
		t.Errorf("home_source_repository_id = %v, want %v", got["home_source_repository_id"], id)
	}
	b, _ = json.Marshal(toProjectResponse(&model.Project{}))
	got = nil
	json.Unmarshal(b, &got)
	if _, present := got["home_source_repository_id"]; present {
		t.Errorf("home_source_repository_id present with no home: %s", b)
	}
}
