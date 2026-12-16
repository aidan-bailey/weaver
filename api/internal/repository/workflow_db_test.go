package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"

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

// TestDB_Workflow_UnknownMergedStatusLeavesTheStoredWorkflow pins that a
// WorkflowService.Update whose merged_status names a status the workflow lacks
// is refused and leaves the stored workflow as it was. The service refuses
// before it calls the repository's write, so what this proves is that no
// earlier step of Update (a settings change sent beside the bad value, or a
// status replace) reaches the database either; the refusal itself is the
// service and handler tests' subject.
func TestDB_Workflow_UnknownMergedStatusLeavesTheStoredWorkflow(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	ctx := context.Background()
	repo := NewWorkflowRepository(db)
	svc := service.NewWorkflowService(repo)

	merged := "done"
	wf := &model.Workflow{
		ID: uuid.New(), ProjectID: &w.P1, Name: "Merged Status Refusal",
		AgentMovesItems: true, MergedStatus: &merged,
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 1},
		},
	}
	if err := repo.Create(ctx, wf); err != nil {
		t.Fatalf("Create: %v", err)
	}

	unchanged := func(when string) {
		t.Helper()
		got, err := repo.GetByID(ctx, wf.ID)
		if err != nil {
			t.Fatalf("%s: GetByID: %v", when, err)
		}
		if got.MergedStatus == nil || *got.MergedStatus != "done" {
			t.Errorf("%s: merged status = %v, want done", when, got.MergedStatus)
		}
		if got.Name != "Merged Status Refusal" || !got.AgentMovesItems || len(got.Statuses) != 2 {
			t.Errorf("%s: workflow changed: name %q, agent_moves_items %v, %d statuses", when, got.Name, got.AgentMovesItems, len(got.Statuses))
		}
	}
	refused := func(when string, err error) {
		t.Helper()
		key, _ := model.ErrorKey(err)
		if !errors.Is(err, model.ErrValidation) || key != "workflow_merged_status_unknown" {
			t.Fatalf("%s: err = %v (key %q), want workflow_merged_status_unknown", when, err, key)
		}
		unchanged(when)
	}

	nope, renamed, off := "nope", "Renamed", false
	_, err := svc.Update(ctx, wf.ID, service.UpdateWorkflowInput{MergedStatus: &nope})
	refused("merged status alone", err)

	_, err = svc.Update(ctx, wf.ID, service.UpdateWorkflowInput{Name: &renamed, AgentMovesItems: &off, MergedStatus: &nope})
	refused("with a rename and agent_moves_items off", err)

	_, err = svc.Update(ctx, wf.ID, service.UpdateWorkflowInput{
		MergedStatus: &nope,
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "closed", DisplayName: "Closed", Category: model.CategoryDone, Position: 1},
		},
	})
	refused("with a status replace", err)

	// A replace that drops the stored merged status is refused the same way.
	_, err = svc.Update(ctx, wf.ID, service.UpdateWorkflowInput{
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "closed", DisplayName: "Closed", Category: model.CategoryDone, Position: 1},
		},
	})
	refused("a replace that drops the stored merged status", err)
}

// TestDB_Workflow_CreateWithActions pins that the built-in Superpowers
// Workflow and its eight actions are stored together and read back through
// TransitionActionRepository, and that an action naming a transition outside
// the workflow fails and leaves no workflow row.
func TestDB_Workflow_CreateWithActions(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	repo := NewWorkflowRepository(db)
	actionRepo := NewTransitionActionRepository(db)

	if err := service.NewWorkflowService(repo).SeedDefaultWorkflows(ctx); err != nil {
		t.Fatalf("seeding the built-in workflows: %v", err)
	}
	seeded, err := repo.GetDefaultByName(ctx, service.SuperpowersWorkflowName)
	if err != nil {
		t.Fatalf("the Superpowers Workflow was not seeded: %v", err)
	}
	full, err := repo.GetByID(ctx, seeded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !full.IsDefault || !full.AgentMovesItems || full.MergedStatus == nil || *full.MergedStatus != "done" {
		t.Errorf("stored settings = default %v, agent_moves_items %v, merged_status %v", full.IsDefault, full.AgentMovesItems, full.MergedStatus)
	}
	if len(full.Statuses) != 9 || len(full.Transitions) != 26 {
		t.Errorf("stored %d statuses and %d transitions, want 9 and 26", len(full.Statuses), len(full.Transitions))
	}

	// Each action, read back by its transition, as "from>to action_type/policy".
	var got []string
	for _, tr := range full.Transitions {
		actions, err := actionRepo.ListByTransition(ctx, tr.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range actions {
			got = append(got, tr.FromStatus+">"+tr.ToStatus+" "+a.ActionType+"/"+a.SessionPolicy)
			if a.ActionType == model.TransitionActionStartSession {
				if a.SkillName == nil || *a.SkillName != service.SuperpowersWorkflowSkill || !a.ContinueBranch || !a.Enabled {
					t.Errorf("%s>%s: start action = skill %v, continue_branch %v, enabled %v", tr.FromStatus, tr.ToStatus, a.SkillName, a.ContinueBranch, a.Enabled)
				}
			}
		}
	}
	slices.Sort(got)
	want := []string{
		"backlog>design start_session/new",
		"design>cancelled end_session/end",
		"execution>cancelled end_session/end",
		"new>design start_session/new",
		"open>design start_session/new",
		"plan>cancelled end_session/end",
		"review>cancelled end_session/end",
		"review>done end_session/end",
	}
	if !slices.Equal(got, want) {
		t.Errorf("stored actions\n got: %v\nwant: %v", got, want)
	}

	// An action must name a transition of its own workflow: a random ID, and a
	// transition of another workflow (which the foreign key would accept).
	other := full.Transitions[0].ID
	for name, transitionID := range map[string]uuid.UUID{"unknown transition": uuid.New(), "another workflow's transition": other} {
		wf := &model.Workflow{
			ID: uuid.New(), Name: "Rejected " + name,
			Statuses: []model.WorkflowStatus{
				{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
				{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 1},
			},
			Transitions: []model.WorkflowTransition{{ID: uuid.New(), FromStatus: "open", ToStatus: "done"}},
		}
		action := model.TransitionAction{
			ID: uuid.New(), TransitionID: transitionID, ActionType: model.TransitionActionEndSession,
			SessionPolicy: model.SessionPolicyEnd, ContextFields: []string{}, Enabled: true,
		}
		if err := repo.CreateWithActions(ctx, wf, []model.TransitionAction{action}); err == nil {
			t.Errorf("%s: CreateWithActions succeeded", name)
		}
		if _, err := repo.GetByID(ctx, wf.ID); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s: GetByID after the failure = %v, want ErrNotFound (no workflow row)", name, err)
		}
	}
	actions, err := actionRepo.ListByTransition(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actions {
		if a.Position != 0 {
			t.Errorf("the other workflow's transition gained action %s at position %d", a.ID, a.Position)
		}
	}

	// An action on the workflow's own transition passes the Go check and fails
	// in the database: an end_session action takes only the end policy, and the
	// table's CHECK refuses another. The valid action before it is already
	// inserted when that happens, so a leftover row would show the transaction
	// did not roll back.
	wf := &model.Workflow{
		ID: uuid.New(), Name: "Rejected by the database",
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 1},
		},
		Transitions: []model.WorkflowTransition{{ID: uuid.New(), FromStatus: "open", ToStatus: "done"}},
	}
	good := model.TransitionAction{
		ID: uuid.New(), TransitionID: wf.Transitions[0].ID, ActionType: model.TransitionActionEndSession,
		SessionPolicy: model.SessionPolicyEnd, ContextFields: []string{}, Enabled: true,
	}
	bad := good
	bad.ID, bad.Position, bad.SessionPolicy = uuid.New(), 1, model.SessionPolicyNew
	err = repo.CreateWithActions(ctx, wf, []model.TransitionAction{good, bad})
	if err == nil || !strings.Contains(err.Error(), "workflow_transition_actions_type_policy") {
		t.Fatalf("CreateWithActions with an action the table refuses = %v, want the type/policy CHECK to fail", err)
	}
	if _, err := repo.GetByID(ctx, wf.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetByID after the database failure = %v, want ErrNotFound (no workflow row)", err)
	}
	var rows int
	if err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM workflow_statuses WHERE workflow_id = $1) +
		(SELECT count(*) FROM workflow_transitions WHERE workflow_id = $1) +
		(SELECT count(*) FROM workflow_transition_actions WHERE id = ANY($2))`,
		wf.ID, pq.Array([]uuid.UUID{good.ID, bad.ID})).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Errorf("%d status, transition or action rows remain after the rolled-back create", rows)
	}
}
