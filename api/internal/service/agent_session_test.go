package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// --- fakes ---

type asFakeSessions struct {
	rows                             map[uuid.UUID]*model.LoomSession
	createErr, setKeyErr, setLoomErr error
	deleted                          []uuid.UUID
	clock                            func() time.Time
	acrossCalls                      int
	acrossIDs                        []uuid.UUID
	acrossCursor                     *uuid.UUID
	acrossLimit                      int
}

func (f *asFakeSessions) Create(_ context.Context, s *model.LoomSession) error {
	if f.createErr != nil {
		return f.createErr
	}
	for _, r := range f.rows {
		if r.WorkItemID == s.WorkItemID && r.EndedAt == nil {
			return model.ErrConflict
		}
	}
	s.CreatedAt, s.UpdatedAt = f.clock(), f.clock()
	cp := *s
	f.rows[s.ID] = &cp
	return nil
}
func (f *asFakeSessions) SetAPIKey(_ context.Context, id, keyID uuid.UUID) error {
	if f.setKeyErr != nil {
		return f.setKeyErr
	}
	f.rows[id].APIKeyID = &keyID
	return nil
}
func (f *asFakeSessions) SetLoomSessionID(_ context.Context, id uuid.UUID, loomID int64) error {
	if f.setLoomErr != nil {
		return f.setLoomErr
	}
	f.rows[id].LoomSessionID = &loomID
	return nil
}
func (f *asFakeSessions) UpdateState(_ context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	r := f.rows[id]
	if r.EndedAt != nil {
		return nil
	}
	r.Status, r.SessionGroup, r.Verdict, r.WaitReason = st.Status, asNilIfEmpty(st.Group), asNilIfEmpty(st.Verdict), asNilIfEmpty(st.WaitReason)
	r.SyncedAt, r.SyncError = &at, nil
	return nil
}
func (f *asFakeSessions) SetSyncError(_ context.Context, id uuid.UUID, key string, at time.Time) error {
	f.rows[id].SyncError, f.rows[id].SyncedAt = &key, &at
	return nil
}
func (f *asFakeSessions) End(_ context.Context, id uuid.UUID, at time.Time) error {
	r := f.rows[id]
	if r.EndedAt == nil {
		r.EndedAt, r.APIKeyID = &at, nil
	}
	return nil
}
func (f *asFakeSessions) Delete(_ context.Context, id uuid.UUID) error {
	delete(f.rows, id)
	f.deleted = append(f.deleted, id)
	return nil
}
func (f *asFakeSessions) LatestForItem(_ context.Context, itemID uuid.UUID) (*model.LoomSession, error) {
	var best *model.LoomSession
	for _, r := range f.rows {
		if r.WorkItemID != itemID {
			continue
		}
		if best == nil || (r.EndedAt == nil && best.EndedAt != nil) ||
			((r.EndedAt == nil) == (best.EndedAt == nil) && r.CreatedAt.After(best.CreatedAt)) {
			best = r
		}
	}
	if best == nil {
		return nil, model.ErrNotFound
	}
	cp := *best
	return &cp, nil
}
func (f *asFakeSessions) LatestForProject(context.Context, uuid.UUID) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, r := range f.rows {
		out = append(out, *r)
	}
	return out, nil
}
func (f *asFakeSessions) ActiveForProject(context.Context, uuid.UUID) ([]model.ActiveLoomSession, error) {
	var out []model.ActiveLoomSession
	for _, r := range f.rows {
		if r.EndedAt == nil {
			out = append(out, model.ActiveLoomSession{LoomSession: *r, ItemNumber: 23, ItemTitle: "Fix login redirect"})
		}
	}
	return out, nil
}
func (f *asFakeSessions) ActiveAcross(_ context.Context, ids []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	f.acrossCalls++
	f.acrossIDs, f.acrossCursor, f.acrossLimit = ids, cursor, limit
	var out []model.ActiveLoomSession
	for _, r := range f.rows {
		if r.EndedAt == nil {
			out = append(out, model.ActiveLoomSession{LoomSession: *r, ItemNumber: 23, ItemTitle: "Fix login redirect"})
		}
	}
	return out, false, nil
}
func (f *asFakeSessions) ListActive(_ context.Context) ([]model.LoomSession, error) {
	var out []model.LoomSession
	for _, r := range f.rows {
		if r.EndedAt == nil {
			out = append(out, *r)
		}
	}
	return out, nil
}

func asNilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type asFakeProjects struct{ byKey map[string]*model.Project }

func (f *asFakeProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if p, ok := f.byKey[key]; ok {
		return p, nil
	}
	return nil, model.ErrNotFound
}

type asFakeMembers struct{ roles map[[2]uuid.UUID]string }

func (f *asFakeMembers) GetByProjectAndUser(_ context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error) {
	if role, ok := f.roles[[2]uuid.UUID{projectID, userID}]; ok {
		return &model.ProjectMember{ID: uuid.New(), ProjectID: projectID, UserID: userID, Role: role}, nil
	}
	return nil, model.ErrNotFound
}

type asFakeItems struct{ byNumber map[int]*model.WorkItem }

func (f *asFakeItems) GetByProjectAndNumber(_ context.Context, _ uuid.UUID, n int) (*model.WorkItem, error) {
	if it, ok := f.byNumber[n]; ok {
		return it, nil
	}
	return nil, model.ErrNotFound
}

type asFakeLinks struct{ links []model.WorkItemSourceRepo }

func (f *asFakeLinks) ListByWorkItem(context.Context, uuid.UUID, uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	return f.links, nil
}

type asFakeNSResolver struct{ slug string }

func (f *asFakeNSResolver) ResolveNamespacesByIDs(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error) {
	out := map[uuid.UUID]model.ProjectNamespaceInfo{}
	for _, id := range ids {
		out[id] = model.ProjectNamespaceInfo{NamespaceSlug: f.slug}
	}
	return out, nil
}

type asFakeNamespaces struct{ ns *model.Namespace }

func (f *asFakeNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if f.ns != nil && f.ns.Slug == slug {
		return f.ns, nil
	}
	return nil, model.ErrNotFound
}

type asFakeNSMembers struct{ roles map[[2]uuid.UUID]string }

func (f *asFakeNSMembers) GetByNamespaceAndUser(_ context.Context, nsID, userID uuid.UUID) (*model.NamespaceMember, error) {
	if role, ok := f.roles[[2]uuid.UUID{nsID, userID}]; ok {
		return &model.NamespaceMember{NamespaceID: nsID, UserID: userID, Role: role}, nil
	}
	return nil, model.ErrNotFound
}

type asFakeUsers struct{ byEmail map[string]*model.User }

func (f *asFakeUsers) GetByEmail(_ context.Context, email string) (*model.User, error) {
	if u, ok := f.byEmail[email]; ok {
		return u, nil
	}
	return nil, model.ErrNotFound
}

type asFakeKeys struct {
	minted  []*model.APIKey
	revoked []uuid.UUID
	mintErr error
}

func (f *asFakeKeys) CreateAPIKey(_ context.Context, userID uuid.UUID, name string, perms []string, exp *time.Time) (*model.APIKey, string, error) {
	if f.mintErr != nil {
		return nil, "", f.mintErr
	}
	k := &model.APIKey{ID: uuid.New(), UserID: &userID, Name: name, Permissions: perms, ExpiresAt: exp}
	f.minted = append(f.minted, k)
	return k, "wvk_secret", nil
}
func (f *asFakeKeys) DeleteByID(_ context.Context, id uuid.UUID) error {
	f.revoked = append(f.revoked, id)
	return nil
}

type asFakeLoom struct {
	workspaces    []loom.Workspace
	workspacesErr error
	createID      int64
	createErr     error
	created       []loom.CreateRequest
	raw           map[int64]string
	states        map[int64]loom.SessionState
	sessionErr    map[int64]error
	sessionCalls  int
	turnsQuery    url.Values
	sendErr       error
	answerErr     error
	sent          []string
	answered      []string
	killed        []int64
}

func newASFakeLoom() *asFakeLoom {
	return &asFakeLoom{createID: 7001, raw: map[int64]string{}, states: map[int64]loom.SessionState{}, sessionErr: map[int64]error{}}
}
func (f *asFakeLoom) Workspaces(context.Context) ([]loom.Workspace, error) {
	return f.workspaces, f.workspacesErr
}
func (f *asFakeLoom) Create(_ context.Context, req loom.CreateRequest) (int64, error) {
	f.created = append(f.created, req)
	return f.createID, f.createErr
}
func (f *asFakeLoom) Session(_ context.Context, id int64) (json.RawMessage, loom.SessionState, error) {
	f.sessionCalls++
	if err := f.sessionErr[id]; err != nil {
		return nil, loom.SessionState{}, err
	}
	return json.RawMessage(f.raw[id]), f.states[id], nil
}
func (f *asFakeLoom) Turns(_ context.Context, id int64, q url.Values) (json.RawMessage, error) {
	f.turnsQuery = q
	if err := f.sessionErr[id]; err != nil {
		return nil, err
	}
	return json.RawMessage(`{"turns":[]}`), nil
}
func (f *asFakeLoom) Send(_ context.Context, _ int64, body json.RawMessage) error {
	f.sent = append(f.sent, string(body))
	return f.sendErr
}
func (f *asFakeLoom) Answer(_ context.Context, _ int64, ask string, _ json.RawMessage) error {
	f.answered = append(f.answered, ask)
	return f.answerErr
}
func (f *asFakeLoom) Kill(_ context.Context, id int64) error {
	f.killed = append(f.killed, id)
	return nil
}

// --- env ---

type asEnv struct {
	svc       *AgentSessionService
	sessions  *asFakeSessions
	members   *asFakeMembers
	nsMembers *asFakeNSMembers
	links     *asFakeLinks
	users     *asFakeUsers
	keys      *asFakeKeys
	loom      *asFakeLoom
	ns        *model.Namespace
	project   *model.Project
	item      *model.WorkItem
	repo      model.SourceRepo
	bot       *model.User
	now       time.Time
}

func newASEnv(t *testing.T) *asEnv {
	t.Helper()
	e := &asEnv{now: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
	e.ns = &model.Namespace{ID: uuid.New(), Slug: "acme"}
	e.project = &model.Project{ID: uuid.New(), Key: "PROJ", NamespaceID: &e.ns.ID}
	desc := "Fix the redirect after login."
	e.item = &model.WorkItem{ID: uuid.New(), ProjectID: e.project.ID, ItemNumber: 23, Type: "bug", Title: "Fix login redirect", Description: &desc}
	ws, branch, full := "weaver", "main", "acme/weaver"
	e.repo = model.SourceRepo{ID: uuid.New(), NamespaceID: e.ns.ID, Name: "weaver", URL: "https://github.com/acme/weaver",
		FullName: &full, DefaultBranch: &branch, LoomWorkspace: &ws}
	e.bot = &model.User{ID: uuid.New(), Email: "agent@example.com", IsActive: true}
	e.sessions = &asFakeSessions{rows: map[uuid.UUID]*model.LoomSession{}, clock: func() time.Time { return e.now }}
	e.members = &asFakeMembers{roles: map[[2]uuid.UUID]string{{e.project.ID, e.bot.ID}: model.ProjectRoleMember}}
	e.nsMembers = &asFakeNSMembers{roles: map[[2]uuid.UUID]string{}}
	e.links = &asFakeLinks{links: []model.WorkItemSourceRepo{{SourceRepo: e.repo, Assigned: true}}}
	e.users = &asFakeUsers{byEmail: map[string]*model.User{e.bot.Email: e.bot}}
	e.keys = &asFakeKeys{}
	e.loom = newASFakeLoom()
	e.svc = NewAgentSessionService(e.deps(e.loom))
	return e
}

func (e *asEnv) deps(client LoomClient) AgentSessionDeps {
	d := AgentSessionDeps{
		Sessions:          e.sessions,
		Projects:          &asFakeProjects{byKey: map[string]*model.Project{"PROJ": e.project}},
		Members:           e.members,
		Items:             &asFakeItems{byNumber: map[int]*model.WorkItem{23: e.item}},
		RepoLinks:         e.links,
		ProjectNamespaces: &asFakeNSResolver{slug: "acme"},
		Namespaces:        &asFakeNamespaces{ns: e.ns},
		NSMembers:         e.nsMembers,
		Users:             e.users,
		KeyMinter:         e.keys,
		KeyRevoker:        e.keys,
		AgentUserEmail:    e.bot.Email,
		AgentWeaverURL:    "http://localhost:8080",
		AgentMCPCommand:   "weaver-mcp",
		BaseURL:           "http://weaver.test",
		Now:               func() time.Time { return e.now },
	}
	if client != nil {
		d.Loom = client
	}
	return d
}

func (e *asEnv) user(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	if role != "" {
		e.members.roles[[2]uuid.UUID{e.project.ID, info.UserID}] = role
	}
	return info
}

func asKey(err error) string {
	k, _ := model.ErrorKey(err)
	return k
}

func (e *asEnv) start(t *testing.T) *model.LoomSession {
	t.Helper()
	row, err := e.svc.Start(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	return row
}

// --- start ---

func TestAgentStart_Success(t *testing.T) {
	e := newASEnv(t)
	info := e.user(model.ProjectRoleMember)
	row, err := e.svc.Start(context.Background(), info, "PROJ", 23, StartAgentInput{Instructions: "  Start with the API.  "})
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.LoomSessionStarting || row.LoomSessionID == nil || *row.LoomSessionID != 7001 ||
		row.APIKeyID == nil || row.LoomWorkspace != "weaver" || row.Title != "[PROJ-23] Fix login redirect" ||
		*row.StartedBy != info.UserID || *row.SourceRepositoryID != e.repo.ID {
		t.Fatalf("row %+v", row)
	}
	stored := e.sessions.rows[row.ID]
	if stored.LoomSessionID == nil || stored.APIKeyID == nil || *stored.APIKeyID != *row.APIKeyID {
		t.Fatalf("stored row %+v", stored)
	}

	if len(e.keys.minted) != 1 {
		t.Fatalf("minted %d keys", len(e.keys.minted))
	}
	k := e.keys.minted[0]
	if *k.UserID != e.bot.ID || k.Name != "loom PROJ-23" || strings.Join(k.Permissions, ",") != "read,write" ||
		!k.ExpiresAt.Equal(e.now.Add(30*24*time.Hour)) {
		t.Fatalf("key %+v", k)
	}

	if len(e.loom.created) != 1 {
		t.Fatalf("loom creates: %d", len(e.loom.created))
	}
	req := e.loom.created[0]
	mcp := req.MCPServers["weaver"]
	if req.Workspace != "weaver" || req.Title != row.Title || mcp.Command != "weaver-mcp" ||
		mcp.Env["WEAVER_URL"] != "http://localhost:8080" || mcp.Env["WEAVER_API_KEY"] != "wvk_secret" ||
		mcp.Env["WEAVER_NAMESPACE"] != "acme" {
		t.Fatalf("create request %+v", req)
	}
	for _, want := range []string{"PROJ-23: Fix login redirect", "http://weaver.test/acme/projects/PROJ/items/23",
		"acme/weaver (default branch: main)", "Fix the redirect after login.", "## Extra instructions\n\nStart with the API."} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, req.Prompt)
		}
	}
}

func TestAgentStart_Access(t *testing.T) {
	e := newASEnv(t)
	ctx := context.Background()
	if _, err := e.svc.Start(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23, StartAgentInput{}); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("viewer: %v", err)
	}
	if _, err := e.svc.Start(ctx, e.user(""), "PROJ", 23, StartAgentInput{}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member: %v", err)
	}
	sys := &model.AuthInfo{KeyType: model.KeyTypeSystem}
	if _, err := e.svc.Start(ctx, sys, "PROJ", 23, StartAgentInput{}); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("system key: %v", err)
	}
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	if _, err := e.svc.Start(ctx, admin, "PROJ", 23, StartAgentInput{}); err != nil {
		t.Errorf("system admin: %v", err)
	}
	if len(e.keys.minted) != 1 {
		t.Errorf("only the admin's start should mint a key, minted %d", len(e.keys.minted))
	}
}

func TestAgentStart_NotConfigured(t *testing.T) {
	e := newASEnv(t)
	svc := NewAgentSessionService(e.deps(nil))
	if svc.Enabled() {
		t.Fatal("no loom client: Enabled must be false")
	}
	_, err := svc.Start(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if !errors.Is(err, model.ErrUnavailable) || asKey(err) != "loom_not_configured" {
		t.Fatalf("got %v", err)
	}
}

func TestAgentStart_ActiveSession(t *testing.T) {
	e := newASEnv(t)
	e.start(t)
	_, err := e.svc.Start(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if !errors.Is(err, model.ErrConflict) || asKey(err) != "agent_session_active" {
		t.Fatalf("got %v", err)
	}
	if len(e.keys.minted) != 1 {
		t.Fatalf("a refused start must not mint a key; minted %d", len(e.keys.minted))
	}
}

func TestAgentStart_RepositoryChoice(t *testing.T) {
	ctx := context.Background()
	other := uuid.New()

	e := newASEnv(t)
	_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{SourceRepositoryID: &other})
	if asKey(err) != "agent_repo_not_linked" || !errors.Is(err, model.ErrUnprocessable) {
		t.Errorf("unlinked id: %v", err)
	}

	e = newASEnv(t)
	e.links.links[0].LoomWorkspace = nil
	_, err = e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{SourceRepositoryID: &e.repo.ID})
	if asKey(err) != "agent_repo_no_workspace" {
		t.Errorf("linked without workspace: %v", err)
	}
	_, err = e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
	if asKey(err) != "agent_repo_no_workspace" {
		t.Errorf("single link without workspace, no id: %v", err)
	}

}

func TestAgentStart_MultipleRepos(t *testing.T) {
	ctx := context.Background()
	for _, secondHasWorkspace := range []bool{false, true} {
		e := newASEnv(t)
		second := e.repo
		second.ID = uuid.New()
		if !secondHasWorkspace {
			second.LoomWorkspace = nil
		}
		e.links.links = append(e.links.links, model.WorkItemSourceRepo{SourceRepo: second, Assigned: true})
		for _, in := range []StartAgentInput{{}, {SourceRepositoryID: &e.repo.ID}} {
			_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, in)
			_, params := model.ErrorKey(err)
			if asKey(err) != "agent_multiple_repos" || !errors.Is(err, model.ErrUnprocessable) || params["count"] != "2" {
				t.Errorf("workspace=%v id=%v: %v %v", secondHasWorkspace, in.SourceRepositoryID != nil, err, params)
			}
		}
		if len(e.sessions.rows) != 0 || len(e.keys.minted) != 0 || len(e.loom.created) != 0 {
			t.Fatalf("a refused start must write nothing: rows %d keys %d creates %d", len(e.sessions.rows), len(e.keys.minted), len(e.loom.created))
		}
	}
}

func TestAgentStart_InstructionsTooLong(t *testing.T) {
	e := newASEnv(t)
	_, err := e.svc.Start(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23,
		StartAgentInput{Instructions: strings.Repeat("x", 8<<10+1)})
	if !errors.Is(err, model.ErrValidation) || asKey(err) != "agent_instructions_too_long" {
		t.Fatalf("got %v", err)
	}
}

func TestAgentStart_BotChecks(t *testing.T) {
	ctx := context.Background()
	cases := map[string]struct {
		mutate func(e *asEnv)
		key    string
	}{
		"missing":    {func(e *asEnv) { delete(e.users.byEmail, e.bot.Email) }, "agent_user_missing"},
		"inactive":   {func(e *asEnv) { e.bot.IsActive = false }, "agent_user_missing"},
		"not member": {func(e *asEnv) { delete(e.members.roles, [2]uuid.UUID{e.project.ID, e.bot.ID}) }, "agent_user_not_member"},
		"viewer":     {func(e *asEnv) { e.members.roles[[2]uuid.UUID{e.project.ID, e.bot.ID}] = model.ProjectRoleViewer }, "agent_user_not_member"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			c.mutate(e)
			_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
			if !errors.Is(err, model.ErrConflict) || asKey(err) != c.key {
				t.Fatalf("got %v, want %s", err, c.key)
			}
			if len(e.sessions.rows) != 0 || len(e.keys.minted) != 0 {
				t.Fatal("a refused start must leave no row and mint no key")
			}
		})
	}
}

func TestAgentStart_Rollback(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")

	t.Run("mint fails", func(t *testing.T) {
		e := newASEnv(t)
		e.keys.mintErr = boom
		if _, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{}); !errors.Is(err, boom) {
			t.Fatalf("got %v", err)
		}
		if len(e.sessions.rows) != 0 || len(e.sessions.deleted) != 1 || len(e.keys.revoked) != 0 {
			t.Fatalf("rows %d deleted %d revoked %d", len(e.sessions.rows), len(e.sessions.deleted), len(e.keys.revoked))
		}
	})
	t.Run("storing the key fails", func(t *testing.T) {
		e := newASEnv(t)
		e.sessions.setKeyErr = boom
		if _, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{}); !errors.Is(err, boom) {
			t.Fatalf("got %v", err)
		}
		if len(e.sessions.rows) != 0 || len(e.keys.revoked) != 1 || len(e.loom.created) != 0 {
			t.Fatalf("rows %d revoked %d creates %d", len(e.sessions.rows), len(e.keys.revoked), len(e.loom.created))
		}
	})
	t.Run("loom rejects", func(t *testing.T) {
		e := newASEnv(t)
		e.loom.createErr = &loom.RejectedError{Status: 409, Message: "title taken"}
		_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
		_, params := model.ErrorKey(err)
		if !errors.Is(err, model.ErrConflict) || asKey(err) != "loom_rejected" || params["message"] != "title taken" {
			t.Fatalf("got %v %v", err, params)
		}
		if len(e.sessions.rows) != 0 || len(e.keys.revoked) != 1 {
			t.Fatalf("rows %d revoked %d", len(e.sessions.rows), len(e.keys.revoked))
		}
	})
	t.Run("loom unreachable", func(t *testing.T) {
		e := newASEnv(t)
		e.loom.createErr = loom.ErrUnreachable
		_, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{})
		if !errors.Is(err, model.ErrUnavailable) || asKey(err) != "loom_unreachable" {
			t.Fatalf("got %v", err)
		}
		if len(e.sessions.rows) != 0 || len(e.keys.revoked) != 1 {
			t.Fatalf("rows %d revoked %d", len(e.sessions.rows), len(e.keys.revoked))
		}
	})
	t.Run("storing loom's id fails", func(t *testing.T) {
		e := newASEnv(t)
		e.sessions.setLoomErr = boom
		if _, err := e.svc.Start(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{}); !errors.Is(err, boom) {
			t.Fatalf("got %v", err)
		}
		if len(e.loom.killed) != 1 || e.loom.killed[0] != 7001 || len(e.sessions.rows) != 0 || len(e.keys.revoked) != 1 {
			t.Fatalf("killed %v rows %d revoked %d", e.loom.killed, len(e.sessions.rows), len(e.keys.revoked))
		}
	})
}

// --- relay ---

func TestAgentGet(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	viewer := e.user(model.ProjectRoleViewer)

	if _, err := e.svc.Get(ctx, viewer, "PROJ", 23); asKey(err) != "agent_session_not_found" {
		t.Fatalf("no session: %v", err)
	}
	if _, err := e.svc.Get(ctx, e.user(model.ProjectRoleCustomer), "PROJ", 23); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("customer: %v", err)
	}

	row := e.start(t)
	e.loom.raw[7001] = `{"id":7001,"status":"Prompting"}`
	e.loom.states[7001] = loom.SessionState{Status: "Prompting", Group: "needs_you", WaitReason: "question"}
	view, err := e.svc.Get(ctx, viewer, "PROJ", 23)
	if err != nil {
		t.Fatal(err)
	}
	if string(view.Loom) != `{"id":7001,"status":"Prompting"}` || view.LoomError != "" {
		t.Fatalf("view %+v", view)
	}
	stored := e.sessions.rows[row.ID]
	if stored.Status != "Prompting" || *stored.SessionGroup != "needs_you" || *stored.WaitReason != "question" || stored.SyncedAt == nil {
		t.Fatalf("Get must store loom's state: %+v", stored)
	}
	if view.Session.Status != "Prompting" {
		t.Fatalf("the returned row must carry the new state: %+v", view.Session)
	}

	e.loom.sessionErr[7001] = loom.ErrUnreachable
	view, err = e.svc.Get(ctx, viewer, "PROJ", 23)
	if err != nil || view.Loom != nil || view.LoomError != "loom_unreachable" || view.Session.Status != "Prompting" {
		t.Fatalf("unreachable: %+v, %v", view, err)
	}

	e.loom.sessionErr[7001] = loom.ErrNotFound
	view, err = e.svc.Get(ctx, viewer, "PROJ", 23)
	if err != nil || view.Session.EndedAt == nil || view.Loom != nil {
		t.Fatalf("gone: %+v, %v", view, err)
	}
	if e.sessions.rows[row.ID].EndedAt == nil || len(e.keys.revoked) != 1 || e.keys.revoked[0] != *row.APIKeyID {
		t.Fatalf("a gone session must be ended and its key revoked: %+v %v", e.sessions.rows[row.ID], e.keys.revoked)
	}

	calls := e.loom.sessionCalls
	if _, err := e.svc.Get(ctx, viewer, "PROJ", 23); err != nil || e.loom.sessionCalls != calls {
		t.Fatalf("an ended session must not be read from loom: %v, calls %d→%d", err, calls, e.loom.sessionCalls)
	}
}

func TestAgentGet_NotConfigured(t *testing.T) {
	e := newASEnv(t)
	e.start(t)
	svc := NewAgentSessionService(e.deps(nil))
	view, err := svc.Get(context.Background(), e.user(model.ProjectRoleViewer), "PROJ", 23)
	if err != nil || view.LoomError != "loom_not_configured" {
		t.Fatalf("got %+v, %v", view, err)
	}
}

func TestAgentTurns(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	e.start(t)
	q := url.Values{"before": {"9"}, "after": {"2"}, "conversation": {"c"}, "agent": {"sub"}, "x": {"y"}}
	raw, err := e.svc.Turns(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23, q)
	if err != nil || string(raw) != `{"turns":[]}` {
		t.Fatalf("got %s, %v", raw, err)
	}
	if e.loom.turnsQuery.Encode() != "after=2&before=9&conversation=c" {
		t.Fatalf("passed query %q", e.loom.turnsQuery.Encode())
	}
}

func TestAgentSendAndAnswer(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row := e.start(t)
	member := e.user(model.ProjectRoleMember)

	if err := e.svc.Send(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23, json.RawMessage(`{"text":"hi"}`)); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("viewer send: %v", err)
	}
	if err := e.svc.Send(ctx, member, "PROJ", 23, json.RawMessage(`{"text":"hi"}`)); err != nil || e.loom.sent[0] != `{"text":"hi"}` {
		t.Fatalf("send: %v %v", err, e.loom.sent)
	}
	if err := e.svc.Answer(ctx, member, "PROJ", 23, "ask-1", json.RawMessage(`{"allow":true}`)); err != nil || e.loom.answered[0] != "ask-1" {
		t.Fatalf("answer: %v %v", err, e.loom.answered)
	}

	e.loom.answerErr = &loom.RejectedError{Status: 409, Message: "already answered"}
	err := e.svc.Answer(ctx, member, "PROJ", 23, "ask-1", json.RawMessage(`{"allow":true}`))
	_, params := model.ErrorKey(err)
	if asKey(err) != "agent_session_ask_closed" || params["message"] != "already answered" {
		t.Fatalf("answer 409: %v %v", err, params)
	}

	e.loom.sendErr = &loom.RejectedError{Status: 400, Message: "too long"}
	if err := e.svc.Send(ctx, member, "PROJ", 23, json.RawMessage(`{"text":"x"}`)); asKey(err) != "loom_rejected" || !errors.Is(err, model.ErrValidation) {
		t.Fatalf("send 400: %v", err)
	}

	e.loom.sendErr = loom.ErrNotFound
	if err := e.svc.Send(ctx, member, "PROJ", 23, json.RawMessage(`{"text":"x"}`)); asKey(err) != "agent_session_gone" {
		t.Fatalf("send to a gone session: %v", err)
	}
	if e.sessions.rows[row.ID].EndedAt == nil || len(e.keys.revoked) != 1 {
		t.Fatal("a gone session must be ended and its key revoked")
	}
	if err := e.svc.Send(ctx, member, "PROJ", 23, json.RawMessage(`{"text":"x"}`)); asKey(err) != "agent_session_gone" {
		t.Fatalf("send to an ended session: %v", err)
	}
}

func TestAgentRelay_NoSession(t *testing.T) {
	e := newASEnv(t)
	err := e.svc.Send(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, json.RawMessage(`{}`))
	if asKey(err) != "agent_session_not_found" {
		t.Fatalf("got %v", err)
	}
}

func TestAgentEndForItem(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	if err := e.svc.EndForItem(ctx, e.item.ID); err != nil {
		t.Fatalf("no session: %v", err)
	}
	row := e.start(t)
	if err := e.svc.EndForItem(ctx, e.item.ID); err != nil {
		t.Fatal(err)
	}
	if e.sessions.rows[row.ID].EndedAt == nil || len(e.keys.revoked) != 1 || len(e.loom.killed) != 0 {
		t.Fatalf("ended %v revoked %v killed %v", e.sessions.rows[row.ID].EndedAt, e.keys.revoked, e.loom.killed)
	}
	if err := e.svc.EndForItem(ctx, e.item.ID); err != nil || len(e.keys.revoked) != 1 {
		t.Fatalf("ending twice: %v, revoked %v", err, e.keys.revoked)
	}
}

func TestAgentLoomWorkspaces(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	e.loom.workspaces = []loom.Workspace{{Name: "weaver", Label: "Weaver"}}
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, admin.UserID}] = model.NamespaceRoleAdmin
	member := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	e.nsMembers.roles[[2]uuid.UUID{e.ns.ID, member.UserID}] = model.NamespaceRoleMember

	ws, err := e.svc.LoomWorkspaces(ctx, admin, "acme")
	if err != nil || len(ws) != 1 || ws[0].Name != "weaver" {
		t.Fatalf("admin: %+v, %v", ws, err)
	}
	if _, err := e.svc.LoomWorkspaces(ctx, member, "acme"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	e.loom.workspacesErr = loom.ErrUnreachable
	if _, err := e.svc.LoomWorkspaces(ctx, admin, "acme"); asKey(err) != "loom_unreachable" {
		t.Fatalf("unreachable: %v", err)
	}
	if _, err := NewAgentSessionService(e.deps(nil)).LoomWorkspaces(ctx, admin, "acme"); asKey(err) != "loom_not_configured" {
		t.Fatalf("not configured: %v", err)
	}
}

func TestAgentAdminStatus(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	sysAdmin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}

	if _, err := e.svc.AdminStatus(ctx, e.user(model.ProjectRoleOwner)); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin: %v", err)
	}
	st, err := e.svc.AdminStatus(ctx, sysAdmin)
	if err != nil || !st.Configured || !st.Reachable || !st.AgentUser.Found || !st.AgentUser.Active || st.AgentUser.Email != e.bot.Email || st.Error != "" {
		t.Fatalf("healthy: %+v, %v", st, err)
	}
	e.loom.workspacesErr = loom.ErrUnauthorized
	delete(e.users.byEmail, e.bot.Email)
	st, err = e.svc.AdminStatus(ctx, sysAdmin)
	if err != nil || st.Reachable || st.Error != "loom_unauthorized" || st.AgentUser.Found {
		t.Fatalf("unhealthy: %+v, %v", st, err)
	}
	st, err = NewAgentSessionService(e.deps(nil)).AdminStatus(ctx, sysAdmin)
	if err != nil || st.Configured || st.Reachable {
		t.Fatalf("not configured: %+v, %v", st, err)
	}
}

// --- sync ---

func (e *asEnv) seedRow(loomID *int64, created time.Time) *model.LoomSession {
	keyID := uuid.New()
	itemID := uuid.New()
	r := &model.LoomSession{ID: uuid.New(), WorkItemID: itemID, LoomWorkspace: "weaver", LoomSessionID: loomID,
		APIKeyID: &keyID, Status: model.LoomSessionStarting, CreatedAt: created}
	e.sessions.rows[r.ID] = r
	return r
}

func i64(v int64) *int64 { return &v }

func TestAgentSync(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	live := e.seedRow(i64(1), e.now.Add(-time.Hour))
	gone := e.seedRow(i64(2), e.now.Add(-time.Hour))
	stale := e.seedRow(nil, e.now.Add(-6*time.Minute))
	fresh := e.seedRow(nil, e.now.Add(-time.Minute))
	e.loom.states[1] = loom.SessionState{Status: "Running", Group: "working"}
	e.loom.sessionErr[2] = loom.ErrNotFound

	if err := e.svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if live.Status != "Running" || *live.SessionGroup != "working" || live.EndedAt != nil {
		t.Errorf("live: %+v", live)
	}
	if gone.EndedAt == nil || stale.EndedAt == nil || fresh.EndedAt != nil {
		t.Errorf("ended: gone %v stale %v fresh %v", gone.EndedAt, stale.EndedAt, fresh.EndedAt)
	}
	if len(e.keys.revoked) != 2 {
		t.Errorf("revoked %d keys, want 2 (gone and stale)", len(e.keys.revoked))
	}
}

func TestAgentSync_Unreachable(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	a := e.seedRow(i64(1), e.now.Add(-2*time.Hour))
	b := e.seedRow(i64(2), e.now.Add(-time.Hour))
	e.loom.sessionErr[1] = loom.ErrUnreachable
	e.loom.sessionErr[2] = loom.ErrUnreachable

	if err := e.svc.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if e.loom.sessionCalls != 1 {
		t.Errorf("an unreachable loom must stop the run after one call, made %d", e.loom.sessionCalls)
	}
	for _, r := range []*model.LoomSession{a, b} {
		if r.SyncError == nil || *r.SyncError != "loom_unreachable" || r.EndedAt != nil {
			t.Errorf("row %+v", r)
		}
	}
}

func TestAgentSync_Disabled(t *testing.T) {
	e := newASEnv(t)
	e.seedRow(i64(1), e.now.Add(-time.Hour))
	if err := NewAgentSessionService(e.deps(nil)).Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.loom.sessionCalls != 0 {
		t.Fatal("a disabled integration must not call loom")
	}
}

// --- active list ---

func TestAgentSessionService_ListActiveForProject(t *testing.T) {
	e := newASEnv(t)
	ctx := context.Background()
	viewer := e.user(model.ProjectRoleViewer)

	rows, err := e.svc.ListActiveForProject(ctx, viewer, "PROJ")
	if err != nil || len(rows) != 0 {
		t.Fatalf("empty: %v %v", rows, err)
	}
	row := e.start(t)
	rows, err = e.svc.ListActiveForProject(ctx, viewer, "PROJ")
	if err != nil || len(rows) != 1 || rows[0].ID != row.ID || rows[0].ItemNumber != 23 {
		t.Fatalf("one active: %+v %v", rows, err)
	}
	if _, err := e.svc.ListActiveForProject(ctx, e.user(""), "PROJ"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("non-member: %v", err)
	}
	if _, err := e.svc.ListActiveForProject(ctx, nil, "PROJ"); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("no auth: %v", err)
	}
	if _, err := e.svc.ListActiveForProject(ctx, viewer, "NOPE"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
}

// Stubs for the cross-namespace repository listing, which these tests never call.
func (f *asFakeNamespaces) List(_ context.Context) ([]model.Namespace, error) { return nil, nil }

func (f *asFakeNSMembers) ListNamespaceIDsByUser(_ context.Context, _ uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

func TestAgentSessionService_ListActiveAcross(t *testing.T) {
	e := newASEnv(t)
	ctx := context.Background()
	row := e.start(t)
	scope := &model.ProjectScope{Projects: []model.ScopedProject{{ProjectID: e.project.ID}}}
	cursor := uuid.New()

	rows, _, err := e.svc.ListActiveAcross(ctx, scope, &cursor, 7)
	if err != nil || len(rows) != 1 || rows[0].ID != row.ID {
		t.Fatalf("rows = %+v, err = %v, want the active session", rows, err)
	}
	if e.sessions.acrossCalls != 1 || len(e.sessions.acrossIDs) != 1 || e.sessions.acrossIDs[0] != e.project.ID ||
		e.sessions.acrossCursor == nil || *e.sessions.acrossCursor != cursor || e.sessions.acrossLimit != 7 {
		t.Errorf("repo got ids %v cursor %v limit %d, want the scope's projects, the cursor and 7",
			e.sessions.acrossIDs, e.sessions.acrossCursor, e.sessions.acrossLimit)
	}
}

func TestAgentSessionService_ListActiveAcross_EmptyScopeSkipsRepo(t *testing.T) {
	e := newASEnv(t)
	rows, hasMore, err := e.svc.ListActiveAcross(context.Background(), &model.ProjectScope{}, nil, 0)
	if err != nil || len(rows) != 0 || hasMore || rows == nil {
		t.Fatalf("rows = %#v, hasMore = %v, err = %v, want a non-nil empty list", rows, hasMore, err)
	}
	if e.sessions.acrossCalls != 0 {
		t.Errorf("repo called %d times, want 0", e.sessions.acrossCalls)
	}
}

func TestAgentSessionService_ListActiveAcross_LoomDisabledSkipsRepo(t *testing.T) {
	e := newASEnv(t)
	e.start(t)
	svc := NewAgentSessionService(e.deps(nil))
	scope := &model.ProjectScope{Projects: []model.ScopedProject{{ProjectID: e.project.ID}}}
	rows, hasMore, err := svc.ListActiveAcross(context.Background(), scope, nil, 0)
	if err != nil || len(rows) != 0 || hasMore || rows == nil {
		t.Fatalf("rows = %#v, hasMore = %v, err = %v, want a non-nil empty list", rows, hasMore, err)
	}
	if e.sessions.acrossCalls != 0 {
		t.Errorf("repo called %d times, want 0", e.sessions.acrossCalls)
	}
}
