package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ItemWorkflowReader is the workflow read the resolver needs
// (repository.WorkflowRepository).
type ItemWorkflowReader interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Workflow, error)
}

// ItemWorkflowResolver finds the workflow an item runs on: its type's mapping
// in the project, else the project's default.
type ItemWorkflowResolver struct {
	typeWorkflows ProjectTypeWorkflowRepository
	workflows     ItemWorkflowReader
}

// NewItemWorkflowResolver creates an ItemWorkflowResolver.
func NewItemWorkflowResolver(typeWorkflows ProjectTypeWorkflowRepository, workflows ItemWorkflowReader) *ItemWorkflowResolver {
	return &ItemWorkflowResolver{typeWorkflows: typeWorkflows, workflows: workflows}
}

// For returns the workflow, with its statuses and transitions, that an item
// of itemType in project runs on, or model.ErrNotFound when it has none: no
// mapping for the type and no project default, or a workflow since deleted.
func (r *ItemWorkflowResolver) For(ctx context.Context, project *model.Project, itemType string) (*model.Workflow, error) {
	var wfID uuid.UUID
	mapping, err := r.typeWorkflows.GetByProjectAndType(ctx, project.ID, itemType)
	switch {
	case err == nil:
		wfID = mapping.WorkflowID
	case !errors.Is(err, model.ErrNotFound):
		return nil, fmt.Errorf("resolving the work item's workflow: %w", err)
	case project.DefaultWorkflowID != nil:
		wfID = *project.DefaultWorkflowID
	default:
		return nil, fmt.Errorf("the project has no workflow for %q: %w", itemType, model.ErrNotFound)
	}
	wf, err := r.workflows.GetByID(ctx, wfID)
	if err != nil {
		return nil, fmt.Errorf("loading the work item's workflow: %w", err)
	}
	return wf, nil
}
