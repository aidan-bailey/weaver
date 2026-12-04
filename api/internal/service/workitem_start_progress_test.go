package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// setupStartProgress makes the project's default workflow one with two to-do
// statuses, two in-progress ones listed out of position order, and done and
// cancelled. open may move to either in-progress status or to cancelled;
// backlog may move nowhere.
func setupStartProgress(t *testing.T) (*testWorkItemSetup, *model.AuthInfo, *model.Project) {
	t.Helper()
	s := newTestWorkItemSetup()
	info := userAuthInfo()
	project := setupProjectWithMember(t, s.projectRepo, s.memberRepo, info, model.ProjectRoleMember)
	wf := createTestWorkflow("Progress Workflow", []model.WorkflowStatus{
		{Name: "backlog", DisplayName: "Backlog", Category: model.CategoryTodo, Position: 0},
		{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 1},
		{Name: "review", DisplayName: "Review", Category: model.CategoryInProgress, Position: 3},
		{Name: "in_progress", DisplayName: "In Progress", Category: model.CategoryInProgress, Position: 2},
		{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 4},
		{Name: "cancelled", DisplayName: "Cancelled", Category: model.CategoryCancelled, Position: 5},
	}, []model.WorkflowTransition{
		{FromStatus: "open", ToStatus: "review"},
		{FromStatus: "open", ToStatus: "in_progress"},
		{FromStatus: "in_progress", ToStatus: "done"},
		{FromStatus: "open", ToStatus: "cancelled"},
	})
	if err := s.workflowRepo.Create(context.Background(), wf); err != nil {
		t.Fatal(err)
	}
	project.DefaultWorkflowID = &wf.ID
	if err := s.projectRepo.Update(context.Background(), project); err != nil {
		t.Fatal(err)
	}
	return s, info, project
}

func createProgressItem(t *testing.T, s *testWorkItemSetup, info *model.AuthInfo, status string) *model.WorkItem {
	t.Helper()
	createStatus := status
	if status == "done" || status == "cancelled" {
		createStatus = "open" // Create refuses a closed status; set it on the stored item below.
	}
	item, err := s.svc.Create(context.Background(), info, "TEST", CreateWorkItemInput{
		Type: model.WorkItemTypeTask, Title: "Agent work", Priority: model.PriorityMedium, Status: createStatus,
	})
	if err != nil {
		t.Fatalf("creating item in %q: %v", status, err)
	}
	if createStatus != status {
		s.itemRepo.items[item.ID].Status = status
		item.Status = status
	}
	return item
}

func statusEvents(s *testWorkItemSetup, itemID uuid.UUID) []model.WorkItemEvent {
	var out []model.WorkItemEvent
	for _, ev := range s.eventRepo.events[itemID] {
		if ev.EventType == "status_changed" {
			out = append(out, ev)
		}
	}
	return out
}

func TestStartProgress_MovesTodoToFirstAllowedInProgress(t *testing.T) {
	s, info, _ := setupStartProgress(t)
	item := createProgressItem(t, s, info, "open")

	got, err := s.svc.StartProgress(context.Background(), info, "TEST", item.ItemNumber)
	if err != nil {
		t.Fatal(err)
	}
	if got != "in_progress" {
		t.Fatalf("moved to %q, want in_progress (lowest position)", got)
	}
	stored, _ := s.itemRepo.GetByID(context.Background(), item.ID)
	if stored.Status != "in_progress" {
		t.Fatalf("stored status %q", stored.Status)
	}
	evs := statusEvents(s, item.ID)
	if len(evs) != 1 || *evs[0].OldValue != "open" || *evs[0].NewValue != "in_progress" ||
		evs[0].ActorID == nil || *evs[0].ActorID != info.UserID {
		t.Fatalf("status events %+v", evs)
	}
}

func TestStartProgress_NoAllowedTransition(t *testing.T) {
	s, info, _ := setupStartProgress(t)
	item := createProgressItem(t, s, info, "backlog")

	got, err := s.svc.StartProgress(context.Background(), info, "TEST", item.ItemNumber)
	if err != nil || got != "" {
		t.Fatalf("got %q, %v; want no move", got, err)
	}
	stored, _ := s.itemRepo.GetByID(context.Background(), item.ID)
	if stored.Status != "backlog" || len(statusEvents(s, item.ID)) != 0 {
		t.Fatalf("status %q, events %d", stored.Status, len(statusEvents(s, item.ID)))
	}
}

func TestStartProgress_LeavesNonTodo(t *testing.T) {
	for _, status := range []string{"in_progress", "done", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			s, info, _ := setupStartProgress(t)
			item := createProgressItem(t, s, info, status)

			got, err := s.svc.StartProgress(context.Background(), info, "TEST", item.ItemNumber)
			if err != nil || got != "" {
				t.Fatalf("got %q, %v; want no move", got, err)
			}
			stored, _ := s.itemRepo.GetByID(context.Background(), item.ID)
			if stored.Status != status || len(statusEvents(s, item.ID)) != 0 {
				t.Fatalf("status %q, events %d", stored.Status, len(statusEvents(s, item.ID)))
			}
		})
	}
}

func TestStartProgress_UsesTypeWorkflow(t *testing.T) {
	s, info, project := setupStartProgress(t)
	ctx := context.Background()
	taskWf := createTestWorkflow("Task Workflow", []model.WorkflowStatus{
		{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
		{Name: "doing", DisplayName: "Doing", Category: model.CategoryInProgress, Position: 1},
	}, []model.WorkflowTransition{{FromStatus: "open", ToStatus: "doing"}})
	if err := s.workflowRepo.Create(ctx, taskWf); err != nil {
		t.Fatal(err)
	}
	if err := s.typeWorkflowRepo.Upsert(ctx, &model.ProjectTypeWorkflow{
		ID: uuid.New(), ProjectID: project.ID, WorkItemType: model.WorkItemTypeTask, WorkflowID: taskWf.ID,
	}); err != nil {
		t.Fatal(err)
	}
	item := createProgressItem(t, s, info, "open")

	got, err := s.svc.StartProgress(ctx, info, "TEST", item.ItemNumber)
	if err != nil || got != "doing" {
		t.Fatalf("got %q, %v; want doing", got, err)
	}
}

func TestStartProgress_UnknownItem(t *testing.T) {
	s, info, _ := setupStartProgress(t)
	if _, err := s.svc.StartProgress(context.Background(), info, "TEST", 999); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("got %v, want not found", err)
	}
}

// categoryErrWorkflows fails GetStatusCategory with err.
type categoryErrWorkflows struct {
	*mockWorkflowRepo
	err error
}

func (c *categoryErrWorkflows) GetStatusCategory(context.Context, uuid.UUID, string) (string, error) {
	return "", c.err
}

func TestStartProgress_CategoryLookupError(t *testing.T) {
	s, info, _ := setupStartProgress(t)
	item := createProgressItem(t, s, info, "open")
	boom := errors.New("db down")
	s.svc.workflows = &categoryErrWorkflows{mockWorkflowRepo: s.workflowRepo, err: boom}

	if _, err := s.svc.StartProgress(context.Background(), info, "TEST", item.ItemNumber); !errors.Is(err, boom) {
		t.Fatalf("got %v; a failed category lookup must be returned so the caller logs it", err)
	}
}

func TestStartProgress_StatusNotInWorkflow(t *testing.T) {
	s, info, _ := setupStartProgress(t)
	item := createProgressItem(t, s, info, "open")
	s.svc.workflows = &categoryErrWorkflows{mockWorkflowRepo: s.workflowRepo, err: model.ErrNotFound}

	got, err := s.svc.StartProgress(context.Background(), info, "TEST", item.ItemNumber)
	if err != nil || got != "" {
		t.Fatalf("got %q, %v; a status outside the workflow is left alone", got, err)
	}
}
