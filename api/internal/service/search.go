package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// SearchEmbeddingRepository is the minimal interface for semantic search operations.
type SearchEmbeddingRepository interface {
	SearchByVector(ctx context.Context, vector []float32, filter *model.SearchFilter, access model.SearchAccess) ([]model.SearchResult, error)
}

// SearchWorkItemRepository is the minimal interface for FTS search operations.
type SearchWorkItemRepository interface {
	SearchFTS(ctx context.Context, query string, access model.SearchAccess, limit int) ([]model.SearchResult, error)
}

// SearchEntityFTSRepository is the interface for FTS search on non-work-item entities (teams, queues, milestones, GitHub issues).
type SearchEntityFTSRepository interface {
	SearchFTS(ctx context.Context, query string, fullProjectIDs []uuid.UUID, limit int) ([]model.SearchResult, error)
}

// SearchMemberRepository is the minimal interface for listing a user's project memberships.
type SearchMemberRepository interface {
	ListByUser(ctx context.Context, userID uuid.UUID) ([]model.ProjectMemberWithProject, error)
}

// SearchSettingsRepository is the minimal interface for checking feature flags.
type SearchSettingsRepository interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}

// SearchService handles RBAC-filtered search (both FTS and semantic).
type SearchService struct {
	embedding  *EmbeddingService
	embeddings SearchEmbeddingRepository
	workItems  SearchWorkItemRepository
	teams      SearchEntityFTSRepository
	queues     SearchEntityFTSRepository
	milestones SearchEntityFTSRepository
	issues     SearchEntityFTSRepository // nil: GitHub issues are not searched
	members    SearchMemberRepository
	settings   SearchSettingsRepository
}

// NewSearchService creates a new SearchService.
func NewSearchService(
	embedding *EmbeddingService,
	embeddings SearchEmbeddingRepository,
	workItems SearchWorkItemRepository,
	teams SearchEntityFTSRepository,
	queues SearchEntityFTSRepository,
	milestones SearchEntityFTSRepository,
	members SearchMemberRepository,
	settings SearchSettingsRepository,
) *SearchService {
	return &SearchService{
		embedding:  embedding,
		embeddings: embeddings,
		workItems:  workItems,
		teams:      teams,
		queues:     queues,
		milestones: milestones,
		members:    members,
		settings:   settings,
	}
}

// WithGitHubIssues adds the copy of GitHub issues to full-text search and
// returns the service.
func (s *SearchService) WithGitHubIssues(issues SearchEntityFTSRepository) *SearchService {
	s.issues = issues
	return s
}

// Search performs a semantic search with RBAC filtering (legacy method for backward compatibility).
func (s *SearchService) Search(ctx context.Context, info *model.AuthInfo, filter *model.SearchFilter) ([]model.SearchResult, error) {
	if !s.isSemanticEnabled(ctx) {
		return nil, model.ErrFeatureDisabled
	}
	return s.SearchSemantic(ctx, info, filter)
}

// SearchFTS performs a cross-project full-text search with RBAC filtering.
// Queries work items, teams, queues, milestones and, when the filter names the
// type, GitHub issues, and merges results.
func (s *SearchService) SearchFTS(ctx context.Context, info *model.AuthInfo, filter *model.SearchFilter) ([]model.SearchResult, error) {
	if len(filter.Query) > model.MaxSearchQueryLen {
		return nil, fmt.Errorf("search query exceeds %d characters: %w", model.MaxSearchQueryLen, model.ErrValidation)
	}
	access, err := s.resolveAccess(ctx, info.UserID, filter.ProjectIDs)
	if err != nil {
		return nil, err
	}

	// Every entity type reachable over FTS (work items, teams, queues,
	// milestones, GitHub issues) is found through a project, so the project scope applies to all
	// of them. If a global "project" FTS source is ever added here it must use
	// the unscoped `access` instead — see SearchFilter.ScopeProjectID.
	scoped := access
	if filter.ScopeProjectID != nil {
		scoped = restrictAccessToProject(access, *filter.ScopeProjectID)
	}

	// Determine which entity types to search. If no filter, search all but
	// GitHub issues: they are searched only when a request names the type,
	// because an installed MCP server's find_items sends no entity_type and
	// would show an AI agent strangers' issue titles.
	typeSet := make(map[string]bool, len(filter.EntityTypes))
	for _, et := range filter.EntityTypes {
		typeSet[et] = true
	}
	searchAll := len(typeSet) == 0

	var results []model.SearchResult

	// Work items (always included unless explicitly filtered out)
	if searchAll || typeSet[model.EntityTypeWorkItem] {
		wiResults, err := s.workItems.SearchFTS(ctx, filter.Query, scoped, filter.Limit)
		if err != nil {
			return nil, err
		}
		results = append(results, wiResults...)
	}

	// Teams, queues, milestones — only visible to full-access members (not customers)
	entityRepos := []struct {
		entityType string
		repo       SearchEntityFTSRepository
	}{
		{model.EntityTypeTeam, s.teams},
		{model.EntityTypeQueue, s.queues},
		{model.EntityTypeMilestone, s.milestones},
	}

	for _, er := range entityRepos {
		if !searchAll && !typeSet[er.entityType] {
			continue
		}
		entityResults, err := er.repo.SearchFTS(ctx, filter.Query, scoped.FullProjectIDs, filter.Limit)
		if err != nil {
			return nil, err
		}
		results = append(results, entityResults...)
	}

	// Not under searchAll; full-access projects only, as above.
	if s.issues != nil && typeSet[model.EntityTypeGitHubIssue] {
		issueResults, err := s.issues.SearchFTS(ctx, filter.Query, scoped.FullProjectIDs, filter.Limit)
		if err != nil {
			return nil, err
		}
		results = append(results, issueResults...)
	}

	markCustomerResults(results, access)
	return results, nil
}

// SearchSemantic performs a semantic (vector) search with RBAC filtering.
//
// Unlike SearchFTS, the semantic index holds "project" rows alongside the
// project-scoped entity types, so filter.ScopeProjectID is not folded into the
// RBAC access set here: `access` stays the caller's full reach and the
// repository applies the scope as a separate predicate that exempts project
// rows. Narrowing `access` instead would hide every project but the scoped one.
func (s *SearchService) SearchSemantic(ctx context.Context, info *model.AuthInfo, filter *model.SearchFilter) ([]model.SearchResult, error) {
	if len(filter.Query) > model.MaxSearchQueryLen {
		return nil, fmt.Errorf("search query exceeds %d characters: %w", model.MaxSearchQueryLen, model.ErrValidation)
	}
	access, err := s.resolveAccess(ctx, info.UserID, filter.ProjectIDs)
	if err != nil {
		return nil, err
	}

	vector, err := s.embedding.Embed(ctx, filter.Query)
	if err != nil {
		return nil, err
	}

	results, err := s.embeddings.SearchByVector(ctx, vector, filter, access)
	if err != nil {
		return nil, fmt.Errorf("searching embeddings: %w", err)
	}
	markCustomerResults(results, access)
	return results, nil
}

// markCustomerResults sets CustomerProject on every result whose project the
// caller reaches only as a customer, so its link can point at the portal.
func markCustomerResults(results []model.SearchResult, access model.SearchAccess) {
	if len(access.CustomerProjectIDs) == 0 {
		return
	}
	for i := range results {
		if pid := results[i].ProjectID; pid != nil && slices.Contains(access.CustomerProjectIDs, *pid) {
			results[i].CustomerProject = true
		}
	}
}

// SemanticEnabled returns whether semantic search is enabled and available.
func (s *SearchService) SemanticEnabled(ctx context.Context) bool {
	return s.isSemanticEnabled(ctx)
}

// ResolveProjectScope resolves a project key to the ID that a scoped search
// should be limited to. The lookup runs over the caller's own memberships, so
// a key that does not exist and a key the caller cannot see are reported
// identically (model.ErrForbidden) and the endpoint never leaks whether a
// project exists. Callers must treat the error as fatal for the request —
// falling back to an unscoped search would silently widen the result set.
//
// Project keys are unique per namespace, not globally. A non-empty
// namespaceSlug limits the lookup to that namespace's memberships; an empty
// one keeps the historical behaviour of taking the first match anywhere.
func (s *SearchService) ResolveProjectScope(ctx context.Context, info *model.AuthInfo, projectKey, namespaceSlug string) (uuid.UUID, error) {
	key := strings.TrimSpace(projectKey)
	if key == "" {
		return uuid.Nil, fmt.Errorf("project key is required: %w", model.ErrValidation)
	}
	ns := strings.TrimSpace(namespaceSlug)

	memberships, err := s.members.ListByUser(ctx, info.UserID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("listing user memberships: %w", err)
	}

	// Prefer an exact key match; fall back to a case-insensitive one so a key
	// typed into the palette still resolves.
	var fallback uuid.UUID
	for _, m := range memberships {
		if ns != "" && !strings.EqualFold(m.NamespaceSlug, ns) {
			continue
		}
		if m.ProjectKey == key {
			return m.ProjectID, nil
		}
		if fallback == uuid.Nil && strings.EqualFold(m.ProjectKey, key) {
			fallback = m.ProjectID
		}
	}
	if fallback != uuid.Nil {
		return fallback, nil
	}

	return uuid.Nil, fmt.Errorf("project %q is not accessible: %w", key, model.ErrForbidden)
}

// ResolveNamespaceScope returns the IDs of every project the caller is a
// member of (any role, customers included) in the namespace with the given
// slug, compared case-insensitively. The caller narrows the search to them
// through SearchFilter.ProjectIDs, which keeps the full/customer partition.
//
// A namespace that does not exist and one where the caller has no projects
// are both model.ErrForbidden, so the endpoint never leaks whether a namespace
// exists. Callers must treat the error as fatal: an empty ProjectIDs means
// "no narrowing", so carrying on would widen the search to everything.
func (s *SearchService) ResolveNamespaceScope(ctx context.Context, info *model.AuthInfo, namespaceSlug string) ([]uuid.UUID, error) {
	slug := strings.TrimSpace(namespaceSlug)
	if slug == "" {
		return nil, fmt.Errorf("namespace slug is required: %w", model.ErrValidation)
	}

	memberships, err := s.members.ListByUser(ctx, info.UserID)
	if err != nil {
		return nil, fmt.Errorf("listing user memberships: %w", err)
	}

	var ids []uuid.UUID
	for _, m := range memberships {
		if strings.EqualFold(m.NamespaceSlug, slug) {
			ids = append(ids, m.ProjectID)
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("namespace %q is not accessible: %w", slug, model.ErrForbidden)
	}
	return ids, nil
}

// restrictAccessToProject narrows an already-resolved SearchAccess to a single
// project. The full/customer partition is preserved, so a caller who is only a
// customer in the scoped project keeps its customer restriction — scoping can
// never widen what the caller may see.
func restrictAccessToProject(access model.SearchAccess, projectID uuid.UUID) model.SearchAccess {
	scoped := model.SearchAccess{UserID: access.UserID}
	for _, pid := range access.FullProjectIDs {
		if pid == projectID {
			scoped.FullProjectIDs = append(scoped.FullProjectIDs, pid)
		}
	}
	for _, pid := range access.CustomerProjectIDs {
		if pid == projectID {
			scoped.CustomerProjectIDs = append(scoped.CustomerProjectIDs, pid)
		}
	}
	return scoped
}

// resolveAccess returns the user's SearchAccess (full-access project IDs,
// customer-role project IDs, and user ID used for customer-scoped filtering).
// Optional filterProjectIDs intersect the user's reachable projects.
func (s *SearchService) resolveAccess(ctx context.Context, userID uuid.UUID, filterProjectIDs []uuid.UUID) (model.SearchAccess, error) {
	memberships, err := s.members.ListByUser(ctx, userID)
	if err != nil {
		return model.SearchAccess{}, fmt.Errorf("listing user memberships: %w", err)
	}

	var allowed map[uuid.UUID]bool
	if len(filterProjectIDs) > 0 {
		allowed = make(map[uuid.UUID]bool, len(filterProjectIDs))
		for _, pid := range filterProjectIDs {
			allowed[pid] = true
		}
	}

	access := model.SearchAccess{UserID: userID}
	for _, m := range memberships {
		if allowed != nil && !allowed[m.ProjectID] {
			continue
		}
		if m.Role == model.ProjectRoleCustomer {
			access.CustomerProjectIDs = append(access.CustomerProjectIDs, m.ProjectID)
		} else {
			access.FullProjectIDs = append(access.FullProjectIDs, m.ProjectID)
		}
	}
	return access, nil
}

func (s *SearchService) isSemanticEnabled(ctx context.Context) bool {
	setting, err := s.settings.Get(ctx, model.SettingFeatureSemanticSearch)
	if err != nil {
		return false
	}
	var enabled bool
	if err := json.Unmarshal(setting.Value, &enabled); err != nil {
		return false
	}
	return enabled
}
