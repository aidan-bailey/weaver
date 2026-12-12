package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them.

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// TestDB_ListAllStatuses_EverySystemWorkflowBuiltInWins pins the status
// pool the workflow editors offer: every system workflow's statuses, one row
// per name, a built-in workflow's row first and then the oldest workflow's,
// and never a project workflow's.
func TestDB_ListAllStatuses_EverySystemWorkflowBuiltInWins(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	ctx := context.Background()
	repo := NewWorkflowRepository(db)

	create := func(projectID *uuid.UUID, name string, statuses ...model.WorkflowStatus) {
		t.Helper()
		wf := &model.Workflow{ID: uuid.New(), ProjectID: projectID, Name: name, Statuses: statuses}
		if err := repo.Create(ctx, wf); err != nil {
			t.Fatalf("creating %s: %v", name, err)
		}
	}
	status := func(name, displayName, category string, position int) model.WorkflowStatus {
		return model.WorkflowStatus{Name: name, DisplayName: displayName, Category: category, Position: position}
	}

	create(nil, "Dev Workflow",
		status("backlog", "Backlog", model.CategoryTodo, 0),
		status("triage", "Triage", model.CategoryTodo, 1),
		status("in_progress", "Implement", model.CategoryInProgress, 2),
	)
	create(nil, "Later Workflow",
		status("open", "Open", model.CategoryTodo, 0),
		status("triage", "Triage Later", model.CategoryTodo, 1),
	)
	create(&w.P1, "Project only",
		status("open", "Open", model.CategoryTodo, 0),
		status("project_only", "Project Only", model.CategoryInProgress, 1),
	)

	// The built-in workflows are seeded last, so only their is_default, not
	// their age, can put "In Progress" ahead of Dev Workflow's "Implement".
	if err := service.NewWorkflowService(repo).SeedDefaultWorkflows(ctx); err != nil {
		t.Fatalf("seeding the built-in workflows: %v", err)
	}

	pool, err := repo.ListAllStatuses(ctx)
	if err != nil {
		t.Fatalf("ListAllStatuses: %v", err)
	}
	byName := map[string]model.WorkflowStatus{}
	for _, s := range pool {
		if _, dup := byName[s.Name]; dup {
			t.Errorf("status %q appears more than once in the pool", s.Name)
		}
		byName[s.Name] = s
	}

	if got, ok := byName["triage"]; !ok {
		t.Errorf("triage is missing from the pool; a custom system workflow's status must be offered")
	} else if got.DisplayName != "Triage" || got.Category != model.CategoryTodo {
		t.Errorf("triage = %q (%s), want the earlier workflow's \"Triage\" (todo)", got.DisplayName, got.Category)
	}
	if got := byName["in_progress"].DisplayName; got != "In Progress" {
		t.Errorf("in_progress display name = %q, want the built-in \"In Progress\"", got)
	}
	if _, ok := byName["project_only"]; ok {
		t.Errorf("project_only is in the pool; a project workflow's statuses must not be")
	}
}
