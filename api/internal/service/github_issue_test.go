package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type ghiStore struct {
	listIDs   []uuid.UUID
	listF     model.GitHubIssueFilter
	listCalls int
	issues    []model.GitHubIssue
	hasMore   bool
	countsIDs []uuid.UUID
	counts    model.GitHubIssueCounts
	getCalls  int
	issue     *model.GitHubIssue
	getErr    error
	comments  []model.GitHubIssueComment
	optsCalls int
	optsIDs   []uuid.UUID
	opts      model.GitHubIssueFilterOptions

	listScope, countsScope, workScope model.GitHubIssueScope
	countsF, workF                    model.GitHubIssueFilter
	workCounts                        model.GitHubIssueWorkCounts
	workCountsCalls                   int
	work                              map[uuid.UUID]string
	items                             map[uuid.UUID][]model.GitHubIssueItem
	workByCalls, itemsByCalls         [][]uuid.UUID
	byProjects                        []uuid.UUID // the project of each of those calls
}

func (s *ghiStore) List(_ context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error) {
	s.listCalls++
	s.listScope, s.listIDs, s.listF = scope, scope.RepoIDs, f
	return slices.Clone(s.issues), s.hasMore, nil
}

func (s *ghiStore) Counts(_ context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueCounts, error) {
	s.countsScope, s.countsIDs, s.countsF = scope, scope.RepoIDs, f
	return s.counts, nil
}

func (s *ghiStore) WorkCounts(_ context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueWorkCounts, error) {
	s.workCountsCalls++
	s.workScope, s.workF = scope, f
	return s.workCounts, nil
}

func (s *ghiStore) WorkByIssues(_ context.Context, projectID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	s.workByCalls = append(s.workByCalls, ids)
	s.byProjects = append(s.byProjects, projectID)
	return s.work, nil
}

func (s *ghiStore) ItemsByIssues(_ context.Context, projectID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]model.GitHubIssueItem, error) {
	s.itemsByCalls = append(s.itemsByCalls, ids)
	s.byProjects = append(s.byProjects, projectID)
	return s.items, nil
}

func (s *ghiStore) GetByRepoAndNumber(context.Context, uuid.UUID, int) (*model.GitHubIssue, error) {
	s.getCalls++
	return s.issue, s.getErr
}

func (s *ghiStore) ListComments(context.Context, uuid.UUID) ([]model.GitHubIssueComment, error) {
	return s.comments, nil
}

func (s *ghiStore) FilterOptions(_ context.Context, ids []uuid.UUID) (model.GitHubIssueFilterOptions, error) {
	s.optsCalls++
	s.optsIDs = ids
	return s.opts, nil
}

func (s *ghiStore) called() bool {
	return s.listCalls+s.getCalls+s.optsCalls+s.workCountsCalls+len(s.byProjects) > 0 || s.listIDs != nil || s.countsIDs != nil
}

type ghiSyncs struct {
	states     map[uuid.UUID]model.IssueSyncState
	statesErr  error
	statesIDs  []uuid.UUID
	reqIDs     []uuid.UUID
	reqMinAge  time.Duration
	reqCalls   int
	statesCall int
}

func (s *ghiSyncs) States(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.IssueSyncState, error) {
	s.statesCall++
	s.statesIDs = ids
	return s.states, s.statesErr
}

func (s *ghiSyncs) RequestSync(_ context.Context, ids []uuid.UUID, minAge time.Duration) (int64, error) {
	s.reqCalls++
	s.reqIDs, s.reqMinAge = ids, minAge
	return int64(len(ids)), nil
}

type ghiRepos struct{ repos []model.SourceRepo }

func (r ghiRepos) ListByProject(context.Context, uuid.UUID) ([]model.SourceRepo, error) {
	return r.repos, nil
}

type ghiProjects struct{ project *model.Project }

func (p ghiProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if p.project == nil || p.project.Key != key {
		return nil, model.ErrNotFound
	}
	return p.project, nil
}

type ghiMembers struct{ roles map[uuid.UUID]string }

func (m ghiMembers) GetByProjectAndUser(_ context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error) {
	role, ok := m.roles[userID]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.ProjectMember{ProjectID: projectID, UserID: userID, Role: role}, nil
}

type ghiFixture struct {
	svc            *GitHubIssueService
	store          *ghiStore
	syncs          *ghiSyncs
	project        *model.Project
	gh, generic    model.SourceRepo
	memberID       uuid.UUID
	roleOf         map[string]uuid.UUID
	nonMember, adm *model.AuthInfo
}

func newGHIFixture(t *testing.T) *ghiFixture {
	t.Helper()
	fx := &ghiFixture{
		store:   &ghiStore{},
		syncs:   &ghiSyncs{},
		project: &model.Project{ID: uuid.New(), Key: "PROJ"},
		gh:      model.SourceRepo{ID: uuid.New(), Name: "alpha", Provider: model.SourceRepoProviderGitHub},
		generic: model.SourceRepo{ID: uuid.New(), Name: "beta", Provider: "generic"},
		roleOf:  map[string]uuid.UUID{},
	}
	roles := map[uuid.UUID]string{}
	for _, role := range []string{
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember,
		model.ProjectRoleViewer, model.ProjectRoleCustomer,
	} {
		id := uuid.New()
		fx.roleOf[role] = id
		roles[id] = role
	}
	fx.nonMember = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	fx.adm = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	fx.svc = NewGitHubIssueService(GitHubIssueDeps{
		Issues:   fx.store,
		Syncs:    fx.syncs,
		Repos:    ghiRepos{repos: []model.SourceRepo{fx.gh, fx.generic}},
		Projects: ghiProjects{project: fx.project},
		Members:  ghiMembers{roles: roles},
	})
	return fx
}

func (fx *ghiFixture) as(role string) *model.AuthInfo {
	return &model.AuthInfo{UserID: fx.roleOf[role], GlobalRole: model.RoleUser}
}

func TestGitHubIssueService_Access(t *testing.T) {
	calls := map[string]func(fx *ghiFixture, info *model.AuthInfo) error{
		"List": func(fx *ghiFixture, info *model.AuthInfo) error {
			_, err := fx.svc.List(context.Background(), info, "PROJ", model.GitHubIssueFilter{})
			return err
		},
		"Summary": func(fx *ghiFixture, info *model.AuthInfo) error {
			_, err := fx.svc.Summary(context.Background(), info, "PROJ", model.GitHubIssueFilter{})
			return err
		},
		"Get": func(fx *ghiFixture, info *model.AuthInfo) error {
			fx.store.issue = &model.GitHubIssue{ID: uuid.New(), SourceRepositoryID: fx.gh.ID, Number: 1}
			_, err := fx.svc.Get(context.Background(), info, "PROJ", fx.gh.ID, 1)
			return err
		},
		"RequestSync": func(fx *ghiFixture, info *model.AuthInfo) error {
			_, err := fx.svc.RequestSync(context.Background(), info, "PROJ")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			for _, who := range []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleViewer} {
				fx := newGHIFixture(t)
				if err := call(fx, fx.as(who)); err != nil {
					t.Errorf("%s as %s: %v", name, who, err)
				}
			}
			fx := newGHIFixture(t)
			if err := call(fx, fx.adm); err != nil {
				t.Errorf("%s as system admin: %v", name, err)
			}
			for who, info := range map[string]func(*ghiFixture) *model.AuthInfo{
				"customer":   func(fx *ghiFixture) *model.AuthInfo { return fx.as(model.ProjectRoleCustomer) },
				"non-member": func(fx *ghiFixture) *model.AuthInfo { return fx.nonMember },
			} {
				fx = newGHIFixture(t)
				err := call(fx, info(fx))
				if !errors.Is(err, model.ErrNotFound) {
					t.Errorf("%s as %s: err = %v, want ErrNotFound", name, who, err)
				}
				if fx.store.called() || fx.syncs.statesCall+fx.syncs.reqCalls > 0 {
					t.Errorf("%s as %s reached a store", name, who)
				}
			}
		})
	}
}

func TestGitHubIssueService_UnknownProject(t *testing.T) {
	fx := newGHIFixture(t)
	_, err := fx.svc.List(context.Background(), fx.adm, "NOPE", model.GitHubIssueFilter{})
	if !errors.Is(err, model.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestGitHubIssueService_ScopeIsTheProjectsGitHubRepos(t *testing.T) {
	fx := newGHIFixture(t)
	fx.store.issues = []model.GitHubIssue{{ID: uuid.New(), SourceRepositoryID: fx.gh.ID, Number: 3}}
	fx.store.hasMore = true
	list, err := fx.svc.List(context.Background(), fx.as(model.ProjectRoleViewer), "PROJ", model.GitHubIssueFilter{State: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fx.store.listIDs, []uuid.UUID{fx.gh.ID}) {
		t.Errorf("List scope = %v, want only the github repository", fx.store.listIDs)
	}
	if len(list.Issues) != 1 || !list.HasMore {
		t.Errorf("list = %+v", list)
	}
	if _, ok := list.Repos[fx.gh.ID]; !ok || len(list.Repos) != 1 {
		t.Errorf("Repos = %v, want only the github repository", list.Repos)
	}

	if _, err := fx.svc.Summary(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fx.store.countsIDs, []uuid.UUID{fx.gh.ID}) || !slices.Equal(fx.syncs.statesIDs, []uuid.UUID{fx.gh.ID}) {
		t.Errorf("Summary scope: counts %v, states %v", fx.store.countsIDs, fx.syncs.statesIDs)
	}
}

func TestGitHubIssueService_RepositoryFilterOutsideProject(t *testing.T) {
	fx := newGHIFixture(t)
	for name, id := range map[string]uuid.UUID{"generic repository": fx.generic.ID, "unknown repository": uuid.New()} {
		f := model.GitHubIssueFilter{RepositoryID: &id}
		if _, err := fx.svc.List(context.Background(), fx.adm, "PROJ", f); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("List with %s: err = %v, want ErrNotFound", name, err)
		}
		if _, err := fx.svc.Summary(context.Background(), fx.adm, "PROJ", f); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("Summary with %s: err = %v, want ErrNotFound", name, err)
		}
	}
	if fx.store.called() {
		t.Error("the store was reached")
	}
	f := model.GitHubIssueFilter{RepositoryID: &fx.gh.ID}
	if _, err := fx.svc.List(context.Background(), fx.adm, "PROJ", f); err != nil {
		t.Errorf("List with a project repository: %v", err)
	}
}

func TestGitHubIssueService_Get_RepoOutsideProject(t *testing.T) {
	fx := newGHIFixture(t)
	fx.store.issue = &model.GitHubIssue{ID: uuid.New(), Number: 1}
	for _, id := range []uuid.UUID{fx.generic.ID, uuid.New()} {
		if _, err := fx.svc.Get(context.Background(), fx.adm, "PROJ", id, 1); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("err = %v, want ErrNotFound", err)
		}
	}
	if fx.store.getCalls != 0 {
		t.Error("GetByRepoAndNumber was called for a repository outside the project")
	}
}

func TestGitHubIssueService_Get_ReturnsThread(t *testing.T) {
	fx := newGHIFixture(t)
	issue := &model.GitHubIssue{ID: uuid.New(), SourceRepositoryID: fx.gh.ID, Number: 12, Title: "t"}
	first, second := model.GitHubIssueComment{ID: uuid.New(), Body: "one"}, model.GitHubIssueComment{ID: uuid.New(), Body: "two"}
	fx.store.issue = issue
	fx.store.comments = []model.GitHubIssueComment{first, second}

	d, err := fx.svc.Get(context.Background(), fx.as(model.ProjectRoleMember), "PROJ", fx.gh.ID, 12)
	if err != nil {
		t.Fatal(err)
	}
	if d.Issue.ID != issue.ID || d.Repo.ID != fx.gh.ID {
		t.Errorf("detail = %+v", d)
	}
	if len(d.Comments) != 2 || d.Comments[0].ID != first.ID || d.Comments[1].ID != second.ID {
		t.Errorf("comments = %+v, want the store's order", d.Comments)
	}

	fx.store.issue, fx.store.getErr = nil, model.ErrNotFound
	if _, err := fx.svc.Get(context.Background(), fx.adm, "PROJ", fx.gh.ID, 99); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a missing issue: err = %v, want ErrNotFound", err)
	}
}

func TestGitHubIssueService_InvalidState(t *testing.T) {
	fx := newGHIFixture(t)
	f := model.GitHubIssueFilter{State: "merged"}
	for name, call := range map[string]func() error{
		"List":    func() error { _, err := fx.svc.List(context.Background(), fx.adm, "PROJ", f); return err },
		"Summary": func() error { _, err := fx.svc.Summary(context.Background(), fx.adm, "PROJ", f); return err },
	} {
		err := call()
		if !errors.Is(err, model.ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
		if key, _ := model.ErrorKey(err); key != "issue_state_invalid" {
			t.Errorf("%s: error key = %q", name, key)
		}
	}
	if fx.store.called() {
		t.Error("the store was reached")
	}
	for _, state := range []string{"", "open", "closed", "all"} {
		if _, err := fx.svc.List(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{State: state}); err != nil {
			t.Errorf("state %q: %v", state, err)
		}
	}
}

func TestGitHubIssueService_InvalidState_AfterAccess(t *testing.T) {
	fx := newGHIFixture(t)
	_, err := fx.svc.List(context.Background(), fx.nonMember, "PROJ", model.GitHubIssueFilter{State: "bogus"})
	if !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a non-member must learn nothing from validation: err = %v", err)
	}
}

func TestGitHubIssueService_Summary_PendingWithoutRow(t *testing.T) {
	fx := newGHIFixture(t)
	second := model.SourceRepo{ID: uuid.New(), Name: "gamma", Provider: model.SourceRepoProviderGitHub}
	fx.svc = NewGitHubIssueService(GitHubIssueDeps{
		Issues: fx.store, Syncs: fx.syncs,
		Repos:    ghiRepos{repos: []model.SourceRepo{fx.gh, fx.generic, second}},
		Projects: ghiProjects{project: fx.project}, Members: ghiMembers{},
	})
	synced := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	fx.syncs.states = map[uuid.UUID]model.IssueSyncState{
		fx.gh.ID: {Status: model.IssueSyncOK, LastSyncedAt: &synced, CaughtUp: true},
	}
	fx.store.counts = model.GitHubIssueCounts{Open: 4, Closed: 9}

	s, err := fx.svc.Summary(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Counts != (model.GitHubIssueCounts{Open: 4, Closed: 9}) {
		t.Errorf("counts = %+v", s.Counts)
	}
	if len(s.Repositories) != 2 || s.Repositories[0].Repo.ID != fx.gh.ID || s.Repositories[1].Repo.ID != second.ID {
		t.Fatalf("repositories = %+v, want the github repositories in ListByProject's order", s.Repositories)
	}
	if got := s.Repositories[0].Sync; got.Status != model.IssueSyncOK || !got.CaughtUp {
		t.Errorf("first sync = %+v", got)
	}
	if got := s.Repositories[1].Sync.Status; got != model.IssueSyncPending {
		t.Errorf("a repository with no state reports %q, want pending", got)
	}
}

type ghiSettings struct {
	s     model.IssueSyncSettings
	err   error
	calls int
}

func (g *ghiSettings) Effective(context.Context) (model.IssueSyncSettings, error) {
	g.calls++
	return g.s, g.err
}

func TestGitHubIssueService_Summary_SyncEnabled(t *testing.T) {
	fx := newGHIFixture(t)
	settings := &ghiSettings{}
	deps := GitHubIssueDeps{
		Issues: fx.store, Syncs: fx.syncs, Repos: ghiRepos{repos: []model.SourceRepo{fx.gh}},
		Projects: ghiProjects{project: fx.project}, Members: ghiMembers{},
	}
	deps.Settings = settings
	svc := NewGitHubIssueService(deps)
	for _, on := range []bool{true, false} {
		settings.s.Enabled = on
		s, err := svc.Summary(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{})
		if err != nil || s.SyncEnabled != on || len(s.Repositories) != 1 {
			t.Fatalf("enabled=%v: SyncEnabled = %v, repositories %d, err %v", on, s.SyncEnabled, len(s.Repositories), err)
		}
	}

	// Without Settings, sync reads as enabled.
	deps.Settings = nil
	if s, err := NewGitHubIssueService(deps).Summary(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{}); err != nil || !s.SyncEnabled {
		t.Errorf("without settings: SyncEnabled = %v, err %v; want true", s.SyncEnabled, err)
	}

	// A caller the service refuses never reaches the settings.
	settings.calls = 0
	deps.Settings = settings
	if _, err := NewGitHubIssueService(deps).Summary(context.Background(), fx.nonMember, "PROJ", model.GitHubIssueFilter{}); !errors.Is(err, model.ErrNotFound) || settings.calls != 0 {
		t.Errorf("non-member: err = %v, settings read %d times; want ErrNotFound and none", err, settings.calls)
	}
}

func TestGitHubIssueService_Summary_SettingsError(t *testing.T) {
	fx := newGHIFixture(t)
	boom := errors.New("boom")
	svc := NewGitHubIssueService(GitHubIssueDeps{
		Issues: fx.store, Syncs: fx.syncs, Repos: ghiRepos{repos: []model.SourceRepo{fx.gh}},
		Projects: ghiProjects{project: fx.project}, Members: ghiMembers{}, Settings: &ghiSettings{err: boom},
	})
	if _, err := svc.Summary(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{}); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the settings error wrapped", err)
	}
}

func TestGitHubIssueService_Summary_StatesError(t *testing.T) {
	fx := newGHIFixture(t)
	boom := errors.New("boom")
	fx.syncs.statesErr = boom
	if _, err := fx.svc.Summary(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{}); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the states error wrapped", err)
	}
}

func TestGitHubIssueService_ListServesTheCopyWhileSyncFails(t *testing.T) {
	fx := newGHIFixture(t)
	key := "repo_issues_forbidden"
	fx.syncs.states = map[uuid.UUID]model.IssueSyncState{fx.gh.ID: {Status: model.IssueSyncError, ErrorKey: &key}}
	fx.syncs.statesErr = errors.New("states unavailable")
	fx.store.issues = []model.GitHubIssue{{ID: uuid.New(), SourceRepositoryID: fx.gh.ID, Number: 1}}

	list, err := fx.svc.List(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Issues) != 1 {
		t.Errorf("issues = %+v, want the stored copy", list.Issues)
	}
	if fx.syncs.statesCall != 0 {
		t.Error("List must not depend on the sync state")
	}
}

func TestGitHubIssueService_RequestSync_PassesMinAge(t *testing.T) {
	fx := newGHIFixture(t)
	n, err := fx.svc.RequestSync(context.Background(), fx.as(model.ProjectRoleMember), "PROJ")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || !slices.Equal(fx.syncs.reqIDs, []uuid.UUID{fx.gh.ID}) {
		t.Errorf("queued %d for %v, want only the github repository", n, fx.syncs.reqIDs)
	}
	if fx.syncs.reqMinAge != time.Minute {
		t.Errorf("minAge = %v, want a minute", fx.syncs.reqMinAge)
	}
}

func TestGitHubIssueService_RequestSync_NoGitHubRepos(t *testing.T) {
	fx := newGHIFixture(t)
	fx.svc = NewGitHubIssueService(GitHubIssueDeps{
		Issues: fx.store, Syncs: fx.syncs, Repos: ghiRepos{repos: []model.SourceRepo{fx.generic}},
		Projects: ghiProjects{project: fx.project}, Members: ghiMembers{},
	})
	n, err := fx.svc.RequestSync(context.Background(), fx.adm, "PROJ")
	if err != nil || n != 0 {
		t.Errorf("n = %d, err = %v, want 0, nil", n, err)
	}
}

func TestGitHubIssueService_FilterOptions_ScopeAndRepository(t *testing.T) {
	fx := newGHIFixture(t)
	second := model.SourceRepo{ID: uuid.New(), Name: "gamma", Provider: model.SourceRepoProviderGitHub}
	fx.svc.repos = ghiRepos{repos: []model.SourceRepo{fx.gh, fx.generic, second}}
	fx.store.opts = model.GitHubIssueFilterOptions{Labels: []model.GitHubLabel{{Name: "bug", Color: "d73a4a"}}}
	ctx, viewer := context.Background(), fx.as(model.ProjectRoleViewer)

	got, err := fx.svc.FilterOptions(ctx, viewer, "PROJ", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fx.store.optsIDs, []uuid.UUID{fx.gh.ID, second.ID}) {
		t.Errorf("scope = %v, want both github repositories and not the generic one", fx.store.optsIDs)
	}
	if len(got.Labels) != 1 || got.Labels[0].Name != "bug" {
		t.Errorf("options = %+v", got)
	}

	if _, err := fx.svc.FilterOptions(ctx, viewer, "PROJ", &second.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fx.store.optsIDs, []uuid.UUID{second.ID}) {
		t.Errorf("scope = %v, want only the chosen repository", fx.store.optsIDs)
	}

	fx.store.optsCalls = 0
	for name, id := range map[string]uuid.UUID{"generic repository": fx.generic.ID, "unknown repository": uuid.New()} {
		if _, err := fx.svc.FilterOptions(ctx, viewer, "PROJ", &id); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
	if fx.store.optsCalls != 0 {
		t.Error("the store was reached for a repository outside the project")
	}
}

func TestGitHubIssueService_FilterOptions_Access(t *testing.T) {
	ctx := context.Background()
	fx := newGHIFixture(t)
	if _, err := fx.svc.FilterOptions(ctx, fx.as(model.ProjectRoleViewer), "PROJ", nil); err != nil {
		t.Errorf("viewer: %v", err)
	}
	for who, info := range map[string]*model.AuthInfo{
		"customer":   fx.as(model.ProjectRoleCustomer),
		"non-member": fx.nonMember,
	} {
		fx := newGHIFixture(t)
		if _, err := fx.svc.FilterOptions(ctx, info, "PROJ", nil); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", who, err)
		}
		if fx.store.called() {
			t.Errorf("%s reached the store", who)
		}
	}
}

func TestList_FillsWorkAndItems(t *testing.T) {
	fx := newGHIFixture(t)
	linked, bare := uuid.New(), uuid.New()
	fx.store.issues = []model.GitHubIssue{
		{ID: linked, SourceRepositoryID: fx.gh.ID, Number: 2},
		{ID: bare, SourceRepositoryID: fx.gh.ID, Number: 1},
	}
	item := model.GitHubIssueItem{ItemNumber: 7, DisplayID: "PROJ-7", Title: "t", Status: "doing", Category: "in_progress"}
	fx.store.work = map[uuid.UUID]string{linked: model.GitHubIssueWorkInProgress}
	fx.store.items = map[uuid.UUID][]model.GitHubIssueItem{linked: {item}}

	list, err := fx.svc.List(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{Work: "in_progress"})
	if err != nil {
		t.Fatal(err)
	}
	if got := list.Issues[0]; got.Work != model.GitHubIssueWorkInProgress || !slices.Equal(got.Items, []model.GitHubIssueItem{item}) {
		t.Errorf("linked issue: work %q, items %+v", got.Work, got.Items)
	}
	if got := list.Issues[1]; got.Work != model.GitHubIssueWorkNone || len(got.Items) != 0 {
		t.Errorf("an issue missing from the maps: work %q, items %+v", got.Work, got.Items)
	}
	page := []uuid.UUID{linked, bare}
	if len(fx.store.workByCalls) != 1 || len(fx.store.itemsByCalls) != 1 ||
		!slices.Equal(fx.store.workByCalls[0], page) || !slices.Equal(fx.store.itemsByCalls[0], page) {
		t.Errorf("WorkByIssues %v, ItemsByIssues %v; want one call each for the page", fx.store.workByCalls, fx.store.itemsByCalls)
	}
	if !slices.Equal(fx.store.byProjects, []uuid.UUID{fx.project.ID, fx.project.ID}) || fx.store.listScope.ProjectID != fx.project.ID {
		t.Errorf("projects = %v, list scope %v; want the project's ID", fx.store.byProjects, fx.store.listScope.ProjectID)
	}
	if fx.store.listF.Work != "in_progress" {
		t.Errorf("work filter = %q", fx.store.listF.Work)
	}
}

func TestList_WorkInvalid(t *testing.T) {
	fx := newGHIFixture(t)
	f := model.GitHubIssueFilter{Work: "started"}
	for name, call := range map[string]func() error{
		"List":    func() error { _, err := fx.svc.List(context.Background(), fx.adm, "PROJ", f); return err },
		"Summary": func() error { _, err := fx.svc.Summary(context.Background(), fx.adm, "PROJ", f); return err },
	} {
		err := call()
		if !errors.Is(err, model.ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", name, err)
		}
		if key, _ := model.ErrorKey(err); key != "issue_work_invalid" {
			t.Errorf("%s: error key = %q", name, key)
		}
	}
	if fx.store.called() || fx.syncs.statesCall > 0 {
		t.Error("a store was reached")
	}
	for _, work := range []string{"", "none", "todo", "in_progress", "done"} {
		if _, err := fx.svc.List(context.Background(), fx.adm, "PROJ", model.GitHubIssueFilter{Work: work}); err != nil {
			t.Errorf("work %q: %v", work, err)
		}
	}
	if _, err := fx.svc.List(context.Background(), fx.nonMember, "PROJ", f); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a non-member must learn nothing from validation: err = %v", err)
	}
}

func TestSummary_WorkCounts(t *testing.T) {
	fx := newGHIFixture(t)
	fx.store.workCounts = model.GitHubIssueWorkCounts{None: 4, Todo: 3, InProgress: 2, Done: 1}
	f := model.GitHubIssueFilter{State: "closed", Work: "done"}
	s, err := fx.svc.Summary(context.Background(), fx.adm, "PROJ", f)
	if err != nil {
		t.Fatal(err)
	}
	if s.WorkCounts != fx.store.workCounts {
		t.Errorf("work counts = %+v", s.WorkCounts)
	}
	// Each total drops its own filter in the repository, so both get the whole of it.
	if fx.store.workF != f || fx.store.countsF != f {
		t.Errorf("filters: work counts %+v, counts %+v", fx.store.workF, fx.store.countsF)
	}
	for name, scope := range map[string]model.GitHubIssueScope{"counts": fx.store.countsScope, "work counts": fx.store.workScope} {
		if scope.ProjectID != fx.project.ID || !slices.Equal(scope.RepoIDs, []uuid.UUID{fx.gh.ID}) {
			t.Errorf("%s scope = %+v", name, scope)
		}
	}
}

func TestGet_FillsWorkAndItems(t *testing.T) {
	fx := newGHIFixture(t)
	id := uuid.New()
	fx.store.issue = &model.GitHubIssue{ID: id, SourceRepositoryID: fx.gh.ID, Number: 1}
	item := model.GitHubIssueItem{ItemNumber: 3, DisplayID: "PROJ-3"}
	fx.store.work = map[uuid.UUID]string{id: model.GitHubIssueWorkDone}
	fx.store.items = map[uuid.UUID][]model.GitHubIssueItem{id: {item}}

	d, err := fx.svc.Get(context.Background(), fx.as(model.ProjectRoleViewer), "PROJ", fx.gh.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if d.Issue.Work != model.GitHubIssueWorkDone || !slices.Equal(d.Issue.Items, []model.GitHubIssueItem{item}) {
		t.Errorf("work %q, items %+v", d.Issue.Work, d.Issue.Items)
	}
	if !slices.Equal(fx.store.byProjects, []uuid.UUID{fx.project.ID, fx.project.ID}) {
		t.Errorf("projects = %v", fx.store.byProjects)
	}
}
