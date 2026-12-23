package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// WorkItemGitHubIssueLinks defines persistence for work item <-> GitHub issue
// links.
type WorkItemGitHubIssueLinks interface {
	Link(ctx context.Context, workItemID, issueID, userID uuid.UUID) (bool, error)
	LinkMany(ctx context.Context, workItemID uuid.UUID, issueIDs []uuid.UUID, userID uuid.UUID) error
	Unlink(ctx context.Context, workItemID, issueID uuid.UUID) error
	ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemGitHubIssue, error)
}

// WorkItemGitHubIssueLookup finds a copied issue by its address.
type WorkItemGitHubIssueLookup interface {
	GetByRepoAndNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error)
}

// WithGitHubIssues wires work item <-> GitHub issue links. Linking also needs
// WithSourceRepos, which says what is assigned to a project.
func WithGitHubIssues(links WorkItemGitHubIssueLinks, issues WorkItemGitHubIssueLookup) WorkItemServiceOption {
	return func(s *WorkItemService) {
		s.issueLinks = links
		s.issueLookup = issues
	}
}

var errGitHubIssuesNotConfigured = errors.New("github issue links are not configured")

func (s *WorkItemService) gitHubIssuesConfigured() bool {
	return s.issueLinks != nil && s.issueLookup != nil && s.repoCatalog != nil && s.repoAssignments != nil
}

// ListItemIssues returns a work item's links to GitHub issues. A system admin
// or a project owner, admin, member or viewer may read them.
func (s *WorkItemService) ListItemIssues(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]model.WorkItemGitHubIssue, error) {
	project, item, err := s.itemForIssueLinks(ctx, info, projectKey, itemNumber, false)
	if err != nil {
		return nil, err
	}
	links, err := s.issueLinks.ListByWorkItem(ctx, item.ID, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing work item github issues: %w", err)
	}
	return links, nil
}

// LinkItemIssue links an issue of an assigned repository to a work item. It
// reports false when the link already existed (and records no event).
// Requires project owner/admin/member.
func (s *WorkItemService) LinkItemIssue(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, ref model.GitHubIssueRef) (*model.WorkItemGitHubIssue, bool, error) {
	project, item, err := s.itemForIssueLinks(ctx, info, projectKey, itemNumber, true)
	if err != nil {
		return nil, false, err
	}
	repo, err := s.assignedIssueRepo(ctx, project, ref.RepositoryID)
	if err != nil {
		return nil, false, err
	}
	issue, err := s.issueLookup.GetByRepoAndNumber(ctx, repo.ID, ref.Number)
	if err != nil {
		return nil, false, fmt.Errorf("finding github issue: %w", err)
	}
	created, err := s.issueLinks.Link(ctx, item.ID, issue.ID, info.UserID)
	if err != nil {
		return nil, false, fmt.Errorf("linking github issue: %w", err)
	}
	if created {
		s.recordIssueLinkEvent(ctx, item.ID, info, model.WorkItemEventGitHubIssueLinked, repo.ID, repo.Name, issue.Number)
	}
	link, err := s.findItemIssue(ctx, item.ID, project.ID, ref)
	if err != nil {
		return nil, false, err
	}
	return link, created, nil
}

// UnlinkItemIssue removes a link, also when the repository is no longer
// assigned to the project. Requires project owner/admin/member.
func (s *WorkItemService) UnlinkItemIssue(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, ref model.GitHubIssueRef) error {
	project, item, err := s.itemForIssueLinks(ctx, info, projectKey, itemNumber, true)
	if err != nil {
		return err
	}
	link, err := s.findItemIssue(ctx, item.ID, project.ID, ref)
	if err != nil {
		return err
	}
	if err := s.issueLinks.Unlink(ctx, item.ID, link.Issue.ID); err != nil {
		return fmt.Errorf("unlinking github issue: %w", err)
	}
	s.recordIssueLinkEvent(ctx, item.ID, info, model.WorkItemEventGitHubIssueUnlinked, ref.RepositoryID, link.RepoName, ref.Number)
	return nil
}

// itemForIssueLinks resolves the item and checks access to its issue links.
// Issue text is for the project's own people: a customer, a non-member and a
// system API key get model.ErrNotFound, and a viewer may not write.
// requireMembership would let customers and system keys through.
func (s *WorkItemService) itemForIssueLinks(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, write bool) (*model.Project, *model.WorkItem, error) {
	if !s.gitHubIssuesConfigured() {
		return nil, nil, errGitHubIssuesNotConfigured
	}
	// A system key carries the user ID of the admin who made it, so it is
	// refused by its kind, before any membership lookup.
	if info.IsSystemKey() {
		return nil, nil, model.ErrNotFound
	}
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving project: %w", err)
	}
	if info.GlobalRole != model.RoleAdmin {
		member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
		if err != nil {
			return nil, nil, fmt.Errorf("checking membership: %w", err)
		}
		switch member.Role {
		case model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember:
		case model.ProjectRoleViewer:
			if write {
				return nil, nil, model.ErrForbidden
			}
		default:
			return nil, nil, model.ErrNotFound
		}
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving work item: %w", err)
	}
	return project, item, nil
}

// assignedIssueRepo is assignedRepo with the refusal worded for issues.
func (s *WorkItemService) assignedIssueRepo(ctx context.Context, project *model.Project, repoID uuid.UUID) (*model.SourceRepo, error) {
	repo, err := s.assignedRepo(ctx, project, repoID)
	if err != nil {
		if key, _ := model.ErrorKey(err); key == "repo_not_assigned_to_project" {
			return nil, model.NewKeyedError(model.ErrValidation, "issue_repo_not_in_project",
				"that issue's repository is not assigned to this project", nil)
		}
		return nil, fmt.Errorf("checking issue repository: %w", err)
	}
	return repo, nil
}

func (s *WorkItemService) findItemIssue(ctx context.Context, itemID, projectID uuid.UUID, ref model.GitHubIssueRef) (*model.WorkItemGitHubIssue, error) {
	links, err := s.issueLinks.ListByWorkItem(ctx, itemID, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing work item github issues: %w", err)
	}
	for i := range links {
		if links[i].Issue.SourceRepositoryID == ref.RepositoryID && links[i].Issue.Number == ref.Number {
			return &links[i], nil
		}
	}
	return nil, model.ErrNotFound
}

// issueToLink is a validated issue of a new item.
type issueToLink struct {
	issueID uuid.UUID
	repo    *model.SourceRepo
	number  int
}

// issuesForCreate validates Create's GitHubIssues before the item is
// inserted, so a bad one never leaves a half-created item. The caller has
// refused system keys.
func (s *WorkItemService) issuesForCreate(ctx context.Context, project *model.Project, refs []model.GitHubIssueRef) ([]issueToLink, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	if !s.gitHubIssuesConfigured() {
		return nil, errGitHubIssuesNotConfigured
	}
	seen := make(map[model.GitHubIssueRef]bool, len(refs))
	unique := make([]model.GitHubIssueRef, 0, len(refs))
	for _, ref := range refs {
		if !seen[ref] {
			seen[ref] = true
			unique = append(unique, ref)
		}
	}
	if len(unique) > model.MaxGitHubIssuesOnCreate {
		return nil, model.NewKeyedError(model.ErrValidation, "issue_links_too_many",
			fmt.Sprintf("an item can be created with at most %d GitHub issues", model.MaxGitHubIssuesOnCreate),
			map[string]string{"max": strconv.Itoa(model.MaxGitHubIssuesOnCreate)})
	}
	issues := make([]issueToLink, 0, len(unique))
	for _, ref := range unique {
		repo, err := s.assignedIssueRepo(ctx, project, ref.RepositoryID)
		if err != nil {
			return nil, err
		}
		issue, err := s.issueLookup.GetByRepoAndNumber(ctx, repo.ID, ref.Number)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return nil, model.NewKeyedError(model.ErrValidation, "issue_not_found", "that GitHub issue was not found", nil)
			}
			return nil, fmt.Errorf("finding github issue: %w", err)
		}
		issues = append(issues, issueToLink{issueID: issue.ID, repo: repo, number: issue.Number})
	}
	return issues, nil
}

// linkIssuesOnCreate links validated issues to a new item. The item already
// exists, so a failure is logged, not returned (as with repositories).
func (s *WorkItemService) linkIssuesOnCreate(ctx context.Context, info *model.AuthInfo, itemID uuid.UUID, issues []issueToLink) {
	if len(issues) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(issues))
	for i, issue := range issues {
		ids[i] = issue.issueID
	}
	if err := s.issueLinks.LinkMany(ctx, itemID, ids, info.UserID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("work_item_id", itemID.String()).Msg("failed to link github issues on create")
		return
	}
	for _, issue := range issues {
		s.recordIssueLinkEvent(ctx, itemID, info, model.WorkItemEventGitHubIssueLinked, issue.repo.ID, issue.repo.Name, issue.number)
	}
}

// recordIssueLinkEvent names the repository and the number, never the issue's
// text: agents read an item's history.
func (s *WorkItemService) recordIssueLinkEvent(ctx context.Context, itemID uuid.UUID, info *model.AuthInfo, eventType string, repoID uuid.UUID, repoName string, number int) {
	s.recordEventWithMetadata(ctx, itemID, info, eventType, model.VisibilityInternal, map[string]interface{}{
		"repository_id":   repoID.String(),
		"repository_name": repoName,
		"issue_number":    number,
	})
}
