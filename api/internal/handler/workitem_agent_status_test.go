package handler

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The walls on an item's status, met by PATCHing the item with an agent user's
// key.

// statusWallEnv is a wallEnv whose agent has joined project TEST. A task runs
// on the project's default workflow, tasks; a bug on its own, bugs, where
// "review" is a done status.
type statusWallEnv struct {
	*wallEnv
	tasks, bugs *model.Workflow
}

func newStatusWallEnv(t *testing.T, walls model.AgentWalls) *statusWallEnv {
	t.Helper()
	ctx := context.Background()
	e := &statusWallEnv{wallEnv: newWallEnv(t)}
	e.joinAgent()
	e.tasks = &model.Workflow{ID: uuid.New(), Name: "Tasks", AgentMovesItems: true,
		Statuses: []model.WorkflowStatus{
			{Name: "open", Category: model.CategoryTodo, Position: 0},
			{Name: "review", Category: model.CategoryInProgress, Position: 1},
			{Name: "done", Category: model.CategoryDone, Position: 2},
		},
		Transitions: []model.WorkflowTransition{
			{FromStatus: "open", ToStatus: "review"},
			{FromStatus: "review", ToStatus: "done"},
		}}
	e.bugs = &model.Workflow{ID: uuid.New(), Name: "Bugs", AgentMovesItems: true,
		Statuses: []model.WorkflowStatus{
			{Name: "open", Category: model.CategoryTodo, Position: 0},
			{Name: "review", Category: model.CategoryDone, Position: 1},
		}}
	for _, wf := range []*model.Workflow{e.tasks, e.bugs} {
		if err := e.env.workflowRepo.Create(ctx, wf); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.env.typeWorkflowRepo.Upsert(ctx, &model.ProjectTypeWorkflow{ID: uuid.New(),
		ProjectID: e.env.projectID, WorkItemType: model.WorkItemTypeBug, WorkflowID: e.bugs.ID}); err != nil {
		t.Fatal(err)
	}
	e.project().DefaultWorkflowID = &e.tasks.ID
	e.project().AgentWalls = walls

	item := e.item()
	item.Status = "review"
	if err := e.env.itemRepo.Update(ctx, item); err != nil {
		t.Fatal(err)
	}
	return e
}

// item is the item as the repository holds it.
func (e *statusWallEnv) item() *model.WorkItem {
	e.t.Helper()
	item, err := e.env.itemRepo.GetByProjectAndNumber(context.Background(), e.env.projectID, e.itemNumber)
	if err != nil {
		e.t.Fatal(err)
	}
	return item
}

func (e *statusWallEnv) patch(token, body string) (int, string) {
	w := e.do(http.MethodPatch, e.itemPath("/"), token, body)
	return w.Code, w.Body.String()
}

// assertPatchRefused sends the agent's PATCH and fails unless it is refused
// with key and leaves the item, its events and its SLA rows as they were.
func (e *statusWallEnv) assertPatchRefused(body, key string) {
	e.t.Helper()
	before := e.item()
	events, elapsed := len(e.env.eventRepo.events[before.ID]), maps.Clone(e.env.slaRepo.elapsed)

	assertRefused(e.t, e.do(http.MethodPatch, e.itemPath("/"), e.agentKey, body), http.StatusForbidden, key)

	if after := e.item(); !reflect.DeepEqual(after, before) {
		e.t.Errorf("the refused request changed the item: %+v, want %+v", after, before)
	}
	if n := len(e.env.eventRepo.events[before.ID]); n != events {
		e.t.Errorf("the refused request recorded %d events", n-events)
	}
	if !maps.Equal(e.env.slaRepo.elapsed, elapsed) {
		e.t.Error("the refused request changed the SLA rows")
	}
}

// assertPatched sends the PATCH and fails unless it answers 200 and leaves the
// item on status.
func (e *statusWallEnv) assertPatched(who, token, body, status string) {
	e.t.Helper()
	if code, resp := e.patch(token, body); code != http.StatusOK {
		e.t.Fatalf("%s's PATCH: %d %s, want 200", who, code, resp)
	}
	if got := e.item().Status; got != status {
		e.t.Errorf("after %s's PATCH the status is %q, want %q", who, got, status)
	}
}

var (
	doneWallOn  = model.AgentWalls{Done: true}
	doneWallOff = model.AgentWalls{Merge: true, Push: true, Delete: true}
)

func TestAgentStatusWalls_Done(t *testing.T) {
	// The title is there to show that nothing before the status is written.
	const body = `{"title":"Finished","status":"done"}`
	t.Run("switch on", func(t *testing.T) {
		e := newStatusWallEnv(t, doneWallOn)
		e.assertPatchRefused(body, "agent_done_needs_person")
		e.assertPatched("a person", e.personKey, body, "done")
	})
	t.Run("switch off", func(t *testing.T) {
		e := newStatusWallEnv(t, doneWallOff)
		e.assertPatched("the agent", e.agentKey, body, "done")
	})
}

func TestAgentStatusWalls_TypeChangeIntoADoneCategory(t *testing.T) {
	const body = `{"type":"bug"}`
	t.Run("switch on", func(t *testing.T) {
		e := newStatusWallEnv(t, doneWallOn)
		e.assertPatchRefused(body, "agent_done_needs_person")
		e.assertPatched("a person", e.personKey, body, "review")
	})
	t.Run("switch off", func(t *testing.T) {
		e := newStatusWallEnv(t, doneWallOff)
		e.assertPatched("the agent", e.agentKey, body, "review")
	})
}

// A bug's workflow here lacks "review", the item's status, so the type change
// resets the item to that workflow's initial status.
func TestAgentStatusWalls_TypeChangeResetsTheStatus(t *testing.T) {
	const body = `{"title":"Retyped","type":"bug"}`
	t.Run("to an open status", func(t *testing.T) {
		statuses := []model.WorkflowStatus{
			{Name: "triage", Category: model.CategoryTodo, Position: 0},
			{Name: "fixed", Category: model.CategoryDone, Position: 1},
		}
		for who, key := range map[string]func(*statusWallEnv) string{
			"the agent": func(e *statusWallEnv) string { return e.agentKey },
			"a person":  func(e *statusWallEnv) string { return e.personKey },
		} {
			e := newStatusWallEnv(t, doneWallOn)
			e.bugs.Statuses = statuses
			e.assertPatched(who, key(e), body, "triage")
			if item := e.item(); item.Type != model.WorkItemTypeBug || item.ResolvedAt != nil {
				t.Errorf("after %s's PATCH: type %q, resolved at %v; want an unresolved bug", who, item.Type, item.ResolvedAt)
			}
		}
	})
	t.Run("to a done status", func(t *testing.T) {
		e := newStatusWallEnv(t, doneWallOn)
		e.bugs.Statuses = []model.WorkflowStatus{{Name: "filed", Category: model.CategoryDone, Position: 0}}
		e.assertPatchRefused(body, "agent_done_needs_person")
		e.assertPatched("a person", e.personKey, body, "filed")
	})
}

func TestAgentStatusWalls_TypeAndStatusTogether(t *testing.T) {
	e := newStatusWallEnv(t, doneWallOn)
	e.bugs.Statuses = append(e.bugs.Statuses, model.WorkflowStatus{Name: "fixed", Category: model.CategoryDone, Position: 2})
	e.assertPatchRefused(`{"title":"Retyped","type":"bug","status":"fixed"}`, "agent_done_needs_person")

	e.assertPatched("the agent", e.agentKey, `{"type":"bug","status":"open"}`, "open")
	if got := e.item().Type; got != model.WorkItemTypeBug {
		t.Errorf("the type is %q, want bug", got)
	}
	e.assertPatched("a person", e.personKey, `{"type":"task","status":"done"}`, "done")
}

func TestAgentStatusWalls_MovesOff(t *testing.T) {
	e := newStatusWallEnv(t, model.AgentWalls{})
	e.tasks.AgentMovesItems = false
	e.assertPatchRefused(`{"title":"Finished","status":"done"}`, "agent_moves_items_off")
	// A type on another workflow is no way out.
	e.assertPatchRefused(`{"type":"bug"}`, "agent_moves_items_off")

	// What moves nothing passes: other fields, the status and type the item
	// already has, and a type on the same workflow.
	e.assertPatched("the agent", e.agentKey, `{"title":"Renamed"}`, "review")
	e.assertPatched("the agent", e.agentKey, `{"title":"Again","status":"review","type":"task"}`, "review")
	e.assertPatched("the agent", e.agentKey, `{"type":"feedback"}`, "review")

	e.assertPatched("a person", e.personKey, `{"status":"done"}`, "done")
}

func TestAgentStatusWalls_LookupFails(t *testing.T) {
	e := newStatusWallEnv(t, model.AgentWalls{})
	e.env.typeWorkflowRepo.getErr = errors.New("connection refused")
	e.assertPatchRefused(`{"title":"Finished","status":"done"}`, "agent_status_unresolved")
	e.assertPatchRefused(`{"type":"bug"}`, "agent_status_unresolved")

	// A request that changes neither looks nothing up, and a person's falls
	// back to the project's default workflow, as it always has.
	e.assertPatched("the agent", e.agentKey, `{"title":"Renamed","status":"review"}`, "review")
	e.assertPatched("a person", e.personKey, `{"status":"done"}`, "done")
}

// Only an agent's change is resolved strictly: loading a whole workflow is the
// strict resolver's read, and nothing else in an update makes it.
func TestAgentStatusWalls_PersonIsNotLookedUp(t *testing.T) {
	e := newStatusWallEnv(t, doneWallOn)
	e.env.workflowRepo.getByIDs = 0
	e.assertPatched("a person", e.personKey, `{"type":"bug"}`, "review")
	e.assertPatched("a person", e.personKey, `{"type":"task"}`, "review")
	e.assertPatched("a person", e.personKey, `{"status":"done"}`, "done")
	if n := e.env.workflowRepo.getByIDs; n != 0 {
		t.Errorf("a person's updates made %d strict lookups, want none", n)
	}
	e.assertPatchRefused(`{"type":"bug","status":"review"}`, "agent_done_needs_person")
	if e.env.workflowRepo.getByIDs == 0 {
		t.Error("the agent's update made no strict lookup, so the count above proves nothing")
	}
}
