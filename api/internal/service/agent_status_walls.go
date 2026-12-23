package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

var (
	errAgentMovesItemsOff = model.NewKeyedError(model.ErrForbidden, "agent_moves_items_off",
		"Agents don't move items on this workflow.", nil)
	errAgentStatusUnresolved = model.NewKeyedError(model.ErrForbidden, "agent_status_unresolved",
		"Weaver couldn't check this status change, so an agent can't make it.", nil)
)

// statusChange is an item's workflow, status and category before and after a
// whole update request.
type statusChange struct {
	OldWorkflow, NewWorkflow *model.Workflow
	OldStatus, NewStatus     string
	OldCategory, NewCategory string
}

// checkAgentStatusChange refuses an agent user's update that a status wall
// stands against, and one whose effect on the status can't be told. It returns
// the change it let through, which the update must write as it is: looking the
// workflow up again could give an answer nothing checked. For anyone else, and
// for an update that names neither a new status nor a new type, it looks
// nothing up and returns nil. Call it before the update writes or records
// anything.
func (s *WorkItemService) checkAgentStatusChange(ctx context.Context, info *model.AuthInfo, project *model.Project, item *model.WorkItem, input UpdateWorkItemInput) (*statusChange, error) {
	if !info.IsAgent() {
		return nil, nil
	}
	newStatus := input.Status != nil && *input.Status != item.Status
	newType := input.Type != nil && *input.Type != item.Type
	if !newStatus && !newType {
		return nil, nil
	}
	change, err := s.resolveStatusChange(ctx, project, item, input)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("work_item_id", item.ID.String()).
			Msg("refusing an agent's status change that could not be resolved")
		return nil, errAgentStatusUnresolved
	}
	if err := agentStatusWalls(info, project, change); err != nil {
		return nil, err
	}
	return change, nil
}

// agentStartingStatus is startingStatus for an agent user's create. It never
// guesses, so an agent can't start an item on a status that is done on the
// item's real workflow: a workflow or an initial status that can't be read
// refuses the create.
func (s *WorkItemService) agentStartingStatus(ctx context.Context, project *model.Project, itemType, requested string) (*uuid.UUID, string, error) {
	unresolved := func(err error) (*uuid.UUID, string, error) {
		log.Ctx(ctx).Warn().Err(err).Str("project_id", project.ID.String()).Str("type", itemType).
			Msg("refusing an agent's new item whose status could not be resolved")
		return nil, "", errAgentStatusUnresolved
	}
	wf, err := NewItemWorkflowResolver(s.typeWorkflows, s.workflows).For(ctx, project, itemType)
	if err != nil {
		return unresolved(err)
	}
	if requested != "" {
		if err := validateInitialStatus(requested, wf.Statuses); err != nil {
			return nil, "", err
		}
		return &wf.ID, requested, nil
	}
	initial, err := s.workflows.GetInitialStatus(ctx, wf.ID)
	if err != nil {
		return unresolved(fmt.Errorf("the workflow's initial status: %w", err))
	}
	return &wf.ID, initial.Name, nil
}

// resolveStatusChange works out what input does to item's status. Unlike
// resolveWorkflowID, it never guesses: only a type with no mapping takes the
// project's default workflow, and any other failed lookup is an error, as is a
// status its workflow doesn't have.
func (s *WorkItemService) resolveStatusChange(ctx context.Context, project *model.Project, item *model.WorkItem, input UpdateWorkItemInput) (*statusChange, error) {
	workflows := NewItemWorkflowResolver(s.typeWorkflows, s.workflows)
	oldWF, err := workflows.For(ctx, project, item.Type)
	if err != nil {
		return nil, fmt.Errorf("the workflow before the change: %w", err)
	}
	newWF := oldWF
	if input.Type != nil && *input.Type != item.Type {
		if newWF, err = workflows.For(ctx, project, *input.Type); err != nil {
			return nil, fmt.Errorf("the workflow after the change: %w", err)
		}
	}

	c := &statusChange{OldWorkflow: oldWF, NewWorkflow: newWF, OldStatus: item.Status, NewStatus: item.Status}
	if input.Status != nil {
		c.NewStatus = *input.Status
	} else if _, err := workflowStatusCategory(newWF, item.Status); err != nil {
		// The update resets a status the new workflow lacks to its initial one.
		initial, err := s.workflows.GetInitialStatus(ctx, newWF.ID)
		if err != nil {
			return nil, fmt.Errorf("the new workflow's initial status: %w", err)
		}
		c.NewStatus = initial.Name
	}

	if c.OldCategory, err = workflowStatusCategory(oldWF, c.OldStatus); err != nil {
		return nil, fmt.Errorf("the category before the change: %w", err)
	}
	if c.NewCategory, err = workflowStatusCategory(newWF, c.NewStatus); err != nil {
		return nil, fmt.Errorf("the category after the change: %w", err)
	}
	return c, nil
}

// workflowStatusCategory is the category of the status called name in wf, or
// model.ErrNotFound when wf has no such status.
func workflowStatusCategory(wf *model.Workflow, name string) (string, error) {
	for _, st := range wf.Statuses {
		if st.Name == name {
			return st.Category, nil
		}
	}
	return "", fmt.Errorf("workflow %s has no status %q: %w", wf.ID, name, model.ErrNotFound)
}

// agentStatusWalls refuses an agent user a change on, out of or into a workflow
// whose agent_moves_items is off, and one that finishes or cancels the item
// while the project keeps that for people. A change of type that leaves the
// workflow and the status alone passes.
func agentStatusWalls(info *model.AuthInfo, project *model.Project, c *statusChange) error {
	if !info.IsAgent() {
		return nil
	}
	renamed := c.OldStatus != c.NewStatus
	if !renamed && c.OldWorkflow.ID == c.NewWorkflow.ID {
		return nil
	}
	if !c.OldWorkflow.AgentMovesItems || !c.NewWorkflow.AgentMovesItems {
		return errAgentMovesItemsOff
	}
	ends := c.NewCategory == model.CategoryDone || c.NewCategory == model.CategoryCancelled
	if ends && (renamed || c.OldCategory != c.NewCategory) {
		return requirePerson(info, project, AgentActDone)
	}
	return nil
}
