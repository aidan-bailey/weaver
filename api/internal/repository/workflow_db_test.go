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

// TestDB_Workflow_AgentSettingsRoundTrip pins that agent_moves_items and
// merged_status are written by Create, Update and
// ReplaceStatusesAndTransitions and come back from each of the five reads.
func TestDB_Workflow_AgentSettingsRoundTrip(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	ctx := context.Background()
	repo := NewWorkflowRepository(db)

	merged := "done"
	wf := &model.Workflow{
		ID: uuid.New(), ProjectID: &w.P1, Name: "Agent Settings Round Trip", IsDefault: true,
		AgentMovesItems: true, MergedStatus: &merged,
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 1},
		},
	}
	if err := repo.Create(ctx, wf); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// settings reports what every read returns for wf.
	settings := func(want bool, wantMerged *string) {
		t.Helper()
		check := func(read string, got *model.Workflow) {
			t.Helper()
			if got.AgentMovesItems != want {
				t.Errorf("%s: AgentMovesItems = %v, want %v", read, got.AgentMovesItems, want)
			}
			switch {
			case wantMerged == nil && got.MergedStatus != nil:
				t.Errorf("%s: MergedStatus = %q, want nil", read, *got.MergedStatus)
			case wantMerged != nil && (got.MergedStatus == nil || *got.MergedStatus != *wantMerged):
				t.Errorf("%s: MergedStatus = %v, want %q", read, got.MergedStatus, *wantMerged)
			}
		}
		find := func(read string, list []model.Workflow, err error) {
			t.Helper()
			if err != nil {
				t.Fatalf("%s: %v", read, err)
			}
			for i := range list {
				if list[i].ID == wf.ID {
					check(read, &list[i])
					return
				}
			}
			t.Errorf("%s did not return the workflow", read)
		}

		byID, err := repo.GetByID(ctx, wf.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		check("GetByID", byID)

		byName, err := repo.GetDefaultByName(ctx, wf.Name)
		if err != nil {
			t.Fatalf("GetDefaultByName: %v", err)
		}
		check("GetDefaultByName", byName)

		onlyProject, err := repo.ListProjectOnly(ctx, w.P1)
		find("ListProjectOnly", onlyProject, err)
		byProject, err := repo.ListByProject(ctx, w.P1)
		find("ListByProject", byProject, err)

		// List reads system-wide workflows, so check it with a system copy.
		sys := &model.Workflow{
			ID: uuid.New(), Name: "System " + wf.Name,
			AgentMovesItems: want, MergedStatus: wantMerged,
			Statuses: []model.WorkflowStatus{
				{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
				{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 1},
			},
		}
		if err := repo.Create(ctx, sys); err != nil {
			t.Fatalf("Create system copy: %v", err)
		}
		system, err := repo.List(ctx)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		found := false
		for i := range system {
			if system[i].ID == sys.ID {
				found = true
				check("List", &system[i])
			}
		}
		if !found {
			t.Errorf("List did not return the system workflow")
		}
		if err := repo.Delete(ctx, sys.ID); err != nil {
			t.Fatalf("deleting the system copy: %v", err)
		}
	}

	settings(true, &merged)

	// Update writes both settings, and a nil merged status stores NULL.
	wf.AgentMovesItems = false
	wf.MergedStatus = nil
	if err := repo.Update(ctx, wf); err != nil {
		t.Fatalf("Update: %v", err)
	}
	settings(false, nil)

	// ReplaceStatusesAndTransitions writes them too.
	open := "open"
	wf.AgentMovesItems = true
	wf.MergedStatus = &open
	if err := repo.ReplaceStatusesAndTransitions(ctx, wf); err != nil {
		t.Fatalf("ReplaceStatusesAndTransitions: %v", err)
	}
	settings(true, &open)
}
