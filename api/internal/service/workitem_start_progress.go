package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// StartProgress moves a work item whose status is in the to-do category to
// the first in-progress status, by workflow position, that its workflow
// allows from the current status. It returns the status it moved to, or ""
// when it left the item alone: the status isn't a to-do one, no workflow
// resolves, or no in-progress status is reachable. The move goes through
// Update, which checks the caller's role and records history, notifications
// and SLA as a manual edit would. An agent start calls it once loom has
// accepted the session.
func (s *WorkItemService) StartProgress(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (string, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return "", fmt.Errorf("moving work item to in progress: %w", err)
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return "", fmt.Errorf("moving work item to in progress: %w", err)
	}
	wfID, err := s.resolveWorkflowID(ctx, project.ID, item.Type, project.DefaultWorkflowID)
	if errors.Is(err, model.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("resolving workflow: %w", err)
	}
	category, err := s.workflows.GetStatusCategory(ctx, wfID, item.Status)
	if errors.Is(err, model.ErrNotFound) {
		return "", nil // the status isn't in the workflow: nothing to move from
	}
	if err != nil {
		return "", fmt.Errorf("reading status category: %w", err)
	}
	if category != model.CategoryTodo {
		return "", nil
	}
	statuses, err := s.workflows.ListStatuses(ctx, wfID)
	if err != nil {
		return "", fmt.Errorf("listing workflow statuses: %w", err)
	}
	statuses = slices.Clone(statuses)
	slices.SortStableFunc(statuses, func(a, b model.WorkflowStatus) int { return a.Position - b.Position })
	for _, st := range statuses {
		if st.Category != model.CategoryInProgress {
			continue
		}
		ok, err := s.workflows.ValidateTransition(ctx, wfID, item.Status, st.Name)
		if err != nil {
			return "", fmt.Errorf("validating transition: %w", err)
		}
		if !ok {
			continue
		}
		name := st.Name
		if _, err := s.Update(ctx, info, projectKey, itemNumber, UpdateWorkItemInput{Status: &name}); err != nil {
			return "", fmt.Errorf("moving work item to in progress: %w", err)
		}
		return name, nil
	}
	log.Ctx(ctx).Warn().Str("work_item_id", item.ID.String()).Str("status", item.Status).
		Msg("no in-progress status is reachable from the item's status; leaving it")
	return "", nil
}
