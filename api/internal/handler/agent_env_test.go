package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/crypto"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// --- fakes ---

// fakeAgentEnvStore is an in-memory service.AgentEnvStore. Its lists come back
// in each query's ORDER BY. calls counts every method call.
type fakeAgentEnvStore struct {
	mu       sync.Mutex
	vars     []model.AgentEnvVar
	calls    int
	projects map[uuid.UUID]string                 // project id -> key
	assigned map[uuid.UUID][]uuid.UUID            // repository id -> the projects it is assigned to
	defaults map[uuid.UUID][]string               // repository id -> default names
	sessions map[uuid.UUID]*model.AgentEnvSession // API key id -> its running session

	listInReachErr error // returned by ListInReach when set
}

func newFakeAgentEnvStore() *fakeAgentEnvStore {
	return &fakeAgentEnvStore{
		projects: map[uuid.UUID]string{}, assigned: map[uuid.UUID][]uuid.UUID{}, defaults: map[uuid.UUID][]string{},
		sessions: map[uuid.UUID]*model.AgentEnvSession{},
	}
}

func agentEnvOwnerOf(v model.AgentEnvVar) uuid.UUID {
	switch v.Scope {
	case model.AgentEnvScopeNamespace:
		return *v.NamespaceID
	case model.AgentEnvScopeProject:
		return *v.ProjectID
	}
	return *v.RepositoryID
}

func (f *fakeAgentEnvStore) ListByOwner(_ context.Context, scope string, owner uuid.UUID) ([]model.AgentEnvVar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	var out []model.AgentEnvVar
	for _, v := range f.vars {
		if v.Scope == scope && agentEnvOwnerOf(v) == owner {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name }) // ORDER BY name
	return out, nil
}

func (f *fakeAgentEnvStore) Create(_ context.Context, v *model.AgentEnvVar) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	for _, o := range f.vars {
		if o.Scope == v.Scope && agentEnvOwnerOf(o) == agentEnvOwnerOf(*v) && o.Name == v.Name {
			return model.ErrConflict
		}
	}
	v.ID = uuid.New()
	v.CreatedAt = time.Now().UTC()
	v.UpdatedAt = v.CreatedAt
	f.vars = append(f.vars, *v)
	return nil
}

func (f *fakeAgentEnvStore) Update(_ context.Context, scope string, owner uuid.UUID, name string, v *model.AgentEnvVar) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	idx := -1
	for i, o := range f.vars {
		if o.Scope != scope || agentEnvOwnerOf(o) != owner {
			continue
		}
		if o.Name == name {
			idx = i
		} else if o.Name == v.Name {
			return model.ErrConflict
		}
	}
	if idx < 0 {
		return model.ErrNotFound
	}
	f.vars[idx].Name, f.vars[idx].Secret, f.vars[idx].ValueEnc, f.vars[idx].UpdatedBy = v.Name, v.Secret, v.ValueEnc, v.UpdatedBy
	f.vars[idx].UpdatedAt = time.Now().UTC()
	v.UpdatedAt = f.vars[idx].UpdatedAt
	return nil
}

func (f *fakeAgentEnvStore) Delete(_ context.Context, scope string, owner uuid.UUID, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	for i, o := range f.vars {
		if o.Scope == scope && agentEnvOwnerOf(o) == owner && o.Name == name {
			f.vars = append(f.vars[:i], f.vars[i+1:]...)
			return nil
		}
	}
	return model.ErrNotFound
}

// ListInReach returns the variables of the namespace (when given), the project
// and the repository (when given), ordered by name and scope as the real query
// does. The real query drops a soft-deleted repository's variables; a test
// simulates that repository by removing its variables from vars.
func (f *fakeAgentEnvStore) ListInReach(_ context.Context, namespaceID *uuid.UUID, projectID uuid.UUID, repositoryID *uuid.UUID) ([]model.AgentEnvVar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.listInReachErr != nil {
		return nil, f.listInReachErr
	}
	var out []model.AgentEnvVar
	for _, v := range f.vars {
		owner := agentEnvOwnerOf(v)
		switch {
		case v.Scope == model.AgentEnvScopeNamespace && namespaceID != nil && owner == *namespaceID,
			v.Scope == model.AgentEnvScopeProject && owner == projectID,
			v.Scope == model.AgentEnvScopeRepository && repositoryID != nil && owner == *repositoryID:
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { // ORDER BY name, scope
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Scope < out[j].Scope
	})
	return out, nil
}

// Candidates applies the real query's rules: the namespace's variables plus
// those of the projects the repository is assigned to, ordered by name, scope
// and project key.
func (f *fakeAgentEnvStore) Candidates(_ context.Context, repositoryID, namespaceID uuid.UUID) ([]model.AgentEnvVar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	var out []model.AgentEnvVar
	for _, v := range f.vars {
		switch v.Scope {
		case model.AgentEnvScopeNamespace:
			if *v.NamespaceID == namespaceID {
				out = append(out, v)
			}
		case model.AgentEnvScopeProject:
			for _, p := range f.assigned[repositoryID] {
				if p == *v.ProjectID {
					v.ProjectKey = f.projects[p]
					out = append(out, v)
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Scope != b.Scope {
			return a.Scope < b.Scope
		}
		return a.ProjectKey < b.ProjectKey
	})
	return out, nil
}

func (f *fakeAgentEnvStore) DefaultNames(_ context.Context, repositoryID uuid.UUID) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	out := append([]string{}, f.defaults[repositoryID]...)
	sort.Strings(out) // ORDER BY name
	return out, nil
}

func (f *fakeAgentEnvStore) ReplaceDefaultNames(_ context.Context, repositoryID uuid.UUID, names []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.defaults[repositoryID] = append([]string{}, names...)
	return nil
}

// SessionByAPIKey knows the running sessions only: an ended session's key is
// unknown, as in the real query.
func (f *fakeAgentEnvStore) SessionByAPIKey(_ context.Context, keyID uuid.UUID) (*model.AgentEnvSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if sess, ok := f.sessions[keyID]; ok {
		return sess, nil
	}
	return nil, model.ErrNotFound
}

func (f *fakeAgentEnvStore) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeAgentEnvStore) stored(scope string, owner uuid.UUID, name string) (model.AgentEnvVar, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, v := range f.vars {
		if v.Scope == scope && agentEnvOwnerOf(v) == owner && v.Name == name {
			return v, true
		}
	}
	return model.AgentEnvVar{}, false
}

// agentEnvProjects resolves projects by key under the namespace in ctx.
type agentEnvProjects []model.Project

func (p agentEnvProjects) GetByKey(ctx context.Context, key string) (*model.Project, error) {
	ns := model.NamespaceIDFromContext(ctx)
	for i := range p {
		if p[i].Key == key && p[i].NamespaceID != nil && *p[i].NamespaceID == ns {
			return &p[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func (p agentEnvProjects) GetByID(_ context.Context, id uuid.UUID) (*model.Project, error) {
	for i := range p {
		if p[i].ID == id {
			return &p[i], nil
		}
	}
	return nil, model.ErrNotFound
}

type agentEnvProjectMembers map[[2]uuid.UUID]string // project, user -> role

func (m agentEnvProjectMembers) GetByProjectAndUser(_ context.Context, p, user uuid.UUID) (*model.ProjectMember, error) {
	role, ok := m[[2]uuid.UUID{p, user}]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.ProjectMember{ProjectID: p, UserID: user, Role: role}, nil
}

type agentEnvRepos map[uuid.UUID]*model.SourceRepo

func (m agentEnvRepos) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	if r, ok := m[id]; ok {
		return r, nil
	}
	return nil, model.ErrNotFound
}

// --- harness ---

const agentEnvAgentEmail = "loom-agent@example.test"

// agentEnvEnv is the world of the agent env tests: namespaces N1 ("one") and
// N2 ("two"); project P1 in N1; repository R1 in N1 and R2 in N2.
type agentEnvEnv struct {
	router chi.Router
	store  *fakeAgentEnvStore
	cipher *crypto.Encryptor

	n1, n2, p1, fin, elseP, r1, r2 uuid.UUID

	global    *model.AuthInfo // instance admin
	nsOwner   *model.AuthInfo // owner of N1, in no project
	nsAdmin   *model.AuthInfo // admin of N1
	nsMember  *model.AuthInfo // member of N1
	n2Owner   *model.AuthInfo // owner of N2
	projOwner *model.AuthInfo // owner of P1, member of N1
	projAdmin *model.AuthInfo // admin of P1, member of N1
	projMem   *model.AuthInfo // member of P1, member of N1
	outsider  *model.AuthInfo // member of nothing
	agent     *model.AuthInfo // the loom agent, owner of N1 and P1
}

func newAgentEnvEnv(t *testing.T) *agentEnvEnv {
	t.Helper()
	cipher, err := crypto.NewEncryptor(bytes.Repeat([]byte("k"), 32))
	if err != nil {
		t.Fatal(err)
	}
	e := &agentEnvEnv{
		store: newFakeAgentEnvStore(), cipher: cipher,
		n1: uuid.New(), n2: uuid.New(), p1: uuid.New(), fin: uuid.New(), elseP: uuid.New(), r1: uuid.New(), r2: uuid.New(),
	}
	e.store.projects[e.p1], e.store.projects[e.fin], e.store.projects[e.elseP] = "P1", "FIN", "ELSE"
	e.store.assigned[e.r1] = []uuid.UUID{e.fin}
	user := func(role string) *model.AuthInfo { return &model.AuthInfo{UserID: uuid.New(), GlobalRole: role} }
	e.global, e.nsOwner, e.nsAdmin, e.nsMember = user(model.RoleAdmin), user(model.RoleUser), user(model.RoleUser), user(model.RoleUser)
	e.n2Owner, e.projOwner, e.projAdmin, e.projMem = user(model.RoleUser), user(model.RoleUser), user(model.RoleUser), user(model.RoleUser)
	e.outsider, e.agent = user(model.RoleUser), user(model.RoleUser)
	e.agent.Email = "Loom-Agent@example.test"

	namespaces := labelNamespaceLookup{byID: map[uuid.UUID]*model.Namespace{
		e.n1: {ID: e.n1, Slug: "one"}, e.n2: {ID: e.n2, Slug: "two"},
	}}
	nsMembers := labelNamespaceMembers{
		{e.n1, e.nsOwner.UserID}:   model.NamespaceRoleOwner,
		{e.n1, e.nsAdmin.UserID}:   model.NamespaceRoleAdmin,
		{e.n1, e.nsMember.UserID}:  model.NamespaceRoleMember,
		{e.n1, e.projOwner.UserID}: model.NamespaceRoleMember,
		{e.n1, e.projAdmin.UserID}: model.NamespaceRoleMember,
		{e.n1, e.projMem.UserID}:   model.NamespaceRoleMember,
		{e.n1, e.agent.UserID}:     model.NamespaceRoleOwner,
		{e.n2, e.n2Owner.UserID}:   model.NamespaceRoleOwner,
	}
	projMembers := agentEnvProjectMembers{
		{e.p1, e.projOwner.UserID}: model.ProjectRoleOwner,
		{e.p1, e.projAdmin.UserID}: model.ProjectRoleAdmin,
		{e.p1, e.projMem.UserID}:   model.ProjectRoleMember,
		{e.p1, e.agent.UserID}:     model.ProjectRoleOwner,
	}
	svc := service.NewAgentEnvService(service.AgentEnvDeps{
		Store: e.store, Cipher: cipher,
		Namespaces: namespaces, NamespaceMembers: nsMembers,
		Projects: agentEnvProjects{
			{ID: e.p1, Key: "P1", NamespaceID: &e.n1},
			{ID: e.fin, Key: "FIN", NamespaceID: &e.n1},
			{ID: e.elseP, Key: "ELSE", NamespaceID: &e.n1},
		},
		ProjectMembers: projMembers,
		Repos: agentEnvRepos{
			e.r1: {ID: e.r1, NamespaceID: e.n1, Name: "R1"},
			e.r2: {ID: e.r2, NamespaceID: e.n2, Name: "R2"},
		},
		AgentUserEmail: agentEnvAgentEmail,
	})
	h := NewAgentEnvHandler(svc)

	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/user/"+PathAgentEnv, h.Session)
		r.Route("/namespaces/{slug}", func(r chi.Router) {
			r.Route("/"+PathAgentEnv, h.ScopeRoutes(model.AgentEnvScopeNamespace))
			r.Route("/"+PathRepositories+"/{repoId}/"+PathAgentEnv, h.ScopeRoutes(model.AgentEnvScopeRepository))
			r.Route("/"+PathRepositories+"/{repoId}/"+PathAgentEnvDefaults, h.DefaultsRoutes)
		})
		r.Route("/{namespace}/"+PathProjects, func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					ns, err := namespaces.GetBySlug(req.Context(), chi.URLParam(req, "namespace"))
					if err != nil {
						http.NotFound(w, req)
						return
					}
					next.ServeHTTP(w, req.WithContext(model.ContextWithNamespaceID(req.Context(), ns.ID)))
				})
			})
			r.Route("/{projectKey}/"+PathAgentEnv, h.ScopeRoutes(model.AgentEnvScopeProject))
		})
	})
	e.router = r
	return e
}

func (e *agentEnvEnv) do(info *model.AuthInfo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewBufferString(body))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func (e *agentEnvEnv) nsPath() string   { return "/namespaces/one/" + PathAgentEnv }
func (e *agentEnvEnv) projPath() string { return "/one/projects/P1/" + PathAgentEnv }
func (e *agentEnvEnv) projPathOf(key string) string {
	return "/one/projects/" + key + "/" + PathAgentEnv
}
func (e *agentEnvEnv) repoPath() string { return e.repoPathOf("one", e.r1) }
func (e *agentEnvEnv) defaultsPath() string {
	return "/namespaces/one/" + PathRepositories + "/" + e.r1.String() + "/" + PathAgentEnvDefaults
}
func (e *agentEnvEnv) repoPathOf(ns string, id uuid.UUID) string {
	return "/namespaces/" + ns + "/" + PathRepositories + "/" + id.String() + "/" + PathAgentEnv
}

// post creates a variable and fails the test unless it answers 201.
func (e *agentEnvEnv) post(t *testing.T, info *model.AuthInfo, path, body string) map[string]any {
	t.Helper()
	return agentEnvData(t, e.do(info, "POST", path, body), http.StatusCreated)
}

func agentEnvData(t *testing.T, w *httptest.ResponseRecorder, want int) map[string]any {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
	}
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json %q: %v", w.Body, err)
	}
	return resp.Data
}

func agentEnvList(t *testing.T, w *httptest.ResponseRecorder) []map[string]any {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", w.Code, w.Body)
	}
	var resp struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json %q: %v", w.Body, err)
	}
	return resp.Data
}

func agentEnvError(t *testing.T, w *httptest.ResponseRecorder, wantStatus int, wantKey string) map[string]any {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status %d, want %d: %s", w.Code, wantStatus, w.Body)
	}
	var resp struct {
		Error struct {
			Key    string         `json:"error_key"`
			Params map[string]any `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json %q: %v", w.Body, err)
	}
	if resp.Error.Key != wantKey {
		t.Fatalf("error_key = %q, want %q: %s", resp.Error.Key, wantKey, w.Body)
	}
	return resp.Error.Params
}

func agentEnvBody(name, value string, secret bool) string {
	b, _ := json.Marshal(map[string]any{"name": name, "value": value, "secret": secret})
	return string(b)
}

// --- tests ---

func TestAgentEnv_NamespaceRoles(t *testing.T) {
	e := newAgentEnvEnv(t)
	for i, who := range []*model.AuthInfo{e.nsOwner, e.nsAdmin} {
		if w := e.do(who, "GET", e.nsPath(), ""); w.Code != http.StatusOK {
			t.Errorf("manager %d GET = %d, want 200: %s", i, w.Code, w.Body)
		}
		if w := e.do(who, "POST", e.nsPath(), agentEnvBody(fmt.Sprintf("V%d", i), "x", true)); w.Code != http.StatusCreated {
			t.Errorf("manager %d POST = %d, want 201: %s", i, w.Code, w.Body)
		}
	}
	if w := e.do(e.nsMember, "GET", e.nsPath(), ""); w.Code != http.StatusForbidden {
		t.Errorf("member GET = %d, want 403", w.Code)
	}
	if w := e.do(e.nsMember, "POST", e.nsPath(), agentEnvBody("M", "x", true)); w.Code != http.StatusForbidden {
		t.Errorf("member POST = %d, want 403", w.Code)
	}
	if w := e.do(e.outsider, "GET", e.nsPath(), ""); w.Code != http.StatusNotFound {
		t.Errorf("non-member GET = %d, want 404", w.Code)
	}
	if w := e.do(e.global, "POST", e.nsPath(), agentEnvBody("G", "x", true)); w.Code != http.StatusCreated {
		t.Errorf("global admin POST = %d, want 201: %s", w.Code, w.Body)
	}
	if w := e.do(e.nsOwner, "GET", "/namespaces/nope/"+PathAgentEnv, ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown namespace GET = %d, want 404", w.Code)
	}
}

func TestAgentEnv_RepositoryRoles(t *testing.T) {
	e := newAgentEnvEnv(t)
	if w := e.do(e.nsAdmin, "POST", e.repoPath(), agentEnvBody("R", "x", true)); w.Code != http.StatusCreated {
		t.Errorf("namespace admin POST = %d, want 201: %s", w.Code, w.Body)
	}
	if w := e.do(e.nsAdmin, "GET", e.repoPath(), ""); w.Code != http.StatusOK {
		t.Errorf("namespace admin GET = %d, want 200: %s", w.Code, w.Body)
	}
	if w := e.do(e.nsMember, "GET", e.repoPath(), ""); w.Code != http.StatusForbidden {
		t.Errorf("namespace member GET = %d, want 403", w.Code)
	}
	// A stranger learns nothing of which repositories exist.
	for name, id := range map[string]uuid.UUID{"real": e.r1, "made-up": uuid.New()} {
		if w := e.do(e.outsider, "GET", e.repoPathOf("one", id), ""); w.Code != http.StatusNotFound {
			t.Errorf("non-member GET of a %s repository = %d, want 404", name, w.Code)
		}
	}
	// R2 sits in namespace two: namespace one's owner sees nothing of it.
	if w := e.do(e.nsOwner, "GET", e.repoPathOf("one", e.r2), ""); w.Code != http.StatusNotFound {
		t.Errorf("repository of another namespace = %d, want 404", w.Code)
	}
	if w := e.do(e.nsOwner, "POST", e.repoPathOf("one", e.r2), agentEnvBody("X", "x", true)); w.Code != http.StatusNotFound {
		t.Errorf("POST to a repository of another namespace = %d, want 404", w.Code)
	}
	if w := e.do(e.nsOwner, "GET", e.repoPathOf("one", uuid.New()), ""); w.Code != http.StatusNotFound {
		t.Errorf("made-up repository for a manager = %d, want 404", w.Code)
	}
	if w := e.do(e.nsOwner, "GET", "/namespaces/one/"+PathRepositories+"/not-a-uuid/"+PathAgentEnv, ""); w.Code != http.StatusBadRequest {
		t.Errorf("malformed repository id = %d, want 400", w.Code)
	}
}

func TestAgentEnv_ProjectRoles(t *testing.T) {
	e := newAgentEnvEnv(t)
	for i, who := range []*model.AuthInfo{e.projOwner, e.projAdmin, e.global} {
		if w := e.do(who, "POST", e.projPath(), agentEnvBody(fmt.Sprintf("V%d", i), "x", true)); w.Code != http.StatusCreated {
			t.Errorf("manager %d POST = %d, want 201: %s", i, w.Code, w.Body)
		}
		if w := e.do(who, "GET", e.projPath(), ""); w.Code != http.StatusOK {
			t.Errorf("manager %d GET = %d, want 200: %s", i, w.Code, w.Body)
		}
	}
	if w := e.do(e.projMem, "GET", e.projPath(), ""); w.Code != http.StatusForbidden {
		t.Errorf("project member GET = %d, want 403", w.Code)
	}
	if w := e.do(e.nsOwner, "GET", e.projPath(), ""); w.Code != http.StatusNotFound {
		t.Errorf("namespace owner outside the project GET = %d, want 404", w.Code)
	}
}

func TestAgentEnv_SecretValueNeverReturned(t *testing.T) {
	e := newAgentEnvEnv(t)
	for _, path := range []string{e.nsPath(), e.repoPath(), e.projPath()} {
		w := e.do(e.global, "POST", path, `{"name":"API_KEY","value":"sk-123","secret":true}`)
		d := agentEnvData(t, w, http.StatusCreated)
		if _, has := d["value"]; has || strings.Contains(w.Body.String(), "sk-123") {
			t.Errorf("%s: POST body leaks the secret: %s", path, w.Body)
		}
		if d["secret"] != true || d["name"] != "API_KEY" {
			t.Errorf("%s: POST body = %v", path, d)
		}
		if w := e.do(e.global, "GET", path, ""); strings.Contains(w.Body.String(), "sk-123") || strings.Contains(w.Body.String(), `"value"`) {
			t.Errorf("%s: GET body leaks the secret: %s", path, w.Body)
		}
		w = e.do(e.global, "PATCH", path+"/API_KEY", `{"name":"API_KEY2"}`)
		d = agentEnvData(t, w, http.StatusOK)
		if _, has := d["value"]; has || strings.Contains(w.Body.String(), "sk-123") || d["name"] != "API_KEY2" {
			t.Errorf("%s: PATCH body leaks the secret or lacks the rename: %s", path, w.Body)
		}
	}
	d := e.post(t, e.global, e.nsPath(), `{"name":"URL","value":"https://x","secret":false}`)
	if d["value"] != "https://x" || d["secret"] != false {
		t.Errorf("plain variable body = %v, want its value", d)
	}
	list := agentEnvList(t, e.do(e.global, "GET", e.nsPath(), ""))
	for _, v := range list {
		if v["name"] == "URL" && v["value"] != "https://x" {
			t.Errorf("plain variable in the list = %v", v)
		}
	}
}

func TestAgentEnv_StoredEncrypted(t *testing.T) {
	e := newAgentEnvEnv(t)
	e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("PLAIN", "https://x", false))
	e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("SECRET", "sk-123", true))
	for name, want := range map[string]string{"PLAIN": "https://x", "SECRET": "sk-123"} {
		v, ok := e.store.stored(model.AgentEnvScopeNamespace, e.n1, name)
		if !ok {
			t.Fatalf("%s not stored", name)
		}
		if v.ValueEnc == want {
			t.Errorf("%s stored in the clear", name)
		}
		got, err := e.cipher.Decrypt(v.ValueEnc)
		if err != nil || got != want {
			t.Errorf("%s decrypts to %q (%v), want %q", name, got, err, want)
		}
	}
}

func TestAgentEnv_SecretDefaultsTrue(t *testing.T) {
	e := newAgentEnvEnv(t)
	d := e.post(t, e.nsOwner, e.nsPath(), `{"name":"TOKEN","value":"v"}`)
	if d["secret"] != true {
		t.Errorf("response secret = %v, want true", d["secret"])
	}
	if v, _ := e.store.stored(model.AgentEnvScopeNamespace, e.n1, "TOKEN"); !v.Secret {
		t.Error("stored Secret = false, want true")
	}
}

func TestAgentEnv_Patch(t *testing.T) {
	e := newAgentEnvEnv(t)
	plain := func(name string) string {
		t.Helper()
		v, ok := e.store.stored(model.AgentEnvScopeNamespace, e.n1, name)
		if !ok {
			t.Fatalf("%s not stored", name)
		}
		got, err := e.cipher.Decrypt(v.ValueEnc)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	patch := func(name, body string) *httptest.ResponseRecorder {
		return e.do(e.nsOwner, "PATCH", e.nsPath()+"/"+name, body)
	}

	t.Run("absent value keeps it, empty value stores empty", func(t *testing.T) {
		e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("A", "keep", false))
		agentEnvData(t, patch("A", `{"secret":false}`), http.StatusOK)
		if got := plain("A"); got != "keep" {
			t.Errorf("value after a patch without it = %q, want keep", got)
		}
		d := agentEnvData(t, patch("A", `{"value":""}`), http.StatusOK)
		if got := plain("A"); got != "" || d["value"] != "" {
			t.Errorf("value after an empty patch = %q (reply %v), want empty", got, d["value"])
		}
	})

	t.Run("plain to secret keeps the plaintext and hides it", func(t *testing.T) {
		e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("B", "hidden-now", false))
		w := patch("B", `{"secret":true}`)
		d := agentEnvData(t, w, http.StatusOK)
		if _, has := d["value"]; has || d["secret"] != true || strings.Contains(w.Body.String(), "hidden-now") {
			t.Errorf("reply = %s", w.Body)
		}
		if got := plain("B"); got != "hidden-now" {
			t.Errorf("stored plaintext = %q, want hidden-now", got)
		}
	})

	t.Run("secret to plain needs a value", func(t *testing.T) {
		e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("C", "old", true))
		agentEnvError(t, patch("C", `{"secret":false}`), http.StatusBadRequest, "agent_env_reveal_needs_value")
		if v, _ := e.store.stored(model.AgentEnvScopeNamespace, e.n1, "C"); !v.Secret {
			t.Error("a refused patch made C plain")
		}
		d := agentEnvData(t, patch("C", `{"secret":false,"value":"new"}`), http.StatusOK)
		if d["value"] != "new" || d["secret"] != false {
			t.Errorf("reply = %v, want plain new", d)
		}
	})

	t.Run("rename keeps the value, a taken name conflicts", func(t *testing.T) {
		e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("D", "dval", true))
		e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("E", "eval", true))
		d := agentEnvData(t, patch("D", `{"name":"D2"}`), http.StatusOK)
		if d["name"] != "D2" {
			t.Errorf("reply name = %v", d["name"])
		}
		if got := plain("D2"); got != "dval" {
			t.Errorf("renamed value = %q, want dval", got)
		}
		if _, ok := e.store.stored(model.AgentEnvScopeNamespace, e.n1, "D"); ok {
			t.Error("old name still stored")
		}
		params := agentEnvError(t, patch("E", `{"name":"D2"}`), http.StatusConflict, "agent_env_name_taken")
		if params["name"] != "D2" {
			t.Errorf("params = %v, want name D2", params)
		}
		agentEnvData(t, patch("E", `{"name":"E"}`), http.StatusOK)
		agentEnvError(t, patch("E", `{"name":"1bad"}`), http.StatusBadRequest, "agent_env_name_invalid")
	})

	t.Run("unknown name", func(t *testing.T) {
		params := agentEnvError(t, patch("NOPE", `{"value":"x"}`), http.StatusNotFound, "agent_env_not_found")
		if params["name"] != "NOPE" {
			t.Errorf("params = %v, want name NOPE", params)
		}
	})
}

func TestAgentEnv_Limits(t *testing.T) {
	e := newAgentEnvEnv(t)
	post := func(body string) *httptest.ResponseRecorder { return e.do(e.nsOwner, "POST", e.nsPath(), body) }

	agentEnvError(t, post(agentEnvBody("1A", "x", true)), http.StatusBadRequest, "agent_env_name_invalid")
	agentEnvError(t, post(agentEnvBody(strings.Repeat("A", 129), "x", true)), http.StatusBadRequest, "agent_env_name_invalid")
	agentEnvError(t, post(`{"value":"x"}`), http.StatusBadRequest, "agent_env_name_invalid")
	e.post(t, e.nsOwner, e.nsPath(), agentEnvBody(strings.Repeat("A", 128), "x", true))

	params := agentEnvError(t, post(agentEnvBody("BIG", strings.Repeat("a", 8193), true)), http.StatusBadRequest, "agent_env_value_too_long")
	if params["max"] != "8192" {
		t.Errorf("max = %v, want 8192", params["max"])
	}
	e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("EDGE", strings.Repeat("a", 8192), true))
	agentEnvError(t, post(agentEnvBody("NL", "a\nb", true)), http.StatusBadRequest, "agent_env_value_invalid")
	agentEnvError(t, post(agentEnvBody("NUL", "a\x00b", true)), http.StatusBadRequest, "agent_env_value_invalid")
	agentEnvError(t, e.do(e.nsOwner, "PATCH", e.nsPath()+"/EDGE", `{"value":"a\nb"}`), http.StatusBadRequest, "agent_env_value_invalid")

	agentEnvError(t, post(agentEnvBody("EDGE", "y", true)), http.StatusConflict, "agent_env_name_taken")

	// Two variables exist; fill the owner to 100, then the 101st is refused.
	for i := 0; i < 98; i++ {
		e.post(t, e.nsOwner, e.nsPath(), agentEnvBody(fmt.Sprintf("FILL_%d", i), "x", true))
	}
	params = agentEnvError(t, post(agentEnvBody("ONE_TOO_MANY", "x", true)), http.StatusBadRequest, "agent_env_owner_full")
	if params["max"] != "100" {
		t.Errorf("max = %v, want 100", params["max"])
	}
	// Another owner has its own allowance.
	e.post(t, e.nsOwner, e.repoPath(), agentEnvBody("FREE", "x", true))
}

func TestAgentEnv_AgentRefused(t *testing.T) {
	e := newAgentEnvEnv(t)
	system := &model.AuthInfo{UserID: e.nsOwner.UserID, GlobalRole: model.RoleAdmin, KeyType: model.KeyTypeSystem}
	for _, path := range []string{e.nsPath(), e.repoPath(), e.projPath()} {
		calls := []struct{ method, path, body string }{
			{"GET", path, ""},
			{"POST", path, agentEnvBody("X", "x", true)},
			{"PATCH", path + "/X", `{"value":"y"}`},
			{"DELETE", path + "/X", ""},
		}
		for _, c := range calls {
			agentEnvError(t, e.do(e.agent, c.method, c.path, c.body), http.StatusForbidden, "agent_env_agent_refused")
			if w := e.do(system, c.method, c.path, c.body); w.Code != http.StatusForbidden {
				t.Errorf("system key %s %s = %d, want 403", c.method, c.path, w.Code)
			}
		}
	}
	if n := e.store.callCount(); n != 0 {
		t.Errorf("the store saw %d calls, want none", n)
	}
}

// An agent user is refused wherever Loom Agent is, whatever role it is given.
func TestAgentEnv_Manage_AgentUserRefused(t *testing.T) {
	e := newAgentEnvEnv(t)
	agent := *e.nsOwner
	agent.Kind = model.UserKindAgent
	projectAgent := *e.projOwner
	projectAgent.Kind = model.UserKindAgent
	admin := *e.global
	admin.Kind = model.UserKindAgent
	calls := []struct {
		info               *model.AuthInfo
		method, path, body string
	}{}
	for _, c := range []struct {
		info *model.AuthInfo
		path string
	}{{&agent, e.nsPath()}, {&agent, e.repoPath()}, {&projectAgent, e.projPath()}, {&admin, e.nsPath()}} {
		for _, m := range []struct{ method, suffix, body string }{
			{"GET", "", ""},
			{"POST", "", agentEnvBody("X", "x", true)},
			{"PATCH", "/X", `{"value":"y"}`},
			{"DELETE", "/X", ""},
		} {
			calls = append(calls, struct {
				info               *model.AuthInfo
				method, path, body string
			}{c.info, m.method, c.path + m.suffix, m.body})
		}
	}
	for _, c := range calls {
		agentEnvError(t, e.do(c.info, c.method, c.path, c.body), http.StatusBadRequest, "agent_user_not_allowed")
	}
	for _, method := range []string{"GET", "PUT"} {
		agentEnvError(t, e.do(&agent, method, e.defaultsPath(), `{"names":[]}`), http.StatusBadRequest, "agent_user_not_allowed")
	}
	if n := e.store.callCount(); n != 0 {
		t.Errorf("the store saw %d calls, want none", n)
	}
}

func TestAgentEnv_Delete(t *testing.T) {
	e := newAgentEnvEnv(t)
	e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("GONE", "x", true))
	if w := e.do(e.nsOwner, "DELETE", e.nsPath()+"/GONE", ""); w.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d, want 204: %s", w.Code, w.Body)
	}
	for _, v := range agentEnvList(t, e.do(e.nsOwner, "GET", e.nsPath(), "")) {
		if v["name"] == "GONE" {
			t.Error("deleted variable still listed")
		}
	}
	params := agentEnvError(t, e.do(e.nsOwner, "DELETE", e.nsPath()+"/GONE", ""), http.StatusNotFound, "agent_env_not_found")
	if params["name"] != "GONE" {
		t.Errorf("params = %v, want name GONE", params)
	}
	if w := e.do(e.nsMember, "DELETE", e.nsPath()+"/GONE", ""); w.Code != http.StatusForbidden {
		t.Errorf("member DELETE = %d, want 403", w.Code)
	}
}

// --- a repository's default names ---

func agentEnvNames(t *testing.T, d map[string]any) []string {
	t.Helper()
	raw, ok := d["names"].([]any)
	if !ok {
		t.Fatalf("names = %v, want an array", d["names"])
	}
	out := make([]string, len(raw))
	for i, n := range raw {
		out[i] = n.(string)
	}
	return out
}

func TestAgentEnvDefaults_Candidates(t *testing.T) {
	e := newAgentEnvEnv(t)
	e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("ANTHROPIC_API_KEY", "sk-ant-secret", true))
	e.post(t, e.nsOwner, e.nsPath(), agentEnvBody("SHARED", "ns-plain", false))
	e.post(t, e.global, e.projPathOf("FIN"), agentEnvBody("FRED_API_KEY", "fred-secret", true))
	e.post(t, e.global, e.projPathOf("ELSE"), agentEnvBody("OTHER", "other-secret", true))
	e.post(t, e.nsOwner, e.repoPath(), agentEnvBody("SHARED", "repo-plain", false))
	if w := e.do(e.nsOwner, "PUT", e.defaultsPath(), `{"names":["OLD_TOKEN"]}`); w.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", w.Code, w.Body)
	}

	w := e.do(e.nsAdmin, "GET", e.defaultsPath(), "")
	d := agentEnvData(t, w, http.StatusOK)
	if got := agentEnvNames(t, d); len(got) != 1 || got[0] != "OLD_TOKEN" {
		t.Errorf("names = %v, want [OLD_TOKEN]", got)
	}
	cands, _ := d["candidates"].([]any)
	want := []map[string]any{
		{"name": "ANTHROPIC_API_KEY", "secret": true, "owner": "namespace", "overridden": false},
		{"name": "FRED_API_KEY", "secret": true, "owner": "project", "project_key": "FIN", "overridden": false},
		{"name": "SHARED", "secret": false, "owner": "namespace", "overridden": true},
	}
	if len(cands) != len(want) {
		t.Fatalf("candidates = %v, want %v", cands, want)
	}
	for i, c := range cands {
		got := c.(map[string]any)
		if len(got) != len(want[i]) {
			t.Errorf("candidate %d = %v, want %v", i, got, want[i])
			continue
		}
		for k, v := range want[i] {
			if got[k] != v {
				t.Errorf("candidate %d = %v, want %v", i, got, want[i])
				break
			}
		}
	}
	for _, leak := range []string{"sk-ant-secret", "fred-secret", "other-secret", "ns-plain", "repo-plain", `"value"`, "OTHER"} {
		if strings.Contains(w.Body.String(), leak) {
			t.Errorf("body holds %q: %s", leak, w.Body)
		}
	}
}

func TestAgentEnvDefaults_EmptyIsArrays(t *testing.T) {
	e := newAgentEnvEnv(t)
	w := e.do(e.nsOwner, "GET", e.defaultsPath(), "")
	d := agentEnvData(t, w, http.StatusOK)
	if _, ok := d["names"].([]any); !ok {
		t.Errorf("names = %v, want []", d["names"])
	}
	if _, ok := d["candidates"].([]any); !ok {
		t.Errorf("candidates = %v, want []", d["candidates"])
	}
}

func TestAgentEnvDefaults_Replace(t *testing.T) {
	e := newAgentEnvEnv(t)
	d := agentEnvData(t, e.do(e.nsOwner, "PUT", e.defaultsPath(), `{"names":["B","A","B"]}`), http.StatusOK)
	if got := agentEnvNames(t, d); strings.Join(got, ",") != "A,B" {
		t.Errorf("reply names = %v, want [A B]", got)
	}
	if got := e.store.defaults[e.r1]; strings.Join(got, ",") != "A,B" {
		t.Errorf("stored names = %v, want [A B]", got)
	}
	d = agentEnvData(t, e.do(e.nsOwner, "GET", e.defaultsPath(), ""), http.StatusOK)
	if got := agentEnvNames(t, d); strings.Join(got, ",") != "A,B" {
		t.Errorf("GET names = %v, want [A B]", got)
	}
	d = agentEnvData(t, e.do(e.nsOwner, "PUT", e.defaultsPath(), `{"names":[]}`), http.StatusOK)
	if got := agentEnvNames(t, d); len(got) != 0 {
		t.Errorf("reply names = %v, want none", got)
	}
	if got := e.store.defaults[e.r1]; len(got) != 0 {
		t.Errorf("stored names = %v, want none", got)
	}
	// A repository of another namespace is not reachable through this one.
	other := "/namespaces/one/" + PathRepositories + "/" + e.r2.String() + "/" + PathAgentEnvDefaults
	if w := e.do(e.nsOwner, "PUT", other, `{"names":["A"]}`); w.Code != http.StatusNotFound {
		t.Errorf("PUT to another namespace's repository = %d, want 404", w.Code)
	}
	if got := e.store.defaults[e.r2]; len(got) != 0 {
		t.Errorf("another namespace's repository stored %v", got)
	}
}

func TestAgentEnvDefaults_Invalid(t *testing.T) {
	e := newAgentEnvEnv(t)
	put := func(body string) *httptest.ResponseRecorder { return e.do(e.nsOwner, "PUT", e.defaultsPath(), body) }

	agentEnvError(t, put(`{"names":["1A"]}`), http.StatusBadRequest, "agent_env_name_invalid")
	agentEnvError(t, put(`{"names":["OK",""]}`), http.StatusBadRequest, "agent_env_name_invalid")

	names := make([]string, 301)
	for i := range names {
		names[i] = fmt.Sprintf("N_%d", i)
	}
	body, _ := json.Marshal(map[string]any{"names": names})
	params := agentEnvError(t, put(string(body)), http.StatusBadRequest, "agent_env_defaults_too_many")
	if params["max"] != "300" {
		t.Errorf("max = %v, want 300", params["max"])
	}
	body, _ = json.Marshal(map[string]any{"names": names[:300]})
	if w := put(string(body)); w.Code != http.StatusOK {
		t.Errorf("300 names = %d, want 200: %s", w.Code, w.Body)
	}
	// 301 entries that de-duplicate to 300 or fewer are fine.
	dup := append(append([]string{}, names[:300]...), names[0])
	body, _ = json.Marshal(map[string]any{"names": dup})
	if w := put(string(body)); w.Code != http.StatusOK {
		t.Errorf("301 entries with a duplicate = %d, want 200: %s", w.Code, w.Body)
	}

	if got := e.store.defaults[e.r1]; len(got) != 300 {
		t.Fatalf("setup: %d stored names, want 300", len(got))
	}
	for _, bad := range []string{`{}`, `{"names":null}`, `{"names":"A"}`, `not json`, ``} {
		if w := put(bad); w.Code != http.StatusBadRequest {
			t.Errorf("PUT %q = %d, want 400: %s", bad, w.Code, w.Body)
		}
	}
	if got := e.store.defaults[e.r1]; len(got) != 300 {
		t.Errorf("a refused request changed the stored names to %d", len(got))
	}
}

func TestAgentEnvDefaults_Roles(t *testing.T) {
	e := newAgentEnvEnv(t)
	system := &model.AuthInfo{UserID: e.nsOwner.UserID, GlobalRole: model.RoleAdmin, KeyType: model.KeyTypeSystem}
	for _, who := range []*model.AuthInfo{e.nsOwner, e.nsAdmin, e.global} {
		if w := e.do(who, "GET", e.defaultsPath(), ""); w.Code != http.StatusOK {
			t.Errorf("manager GET = %d, want 200: %s", w.Code, w.Body)
		}
		if w := e.do(who, "PUT", e.defaultsPath(), `{"names":["A"]}`); w.Code != http.StatusOK {
			t.Errorf("manager PUT = %d, want 200: %s", w.Code, w.Body)
		}
	}
	for _, method := range []string{"GET", "PUT"} {
		body := ""
		if method == "PUT" {
			body = `{"names":["B"]}`
		}
		if w := e.do(e.nsMember, method, e.defaultsPath(), body); w.Code != http.StatusForbidden {
			t.Errorf("member %s = %d, want 403", method, w.Code)
		}
		if w := e.do(e.outsider, method, e.defaultsPath(), body); w.Code != http.StatusNotFound {
			t.Errorf("non-member %s = %d, want 404", method, w.Code)
		}
		agentEnvError(t, e.do(e.agent, method, e.defaultsPath(), body), http.StatusForbidden, "agent_env_agent_refused")
		before := e.store.callCount()
		if w := e.do(system, method, e.defaultsPath(), body); w.Code != http.StatusForbidden {
			t.Errorf("system key %s = %d, want 403", method, w.Code)
		}
		if n := e.store.callCount() - before; n != 0 {
			t.Errorf("a system key's %s reached the store %d times", method, n)
		}
	}
	if got := e.store.defaults[e.r1]; strings.Join(got, ",") != "A" {
		t.Errorf("a refused PUT changed the stored names to %v", got)
	}
	if w := e.do(e.nsOwner, "GET", "/namespaces/one/"+PathRepositories+"/not-a-uuid/"+PathAgentEnvDefaults, ""); w.Code != http.StatusBadRequest {
		t.Errorf("malformed repository id = %d, want 400", w.Code)
	}
}

// --- the session route ---

// sessionPut stores a variable of the given scope and owner, its value
// encrypted with the harness cipher.
func (e *agentEnvEnv) sessionPut(t *testing.T, scope string, owner uuid.UUID, name, value string) {
	t.Helper()
	enc, err := e.cipher.Encrypt(value)
	if err != nil {
		t.Fatal(err)
	}
	v := model.AgentEnvVar{ID: uuid.New(), Scope: scope, Name: name, Secret: true, ValueEnc: enc}
	switch scope {
	case model.AgentEnvScopeNamespace:
		v.NamespaceID = &owner
	case model.AgentEnvScopeProject:
		v.ProjectID = &owner
	default:
		v.RepositoryID = &owner
	}
	e.store.vars = append(e.store.vars, v)
}

// session starts a session picking names and returns the info of its bot key.
func (e *agentEnvEnv) session(ns, repo *uuid.UUID, names ...string) *model.AuthInfo {
	key := uuid.New()
	e.store.sessions[key] = &model.AgentEnvSession{
		RowID: uuid.New(), ProjectID: e.p1, NamespaceID: ns, RepositoryID: repo, EnvNames: names,
	}
	return &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeUser, KeyID: key}
}

type sessionBody struct {
	Variables []map[string]string `json:"variables"`
	Missing   []string            `json:"missing"`
}

func sessionData(t *testing.T, w *httptest.ResponseRecorder) sessionBody {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", w.Code, w.Body)
	}
	var resp struct {
		Data sessionBody `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json %q: %v", w.Body, err)
	}
	return resp.Data
}

func TestAgentEnvSession_ReturnsPickedOnly(t *testing.T) {
	e := newAgentEnvEnv(t)
	e.sessionPut(t, model.AgentEnvScopeNamespace, e.n1, "A", "a-val")
	e.sessionPut(t, model.AgentEnvScopeNamespace, e.n1, "K", "ns-val")
	e.sessionPut(t, model.AgentEnvScopeRepository, e.r1, "K", "repo-val")
	e.sessionPut(t, model.AgentEnvScopeProject, e.p1, "Z", "z-val")
	info := e.session(&e.n1, &e.r1, "A", "GONE", "K")

	w := e.do(info, "GET", "/user/"+PathAgentEnv, "")
	got := sessionData(t, w)
	want := []map[string]string{{"name": "A", "value": "a-val"}, {"name": "K", "value": "repo-val"}}
	if fmt.Sprint(got.Variables) != fmt.Sprint(want) {
		t.Errorf("variables = %v, want %v", got.Variables, want)
	}
	if fmt.Sprint(got.Missing) != "[GONE]" {
		t.Errorf("missing = %v, want [GONE]", got.Missing)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
	if strings.Contains(w.Body.String(), "z-val") || strings.Contains(w.Body.String(), "ns-val") {
		t.Errorf("body holds an unpicked or overridden value: %s", w.Body)
	}
}

func TestAgentEnvSession_AlwaysArrays(t *testing.T) {
	e := newAgentEnvEnv(t)
	info := e.session(&e.n1, &e.r1)
	w := e.do(info, "GET", "/user/"+PathAgentEnv, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"variables":[]`) || !strings.Contains(w.Body.String(), `"missing":[]`) {
		t.Fatalf("got %d %s, want 200 with two empty arrays", w.Code, w.Body)
	}
}

func TestAgentEnvSession_OrderAndDuplicates(t *testing.T) {
	e := newAgentEnvEnv(t)
	e.sessionPut(t, model.AgentEnvScopeProject, e.p1, "B", "b")
	e.sessionPut(t, model.AgentEnvScopeProject, e.p1, "api_key", "lower")
	info := e.session(&e.n1, &e.r1, "B", "ZZ", "API_KEY", "ZZ", "api_key", "AA", "B")
	got := sessionData(t, e.do(info, "GET", "/user/"+PathAgentEnv, ""))
	want := []map[string]string{{"name": "B", "value": "b"}, {"name": "api_key", "value": "lower"}}
	if fmt.Sprint(got.Variables) != fmt.Sprint(want) {
		t.Errorf("variables = %v, want sorted by name %v", got.Variables, want)
	}
	if fmt.Sprint(got.Missing) != "[ZZ API_KEY AA]" {
		t.Errorf("missing = %v, want [ZZ API_KEY AA] (picked order, no duplicates, exact case)", got.Missing)
	}
}

func TestAgentEnvSession_Refusals(t *testing.T) {
	e := newAgentEnvEnv(t)
	e.sessionPut(t, model.AgentEnvScopeNamespace, e.n1, "A", "a-val")
	live := e.session(&e.n1, &e.r1, "A")
	// The fake knows running sessions only, so an ended session is one it no
	// longer holds; the real query's ended-session filter runs against
	// Postgres in TestDB_AgentEnv_SessionByAPIKey.
	ended := e.session(&e.n1, &e.r1, "A")
	delete(e.store.sessions, ended.KeyID)
	cases := []struct {
		name      string
		info      *model.AuthInfo
		wantCalls int
	}{
		{"a login", &model.AuthInfo{UserID: uuid.New()}, 0},
		{"a system key", &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem, KeyID: live.KeyID}, 0},
		{"a user key without an id", &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeUser}, 0},
		{"an ended session's key", ended, 1},
		{"a user key without a session", &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeUser, KeyID: uuid.New()}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := e.store.callCount()
			w := e.do(tc.info, "GET", "/user/"+PathAgentEnv, "")
			agentEnvError(t, w, http.StatusNotFound, "agent_env_session_not_found")
			if got := e.store.callCount() - before; got != tc.wantCalls {
				t.Errorf("store saw %d calls, want %d", got, tc.wantCalls)
			}
			if strings.Contains(w.Body.String(), "a-val") {
				t.Errorf("body holds a value: %s", w.Body)
			}
		})
	}
	t.Run("no auth info", func(t *testing.T) {
		if w := e.do(nil, "GET", "/user/"+PathAgentEnv, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("status %d, want 401", w.Code)
		}
	})
}

func TestAgentEnvSession_NoNamespaceNoRepository(t *testing.T) {
	e := newAgentEnvEnv(t)
	e.sessionPut(t, model.AgentEnvScopeNamespace, e.n1, "NS", "ns")
	e.sessionPut(t, model.AgentEnvScopeProject, e.p1, "PR", "pr")
	e.sessionPut(t, model.AgentEnvScopeRepository, e.r1, "RP", "rp")

	t.Run("no namespace", func(t *testing.T) {
		got := sessionData(t, e.do(e.session(nil, &e.r1, "NS", "PR", "RP"), "GET", "/user/"+PathAgentEnv, ""))
		if fmt.Sprint(got.Variables) != "[map[name:PR value:pr] map[name:RP value:rp]]" || fmt.Sprint(got.Missing) != "[NS]" {
			t.Errorf("got %v missing %v", got.Variables, got.Missing)
		}
	})
	t.Run("no repository", func(t *testing.T) {
		got := sessionData(t, e.do(e.session(&e.n1, nil, "NS", "PR", "RP"), "GET", "/user/"+PathAgentEnv, ""))
		if fmt.Sprint(got.Variables) != "[map[name:NS value:ns] map[name:PR value:pr]]" || fmt.Sprint(got.Missing) != "[RP]" {
			t.Errorf("got %v missing %v", got.Variables, got.Missing)
		}
	})
	t.Run("a deleted repository's variable is missing", func(t *testing.T) {
		info := e.session(&e.n1, &e.r1, "RP")
		e.store.mu.Lock()
		kept := e.store.vars[:0]
		for _, v := range e.store.vars {
			if v.Scope != model.AgentEnvScopeRepository {
				kept = append(kept, v)
			}
		}
		e.store.vars = kept
		e.store.mu.Unlock()
		got := sessionData(t, e.do(info, "GET", "/user/"+PathAgentEnv, ""))
		if len(got.Variables) != 0 || fmt.Sprint(got.Missing) != "[RP]" {
			t.Errorf("got %v missing %v, want RP missing", got.Variables, got.Missing)
		}
	})
}

func TestAgentEnvSession_Undecryptable(t *testing.T) {
	e := newAgentEnvEnv(t)
	e.sessionPut(t, model.AgentEnvScopeNamespace, e.n1, "GOOD", "good-secret")
	e.sessionPut(t, model.AgentEnvScopeProject, e.p1, "BAD", "x")
	e.store.vars[len(e.store.vars)-1].ValueEnc = "garbage"
	// GOOD is picked first, so a value decrypted before the failure would be
	// in hand when it comes, and the body check below would catch it leaking.
	info := e.session(&e.n1, &e.r1, "GOOD", "BAD")

	w := e.do(info, "GET", "/user/"+PathAgentEnv, "")
	params := agentEnvError(t, w, http.StatusInternalServerError, "agent_env_decrypt_failed")
	if params["name"] != "BAD" {
		t.Errorf("params = %v, want name BAD", params)
	}
	if strings.Contains(w.Body.String(), "good-secret") || strings.Contains(w.Body.String(), "garbage") {
		t.Errorf("body holds a value: %s", w.Body)
	}
}
