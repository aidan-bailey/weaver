package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// --- fakes ---

type lwFakeLoom struct {
	workspaces      []loom.Workspace
	workspacesErr   error
	workspacesCalls int
	ensureCalls     int
	moves           []lwMoveCall
	moveRes         loom.OriginMove
	moveErr         error
}

type lwMoveCall struct {
	repoID            uuid.UUID
	workspace, target string
}

func (f *lwFakeLoom) Workspaces(context.Context) ([]loom.Workspace, error) {
	f.workspacesCalls++
	return f.workspaces, f.workspacesErr
}

func (f *lwFakeLoom) EnsureWorkspace(context.Context, uuid.UUID, bool) (loom.WorkspaceSetup, error) {
	f.ensureCalls++
	return loom.WorkspaceSetup{}, nil
}

func (f *lwFakeLoom) SetWorkspaceOrigin(_ context.Context, repoID uuid.UUID, workspace, target string) (loom.OriginMove, error) {
	f.moves = append(f.moves, lwMoveCall{repoID, workspace, target})
	return f.moveRes, f.moveErr
}

type lwRequest struct{ retry bool }

type lwFakeSetups struct {
	rows     map[uuid.UUID]*model.LoomSetup
	requests map[uuid.UUID]lwRequest
}

func (f *lwFakeSetups) Request(_ context.Context, id uuid.UUID, retry bool) error {
	if f.rows == nil {
		f.rows, f.requests = map[uuid.UUID]*model.LoomSetup{}, map[uuid.UUID]lwRequest{}
	}
	f.requests[id] = lwRequest{retry}
	f.rows[id] = &model.LoomSetup{RepoID: id, State: model.LoomSetupPending, Retry: retry}
	return nil
}

func (f *lwFakeSetups) Get(_ context.Context, id uuid.UUID) (*model.LoomSetup, error) {
	if row, ok := f.rows[id]; ok {
		return row, nil
	}
	return nil, model.ErrNotFound
}

func (f *lwFakeSetups) Clear(_ context.Context, id uuid.UUID) error {
	delete(f.rows, id)
	return nil
}

func (f *lwFakeSetups) ListDue(context.Context, time.Time, int) ([]model.LoomSetup, error) {
	return nil, nil
}

func (f *lwFakeSetups) RecordCloning(context.Context, uuid.UUID, time.Time) error { return nil }

func (f *lwFakeSetups) RecordFailed(context.Context, uuid.UUID, string, string, bool, time.Time) error {
	return nil
}

func (f *lwFakeSetups) Complete(context.Context, uuid.UUID, string) (bool, error) { return false, nil }

type lwFakeRepos struct {
	byID map[uuid.UUID]*model.SourceRepo
}

func (f *lwFakeRepos) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	if r, ok := f.byID[id]; ok {
		return r, nil
	}
	return nil, model.ErrNotFound
}

type lwFakeAccess struct{ read, write map[uuid.UUID]bool }

func (f *lwFakeAccess) UserHasProjectAccess(_ context.Context, userID, _ uuid.UUID) (bool, error) {
	return f.read[userID], nil
}

func (f *lwFakeAccess) UserHasProjectWriteAccess(_ context.Context, userID, _ uuid.UUID) (bool, error) {
	return f.write[userID], nil
}

type lwFakeMirrors struct {
	byID map[uuid.UUID]model.SourceRepoMirror
}

func (f *lwFakeMirrors) Statuses(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) {
	out := map[uuid.UUID]model.SourceRepoMirror{}
	for _, id := range ids {
		if m, ok := f.byID[id]; ok {
			out[id] = m
		}
	}
	return out, nil
}

func (f *lwFakeMirrors) RequestSync(context.Context, uuid.UUID) (bool, error) { return false, nil }

type lwFakeUsers struct{ byEmail map[string]*model.User }

func (f *lwFakeUsers) GetByEmail(_ context.Context, email string) (*model.User, error) {
	if u, ok := f.byEmail[email]; ok {
		return u, nil
	}
	return nil, model.ErrNotFound
}

// --- the environment ---

const lwBotEmail = "loom-agent@example.com"

type lwWorkEnv struct {
	svc    *LoomWorkspaceService
	loom   *lwFakeLoom
	setups *lwFakeSetups
	repos  *lwFakeRepos
	access *lwFakeAccess
	mirror *lwFakeMirrors
	users  *lwFakeUsers
	nsRole map[[2]uuid.UUID]string
	ns     *model.Namespace
	repo   *model.SourceRepo
	bot    *model.User
	owner  *model.AuthInfo
}

// newLWSEnv builds a service for a repository mapped to workspace "w", synced
// an hour ago, whose Loom Agent is a member of the repository's namespace.
func newLWSEnv(t *testing.T) *lwWorkEnv {
	t.Helper()
	e := &lwWorkEnv{
		loom:   &lwFakeLoom{},
		setups: &lwFakeSetups{},
		access: &lwFakeAccess{read: map[uuid.UUID]bool{}, write: map[uuid.UUID]bool{}},
		ns:     &model.Namespace{ID: uuid.New(), Slug: "acme"},
		nsRole: map[[2]uuid.UUID]string{},
		bot:    &model.User{ID: uuid.New(), Email: lwBotEmail, GlobalRole: model.RoleUser, IsActive: true},
		owner:  &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
	}
	ws := "w"
	e.repo = &model.SourceRepo{ID: uuid.New(), NamespaceID: e.ns.ID, LoomWorkspace: &ws}
	e.repos = &lwFakeRepos{byID: map[uuid.UUID]*model.SourceRepo{e.repo.ID: e.repo}}
	synced := time.Now().Add(-time.Hour)
	e.mirror = &lwFakeMirrors{byID: map[uuid.UUID]model.SourceRepoMirror{e.repo.ID: {LastSyncedAt: &synced}}}
	e.users = &lwFakeUsers{byEmail: map[string]*model.User{lwBotEmail: e.bot}}
	e.nsRole[[2]uuid.UUID{e.ns.ID, e.owner.UserID}] = model.NamespaceRoleOwner
	e.nsRole[[2]uuid.UUID{e.ns.ID, e.bot.ID}] = model.NamespaceRoleMember
	e.build()
	return e
}

// build (re)creates the service from the env's parts; call it after swapping one.
func (e *lwWorkEnv) build() {
	e.svc = NewLoomWorkspaceService(LoomWorkspaceDeps{
		Loom: e.loom, Repos: e.repos, Namespaces: &asFakeNamespaces{ns: e.ns},
		NSMembers: &asFakeNSMembers{roles: e.nsRole}, Access: e.access, Mirrors: e.mirror,
		Setups: e.setups, Users: e.users, AgentUserEmail: lwBotEmail,
	})
}

func (e *lwWorkEnv) noWorkspace() { e.repo.LoomWorkspace = nil }

// weaverCopy has the fake loom list workspace w as a clone of this repository.
func (e *lwWorkEnv) weaverCopy() {
	e.loom.workspaces = []loom.Workspace{{Name: "w",
		Origin: &loom.WorkspaceOrigin{Kind: loom.OriginWeaver, RepositoryID: e.repo.ID.String()}}}
}

func lwKey(err error) string {
	var k *model.KeyedError
	if errors.As(err, &k) {
		return k.Key
	}
	return ""
}

func lwStr(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// --- tests ---

func TestRepoOrigin(t *testing.T) {
	id, other := uuid.New(), uuid.New()
	ws := func(o *loom.WorkspaceOrigin) []loom.Workspace {
		return []loom.Workspace{{Name: "w", Origin: o}}
	}
	tests := []struct {
		name string
		list []loom.Workspace
		want string
	}{
		{"no entry of that name", []loom.Workspace{{Name: "x"}}, RepoOriginUnknown},
		{"entry without an origin", ws(nil), RepoOriginUnknown},
		{"weaver with this repository", ws(&loom.WorkspaceOrigin{Kind: loom.OriginWeaver, RepositoryID: id.String()}), RepoOriginWeaver},
		{"weaver with another repository", ws(&loom.WorkspaceOrigin{Kind: loom.OriginWeaver, RepositoryID: other.String()}), RepoOriginOtherCopy},
		{"other", ws(&loom.WorkspaceOrigin{Kind: loom.OriginOther}), RepoOriginGitHub},
		{"none", ws(&loom.WorkspaceOrigin{Kind: loom.OriginNone}), RepoOriginNone},
		{"anything else", ws(&loom.WorkspaceOrigin{Kind: "from-the-future"}), RepoOriginUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := repoOrigin(id, "w", tt.list); got != tt.want {
				t.Errorf("repoOrigin = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLoomWorkspace_State(t *testing.T) {
	e := newLWSEnv(t)
	e.weaverCopy()
	at := time.Now().Add(-time.Minute).UTC()
	key, detail := "loom_rejected", "the clone was refused"
	e.setups.rows = map[uuid.UUID]*model.LoomSetup{e.repo.ID: {
		RepoID: e.repo.ID, State: model.LoomSetupFailed, ErrorKey: &key, Detail: &detail, AttemptedAt: &at}}

	st, err := e.svc.State(context.Background(), e.owner, "acme", e.repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if lwStr(st.Workspace) != "w" || lwStr(st.Origin) != RepoOriginWeaver {
		t.Errorf("workspace %s, origin %s; want w, weaver", lwStr(st.Workspace), lwStr(st.Origin))
	}
	if lwStr(st.Setup.State) != model.LoomSetupFailed || lwStr(st.Setup.Error) != key ||
		lwStr(st.Setup.Detail) != detail || st.Setup.At == nil || !st.Setup.At.Equal(at) {
		t.Errorf("setup view = %+v, want the failed row copied", st.Setup)
	}

	e.noWorkspace()
	e.setups.rows = nil
	e.loom.workspacesCalls = 0
	st, err = e.svc.State(context.Background(), e.owner, "acme", e.repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Workspace != nil || st.Origin != nil || st.Setup.State != nil {
		t.Errorf("state = %+v, want no workspace, origin or set-up", st)
	}
	if e.loom.workspacesCalls != 0 {
		t.Errorf("loom called %d times for a repository with no workspace", e.loom.workspacesCalls)
	}
}

func TestLoomWorkspace_State_LoomDownIsUnknown(t *testing.T) {
	for _, down := range []error{loom.ErrUnreachable, loom.ErrUnauthorized} {
		e := newLWSEnv(t)
		e.loom.workspacesErr = down
		st, err := e.svc.State(context.Background(), e.owner, "acme", e.repo.ID)
		if err != nil {
			t.Fatalf("%v: err = %v, want none", down, err)
		}
		if lwStr(st.Origin) != RepoOriginUnknown || lwStr(st.Workspace) != "w" {
			t.Errorf("%v: workspace %s, origin %s; want w, unknown", down, lwStr(st.Workspace), lwStr(st.Origin))
		}
	}
}

func TestLoomWorkspace_Access(t *testing.T) {
	ctx := context.Background()
	type call func(e *lwWorkEnv, info *model.AuthInfo, slug string, repoID uuid.UUID) error
	methods := []struct {
		name        string
		noWorkspace bool // the repository the method succeeds on
		call        call
	}{
		{"State", false, func(e *lwWorkEnv, info *model.AuthInfo, slug string, id uuid.UUID) error {
			_, err := e.svc.State(ctx, info, slug, id)
			return err
		}},
		{"RequestSetup", true, func(e *lwWorkEnv, info *model.AuthInfo, slug string, id uuid.UUID) error {
			_, err := e.svc.RequestSetup(ctx, info, slug, id)
			return err
		}},
		{"MoveOrigin", false, func(e *lwWorkEnv, info *model.AuthInfo, slug string, id uuid.UUID) error {
			_, err := e.svc.MoveOrigin(ctx, info, slug, id, loom.TargetGitHub)
			return err
		}},
	}
	for _, m := range methods {
		t.Run(m.name, func(t *testing.T) {
			setup := func() *lwWorkEnv {
				e := newLWSEnv(t)
				if m.noWorkspace {
					e.noWorkspace()
				}
				return e
			}

			e := setup()
			member := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
			e.nsRole[[2]uuid.UUID{e.ns.ID, member.UserID}] = model.NamespaceRoleMember
			if err := m.call(e, member, "acme", e.repo.ID); !errors.Is(err, model.ErrForbidden) {
				t.Errorf("a plain member: err = %v, want ErrForbidden", err)
			}

			e = setup()
			if err := m.call(e, &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}, "acme", e.repo.ID); err != model.ErrNotFound {
				t.Errorf("an outsider: err = %v, want bare ErrNotFound", err)
			}

			e = setup()
			if err := m.call(e, &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}, "acme", e.repo.ID); err != nil {
				t.Errorf("a system admin: err = %v, want none", err)
			}

			e = setup()
			if err := m.call(e, e.owner, "acme", e.repo.ID); err != nil {
				t.Errorf("the owner: err = %v, want none", err)
			}

			e = setup()
			e.loom = nil
			e.svc = NewLoomWorkspaceService(LoomWorkspaceDeps{Repos: e.repos, Namespaces: &asFakeNamespaces{ns: e.ns},
				NSMembers: &asFakeNSMembers{roles: e.nsRole}, Access: e.access, Mirrors: e.mirror,
				Setups: e.setups, Users: e.users, AgentUserEmail: lwBotEmail})
			if err := m.call(e, e.owner, "acme", e.repo.ID); lwKey(err) != "loom_not_configured" || !errors.Is(err, model.ErrUnavailable) {
				t.Errorf("loom not configured: err = %v, want loom_not_configured", err)
			}

			e = setup()
			elsewhere := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New()}
			e.repos.byID[elsewhere.ID] = elsewhere
			if err := m.call(e, e.owner, "acme", elsewhere.ID); !errors.Is(err, model.ErrNotFound) {
				t.Errorf("another namespace's repository: err = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestLoomWorkspace_RequestSetup(t *testing.T) {
	ctx := context.Background()
	e := newLWSEnv(t)
	e.noWorkspace()
	st, err := e.svc.RequestSetup(ctx, e.owner, "acme", e.repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if req, ok := e.setups.requests[e.repo.ID]; !ok || !req.retry {
		t.Errorf("Request = %+v, %v; want one with retry true", req, ok)
	}
	if lwStr(st.Setup.State) != model.LoomSetupPending || st.Workspace != nil {
		t.Errorf("state = %+v, want pending and no workspace", st)
	}
	if e.loom.ensureCalls != 0 || e.loom.workspacesCalls != 0 {
		t.Errorf("loom called (ensure %d, workspaces %d); the worker calls it", e.loom.ensureCalls, e.loom.workspacesCalls)
	}

	e = newLWSEnv(t)
	_, err = e.svc.RequestSetup(ctx, e.owner, "acme", e.repo.ID)
	if lwKey(err) != "loom_setup_has_workspace" || !errors.Is(err, model.ErrConflict) {
		t.Errorf("with a workspace: err = %v, want loom_setup_has_workspace (conflict)", err)
	}
	if len(e.setups.requests) != 0 {
		t.Errorf("a set-up was requested for a repository with a workspace")
	}
}

func TestLoomWorkspace_MoveOrigin(t *testing.T) {
	ctx := context.Background()
	e := newLWSEnv(t)
	e.weaverCopy()
	// Loom's own answer to the move names no origin: the state is read again.
	e.loom.moveRes = loom.OriginMove{Warning: "the old origin is kept as remote github"}
	st, err := e.svc.MoveOrigin(ctx, e.owner, "acme", e.repo.ID, loom.TargetWeaver)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.loom.moves) != 1 || e.loom.moves[0] != (lwMoveCall{e.repo.ID, "w", "weaver"}) {
		t.Errorf("moves = %+v, want one SetWorkspaceOrigin(repo, w, weaver)", e.loom.moves)
	}
	if lwStr(st.Origin) != RepoOriginWeaver || st.Warning != "the old origin is kept as remote github" {
		t.Errorf("origin %s, warning %q; want weaver and loom's warning", lwStr(st.Origin), st.Warning)
	}
	if e.loom.workspacesCalls != 1 {
		t.Errorf("state read %d times after the move, want once", e.loom.workspacesCalls)
	}

	// Target github needs neither a synced mirror nor the agent's access.
	e = newLWSEnv(t)
	e.mirror.byID = nil
	delete(e.users.byEmail, lwBotEmail)
	e.loom.workspaces = []loom.Workspace{{Name: "w", Origin: &loom.WorkspaceOrigin{Kind: loom.OriginOther}}}
	st, err = e.svc.MoveOrigin(ctx, e.owner, "acme", e.repo.ID, loom.TargetGitHub)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.loom.moves) != 1 || e.loom.moves[0].target != "github" {
		t.Errorf("moves = %+v, want one to github", e.loom.moves)
	}
	if lwStr(st.Origin) != RepoOriginGitHub {
		t.Errorf("origin = %s, want github", lwStr(st.Origin))
	}
}

func TestLoomWorkspace_MoveOrigin_Refusals(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		prepare func(e *lwWorkEnv)
		key     string
		is      error
	}{
		{"bad target", "gitlab", func(*lwWorkEnv) {}, "loom_origin_target_invalid", model.ErrValidation},
		{"no workspace", loom.TargetWeaver, func(e *lwWorkEnv) { e.noWorkspace() }, "agent_repo_no_workspace", model.ErrUnprocessable},
		{"never synced", loom.TargetWeaver, func(e *lwWorkEnv) { e.mirror.byID = nil }, "loom_repo_not_synced", model.ErrConflict},
		{"mirror without a sync", loom.TargetWeaver, func(e *lwWorkEnv) {
			e.mirror.byID[e.repo.ID] = model.SourceRepoMirror{}
		}, "loom_repo_not_synced", model.ErrConflict},
		{"agent user missing", loom.TargetWeaver, func(e *lwWorkEnv) { delete(e.users.byEmail, lwBotEmail) }, "agent_user_missing", model.ErrConflict},
		{"agent user inactive", loom.TargetWeaver, func(e *lwWorkEnv) { e.bot.IsActive = false }, "agent_user_missing", model.ErrConflict},
		{"agent not a member", loom.TargetWeaver, func(e *lwWorkEnv) {
			delete(e.nsRole, [2]uuid.UUID{e.ns.ID, e.bot.ID})
		}, "loom_agent_no_repo_access", model.ErrConflict},
		{"agent a project viewer", loom.TargetWeaver, func(e *lwWorkEnv) {
			delete(e.nsRole, [2]uuid.UUID{e.ns.ID, e.bot.ID})
			e.access.read[e.bot.ID] = true
		}, "loom_agent_no_repo_access", model.ErrConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newLWSEnv(t)
			tt.prepare(e)
			_, err := e.svc.MoveOrigin(context.Background(), e.owner, "acme", e.repo.ID, tt.target)
			if lwKey(err) != tt.key || !errors.Is(err, tt.is) {
				t.Errorf("err = %v (key %q), want %s", err, lwKey(err), tt.key)
			}
			if len(e.loom.moves) != 0 {
				t.Errorf("loom's move was called %d times", len(e.loom.moves))
			}
		})
	}
}

func TestLoomWorkspace_MoveOrigin_AgentProjectWriter(t *testing.T) {
	e := newLWSEnv(t)
	delete(e.nsRole, [2]uuid.UUID{e.ns.ID, e.bot.ID})
	e.access.read[e.bot.ID], e.access.write[e.bot.ID] = true, true
	e.weaverCopy()
	if _, err := e.svc.MoveOrigin(context.Background(), e.owner, "acme", e.repo.ID, loom.TargetWeaver); err != nil {
		t.Fatalf("a project member agent: err = %v, want none", err)
	}
}

func TestLoomWorkspace_MoveOrigin_LoomAnswers(t *testing.T) {
	tests := []struct {
		name string
		err  error
		key  string
		is   error
		msg  string
	}{
		{"older loom", loom.ErrWorkspaceSetupUnsupported, "loom_workspace_setup_unsupported", model.ErrUnavailable, ""},
		{"nothing sent", loom.ErrNotSent, "loom_unreachable", model.ErrUnavailable, ""},
		{"unreachable after sending", loom.ErrUnreachable, "loom_origin_unconfirmed", model.ErrUnavailable, ""},
		{"unreadable answer", loom.ErrInvalidBody, "loom_origin_unconfirmed", model.ErrUnavailable, ""},
		{"refused", &loom.RejectedError{Status: 409, Message: "the dry-run push was refused"},
			"loom_rejected", model.ErrConflict, "the dry-run push was refused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newLWSEnv(t)
			e.loom.moveErr = tt.err
			_, err := e.svc.MoveOrigin(context.Background(), e.owner, "acme", e.repo.ID, loom.TargetWeaver)
			if lwKey(err) != tt.key || !errors.Is(err, tt.is) {
				t.Fatalf("err = %v (key %q), want %s", err, lwKey(err), tt.key)
			}
			if tt.msg != "" {
				var k *model.KeyedError
				if !errors.As(err, &k) || k.Params["message"] != tt.msg {
					t.Errorf("params = %v, want loom's message %q", k.Params, tt.msg)
				}
			}
		})
	}
}
