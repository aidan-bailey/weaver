package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// RelationsForItems returns the relations that touch a page of work items,
// with the items at their ends that are not on the page. An end on the page is
// readable because the list that produced the page already authorized it; any
// other end is readable to a privileged caller, or to one holding a non-customer
// membership in its project. A relation with an unreadable end is left out, so
// no relation reveals an item the caller cannot read. Neither returned slice is
// nil.
func (s *WorkItemService) RelationsForItems(ctx context.Context, info *model.AuthInfo, items []model.WorkItem) (*model.ItemRelations, error) {
	out := &model.ItemRelations{
		Relations:    []model.WorkItemRelation{},
		RelatedItems: []model.RelationItem{},
	}
	if len(items) == 0 {
		return out, nil
	}

	onPage := make(map[uuid.UUID]bool, len(items))
	ids := make([]uuid.UUID, len(items))
	for i := range items {
		onPage[items[i].ID] = true
		ids[i] = items[i].ID
	}

	touching, err := s.relations.ListTouchingItems(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("listing relations for items: %w", err)
	}

	// Off-page ends need a read check; collect their distinct projects.
	var offPageProjects []uuid.UUID
	seenProject := map[uuid.UUID]bool{}
	for i := range touching {
		for _, end := range []*model.RelationItem{&touching[i].Source, &touching[i].Target} {
			if !onPage[end.ID] && !seenProject[end.ProjectID] {
				seenProject[end.ProjectID] = true
				offPageProjects = append(offPageProjects, end.ProjectID)
			}
		}
	}

	var roles map[uuid.UUID]string
	if info != nil && !isPrivilegedAuth(info) && len(offPageProjects) > 0 {
		roles, err = s.members.GetRolesForUser(ctx, info.UserID, offPageProjects)
		if err != nil {
			return nil, fmt.Errorf("checking related item projects: %w", err)
		}
	}

	readable := func(end model.RelationItem) bool {
		return onPage[end.ID] || isPrivilegedAuth(info) || isReadRole(roles[end.ProjectID])
	}

	listed := map[uuid.UUID]bool{}
	for i := range touching {
		rel := &touching[i]
		if !readable(rel.Source) || !readable(rel.Target) {
			continue
		}
		out.Relations = append(out.Relations, rel.WorkItemRelation)
		for _, end := range []model.RelationItem{rel.Source, rel.Target} {
			if onPage[end.ID] || listed[end.ID] {
				continue
			}
			listed[end.ID] = true
			out.RelatedItems = append(out.RelatedItems, end)
		}
	}
	return out, nil
}

// FillStatusCategories sets each item's StatusCategory from its workflow. An
// item whose status is missing from the workflow gets "".
func (s *WorkItemService) FillStatusCategories(ctx context.Context, items []model.WorkItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	categories, err := s.items.CategoriesFor(ctx, ids)
	if err != nil {
		return fmt.Errorf("loading status categories: %w", err)
	}
	for i := range items {
		items[i].StatusCategory = categories[items[i].ID]
	}
	return nil
}
