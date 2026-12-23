package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

var errLookupAfterCheck = errors.New("connection refused")

// mappingFailsAfter answers the first allowed type mapping reads and fails
// every later one.
type mappingFailsAfter struct {
	*mockTypeWorkflowRepo
	allowed, reads int
}

func (m *mappingFailsAfter) GetByProjectAndType(ctx context.Context, projectID uuid.UUID, itemType string) (*model.ProjectTypeWorkflow, error) {
	m.reads++
	if m.reads > m.allowed {
		return nil, errLookupAfterCheck
	}
	return m.mockTypeWorkflowRepo.GetByProjectAndType(ctx, projectID, itemType)
}

// statusLookupsFail fails the status reads an agent's check doesn't make, and
// counts the reads of the initial status, which it may make once.
type statusLookupsFail struct {
	*mockWorkflowRepo
	initials int
}

func (m *statusLookupsFail) ListStatuses(context.Context, uuid.UUID) ([]model.WorkflowStatus, error) {
	return nil, errLookupAfterCheck
}

func (m *statusLookupsFail) GetStatusCategory(context.Context, uuid.UUID, string) (string, error) {
	return "", errLookupAfterCheck
}

func (m *statusLookupsFail) GetInitialStatus(ctx context.Context, id uuid.UUID) (*model.WorkflowStatus, error) {
	m.initials++
	return m.mockWorkflowRepo.GetInitialStatus(ctx, id)
}

// agentUpdateEnv is a project with every wall down, an agent that is its
// member, and a task in "review". Tasks, bugs and epics each have a workflow of
// their own, and of the three only the epics' lacks "review". So does the
// project's default, plain, which no type here should end on.
type agentUpdateEnv struct {
	*testWorkItemSetup
	t       *testing.T
	agent   *model.AuthInfo
	project *model.Project
	item    *model.WorkItem
}

func newAgentUpdateEnv(t *testing.T) *agentUpdateEnv {
	t.Helper()
	ctx := context.Background()
	e := &agentUpdateEnv{testWorkItemSetup: newTestWorkItemSetup(), t: t,
		agent: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser, Kind: model.UserKindAgent}}
	e.project = setupProjectWithMember(t, e.projectRepo, e.memberRepo, e.agent, model.ProjectRoleMember)
	e.project.AgentWalls = model.AgentWalls{}

	st := func(name, category string, position int) model.WorkflowStatus {
		return model.WorkflowStatus{Name: name, Category: category, Position: position}
	}
	tasks := &model.Workflow{ID: uuid.New(), Name: "Tasks", AgentMovesItems: true,
		Statuses:    []model.WorkflowStatus{st("open", model.CategoryTodo, 0), st("review", model.CategoryInProgress, 1), st("done", model.CategoryDone, 2)},
		Transitions: []model.WorkflowTransition{{FromStatus: "review", ToStatus: "done"}}}
	bugs := &model.Workflow{ID: uuid.New(), Name: "Bugs", AgentMovesItems: true,
		Statuses: []model.WorkflowStatus{st("triage", model.CategoryTodo, 0), st("review", model.CategoryInProgress, 1), st("fixed", model.CategoryDone, 2)}}
	plain := &model.Workflow{ID: uuid.New(), Name: "Plain", AgentMovesItems: true,
		Statuses: []model.WorkflowStatus{st("new", model.CategoryTodo, 0)}}
	epics := &model.Workflow{ID: uuid.New(), Name: "Epics", AgentMovesItems: true,
		Statuses: []model.WorkflowStatus{st("draft", model.CategoryTodo, 0)}}
	for _, wf := range []*model.Workflow{tasks, bugs, epics, plain} {
		if err := e.workflowRepo.Create(ctx, wf); err != nil {
			t.Fatal(err)
		}
	}
	for itemType, wf := range map[string]*model.Workflow{model.WorkItemTypeTask: tasks, model.WorkItemTypeBug: bugs, model.WorkItemTypeEpic: epics} {
		if err := e.typeWorkflowRepo.Upsert(ctx, &model.ProjectTypeWorkflow{ID: uuid.New(), ProjectID: e.project.ID, WorkItemType: itemType, WorkflowID: wf.ID}); err != nil {
			t.Fatal(err)
		}
	}
	e.project.DefaultWorkflowID = &plain.ID

	e.item = &model.WorkItem{ID: uuid.New(), ProjectID: e.project.ID, Type: model.WorkItemTypeTask, Title: "T",
		Status: "review", Priority: model.PriorityMedium, Visibility: model.VisibilityInternal, ReporterID: e.agent.UserID}
	if err := e.itemRepo.Create(ctx, e.item); err != nil {
		t.Fatal(err)
	}
	return e
}

// failMappingAfter lets the service read a type's mapping n times.
func (e *agentUpdateEnv) failMappingAfter(n int) *mappingFailsAfter {
	m := &mappingFailsAfter{mockTypeWorkflowRepo: e.typeWorkflowRepo, allowed: n}
	e.svc.typeWorkflows = m
	return m
}

// workflowOf is the workflow mapped to itemType.
func (e *agentUpdateEnv) workflowOf(itemType string) *model.Workflow {
	e.t.Helper()
	mapping, err := e.typeWorkflowRepo.GetByProjectAndType(context.Background(), e.project.ID, itemType)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.workflowRepo.workflows[mapping.WorkflowID]
}

func (e *agentUpdateEnv) update(input UpdateWorkItemInput) error {
	_, err := e.svc.Update(context.Background(), e.agent, "TEST", e.item.ItemNumber, input)
	return err
}

// assertStored fails unless the repository holds the item with this type and
// status, resolved or not.
func (e *agentUpdateEnv) assertStored(itemType, status string, resolved bool) {
	e.t.Helper()
	got, err := e.itemRepo.GetByID(context.Background(), e.item.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	if got.Type != itemType || got.Status != status || (got.ResolvedAt != nil) != resolved {
		e.t.Errorf("stored type %q, status %q, resolved %v; want %q, %q, %v", got.Type, got.Status, got.ResolvedAt != nil, itemType, status, resolved)
	}
}

// An agent's change is written as its check resolved it: every lookup that the
// update used to repeat fails here, and none is made.
func TestUpdate_AgentWritesTheCheckedChange(t *testing.T) {
	for _, tc := range []struct {
		name           string
		input          UpdateWorkItemInput
		mappings       int // what the check reads: one for each type
		initials       int // likewise the initial status
		itemType, want string
		resolved       bool
	}{
		{"a type change keeps the status", UpdateWorkItemInput{Type: strPtr("bug")}, 2, 0, "bug", "review", false},
		{"a type and a status", UpdateWorkItemInput{Type: strPtr("bug"), Status: strPtr("fixed")}, 2, 0, "bug", "fixed", true},
		{"a type and a priority", UpdateWorkItemInput{Type: strPtr("bug"), Priority: strPtr(model.PriorityHigh)}, 2, 0, "bug", "review", false},
		{"a type that resets the status", UpdateWorkItemInput{Type: strPtr("epic")}, 2, 1, "epic", "draft", false},
		{"a status", UpdateWorkItemInput{Status: strPtr("done")}, 1, 0, "task", "done", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("the mapping fails after the check", func(t *testing.T) {
				e := newAgentUpdateEnv(t)
				m := e.failMappingAfter(tc.mappings)
				if err := e.update(tc.input); err != nil {
					t.Fatalf("update: %v", err)
				}
				e.assertStored(tc.itemType, tc.want, tc.resolved)
				if m.reads != tc.mappings {
					t.Errorf("read the mapping %d times, want the check's %d", m.reads, tc.mappings)
				}
			})
			t.Run("the status reads fail after the check", func(t *testing.T) {
				e := newAgentUpdateEnv(t)
				wfs := &statusLookupsFail{mockWorkflowRepo: e.workflowRepo}
				e.svc.workflows = wfs
				if err := e.update(tc.input); err != nil {
					t.Fatalf("update: %v", err)
				}
				e.assertStored(tc.itemType, tc.want, tc.resolved)
				if wfs.initials != tc.initials {
					t.Errorf("read the initial status %d times, want the check's %d", wfs.initials, tc.initials)
				}
			})
		})
	}
}

// With no default to fall back on, a second failed lookup used to skip the
// transition check and the sub-items check altogether.
func TestUpdate_AgentStatusChange_ChecksRunOnTheCheckedWorkflow(t *testing.T) {
	setup := func(t *testing.T) *agentUpdateEnv {
		e := newAgentUpdateEnv(t)
		e.project.DefaultWorkflowID = nil
		e.failMappingAfter(1)
		return e
	}
	t.Run("a transition the workflow lacks", func(t *testing.T) {
		e := setup(t)
		if err := e.update(UpdateWorkItemInput{Status: strPtr("open")}); !errors.Is(err, model.ErrInvalidTransition) {
			t.Errorf("err = %v, want an invalid transition", err)
		}
		e.assertStored("task", "review", false)
	})
	t.Run("open sub-items", func(t *testing.T) {
		e := setup(t)
		e.itemRepo.countIncompleteFn = func(uuid.UUID) (int, error) { return 1, nil }
		err := e.update(UpdateWorkItemInput{Status: strPtr("done")})
		if key, _ := model.ErrorKey(err); key != "sub_items_incomplete" {
			t.Errorf("err = %v, want sub_items_incomplete", err)
		}
		e.assertStored("task", "review", false)
	})
}

// The change's old category decides whether the item is newly resolved: one that
// was done already keeps the time it was resolved.
func TestUpdate_AgentTypeChange_DoneToDoneKeepsResolvedAt(t *testing.T) {
	e := newAgentUpdateEnv(t)
	e.workflowOf(model.WorkItemTypeEpic).Statuses = []model.WorkflowStatus{{Name: "closed", Category: model.CategoryDone, Position: 0}}
	resolved := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	e.item.Status, e.item.ResolvedAt = "done", &resolved
	if err := e.itemRepo.Update(context.Background(), e.item); err != nil {
		t.Fatal(err)
	}

	if err := e.update(UpdateWorkItemInput{Type: strPtr(model.WorkItemTypeEpic)}); err != nil {
		t.Fatalf("update: %v", err)
	}
	e.assertStored("epic", "closed", true)
	got, err := e.itemRepo.GetByID(context.Background(), e.item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ResolvedAt != nil && !got.ResolvedAt.Equal(resolved) {
		t.Errorf("resolved at %v, want the old %v", got.ResolvedAt, resolved)
	}
}

// An agent's create never guesses the workflow: what can't be read refuses it.
func TestCreate_AgentResolvesTheWorkflowStrictly(t *testing.T) {
	ctx := context.Background()
	// create makes a bug as info and returns its status.
	create := func(e *agentUpdateEnv, info *model.AuthInfo, status string) (string, error) {
		item, err := e.svc.Create(ctx, info, "TEST", CreateWorkItemInput{Type: model.WorkItemTypeBug, Title: "B", Status: status})
		if err != nil {
			return "", err
		}
		return item.Status, nil
	}
	refused := func(t *testing.T, e *agentUpdateEnv, status string) {
		t.Helper()
		creates := e.itemRepo.creates
		_, err := create(e, e.agent, status)
		if key, _ := model.ErrorKey(err); key != "agent_status_unresolved" || !errors.Is(err, model.ErrForbidden) {
			t.Errorf("status %q: err = %v, want a forbidden agent_status_unresolved", status, err)
		}
		if n := e.itemRepo.creates - creates; n != 0 {
			t.Errorf("status %q: the refused create wrote %d items", status, n)
		}
	}

	t.Run("the type's own workflow", func(t *testing.T) {
		e := newAgentUpdateEnv(t)
		for status, want := range map[string]string{"": "triage", "review": "review"} {
			if got, err := create(e, e.agent, status); err != nil || got != want {
				t.Errorf("status %q: got %q, %v; want %q", status, got, err, want)
			}
		}
		for _, status := range []string{"fixed", "new"} { // done, and the default workflow's
			if _, err := create(e, e.agent, status); !errors.Is(err, model.ErrValidation) {
				t.Errorf("status %q: err = %v, want a validation error", status, err)
			}
		}
	})
	t.Run("the mapping read fails", func(t *testing.T) {
		e := newAgentUpdateEnv(t)
		e.failMappingAfter(0)
		refused(t, e, "")
		refused(t, e, "new") // open on the default workflow
	})
	t.Run("the initial status can't be read", func(t *testing.T) {
		e := newAgentUpdateEnv(t)
		e.workflowOf(model.WorkItemTypeBug).Statuses = nil
		refused(t, e, "")
	})
	t.Run("a person falls back to the default workflow", func(t *testing.T) {
		e := newAgentUpdateEnv(t)
		m := e.failMappingAfter(0)
		person := *e.agent
		person.Kind = model.UserKindPerson
		if got, err := create(e, &person, ""); err != nil || got != "new" {
			t.Errorf("got %q, %v; want the default workflow's new", got, err)
		}
		if m.reads != 1 {
			t.Errorf("read the mapping %d times, want once", m.reads)
		}
	})
}
