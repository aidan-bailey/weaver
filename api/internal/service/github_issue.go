package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// issueSyncRequestMinAge is how recently a repository must have been attempted
// for a manual refresh to leave it alone.
const issueSyncRequestMinAge = time.Minute

// GitHubIssueStore reads the copy of GitHub issues (repository.GitHubIssueRepository).
type GitHubIssueStore interface {
	List(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error)
	Counts(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueCounts, error)
	WorkCounts(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueWorkCounts, error)
	WorkByIssues(ctx context.Context, projectID uuid.UUID, issueIDs []uuid.UUID) (map[uuid.UUID]string, error)
	ItemsByIssues(ctx context.Context, projectID uuid.UUID, issueIDs []uuid.UUID) (map[uuid.UUID][]model.GitHubIssueItem, error)
	GetByRepoAndNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error)
	ListComments(ctx context.Context, issueID uuid.UUID) ([]model.GitHubIssueComment, error)
	FilterOptions(ctx context.Context, repoIDs []uuid.UUID) (model.GitHubIssueFilterOptions, error)
}

// GitHubIssueSyncStates reads repositories' issue sync state and queues syncs
// (repository.GitHubIssueSyncRepository). States answers pending for any
// repository ID it is given, so callers pass only GitHub repositories.
type GitHubIssueSyncStates interface {
	States(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]model.IssueSyncState, error)
	RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error)
}

// GitHubIssueProjectRepos lists a project's repositories
// (repository.ProjectSourceRepoRepository).
type GitHubIssueProjectRepos interface {
	ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error)
}

// GitHubIssueSettings reads whether issue sync is on
// (IssueSyncSettingsReader).
type GitHubIssueSettings interface {
	Effective(ctx context.Context) (model.IssueSyncSettings, error)
}

// GitHubIssueDeps groups GitHubIssueService's dependencies.
type GitHubIssueDeps struct {
	Issues   GitHubIssueStore
	Syncs    GitHubIssueSyncStates
	Repos    GitHubIssueProjectRepos
	Projects SourceRepoProjectLookup
	Members  SourceRepoProjectMembers
	Settings GitHubIssueSettings // nil reads as issue sync on
}

// GitHubIssueService serves a project the copy of the GitHub issues of its
// GitHub repositories. Anyone who can see the project, customers excepted,
// can read it and ask for a refresh.
type GitHubIssueService struct {
	issues   GitHubIssueStore
	syncs    GitHubIssueSyncStates
	repos    GitHubIssueProjectRepos
	projects SourceRepoProjectLookup
	members  SourceRepoProjectMembers
	settings GitHubIssueSettings
}

// NewGitHubIssueService creates a GitHubIssueService.
func NewGitHubIssueService(d GitHubIssueDeps) *GitHubIssueService {
	return &GitHubIssueService{
		issues:   d.Issues,
		syncs:    d.Syncs,
		repos:    d.Repos,
		projects: d.Projects,
		members:  d.Members,
		settings: d.Settings,
	}
}

// GitHubIssueList is one page of a project's issues.
type GitHubIssueList struct {
	Issues  []model.GitHubIssue
	Repos   map[uuid.UUID]model.SourceRepo // the project's GitHub repositories, by ID
	HasMore bool
}

// GitHubIssueRepoSync is a repository with its issue sync state.
type GitHubIssueRepoSync struct {
	Repo model.SourceRepo
	Sync model.IssueSyncState
}

// GitHubIssueSummary is the totals for a filter and every repository's sync.
// SyncEnabled is false when an administrator has switched issue sync off: the
// copy is then a frozen snapshot, and the states are as the last sync left them.
type GitHubIssueSummary struct {
	SyncEnabled  bool
	Counts       model.GitHubIssueCounts     // by state, for the other filters
	WorkCounts   model.GitHubIssueWorkCounts // by work, for the other filters
	Repositories []GitHubIssueRepoSync       // in ListByProject's order
}

// GitHubIssueDetail is an issue with its repository and thread.
type GitHubIssueDetail struct {
	Issue    model.GitHubIssue
	Repo     model.SourceRepo
	Comments []model.GitHubIssueComment
}

// issueReaderRoles are the project roles that may read the issue copy.
// Customers are left out: they see their own tickets through the portal.
var issueReaderRoles = []string{
	model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleViewer,
}

// project resolves the project and checks the caller may read its issues.
// A system admin may; otherwise the caller must be a member with a reader
// role. A non-member and a customer both get model.ErrNotFound, so the
// project's existence is not revealed.
func (s *GitHubIssueService) project(ctx context.Context, info *model.AuthInfo, projectKey string) (*model.Project, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("resolving project: %w", err)
	}
	if info.GlobalRole == model.RoleAdmin {
		return project, nil
	}
	member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("checking project membership: %w", err)
	}
	if !hasRole(member.Role, issueReaderRoles) {
		return nil, model.ErrNotFound
	}
	return project, nil
}

// scope returns the project's GitHub repositories in ListByProject's order.
func (s *GitHubIssueService) scope(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error) {
	all, err := s.repos.ListByProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing project repositories: %w", err)
	}
	var out []model.SourceRepo
	for _, r := range all {
		if r.Provider == model.SourceRepoProviderGitHub {
			out = append(out, r)
		}
	}
	return out, nil
}

func repoIDsOf(repos []model.SourceRepo) []uuid.UUID {
	ids := make([]uuid.UUID, len(repos))
	for i, r := range repos {
		ids[i] = r.ID
	}
	return ids
}

// filtered checks the access, the filter and the repository it names, and
// returns the project's GitHub repositories and the scope to query.
func (s *GitHubIssueService) filtered(ctx context.Context, info *model.AuthInfo, projectKey string, f model.GitHubIssueFilter) ([]model.SourceRepo, model.GitHubIssueScope, error) {
	var scope model.GitHubIssueScope
	project, err := s.project(ctx, info, projectKey)
	if err != nil {
		return nil, scope, err
	}
	switch f.State {
	case "", model.GitHubIssueStateOpen, model.GitHubIssueStateClosed, model.GitHubIssueStateAll:
	default:
		return nil, scope, model.NewKeyedError(model.ErrValidation, "issue_state_invalid", "state must be open, closed or all", nil)
	}
	if f.Work != "" && !model.ValidGitHubIssueWork(f.Work) {
		return nil, scope, model.NewKeyedError(model.ErrValidation, "issue_work_invalid", "work must be none, todo, in_progress or done", nil)
	}
	repos, err := s.scope(ctx, project.ID)
	if err != nil {
		return nil, scope, err
	}
	if f.RepositoryID != nil && !containsRepo(repos, *f.RepositoryID) {
		return nil, scope, model.ErrNotFound
	}
	return repos, model.GitHubIssueScope{ProjectID: project.ID, RepoIDs: repoIDsOf(repos)}, nil
}

// fillWork sets on each issue how far the project's linked items are with it,
// and those items.
func (s *GitHubIssueService) fillWork(ctx context.Context, projectID uuid.UUID, issues []model.GitHubIssue) error {
	ids := make([]uuid.UUID, len(issues))
	for i := range issues {
		ids[i] = issues[i].ID
	}
	work, err := s.issues.WorkByIssues(ctx, projectID, ids)
	if err != nil {
		return fmt.Errorf("reading github issue work: %w", err)
	}
	items, err := s.issues.ItemsByIssues(ctx, projectID, ids)
	if err != nil {
		return fmt.Errorf("listing github issue items: %w", err)
	}
	for i := range issues {
		issues[i].Work = work[issues[i].ID]
		if issues[i].Work == "" {
			issues[i].Work = model.GitHubIssueWorkNone
		}
		issues[i].Items = items[issues[i].ID]
	}
	return nil
}

func containsRepo(repos []model.SourceRepo, id uuid.UUID) bool {
	for _, r := range repos {
		if r.ID == id {
			return true
		}
	}
	return false
}

// List returns one page of the project's issues. It reads only the stored
// copy, so it answers while a sync fails.
func (s *GitHubIssueService) List(ctx context.Context, info *model.AuthInfo, projectKey string, f model.GitHubIssueFilter) (*GitHubIssueList, error) {
	repos, scope, err := s.filtered(ctx, info, projectKey, f)
	if err != nil {
		return nil, err
	}
	issues, hasMore, err := s.issues.List(ctx, scope, f)
	if err != nil {
		return nil, fmt.Errorf("listing github issues: %w", err)
	}
	if err := s.fillWork(ctx, scope.ProjectID, issues); err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]model.SourceRepo, len(repos))
	for _, r := range repos {
		byID[r.ID] = r
	}
	return &GitHubIssueList{Issues: issues, Repos: byID, HasMore: hasMore}, nil
}

// Summary returns the totals by state and by work for the filters and each
// GitHub repository's sync state. A repository without a state is pending.
func (s *GitHubIssueService) Summary(ctx context.Context, info *model.AuthInfo, projectKey string, f model.GitHubIssueFilter) (*GitHubIssueSummary, error) {
	repos, scope, err := s.filtered(ctx, info, projectKey, f)
	if err != nil {
		return nil, err
	}
	syncEnabled := true
	if s.settings != nil {
		cfg, err := s.settings.Effective(ctx)
		if err != nil {
			return nil, fmt.Errorf("reading issue sync settings: %w", err)
		}
		syncEnabled = cfg.Enabled
	}
	counts, err := s.issues.Counts(ctx, scope, f)
	if err != nil {
		return nil, fmt.Errorf("counting github issues: %w", err)
	}
	workCounts, err := s.issues.WorkCounts(ctx, scope, f)
	if err != nil {
		return nil, fmt.Errorf("counting github issues by work: %w", err)
	}
	summary := &GitHubIssueSummary{SyncEnabled: syncEnabled, Counts: counts, WorkCounts: workCounts,
		Repositories: make([]GitHubIssueRepoSync, 0, len(repos))}
	if len(repos) == 0 {
		return summary, nil
	}
	states, err := s.syncs.States(ctx, scope.RepoIDs)
	if err != nil {
		return nil, fmt.Errorf("reading issue sync states: %w", err)
	}
	for _, r := range repos {
		st, ok := states[r.ID]
		if !ok {
			st = model.IssueSyncState{Status: model.IssueSyncPending}
		}
		summary.Repositories = append(summary.Repositories, GitHubIssueRepoSync{Repo: r, Sync: st})
	}
	return summary, nil
}

// FilterOptions returns the labels and assignees the project's issues carry,
// for the repository named or, when repositoryID is nil, all the project's
// GitHub repositories. A repository outside them is model.ErrNotFound before
// the store is reached.
func (s *GitHubIssueService) FilterOptions(ctx context.Context, info *model.AuthInfo, projectKey string, repositoryID *uuid.UUID) (*model.GitHubIssueFilterOptions, error) {
	project, err := s.project(ctx, info, projectKey)
	if err != nil {
		return nil, err
	}
	repos, err := s.scope(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	ids := repoIDsOf(repos)
	if repositoryID != nil {
		if !containsRepo(repos, *repositoryID) {
			return nil, model.ErrNotFound
		}
		ids = []uuid.UUID{*repositoryID}
	}
	opts, err := s.issues.FilterOptions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("listing github issue filter options: %w", err)
	}
	return &opts, nil
}

// Get returns an issue and its thread. A repository outside the project's
// GitHub repositories is model.ErrNotFound before any issue is looked up.
func (s *GitHubIssueService) Get(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) (*GitHubIssueDetail, error) {
	project, err := s.project(ctx, info, projectKey)
	if err != nil {
		return nil, err
	}
	repos, err := s.scope(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	var repo *model.SourceRepo
	for i := range repos {
		if repos[i].ID == repoID {
			repo = &repos[i]
		}
	}
	if repo == nil {
		return nil, model.ErrNotFound
	}
	issue, err := s.issues.GetByRepoAndNumber(ctx, repoID, number)
	if err != nil {
		return nil, fmt.Errorf("getting github issue: %w", err)
	}
	comments, err := s.issues.ListComments(ctx, issue.ID)
	if err != nil {
		return nil, fmt.Errorf("listing github issue comments: %w", err)
	}
	filled := []model.GitHubIssue{*issue}
	if err := s.fillWork(ctx, project.ID, filled); err != nil {
		return nil, err
	}
	return &GitHubIssueDetail{Issue: filled[0], Repo: *repo, Comments: comments}, nil
}

// RequestSync asks for a fresh sync of the project's GitHub repositories and
// returns how many were queued; one attempted within issueSyncRequestMinAge
// is left alone.
func (s *GitHubIssueService) RequestSync(ctx context.Context, info *model.AuthInfo, projectKey string) (int64, error) {
	project, err := s.project(ctx, info, projectKey)
	if err != nil {
		return 0, err
	}
	repos, err := s.scope(ctx, project.ID)
	if err != nil {
		return 0, err
	}
	n, err := s.syncs.RequestSync(ctx, repoIDsOf(repos), issueSyncRequestMinAge)
	if err != nil {
		return 0, fmt.Errorf("requesting issue sync: %w", err)
	}
	return n, nil
}
