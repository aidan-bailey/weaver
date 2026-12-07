package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// --- fakes ---

// askRepo is an in-memory service.AssistantSkillRepo. Names are unique per
// scope among live skills, as in the database.
type askRepo struct {
	mu       sync.Mutex
	skills   map[uuid.UUID]*model.AssistantSkill
	versions map[uuid.UUID][]model.AssistantSkillVersion // oldest first
	n        int
}

func newAskRepo() *askRepo {
	return &askRepo{skills: map[uuid.UUID]*model.AssistantSkill{}, versions: map[uuid.UUID][]model.AssistantSkillVersion{}}
}

func askSameScope(a, b *model.AssistantSkill) bool {
	if a.Scope != b.Scope || (a.ScopeID == nil) != (b.ScopeID == nil) {
		return false
	}
	return a.ScopeID == nil || *a.ScopeID == *b.ScopeID
}

func (r *askRepo) tick() time.Time {
	r.n++
	return time.Unix(int64(r.n), 0).UTC()
}

func (r *askRepo) ListByScope(_ context.Context, scope string, scopeID *uuid.UUID) ([]model.AssistantSkill, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	probe := &model.AssistantSkill{Scope: scope, ScopeID: scopeID}
	out := []model.AssistantSkill{}
	for _, s := range r.skills {
		if s.DeletedAt == nil && askSameScope(s, probe) {
			out = append(out, *s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (r *askRepo) ListForContext(context.Context, *uuid.UUID, *uuid.UUID, uuid.UUID) ([]model.AssistantSkill, error) {
	return nil, nil
}

func (r *askRepo) GetByID(_ context.Context, id uuid.UUID, includeDeleted bool) (*model.AssistantSkill, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.skills[id]
	if !ok || (s.DeletedAt != nil && !includeDeleted) {
		return nil, model.ErrNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *askRepo) clash(s *model.AssistantSkill, name string) bool {
	for _, o := range r.skills {
		if o.ID != s.ID && o.DeletedAt == nil && askSameScope(o, s) && o.Name == name {
			return true
		}
	}
	return false
}

func (r *askRepo) addVersion(s *model.AssistantSkill, restoredFrom *int, by uuid.UUID) {
	r.versions[s.ID] = append(r.versions[s.ID], model.AssistantSkillVersion{
		ID: uuid.New(), SkillID: s.ID, Version: s.Version, Name: s.Name, Description: s.Description, Body: s.Body,
		RestoredFrom: restoredFrom, EditedBy: &by, EditedAt: r.tick(),
	})
}

func (r *askRepo) Create(_ context.Context, s *model.AssistantSkill) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.clash(s, s.Name) {
		return model.ErrAlreadyExists
	}
	s.ID = uuid.New()
	s.Version = 1
	s.CreatedAt = r.tick()
	s.UpdatedAt = s.CreatedAt
	cp := *s
	r.skills[s.ID] = &cp
	by := uuid.Nil
	if s.CreatedBy != nil {
		by = *s.CreatedBy
	}
	r.addVersion(&cp, nil, by)
	return nil
}

func (r *askRepo) Update(_ context.Context, w model.AssistantSkillWrite) (*model.AssistantSkill, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.skills[w.SkillID]
	if !ok || cur.DeletedAt != nil {
		return nil, false, model.ErrNotFound
	}
	next, changed := w.Apply(*cur)
	if !changed {
		cp := *cur
		return &cp, false, nil
	}
	if r.clash(cur, next.Name) {
		return nil, false, model.ErrAlreadyExists
	}
	next.Version = cur.Version + 1
	next.UpdatedAt = r.tick()
	*cur = next
	r.addVersion(cur, w.RestoredFrom, w.EditedBy)
	cp := *cur
	return &cp, true, nil
}

func (r *askRepo) SoftDelete(_ context.Context, id, _ uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.skills[id]
	if !ok || s.DeletedAt != nil {
		return model.ErrNotFound
	}
	now := r.tick()
	s.DeletedAt = &now
	return nil
}

func (r *askRepo) ListVersions(_ context.Context, id uuid.UUID) ([]model.AssistantSkillVersion, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	vs := r.versions[id]
	out := make([]model.AssistantSkillVersion, 0, len(vs))
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		v.Body = ""
		out = append(out, v)
	}
	return out, nil
}

func (r *askRepo) GetVersion(_ context.Context, id uuid.UUID, version int) (*model.AssistantSkillVersion, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, v := range r.versions[id] {
		if v.Version == version {
			return &v, nil
		}
	}
	return nil, model.ErrNotFound
}

type askNamespaces struct{ ns *model.Namespace }

func (a askNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if slug != a.ns.Slug {
		return nil, model.ErrNotFound
	}
	return a.ns, nil
}

func (a askNamespaces) GetByID(_ context.Context, id uuid.UUID) (*model.Namespace, error) {
	if id != a.ns.ID {
		return nil, model.ErrNotFound
	}
	return a.ns, nil
}

type askNamespaceMembers map[uuid.UUID]string // user -> role

func (m askNamespaceMembers) GetByNamespaceAndUser(_ context.Context, ns, user uuid.UUID) (*model.NamespaceMember, error) {
	role, ok := m[user]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.NamespaceMember{NamespaceID: ns, UserID: user, Role: role}, nil
}

// askProjects resolves one project, and only under its namespace in ctx, the
// way the repository does.
type askProjects struct{ p *model.Project }

func (a askProjects) GetByKey(ctx context.Context, key string) (*model.Project, error) {
	if key != a.p.Key || model.NamespaceIDFromContext(ctx) != *a.p.NamespaceID {
		return nil, model.ErrNotFound
	}
	return a.p, nil
}

func (a askProjects) GetByID(_ context.Context, id uuid.UUID) (*model.Project, error) {
	if id != a.p.ID {
		return nil, model.ErrNotFound
	}
	return a.p, nil
}

type askProjectMembers map[uuid.UUID]string // user -> role

func (m askProjectMembers) GetByProjectAndUser(_ context.Context, p, user uuid.UUID) (*model.ProjectMember, error) {
	role, ok := m[user]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.ProjectMember{ProjectID: p, UserID: user, Role: role}, nil
}

// --- harness ---

type askEnv struct {
	router  chi.Router
	admin   *model.AuthInfo
	owner   *model.AuthInfo // owner of project ADEVT in namespace acme
	member  *model.AuthInfo // member of namespace acme
	ns      *model.Namespace
	project *model.Project
}

// newAskEnv mounts the handler the way api/cmd/server/main.go does: the four
// collections under their scopes (the project one behind a middleware that
// sets the namespace, as middleware.Namespace does) and the by-ID routes.
func newAskEnv(t *testing.T) *askEnv {
	t.Helper()
	ns := &model.Namespace{ID: uuid.New(), Slug: "acme"}
	project := &model.Project{ID: uuid.New(), Key: "ADEVT", NamespaceID: &ns.ID}
	e := &askEnv{
		admin:   &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin},
		owner:   &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
		member:  &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
		ns:      ns,
		project: project,
	}
	svc := service.NewAssistantSkillService(service.AssistantSkillDeps{
		Repo:             newAskRepo(),
		Namespaces:       askNamespaces{ns},
		NamespaceMembers: askNamespaceMembers{e.owner.UserID: model.NamespaceRoleOwner, e.member.UserID: model.NamespaceRoleMember},
		Projects:         askProjects{project},
		ProjectMembers:   askProjectMembers{e.owner.UserID: model.ProjectRoleOwner},
	})
	h := NewAssistantSkillHandler(svc)

	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		r.Route("/admin", func(r chi.Router) {
			r.Use(middleware.RequireAdmin)
			r.Route("/"+PathAssistantSkills, h.ScopeRoutes(model.AssistantSkillScopeGlobal))
		})
		r.Route("/namespaces/{slug}", func(r chi.Router) {
			r.Route("/"+PathAssistantSkills, h.ScopeRoutes(model.AssistantSkillScopeNamespace))
		})
		r.Route("/user/"+PathAssistantSkills, h.ScopeRoutes(model.AssistantSkillScopeUser))
		r.Route("/{namespace}", func(r chi.Router) {
			r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					next.ServeHTTP(w, req.WithContext(model.ContextWithNamespaceID(req.Context(), ns.ID)))
				})
			})
			r.Route("/projects/{projectKey}/"+PathAssistantSkills, h.ScopeRoutes(model.AssistantSkillScopeProject))
		})
		r.Route("/"+PathAssistantSkills, h.Routes)
	})
	e.router = r
	return e
}

func (e *askEnv) do(info *model.AuthInfo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewBufferString(body))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func askJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json %q: %v", w.Body, err)
	}
	return resp
}

// askData returns the response's "data" object, failing unless the status is want.
func askData(t *testing.T, w *httptest.ResponseRecorder, want int) map[string]any {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
	}
	d, _ := askJSON(t, w)["data"].(map[string]any)
	return d
}

func askBody(name, body string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "description": "does a thing", "body": body})
	return string(b)
}

const (
	askProjectPath = "/acme/projects/ADEVT/" + PathAssistantSkills
	askNsPath      = "/namespaces/acme/" + PathAssistantSkills
)

// createProjectSkill creates a skill in the project as its owner and returns its ID.
func (e *askEnv) createProjectSkill(t *testing.T, name, body string) string {
	t.Helper()
	d := askData(t, e.do(e.owner, "POST", askProjectPath, askBody(name, body)), http.StatusCreated)
	return d["id"].(string)
}

// --- tests ---

func TestAssistantSkillHandler_CreateProject_201(t *testing.T) {
	e := newAskEnv(t)
	d := askData(t, e.do(e.owner, "POST", askProjectPath, askBody("review", "Review it.")), http.StatusCreated)
	for k, want := range map[string]any{
		"scope": "project", "project_key": "ADEVT", "namespace": "acme", "version": float64(1),
		"name": "review", "description": "does a thing", "body": "Review it.",
	} {
		if d[k] != want {
			t.Errorf("%s = %v, want %v", k, d[k], want)
		}
	}
	for _, k := range []string{"id", "created_by", "created_at", "updated_at"} {
		if d[k] == nil {
			t.Errorf("%s missing", k)
		}
	}

	list := askJSON(t, e.do(e.owner, "GET", askProjectPath, ""))["data"].([]any)
	if len(list) != 1 {
		t.Fatalf("list = %v", list)
	}
}

func TestAssistantSkillHandler_ScopeLabelsOmitted(t *testing.T) {
	e := newAskEnv(t)
	d := askData(t, e.do(e.admin, "POST", "/admin/"+PathAssistantSkills, askBody("g", "x")), http.StatusCreated)
	if _, ok := d["namespace"]; ok {
		t.Errorf("global skill has namespace: %v", d)
	}
	if _, ok := d["project_key"]; ok {
		t.Errorf("global skill has project_key: %v", d)
	}
	d = askData(t, e.do(e.admin, "POST", askNsPath, askBody("n", "x")), http.StatusCreated)
	if d["namespace"] != "acme" || d["scope"] != "namespace" {
		t.Errorf("namespace skill = %v", d)
	}
	if _, ok := d["project_key"]; ok {
		t.Errorf("namespace skill has project_key: %v", d)
	}
}

func TestAssistantSkillHandler_EmptyListIsArray(t *testing.T) {
	e := newAskEnv(t)
	w := e.do(e.owner, "GET", "/user/"+PathAssistantSkills, "")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"data":[]}` {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAssistantSkillHandler_CreateValidation_400Keyed(t *testing.T) {
	e := newAskEnv(t)
	w := e.do(e.owner, "POST", askProjectPath, askBody("Bad Name", "x"))
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_skill_name_invalid" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	w = e.do(e.owner, "POST", askProjectPath, askBody("long", strings.Repeat("a", 16385)))
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "assistant_skill_body_too_long" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	params := askJSON(t, w)["error"].(map[string]any)["params"].(map[string]any)
	if params["max"] != "16384" {
		t.Errorf("params = %v", params)
	}

	if w := e.do(e.owner, "POST", askProjectPath, `{"name":`); w.Code != http.StatusBadRequest {
		t.Errorf("bad json: %d", w.Code)
	}
}

func TestAssistantSkillHandler_NameTaken_409(t *testing.T) {
	e := newAskEnv(t)
	e.createProjectSkill(t, "review", "one")
	w := e.do(e.owner, "POST", askProjectPath, askBody("review", "two"))
	if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_skill_name_taken" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAssistantSkillHandler_NamespaceMember_403(t *testing.T) {
	e := newAskEnv(t)
	if w := e.do(e.member, "POST", askNsPath, askBody("x", "y")); w.Code != http.StatusForbidden {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := e.do(e.owner, "POST", askNsPath, askBody("x", "y")); w.Code != http.StatusCreated {
		t.Fatalf("owner: %d %s", w.Code, w.Body)
	}
}

func TestAssistantSkillHandler_UnknownNamespace_404(t *testing.T) {
	e := newAskEnv(t)
	if w := e.do(e.admin, "GET", "/namespaces/nope/"+PathAssistantSkills, ""); w.Code != http.StatusNotFound {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAssistantSkillHandler_OthersPersonal_404(t *testing.T) {
	e := newAskEnv(t)
	id := askData(t, e.do(e.owner, "POST", "/user/"+PathAssistantSkills, askBody("mine", "x")), http.StatusCreated)["id"].(string)
	w := e.do(e.admin, "GET", "/"+PathAssistantSkills+"/"+id, "")
	if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "assistant_skill_not_found" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := e.do(e.owner, "GET", "/"+PathAssistantSkills+"/"+id, ""); w.Code != http.StatusOK {
		t.Fatalf("owner: %d %s", w.Code, w.Body)
	}
}

func TestAssistantSkillHandler_PatchVersionsRestore(t *testing.T) {
	e := newAskEnv(t)
	id := e.createProjectSkill(t, "review", "first")
	base := "/" + PathAssistantSkills + "/" + id

	d := askData(t, e.do(e.owner, "PATCH", base, `{"body":"second"}`), http.StatusOK)
	if d["version"] != float64(2) || d["body"] != "second" || d["name"] != "review" {
		t.Fatalf("patched = %v", d)
	}

	vs := askJSON(t, e.do(e.owner, "GET", base+"/versions", ""))["data"].([]any)
	if len(vs) != 2 {
		t.Fatalf("versions = %v", vs)
	}
	newest := vs[0].(map[string]any)
	if newest["version"] != float64(2) || vs[1].(map[string]any)["version"] != float64(1) {
		t.Errorf("not newest first: %v", vs)
	}
	for _, v := range vs {
		if _, ok := v.(map[string]any)["body"]; ok {
			t.Errorf("list entry has a body: %v", v)
		}
	}

	v1 := askData(t, e.do(e.owner, "GET", base+"/versions/1", ""), http.StatusOK)
	if v1["body"] != "first" || v1["version"] != float64(1) {
		t.Errorf("v1 = %v", v1)
	}

	d = askData(t, e.do(e.owner, "POST", base+"/versions/1/restore", ""), http.StatusOK)
	if d["version"] != float64(3) || d["body"] != "first" {
		t.Fatalf("restored = %v", d)
	}
	vs = askJSON(t, e.do(e.owner, "GET", base+"/versions", ""))["data"].([]any)
	if first := vs[0].(map[string]any); first["restored_from"] != float64(1) || first["version"] != float64(3) {
		t.Errorf("first entry = %v", first)
	}

	w := e.do(e.owner, "GET", base+"/versions/9", "")
	if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "assistant_skill_version_not_found" {
		t.Errorf("missing version: %d %s", w.Code, w.Body)
	}
}

func TestAssistantSkillHandler_PatchValidationAndRename(t *testing.T) {
	e := newAskEnv(t)
	e.createProjectSkill(t, "taken", "x")
	id := e.createProjectSkill(t, "other", "x")
	base := "/" + PathAssistantSkills + "/" + id

	w := e.do(e.owner, "PATCH", base, `{"name":"taken"}`)
	if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_skill_name_taken" {
		t.Errorf("rename onto a taken name: %d %s", w.Code, w.Body)
	}
	if w := e.do(e.owner, "PATCH", base, `{"description":""}`); w.Code != http.StatusBadRequest {
		t.Errorf("blank description: %d %s", w.Code, w.Body)
	}
	if w := e.do(e.owner, "PATCH", base, `{`); w.Code != http.StatusBadRequest {
		t.Errorf("bad json: %d", w.Code)
	}
	d := askData(t, e.do(e.owner, "PATCH", base, `{"name":"renamed"}`), http.StatusOK)
	if d["name"] != "renamed" {
		t.Errorf("renamed = %v", d)
	}
}

func TestAssistantSkillHandler_Delete_204ThenGet404(t *testing.T) {
	e := newAskEnv(t)
	id := e.createProjectSkill(t, "review", "x")
	base := "/" + PathAssistantSkills + "/" + id
	if w := e.do(e.owner, "DELETE", base, ""); w.Code != http.StatusNoContent || w.Body.Len() != 0 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := e.do(e.owner, "GET", base, ""); w.Code != http.StatusNotFound {
		t.Fatalf("get after delete: %d %s", w.Code, w.Body)
	}
	if w := e.do(e.owner, "DELETE", base, ""); w.Code != http.StatusNotFound {
		t.Fatalf("second delete: %d", w.Code)
	}
}

func TestAssistantSkillHandler_BadParams_400(t *testing.T) {
	e := newAskEnv(t)
	id := e.createProjectSkill(t, "review", "x")
	for _, tc := range []struct{ method, path string }{
		{"GET", "/" + PathAssistantSkills + "/nope"},
		{"PATCH", "/" + PathAssistantSkills + "/nope"},
		{"DELETE", "/" + PathAssistantSkills + "/nope"},
		{"GET", "/" + PathAssistantSkills + "/nope/versions"},
		{"GET", "/" + PathAssistantSkills + "/" + id + "/versions/x"},
		{"POST", "/" + PathAssistantSkills + "/" + id + "/versions/x/restore"},
	} {
		if w := e.do(e.owner, tc.method, tc.path, `{}`); w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body)
		}
	}
}

func TestAssistantSkillHandler_GlobalAdminOnly(t *testing.T) {
	e := newAskEnv(t)
	if w := e.do(e.owner, "GET", "/admin/"+PathAssistantSkills, ""); w.Code != http.StatusForbidden {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
