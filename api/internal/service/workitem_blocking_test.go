package service

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// blockingNotifySetup is a service whose actor owns project TEST, which runs a
// workflow with open, in_progress, done and cancelled statuses and every
// transition allowed, and whose events land in pub.
type blockingNotifySetup struct {
	*testWorkItemSetup
	pub     *mockPublisher
	actor   *model.AuthInfo
	project *model.Project
}

func newBlockingNotifySetup(t *testing.T) *blockingNotifySetup {
	t.Helper()
	setup := newTestWorkItemSetup()
	pub := &mockPublisher{}
	setup.svc.SetPublisher(pub)
	actor := &model.AuthInfo{UserID: uuid.New(), Email: "actor@test.com", GlobalRole: model.RoleUser}
	project := setupProjectWithMember(t, setup.projectRepo, setup.memberRepo, actor, model.ProjectRoleOwner)
	setup.itemRepo.projectKeys[project.ID] = project.Key

	statuses := []model.WorkflowStatus{
		{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
		{Name: "doing", DisplayName: "Doing", Category: model.CategoryInProgress, Position: 1},
		{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 2},
		{Name: "cancelled", DisplayName: "Cancelled", Category: model.CategoryCancelled, Position: 3},
	}
	var transitions []model.WorkflowTransition
	for _, from := range statuses {
		for _, to := range statuses {
			if from.Name != to.Name {
				transitions = append(transitions, model.WorkflowTransition{FromStatus: from.Name, ToStatus: to.Name})
			}
		}
	}
	wf := &model.Workflow{ID: uuid.New(), Name: "Flow", IsDefault: true, Statuses: statuses, Transitions: transitions}
	setup.workflowRepo.Create(context.Background(), wf)
	project.DefaultWorkflowID = &wf.ID
	setup.projectRepo.Update(context.Background(), project, nil)

	return &blockingNotifySetup{testWorkItemSetup: setup, pub: pub, actor: actor, project: project}
}

func (s *blockingNotifySetup) addMember(userID uuid.UUID) {
	s.memberRepo.Add(context.Background(), &model.ProjectMember{
		ID: uuid.New(), ProjectID: s.project.ID, UserID: userID, Role: model.ProjectRoleMember,
	})
}

func (s *blockingNotifySetup) watch(itemID, userID uuid.UUID) {
	s.watcherRepo.Create(context.Background(), &model.WorkItemWatcher{ID: uuid.New(), WorkItemID: itemID, UserID: userID, AddedBy: userID})
}

// unblocks makes ListUnblockedBy(blocker) return items.
func (s *blockingNotifySetup) unblocks(blocker *model.WorkItem, items ...model.UnblockedItem) {
	if s.relationRepo.unblockedBy == nil {
		s.relationRepo.unblockedBy = map[uuid.UUID][]model.UnblockedItem{}
	}
	s.relationRepo.unblockedBy[blocker.ID] = items
}

func (s *blockingNotifySetup) setStatus(t *testing.T, item *model.WorkItem, status string) {
	t.Helper()
	if _, err := s.svc.Update(context.Background(), s.actor, s.project.Key, item.ItemNumber, UpdateWorkItemInput{Status: &status}); err != nil {
		t.Fatalf("setting status %q: %v", status, err)
	}
}

func (s *blockingNotifySetup) blockersResolvedEvents() []model.BlockersResolvedEvent {
	s.pub.mu.Lock()
	defer s.pub.mu.Unlock()
	var out []model.BlockersResolvedEvent
	for _, e := range s.pub.events {
		if e.subject == model.SubjectBlockersResolved {
			out = append(out, e.payload.(model.BlockersResolvedEvent))
		}
	}
	return out
}

func sortedIDs(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	slices.Sort(out)
	return out
}

func TestUpdate_PublishesBlockersResolvedOnLastBlocker(t *testing.T) {
	s := newBlockingNotifySetup(t)
	blocker := createTestWorkItem(t, s.testWorkItemSetup, s.actor, s.project.Key)
	u1, u2 := uuid.New(), uuid.New()
	s.addMember(u1)
	s.addMember(u2)
	x := model.UnblockedItem{ID: uuid.New(), ProjectID: s.project.ID, ProjectKey: "TEST", ItemNumber: 99, Title: "X", AssigneeID: &u1}
	s.watch(x.ID, u1)
	s.watch(x.ID, u2)
	s.unblocks(blocker, x)

	s.setStatus(t, blocker, "done")

	events := s.blockersResolvedEvents()
	if len(events) != 1 {
		t.Fatalf("expected 1 blockers_resolved event, got %d", len(events))
	}
	evt := events[0]
	if got, want := sortedIDs(evt.RecipientIDs), sortedIDs([]uuid.UUID{u1, u2}); !slices.Equal(got, want) {
		t.Fatalf("recipients = %v, want %v", got, want)
	}
	if evt.WorkItemID != x.ID || evt.ItemNumber != 99 || evt.ProjectKey != "TEST" || evt.Title != "X" {
		t.Fatalf("event names the wrong item: %+v", evt)
	}
	if evt.BlockerCategory != model.CategoryDone || evt.BlockerDisplayID != blocker.DisplayID || evt.ActorID != s.actor.UserID {
		t.Fatalf("event describes the blocker wrongly: %+v", evt)
	}
}

func TestUpdate_BlockersResolvedSkipsActorAndNonMembers(t *testing.T) {
	s := newBlockingNotifySetup(t)
	blocker := createTestWorkItem(t, s.testWorkItemSetup, s.actor, s.project.Key)
	outsider := uuid.New() // watches X but isn't a member of its project
	x := model.UnblockedItem{ID: uuid.New(), ProjectID: s.project.ID, ProjectKey: "TEST", ItemNumber: 7, Title: "X", AssigneeID: &s.actor.UserID}
	s.watch(x.ID, outsider)
	s.watch(x.ID, s.actor.UserID)
	s.unblocks(blocker, x)

	s.setStatus(t, blocker, "cancelled")

	if events := s.blockersResolvedEvents(); len(events) != 0 {
		t.Fatalf("expected no event when only the actor and a non-member remain, got %+v", events)
	}
}

func TestUpdate_NoBlockersResolvedWhenStillBlocked(t *testing.T) {
	s := newBlockingNotifySetup(t)
	blocker := createTestWorkItem(t, s.testWorkItemSetup, s.actor, s.project.Key)
	s.unblocks(blocker) // ListUnblockedBy finds nothing: X still has another open blocker

	s.setStatus(t, blocker, "done")

	if events := s.blockersResolvedEvents(); len(events) != 0 {
		t.Fatalf("expected no event, got %+v", events)
	}
}

func TestUpdate_NoBlockersResolvedBetweenClosedCategories(t *testing.T) {
	s := newBlockingNotifySetup(t)
	blocker := createTestWorkItem(t, s.testWorkItemSetup, s.actor, s.project.Key)
	u1 := uuid.New()
	s.addMember(u1)
	s.setStatus(t, blocker, "done")
	s.unblocks(blocker, model.UnblockedItem{ID: uuid.New(), ProjectID: s.project.ID, ProjectKey: "TEST", ItemNumber: 3, Title: "X", AssigneeID: &u1})
	s.pub.events = nil

	s.setStatus(t, blocker, "cancelled")

	if events := s.blockersResolvedEvents(); len(events) != 0 {
		t.Fatalf("expected no event moving done -> cancelled, got %+v", events)
	}
}

// A recipient who can read X's project but not the blocker's gets an event
// that names no blocker; one who can read both gets the blocker's details.
func TestUpdate_BlockersResolvedHidesBlockerFromNonReaders(t *testing.T) {
	s := newBlockingNotifySetup(t)
	blocker := createTestWorkItem(t, s.testWorkItemSetup, s.actor, s.project.Key)
	otherProject := uuid.New()
	reader, outsider := uuid.New(), uuid.New()
	s.addMember(reader)
	for _, u := range []uuid.UUID{reader, outsider} {
		s.memberRepo.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: otherProject, UserID: u, Role: model.ProjectRoleMember})
	}
	x := model.UnblockedItem{ID: uuid.New(), ProjectID: otherProject, ProjectKey: "OTHER", ItemNumber: 4, Title: "X"}
	s.watch(x.ID, reader)
	s.watch(x.ID, outsider)
	s.unblocks(blocker, x)

	s.setStatus(t, blocker, "done")

	events := s.blockersResolvedEvents()
	if len(events) != 2 {
		t.Fatalf("expected one event per audience, got %d: %+v", len(events), events)
	}
	for _, evt := range events {
		switch {
		case slices.Equal(evt.RecipientIDs, []uuid.UUID{reader}):
			if evt.BlockerDisplayID != blocker.DisplayID || evt.BlockerTitle != blocker.Title {
				t.Errorf("reader's event should name the blocker: %+v", evt)
			}
		case slices.Equal(evt.RecipientIDs, []uuid.UUID{outsider}):
			if evt.BlockerDisplayID != "" || evt.BlockerTitle != "" {
				t.Errorf("outsider's event names the blocker: %+v", evt)
			}
		default:
			t.Errorf("unexpected recipients %v", evt.RecipientIDs)
		}
		if evt.WorkItemID != x.ID || evt.ProjectKey != "OTHER" {
			t.Errorf("event names the wrong item: %+v", evt)
		}
	}
}
