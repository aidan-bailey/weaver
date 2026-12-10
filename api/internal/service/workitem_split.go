package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// SplitEntry is one item of a split: the linked repository it takes and its
// title (blank for the default, see splitTitle).
type SplitEntry struct {
	SourceRepositoryID uuid.UUID
	Title              string
}

func errSplitNeedsRepos() error {
	return model.NewKeyedError(model.ErrUnprocessable, "work_item_split_needs_repos",
		"only a work item linked to two or more repositories can be split", nil)
}

func errSplitReposMismatch() error {
	return model.NewKeyedError(model.ErrValidation, "work_item_split_repos_mismatch",
		"the split must list each of the item's linked repositories exactly once", nil)
}

func errSplitRepoUnassigned(name string) error {
	return model.NewKeyedError(model.ErrUnprocessable, "work_item_split_repo_unassigned",
		"a linked repository is no longer assigned to this project", map[string]string{"name": name})
}

func errSplitLinkFailed() error {
	return model.NewKeyedError(model.ErrConflict, "work_item_split_link_failed",
		"a new item could not be linked to its repository; the split was undone", nil)
}

func errSplitIncomplete() error {
	return model.NewKeyedError(model.ErrConflict, "work_item_split_incomplete",
		"the split failed and could not be fully undone; check the item's relations and repositories", nil)
}

// Split turns a work item linked to several repositories into one new item
// per repository, so that each can start its own agent session. Each new item
// copies the original's fields, takes one repository and blocks the original,
// which keeps no repository. entries must list every linked repository once.
//
// There is no transaction: the items are created through the normal create
// path (numbering, events, notifications, indexing), then the relations, then
// the original's links are removed. A failed step undoes the earlier ones in
// reverse; if an undo fails too, the error is work_item_split_incomplete.
// Requires project owner/admin/member.
func (s *WorkItemService) Split(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, entries []SplitEntry) ([]model.WorkItem, error) {
	project, item, err := s.itemForRepoLinks(ctx, info, projectKey, itemNumber, true)
	if err != nil {
		return nil, err
	}
	links, err := s.repoLinks.ListByWorkItem(ctx, item.ID, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing work item repositories: %w", err)
	}
	repos, err := splitRepos(links, entries)
	if err != nil {
		return nil, err
	}

	displayID := fmt.Sprintf("%s-%d", project.Key, item.ItemNumber)
	assignee, complexity, parent := s.splitCopyable(ctx, info, project, item)
	inputs := make([]CreateWorkItemInput, len(entries))
	for i, e := range entries {
		name := repoDisplayName(repos[i])
		title := strings.TrimSpace(e.Title)
		if title == "" {
			title = splitTitle(item.Title, name)
		}
		if err := validateWorkItemTitle(title); err != nil {
			return nil, err
		}
		desc := splitDescription(displayID, name, item.Description)
		inputs[i] = CreateWorkItemInput{
			Type:          item.Type,
			Title:         title,
			Description:   &desc,
			Priority:      item.Priority,
			AssigneeID:    assignee,
			Labels:        splitLabelIDs(item.LabelDetails, e.SourceRepositoryID),
			Complexity:    complexity,
			ParentID:      parent,
			QueueID:       item.QueueID,
			MilestoneID:   item.MilestoneID,
			Visibility:    item.Visibility,
			CustomFields:  item.CustomFields,
			RepositoryIDs: []uuid.UUID{e.SourceRepositoryID},
		}
	}

	// From here on the split finishes or is undone whatever the client does:
	// a cancelled request would otherwise stop it between a committed insert
	// and the step that records its undo.
	ctx = context.WithoutCancel(ctx)

	// undo holds one compensating step per completed write, run in reverse
	// on failure.
	var undo []func(context.Context) error
	fail := func(cause error) error {
		clean := true
		for i := len(undo) - 1; i >= 0; i-- {
			if err := undo[i](ctx); err != nil {
				clean = false
				log.Ctx(ctx).Error().Err(err).Str("work_item_id", item.ID.String()).Int("step", i).
					Msg("undoing a failed work item split")
			}
		}
		if !clean {
			log.Ctx(ctx).Error().Err(cause).Str("work_item_id", item.ID.String()).Msg("work item split left incomplete")
			return errSplitIncomplete()
		}
		return fmt.Errorf("splitting work item: %w", cause)
	}

	created := make([]model.WorkItem, 0, len(entries))
	for i, e := range entries {
		ni, err := s.Create(ctx, info, projectKey, inputs[i])
		if err != nil {
			return nil, fail(err)
		}
		num := ni.ItemNumber
		undo = append(undo, func(c context.Context) error { return s.Delete(c, info, projectKey, num) })
		// linkReposOnCreate only logs a failed link, so check it here.
		got, err := s.repoLinks.ListByWorkItem(ctx, ni.ID, project.ID)
		if err != nil {
			return nil, fail(fmt.Errorf("checking the new item's repository: %w", err))
		}
		if !hasRepoLink(got, e.SourceRepositoryID) {
			return nil, fail(errSplitLinkFailed())
		}
		created = append(created, *ni)
	}
	for i := range created {
		num := created[i].ItemNumber
		rel, err := s.CreateRelation(ctx, info, projectKey, num, CreateRelationInput{
			TargetDisplayID: displayID, RelationType: model.RelationBlocks,
		})
		if err != nil {
			return nil, fail(err)
		}
		relID := rel.ID
		undo = append(undo, func(c context.Context) error { return s.DeleteRelation(c, info, projectKey, num, relID) })
	}
	for _, e := range entries {
		repoID := e.SourceRepositoryID
		if err := s.UnlinkItemRepo(ctx, info, projectKey, itemNumber, repoID); err != nil {
			return nil, fail(err)
		}
		undo = append(undo, func(c context.Context) error {
			_, _, err := s.LinkItemRepo(c, info, projectKey, itemNumber, repoID)
			return err
		})
	}

	s.attachRepoSummaries(ctx, created)
	return created, nil
}

// splitLabelIDs is the ids of the labels a split item takes from the
// original: every label that is not a repository label, and the repository
// labels of the repository the item takes. Ids, not names: a repository
// label's name is qualified by its repository, which the item no longer has
// the other repositories of.
func splitLabelIDs(labels []model.ItemLabel, repoID uuid.UUID) []string {
	ids := make([]string, 0, len(labels))
	for _, l := range labels {
		if l.Scope != model.LabelScopeRepository || (l.RepositoryID != nil && *l.RepositoryID == repoID) {
			ids = append(ids, l.ID.String())
		}
	}
	return ids
}

// splitCopyable returns the original's assignee, complexity and parent to copy
// onto the split items, dropping each one the create path would now refuse:
// an assignee who left the project or became a viewer or customer, a
// complexity the project no longer allows, and a parent in a project where
// the caller can't add items. Splitting is the only way past the start block,
// so a stale field must not stop it.
func (s *WorkItemService) splitCopyable(ctx context.Context, info *model.AuthInfo, project *model.Project, item *model.WorkItem) (*uuid.UUID, *int, *uuid.UUID) {
	assignee := item.AssigneeID
	if assignee != nil {
		m, err := s.members.GetByProjectAndUser(ctx, project.ID, *assignee)
		if err != nil || m.Role == model.ProjectRoleViewer || m.Role == model.ProjectRoleCustomer {
			assignee = nil
		}
	}
	complexity := item.Complexity
	if complexity != nil && validateComplexity(*complexity, project.AllowedComplexityValues) != nil {
		complexity = nil
	}
	parent := item.ParentID
	if parent != nil {
		p, err := s.items.GetByID(ctx, *parent)
		if err != nil || (p.ProjectID != project.ID && s.requireRole(ctx, info, p.ProjectID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember) != nil) {
			parent = nil
		}
	}
	return assignee, complexity, parent
}

// splitRepos checks entries against the item's links and returns each entry's
// repository: the item needs two or more links, entries must name each link
// exactly once, and every linked repository must still be assigned to the
// project (a new item can't be linked to one that isn't, nor could the undo
// link it back).
func splitRepos(links []model.WorkItemSourceRepo, entries []SplitEntry) ([]*model.SourceRepo, error) {
	if len(links) < 2 {
		return nil, errSplitNeedsRepos()
	}
	if len(entries) != len(links) {
		return nil, errSplitReposMismatch()
	}
	byID := make(map[uuid.UUID]*model.WorkItemSourceRepo, len(links))
	for i := range links {
		byID[links[i].ID] = &links[i]
	}
	repos := make([]*model.SourceRepo, len(entries))
	seen := make(map[uuid.UUID]bool, len(entries))
	for i, e := range entries {
		link, ok := byID[e.SourceRepositoryID]
		if !ok || seen[e.SourceRepositoryID] {
			return nil, errSplitReposMismatch()
		}
		seen[e.SourceRepositoryID] = true
		repos[i] = &link.SourceRepo
	}
	for i := range links {
		if !links[i].Assigned {
			return nil, errSplitRepoUnassigned(repoDisplayName(&links[i].SourceRepo))
		}
	}
	return repos, nil
}

func hasRepoLink(links []model.WorkItemSourceRepo, repoID uuid.UUID) bool {
	for i := range links {
		if links[i].ID == repoID {
			return true
		}
	}
	return false
}

// repoDisplayName is the repository's full name when set, else its name.
func repoDisplayName(r *model.SourceRepo) string {
	if r.FullName != nil && *r.FullName != "" {
		return *r.FullName
	}
	return r.Name
}

// splitTitle is a split item's default title, "<original> (<repo>)", cutting
// the original (never the suffix) to fit the title limit in bytes. The web
// app's defaultSplitTitle (web/src/utils/agentSession.ts) matches it.
func splitTitle(original, repo string) string {
	suffix := " (" + repo + ")"
	room := model.MaxWorkItemTitleLen - len(suffix)
	if room <= 0 {
		return cutUTF8(strings.TrimSpace(suffix), model.MaxWorkItemTitleLen)
	}
	return cutUTF8(original, room) + suffix
}

// splitDescription is a split item's description: a line naming the original
// and the repository, then the original description, cut to fit the limit.
func splitDescription(displayID, repo string, original *string) string {
	header := fmt.Sprintf("Split from %s for %s.", displayID, repo)
	if original == nil || strings.TrimSpace(*original) == "" {
		return header
	}
	return header + "\n\n" + cutUTF8(*original, model.MaxWorkItemDescriptionLen-len(header)-2)
}
