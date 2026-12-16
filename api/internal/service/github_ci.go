package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ciSyncRequestMinAge is how recently a repository must have been attempted
// for a manual refresh to leave it alone.
const ciSyncRequestMinAge = 10 * time.Second

// ciScopeResolver resolves the projects a caller may see (ProjectService).
type ciScopeResolver interface {
	ResolveScope(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery) (*model.ProjectScope, error)
}

// ciRunStore reads the copy of GitHub Actions runs (repository.GitHubCIRepository).
type ciRunStore interface {
	ScopeRepos(ctx context.Context, projectIDs []uuid.UUID) ([]model.CIRepo, error)
	List(ctx context.Context, repoIDs []uuid.UUID, f model.GitHubCIRunFilter) ([]model.GitHubCIRun, string, error)
	Gate(ctx context.Context, repos []model.CIRepo, active map[uuid.UUID][]int64) (map[uuid.UUID][]model.GitHubCIRun, error)
	ActiveWorkflows(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID][]int64, error)
	Get(ctx context.Context, repoID uuid.UUID, runID int64) (*model.GitHubCIRun, error)
	ListJobs(ctx context.Context, ciRunID uuid.UUID) ([]model.GitHubCIJob, error)
}

// ciSyncStates reads repositories' CI sync state and queues syncs
// (repository.GitHubCISyncRepository). States has no entry for a repository
// that was never synced.
type ciSyncStates interface {
	States(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]model.CISyncState, error)
	RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error)
}

// ciSettings reads whether CI sync is on (CISyncSettingsReader).
type ciSettings interface {
	Effective(ctx context.Context) (model.CISyncSettings, error)
}

// GitHubCIDeps groups GitHubCIService's dependencies.
type GitHubCIDeps struct {
	Projects ciScopeResolver
	Runs     ciRunStore
	Syncs    ciSyncStates
	Settings ciSettings
}

// GitHubCIService serves the copy of the GitHub Actions runs of the GitHub
// repositories the caller's projects use. The caller's project scope decides
// what they see: it holds no customer's memberships, so a customer-only user
// sees nothing.
type GitHubCIService struct {
	projects ciScopeResolver
	runs     ciRunStore
	syncs    ciSyncStates
	settings ciSettings
}

// NewGitHubCIService creates a GitHubCIService.
func NewGitHubCIService(d GitHubCIDeps) *GitHubCIService {
	return &GitHubCIService{projects: d.Projects, runs: d.Runs, syncs: d.Syncs, settings: d.Settings}
}

// CIRunRow is a run with the repository it belongs to.
type CIRunRow struct {
	Run  model.GitHubCIRun
	Repo model.CIRepo
}

// CIRunList is one page of runs; Cursor is "" when no page follows.
type CIRunList struct {
	Runs   []CIRunRow
	Cursor string
}

// CISummaryRepo is a repository with its sync state and its gate.
type CISummaryRepo struct {
	Repo model.CIRepo
	Sync model.CISyncState
	Gate []model.GitHubCIRun
}

// CISummary is every repository in scope with its sync state and gate, in
// name order. SyncEnabled is false when an administrator has switched CI sync
// off: the copy is then a frozen snapshot.
type CISummary struct {
	Repositories []CISummaryRepo
	SyncEnabled  bool
}

// CIRunDetail is a run with its jobs.
type CIRunDetail struct {
	CIRunRow
	Jobs []model.GitHubCIJob
}

// scopeRepos resolves the caller's scope, narrowed by q, once and returns the
// repositories its projects use. An empty scope reads no repository.
func (s *GitHubCIService) scopeRepos(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery) ([]model.CIRepo, error) {
	scope, err := s.projects.ResolveScope(ctx, info, q)
	if err != nil {
		return nil, fmt.Errorf("resolving CI scope: %w", err)
	}
	ids := scope.IDs()
	if len(ids) == 0 {
		return []model.CIRepo{}, nil
	}
	repos, err := s.runs.ScopeRepos(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("listing CI repositories: %w", err)
	}
	return repos, nil
}

func ciRepoIDs(repos []model.CIRepo) []uuid.UUID {
	ids := make([]uuid.UUID, len(repos))
	for i := range repos {
		ids[i] = repos[i].Repo.ID
	}
	return ids
}

// onlyCIRepo returns the repository with ID id among repos.
func onlyCIRepo(repos []model.CIRepo, id uuid.UUID) ([]model.CIRepo, bool) {
	for i := range repos {
		if repos[i].Repo.ID == id {
			return repos[i : i+1], true
		}
	}
	return nil, false
}

// List returns a page of the runs of the repositories in the caller's scope,
// narrowed by q and f. A repository outside the scope makes the list empty.
func (s *GitHubCIService) List(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery, f model.GitHubCIRunFilter) (*CIRunList, error) {
	repos, err := s.scopeRepos(ctx, info, q)
	if err != nil {
		return nil, err
	}
	if f.RepositoryID != nil {
		repos, _ = onlyCIRepo(repos, *f.RepositoryID)
	}
	out := &CIRunList{Runs: []CIRunRow{}}
	if len(repos) == 0 {
		return out, nil
	}
	runs, next, err := s.runs.List(ctx, ciRepoIDs(repos), f)
	if err != nil {
		return nil, fmt.Errorf("listing CI runs: %w", err)
	}
	byID := make(map[uuid.UUID]model.CIRepo, len(repos))
	for _, r := range repos {
		byID[r.Repo.ID] = r
	}
	for _, run := range runs {
		out.Runs = append(out.Runs, CIRunRow{Run: run, Repo: byID[run.RepositoryID]})
	}
	out.Cursor = next
	return out, nil
}

// Summary returns each repository in scope with its sync state and gate, in
// name order. repositoryID narrows it to one repository; one outside the
// scope is model.ErrNotFound. States, active workflows and gates are read
// once for the whole set.
func (s *GitHubCIService) Summary(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery, repositoryID *uuid.UUID) (*CISummary, error) {
	repos, err := s.scopeRepos(ctx, info, q)
	if err != nil {
		return nil, err
	}
	if repositoryID != nil {
		var ok bool
		if repos, ok = onlyCIRepo(repos, *repositoryID); !ok {
			return nil, model.ErrNotFound
		}
	}
	settings, err := s.settings.Effective(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading CI sync settings: %w", err)
	}
	out := &CISummary{Repositories: []CISummaryRepo{}, SyncEnabled: settings.Enabled}
	if len(repos) == 0 {
		return out, nil
	}
	ids := ciRepoIDs(repos)
	states, err := s.syncs.States(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("reading CI sync states: %w", err)
	}
	active, err := s.runs.ActiveWorkflows(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("reading CI active workflows: %w", err)
	}
	gates, err := s.runs.Gate(ctx, repos, active)
	if err != nil {
		return nil, fmt.Errorf("reading CI gates: %w", err)
	}
	for _, r := range repos {
		st, ok := states[r.Repo.ID]
		if !ok {
			st = model.CISyncState{Status: model.CISyncPending}
		}
		gate := gates[r.Repo.ID]
		if gate == nil {
			gate = []model.GitHubCIRun{}
		}
		out.Repositories = append(out.Repositories, CISummaryRepo{Repo: r, Sync: st, Gate: gate})
	}
	return out, nil
}

// Get returns one run with its jobs. The caller's whole scope decides: a
// repository outside it and an unknown run are both model.ErrNotFound.
func (s *GitHubCIService) Get(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, runID int64) (*CIRunDetail, error) {
	repos, err := s.scopeRepos(ctx, info, model.ScopeQuery{})
	if err != nil {
		return nil, err
	}
	one, ok := onlyCIRepo(repos, repoID)
	if !ok {
		return nil, model.ErrNotFound
	}
	run, err := s.runs.Get(ctx, repoID, runID)
	if err != nil {
		return nil, fmt.Errorf("getting CI run: %w", err)
	}
	jobs, err := s.runs.ListJobs(ctx, run.ID)
	if err != nil {
		return nil, fmt.Errorf("listing CI jobs: %w", err)
	}
	return &CIRunDetail{CIRunRow: CIRunRow{Run: *run, Repo: one[0]}, Jobs: jobs}, nil
}

// RequestSync asks for a sync of every repository in scope, leaving alone one
// attempted under ciSyncRequestMinAge ago, and returns how many it queued. It
// queues nothing while an administrator has CI sync switched off: no worker
// would claim the repositories, and marking them due would leave them due the
// moment sync is switched back on.
func (s *GitHubCIService) RequestSync(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery) (int64, error) {
	repos, err := s.scopeRepos(ctx, info, q)
	if err != nil {
		return 0, err
	}
	if len(repos) == 0 {
		return 0, nil
	}
	settings, err := s.settings.Effective(ctx)
	if err != nil {
		return 0, fmt.Errorf("reading CI sync settings: %w", err)
	}
	if !settings.Enabled {
		return 0, nil
	}
	n, err := s.syncs.RequestSync(ctx, ciRepoIDs(repos), ciSyncRequestMinAge)
	if err != nil {
		return 0, fmt.Errorf("requesting CI sync: %w", err)
	}
	return n, nil
}
