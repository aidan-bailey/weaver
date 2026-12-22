package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestAgentStatusWalls(t *testing.T) {
	agent := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser, Kind: model.UserKindAgent}
	person := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser, Kind: model.UserKindPerson}
	on := &model.Project{ID: uuid.New(), AgentWalls: model.AgentWalls{Done: true}, AgentWallsLoaded: true}
	off := &model.Project{ID: uuid.New(), AgentWalls: model.AgentWalls{Merge: true, Push: true, Delete: true}, AgentWallsLoaded: true}

	moves := &model.Workflow{ID: uuid.New(), AgentMovesItems: true}
	movesToo := &model.Workflow{ID: uuid.New(), AgentMovesItems: true}
	still := &model.Workflow{ID: uuid.New()}

	const (
		todo      = model.CategoryTodo
		active    = model.CategoryInProgress
		done      = model.CategoryDone
		cancelled = model.CategoryCancelled
	)
	for _, tc := range []struct {
		name    string
		project *model.Project
		change  statusChange
		want    string // the refusal's key; "" for none
	}{
		{"the same status and workflow", on, statusChange{still, still, "open", "open", todo, todo}, ""},
		{"a move with moves on", on, statusChange{moves, moves, "open", "in_progress", todo, active}, ""},
		{"a move with moves off", on, statusChange{still, still, "open", "in_progress", todo, active}, "agent_moves_items_off"},
		{"a move to done with moves off and the switch off", off, statusChange{still, still, "review", "done", active, done}, "agent_moves_items_off"},
		{"to done, switch on", on, statusChange{moves, moves, "review", "done", active, done}, "agent_done_needs_person"},
		{"to done, switch off", off, statusChange{moves, moves, "review", "done", active, done}, ""},
		{"to done, switches never read", &model.Project{ID: uuid.New()}, statusChange{moves, moves, "review", "done", active, done}, "agent_done_needs_person"},
		{"to cancelled, switch on", on, statusChange{moves, moves, "open", "cancelled", todo, cancelled}, "agent_done_needs_person"},
		{"reopening", on, statusChange{moves, moves, "done", "in_progress", done, active}, ""},
		{"between two done statuses, switch on", on, statusChange{moves, moves, "done", "closed", done, done}, "agent_done_needs_person"},
		{"a type change whose kept status is done in the new workflow", on, statusChange{moves, movesToo, "done-ish", "done-ish", active, done}, "agent_done_needs_person"},
		{"the same with the switch off", off, statusChange{moves, movesToo, "done-ish", "done-ish", active, done}, ""},
		{"a type change between workflows that keeps a done status", on, statusChange{moves, movesToo, "done", "done", done, done}, ""},
		{"a type change out of a workflow with moves off", on, statusChange{still, moves, "open", "open", todo, todo}, "agent_moves_items_off"},
		{"a type change into a workflow with moves off", on, statusChange{moves, still, "open", "open", todo, todo}, "agent_moves_items_off"},
		{"a type change between workflows with moves on, still open", on, statusChange{moves, movesToo, "open", "open", todo, todo}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := agentStatusWalls(agent, tc.project, &tc.change)
			if tc.want == "" {
				if err != nil {
					t.Errorf("an agent: %v, want nil", err)
				}
			} else if key, _ := model.ErrorKey(err); key != tc.want || !errors.Is(err, model.ErrForbidden) {
				t.Errorf("an agent: %v, want a forbidden %s", err, tc.want)
			}
			if err := agentStatusWalls(person, tc.project, &tc.change); err != nil {
				t.Errorf("a person: %v, want nil", err)
			}
		})
	}
}

func TestResolveStatusChange_Strict(t *testing.T) {
	status := func(name, category string, position int) model.WorkflowStatus {
		return model.WorkflowStatus{Name: name, Category: category, Position: position}
	}
	def := &model.Workflow{ID: uuid.New(), Name: "Default", Statuses: []model.WorkflowStatus{
		status("open", model.CategoryTodo, 0), status("done-ish", model.CategoryInProgress, 1), status("done", model.CategoryDone, 2)}}
	bugs := &model.Workflow{ID: uuid.New(), Name: "Bugs", Statuses: []model.WorkflowStatus{
		status("new", model.CategoryTodo, 0), status("done-ish", model.CategoryDone, 1)}}
	empty := &model.Workflow{ID: uuid.New(), Name: "Empty"}

	project := &model.Project{ID: uuid.New(), DefaultWorkflowID: &def.ID}
	// Only a bug has a workflow of its own.
	bugsTo := func(id uuid.UUID) *resolverTypeWorkflows {
		return &resolverTypeWorkflows{itemType: "bug", workflowID: id}
	}
	str := func(s string) *string { return &s }
	boom := errors.New("connection refused")

	for _, tc := range []struct {
		name     string
		project  *model.Project
		mappings *resolverTypeWorkflows
		itemType string
		status   string
		input    UpdateWorkItemInput
		want     *statusChange // nil: an error
		wantErr  error         // what the error wraps, when it matters
	}{
		{name: "a missing mapping takes the default", project: project, mappings: bugsTo(bugs.ID), itemType: "task", status: "open",
			input: UpdateWorkItemInput{Status: str("done")},
			want:  &statusChange{def, def, "open", "done", model.CategoryTodo, model.CategoryDone}},
		{name: "a mapped type takes its own workflow", project: project, mappings: bugsTo(bugs.ID), itemType: "bug", status: "new",
			input: UpdateWorkItemInput{Status: str("done-ish")},
			want:  &statusChange{bugs, bugs, "new", "done-ish", model.CategoryTodo, model.CategoryDone}},
		{name: "a type change keeps a status both have, each with its own category", project: project, mappings: bugsTo(bugs.ID), itemType: "task", status: "done-ish",
			input: UpdateWorkItemInput{Type: str("bug")},
			want:  &statusChange{def, bugs, "done-ish", "done-ish", model.CategoryInProgress, model.CategoryDone}},
		{name: "a status the new workflow lacks becomes its initial one", project: project, mappings: bugsTo(bugs.ID), itemType: "task", status: "open",
			input: UpdateWorkItemInput{Type: str("bug")},
			want:  &statusChange{def, bugs, "open", "new", model.CategoryTodo, model.CategoryTodo}},
		{name: "a type and a status together", project: project, mappings: bugsTo(bugs.ID), itemType: "task", status: "open",
			input: UpdateWorkItemInput{Type: str("bug"), Status: str("done-ish")},
			want:  &statusChange{def, bugs, "open", "done-ish", model.CategoryTodo, model.CategoryDone}},

		{name: "a mapping lookup that fails", project: project, mappings: &resolverTypeWorkflows{err: boom}, itemType: "task", status: "open",
			input: UpdateWorkItemInput{Status: str("done")}, wantErr: boom},
		{name: "no mapping and no default", project: &model.Project{ID: uuid.New()}, mappings: bugsTo(bugs.ID), itemType: "task", status: "open",
			input: UpdateWorkItemInput{Status: str("done")}},
		{name: "no workflow for the new type", project: &model.Project{ID: uuid.New()}, mappings: bugsTo(bugs.ID), itemType: "bug", status: "new",
			input: UpdateWorkItemInput{Type: str("task")}},
		{name: "a mapped workflow that won't load", project: project, mappings: bugsTo(uuid.New()), itemType: "bug", status: "new",
			input: UpdateWorkItemInput{Status: str("done-ish")}},
		{name: "a current status without a category", project: project, mappings: bugsTo(bugs.ID), itemType: "task", status: "gone",
			input: UpdateWorkItemInput{Status: str("open")}},
		{name: "a new status without a category", project: project, mappings: bugsTo(bugs.ID), itemType: "task", status: "open",
			input: UpdateWorkItemInput{Status: str("finished")}},
		{name: "a new workflow with no initial status", project: project, mappings: bugsTo(empty.ID), itemType: "task", status: "open",
			input: UpdateWorkItemInput{Type: str("bug")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workflows := newMockWorkflowRepo()
			for _, wf := range []*model.Workflow{def, bugs, empty} {
				workflows.workflows[wf.ID] = wf
			}
			s := &WorkItemService{typeWorkflows: tc.mappings, workflows: workflows}
			got, err := s.resolveStatusChange(context.Background(), tc.project, &model.WorkItem{ID: uuid.New(), Type: tc.itemType, Status: tc.status}, tc.input)
			if tc.want == nil {
				if err == nil {
					t.Fatalf("resolved to %+v, want an error", got)
				}
				if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want it to wrap %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if *got != *tc.want {
				t.Errorf("got %+v, want %+v", *got, *tc.want)
			}
		})
	}
}
