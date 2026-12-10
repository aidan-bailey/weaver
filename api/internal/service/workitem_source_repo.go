package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// WorkItemSourceRepoRepository defines persistence for work item <-> repository links.
type WorkItemSourceRepoRepository interface {
	Link(ctx context.Context, workItemID, repoID, userID uuid.UUID) (bool, error)
	LinkMany(ctx context.Context, workItemID uuid.UUID, repoIDs []uuid.UUID, userID uuid.UUID) error
	Unlink(ctx context.Context, workItemID, repoID uuid.UUID) error
	ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error)
	ListSummariesByWorkItems(ctx context.Context, workItemIDs []uuid.UUID) (map[uuid.UUID][]model.WorkItemRepoSummary, error)
}

// WorkItemSourceRepoCatalog loads catalog repositories for link validation.
type WorkItemSourceRepoCatalog interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
}

// WorkItemSourceRepoAssignments reports whether a repository is assigned to a project.
type WorkItemSourceRepoAssignments interface {
	IsAssigned(ctx context.Context, projectID, repoID uuid.UUID) (bool, error)
}

var errSourceReposNotConfigured = errors.New("source repositories are not configured")

func errRepoNotAssigned() error {
	return model.NewKeyedError(model.ErrValidation, "repo_not_assigned_to_project",
		"repository is not assigned to this project", nil)
}

// ListItemRepos returns the repositories linked to a work item. Requires
// project membership.
func (s *WorkItemService) ListItemRepos(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]model.WorkItemSourceRepo, error) {
	project, item, err := s.itemForRepoLinks(ctx, info, projectKey, itemNumber, false)
	if err != nil {
		return nil, err
	}
	links, err := s.repoLinks.ListByWorkItem(ctx, item.ID, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing work item repositories: %w", err)
	}
	return links, nil
}

// LinkItemRepo links an assigned repository to a work item. It reports false
// when the link already existed (and records no event). Requires project
// owner/admin/member.
func (s *WorkItemService) LinkItemRepo(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, repoID uuid.UUID) (*model.WorkItemSourceRepo, bool, error) {
	project, item, err := s.itemForRepoLinks(ctx, info, projectKey, itemNumber, true)
	if err != nil {
		return nil, false, err
	}
	repo, err := s.assignedRepo(ctx, project, repoID)
	if err != nil {
		return nil, false, err
	}
	created, err := s.repoLinks.Link(ctx, item.ID, repo.ID, info.UserID)
	if err != nil {
		return nil, false, fmt.Errorf("linking repository: %w", err)
	}
	if created {
		s.recordRepoLinkEvent(ctx, item.ID, info, model.WorkItemEventRepositoryLinked, repo)
	}
	link, err := s.findItemRepo(ctx, item.ID, project.ID, repo.ID)
	if err != nil {
		return nil, false, err
	}
	return link, created, nil
}

// UnlinkItemRepo removes a link, also when the repository is no longer
// assigned to the project, and takes the repository's labels off the item with
// an unlabeled event each. Requires project owner/admin/member.
func (s *WorkItemService) UnlinkItemRepo(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, repoID uuid.UUID) error {
	project, item, err := s.itemForRepoLinks(ctx, info, projectKey, itemNumber, true)
	if err != nil {
		return err
	}
	link, err := s.findItemRepo(ctx, item.ID, project.ID, repoID)
	if err != nil {
		return err
	}
	// With labels wired, the unlink takes the repository's labels off the
	// item in the same transaction; without, no label can need taking off.
	var stripped []model.StrippedLabel
	if s.labels != nil {
		stripped, err = s.labels.UnlinkRepo(ctx, item.ID, repoID)
	} else {
		err = s.repoLinks.Unlink(ctx, item.ID, repoID)
	}
	if err != nil {
		return fmt.Errorf("unlinking repository: %w", err)
	}
	s.recordRepoLinkEvent(ctx, item.ID, info, model.WorkItemEventRepositoryUnlinked, &link.SourceRepo)
	s.RecordLabelsStripped(ctx, info, stripped)
	return nil
}

func (s *WorkItemService) itemForRepoLinks(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, write bool) (*model.Project, *model.WorkItem, error) {
	if s.repoLinks == nil || s.repoCatalog == nil || s.repoAssignments == nil {
		return nil, nil, errSourceReposNotConfigured
	}
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving project: %w", err)
	}
	if write {
		err = s.requireRole(ctx, info, project.ID, model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember)
	} else {
		err = s.requireMembership(ctx, info, project.ID)
	}
	if err != nil {
		return nil, nil, err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving work item: %w", err)
	}
	return project, item, nil
}

// assignedRepo returns a repository the project may link to: assigned to
// it, not deleted, and in the project's current namespace.
func (s *WorkItemService) assignedRepo(ctx context.Context, project *model.Project, repoID uuid.UUID) (*model.SourceRepo, error) {
	assigned, err := s.repoAssignments.IsAssigned(ctx, project.ID, repoID)
	if err != nil {
		return nil, fmt.Errorf("checking repository assignment: %w", err)
	}
	if !assigned {
		return nil, errRepoNotAssigned()
	}
	repo, err := s.repoCatalog.GetByID(ctx, repoID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errRepoNotAssigned()
		}
		return nil, fmt.Errorf("loading repository: %w", err)
	}
	if project.NamespaceID == nil || *project.NamespaceID != repo.NamespaceID {
		return nil, errRepoNotAssigned()
	}
	return repo, nil
}

func (s *WorkItemService) findItemRepo(ctx context.Context, itemID, projectID, repoID uuid.UUID) (*model.WorkItemSourceRepo, error) {
	links, err := s.repoLinks.ListByWorkItem(ctx, itemID, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing work item repositories: %w", err)
	}
	for i := range links {
		if links[i].ID == repoID {
			return &links[i], nil
		}
	}
	return nil, model.ErrNotFound
}

// reposForCreate validates Create's RepositoryIDs before the item is
// inserted, so a bad ID never leaves a half-created item.
func (s *WorkItemService) reposForCreate(ctx context.Context, project *model.Project, ids []uuid.UUID) ([]*model.SourceRepo, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if s.repoLinks == nil || s.repoCatalog == nil || s.repoAssignments == nil {
		return nil, errSourceReposNotConfigured
	}
	seen := make(map[uuid.UUID]bool, len(ids))
	repos := make([]*model.SourceRepo, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		repo, err := s.assignedRepo(ctx, project, id)
		if err != nil {
			return nil, err
		}
		repos = append(repos, repo)
	}
	return repos, nil
}

// linkReposOnCreate links validated repositories to a new item. The item
// already exists, so a failure is logged, not returned (as with watchers).
func (s *WorkItemService) linkReposOnCreate(ctx context.Context, info *model.AuthInfo, itemID uuid.UUID, repos []*model.SourceRepo) {
	if len(repos) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(repos))
	for i, r := range repos {
		ids[i] = r.ID
	}
	if err := s.repoLinks.LinkMany(ctx, itemID, ids, info.UserID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("work_item_id", itemID.String()).Msg("failed to link repositories on create")
		return
	}
	for _, r := range repos {
		s.recordRepoLinkEvent(ctx, itemID, info, model.WorkItemEventRepositoryLinked, r)
	}
}

func (s *WorkItemService) recordRepoLinkEvent(ctx context.Context, itemID uuid.UUID, info *model.AuthInfo, eventType string, repo *model.SourceRepo) {
	s.recordEventWithMetadata(ctx, itemID, info, eventType, model.VisibilityInternal, map[string]interface{}{
		"repository_id":   repo.ID.String(),
		"repository_name": repo.Name,
		"repository_url":  repo.URL,
	})
}
