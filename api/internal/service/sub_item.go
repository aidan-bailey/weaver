package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// SubItemListResult holds the caller-visible direct sub-items of a parent work item
// along with aggregate completion counts across all non-deleted direct children.
type SubItemListResult struct {
	Items     []model.SubItemDetail
	Total     int
	Completed int
}

// CreateSubItemInput holds the input for creating a new sub-item under a parent.
type CreateSubItemInput struct {
	Title       string
	Type        string
	ProjectKey  string
	Priority    string
	Description *string
	AssigneeID  *uuid.UUID
}

// LinkSubItemInput holds the input for linking an existing work item as a sub-item.
type LinkSubItemInput struct {
	ChildDisplayID string
	ReplaceParent  bool
}

// SubItemDetacher severs cross-project sub-item links when a project is deleted
// or migrated between namespaces.
type SubItemDetacher interface {
	DetachCrossProjectSubItems(ctx context.Context, info *model.AuthInfo, projectID uuid.UUID) error
}

// ListSubItems returns the caller-visible direct sub-items of a work item along with
// rollup counts covering all non-deleted direct children.
func (s *WorkItemService) ListSubItems(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*SubItemListResult, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("resolving project: %w", err)
	}

	if err := s.requireReadAccess(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, fmt.Errorf("resolving work item: %w", err)
	}

	allChildren, err := s.items.ListSubItems(ctx, item.ID)
	if err != nil {
		return nil, fmt.Errorf("listing sub-items: %w", err)
	}

	completed := 0
	childProjectIDs := make([]uuid.UUID, 0, len(allChildren))
	for i := range allChildren {
		if allChildren[i].StatusCategory == model.CategoryDone || allChildren[i].StatusCategory == model.CategoryCancelled {
			completed++
		}
		childProjectIDs = append(childProjectIDs, allChildren[i].ProjectID)
	}

	readableProjects, err := s.readableProjectsForItems(ctx, info, project.ID, childProjectIDs)
	if err != nil {
		return nil, err
	}

	visible := make([]model.SubItemDetail, 0, len(allChildren))
	for i := range allChildren {
		if readableProjects == nil || readableProjects[allChildren[i].ProjectID] {
			visible = append(visible, allChildren[i])
		}
	}
	s.attachSubItemBlockerSummaries(ctx, visible)

	return &SubItemListResult{
		Items:     visible,
		Total:     len(allChildren),
		Completed: completed,
	}, nil
}

// CreateSubItem creates a new work item directly under the specified parent item.
func (s *WorkItemService) CreateSubItem(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input CreateSubItemInput) (*model.SubItemDetail, error) {
	parentProject, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("resolving parent project: %w", err)
	}

	if err := s.requireRole(ctx, info, parentProject.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	parent, err := s.items.GetByProjectAndNumber(ctx, parentProject.ID, itemNumber)
	if err != nil {
		return nil, fmt.Errorf("resolving parent work item: %w", err)
	}

	targetKey := parentProject.Key
	if input.ProjectKey != "" {
		targetKey = input.ProjectKey
	}

	itemType := input.Type
	if itemType == "" {
		itemType = model.WorkItemTypeTask
	}

	priority := input.Priority
	if priority == "" {
		priority = parent.Priority
	}
	if priority == "" {
		priority = model.PriorityMedium
	}

	created, err := s.Create(ctx, info, targetKey, CreateWorkItemInput{
		Type:        itemType,
		Title:       input.Title,
		Description: input.Description,
		Priority:    priority,
		AssigneeID:  input.AssigneeID,
		ParentID:    &parent.ID,
	})
	if err != nil {
		return nil, err
	}

	return s.getSubItemDetail(ctx, parent.ID, created.ID)
}

// LinkSubItem attaches an existing work item as a direct sub-item of the specified parent.
func (s *WorkItemService) LinkSubItem(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input LinkSubItemInput) (*model.SubItemDetail, error) {
	parentProject, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("resolving parent project: %w", err)
	}

	if err := s.requireRole(ctx, info, parentProject.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	parent, err := s.items.GetByProjectAndNumber(ctx, parentProject.ID, itemNumber)
	if err != nil {
		return nil, fmt.Errorf("resolving parent work item: %w", err)
	}

	childKey, childNum, err := parseDisplayID(strings.TrimSpace(input.ChildDisplayID))
	if err != nil {
		return nil, fmt.Errorf("invalid child_display_id %q: %w", input.ChildDisplayID, model.ErrValidation)
	}

	childProject, err := s.projects.GetByKey(ctx, childKey)
	if err != nil {
		return nil, fmt.Errorf("resolving child project: %w", err)
	}

	if err := s.requireRole(ctx, info, childProject.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	child, err := s.items.GetByProjectAndNumber(ctx, childProject.ID, childNum)
	if err != nil {
		return nil, fmt.Errorf("resolving child work item: %w", err)
	}

	if child.ParentID != nil && *child.ParentID == parent.ID {
		return s.getSubItemDetail(ctx, parent.ID, child.ID)
	}

	if err := s.validateAndAttachParent(ctx, info, parentProject, parent, childProject, child, input.ReplaceParent); err != nil {
		return nil, err
	}

	return s.getSubItemDetail(ctx, parent.ID, child.ID)
}

// ReorderSubItems updates the ordering of visible direct sub-items of a parent item,
// preserving the relative slot indices of any hidden cross-project sub-items.
func (s *WorkItemService) ReorderSubItems(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, orderedIDs []uuid.UUID) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return fmt.Errorf("resolving project: %w", err)
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return err
	}

	parent, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return fmt.Errorf("resolving parent work item: %w", err)
	}

	allChildren, err := s.items.ListSubItems(ctx, parent.ID)
	if err != nil {
		return fmt.Errorf("listing sub-items for reorder: %w", err)
	}

	childProjectIDs := make([]uuid.UUID, 0, len(allChildren))
	for i := range allChildren {
		childProjectIDs = append(childProjectIDs, allChildren[i].ProjectID)
	}

	readableProjects, err := s.readableProjectsForItems(ctx, info, project.ID, childProjectIDs)
	if err != nil {
		return err
	}

	visibleSet := make(map[uuid.UUID]bool, len(allChildren))
	for i := range allChildren {
		if readableProjects == nil || readableProjects[allChildren[i].ProjectID] {
			visibleSet[allChildren[i].ID] = true
		}
	}

	seen := make(map[uuid.UUID]bool, len(orderedIDs))
	for _, id := range orderedIDs {
		if !visibleSet[id] {
			return fmt.Errorf("work item %s is not a visible sub-item of %s: %w", id, workItemDisplayID(parent, project), model.ErrValidation)
		}
		if seen[id] {
			return fmt.Errorf("duplicate sub-item ID %s: %w", id, model.ErrValidation)
		}
		seen[id] = true
	}

	if err := s.items.ReorderSubItems(ctx, parent.ID, orderedIDs); err != nil {
		return fmt.Errorf("reordering sub-items: %w", err)
	}
	return nil
}

// UnlinkSubItem detaches a direct child work item from its parent without deleting it.
func (s *WorkItemService) UnlinkSubItem(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, childID uuid.UUID) error {
	parentProject, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return fmt.Errorf("resolving parent project: %w", err)
	}

	if err := s.requireRole(ctx, info, parentProject.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return err
	}

	parent, err := s.items.GetByProjectAndNumber(ctx, parentProject.ID, itemNumber)
	if err != nil {
		return fmt.Errorf("resolving parent work item: %w", err)
	}

	child, err := s.items.GetByID(ctx, childID)
	if err != nil {
		return fmt.Errorf("resolving child work item: %w", err)
	}

	if child.ParentID == nil || *child.ParentID != parent.ID {
		return model.ErrNotFound
	}

	childProject, err := s.projects.GetByID(ctx, child.ProjectID)
	if err != nil {
		return fmt.Errorf("resolving child project: %w", err)
	}

	if err := s.items.SetParent(ctx, child.ID, nil, 0); err != nil {
		return fmt.Errorf("unlinking sub-item: %w", err)
	}

	s.recordParentRemovedEvents(
		ctx, info,
		parent.ID, workItemDisplayID(parent, parentProject), parent.Title,
		child.ID, workItemDisplayID(child, childProject), child.Title,
	)
	publishItemCheckMark(ctx, s.publisher, s.itemCheckCache, child.ID, parent.ID)
	return nil
}

// DetachCrossProjectSubItems severs all cross-project parent-child links involving projectID
// and records dual-sided audit events on both parents and children.
func (s *WorkItemService) DetachCrossProjectSubItems(ctx context.Context, info *model.AuthInfo, projectID uuid.UUID) error {
	links, err := s.items.DetachCrossProjectLinksForProject(ctx, projectID)
	if err != nil {
		return fmt.Errorf("detaching cross-project sub-item links: %w", err)
	}

	markIDs := make([]uuid.UUID, 0, 2*len(links))
	for _, link := range links {
		s.recordParentRemovedEvents(
			ctx, info,
			link.ParentID, link.ParentDisplayID, link.ParentTitle,
			link.ChildID, link.ChildDisplayID, link.ChildTitle,
		)
		markIDs = append(markIDs, link.ChildID, link.ParentID)
	}
	publishItemCheckMark(ctx, s.publisher, s.itemCheckCache, markIDs...)
	return nil
}

// validateAndAttachParent validates hierarchy invariants, permissions, depth cap, and
// existing parent conflicts, attaches child to parent at the next position, and emits
// dual-sided audit events.
func (s *WorkItemService) validateAndAttachParent(
	ctx context.Context,
	info *model.AuthInfo,
	parentProject *model.Project,
	parent *model.WorkItem,
	childProject *model.Project,
	child *model.WorkItem,
	allowReplace bool,
) error {
	oldParent, oldParentProject, nextPos, err := s.validateParentAttachment(ctx, info, parentProject, parent, childProject, child, allowReplace, false)
	if err != nil {
		return err
	}

	if err := s.items.SetParent(ctx, child.ID, &parent.ID, nextPos); err != nil {
		return fmt.Errorf("attaching sub-item parent: %w", err)
	}

	s.recordParentAttachmentEvents(ctx, info, parentProject, parent, childProject, child, oldParent, oldParentProject)
	markIDs := []uuid.UUID{child.ID, parent.ID}
	if oldParent != nil {
		markIDs = append(markIDs, oldParent.ID)
	}
	publishItemCheckMark(ctx, s.publisher, s.itemCheckCache, markIDs...)
	return nil
}

// validateParentAttachment enforces all parent-child tree invariants, permissions, and depth
// constraints without persisting the parent assignment, returning any replaced parent and the
// child's next parent_position.
func (s *WorkItemService) validateParentAttachment(
	ctx context.Context,
	info *model.AuthInfo,
	parentProject *model.Project,
	parent *model.WorkItem,
	childProject *model.Project,
	child *model.WorkItem,
	allowReplace bool,
	isNewChild bool,
) (*model.WorkItem, *model.Project, int, error) {
	if err := s.requireRole(ctx, info, parentProject.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, nil, 0, err
	}
	if err := s.requireRole(ctx, info, childProject.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, nil, 0, err
	}

	if child.ID == parent.ID {
		return nil, nil, 0, model.NewKeyedError(model.ErrValidation, "sub_item_self_parent",
			"a work item cannot be a sub-item of itself", nil)
	}

	if !projectsInSameNamespace(parentProject, childProject) {
		return nil, nil, 0, model.NewKeyedError(model.ErrValidation, "sub_item_cross_namespace",
			"sub-items must belong to projects in the same namespace", nil)
	}

	ancestors, err := s.items.GetAncestorChain(ctx, parent.ID)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("getting ancestor chain: %w", err)
	}
	if len(ancestors) == 0 {
		return nil, nil, 0, model.ErrNotFound
	}
	if slices.Contains(ancestors, child.ID) {
		return nil, nil, 0, model.NewKeyedError(model.ErrValidation, "sub_item_cycle",
			"linking this sub-item would create a cycle", nil)
	}

	descDepth := 0
	if !isNewChild {
		descDepth, err = s.items.GetMaxDescendantDepth(ctx, child.ID)
		if err != nil {
			return nil, nil, 0, fmt.Errorf("getting descendant depth: %w", err)
		}
	}
	if len(ancestors)+descDepth+1 > model.MaxSubItemDepth {
		return nil, nil, 0, model.NewKeyedError(model.ErrValidation, "sub_item_max_depth",
			fmt.Sprintf("sub-item nesting cannot exceed %d levels", model.MaxSubItemDepth),
			map[string]string{"max_depth": strconv.Itoa(model.MaxSubItemDepth)})
	}

	var (
		oldParent        *model.WorkItem
		oldParentProject *model.Project
	)
	if child.ParentID != nil && *child.ParentID != parent.ID {
		op, err := s.items.GetByID(ctx, *child.ParentID)
		if err != nil {
			if !errors.Is(err, model.ErrNotFound) {
				return nil, nil, 0, fmt.Errorf("loading existing parent: %w", err)
			}
		} else {
			opp, projErr := s.projects.GetByID(ctx, op.ProjectID)
			if projErr != nil {
				if !errors.Is(projErr, model.ErrNotFound) {
					return nil, nil, 0, fmt.Errorf("loading existing parent project: %w", projErr)
				}
			} else {
				oldParent = op
				oldParentProject = opp
			}
		}
	}

	if oldParent != nil {
		if !allowReplace {
			canRead, err := s.hasReadAccess(ctx, info, oldParent.ProjectID)
			if err != nil {
				return nil, nil, 0, err
			}
			if canRead {
				displayID := workItemDisplayID(oldParent, oldParentProject)
				return nil, nil, 0, model.NewKeyedError(model.ErrConflict, "sub_item_already_has_parent",
					fmt.Sprintf("work item is already a sub-item of %s", displayID),
					map[string]string{"parent": displayID})
			}
			return nil, nil, 0, model.NewKeyedError(model.ErrConflict, "sub_item_already_has_hidden_parent",
				"work item is already a sub-item of another item", nil)
		}

		if err := s.requireRole(ctx, info, oldParent.ProjectID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
			if errors.Is(err, model.ErrNotFound) || errors.Is(err, model.ErrForbidden) {
				return nil, nil, 0, fmt.Errorf("insufficient permissions on existing parent project: %w", model.ErrForbidden)
			}
			return nil, nil, 0, err
		}
	}

	nextPos, err := s.items.NextSubItemPosition(ctx, parent.ID)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("computing next sub-item position: %w", err)
	}

	return oldParent, oldParentProject, nextPos, nil
}

func (s *WorkItemService) recordParentAttachmentEvents(
	ctx context.Context,
	info *model.AuthInfo,
	parentProject *model.Project,
	parent *model.WorkItem,
	childProject *model.Project,
	child *model.WorkItem,
	oldParent *model.WorkItem,
	oldParentProject *model.Project,
) {
	childDisplayID := workItemDisplayID(child, childProject)
	newParentDisplayID := workItemDisplayID(parent, parentProject)

	if oldParent != nil {
		oldParentDisplayID := workItemDisplayID(oldParent, oldParentProject)
		s.recordEventWithMetadata(ctx, oldParent.ID, info, "sub_item_removed", model.VisibilityInternal, map[string]interface{}{
			"child_id":         child.ID.String(),
			"child_display_id": childDisplayID,
			"child_title":      child.Title,
		})
		s.recordEventWithMetadata(ctx, parent.ID, info, "sub_item_added", model.VisibilityInternal, map[string]interface{}{
			"child_id":         child.ID.String(),
			"child_display_id": childDisplayID,
			"child_title":      child.Title,
		})
		s.recordEventWithMetadata(ctx, child.ID, info, "parent_changed", model.VisibilityInternal, map[string]interface{}{
			"old_parent_id":         oldParent.ID.String(),
			"old_parent_display_id": oldParentDisplayID,
			"old_parent_title":      oldParent.Title,
			"new_parent_id":         parent.ID.String(),
			"new_parent_display_id": newParentDisplayID,
			"new_parent_title":      parent.Title,
		})
		return
	}

	s.recordEventWithMetadata(ctx, parent.ID, info, "sub_item_added", model.VisibilityInternal, map[string]interface{}{
		"child_id":         child.ID.String(),
		"child_display_id": childDisplayID,
		"child_title":      child.Title,
	})
	s.recordEventWithMetadata(ctx, child.ID, info, "parent_set", model.VisibilityInternal, map[string]interface{}{
		"parent_id":         parent.ID.String(),
		"parent_display_id": newParentDisplayID,
		"parent_title":      parent.Title,
	})
}

func (s *WorkItemService) recordParentRemovedEvents(
	ctx context.Context,
	info *model.AuthInfo,
	parentID uuid.UUID,
	parentDisplayID string,
	parentTitle string,
	childID uuid.UUID,
	childDisplayID string,
	childTitle string,
) {
	s.recordEventWithMetadata(ctx, parentID, info, "sub_item_removed", model.VisibilityInternal, map[string]interface{}{
		"child_id":         childID.String(),
		"child_display_id": childDisplayID,
		"child_title":      childTitle,
	})
	s.recordEventWithMetadata(ctx, childID, info, "parent_removed", model.VisibilityInternal, map[string]interface{}{
		"parent_id":         parentID.String(),
		"parent_display_id": parentDisplayID,
		"parent_title":      parentTitle,
	})
}

// enrichWorkItemsWithHierarchy populates SubItemSummary, BlockerSummary, OpenFindingsCount and Parent on items in batched
// repository queries, redacting Parent and ParentID whenever the caller lacks read access
// to the parent's project.
func (s *WorkItemService) enrichWorkItemsWithHierarchy(ctx context.Context, info *model.AuthInfo, items []model.WorkItem) {
	if len(items) == 0 {
		return
	}

	itemIDs := make([]uuid.UUID, len(items))
	for i := range items {
		itemIDs[i] = items[i].ID
	}

	if subSummaries, err := s.items.GetSubItemSummaries(ctx, itemIDs); err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to load sub-item summaries")
	} else {
		for i := range items {
			if summary, ok := subSummaries[items[i].ID]; ok && summary.Total > 0 {
				sCopy := summary
				items[i].SubItemSummary = &sCopy
			}
		}
	}

	if blockerSummaries, err := s.items.GetBlockerSummaries(ctx, itemIDs); err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to load blocker summaries")
	} else {
		for i := range items {
			items[i].BlockerSummary = blockerSummaries[items[i].ID]
		}
	}

	s.fillOpenFindingsCounts(ctx, items)

	parentSummaries, err := s.items.GetParentSummaries(ctx, itemIDs)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to load parent summaries")
		if !isPrivilegedAuth(info) {
			for i := range items {
				items[i].ParentID = nil
				items[i].Parent = nil
			}
		}
		return
	}

	if isPrivilegedAuth(info) {
		for i := range items {
			if ps, ok := parentSummaries[items[i].ID]; ok {
				psCopy := ps
				items[i].Parent = &psCopy
			} else {
				items[i].ParentID = nil
				items[i].Parent = nil
			}
		}
		return
	}

	if info == nil {
		for i := range items {
			items[i].ParentID = nil
			items[i].Parent = nil
		}
		return
	}

	parentProjByItem := s.resolveParentProjectIDs(ctx, items, parentSummaries)
	parentProjectIDs := make([]uuid.UUID, 0, len(parentProjByItem))
	seenProj := make(map[uuid.UUID]bool, len(parentProjByItem))
	for _, pid := range parentProjByItem {
		if !seenProj[pid] {
			seenProj[pid] = true
			parentProjectIDs = append(parentProjectIDs, pid)
		}
	}

	var roles map[uuid.UUID]string
	if len(parentProjectIDs) > 0 {
		roles, err = s.members.GetRolesForUser(ctx, info.UserID, parentProjectIDs)
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("failed to load parent project roles")
			for i := range items {
				items[i].ParentID = nil
				items[i].Parent = nil
			}
			return
		}
	}

	for i := range items {
		ps, hasParent := parentSummaries[items[i].ID]
		parentProjID, hasProj := parentProjByItem[items[i].ID]
		if !hasParent || !hasProj || !isReadRole(roles[parentProjID]) {
			items[i].ParentID = nil
			items[i].Parent = nil
			continue
		}
		psCopy := ps
		items[i].Parent = &psCopy
	}
}

// resolveParentProjectIDs resolves the parent's project ID for each item in parentSummaries,
// caching project lookups by child project ID and (namespaceID, projectKey) so list responses
// do not issue per-item queries.
func (s *WorkItemService) resolveParentProjectIDs(
	ctx context.Context,
	items []model.WorkItem,
	parentSummaries map[uuid.UUID]model.ParentSummary,
) map[uuid.UUID]uuid.UUID {
	result := make(map[uuid.UUID]uuid.UUID, len(parentSummaries))
	if len(parentSummaries) == 0 {
		return result
	}

	childProjects := make(map[uuid.UUID]*model.Project)
	parentProjectCache := make(map[string]uuid.UUID)

	for i := range items {
		ps, ok := parentSummaries[items[i].ID]
		if !ok {
			continue
		}
		childProj, cached := childProjects[items[i].ProjectID]
		if !cached {
			p, err := s.projects.GetByID(ctx, items[i].ProjectID)
			if err != nil {
				continue
			}
			childProj = p
			childProjects[items[i].ProjectID] = p
		}

		if childProj.Key == ps.ProjectKey {
			result[items[i].ID] = childProj.ID
			continue
		}

		nsKey := ""
		if childProj.NamespaceID != nil {
			nsKey = childProj.NamespaceID.String()
		}
		cacheKey := nsKey + ":" + ps.ProjectKey
		if pid, ok := parentProjectCache[cacheKey]; ok {
			result[items[i].ID] = pid
			continue
		}

		var (
			parentProj *model.Project
			err        error
		)
		if childProj.NamespaceID != nil {
			parentProj, err = s.projects.GetByKeyAndNamespace(ctx, *childProj.NamespaceID, ps.ProjectKey)
		} else {
			parentProj, err = s.projects.GetByKey(ctx, ps.ProjectKey)
		}
		if err != nil {
			continue
		}
		parentProjectCache[cacheKey] = parentProj.ID
		result[items[i].ID] = parentProj.ID
	}

	return result
}

func (s *WorkItemService) getSubItemDetail(ctx context.Context, parentID, childID uuid.UUID) (*model.SubItemDetail, error) {
	children, err := s.items.ListSubItems(ctx, parentID)
	if err != nil {
		return nil, fmt.Errorf("fetching sub-item detail: %w", err)
	}
	for i := range children {
		if children[i].ID == childID {
			detail := []model.SubItemDetail{children[i]}
			s.attachSubItemBlockerSummaries(ctx, detail)
			return &detail[0], nil
		}
	}
	return nil, model.ErrNotFound
}

// attachSubItemBlockerSummaries fills each sub-item's open-blocker count in one batched
// query, so a blocked child's row can show its badge. A failed lookup leaves the counts at
// zero and is only logged, as enrichWorkItemsWithHierarchy does for the item lists.
func (s *WorkItemService) attachSubItemBlockerSummaries(ctx context.Context, items []model.SubItemDetail) {
	if len(items) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	summaries, err := s.items.GetBlockerSummaries(ctx, ids)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to load sub-item blocker summaries")
		return
	}
	for i := range items {
		items[i].BlockerSummary = summaries[items[i].ID]
	}
}

func (s *WorkItemService) readableProjectsForItems(
	ctx context.Context,
	info *model.AuthInfo,
	homeProjectID uuid.UUID,
	projectIDs []uuid.UUID,
) (map[uuid.UUID]bool, error) {
	if isPrivilegedAuth(info) {
		return nil, nil
	}

	readable := map[uuid.UUID]bool{homeProjectID: true}
	var toCheck []uuid.UUID
	seen := map[uuid.UUID]bool{homeProjectID: true}
	for _, pid := range projectIDs {
		if !seen[pid] {
			seen[pid] = true
			toCheck = append(toCheck, pid)
		}
	}
	if len(toCheck) == 0 {
		return readable, nil
	}

	roles, err := s.members.GetRolesForUser(ctx, info.UserID, toCheck)
	if err != nil {
		return nil, fmt.Errorf("checking child project memberships: %w", err)
	}
	for _, pid := range toCheck {
		if isReadRole(roles[pid]) {
			readable[pid] = true
		}
	}
	return readable, nil
}

func (s *WorkItemService) requireReadAccess(ctx context.Context, info *model.AuthInfo, projectID uuid.UUID) error {
	return s.requireRole(ctx, info, projectID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleViewer)
}

func (s *WorkItemService) hasReadAccess(ctx context.Context, info *model.AuthInfo, projectID uuid.UUID) (bool, error) {
	if isPrivilegedAuth(info) {
		return true, nil
	}
	if info == nil {
		return false, nil
	}
	member, err := s.members.GetByProjectAndUser(ctx, projectID, info.UserID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("checking project membership: %w", err)
	}
	return isReadRole(member.Role), nil
}

func isPrivilegedAuth(info *model.AuthInfo) bool {
	return info != nil && (info.GlobalRole == model.RoleAdmin || info.IsSystemKey())
}

func isReadRole(role string) bool {
	switch role {
	case model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleViewer:
		return true
	}
	return false
}

func projectsInSameNamespace(a, b *model.Project) bool {
	if a.ID == b.ID {
		return true
	}
	if a.NamespaceID == nil && b.NamespaceID == nil {
		return true
	}
	if a.NamespaceID == nil || b.NamespaceID == nil {
		return false
	}
	return *a.NamespaceID == *b.NamespaceID
}

func workItemDisplayID(item *model.WorkItem, project *model.Project) string {
	if item.DisplayID != "" {
		return item.DisplayID
	}
	if project != nil && project.Key != "" && item.ItemNumber > 0 {
		return fmt.Sprintf("%s-%d", project.Key, item.ItemNumber)
	}
	return ""
}
