package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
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

// --- fakes of the lookups the label service consumes ---

type labelNamespaceLookup struct {
	byID map[uuid.UUID]*model.Namespace
}

func (l labelNamespaceLookup) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	for _, ns := range l.byID {
		if ns.Slug == slug {
			return ns, nil
		}
	}
	return nil, model.ErrNotFound
}

func (l labelNamespaceLookup) GetByID(_ context.Context, id uuid.UUID) (*model.Namespace, error) {
	if ns, ok := l.byID[id]; ok {
		return ns, nil
	}
	return nil, model.ErrNotFound
}

type labelNamespaceMembers map[[2]uuid.UUID]string // namespace, user -> role

func (m labelNamespaceMembers) GetByNamespaceAndUser(_ context.Context, ns, user uuid.UUID) (*model.NamespaceMember, error) {
	role, ok := m[[2]uuid.UUID{ns, user}]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.NamespaceMember{NamespaceID: ns, UserID: user, Role: role}, nil
}

// labelProjectLookup resolves projects by key under the namespace in ctx, the
// way the repository does; a project without a namespace is found under any.
type labelProjectLookup struct{ store *fakeLabelStore }

func (l labelProjectLookup) GetByKey(ctx context.Context, key string) (*model.Project, error) {
	l.store.mu.Lock()
	defer l.store.mu.Unlock()
	ns := model.NamespaceIDFromContext(ctx)
	for id, p := range l.store.projects {
		if p.Key == key && !p.Deleted && (p.NamespaceID == nil || *p.NamespaceID == ns) {
			return &model.Project{ID: id, Key: p.Key, NamespaceID: p.NamespaceID}, nil
		}
	}
	return nil, model.ErrNotFound
}

func (l labelProjectLookup) GetByID(_ context.Context, id uuid.UUID) (*model.Project, error) {
	l.store.mu.Lock()
	defer l.store.mu.Unlock()
	p, ok := l.store.projects[id]
	if !ok || p.Deleted {
		return nil, model.ErrNotFound
	}
	return &model.Project{ID: id, Key: p.Key, NamespaceID: p.NamespaceID}, nil
}

type labelProjectMembers map[[2]uuid.UUID]string // project, user -> role

func (m labelProjectMembers) GetByProjectAndUser(_ context.Context, p, user uuid.UUID) (*model.ProjectMember, error) {
	role, ok := m[[2]uuid.UUID{p, user}]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.ProjectMember{ProjectID: p, UserID: user, Role: role}, nil
}

type labelRepoLookup struct{ store *fakeLabelStore }

func (l labelRepoLookup) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	l.store.mu.Lock()
	defer l.store.mu.Unlock()
	r, ok := l.store.repos[id]
	if !ok || r.Deleted {
		return nil, model.ErrNotFound
	}
	return &model.SourceRepo{ID: id, NamespaceID: r.NamespaceID, Name: r.Name}, nil
}

type labelItemLookup map[[2]any]uuid.UUID // project, number -> item id

func (m labelItemLookup) GetByProjectAndNumber(_ context.Context, project uuid.UUID, number int) (*model.WorkItem, error) {
	id, ok := m[[2]any{project, number}]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.WorkItem{ID: id, ProjectID: project}, nil
}

type labelRepoLinkLookup map[uuid.UUID][]uuid.UUID // item -> linked repositories

func (m labelRepoLinkLookup) ListByWorkItem(_ context.Context, item, _ uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	var out []model.WorkItemSourceRepo
	for _, r := range m[item] {
		out = append(out, model.WorkItemSourceRepo{SourceRepo: model.SourceRepo{ID: r}, Assigned: true})
	}
	return out, nil
}

// labelPublisher records every published message.
type labelPublisher struct {
	mu   sync.Mutex
	msgs []labelPublished
}

type labelPublished struct {
	Subject string
	Data    any
}

func (p *labelPublisher) Publish(subject string, data any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.msgs = append(p.msgs, labelPublished{subject, data})
	return nil
}

// reindexed returns the entity ids of the embed.index messages, and fails
// when anything else was published.
func (p *labelPublisher) reindexed(t *testing.T) []uuid.UUID {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	var ids []uuid.UUID
	for _, m := range p.msgs {
		evt, ok := m.Data.(model.EmbedIndexEvent)
		if m.Subject != "embed.index" || !ok {
			t.Errorf("published %q %#v, want only embed.index", m.Subject, m.Data)
			continue
		}
		ids = append(ids, evt.EntityID)
	}
	return ids
}

// labelFlagOn is a settings store whose every flag is on.
type labelFlagOn struct{}

func (labelFlagOn) Upsert(context.Context, *model.SystemSetting) error { return nil }
func (labelFlagOn) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	return &model.SystemSetting{Key: key, Value: json.RawMessage("true")}, nil
}
func (labelFlagOn) List(context.Context) ([]model.SystemSetting, error) { return nil, nil }
func (labelFlagOn) Delete(context.Context, string) error                { return nil }

// --- harness ---

// labelEnv is the world of the duplicate-rule tests: namespaces N1 (one) and N2
// (two) and the default namespace; projects P1 and P2 (in N1), P3 (in N2), P4
// (in default) and P0 (in none); repositories R1 (in N1, assigned to P1), R2
// (in N1, assigned to nothing) and R3 (in default).
type labelEnv struct {
	router chi.Router
	store  *fakeLabelStore
	pub    *labelPublisher

	n1, n2, nd         uuid.UUID
	p0, p1, p2, p3, p4 uuid.UUID
	r1, r2, r3         uuid.UUID
	item1, item2       uuid.UUID // numbers 1 and 2 of P1
	linkedRepos        labelRepoLinkLookup

	instAdmin  *model.AuthInfo // instance admin
	nsAdmin    *model.AuthInfo // admin of N1, in no project
	projAdmin  *model.AuthInfo // admin of P1, member of N1
	projMember *model.AuthInfo // member of P1, member of N1
	outsider   *model.AuthInfo // member of nothing
}

func newLabelEnv(t *testing.T) *labelEnv {
	t.Helper()
	e := &labelEnv{
		store: newFakeLabelStore(), pub: &labelPublisher{},
		n1: uuid.New(), n2: uuid.New(), nd: uuid.New(),
		p0: uuid.New(), p1: uuid.New(), p2: uuid.New(), p3: uuid.New(), p4: uuid.New(),
		r1: uuid.New(), r2: uuid.New(), r3: uuid.New(),
		item1: uuid.New(), item2: uuid.New(),
	}
	user := func(role string) *model.AuthInfo { return &model.AuthInfo{UserID: uuid.New(), GlobalRole: role} }
	e.instAdmin, e.nsAdmin, e.projAdmin = user(model.RoleAdmin), user(model.RoleUser), user(model.RoleUser)
	e.projMember, e.outsider = user(model.RoleUser), user(model.RoleUser)

	s := e.store
	s.nsSlugs = map[uuid.UUID]string{e.n1: "one", e.n2: "two", e.nd: model.DefaultNamespaceSlug}
	s.projects = map[uuid.UUID]fakeLabelProject{
		e.p0: {Key: "P0"},
		e.p1: {NamespaceID: &e.n1, Key: "P1"}, e.p2: {NamespaceID: &e.n1, Key: "P2"},
		e.p3: {NamespaceID: &e.n2, Key: "P3"}, e.p4: {NamespaceID: &e.nd, Key: "P4"},
	}
	s.repos = map[uuid.UUID]fakeLabelRepo{
		e.r1: {NamespaceID: e.n1, Name: "R1"}, e.r2: {NamespaceID: e.n1, Name: "R2"},
		e.r3: {NamespaceID: e.nd, Name: "R3"},
	}
	s.assigned[[2]uuid.UUID{e.p1, e.r1}] = true

	namespaces := labelNamespaceLookup{byID: map[uuid.UUID]*model.Namespace{
		e.n1: {ID: e.n1, Slug: "one"}, e.n2: {ID: e.n2, Slug: "two"},
		e.nd: {ID: e.nd, Slug: model.DefaultNamespaceSlug, IsDefault: true},
	}}
	nsMembers := labelNamespaceMembers{
		{e.n1, e.nsAdmin.UserID}:    model.NamespaceRoleAdmin,
		{e.n1, e.projAdmin.UserID}:  model.NamespaceRoleMember,
		{e.n1, e.projMember.UserID}: model.NamespaceRoleMember,
	}
	projMembers := labelProjectMembers{
		{e.p1, e.projAdmin.UserID}:  model.ProjectRoleAdmin,
		{e.p1, e.projMember.UserID}: model.ProjectRoleMember,
	}
	e.linkedRepos = labelRepoLinkLookup{e.item1: {e.r1}}
	items := labelItemLookup{{e.p1, 1}: e.item1, {e.p1, 2}: e.item2}

	svc := service.NewLabelService(service.LabelDeps{
		Store: s, Namespaces: namespaces, NamespaceMembers: nsMembers,
		Projects: labelProjectLookup{s}, ProjectMembers: projMembers,
		Repos: labelRepoLookup{s}, Items: items, RepoLinks: e.linkedRepos,
	})
	svc.SetPublisher(e.pub)
	svc.SetEmbedCache(service.NewFeatureFlagCache("semantic_search", time.Minute, labelFlagOn{}))
	h := NewLabelHandler(svc)

	r := chi.NewRouter()
	r.Route("/api/v1", func(r chi.Router) {
		r.Route("/admin", func(r chi.Router) {
			r.Use(middleware.RequireAdmin)
			r.Route("/"+PathLabels, h.ScopeRoutes(model.LabelScopeGlobal))
		})
		r.Route("/namespaces/{slug}", func(r chi.Router) {
			r.Route("/"+PathLabels, h.ScopeRoutes(model.LabelScopeNamespace))
			r.Route("/"+PathRepositories+"/{repoId}/"+PathLabels, h.ScopeRoutes(model.LabelScopeRepository))
		})
		r.Route("/"+PathLabels, h.Routes)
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
			r.Route("/{projectKey}", func(r chi.Router) {
				r.Route("/"+PathLabels, h.ScopeRoutes(model.LabelScopeProject))
				r.Get("/"+PathItems+"/{itemNumber}/"+PathLabels, h.ListForItem)
			})
		})
	})
	e.router = r
	return e
}

func (e *labelEnv) do(info *model.AuthInfo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewBufferString(body))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

// seed stores a label directly, past the rules, and returns its id.
func (e *labelEnv) seedGlobal(name string) uuid.UUID {
	return e.store.put(model.Label{Scope: model.LabelScopeGlobal, Name: name, Color: "#64748b"})
}

func (e *labelEnv) seedNamespace(ns uuid.UUID, name string) uuid.UUID {
	return e.store.put(model.Label{Scope: model.LabelScopeNamespace, NamespaceID: &ns, Name: name, Color: "#64748b"})
}

func (e *labelEnv) seedProject(p uuid.UUID, name string) uuid.UUID {
	return e.store.put(model.Label{Scope: model.LabelScopeProject, ProjectID: &p, Name: name, Color: "#64748b"})
}

func (e *labelEnv) seedRepo(r uuid.UUID, name string) uuid.UUID {
	return e.store.put(model.Label{Scope: model.LabelScopeRepository, RepositoryID: &r, Name: name, Color: "#64748b"})
}

func (e *labelEnv) repoPath(ns string, repo uuid.UUID) string {
	return "/namespaces/" + ns + "/" + PathRepositories + "/" + repo.String() + "/" + PathLabels
}

const (
	labelGlobalPath    = "/admin/" + PathLabels
	labelN1Path        = "/namespaces/one/" + PathLabels
	labelProjectP1Path = "/one/projects/P1/" + PathLabels
)

// labelBody is a create request with the colour a create requires.
func labelBody(name string) string {
	b, _ := json.Marshal(map[string]string{"name": name, "color": "#2563eb"})
	return string(b)
}

func labelData(t *testing.T, w *httptest.ResponseRecorder, want int) map[string]any {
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

func labelList(t *testing.T, w *httptest.ResponseRecorder) []map[string]any {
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

// labelError returns the error_key and params of an error response of status want.
func labelError(t *testing.T, w *httptest.ResponseRecorder, want int) (string, map[string]any) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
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
	return resp.Error.Key, resp.Error.Params
}

func labelNames(list []map[string]any) string {
	var names []string
	for _, l := range list {
		names = append(names, l["name"].(string))
	}
	return strings.Join(names, ",")
}

// --- tests ---

func TestLabels_Create_PerScope(t *testing.T) {
	e := newLabelEnv(t)
	cases := []struct {
		name    string
		who     *model.AuthInfo
		path    string
		scope   string
		ownerKV [2]string // response field, value
	}{
		{"global", e.instAdmin, labelGlobalPath, "global", [2]string{}},
		{"namespace", e.nsAdmin, labelN1Path, "namespace", [2]string{"namespace", "one"}},
		{"project", e.projAdmin, labelProjectP1Path, "project", [2]string{"project_key", "P1"}},
		{"repository", e.nsAdmin, e.repoPath("one", e.r1), "repository", [2]string{"repository_name", "R1"}},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := fmt.Sprintf(`{"name":"  label%d ","color":"#DC2626","description":" why "}`, i)
			d := labelData(t, e.do(tc.who, "POST", tc.path, body), http.StatusCreated)
			if d["scope"] != tc.scope {
				t.Errorf("scope = %v, want %s", d["scope"], tc.scope)
			}
			if tc.ownerKV[0] != "" && d[tc.ownerKV[0]] != tc.ownerKV[1] {
				t.Errorf("%s = %v, want %s", tc.ownerKV[0], d[tc.ownerKV[0]], tc.ownerKV[1])
			}
			if tc.scope == "repository" && d["repository_id"] != e.r1.String() {
				t.Errorf("repository_id = %v, want %s", d["repository_id"], e.r1)
			}
			if d["name"] != fmt.Sprintf("label%d", i) || d["description"] != "why" {
				t.Errorf("name/description not trimmed: %v / %v", d["name"], d["description"])
			}
			if d["color"] != "#dc2626" {
				t.Errorf("color = %v, want #dc2626", d["color"])
			}
			if d["can_manage"] != true {
				t.Errorf("can_manage = %v, want true", d["can_manage"])
			}
			if d["item_count"] != float64(0) {
				t.Errorf("item_count = %v, want 0", d["item_count"])
			}
			if d["id"] == "" || d["created_at"] == "" || d["updated_at"] == "" {
				t.Errorf("missing id or timestamps: %v", d)
			}
		})
	}
}

func TestLabels_Create_Validation(t *testing.T) {
	e := newLabelEnv(t)
	cases := []struct{ name, body, key string }{
		{"empty name", `{"name":"  ","color":"#2563eb"}`, "label_name_required"},
		{"missing name", `{}`, "label_name_required"},
		{"missing colour", `{"name":"ok"}`, "label_color_invalid"},
		{"101 characters", labelBody(strings.Repeat("x", 101)), "label_name_too_long"},
		{"comma", labelBody("a,b"), "label_name_has_comma"},
		{"bad colour", `{"name":"ok","color":"red"}`, "label_color_invalid"},
		{"long description", `{"name":"ok","color":"#2563eb","description":"` + strings.Repeat("d", 501) + `"}`, "label_description_too_long"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key, _ := labelError(t, e.do(e.instAdmin, "POST", labelGlobalPath, tc.body), http.StatusBadRequest)
			if key != tc.key {
				t.Errorf("error_key = %q, want %q", key, tc.key)
			}
		})
	}
	t.Run("malformed body", func(t *testing.T) {
		if w := e.do(e.instAdmin, "POST", labelGlobalPath, `{`); w.Code != http.StatusBadRequest {
			t.Errorf("status %d, want 400", w.Code)
		}
	})
}

func TestLabels_Create_Params(t *testing.T) {
	e := newLabelEnv(t)
	_, params := labelError(t, e.do(e.instAdmin, "POST", labelGlobalPath, labelBody(strings.Repeat("x", 101))), http.StatusBadRequest)
	if params["max"] != "100" {
		t.Errorf("params = %v, want max 100", params)
	}
}

func TestLabels_DuplicateTable(t *testing.T) {
	type peer struct {
		desc  string
		seed  func(e *labelEnv, name string)
		key   string // want 409 with this key; empty when the create must succeed
		owner string // the owner param of the 409
	}
	const (
		allow  = ""
		nsKey  = "label_name_taken_namespace"
		prKey  = "label_name_taken_project"
		repKey = "label_name_taken_repository"
	)
	global := peer{"global", func(e *labelEnv, n string) { e.seedGlobal(n) }, "label_name_taken_global", ""}
	ns := func(owner string, id func(e *labelEnv) uuid.UUID, wantKey string) peer {
		return peer{"namespace " + owner, func(e *labelEnv, n string) { e.seedNamespace(id(e), n) }, wantKey, owner}
	}
	proj := func(key string, id func(e *labelEnv) uuid.UUID, wantKey string) peer {
		return peer{"project " + key, func(e *labelEnv, n string) { e.seedProject(id(e), n) }, wantKey, key}
	}
	repo := func(name string, id func(e *labelEnv) uuid.UUID, wantKey string) peer {
		return peer{"repository " + name, func(e *labelEnv, n string) { e.seedRepo(id(e), n) }, wantKey, name}
	}
	n1 := func(e *labelEnv) uuid.UUID { return e.n1 }
	n2 := func(e *labelEnv) uuid.UUID { return e.n2 }
	p1 := func(e *labelEnv) uuid.UUID { return e.p1 }
	p2 := func(e *labelEnv) uuid.UUID { return e.p2 }
	p3 := func(e *labelEnv) uuid.UUID { return e.p3 }
	r1 := func(e *labelEnv) uuid.UUID { return e.r1 }
	r2 := func(e *labelEnv) uuid.UUID { return e.r2 }

	targets := []struct {
		name  string
		who   func(e *labelEnv) *model.AuthInfo
		path  func(e *labelEnv) string
		peers []peer
	}{
		{"global", func(e *labelEnv) *model.AuthInfo { return e.instAdmin }, func(*labelEnv) string { return labelGlobalPath }, []peer{
			global, ns("one", n1, nsKey), ns("two", n2, nsKey), proj("P1", p1, prKey), proj("P3", p3, prKey),
			repo("R1", r1, repKey), repo("R2", r2, repKey),
		}},
		{"namespace N1", func(e *labelEnv) *model.AuthInfo { return e.nsAdmin }, func(*labelEnv) string { return labelN1Path }, []peer{
			global, ns("one", n1, nsKey), proj("P1", p1, prKey), proj("P2", p2, prKey), repo("R1", r1, repKey), repo("R2", r2, repKey),
			ns("two", n2, allow), proj("P3", p3, allow),
		}},
		{"project P1", func(e *labelEnv) *model.AuthInfo { return e.projAdmin }, func(*labelEnv) string { return labelProjectP1Path }, []peer{
			global, ns("one", n1, nsKey), proj("P1", p1, prKey), repo("R1", r1, repKey),
			ns("two", n2, allow), proj("P2", p2, allow), proj("P3", p3, allow), repo("R2", r2, allow),
		}},
		{"repository R1", func(e *labelEnv) *model.AuthInfo { return e.nsAdmin }, func(e *labelEnv) string { return e.repoPath("one", e.r1) }, []peer{
			global, ns("one", n1, nsKey), repo("R1", r1, repKey), proj("P1", p1, prKey),
			ns("two", n2, allow), proj("P2", p2, allow), proj("P3", p3, allow), repo("R2", r2, allow),
		}},
	}
	for _, target := range targets {
		for _, p := range target.peers {
			t.Run(target.name+" vs "+p.desc, func(t *testing.T) {
				e := newLabelEnv(t)
				p.seed(e, "Blocked")
				w := e.do(target.who(e), "POST", target.path(e), labelBody("blocked"))
				if p.key == "" {
					labelData(t, w, http.StatusCreated)
					return
				}
				key, params := labelError(t, w, http.StatusConflict)
				if key != p.key {
					t.Errorf("error_key = %q, want %q", key, p.key)
				}
				if params["name"] != "blocked" {
					t.Errorf("name param = %v, want blocked", params["name"])
				}
				owner, has := params["owner"]
				if p.owner == "" && has || p.owner != "" && owner != p.owner {
					t.Errorf("owner param = %v (present %v), want %q", owner, has, p.owner)
				}
			})
		}
	}

	t.Run("two repositories may share a name", func(t *testing.T) {
		e := newLabelEnv(t)
		e.seedRepo(e.r2, "tests")
		labelData(t, e.do(e.nsAdmin, "POST", e.repoPath("one", e.r1), labelBody("Tests")), http.StatusCreated)
	})
	t.Run("a project in N2 may reuse a name of an N1 label", func(t *testing.T) {
		e := newLabelEnv(t)
		e.seedNamespace(e.n1, "shared")
		labelData(t, e.do(e.instAdmin, "POST", "/two/projects/P3/"+PathLabels, labelBody("shared")), http.StatusCreated)
	})
	t.Run("a project label may match a repository it is not assigned", func(t *testing.T) {
		e := newLabelEnv(t)
		e.seedRepo(e.r2, "shared")
		labelData(t, e.do(e.projAdmin, "POST", labelProjectP1Path, labelBody("shared")), http.StatusCreated)
	})
}

func TestLabels_Create_ManyClashes(t *testing.T) {
	e := newLabelEnv(t)
	e.seedNamespace(e.n1, "dup")
	e.seedProject(e.p1, "DUP")
	e.seedProject(e.p3, "Dup")
	e.seedRepo(e.r1, "dUp")
	key, params := labelError(t, e.do(e.instAdmin, "POST", labelGlobalPath, labelBody("dup")), http.StatusConflict)
	if key != "label_name_taken_many" {
		t.Fatalf("error_key = %q, want label_name_taken_many", key)
	}
	if params["count"] != "4" || params["name"] != "dup" {
		t.Errorf("params = %v", params)
	}
	if params["places"] != "one, P1, P3" {
		t.Errorf("places = %v, want the first three owners, one, P1, P3", params["places"])
	}
}

func TestLabels_Create_ProjectWithoutNamespace(t *testing.T) {
	e := newLabelEnv(t)
	path := "/one/projects/P0/" + PathLabels
	e.seedGlobal("g")
	e.seedNamespace(e.n1, "n")
	e.seedRepo(e.r2, "r")
	e.store.assigned[[2]uuid.UUID{e.p0, e.r2}] = true

	if key, _ := labelError(t, e.do(e.instAdmin, "POST", path, labelBody("G")), http.StatusConflict); key != "label_name_taken_global" {
		t.Errorf("against a global label: key = %q", key)
	}
	if key, _ := labelError(t, e.do(e.instAdmin, "POST", path, labelBody("R")), http.StatusConflict); key != "label_name_taken_repository" {
		t.Errorf("against an assigned repository's label: key = %q", key)
	}
	labelData(t, e.do(e.instAdmin, "POST", path, labelBody("N")), http.StatusCreated)
	if got := labelNames(labelList(t, e.do(e.instAdmin, "GET", path, ""))); got != "N,g,r" {
		t.Errorf("project without a namespace reaches %q, want its own, then global, then the assigned repository's: N,g,r", got)
	}
}

func TestLabels_Create_UniqueIndexBackstop(t *testing.T) {
	// A write the peer check missed (a race the lock cannot see, as with the
	// database) is stopped by the per-owner unique name and reads as a clash.
	e := newLabelEnv(t)
	e.seedProject(e.p1, "once")
	e.store.blindPeers = true
	key, params := labelError(t, e.do(e.projAdmin, "POST", labelProjectP1Path, labelBody("ONCE")), http.StatusConflict)
	if key != "label_name_taken_project" || params["name"] != "ONCE" {
		t.Errorf("error_key %q params %v", key, params)
	}
}

func TestLabels_Rename_Clash(t *testing.T) {
	e := newLabelEnv(t)
	e.seedNamespace(e.n1, "Taken")
	id := e.seedProject(e.p1, "bug")
	key, params := labelError(t, e.do(e.projAdmin, "PATCH", "/labels/"+id.String(), labelBody("taken")), http.StatusConflict)
	if key != "label_name_taken_namespace" || params["owner"] != "one" {
		t.Errorf("error_key %q params %v", key, params)
	}
	if got := labelNames(labelList(t, e.do(e.projAdmin, "GET", labelProjectP1Path, ""))); got != "bug,Taken" {
		t.Errorf("a refused rename changed the labels: %s", got)
	}
	if len(e.pub.msgs) != 0 {
		t.Errorf("a refused rename published %v", e.pub.msgs)
	}
}

func TestLabels_Rename_SameNameDifferentCase(t *testing.T) {
	e := newLabelEnv(t)
	id := e.seedProject(e.p1, "bug")
	item := uuid.New()
	e.store.attach(item, e.p1, id)
	d := labelData(t, e.do(e.projAdmin, "PATCH", "/labels/"+id.String(), labelBody("Bug")), http.StatusOK)
	if d["name"] != "Bug" {
		t.Errorf("name = %v, want Bug", d["name"])
	}
	if got := e.pub.reindexed(t); len(got) != 1 || got[0] != item {
		t.Errorf("re-indexed %v, want the item that carries the label (%s)", got, item)
	}
}

// A request that loaded a label, then waited for the rule lock, must apply its
// patch to the label as the lock finds it: a colour edit may not write back the
// name it loaded, and a rename is checked against what the name is by then.
func TestLabels_Update_StaleLoad(t *testing.T) {
	t.Run("colour edit keeps a name changed meanwhile", func(t *testing.T) {
		e := newLabelEnv(t)
		id := e.seedProject(e.p1, "bug")
		e.store.beforeLock = func() {
			e.store.rename(id, "feature")
			e.seedNamespace(e.n1, "bug") // free now, and overlaps the project's scope
		}
		d := labelData(t, e.do(e.projAdmin, "PATCH", "/labels/"+id.String(), `{"color":"#dc2626"}`), http.StatusOK)
		if d["name"] != "feature" || d["color"] != "#dc2626" {
			t.Errorf("patch result name %v colour %v, want feature and #dc2626", d["name"], d["color"])
		}
		if got := labelNames(labelList(t, e.do(e.projAdmin, "GET", labelProjectP1Path, ""))); got != "feature,bug" {
			t.Errorf("labels after = %q, want feature,bug (one bug, in the namespace)", got)
		}
		if len(e.pub.msgs) != 0 {
			t.Errorf("a colour edit published %v", e.pub.msgs)
		}
	})
	t.Run("rename back is checked against the label as it is now", func(t *testing.T) {
		e := newLabelEnv(t)
		id := e.seedProject(e.p1, "bug")
		e.store.beforeLock = func() {
			e.store.rename(id, "feature")
			e.seedNamespace(e.n1, "bug")
		}
		// The loaded label is named "bug", so a stale check would see no change.
		key, _ := labelError(t, e.do(e.projAdmin, "PATCH", "/labels/"+id.String(), labelBody("bug")), http.StatusConflict)
		if key != "label_name_taken_namespace" {
			t.Errorf("error_key = %q, want label_name_taken_namespace", key)
		}
	})
	t.Run("label deleted meanwhile", func(t *testing.T) {
		e := newLabelEnv(t)
		id := e.seedProject(e.p1, "bug")
		e.store.beforeLock = func() { e.store.remove(id) }
		if w := e.do(e.projAdmin, "PATCH", "/labels/"+id.String(), `{"color":"#dc2626"}`); w.Code != http.StatusNotFound {
			t.Errorf("status %d, want 404: %s", w.Code, w.Body)
		}
	})
	t.Run("read failure inside the lock", func(t *testing.T) {
		e := newLabelEnv(t)
		id := e.seedProject(e.p1, "bug")
		e.store.fail = map[string]error{"TxGet": errors.New("connection reset")}
		if w := e.do(e.projAdmin, "PATCH", "/labels/"+id.String(), `{"color":"#dc2626"}`); w.Code != http.StatusInternalServerError {
			t.Errorf("status %d, want 500: %s", w.Code, w.Body)
		}
	})
}

// A project label create reads its project before it waits for the rule lock;
// the clash check must use the namespace the project is in once the lock is
// held, not the one it was in when the request started.
func TestLabels_Create_ProjectMovedBeforeLock(t *testing.T) {
	t.Run("moved into a namespace holding the name", func(t *testing.T) {
		e := newLabelEnv(t)
		e.store.beforeLock = func() {
			e.seedNamespace(e.n2, "bug")
			if clash, _, err := e.store.MoveProject(context.Background(), e.p1, e.n2); err != nil || len(clash) > 0 {
				t.Fatalf("moving P1: clash %v, err %v", clash, err)
			}
		}
		key, params := labelError(t, e.do(e.projAdmin, "POST", labelProjectP1Path, labelBody("Bug")), http.StatusConflict)
		if key != "label_name_taken_namespace" || params["owner"] != "two" {
			t.Errorf("error_key %q params %v, want label_name_taken_namespace in two", key, params)
		}
		for _, l := range e.store.labels {
			if l.Scope == model.LabelScopeProject {
				t.Errorf("a project label was created: %+v", l)
			}
		}
	})
	t.Run("moved out of a namespace holding the name", func(t *testing.T) {
		e := newLabelEnv(t)
		e.seedNamespace(e.n1, "bug")
		e.store.beforeLock = func() {
			if _, _, err := e.store.MoveProject(context.Background(), e.p1, e.n2); err != nil {
				t.Fatalf("moving P1: %v", err)
			}
		}
		d := labelData(t, e.do(e.projAdmin, "POST", labelProjectP1Path, labelBody("bug")), http.StatusCreated)
		if d["name"] != "bug" {
			t.Errorf("created %v, want bug", d)
		}
	})
	t.Run("project deleted meanwhile", func(t *testing.T) {
		e := newLabelEnv(t)
		e.store.beforeLock = func() {
			e.store.mu.Lock()
			p := e.store.projects[e.p1]
			p.Deleted = true
			e.store.projects[e.p1] = p
			e.store.mu.Unlock()
		}
		if w := e.do(e.projAdmin, "POST", labelProjectP1Path, labelBody("bug")); w.Code != http.StatusNotFound {
			t.Errorf("status %d, want 404: %s", w.Code, w.Body)
		}
	})
	t.Run("read failure inside the lock", func(t *testing.T) {
		e := newLabelEnv(t)
		e.store.fail = map[string]error{"TxProjectNamespace": errors.New("connection reset")}
		if w := e.do(e.projAdmin, "POST", labelProjectP1Path, labelBody("bug")); w.Code != http.StatusInternalServerError {
			t.Errorf("status %d, want 500: %s", w.Code, w.Body)
		}
	})
}

func TestLabels_Update_Fields(t *testing.T) {
	e := newLabelEnv(t)
	id := e.seedProject(e.p1, "bug")
	item := uuid.New()
	e.store.attach(item, e.p1, id)
	path := "/labels/" + id.String()

	d := labelData(t, e.do(e.projAdmin, "PATCH", path, `{"color":"#2563EB","description":"  broken  "}`), http.StatusOK)
	if d["color"] != "#2563eb" || d["description"] != "broken" || d["name"] != "bug" {
		t.Errorf("patch result %v", d)
	}
	if d["item_count"] != float64(1) || d["can_manage"] != true || d["project_key"] != "P1" {
		t.Errorf("patch result %v", d)
	}
	if len(e.pub.msgs) != 0 {
		t.Errorf("a colour edit re-indexed items: %v", e.pub.msgs)
	}
	d = labelData(t, e.do(e.projAdmin, "PATCH", path, `{}`), http.StatusOK)
	if d["color"] != "#2563eb" {
		t.Errorf("an empty patch changed the colour: %v", d["color"])
	}

	cases := []struct{ body, key string }{
		{`{"name":""}`, "label_name_required"},
		{`{"name":"a,b"}`, "label_name_has_comma"},
		{`{"color":"nope"}`, "label_color_invalid"},
		{`{"description":"` + strings.Repeat("d", 501) + `"}`, "label_description_too_long"},
	}
	for _, tc := range cases {
		if key, _ := labelError(t, e.do(e.projAdmin, "PATCH", path, tc.body), http.StatusBadRequest); key != tc.key {
			t.Errorf("%s: error_key %q, want %q", tc.body, key, tc.key)
		}
	}
	if w := e.do(e.projAdmin, "PATCH", path, `{`); w.Code != http.StatusBadRequest {
		t.Errorf("malformed body: status %d, want 400", w.Code)
	}
	if w := e.do(e.projAdmin, "PATCH", "/labels/not-a-uuid", `{}`); w.Code != http.StatusBadRequest {
		t.Errorf("bad id: status %d, want 400", w.Code)
	}
	if w := e.do(e.projAdmin, "PATCH", "/labels/"+uuid.NewString(), `{}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown id: status %d, want 404", w.Code)
	}
}

func TestLabels_Permissions(t *testing.T) {
	e := newLabelEnv(t)
	gID := e.seedGlobal("g")
	nID := e.seedNamespace(e.n1, "n")
	pID := e.seedProject(e.p1, "p")
	rID := e.seedRepo(e.r1, "r")
	byID := func(id uuid.UUID) string { return "/labels/" + id.String() }
	// A system API key, created by a user in no project: it may change an
	// item's labels, so it may list what reaches the project and the item, but
	// it manages nothing.
	systemKey := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, KeyType: model.KeyTypeSystem}
	itemLabelsPath := "/one/projects/P1/" + PathItems + "/1/" + PathLabels

	cases := []struct {
		name   string
		who    *model.AuthInfo
		method string
		path   string
		body   string
		want   int
	}{
		{"member creating a project label", e.projMember, "POST", labelProjectP1Path, labelBody("a"), 403},
		{"outsider creating a project label", e.outsider, "POST", labelProjectP1Path, labelBody("a"), 404},
		{"namespace admin creating a global label", e.nsAdmin, "POST", labelGlobalPath, labelBody("a"), 403},
		{"project admin creating a project label", e.projAdmin, "POST", labelProjectP1Path, labelBody("a"), 201},
		{"namespace admin creating a namespace label", e.nsAdmin, "POST", labelN1Path, labelBody("b"), 201},
		{"namespace member creating a namespace label", e.projMember, "POST", labelN1Path, labelBody("b"), 403},
		{"outsider creating a namespace label", e.outsider, "POST", labelN1Path, labelBody("b"), 404},
		{"namespace admin managing R1's labels", e.nsAdmin, "POST", e.repoPath("one", e.r1), labelBody("c"), 201},
		{"project admin managing R1's labels", e.projAdmin, "POST", e.repoPath("one", e.r1), labelBody("c"), 403},
		{"outsider managing R1's labels", e.outsider, "POST", e.repoPath("one", e.r1), labelBody("c"), 404},
		{"instance admin creating a global label", e.instAdmin, "POST", labelGlobalPath, labelBody("d"), 201},
		{"instance admin creating a project label", e.instAdmin, "POST", labelProjectP1Path, labelBody("e"), 201},
		{"instance admin creating a namespace label", e.instAdmin, "POST", labelN1Path, labelBody("f"), 201},
		{"instance admin creating a repository label", e.instAdmin, "POST", e.repoPath("one", e.r1), labelBody("g2"), 201},

		{"project admin editing a namespace label", e.projAdmin, "PATCH", byID(nID), labelBody("n2"), 403},
		{"project admin editing a repository label", e.projAdmin, "PATCH", byID(rID), labelBody("r2"), 403},
		{"project admin editing a global label", e.projAdmin, "PATCH", byID(gID), labelBody("g3"), 403},
		{"project admin editing a project label", e.projAdmin, "PATCH", byID(pID), labelBody("p2"), 200},
		{"member editing a project label", e.projMember, "PATCH", byID(pID), labelBody("p3"), 403},
		{"outsider editing a project label", e.outsider, "PATCH", byID(pID), labelBody("p4"), 404},
		{"namespace admin editing a namespace label", e.nsAdmin, "PATCH", byID(nID), labelBody("n3"), 200},
		{"namespace admin editing a repository label", e.nsAdmin, "PATCH", byID(rID), labelBody("r3"), 200},
		{"namespace admin editing a global label", e.nsAdmin, "PATCH", byID(gID), labelBody("g4"), 403},
		{"instance admin editing a global label", e.instAdmin, "PATCH", byID(gID), labelBody("g5"), 200},

		{"member deleting a project label", e.projMember, "DELETE", byID(pID), "", 403},
		{"outsider deleting a global label", e.outsider, "DELETE", byID(gID), "", 403},
		{"namespace admin deleting a project label", e.nsAdmin, "DELETE", byID(pID), "", 404},

		{"outsider listing a project's labels", e.outsider, "GET", labelProjectP1Path, "", 404},
		{"outsider listing a namespace's labels", e.outsider, "GET", labelN1Path, "", 404},
		{"member listing a namespace's labels", e.projMember, "GET", labelN1Path, "", 200},
		{"member listing a project's labels", e.projMember, "GET", labelProjectP1Path, "", 200},
		{"member listing R1's labels", e.projMember, "GET", e.repoPath("one", e.r1), "", 200},
		{"outsider listing R1's labels", e.outsider, "GET", e.repoPath("one", e.r1), "", 404},
		{"member listing the global labels", e.projMember, "GET", labelGlobalPath, "", 403},
		{"instance admin listing the global labels", e.instAdmin, "GET", labelGlobalPath, "", 200},
		{"system key listing a project's labels", systemKey, "GET", labelProjectP1Path, "", 200},
		{"system key listing an item's labels", systemKey, "GET", itemLabelsPath, "", 200},
		{"system key creating a project label", systemKey, "POST", labelProjectP1Path, labelBody("s"), 404},
		{"system key editing a project label", systemKey, "PATCH", byID(pID), labelBody("s2"), 404},
		{"system key listing a namespace's labels", systemKey, "GET", labelN1Path, "", 404},
		{"no caller", nil, "GET", labelN1Path, "", 401},
		{"no caller on a by-id route", nil, "PATCH", byID(pID), `{}`, 401},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if w := e.do(tc.who, tc.method, tc.path, tc.body); w.Code != tc.want {
				t.Errorf("%s %s: status %d, want %d: %s", tc.method, tc.path, w.Code, tc.want, w.Body)
			}
		})
	}
}

func TestLabels_Permissions_RepositoryOfAnotherNamespace(t *testing.T) {
	e := newLabelEnv(t)
	// R3 lives in the default namespace; asking for it under N1 reveals nothing.
	for _, method := range []string{"GET", "POST"} {
		if w := e.do(e.nsAdmin, method, e.repoPath("one", e.r3), labelBody("x")); w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", method, w.Code)
		}
	}
	if w := e.do(e.nsAdmin, "GET", e.repoPath("one", uuid.New()), ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown repository: status %d, want 404", w.Code)
	}
	if w := e.do(e.nsAdmin, "GET", "/namespaces/one/"+PathRepositories+"/nope/"+PathLabels, ""); w.Code != http.StatusBadRequest {
		t.Errorf("bad repository id: status %d, want 400", w.Code)
	}
	if w := e.do(e.instAdmin, "GET", "/namespaces/nowhere/"+PathLabels, ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown namespace: status %d, want 404", w.Code)
	}
	if w := e.do(e.instAdmin, "GET", "/one/projects/P9/"+PathLabels, ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown project: status %d, want 404", w.Code)
	}
}

func TestLabels_DefaultNamespace(t *testing.T) {
	e := newLabelEnv(t)
	defNs := "/namespaces/" + model.DefaultNamespaceSlug + "/" + PathLabels

	d := labelData(t, e.do(e.instAdmin, "POST", defNs, labelBody("platform")), http.StatusCreated)
	if d["scope"] != "namespace" || d["namespace"] != model.DefaultNamespaceSlug || d["can_manage"] != true {
		t.Errorf("default namespace label: %v", d)
	}
	rd := labelData(t, e.do(e.instAdmin, "POST", e.repoPath(model.DefaultNamespaceSlug, e.r3), labelBody("tests")), http.StatusCreated)
	if rd["scope"] != "repository" || rd["repository_name"] != "R3" {
		t.Errorf("default namespace repository label: %v", rd)
	}
	pd := labelData(t, e.do(e.instAdmin, "POST", "/"+model.DefaultNamespaceSlug+"/projects/P4/"+PathLabels, labelBody("sprint")), http.StatusCreated)
	if pd["scope"] != "project" || pd["project_key"] != "P4" {
		t.Errorf("project in the default namespace: %v", pd)
	}

	if got := labelNames(labelList(t, e.do(e.instAdmin, "GET", defNs, ""))); got != "platform" {
		t.Errorf("default namespace labels = %q, want platform", got)
	}
	if got := labelNames(labelList(t, e.do(e.instAdmin, "GET", e.repoPath(model.DefaultNamespaceSlug, e.r3), ""))); got != "tests,platform" {
		t.Errorf("default namespace repository list = %q, want tests,platform", got)
	}
	if key, _ := labelError(t, e.do(e.instAdmin, "POST", defNs, labelBody("TESTS")), http.StatusConflict); key != "label_name_taken_repository" {
		t.Errorf("a namespace label over a repository label of the default namespace: key %q", key)
	}
	// A member of no namespace, not even an instance admin's peer, is a stranger.
	if w := e.do(e.outsider, "GET", defNs, ""); w.Code != http.StatusNotFound {
		t.Errorf("outsider on the default namespace: status %d, want 404", w.Code)
	}
}

func TestLabels_List_Project(t *testing.T) {
	e := newLabelEnv(t)
	e.seedGlobal("g")
	e.seedNamespace(e.n1, "n")
	e.seedNamespace(e.n2, "other-namespace")
	e.seedProject(e.p1, "p")
	e.seedProject(e.p2, "other-project")
	e.seedRepo(e.r1, "r")
	e.seedRepo(e.r2, "unassigned")

	admin := labelList(t, e.do(e.projAdmin, "GET", labelProjectP1Path, ""))
	if got := labelNames(admin); got != "p,n,g,r" {
		t.Fatalf("labels reaching P1 = %q, want p,n,g,r (project, namespace, global, repository)", got)
	}
	for _, l := range admin {
		want := l["scope"] == "project"
		if l["can_manage"] != want {
			t.Errorf("%v: can_manage = %v for the project admin, want %v", l["name"], l["can_manage"], want)
		}
	}
	for _, l := range labelList(t, e.do(e.projMember, "GET", labelProjectP1Path, "")) {
		if l["can_manage"] != false {
			t.Errorf("%v: can_manage = %v for a member, want false", l["name"], l["can_manage"])
		}
	}
	// The instance admin manages everything; the namespace admin is no member
	// of the project, so cannot read it.
	for _, l := range labelList(t, e.do(e.instAdmin, "GET", labelProjectP1Path, "")) {
		if l["can_manage"] != true {
			t.Errorf("%v: can_manage = %v for an instance admin, want true", l["name"], l["can_manage"])
		}
	}
	if w := e.do(e.nsAdmin, "GET", labelProjectP1Path, ""); w.Code != http.StatusNotFound {
		t.Errorf("namespace admin outside the project: status %d, want 404", w.Code)
	}
}

func TestLabels_List_NamespaceAndRepository(t *testing.T) {
	e := newLabelEnv(t)
	e.seedGlobal("g")
	e.seedNamespace(e.n1, "n")
	e.seedProject(e.p1, "p")
	e.seedRepo(e.r1, "r")

	if got := labelNames(labelList(t, e.do(e.nsAdmin, "GET", labelN1Path, ""))); got != "n,g" {
		t.Errorf("namespace list = %q, want its own, then global: n,g", got)
	}
	repoList := labelList(t, e.do(e.nsAdmin, "GET", e.repoPath("one", e.r1), ""))
	if got := labelNames(repoList); got != "r,n,g" {
		t.Errorf("repository list = %q, want its own, its namespace's, then global: r,n,g", got)
	}
	if repoList[0]["repository_id"] != e.r1.String() {
		t.Errorf("repository_id = %v", repoList[0]["repository_id"])
	}
	flags := map[string]any{}
	for _, l := range repoList {
		flags[l["name"].(string)] = l["can_manage"]
	}
	if flags["r"] != true || flags["n"] != true || flags["g"] != false {
		t.Errorf("can_manage for the namespace admin = %v, want r and n only", flags)
	}
	if got := labelNames(labelList(t, e.do(e.instAdmin, "GET", labelGlobalPath, ""))); got != "g" {
		t.Errorf("global list = %q, want g", got)
	}
}

func TestLabels_List_CaseInsensitiveOrderAndCounts(t *testing.T) {
	e := newLabelEnv(t)
	e.seedNamespace(e.n1, "beta")
	a := e.seedNamespace(e.n1, "Alpha")
	e.store.attach(uuid.New(), e.p1, a)
	e.store.attach(uuid.New(), e.p1, a)
	list := labelList(t, e.do(e.nsAdmin, "GET", labelN1Path, ""))
	if labelNames(list) != "Alpha,beta" {
		t.Errorf("order = %q, want Alpha,beta", labelNames(list))
	}
	if list[0]["item_count"] != float64(2) || list[1]["item_count"] != float64(0) {
		t.Errorf("item counts = %v, %v", list[0]["item_count"], list[1]["item_count"])
	}
}

func TestLabels_ListForItem(t *testing.T) {
	e := newLabelEnv(t)
	e.seedGlobal("g")
	e.seedProject(e.p1, "p")
	e.seedRepo(e.r1, "r")

	one := labelNames(labelList(t, e.do(e.projMember, "GET", "/one/projects/P1/items/1/"+PathLabels, "")))
	if one != "p,g,r" {
		t.Errorf("item 1 labels = %q, want p,g,r", one)
	}
	two := labelNames(labelList(t, e.do(e.projMember, "GET", "/one/projects/P1/items/2/"+PathLabels, "")))
	if two != "p,g" {
		t.Errorf("item 2 labels = %q, want p,g (R1 is not linked to it)", two)
	}
	if w := e.do(e.projMember, "GET", "/one/projects/P1/items/9/"+PathLabels, ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown item: status %d, want 404", w.Code)
	}
	if w := e.do(e.projMember, "GET", "/one/projects/P1/items/x/"+PathLabels, ""); w.Code != http.StatusBadRequest {
		t.Errorf("bad item number: status %d, want 400", w.Code)
	}
	if w := e.do(e.outsider, "GET", "/one/projects/P1/items/1/"+PathLabels, ""); w.Code != http.StatusNotFound {
		t.Errorf("outsider: status %d, want 404", w.Code)
	}
}

func TestLabels_Delete(t *testing.T) {
	e := newLabelEnv(t)
	id := e.seedProject(e.p1, "bug")
	keep := e.seedProject(e.p1, "keep")
	a, b := uuid.New(), uuid.New()
	e.store.attach(a, e.p1, id)
	e.store.attach(b, e.p1, id)
	e.store.attach(b, e.p1, keep)

	if w := e.do(e.projAdmin, "DELETE", "/labels/"+id.String(), ""); w.Code != http.StatusNoContent {
		t.Fatalf("status %d, want 204: %s", w.Code, w.Body)
	}
	if got := labelNames(labelList(t, e.do(e.projAdmin, "GET", labelProjectP1Path, ""))); got != "keep" {
		t.Errorf("labels after the delete = %q, want keep", got)
	}
	if got := e.store.carried(a); len(got) != 0 {
		t.Errorf("item a still carries %v", got)
	}
	if got := e.store.carried(b); len(got) != 1 || got[0] != keep {
		t.Errorf("item b carries %v, want only the label it kept", got)
	}
	// Items are re-indexed, and no per-item unlabeled event is written.
	got := e.pub.reindexed(t)
	if len(got) != 2 || !(got[0] == a && got[1] == b || got[0] == b && got[1] == a) {
		t.Errorf("re-indexed %v, want items %s and %s", got, a, b)
	}
	if w := e.do(e.projAdmin, "DELETE", "/labels/"+id.String(), ""); w.Code != http.StatusNotFound {
		t.Errorf("deleting twice: status %d, want 404", w.Code)
	}
	if w := e.do(e.instAdmin, "DELETE", "/labels/"+uuid.NewString(), ""); w.Code != http.StatusNotFound {
		t.Errorf("unknown id: status %d, want 404", w.Code)
	}
	if w := e.do(e.instAdmin, "DELETE", "/labels/nope", ""); w.Code != http.StatusBadRequest {
		t.Errorf("bad id: status %d, want 400", w.Code)
	}
}

func TestLabels_Delete_Global(t *testing.T) {
	e := newLabelEnv(t)
	id := e.seedGlobal("g")
	if w := e.do(e.instAdmin, "DELETE", "/labels/"+id.String(), ""); w.Code != http.StatusNoContent {
		t.Errorf("status %d, want 204", w.Code)
	}
}

func TestLabels_StoreFailures(t *testing.T) {
	// A store error is a 500 that carries no detail, and no write half done.
	boom := errors.New("connection reset")
	cases := []struct {
		method string // the store method that fails
		verb   string
		path   func(e *labelEnv, id uuid.UUID) string
		body   string
	}{
		{"GetByID", "PATCH", func(_ *labelEnv, id uuid.UUID) string { return "/labels/" + id.String() }, `{}`},
		{"GetByID", "DELETE", func(_ *labelEnv, id uuid.UUID) string { return "/labels/" + id.String() }, ``},
		{"ListByOwner", "GET", func(*labelEnv, uuid.UUID) string { return labelN1Path }, ``},
		{"ListReachingProject", "GET", func(*labelEnv, uuid.UUID) string { return labelProjectP1Path }, ``},
		{"ListReachingProject", "GET", func(*labelEnv, uuid.UUID) string { return "/one/projects/P1/items/1/" + PathLabels }, ``},
		{"WithRuleLock", "POST", func(*labelEnv, uuid.UUID) string { return labelProjectP1Path }, labelBody("x")},
		{"Peers", "POST", func(*labelEnv, uuid.UUID) string { return labelProjectP1Path }, labelBody("x")},
		{"Insert", "POST", func(*labelEnv, uuid.UUID) string { return labelProjectP1Path }, labelBody("x")},
		{"Update", "PATCH", func(_ *labelEnv, id uuid.UUID) string { return "/labels/" + id.String() }, labelBody("renamed")},
		{"Delete", "DELETE", func(_ *labelEnv, id uuid.UUID) string { return "/labels/" + id.String() }, ``},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.verb, func(t *testing.T) {
			e := newLabelEnv(t)
			id := e.seedProject(e.p1, "bug")
			e.store.fail = map[string]error{tc.method: boom}
			w := e.do(e.instAdmin, tc.verb, tc.path(e, id), tc.body)
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500: %s", w.Code, w.Body)
			}
			if strings.Contains(w.Body.String(), "connection reset") {
				t.Errorf("the response leaks the cause: %s", w.Body)
			}
		})
	}
}

// The rename has committed by the time the items to re-index are listed, so a
// failure there is logged and the renamed label returned: a 500 would have the
// client retry a change that already happened.
func TestLabels_Rename_ItemRefsFailureStillSucceeds(t *testing.T) {
	e := newLabelEnv(t)
	id := e.seedProject(e.p1, "bug")
	e.store.attach(uuid.New(), e.p1, id)
	e.store.fail = map[string]error{"ItemRefs": errors.New("connection reset")}
	d := labelData(t, e.do(e.projAdmin, "PATCH", "/labels/"+id.String(), labelBody("renamed")), http.StatusOK)
	if d["name"] != "renamed" {
		t.Errorf("name = %v, want renamed", d["name"])
	}
	if len(e.pub.msgs) != 0 {
		t.Errorf("published %v without the item list", e.pub.msgs)
	}
}

func TestLabels_NoPublisher(t *testing.T) {
	// A service without a publisher or embed cache still renames and deletes.
	e := newLabelEnv(t)
	svc := service.NewLabelService(service.LabelDeps{
		Store: e.store, Namespaces: labelNamespaceLookup{}, NamespaceMembers: labelNamespaceMembers{},
		Projects: labelProjectLookup{e.store}, ProjectMembers: labelProjectMembers{},
		Repos: labelRepoLookup{e.store}, Items: labelItemLookup{}, RepoLinks: labelRepoLinkLookup{},
	})
	id := e.seedGlobal("g")
	e.store.attach(uuid.New(), e.p1, id)
	info := e.instAdmin
	if _, err := svc.Update(context.Background(), info, id, service.LabelPatch{Name: strPtr("h")}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := svc.Delete(context.Background(), info, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
}

func strPtr(s string) *string { return &s }
