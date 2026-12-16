package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// resolverTypeWorkflows is a ProjectTypeWorkflowRepository that answers one
// type's mapping, model.ErrNotFound for any other, or err when set.
type resolverTypeWorkflows struct {
	ProjectTypeWorkflowRepository
	itemType   string
	workflowID uuid.UUID
	err        error
}

func (r *resolverTypeWorkflows) GetByProjectAndType(_ context.Context, projectID uuid.UUID, itemType string) (*model.ProjectTypeWorkflow, error) {
	if r.err != nil {
		return nil, r.err
	}
	if itemType != r.itemType {
		return nil, model.ErrNotFound
	}
	return &model.ProjectTypeWorkflow{ProjectID: projectID, WorkItemType: itemType, WorkflowID: r.workflowID}, nil
}

// resolverWorkflows answers workflows by ID, model.ErrNotFound for an unknown one.
type resolverWorkflows struct {
	byID map[uuid.UUID]*model.Workflow
}

func (r *resolverWorkflows) GetByID(_ context.Context, id uuid.UUID) (*model.Workflow, error) {
	if wf, ok := r.byID[id]; ok {
		return wf, nil
	}
	return nil, model.ErrNotFound
}

func TestItemWorkflowResolver(t *testing.T) {
	mapped := &model.Workflow{ID: uuid.New(), Name: "Mapped"}
	fallback := &model.Workflow{ID: uuid.New(), Name: "Default"}
	workflows := &resolverWorkflows{byID: map[uuid.UUID]*model.Workflow{mapped.ID: mapped, fallback.ID: fallback}}
	project := &model.Project{ID: uuid.New(), DefaultWorkflowID: &fallback.ID}

	t.Run("the type's mapping wins over the project default", func(t *testing.T) {
		r := NewItemWorkflowResolver(&resolverTypeWorkflows{itemType: "bug", workflowID: mapped.ID}, workflows)
		got, err := r.For(context.Background(), project, "bug")
		if err != nil || got.ID != mapped.ID {
			t.Fatalf("For = %v, %v; want the mapped workflow", got, err)
		}
	})

	t.Run("with no mapping the project default is used", func(t *testing.T) {
		r := NewItemWorkflowResolver(&resolverTypeWorkflows{itemType: "bug", workflowID: mapped.ID}, workflows)
		got, err := r.For(context.Background(), project, "task")
		if err != nil || got.ID != fallback.ID {
			t.Fatalf("For = %v, %v; want the default workflow", got, err)
		}
	})

	t.Run("with neither the answer is ErrNotFound", func(t *testing.T) {
		r := NewItemWorkflowResolver(&resolverTypeWorkflows{itemType: "bug", workflowID: mapped.ID}, workflows)
		_, err := r.For(context.Background(), &model.Project{ID: uuid.New()}, "task")
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want model.ErrNotFound", err)
		}
	})

	t.Run("a mapped workflow that no longer exists is ErrNotFound", func(t *testing.T) {
		r := NewItemWorkflowResolver(&resolverTypeWorkflows{itemType: "bug", workflowID: uuid.New()}, workflows)
		_, err := r.For(context.Background(), project, "bug")
		if !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want model.ErrNotFound", err)
		}
	})

	t.Run("a failed mapping read is returned, not read as no mapping", func(t *testing.T) {
		boom := errors.New("connection reset")
		r := NewItemWorkflowResolver(&resolverTypeWorkflows{err: boom}, workflows)
		_, err := r.For(context.Background(), project, "bug")
		if !errors.Is(err, boom) || errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want the mapping read's error", err)
		}
	})
}
