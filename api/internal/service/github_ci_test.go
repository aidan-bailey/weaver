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

type gciScope struct {
	scope *model.ProjectScope
	err   error
	calls []model.ScopeQuery
}

func (s *gciScope) ResolveScope(_ context.Context, _ *model.AuthInfo, q model.ScopeQuery) (*model.ProjectScope, error) {
	s.calls = append(s.calls, q)
	return s.scope, s.err
}

type gciRuns struct {
	repos      []model.CIRepo // in name order, as the real query returns them
	runs       []model.GitHubCIRun
	jobs       []model.GitHubCIJob
	next       string
	active     map[uuid.UUID][]int64
	gate       map[uuid.UUID][]model.GitHubCIRun
	scopeCalls [][]uuid.UUID
	listIDs    [][]uuid.UUID
	listF      []model.GitHubCIRunFilter
	gateCalls  int
	gateRepos  []model.CIRepo
	gateActive map[uuid.UUID][]int64
	activeCall int
	getCalls   int
}

func (r *gciRuns) ScopeRepos(_ context.Context, ids []uuid.UUID) ([]model.CIRepo, error) {
	r.scopeCalls = append(r.scopeCalls, ids)
	return r.repos, nil
}

func (r *gciRuns) List(_ context.Context, ids []uuid.UUID, f model.GitHubCIRunFilter) ([]model.GitHubCIRun, string, error) {
	r.listIDs = append(r.listIDs, ids)
	r.listF = append(r.listF, f)
	return r.runs, r.next, nil
}

func (r *gciRuns) Gate(_ context.Context, repos []model.CIRepo, active map[uuid.UUID][]int64) (map[uuid.UUID][]model.GitHubCIRun, error) {
	r.gateCalls++
	r.gateRepos, r.gateActive = repos, active
	return r.gate, nil
}

func (r *gciRuns) ActiveWorkflows(context.Context, []uuid.UUID) (map[uuid.UUID][]int64, error) {
	r.activeCall++
	return r.active, nil
}

func (r *gciRuns) Get(_ context.Context, repoID uuid.UUID, runID int64) (*model.GitHubCIRun, error) {
	r.getCalls++
	for i := range r.runs {
		if r.runs[i].RepositoryID == repoID && r.runs[i].RunID == runID {
			return &r.runs[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *gciRuns) ListJobs(context.Context, uuid.UUID) ([]model.GitHubCIJob, error) {
	return r.jobs, nil
}

type gciSyncs struct {
	states      map[uuid.UUID]model.CISyncState
	stateCalls  int
	requested   []uuid.UUID
	minAge      time.Duration
	requestCall int
}

func (s *gciSyncs) States(context.Context, []uuid.UUID) (map[uuid.UUID]model.CISyncState, error) {
	s.stateCalls++
	return s.states, nil
}

func (s *gciSyncs) RequestSync(_ context.Context, ids []uuid.UUID, minAge time.Duration) (int64, error) {
	s.requestCall++
	s.requested, s.minAge = ids, minAge
	return int64(len(ids)), nil
}

type gciSettings struct {
	s   model.CISyncSettings
	err error
}

func (g *gciSettings) Effective(context.Context) (model.CISyncSettings, error) { return g.s, g.err }

type gciEnv struct {
	svc      *GitHubCIService
	scope    *gciScope
	runs     *gciRuns
	syncs    *gciSyncs
	settings *gciSettings
	projects []uuid.UUID
	repos    []model.CIRepo
}

func newGCIEnv(nRepos int) *gciEnv {
	e := &gciEnv{
		scope:    &gciScope{},
		runs:     &gciRuns{},
		syncs:    &gciSyncs{states: map[uuid.UUID]model.CISyncState{}},
		settings: &gciSettings{s: model.CISyncSettings{Enabled: true}},
	}
	for range 2 {
		e.projects = append(e.projects, uuid.New())
	}
	scope := &model.ProjectScope{}
	for _, id := range e.projects {
		scope.Projects = append(scope.Projects, model.ScopedProject{ProjectID: id})
	}
	e.scope.scope = scope
	for i := range nRepos {
		e.repos = append(e.repos, model.CIRepo{Repo: model.SourceRepo{ID: uuid.New(), Name: string(rune('a' + i))}})
	}
	e.runs.repos = e.repos
	e.svc = NewGitHubCIService(GitHubCIDeps{Projects: e.scope, Runs: e.runs, Syncs: e.syncs, Settings: e.settings})
	return e
}

func gciInfo() *model.AuthInfo {
	return &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
}

func TestGitHubCIService_List_ResolvesScopeOnceAndLabelsRows(t *testing.T) {
	e := newGCIEnv(2)
	e.runs.runs = []model.GitHubCIRun{
		{ID: uuid.New(), RepositoryID: e.repos[1].Repo.ID, RunID: 2},
		{ID: uuid.New(), RepositoryID: e.repos[0].Repo.ID, RunID: 1},
	}
	e.runs.next = "next-cursor"
	q := model.ScopeQuery{Namespaces: []string{"acme"}, Projects: []string{"P"}}

	got, err := e.svc.List(context.Background(), gciInfo(), q, model.GitHubCIRunFilter{Branch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.scope.calls) != 1 || !slices.Equal(e.scope.calls[0].Namespaces, q.Namespaces) || !slices.Equal(e.scope.calls[0].Projects, q.Projects) {
		t.Errorf("scope calls = %+v, want one with %+v", e.scope.calls, q)
	}
	if len(e.runs.scopeCalls) != 1 || !slices.Equal(e.runs.scopeCalls[0], e.projects) {
		t.Errorf("ScopeRepos got %v, want the scope's project IDs %v", e.runs.scopeCalls, e.projects)
	}
	if len(got.Runs) != 2 || got.Runs[0].Repo.Repo.ID != e.repos[1].Repo.ID || got.Runs[1].Repo.Repo.ID != e.repos[0].Repo.ID {
		t.Errorf("rows are not labelled with their repositories in order: %+v", got.Runs)
	}
	if got.Cursor != "next-cursor" {
		t.Errorf("cursor = %q", got.Cursor)
	}
	if e.runs.listF[0].Branch != "main" {
		t.Errorf("filter did not reach List: %+v", e.runs.listF[0])
	}
}

func TestGitHubCIService_List_RepositoryOutsideScopeIsEmpty(t *testing.T) {
	e := newGCIEnv(1)
	other := uuid.New()
	got, err := e.svc.List(context.Background(), gciInfo(), model.ScopeQuery{}, model.GitHubCIRunFilter{RepositoryID: &other})
	if err != nil {
		t.Fatal(err)
	}
	if got.Runs == nil || len(got.Runs) != 0 || got.Cursor != "" {
		t.Errorf("got %+v, want an empty non-nil list", got)
	}
	if len(e.runs.listIDs) != 0 {
		t.Error("List ran for a repository outside the scope")
	}
}

func TestGitHubCIService_List_RepositoryInScopeNarrows(t *testing.T) {
	e := newGCIEnv(3)
	want := e.repos[1].Repo.ID
	if _, err := e.svc.List(context.Background(), gciInfo(), model.ScopeQuery{}, model.GitHubCIRunFilter{RepositoryID: &want}); err != nil {
		t.Fatal(err)
	}
	if len(e.runs.listIDs) != 1 || !slices.Equal(e.runs.listIDs[0], []uuid.UUID{want}) {
		t.Errorf("List repository IDs = %v, want just %v", e.runs.listIDs, want)
	}
}

func TestGitHubCIService_EmptyScopeQueriesNothing(t *testing.T) {
	e := newGCIEnv(2)
	e.scope.scope = &model.ProjectScope{}
	ctx := context.Background()

	list, err := e.svc.List(ctx, gciInfo(), model.ScopeQuery{}, model.GitHubCIRunFilter{})
	if err != nil || list.Runs == nil || len(list.Runs) != 0 {
		t.Fatalf("List = %+v, %v; want an empty non-nil list", list, err)
	}
	n, err := e.svc.RequestSync(ctx, gciInfo(), model.ScopeQuery{})
	if err != nil || n != 0 {
		t.Fatalf("RequestSync = %d, %v; want 0", n, err)
	}
	if _, err := e.svc.Get(ctx, gciInfo(), e.repos[0].Repo.ID, 1); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("Get = %v, want ErrNotFound", err)
	}
	if len(e.runs.scopeCalls) != 0 || len(e.runs.listIDs) != 0 || e.syncs.requestCall != 0 {
		t.Errorf("an empty scope still queried: scope repos %d, list %d, request %d",
			len(e.runs.scopeCalls), len(e.runs.listIDs), e.syncs.requestCall)
	}
}

func TestGitHubCIService_List_ScopeError(t *testing.T) {
	e := newGCIEnv(1)
	boom := errors.New("boom")
	e.scope.err = boom
	if _, err := e.svc.List(context.Background(), gciInfo(), model.ScopeQuery{}, model.GitHubCIRunFilter{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the scope error", err)
	}
}

func TestGitHubCIService_Summary_OneCallEachForTheWholeSet(t *testing.T) {
	e := newGCIEnv(3)
	e.syncs.states[e.repos[0].Repo.ID] = model.CISyncState{Status: model.CISyncOK, CaughtUp: true}
	e.runs.active = map[uuid.UUID][]int64{e.repos[1].Repo.ID: {7}}
	gateRun := model.GitHubCIRun{ID: uuid.New(), RepositoryID: e.repos[0].Repo.ID}
	e.runs.gate = map[uuid.UUID][]model.GitHubCIRun{e.repos[0].Repo.ID: {gateRun}}

	got, err := e.svc.Summary(context.Background(), gciInfo(), model.ScopeQuery{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e.syncs.stateCalls != 1 || e.runs.activeCall != 1 || e.runs.gateCalls != 1 {
		t.Errorf("calls: states %d, active %d, gate %d; want one each", e.syncs.stateCalls, e.runs.activeCall, e.runs.gateCalls)
	}
	if len(e.scope.calls) != 1 {
		t.Errorf("scope resolved %d times", len(e.scope.calls))
	}
	if len(e.runs.gateRepos) != 3 || e.runs.gateActive[e.repos[1].Repo.ID][0] != 7 {
		t.Errorf("Gate got %d repositories and active %v", len(e.runs.gateRepos), e.runs.gateActive)
	}
	if !got.SyncEnabled || len(got.Repositories) != 3 {
		t.Fatalf("summary = %+v", got)
	}
	for i, r := range got.Repositories {
		if r.Repo.Repo.ID != e.repos[i].Repo.ID {
			t.Errorf("repository %d out of order", i)
		}
	}
	if got.Repositories[0].Sync.Status != model.CISyncOK || len(got.Repositories[0].Gate) != 1 {
		t.Errorf("first repository = %+v", got.Repositories[0])
	}
	if s := got.Repositories[2].Sync; s.Status != model.CISyncPending {
		t.Errorf("a repository with no sync row reads %q, want pending", s.Status)
	}
	if g := got.Repositories[2].Gate; g == nil || len(g) != 0 {
		t.Errorf("a repository without a gate reads %v, want an empty non-nil slice", g)
	}
}

func TestGitHubCIService_Summary_SyncDisabled(t *testing.T) {
	e := newGCIEnv(1)
	e.settings.s.Enabled = false
	got, err := e.svc.Summary(context.Background(), gciInfo(), model.ScopeQuery{}, nil)
	if err != nil || got.SyncEnabled {
		t.Fatalf("summary = %+v, %v; want sync_enabled false", got, err)
	}
}

func TestGitHubCIService_Summary_RepositoryNarrowsOrIs404(t *testing.T) {
	e := newGCIEnv(3)
	one := e.repos[2].Repo.ID
	got, err := e.svc.Summary(context.Background(), gciInfo(), model.ScopeQuery{}, &one)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Repositories) != 1 || got.Repositories[0].Repo.Repo.ID != one || len(e.runs.gateRepos) != 1 {
		t.Errorf("summary = %+v, gate repositories %d", got, len(e.runs.gateRepos))
	}
	other := uuid.New()
	if _, err := e.svc.Summary(context.Background(), gciInfo(), model.ScopeQuery{}, &other); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound for a repository outside the scope", err)
	}
}

func TestGitHubCIService_Summary_SettingsErrorIsReturned(t *testing.T) {
	e := newGCIEnv(1)
	boom := errors.New("settings down")
	e.settings.err = boom
	if _, err := e.svc.Summary(context.Background(), gciInfo(), model.ScopeQuery{}, nil); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the settings error", err)
	}
}

func TestGitHubCIService_Get_ResolvesTheUnnarrowedScope(t *testing.T) {
	e := newGCIEnv(2)
	repo := e.repos[1].Repo.ID
	run := model.GitHubCIRun{ID: uuid.New(), RepositoryID: repo, RunID: 41234567890}
	e.runs.runs = []model.GitHubCIRun{run}
	e.runs.jobs = []model.GitHubCIJob{{JobID: 9, Name: "build"}}

	got, err := e.svc.Get(context.Background(), gciInfo(), repo, 41234567890)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.scope.calls) != 1 || len(e.scope.calls[0].Namespaces) != 0 || len(e.scope.calls[0].Projects) != 0 {
		t.Errorf("scope calls = %+v, want one with no narrowing", e.scope.calls)
	}
	if got.Run.ID != run.ID || got.Repo.Repo.ID != repo || len(got.Jobs) != 1 || got.Jobs[0].JobID != 9 {
		t.Errorf("detail = %+v", got)
	}
}

func TestGitHubCIService_Get_OutsideScopeAndUnknownAreBothNotFound(t *testing.T) {
	e := newGCIEnv(1)
	ctx := context.Background()
	if _, err := e.svc.Get(ctx, gciInfo(), uuid.New(), 1); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("outside scope: %v", err)
	}
	if e.runs.getCalls != 0 {
		t.Error("a repository outside the scope reached the run query")
	}
	if _, err := e.svc.Get(ctx, gciInfo(), e.repos[0].Repo.ID, 1); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown run: %v", err)
	}
}

func TestGitHubCIService_RequestSync_PassesScopeReposAndMinAge(t *testing.T) {
	e := newGCIEnv(3)
	n, err := e.svc.RequestSync(context.Background(), gciInfo(), model.ScopeQuery{Projects: []string{"P"}})
	if err != nil || n != 3 {
		t.Fatalf("RequestSync = %d, %v", n, err)
	}
	if len(e.syncs.requested) != 3 || e.syncs.minAge != 10*time.Second {
		t.Errorf("requested %v with min age %v", e.syncs.requested, e.syncs.minAge)
	}
	if len(e.scope.calls) != 1 || !slices.Equal(e.scope.calls[0].Projects, []string{"P"}) {
		t.Errorf("scope calls = %+v", e.scope.calls)
	}
}

func TestGitHubCIService_RequestSync_OffQueuesNothing(t *testing.T) {
	e := newGCIEnv(3)
	e.settings.s.Enabled = false
	n, err := e.svc.RequestSync(context.Background(), gciInfo(), model.ScopeQuery{})
	if err != nil || n != 0 {
		t.Fatalf("RequestSync = %d, %v; want 0, nil", n, err)
	}
	if e.syncs.requestCall != 0 {
		t.Errorf("RequestSync reached the repository %d times while CI sync is off", e.syncs.requestCall)
	}
}

func TestGitHubCIService_RequestSync_SettingsErrorIsReturned(t *testing.T) {
	e := newGCIEnv(1)
	boom := errors.New("settings down")
	e.settings.err = boom
	if _, err := e.svc.RequestSync(context.Background(), gciInfo(), model.ScopeQuery{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the settings error", err)
	}
	if e.syncs.requestCall != 0 {
		t.Errorf("RequestSync reached the repository %d times after a settings error", e.syncs.requestCall)
	}
}
