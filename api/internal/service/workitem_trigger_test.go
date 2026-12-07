package service

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// fakeTransitionTrigger records each Run and returns warnings.
type fakeTransitionTrigger struct {
	calls    []TransitionMove
	infos    []*model.AuthInfo
	warnings []model.WorkItemWarning
}

func (f *fakeTransitionTrigger) Run(_ context.Context, info *model.AuthInfo, move TransitionMove) []model.WorkItemWarning {
	f.calls = append(f.calls, move)
	f.infos = append(f.infos, info)
	return f.warnings
}

type triggerSetup struct {
	*testWorkItemSetup
	info *model.AuthInfo
	wf   *model.Workflow
	item *model.WorkItem
	fake *fakeTransitionTrigger
}

// newTriggerSetup gives project TEST a task workflow with open, in_progress,
// review and done statuses, every transition allowed, and an open task with
// fake installed as the service's trigger.
func newTriggerSetup(t *testing.T) *triggerSetup {
	t.Helper()
	s := newTestWorkItemSetup()
	info := userAuthInfo()
	project := setupProjectWithMember(t, s.projectRepo, s.memberRepo, info, model.ProjectRoleOwner)
	ctx := context.Background()

	statuses := []model.WorkflowStatus{
		{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
		{Name: "in_progress", DisplayName: "In Progress", Category: model.CategoryInProgress, Position: 1},
		{Name: "review", DisplayName: "Review", Category: model.CategoryInProgress, Position: 2},
		{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 3},
	}
	var transitions []model.WorkflowTransition
	for _, from := range statuses {
		for _, to := range statuses {
			if from.Name != to.Name {
				transitions = append(transitions, model.WorkflowTransition{FromStatus: from.Name, ToStatus: to.Name})
			}
		}
	}
	wf := createTestWorkflow("Task Workflow", statuses, transitions)
	s.workflowRepo.Create(ctx, wf)
	s.typeWorkflowRepo.Upsert(ctx, &model.ProjectTypeWorkflow{
		ID: uuid.New(), ProjectID: project.ID,
		WorkItemType: model.WorkItemTypeTask, WorkflowID: wf.ID,
	})

	item, err := s.svc.Create(ctx, info, "TEST", CreateWorkItemInput{
		Type: model.WorkItemTypeTask, Title: "Trigger test", Priority: model.PriorityMedium,
	})
	if err != nil {
		t.Fatalf("creating item: %v", err)
	}
	fake := &fakeTransitionTrigger{warnings: []model.WorkItemWarning{{
		Code:   model.WarningTransitionActionFailed,
		Params: map[string]string{"reason": "boom"},
	}}}
	s.svc.SetTransitionTrigger(fake)
	return &triggerSetup{testWorkItemSetup: s, info: info, wf: wf, item: item, fake: fake}
}

// addBugWorkflow maps the bug type to a second workflow with the given statuses.
func (ts *triggerSetup) addBugWorkflow(t *testing.T, statuses ...string) {
	t.Helper()
	ctx := context.Background()
	project, err := ts.projectRepo.GetByKey(ctx, "TEST")
	if err != nil {
		t.Fatalf("getting project: %v", err)
	}
	var ws []model.WorkflowStatus
	for i, name := range statuses {
		ws = append(ws, model.WorkflowStatus{Name: name, DisplayName: name, Category: model.CategoryTodo, Position: i})
	}
	bugWf := createTestWorkflow("Bug Workflow", ws, nil)
	ts.workflowRepo.Create(ctx, bugWf)
	ts.typeWorkflowRepo.Upsert(ctx, &model.ProjectTypeWorkflow{
		ID: uuid.New(), ProjectID: project.ID,
		WorkItemType: model.WorkItemTypeBug, WorkflowID: bugWf.ID,
	})
}

func TestUpdateWithWarnings_RunsTriggerOnFlaggedStatusChange(t *testing.T) {
	ts := newTriggerSetup(t)

	_, warnings, err := ts.svc.UpdateWithWarnings(context.Background(), ts.info, "TEST", ts.item.ItemNumber,
		UpdateWorkItemInput{Status: ptr("in_progress"), RunTransitionActions: true})
	if err != nil {
		t.Fatalf("UpdateWithWarnings: %v", err)
	}
	if len(ts.fake.calls) != 1 {
		t.Fatalf("trigger calls = %d, want 1", len(ts.fake.calls))
	}
	call := ts.fake.calls[0]
	if call.From != "open" || call.To != "in_progress" {
		t.Errorf("move = %q -> %q, want open -> in_progress", call.From, call.To)
	}
	if call.WorkflowID != ts.wf.ID {
		t.Errorf("WorkflowID = %v, want %v", call.WorkflowID, ts.wf.ID)
	}
	if call.Item.Status != "in_progress" {
		t.Errorf("Item.Status = %q, want in_progress", call.Item.Status)
	}
	if call.Project.Key != "TEST" {
		t.Errorf("Project.Key = %q, want TEST", call.Project.Key)
	}
	if ts.fake.infos[0] != ts.info {
		t.Errorf("trigger got a different AuthInfo than the caller's")
	}
	found := false
	for _, w := range warnings {
		if w.Code == ts.fake.warnings[0].Code && w.Params["reason"] == "boom" {
			found = true
		}
	}
	if !found {
		t.Errorf("warnings %v do not contain the trigger's warning", warnings)
	}
}

func TestUpdateWithWarnings_NoTriggerWithoutFlag(t *testing.T) {
	ts := newTriggerSetup(t)

	_, _, err := ts.svc.UpdateWithWarnings(context.Background(), ts.info, "TEST", ts.item.ItemNumber,
		UpdateWorkItemInput{Status: ptr("in_progress")})
	if err != nil {
		t.Fatalf("UpdateWithWarnings: %v", err)
	}
	if len(ts.fake.calls) != 0 {
		t.Fatalf("trigger calls = %d, want 0", len(ts.fake.calls))
	}
}

func TestUpdateWithWarnings_NoTriggerWithoutStatusChange(t *testing.T) {
	ts := newTriggerSetup(t)
	ctx := context.Background()

	if _, _, err := ts.svc.UpdateWithWarnings(ctx, ts.info, "TEST", ts.item.ItemNumber,
		UpdateWorkItemInput{Title: ptr("Renamed"), RunTransitionActions: true}); err != nil {
		t.Fatalf("title update: %v", err)
	}
	if _, _, err := ts.svc.UpdateWithWarnings(ctx, ts.info, "TEST", ts.item.ItemNumber,
		UpdateWorkItemInput{Status: ptr("open"), RunTransitionActions: true}); err != nil {
		t.Fatalf("same-status update: %v", err)
	}
	if len(ts.fake.calls) != 0 {
		t.Fatalf("trigger calls = %d, want 0", len(ts.fake.calls))
	}
}

func TestUpdateWithWarnings_NoTriggerOnTypeChangeWithStatus(t *testing.T) {
	ts := newTriggerSetup(t)
	ts.addBugWorkflow(t, "open", "in_progress")

	_, _, err := ts.svc.UpdateWithWarnings(context.Background(), ts.info, "TEST", ts.item.ItemNumber,
		UpdateWorkItemInput{Type: ptr(model.WorkItemTypeBug), Status: ptr("in_progress"), RunTransitionActions: true})
	if err != nil {
		t.Fatalf("UpdateWithWarnings: %v", err)
	}
	if len(ts.fake.calls) != 0 {
		t.Fatalf("trigger calls = %d, want 0", len(ts.fake.calls))
	}
}

func TestUpdateWithWarnings_NoTriggerOnTypeChangeReset(t *testing.T) {
	ts := newTriggerSetup(t)
	ts.addBugWorkflow(t, "new", "fixed")

	updated, _, err := ts.svc.UpdateWithWarnings(context.Background(), ts.info, "TEST", ts.item.ItemNumber,
		UpdateWorkItemInput{Type: ptr(model.WorkItemTypeBug), RunTransitionActions: true})
	if err != nil {
		t.Fatalf("UpdateWithWarnings: %v", err)
	}
	if updated.Status != "new" {
		t.Fatalf("status = %q, want the reset to new", updated.Status)
	}
	if len(ts.fake.calls) != 0 {
		t.Fatalf("trigger calls = %d, want 0", len(ts.fake.calls))
	}
}

func TestStartProgress_DoesNotRunTrigger(t *testing.T) {
	ts := newTriggerSetup(t)

	if _, err := ts.svc.StartProgress(context.Background(), ts.info, "TEST", ts.item.ItemNumber); err != nil {
		t.Fatalf("StartProgress: %v", err)
	}
	got, err := ts.itemRepo.GetByProjectAndNumber(context.Background(), ts.item.ProjectID, ts.item.ItemNumber)
	if err != nil {
		t.Fatalf("reading item: %v", err)
	}
	if got.Status != "in_progress" {
		t.Fatalf("status = %q, want in_progress", got.Status)
	}
	if len(ts.fake.calls) != 0 {
		t.Fatalf("trigger calls = %d, want 0", len(ts.fake.calls))
	}
}

func TestUpdateWithWarnings_TriggerSeesSavedAssignee(t *testing.T) {
	ts := newTriggerSetup(t)
	if ts.item.AssigneeID != nil {
		t.Fatalf("item should start unassigned")
	}

	_, _, err := ts.svc.UpdateWithWarnings(context.Background(), ts.info, "TEST", ts.item.ItemNumber,
		UpdateWorkItemInput{Status: ptr("in_progress"), AssigneeID: &ts.info.UserID, RunTransitionActions: true})
	if err != nil {
		t.Fatalf("UpdateWithWarnings: %v", err)
	}
	if len(ts.fake.calls) != 1 {
		t.Fatalf("trigger calls = %d, want 1", len(ts.fake.calls))
	}
	got := ts.fake.calls[0].Item.AssigneeID
	if got == nil || *got != ts.info.UserID {
		t.Fatalf("trigger saw assignee %v, want %v", got, ts.info.UserID)
	}
}

// ctxStrictItems fails the re-fetch of an item whose context is canceled, as a
// real repository does.
type ctxStrictItems struct{ WorkItemRepository }

func (c ctxStrictItems) GetByProjectAndNumber(ctx context.Context, projectID uuid.UUID, n int) (*model.WorkItem, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.WorkItemRepository.GetByProjectAndNumber(ctx, projectID, n)
}

// cancelingTrigger cancels the request's context while it runs, as a browser
// that leaves during a long dispatch does.
type cancelingTrigger struct{ cancel context.CancelFunc }

func (c cancelingTrigger) Run(context.Context, *model.AuthInfo, TransitionMove) []model.WorkItemWarning {
	c.cancel()
	return nil
}

func TestUpdateWithWarnings_ReFetchSurvivesACanceledRequestAfterTheTrigger(t *testing.T) {
	ts := newTriggerSetup(t)
	ts.svc.items = ctxStrictItems{ts.itemRepo}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ts.svc.SetTransitionTrigger(cancelingTrigger{cancel})

	got, _, err := ts.svc.UpdateWithWarnings(ctx, ts.info, "TEST", ts.item.ItemNumber,
		UpdateWorkItemInput{Status: ptr("in_progress"), RunTransitionActions: true})
	if err != nil {
		t.Fatalf("UpdateWithWarnings after the request was canceled: %v", err)
	}
	if got == nil || got.Status != "in_progress" {
		t.Fatalf("item = %+v, want the moved item", got)
	}
}
