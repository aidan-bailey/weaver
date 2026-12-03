package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// --- fakes (the handler tests run the real service over these) ---

type ashSessions struct {
	rows     map[uuid.UUID]*model.LoomSession
	repoName *string
	needsYou []model.NeedsYouLoomSession
}

func (f *ashSessions) Create(_ context.Context, s *model.LoomSession) error {
	for _, r := range f.rows {
		if r.WorkItemID == s.WorkItemID && r.EndedAt == nil {
			return model.ErrConflict
		}
	}
	s.CreatedAt, s.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	cp := *s
	f.rows[s.ID] = &cp
	return nil
}
func (f *ashSessions) SetAPIKey(_ context.Context, id, k uuid.UUID) error {
	f.rows[id].APIKeyID = &k
	return nil
}
func (f *ashSessions) SetLoomSessionID(_ context.Context, id uuid.UUID, l int64) error {
	f.rows[id].LoomSessionID = &l
	return nil
}
func (f *ashSessions) UpdateState(_ context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	f.rows[id].Status, f.rows[id].SyncedAt = st.Status, &at
	return nil
}
func (f *ashSessions) SetSyncError(context.Context, uuid.UUID, string, time.Time) error { return nil }
func (f *ashSessions) End(_ context.Context, id uuid.UUID, at time.Time) error {
	f.rows[id].EndedAt = &at
	return nil
}
func (f *ashSessions) Delete(_ context.Context, id uuid.UUID) error { delete(f.rows, id); return nil }
func (f *ashSessions) LatestForItem(_ context.Context, itemID uuid.UUID) (*model.LoomSession, error) {
	for _, r := range f.rows {
		if r.WorkItemID == itemID {
			cp := *r
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}
func (f *ashSessions) NeedsYouForUser(context.Context, uuid.UUID) ([]model.NeedsYouLoomSession, error) {
	return f.needsYou, nil
}
func (f *ashSessions) ListActive(context.Context) ([]model.LoomSession, error) { return nil, nil }
func (f *ashSessions) ActiveForProject(context.Context, uuid.UUID) ([]model.ActiveLoomSession, error) {
	var out []model.ActiveLoomSession
	for _, r := range f.rows {
		if r.EndedAt == nil {
			out = append(out, model.ActiveLoomSession{LoomSession: *r, ItemNumber: 23, ItemTitle: "Fix login redirect", RepoName: f.repoName})
		}
	}
	return out, nil
}
func (f *ashSessions) LatestForProject(context.Context, uuid.UUID) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, r := range f.rows {
		out = append(out, *r)
	}
	return out, nil
}

func (f *ashSessions) RequestClose(context.Context, uuid.UUID, uuid.UUID, time.Time) error {
	return nil
}
func (f *ashSessions) SetCloseStep(context.Context, uuid.UUID, string, time.Time) error  { return nil }
func (f *ashSessions) SetCloseError(context.Context, uuid.UUID, string, time.Time) error { return nil }
func (f *ashSessions) SetCloseSkipJobs(context.Context, uuid.UUID, time.Time) error      { return nil }
func (f *ashSessions) FailClose(context.Context, uuid.UUID, string, time.Time) error     { return nil }
func (f *ashSessions) SetArchived(context.Context, uuid.UUID, *string, *int64, time.Time) error {
	return nil
}
func (f *ashSessions) EndClose(context.Context, uuid.UUID, string, *string, time.Time) error {
	return nil
}
func (f *ashSessions) GetForItem(context.Context, uuid.UUID, uuid.UUID) (*model.LoomSession, error) {
	return nil, model.ErrNotFound
}
func (f *ashSessions) ListArchivedForItem(context.Context, uuid.UUID) ([]model.LoomSession, error) {
	return nil, nil
}

type ashProjects struct{ p *model.Project }

func (f ashProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if key == f.p.Key {
		return f.p, nil
	}
	return nil, model.ErrNotFound
}

type ashMembers struct{ roles map[uuid.UUID]string }

func (f ashMembers) GetByProjectAndUser(_ context.Context, pid, uid uuid.UUID) (*model.ProjectMember, error) {
	if r, ok := f.roles[uid]; ok {
		return &model.ProjectMember{ProjectID: pid, UserID: uid, Role: r}, nil
	}
	return nil, model.ErrNotFound
}

type ashItems struct{ it *model.WorkItem }

func (f ashItems) GetByProjectAndNumber(_ context.Context, _ uuid.UUID, n int) (*model.WorkItem, error) {
	if n == f.it.ItemNumber {
		return f.it, nil
	}
	return nil, model.ErrNotFound
}

type ashLinks struct{ links []model.WorkItemSourceRepo }

func (f ashLinks) ListByWorkItem(context.Context, uuid.UUID, uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	return f.links, nil
}

type ashNS struct{}

func (ashNS) ResolveNamespacesByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error) {
	return map[uuid.UUID]model.ProjectNamespaceInfo{ids[0]: {NamespaceSlug: "acme"}}, nil
}

type ashNamespaces struct{ ns *model.Namespace }

func (f ashNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if slug == f.ns.Slug {
		return f.ns, nil
	}
	return nil, model.ErrNotFound
}

type ashNSMembers struct{ roles map[uuid.UUID]string }

func (f ashNSMembers) GetByNamespaceAndUser(_ context.Context, nsID, uid uuid.UUID) (*model.NamespaceMember, error) {
	if r, ok := f.roles[uid]; ok {
		return &model.NamespaceMember{NamespaceID: nsID, UserID: uid, Role: r}, nil
	}
	return nil, model.ErrNotFound
}

type ashUsers struct{ u *model.User }

func (f ashUsers) GetByEmail(_ context.Context, email string) (*model.User, error) {
	if email == f.u.Email {
		return f.u, nil
	}
	return nil, model.ErrNotFound
}

type ashKeys struct{}

func (ashKeys) CreateAPIKey(_ context.Context, uid uuid.UUID, name string, perms []string, exp *time.Time) (*model.APIKey, string, error) {
	return &model.APIKey{ID: uuid.New(), UserID: &uid, Name: name}, "wvk_secret", nil
}
func (ashKeys) DeleteByID(context.Context, uuid.UUID) error { return nil }

type ashLoom struct {
	sessionRaw string
	sessionErr error
	answerErr  error
	sent       string
	turnsQuery url.Values
}

func (f *ashLoom) Workspaces(context.Context) ([]loom.Workspace, error) {
	return []loom.Workspace{{Name: "weaver", Label: "Weaver"}}, nil
}
func (f *ashLoom) Create(context.Context, loom.CreateRequest) (int64, error) { return 42, nil }
func (f *ashLoom) Session(context.Context, int64) (json.RawMessage, loom.SessionState, error) {
	if f.sessionErr != nil {
		return nil, loom.SessionState{}, f.sessionErr
	}
	return json.RawMessage(f.sessionRaw), loom.SessionState{Status: "Running", Group: "working"}, nil
}
func (f *ashLoom) Turns(_ context.Context, _ int64, q url.Values) (json.RawMessage, error) {
	f.turnsQuery = q
	return json.RawMessage(`{"turns":[{"id":1}],"earlier":null}`), nil
}
func (f *ashLoom) Send(_ context.Context, _ int64, b json.RawMessage) error {
	f.sent = string(b)
	return nil
}
func (f *ashLoom) Answer(context.Context, int64, string, json.RawMessage) error { return f.answerErr }
func (f *ashLoom) Kill(context.Context, int64) error                            { return nil }
func (f *ashLoom) Pause(context.Context, int64) error                           { return nil }
func (f *ashLoom) Chats(context.Context, int64) (loom.Chats, error)             { return loom.Chats{}, nil }
func (f *ashLoom) ChatTurns(context.Context, int64, string, string, string) (loom.ChatPage, error) {
	return loom.ChatPage{}, nil
}
func (f *ashLoom) ChatsArchive(context.Context, int64) (io.ReadCloser, int64, error) {
	return nil, 0, loom.ErrNotFound
}

// --- env ---

type ashEnv struct {
	h       *AgentSessionHandler
	loom    *ashLoom
	members ashMembers
	nsRoles ashNSMembers
	repo    model.SourceRepo
	// sessions is the fake the service reads rows from.
	sessions *ashSessions
}

func newASHEnv(t *testing.T, withLoom bool, extra ...model.SourceRepo) *ashEnv {
	t.Helper()
	ns := &model.Namespace{ID: uuid.New(), Slug: "acme"}
	project := &model.Project{ID: uuid.New(), Key: "PROJ", NamespaceID: &ns.ID}
	item := &model.WorkItem{ID: uuid.New(), ProjectID: project.ID, ItemNumber: 23, Type: "bug", Title: "Fix login redirect"}
	ws := "weaver"
	bot := &model.User{ID: uuid.New(), Email: "agent@example.com", IsActive: true}
	e := &ashEnv{
		loom:    &ashLoom{sessionRaw: `{"id":42,"status":"Running","asks":[]}`},
		members: ashMembers{roles: map[uuid.UUID]string{bot.ID: model.ProjectRoleMember}},
		nsRoles: ashNSMembers{roles: map[uuid.UUID]string{}},
		repo:    model.SourceRepo{ID: uuid.New(), NamespaceID: ns.ID, Name: "weaver", LoomWorkspace: &ws},
	}
	links := []model.WorkItemSourceRepo{{SourceRepo: e.repo}}
	for _, r := range extra {
		links = append(links, model.WorkItemSourceRepo{SourceRepo: r})
	}
	e.sessions = &ashSessions{rows: map[uuid.UUID]*model.LoomSession{}}
	deps := service.AgentSessionDeps{
		Sessions: e.sessions, Projects: ashProjects{project},
		Members: e.members, Items: ashItems{item}, RepoLinks: ashLinks{links},
		ProjectNamespaces: ashNS{}, Namespaces: ashNamespaces{ns}, NSMembers: e.nsRoles, Users: ashUsers{bot},
		KeyMinter: ashKeys{}, KeyRevoker: ashKeys{}, AgentUserEmail: bot.Email,
		AgentWeaverURL: "http://localhost:8080", AgentMCPCommand: "weaver-mcp", BaseURL: "http://weaver.test",
	}
	if withLoom {
		deps.Loom = e.loom
	}
	e.h = NewAgentSessionHandler(service.NewAgentSessionService(deps))
	return e
}

func (e *ashEnv) user(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	if role != "" {
		e.members.roles[info.UserID] = role
	}
	return info
}

// serve routes one request through a chi router wired like main.go.
func (e *ashEnv) serve(method, target, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if info != nil {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Route("/{namespace}/projects/{projectKey}/items/{itemNumber}/"+PathAgentSession, func(r chi.Router) {
		r.Get("/", e.h.Get)
		r.Post("/", e.h.Start)
		r.Get("/turns", e.h.Turns)
		r.Post("/send", e.h.Send)
		r.Post("/asks/{ask}/answer", e.h.Answer)
	})
	r.Get("/{namespace}/projects/{projectKey}/"+PathAgentSessions, e.h.ListProject)
	r.Get("/{namespace}/projects/{projectKey}/"+PathAgentSessions+"/active", e.h.ListActive)
	r.Get("/user/agent-sessions/needs-you", e.h.ListNeedsYou)
	r.Get("/namespaces/{slug}/loom/workspaces", e.h.LoomWorkspaces)
	r.Get("/admin/loom", e.h.AdminStatus)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, target, bytes.NewBufferString(body)))
	return w
}

const ashBase = "/acme/projects/PROJ/items/23/agent-session"

func ashErrorKey(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error struct {
			ErrorKey string `json:"error_key"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode error: %v (%s)", err, w.Body.String())
	}
	return resp.Error.ErrorKey
}

func TestAgentSessionHandler_StartGetRelay(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.user(model.ProjectRoleMember)
	viewer := e.user(model.ProjectRoleViewer)

	w := e.serve(http.MethodGet, ashBase+"/", "", viewer)
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_session_not_found" {
		t.Fatalf("get before start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{"instructions":"go"}`, viewer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer start: %d", w.Code)
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"`+e.repo.ID.String()+`","instructions":"go"}`, member)
	var started struct {
		Session map[string]any `json:"session"`
	}
	srData(t, w, &started)
	if w.Code != http.StatusCreated || started.Session["loom_session_id"] != float64(42) ||
		started.Session["status"] != model.LoomSessionStarting || started.Session["loom_workspace"] != "weaver" {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{}`, member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_active" {
		t.Fatalf("second start: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	var view struct {
		Session   map[string]any  `json:"session"`
		Loom      json.RawMessage `json:"loom"`
		LoomError string          `json:"loom_error"`
	}
	srData(t, w, &view)
	if w.Code != http.StatusOK || string(view.Loom) != `{"id":42,"status":"Running","asks":[]}` || view.Session["status"] != "Running" {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}

	w = e.serve(http.MethodGet, ashBase+"/turns?before=5&agent=x", "", viewer)
	var turns map[string]any
	srData(t, w, &turns)
	if w.Code != http.StatusOK || turns["turns"] == nil || e.loom.turnsQuery.Encode() != "before=5" {
		t.Fatalf("turns: %d %s query %v", w.Code, w.Body.String(), e.loom.turnsQuery)
	}

	w = e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, viewer)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer send: %d", w.Code)
	}
	w = e.serve(http.MethodPost, ashBase+"/send", `{"text":"hi"}`, member)
	if w.Code != http.StatusNoContent || e.loom.sent != `{"text":"hi"}` {
		t.Fatalf("send: %d sent %q", w.Code, e.loom.sent)
	}
	w = e.serve(http.MethodPost, ashBase+"/send", `not json`, member)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid body: %d", w.Code)
	}

	w = e.serve(http.MethodPost, ashBase+"/asks/q1/answer", `{"allow":true}`, member)
	if w.Code != http.StatusNoContent {
		t.Fatalf("answer: %d %s", w.Code, w.Body.String())
	}
	e.loom.answerErr = &loom.RejectedError{Status: 409, Message: "closed"}
	w = e.serve(http.MethodPost, ashBase+"/asks/q1/answer", `{"allow":true}`, member)
	if w.Code != http.StatusConflict || ashErrorKey(t, w) != "agent_session_ask_closed" {
		t.Fatalf("closed ask: %d %s", w.Code, w.Body.String())
	}

	e.loom.sessionErr = loom.ErrUnreachable
	w = e.serve(http.MethodGet, ashBase+"/", "", viewer)
	view.Loom, view.LoomError = nil, ""
	srData(t, w, &view)
	if w.Code != http.StatusOK || view.LoomError != "loom_unreachable" || string(view.Loom) != "null" {
		t.Fatalf("get with loom down: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_Errors(t *testing.T) {
	e := newASHEnv(t, false)
	member := e.user(model.ProjectRoleMember)

	if w := e.serve(http.MethodGet, ashBase+"/", "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("no auth: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, ashBase+"/", "", e.user(model.ProjectRoleCustomer)); w.Code != http.StatusForbidden {
		t.Errorf("customer: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, "/acme/projects/PROJ/items/abc/agent-session/", "", member); w.Code != http.StatusBadRequest {
		t.Errorf("bad item number: %d", w.Code)
	}
	w := e.serve(http.MethodPost, ashBase+"/", `{}`, member)
	if w.Code != http.StatusServiceUnavailable || ashErrorKey(t, w) != "loom_not_configured" {
		t.Errorf("not configured: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"nope"}`, member); w.Code != http.StatusBadRequest {
		t.Errorf("bad repository id: %d", w.Code)
	}

	e = newASHEnv(t, true)
	member = e.user(model.ProjectRoleMember)
	w = e.serve(http.MethodPost, ashBase+"/", `{"source_repository_id":"`+uuid.NewString()+`"}`, member)
	if w.Code != http.StatusUnprocessableEntity || ashErrorKey(t, w) != "agent_repo_not_linked" {
		t.Errorf("unlinked repository: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_WorkspacesAndAdmin(t *testing.T) {
	e := newASHEnv(t, true)
	nsAdmin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	e.nsRoles.roles[nsAdmin.UserID] = model.NamespaceRoleAdmin

	w := e.serve(http.MethodGet, "/namespaces/acme/loom/workspaces", "", nsAdmin)
	var ws []map[string]any
	srData(t, w, &ws)
	if w.Code != http.StatusOK || len(ws) != 1 || ws[0]["name"] != "weaver" || ws[0]["label"] != "Weaver" {
		t.Fatalf("workspaces: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, "/namespaces/acme/loom/workspaces", "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", w.Code)
	}

	sysAdmin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	w = e.serve(http.MethodGet, "/admin/loom", "", sysAdmin)
	var st map[string]any
	srData(t, w, &st)
	agent, _ := st["agent_user"].(map[string]any)
	if w.Code != http.StatusOK || st["configured"] != true || st["reachable"] != true || agent["found"] != true || agent["email"] != "agent@example.com" {
		t.Fatalf("admin status: %d %s", w.Code, w.Body.String())
	}
}
func TestSystemSettingHandler_PublicLoomEnabled(t *testing.T) {
	h := &SystemSettingHandler{}
	h.SetLoomEnabled(true)
	if !h.loomEnabled {
		t.Fatal("SetLoomEnabled(true) must enable it")
	}
}

func TestAgentSessionHandler_StartMultipleRepos(t *testing.T) {
	ws := "weaver"
	e := newASHEnv(t, true, model.SourceRepo{ID: uuid.New(), Name: "web", LoomWorkspace: &ws})
	w := e.serve(http.MethodPost, ashBase, `{}`, e.user(model.ProjectRoleMember))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if key := ashErrorKey(t, w); key != "agent_multiple_repos" {
		t.Fatalf("error key %q", key)
	}
}

func TestAgentSessionHandler_ListProject(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.user(model.ProjectRoleMember)
	viewer := e.user(model.ProjectRoleViewer)
	const listPath = "/acme/projects/PROJ/" + PathAgentSessions

	w := e.serve(http.MethodGet, listPath, "", viewer)
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}

	if w := e.serve(http.MethodGet, listPath, "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, listPath, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, "/acme/projects/NOPE/"+PathAgentSessions, "", viewer); w.Code != http.StatusNotFound {
		t.Fatalf("unknown project: %d", w.Code)
	}

	w = e.serve(http.MethodPost, ashBase+"/", `{"instructions":"go"}`, member)
	if w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodGet, listPath, "", viewer)
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 1 || rows[0]["status"] != model.LoomSessionStarting ||
		rows[0]["work_item_id"] == "" || rows[0]["loom_session_id"] != float64(42) {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentSessionHandler_ListActive(t *testing.T) {
	e := newASHEnv(t, true)
	member := e.user(model.ProjectRoleMember)
	viewer := e.user(model.ProjectRoleViewer)
	const listPath = "/acme/projects/PROJ/" + PathAgentSessions + "/active"

	w := e.serve(http.MethodGet, listPath, "", viewer)
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, listPath, "", e.user("")); w.Code != http.StatusNotFound {
		t.Fatalf("non-member: %d", w.Code)
	}
	if w := e.serve(http.MethodGet, listPath, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}

	if w := e.serve(http.MethodPost, ashBase+"/", `{}`, member); w.Code != http.StatusCreated {
		t.Fatalf("start: %d %s", w.Code, w.Body.String())
	}
	w = e.serve(http.MethodGet, listPath, "", viewer)
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	r := rows[0]
	if r["item_number"] != float64(23) || r["item_title"] != "Fix login redirect" || r["status"] != model.LoomSessionStarting ||
		r["created_at"] == nil || r["work_item_id"] == "" {
		t.Fatalf("row: %v", r)
	}
	if v, ok := r["repository_name"]; !ok || v != nil {
		t.Fatalf("repository gone: want null repository_name, got %v (present %v)", v, ok)
	}
}

func TestAgentSessionHandler_ListNeedsYou(t *testing.T) {
	const path = "/user/agent-sessions/needs-you"
	e := newASHEnv(t, true)
	user := e.user("")

	w := e.serve(http.MethodGet, path, "", user)
	var rows []map[string]any
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("empty list: %d %s", w.Code, w.Body.String())
	}
	if w := e.serve(http.MethodGet, path, "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}

	full := "acme/weaver"
	group, verdict := "your_turn", "done"
	e.sessions.needsYou = []model.NeedsYouLoomSession{
		{
			ActiveLoomSession: model.ActiveLoomSession{
				LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), Status: "Running"},
				ItemNumber:  23, ItemTitle: "Fix login redirect", RepoFullName: &full,
			},
			ProjectKey: "PROJ", ProjectName: "Project", NamespaceSlug: "acme", NamespaceName: "Acme", Role: "member",
		},
		{
			ActiveLoomSession: model.ActiveLoomSession{
				LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), Status: "Done", SessionGroup: &group, Verdict: &verdict},
				ItemNumber:  7, ItemTitle: "Tidy the docs",
			},
			ProjectKey: "OTHER", ProjectName: "Other", NamespaceSlug: "beta", NamespaceName: "Beta", Role: "viewer",
		},
	}
	w = e.serve(http.MethodGet, path, "", user)
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || len(rows) != 2 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	r := rows[0]
	if r["project_key"] != "PROJ" || r["project_name"] != "Project" || r["namespace_slug"] != "acme" ||
		r["namespace_name"] != "Acme" || r["item_number"] != float64(23) || r["repository_name"] != "acme/weaver" ||
		r["can_answer"] != true {
		t.Fatalf("member row: %v", r)
	}
	r = rows[1]
	if r["project_key"] != "OTHER" || r["can_answer"] != false || r["verdict"] != "done" || r["session_group"] != "your_turn" {
		t.Fatalf("viewer row: %v", r)
	}
	if v, ok := r["repository_name"]; !ok || v != nil {
		t.Fatalf("viewer row: want null repository_name, got %v (present %v)", v, ok)
	}

	off := newASHEnv(t, false)
	off.sessions.needsYou = e.sessions.needsYou
	w = off.serve(http.MethodGet, path, "", off.user(""))
	rows = nil
	srData(t, w, &rows)
	if w.Code != http.StatusOK || rows == nil || len(rows) != 0 {
		t.Fatalf("loom off: %d %s", w.Code, w.Body.String())
	}
}

func TestToActiveAgentSessionResponse_RepositoryName(t *testing.T) {
	name, full := "weaver", "acme/weaver"
	cases := []struct {
		label      string
		name, full *string
		want       *string
	}{
		{"full name wins", &name, &full, &full},
		{"name without a full name", &name, nil, &name},
		{"repository gone", nil, nil, nil},
	}
	for _, c := range cases {
		got := toActiveAgentSessionResponse(&model.ActiveLoomSession{RepoName: c.name, RepoFullName: c.full}).RepositoryName
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: got %v, want %v", c.label, got, c.want)
		}
	}
}
