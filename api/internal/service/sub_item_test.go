package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func setupSubItemWorkflow(t *testing.T, s *testWorkItemSetup, project *model.Project) *model.Workflow {
	t.Helper()
	wf := createTestWorkflow("SubItem Workflow", []model.WorkflowStatus{
		{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
		{Name: "in_progress", DisplayName: "In Progress", Category: model.CategoryInProgress, Position: 1},
		{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 2},
		{Name: "cancelled", DisplayName: "Cancelled", Category: model.CategoryCancelled, Position: 3},
	}, []model.WorkflowTransition{
		{FromStatus: "open", ToStatus: "in_progress"},
		{FromStatus: "open", ToStatus: "done"},
		{FromStatus: "open", ToStatus: "cancelled"},
		{FromStatus: "in_progress", ToStatus: "done"},
		{FromStatus: "in_progress", ToStatus: "cancelled"},
		{FromStatus: "done", ToStatus: "open"},
	})
	if err := s.workflowRepo.Create(context.Background(), wf); err != nil {
		t.Fatalf("creating workflow: %v", err)
	}
	project.DefaultWorkflowID = &wf.ID
	if err := s.projectRepo.Update(context.Background(), project, nil); err != nil {
		t.Fatalf("updating project default workflow: %v", err)
	}
	return wf
}

func setupNamedProjectInNamespace(
	t *testing.T,
	s *testWorkItemSetup,
	key string,
	nsID *uuid.UUID,
	info *model.AuthInfo,
	role string,
) *model.Project {
	t.Helper()
	project := &model.Project{
		ID:          uuid.New(),
		Name:        "Project " + key,
		Key:         key,
		NamespaceID: nsID,
	}
	if err := s.projectRepo.Create(context.Background(), project); err != nil {
		t.Fatalf("creating project %s: %v", key, err)
	}
	s.itemRepo.projectKeys[project.ID] = key
	if info != nil {
		if err := s.memberRepo.Add(context.Background(), &model.ProjectMember{
			ID:        uuid.New(),
			ProjectID: project.ID,
			UserID:    info.UserID,
			Role:      role,
		}); err != nil {
			t.Fatalf("adding member to %s: %v", key, err)
		}
	}
	setupSubItemWorkflow(t, s, project)
	return project
}

func assertKeyedError(t *testing.T, err error, wantSentinel error, wantKey string, wantParams map[string]string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error wrapping %v with key %q, got nil", wantSentinel, wantKey)
	}
	if !errors.Is(err, wantSentinel) {
		t.Fatalf("expected error wrapping %v, got %v", wantSentinel, err)
	}
	gotKey, gotParams := model.ErrorKey(err)
	if gotKey != wantKey {
		t.Fatalf("expected error key %q, got %q (err=%v)", wantKey, gotKey, err)
	}
	for k, v := range wantParams {
		if gotParams[k] != v {
			t.Fatalf("expected param %q=%q, got %q (params=%v)", k, v, gotParams[k], gotParams)
		}
	}
	if len(wantParams) == 0 && len(gotParams) != 0 {
		t.Fatalf("expected empty params, got %v", gotParams)
	}
}

func findEvent(events []model.WorkItemEvent, eventType string) *model.WorkItemEvent {
	for i := range events {
		if events[i].EventType == eventType {
			return &events[i]
		}
	}
	return nil
}

func TestSubItems_CreateDefaults(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	nsID := uuid.New()
	proj := setupNamedProjectInNamespace(t, s, "PROJ", &nsID, owner, model.ProjectRoleOwner)

	parent, err := s.svc.Create(ctx, owner, proj.Key, CreateWorkItemInput{
		Type:     model.WorkItemTypeEpic,
		Title:    "Parent Feature",
		Priority: model.PriorityHigh,
	})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}

	sub1, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemInput{
		Title: "First sub-item",
	})
	if err != nil {
		t.Fatalf("CreateSubItem #1: %v", err)
	}
	if sub1.ProjectID != proj.ID || sub1.ProjectKey != proj.Key {
		t.Fatalf("expected inherited project %s, got %s (%s)", proj.Key, sub1.ProjectKey, sub1.ProjectID)
	}
	if sub1.Type != model.WorkItemTypeTask {
		t.Fatalf("expected default type %q, got %q", model.WorkItemTypeTask, sub1.Type)
	}
	if sub1.Priority != model.PriorityHigh {
		t.Fatalf("expected inherited priority %q, got %q", model.PriorityHigh, sub1.Priority)
	}
	if sub1.Status != "open" || sub1.StatusCategory != model.CategoryTodo {
		t.Fatalf("expected initial status open/todo, got %s/%s", sub1.Status, sub1.StatusCategory)
	}
	if sub1.Position != 0 {
		t.Fatalf("expected position 0, got %d", sub1.Position)
	}

	sub2, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemInput{
		Title: "Second sub-item",
	})
	if err != nil {
		t.Fatalf("CreateSubItem #2: %v", err)
	}
	if sub2.Position != 1 {
		t.Fatalf("expected position 1, got %d", sub2.Position)
	}

	parentEvents, _ := s.eventRepo.ListByWorkItem(ctx, parent.ID)
	added := findEvent(parentEvents, "sub_item_added")
	if added == nil {
		t.Fatalf("expected sub_item_added event on parent, got %+v", parentEvents)
	}
	if added.Metadata["child_id"] != sub1.ID.String() ||
		added.Metadata["child_display_id"] != sub1.DisplayID ||
		added.Metadata["child_title"] != sub1.Title {
		t.Fatalf("unexpected sub_item_added metadata: %+v", added.Metadata)
	}

	childEvents, _ := s.eventRepo.ListByWorkItem(ctx, sub1.ID)
	parentSet := findEvent(childEvents, "parent_set")
	if parentSet == nil {
		t.Fatalf("expected parent_set event on child, got %+v", childEvents)
	}
	if parentSet.Metadata["parent_id"] != parent.ID.String() ||
		parentSet.Metadata["parent_display_id"] != parent.DisplayID ||
		parentSet.Metadata["parent_title"] != parent.Title {
		t.Fatalf("unexpected parent_set metadata: %+v", parentSet.Metadata)
	}
}

func TestSubItems_LinkRejectsSelfCycleCrossNamespaceMaxDepth(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	ns1 := uuid.New()
	ns2 := uuid.New()
	projA := setupNamedProjectInNamespace(t, s, "PA", &ns1, owner, model.ProjectRoleOwner)
	projB := setupNamedProjectInNamespace(t, s, "PB", &ns2, owner, model.ProjectRoleOwner)

	// Self-parenting
	itemA, err := s.svc.Create(ctx, owner, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.svc.LinkSubItem(ctx, owner, projA.Key, itemA.ItemNumber, LinkSubItemInput{
		ChildDisplayID: itemA.DisplayID,
	})
	assertKeyedError(t, err, model.ErrValidation, "sub_item_self_parent", nil)

	// Cross-namespace
	itemB, err := s.svc.Create(ctx, owner, projB.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.svc.LinkSubItem(ctx, owner, projA.Key, itemA.ItemNumber, LinkSubItemInput{
		ChildDisplayID: itemB.DisplayID,
	})
	assertKeyedError(t, err, model.ErrValidation, "sub_item_cross_namespace", nil)

	// Ancestor cycle: L1 -> L2 -> L3; trying to link L1 under L3 must fail
	chain := make([]*model.WorkItem, model.MaxSubItemDepth+1)
	chain[0] = itemA
	for i := 1; i < model.MaxSubItemDepth; i++ {
		sub, err := s.svc.CreateSubItem(ctx, owner, projA.Key, chain[i-1].ItemNumber, CreateSubItemInput{
			Title: "Level",
		})
		if err != nil {
			t.Fatalf("creating depth level %d: %v", i+1, err)
		}
		fetched, err := s.svc.Get(ctx, owner, projA.Key, sub.ItemNumber)
		if err != nil {
			t.Fatal(err)
		}
		chain[i] = fetched
	}

	_, err = s.svc.LinkSubItem(ctx, owner, projA.Key, chain[2].ItemNumber, LinkSubItemInput{
		ChildDisplayID: chain[0].DisplayID,
	})
	assertKeyedError(t, err, model.ErrValidation, "sub_item_cycle", nil)

	// Depth > 8: chain[0..7] already has 8 levels (indices 0..7); adding a 9th under chain[7] fails
	leaf9, err := s.svc.Create(ctx, owner, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.svc.LinkSubItem(ctx, owner, projA.Key, chain[model.MaxSubItemDepth-1].ItemNumber, LinkSubItemInput{
		ChildDisplayID: leaf9.DisplayID,
	})
	assertKeyedError(t, err, model.ErrValidation, "sub_item_max_depth", map[string]string{"max_depth": "8"})

	// Subtree depth check: attaching a 2-level subtree (descDepth=1) under level 7 (7 + 1 + 1 = 9 > 8) fails
	subParent, err := s.svc.Create(ctx, owner, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.CreateSubItem(ctx, owner, projA.Key, subParent.ItemNumber, CreateSubItemInput{Title: "Leaf"}); err != nil {
		t.Fatal(err)
	}
	_, err = s.svc.LinkSubItem(ctx, owner, projA.Key, chain[model.MaxSubItemDepth-2].ItemNumber, LinkSubItemInput{
		ChildDisplayID: subParent.DisplayID,
	})
	assertKeyedError(t, err, model.ErrValidation, "sub_item_max_depth", map[string]string{"max_depth": "8"})

	// Invalid display ID format
	_, err = s.svc.LinkSubItem(ctx, owner, projA.Key, itemA.ItemNumber, LinkSubItemInput{
		ChildDisplayID: "not-a-display-id",
	})
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation for invalid display ID, got %v", err)
	}

	// Idempotent re-link to the same parent returns existing SubItemDetail
	existingChild, err := s.svc.LinkSubItem(ctx, owner, projA.Key, chain[0].ItemNumber, LinkSubItemInput{
		ChildDisplayID: chain[1].DisplayID,
	})
	if err != nil {
		t.Fatalf("expected idempotent re-link to succeed, got %v", err)
	}
	if existingChild.ID != chain[1].ID {
		t.Fatalf("expected existing child %s, got %s", chain[1].ID, existingChild.ID)
	}
}

// TestSubItems_BlockerSummary pins each child's open-blocker count on the list
// and on the link response, which the sub-item rows need to show a blocked child
// (ADEVT-408), and that a failed lookup still returns the list.
func TestSubItems_BlockerSummary(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	caller := userAuthInfo()
	nsID := uuid.New()
	proj := setupNamedProjectInNamespace(t, s, "BLKD", &nsID, caller, model.ProjectRoleMember)

	parent, err := s.svc.Create(ctx, caller, proj.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := s.svc.CreateSubItem(ctx, caller, proj.Key, parent.ItemNumber, CreateSubItemInput{Title: "Blocked"})
	if err != nil {
		t.Fatal(err)
	}
	free, err := s.svc.CreateSubItem(ctx, caller, proj.Key, parent.ItemNumber, CreateSubItemInput{Title: "Free"})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := s.svc.Create(ctx, caller, proj.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	s.itemRepo.blockerSummaries = map[uuid.UUID]model.BlockerSummary{
		blocked.ID: {Open: 2},
		linked.ID:  {Open: 1},
	}

	res, err := s.svc.ListSubItems(ctx, caller, proj.Key, parent.ItemNumber)
	if err != nil {
		t.Fatalf("ListSubItems: %v", err)
	}
	got := map[uuid.UUID]int{}
	for _, child := range res.Items {
		got[child.ID] = child.BlockerSummary.Open
	}
	if got[blocked.ID] != 2 || got[free.ID] != 0 {
		t.Fatalf("expected open blockers {blocked: 2, free: 0}, got %v", got)
	}

	detail, err := s.svc.LinkSubItem(ctx, caller, proj.Key, parent.ItemNumber, LinkSubItemInput{ChildDisplayID: linked.DisplayID})
	if err != nil {
		t.Fatalf("LinkSubItem: %v", err)
	}
	if detail.BlockerSummary.Open != 1 {
		t.Fatalf("expected linked child's open blockers 1, got %d", detail.BlockerSummary.Open)
	}

	s.itemRepo.blockerSummariesErr = errors.New("db down")
	res, err = s.svc.ListSubItems(ctx, caller, proj.Key, parent.ItemNumber)
	if err != nil {
		t.Fatalf("ListSubItems with failing blocker lookup: %v", err)
	}
	if len(res.Items) != 3 {
		t.Fatalf("expected 3 children despite failed blocker lookup, got %d", len(res.Items))
	}
	for _, child := range res.Items {
		if child.BlockerSummary.Open != 0 {
			t.Fatalf("expected zero blocker summary when lookup fails, got %+v", child.BlockerSummary)
		}
	}
}

func TestSubItems_LinkAlreadyHasParent_VisibleVsHidden(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	admin := adminAuthInfo()
	editor := userAuthInfo()
	nsID := uuid.New()

	projOldVisible := setupNamedProjectInNamespace(t, s, "OLDV", &nsID, editor, model.ProjectRoleViewer)
	projOldHidden := setupNamedProjectInNamespace(t, s, "OLDH", &nsID, admin, model.ProjectRoleOwner)
	projNew := setupNamedProjectInNamespace(t, s, "NEWP", &nsID, editor, model.ProjectRoleMember)
	projChild := setupNamedProjectInNamespace(t, s, "CHLD", &nsID, editor, model.ProjectRoleMember)

	// Make admin also member of projOldVisible/projChild/projNew via GlobalRoleAdmin
	// Create P_old_visible (number 10 via padding or direct check)
	for range 9 {
		if _, err := s.svc.Create(ctx, admin, projOldVisible.Key, validCreateInput()); err != nil {
			t.Fatal(err)
		}
	}
	pOldVisible, err := s.svc.Create(ctx, admin, projOldVisible.Key, CreateWorkItemInput{
		Type:  model.WorkItemTypeEpic,
		Title: "Old Visible Parent",
	})
	if err != nil {
		t.Fatal(err)
	}
	pOldHidden, err := s.svc.Create(ctx, admin, projOldHidden.Key, CreateWorkItemInput{
		Type:  model.WorkItemTypeEpic,
		Title: "Old Hidden Parent",
	})
	if err != nil {
		t.Fatal(err)
	}
	pNew, err := s.svc.Create(ctx, editor, projNew.Key, CreateWorkItemInput{
		Type:  model.WorkItemTypeEpic,
		Title: "New Parent",
	})
	if err != nil {
		t.Fatal(err)
	}

	childVisibleOld, err := s.svc.Create(ctx, editor, projChild.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.LinkSubItem(ctx, admin, projOldVisible.Key, pOldVisible.ItemNumber, LinkSubItemInput{
		ChildDisplayID: childVisibleOld.DisplayID,
	}); err != nil {
		t.Fatal(err)
	}

	// 1) Caller can read P_old + ReplaceParent: false -> sub_item_already_has_parent with params["parent"]
	_, err = s.svc.LinkSubItem(ctx, editor, projNew.Key, pNew.ItemNumber, LinkSubItemInput{
		ChildDisplayID: childVisibleOld.DisplayID,
		ReplaceParent:  false,
	})
	assertKeyedError(t, err, model.ErrConflict, "sub_item_already_has_parent", map[string]string{
		"parent": pOldVisible.DisplayID,
	})

	// 2) Caller lacks edit role on P_old (is only viewer) + ReplaceParent: true -> ErrForbidden
	_, err = s.svc.LinkSubItem(ctx, editor, projNew.Key, pNew.ItemNumber, LinkSubItemInput{
		ChildDisplayID: childVisibleOld.DisplayID,
		ReplaceParent:  true,
	})
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when lacking edit role on old parent project, got %v", err)
	}

	// 3) Caller cannot read P_old_hidden + ReplaceParent: false -> sub_item_already_has_hidden_parent with empty params
	childHiddenOld, err := s.svc.Create(ctx, editor, projChild.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.LinkSubItem(ctx, admin, projOldHidden.Key, pOldHidden.ItemNumber, LinkSubItemInput{
		ChildDisplayID: childHiddenOld.DisplayID,
	}); err != nil {
		t.Fatal(err)
	}
	_, err = s.svc.LinkSubItem(ctx, editor, projNew.Key, pNew.ItemNumber, LinkSubItemInput{
		ChildDisplayID: childHiddenOld.DisplayID,
		ReplaceParent:  false,
	})
	assertKeyedError(t, err, model.ErrConflict, "sub_item_already_has_hidden_parent", nil)

	// 4) Non-member on P_old_hidden + ReplaceParent: true -> ErrForbidden
	_, err = s.svc.LinkSubItem(ctx, editor, projNew.Key, pNew.ItemNumber, LinkSubItemInput{
		ChildDisplayID: childHiddenOld.DisplayID,
		ReplaceParent:  true,
	})
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden when non-member on old parent project, got %v", err)
	}

	// 5) Caller has edit role on P_old, P_new, C + ReplaceParent: true -> reparents & records 3 events
	if err := s.memberRepo.UpdateRole(ctx, projOldVisible.ID, editor.UserID, model.ProjectRoleMember); err != nil {
		t.Fatal(err)
	}
	moved, err := s.svc.LinkSubItem(ctx, editor, projNew.Key, pNew.ItemNumber, LinkSubItemInput{
		ChildDisplayID: childVisibleOld.DisplayID,
		ReplaceParent:  true,
	})
	if err != nil {
		t.Fatalf("expected reparent to succeed, got %v", err)
	}
	if moved.ID != childVisibleOld.ID {
		t.Fatalf("unexpected moved child ID: %s", moved.ID)
	}

	oldEvents, _ := s.eventRepo.ListByWorkItem(ctx, pOldVisible.ID)
	if findEvent(oldEvents, "sub_item_removed") == nil {
		t.Fatalf("expected sub_item_removed on old parent, got %+v", oldEvents)
	}
	newEvents, _ := s.eventRepo.ListByWorkItem(ctx, pNew.ID)
	if findEvent(newEvents, "sub_item_added") == nil {
		t.Fatalf("expected sub_item_added on new parent, got %+v", newEvents)
	}
	cEvents, _ := s.eventRepo.ListByWorkItem(ctx, childVisibleOld.ID)
	changed := findEvent(cEvents, "parent_changed")
	if changed == nil {
		t.Fatalf("expected parent_changed on child, got %+v", cEvents)
	}
	if changed.Metadata["old_parent_id"] != pOldVisible.ID.String() ||
		changed.Metadata["old_parent_display_id"] != pOldVisible.DisplayID ||
		changed.Metadata["old_parent_title"] != pOldVisible.Title ||
		changed.Metadata["new_parent_id"] != pNew.ID.String() ||
		changed.Metadata["new_parent_display_id"] != pNew.DisplayID ||
		changed.Metadata["new_parent_title"] != pNew.Title {
		t.Fatalf("unexpected parent_changed metadata: %+v", changed.Metadata)
	}
}

func TestSubItems_ListFiltersToVisibleProjectsButKeepsFullMeta(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	admin := adminAuthInfo()
	caller := userAuthInfo()
	nsID := uuid.New()

	projA := setupNamedProjectInNamespace(t, s, "PROJA", &nsID, caller, model.ProjectRoleMember)
	projB := setupNamedProjectInNamespace(t, s, "PROJB", &nsID, admin, model.ProjectRoleOwner)

	parent, err := s.svc.Create(ctx, caller, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	c1, err := s.svc.CreateSubItem(ctx, caller, projA.Key, parent.ItemNumber, CreateSubItemInput{Title: "Visible open"})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := s.svc.CreateSubItem(ctx, caller, projA.Key, parent.ItemNumber, CreateSubItemInput{Title: "Visible done"})
	if err != nil {
		t.Fatal(err)
	}
	doneStatus := "done"
	if _, err := s.svc.Update(ctx, caller, projA.Key, c2.ItemNumber, UpdateWorkItemInput{Status: &doneStatus}); err != nil {
		t.Fatal(err)
	}
	// Attach hidden child in projB under parent in projA using admin
	c3, err := s.svc.CreateSubItem(ctx, admin, projA.Key, parent.ItemNumber, CreateSubItemInput{
		Title:      "Hidden sibling done",
		ProjectKey: projB.Key,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Update(ctx, admin, projB.Key, c3.ItemNumber, UpdateWorkItemInput{Status: &doneStatus}); err != nil {
		t.Fatal(err)
	}

	res, err := s.svc.ListSubItems(ctx, caller, projA.Key, parent.ItemNumber)
	if err != nil {
		t.Fatalf("ListSubItems: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("expected 2 visible items, got %d", len(res.Items))
	}
	if res.Items[0].ID != c1.ID || res.Items[1].ID != c2.ID {
		t.Fatalf("unexpected visible items: %+v", res.Items)
	}
	if res.Total != 3 {
		t.Fatalf("expected Total=3 across all projects, got %d", res.Total)
	}
	if res.Completed != 2 {
		t.Fatalf("expected Completed=2 across all projects, got %d", res.Completed)
	}

	// Verify Get on hiddenChild redacts parent for a viewer of projB who cannot read projA
	projBViewer := userAuthInfo()
	if err := s.memberRepo.Add(ctx, &model.ProjectMember{
		ID:        uuid.New(),
		ProjectID: projB.ID,
		UserID:    projBViewer.UserID,
		Role:      model.ProjectRoleViewer,
	}); err != nil {
		t.Fatal(err)
	}
	gotHiddenChild, err := s.svc.Get(ctx, projBViewer, projB.Key, c3.ItemNumber)
	if err != nil {
		t.Fatalf("Get on projB child: %v", err)
	}
	if gotHiddenChild.Parent != nil || gotHiddenChild.ParentID != nil {
		t.Fatalf("expected Parent and ParentID to be redacted for caller without access to parent project, got Parent=%+v ParentID=%v", gotHiddenChild.Parent, gotHiddenChild.ParentID)
	}
}

func TestSubItems_CompletionGate_BlocksDoneAllowsCancelledAndCatchesOpenGrandchild(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	nsID := uuid.New()
	proj := setupNamedProjectInNamespace(t, s, "GATE", &nsID, owner, model.ProjectRoleOwner)

	parent, err := s.svc.Create(ctx, owner, proj.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	directChild, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemInput{Title: "Direct child"})
	if err != nil {
		t.Fatal(err)
	}
	grandChild, err := s.svc.CreateSubItem(ctx, owner, proj.Key, directChild.ItemNumber, CreateSubItemInput{Title: "Open grandchild"})
	if err != nil {
		t.Fatal(err)
	}

	// Complete grandchild first so directChild can move to done, then wait:
	// Move directChild to done while grandchild is open would also block; to create a done direct child with an open grandchild:
	// First complete directChild while it has no children? Wait: spec allows attaching an open child under an already-done parent!
	doneStatus := "done"
	if _, err := s.svc.Update(ctx, owner, proj.Key, grandChild.ItemNumber, UpdateWorkItemInput{Status: &doneStatus}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Update(ctx, owner, proj.Key, directChild.ItemNumber, UpdateWorkItemInput{Status: &doneStatus}); err != nil {
		t.Fatal(err)
	}
	// Reopen grandchild under already-done directChild (and verify directChild stays done!)
	openStatus := "open"
	if _, err := s.svc.Update(ctx, owner, proj.Key, grandChild.ItemNumber, UpdateWorkItemInput{Status: &openStatus}); err != nil {
		t.Fatalf("reopening child under done parent should succeed: %v", err)
	}
	directReloaded, err := s.svc.Get(ctx, owner, proj.Key, directChild.ItemNumber)
	if err != nil {
		t.Fatal(err)
	}
	if directReloaded.Status != "done" {
		t.Fatalf("reopening child must not alter parent status, got %q", directReloaded.Status)
	}

	// Now directChild is done, but grandChild is open: moving parent to done must fail with sub_items_incomplete count=1
	_, err = s.svc.Update(ctx, owner, proj.Key, parent.ItemNumber, UpdateWorkItemInput{Status: &doneStatus})
	assertKeyedError(t, err, model.ErrConflict, "sub_items_incomplete", map[string]string{"count": "1"})

	// Moving parent to cancelled while open descendants exist must succeed
	cancelledStatus := "cancelled"
	cancelledParent, err := s.svc.Update(ctx, owner, proj.Key, parent.ItemNumber, UpdateWorkItemInput{Status: &cancelledStatus})
	if err != nil {
		t.Fatalf("moving parent to cancelled should succeed with open sub-items: %v", err)
	}
	if cancelledParent.Status != "cancelled" {
		t.Fatalf("expected cancelled status, got %q", cancelledParent.Status)
	}

	// Reset parent to open (or create a fresh parent) and test done succeeds when all descendants are done or cancelled
	parent2, err := s.svc.Create(ctx, owner, proj.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	cDone, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent2.ItemNumber, CreateSubItemInput{Title: "Done child"})
	if err != nil {
		t.Fatal(err)
	}
	cCancel, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent2.ItemNumber, CreateSubItemInput{Title: "Cancelled child"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Update(ctx, owner, proj.Key, cDone.ItemNumber, UpdateWorkItemInput{Status: &doneStatus}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Update(ctx, owner, proj.Key, cCancel.ItemNumber, UpdateWorkItemInput{Status: &cancelledStatus}); err != nil {
		t.Fatal(err)
	}
	completedParent, err := s.svc.Update(ctx, owner, proj.Key, parent2.ItemNumber, UpdateWorkItemInput{Status: &doneStatus})
	if err != nil {
		t.Fatalf("expected parent completion to succeed when all sub-items are done/cancelled, got %v", err)
	}
	if completedParent.Status != "done" {
		t.Fatalf("expected done, got %q", completedParent.Status)
	}
}

func TestSubItems_DeleteChildAndDeleteParent(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	nsID := uuid.New()
	proj := setupNamedProjectInNamespace(t, s, "DEL", &nsID, owner, model.ProjectRoleOwner)

	parent, err := s.svc.Create(ctx, owner, proj.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	child1, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemInput{Title: "Child 1"})
	if err != nil {
		t.Fatal(err)
	}
	child2, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemInput{Title: "Child 2"})
	if err != nil {
		t.Fatal(err)
	}
	child3, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemInput{Title: "Child 3"})
	if err != nil {
		t.Fatal(err)
	}

	// Delete child1: clears its parent_id and records sub_item_removed on parent
	if err := s.svc.Delete(ctx, owner, proj.Key, child1.ItemNumber); err != nil {
		t.Fatalf("deleting child1: %v", err)
	}
	rawChild1 := s.itemRepo.items[child1.ID]
	if rawChild1.ParentID != nil {
		t.Fatalf("expected deleted child parent_id to be nil, got %v", rawChild1.ParentID)
	}
	parentEvents, _ := s.eventRepo.ListByWorkItem(ctx, parent.ID)
	removedEvt := findEvent(parentEvents, "sub_item_removed")
	if removedEvt == nil || removedEvt.Metadata["child_id"] != child1.ID.String() {
		t.Fatalf("expected sub_item_removed for child1 on parent, got %+v", parentEvents)
	}

	// Delete parent: detaches child2 and child3 (leaving them alive) and records parent_removed on each
	if err := s.svc.Delete(ctx, owner, proj.Key, parent.ItemNumber); err != nil {
		t.Fatalf("deleting parent: %v", err)
	}
	for _, cid := range []int{child2.ItemNumber, child3.ItemNumber} {
		surviving, err := s.svc.Get(ctx, owner, proj.Key, cid)
		if err != nil {
			t.Fatalf("expected surviving child #%d to remain alive, got %v", cid, err)
		}
		if surviving.ParentID != nil || surviving.Parent != nil {
			t.Fatalf("expected surviving child #%d to be detached, got ParentID=%v Parent=%+v", cid, surviving.ParentID, surviving.Parent)
		}
		evts, _ := s.eventRepo.ListByWorkItem(ctx, surviving.ID)
		pRemoved := findEvent(evts, "parent_removed")
		if pRemoved == nil || pRemoved.Metadata["parent_id"] != parent.ID.String() {
			t.Fatalf("expected parent_removed event on surviving child #%d, got %+v", cid, evts)
		}
	}
}

func TestSubItems_ReorderPreservesHiddenChildren(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	admin := adminAuthInfo()
	caller := userAuthInfo()
	nsID := uuid.New()

	projA := setupNamedProjectInNamespace(t, s, "REOA", &nsID, caller, model.ProjectRoleMember)
	projB := setupNamedProjectInNamespace(t, s, "REOB", &nsID, admin, model.ProjectRoleOwner)

	parent, err := s.svc.Create(ctx, caller, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.svc.CreateSubItem(ctx, caller, projA.Key, parent.ItemNumber, CreateSubItemInput{Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := s.svc.CreateSubItem(ctx, admin, projA.Key, parent.ItemNumber, CreateSubItemInput{
		Title:      "Hidden",
		ProjectKey: projB.Key,
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.svc.CreateSubItem(ctx, caller, projA.Key, parent.ItemNumber, CreateSubItemInput{Title: "B"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.svc.CreateSubItem(ctx, caller, projA.Key, parent.ItemNumber, CreateSubItemInput{Title: "C"})
	if err != nil {
		t.Fatal(err)
	}

	// Reject unknown ID
	err = s.svc.ReorderSubItems(ctx, caller, projA.Key, parent.ItemNumber, []uuid.UUID{c.ID, uuid.New(), a.ID, b.ID})
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation for unknown child ID, got %v", err)
	}

	// Reject hidden child ID supplied directly by caller
	err = s.svc.ReorderSubItems(ctx, caller, projA.Key, parent.ItemNumber, []uuid.UUID{c.ID, hidden.ID, a.ID, b.ID})
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation for hidden child ID, got %v", err)
	}

	// Reject duplicate visible ID
	err = s.svc.ReorderSubItems(ctx, caller, projA.Key, parent.ItemNumber, []uuid.UUID{c.ID, c.ID, a.ID, b.ID})
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation for duplicate child ID, got %v", err)
	}

	// Valid visible IDs [c, a, b] -> [c, hidden, a, b]
	if err := s.svc.ReorderSubItems(ctx, caller, projA.Key, parent.ItemNumber, []uuid.UUID{c.ID, a.ID, b.ID}); err != nil {
		t.Fatalf("ReorderSubItems: %v", err)
	}

	allOrdered, err := s.itemRepo.ListSubItems(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(allOrdered) != 4 {
		t.Fatalf("expected 4 children, got %d", len(allOrdered))
	}
	wantIDs := []uuid.UUID{c.ID, hidden.ID, a.ID, b.ID}
	for i, wantID := range wantIDs {
		if allOrdered[i].ID != wantID {
			t.Fatalf("slot %d: got %s, want %s", i, allOrdered[i].ID, wantID)
		}
		if allOrdered[i].Position != i {
			t.Fatalf("slot %d: position=%d, want %d", i, allOrdered[i].Position, i)
		}
	}
}

func TestSubItems_UnlinkAndLifecycleDetach(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	admin := adminAuthInfo()
	owner := userAuthInfo()
	viewer := userAuthInfo()
	nsID := uuid.New()

	projA := setupNamedProjectInNamespace(t, s, "UNLA", &nsID, owner, model.ProjectRoleOwner)
	projB := setupNamedProjectInNamespace(t, s, "UNLB", &nsID, owner, model.ProjectRoleOwner)
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{
		ID: uuid.New(), ProjectID: projA.ID, UserID: viewer.UserID, Role: model.ProjectRoleViewer,
	})

	parentA, err := s.svc.Create(ctx, owner, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	sameChild, err := s.svc.CreateSubItem(ctx, owner, projA.Key, parentA.ItemNumber, CreateSubItemInput{Title: "Same project child"})
	if err != nil {
		t.Fatal(err)
	}

	// Viewer cannot unlink
	if err := s.svc.UnlinkSubItem(ctx, viewer, projA.Key, parentA.ItemNumber, sameChild.ID); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for viewer unlink, got %v", err)
	}

	// Unlinking unrelated item returns ErrNotFound
	unrelated, err := s.svc.Create(ctx, owner, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.svc.UnlinkSubItem(ctx, owner, projA.Key, parentA.ItemNumber, unrelated.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unrelated item, got %v", err)
	}

	// Happy path unlink
	if err := s.svc.UnlinkSubItem(ctx, owner, projA.Key, parentA.ItemNumber, sameChild.ID); err != nil {
		t.Fatalf("UnlinkSubItem: %v", err)
	}
	unlinked, err := s.svc.Get(ctx, owner, projA.Key, sameChild.ItemNumber)
	if err != nil {
		t.Fatal(err)
	}
	if unlinked.ParentID != nil || unlinked.Parent != nil {
		t.Fatalf("expected unlinked child to have nil parent, got ParentID=%v Parent=%+v", unlinked.ParentID, unlinked.Parent)
	}
	if findEvent(s.eventRepo.events[parentA.ID], "sub_item_removed") == nil {
		t.Fatalf("expected sub_item_removed on parent")
	}
	if findEvent(s.eventRepo.events[sameChild.ID], "parent_removed") == nil {
		t.Fatalf("expected parent_removed on child")
	}

	// Lifecycle detach: bidirectional cross-project links involving projB while preserving same-project link in projA
	if _, err := s.svc.LinkSubItem(ctx, owner, projA.Key, parentA.ItemNumber, LinkSubItemInput{ChildDisplayID: sameChild.DisplayID}); err != nil {
		t.Fatal(err)
	}
	crossChildInB, err := s.svc.CreateSubItem(ctx, owner, projA.Key, parentA.ItemNumber, CreateSubItemInput{
		Title:      "Child in B",
		ProjectKey: projB.Key,
	})
	if err != nil {
		t.Fatal(err)
	}
	parentB, err := s.svc.Create(ctx, owner, projB.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	crossChildInA, err := s.svc.CreateSubItem(ctx, owner, projB.Key, parentB.ItemNumber, CreateSubItemInput{
		Title:      "Child in A",
		ProjectKey: projA.Key,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := s.svc.DetachCrossProjectSubItems(ctx, admin, projB.ID); err != nil {
		t.Fatalf("DetachCrossProjectSubItems: %v", err)
	}

	// Same-project link in projA remains attached
	stillLinked, err := s.svc.Get(ctx, owner, projA.Key, sameChild.ItemNumber)
	if err != nil {
		t.Fatal(err)
	}
	if stillLinked.ParentID == nil || *stillLinked.ParentID != parentA.ID {
		t.Fatalf("expected same-project link to remain attached, got %v", stillLinked.ParentID)
	}

	// Cross-project links in both directions are detached with dual-sided audit events
	gotCrossA, err := s.svc.Get(ctx, owner, projA.Key, crossChildInA.ItemNumber)
	if err != nil {
		t.Fatal(err)
	}
	if gotCrossA.ParentID != nil {
		t.Fatalf("expected crossChildInA to be detached, got %v", gotCrossA.ParentID)
	}
	if findEvent(s.eventRepo.events[crossChildInA.ID], "parent_removed") == nil {
		t.Fatalf("expected parent_removed on crossChildInA")
	}
	if findEvent(s.eventRepo.events[parentB.ID], "sub_item_removed") == nil {
		t.Fatalf("expected sub_item_removed on parentB")
	}
	if s.itemRepo.items[crossChildInB.ID].ParentID != nil {
		t.Fatalf("expected crossChildInB to be detached, got %v", s.itemRepo.items[crossChildInB.ID].ParentID)
	}
	if findEvent(s.eventRepo.events[crossChildInB.ID], "parent_removed") == nil {
		t.Fatalf("expected parent_removed on crossChildInB")
	}
	if findEvent(s.eventRepo.events[parentA.ID], "sub_item_removed") == nil {
		t.Fatalf("expected sub_item_removed on parentA")
	}
}

func TestSubItems_CreateAndUpdateParentRouting(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	nsID := uuid.New()
	proj := setupNamedProjectInNamespace(t, s, "ROUT", &nsID, owner, model.ProjectRoleOwner)

	p1, err := s.svc.Create(ctx, owner, proj.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	p2, err := s.svc.Create(ctx, owner, proj.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}

	// Create item directly with ParentID
	child, err := s.svc.Create(ctx, owner, proj.Key, CreateWorkItemInput{
		Type:     model.WorkItemTypeTask,
		Title:    "Direct parented child",
		Priority: model.PriorityMedium,
		ParentID: &p1.ID,
	})
	if err != nil {
		t.Fatalf("Create with ParentID: %v", err)
	}
	if child.Parent == nil || child.Parent.ID != p1.ID {
		t.Fatalf("expected enriched Parent=%s, got %+v", p1.ID, child.Parent)
	}
	if findEvent(s.eventRepo.events[p1.ID], "sub_item_added") == nil ||
		findEvent(s.eventRepo.events[child.ID], "parent_set") == nil {
		t.Fatalf("expected dual-sided events on Create with ParentID")
	}

	// Update reparents child from p1 to p2 directly (allowReplace=true)
	reparented, err := s.svc.Update(ctx, owner, proj.Key, child.ItemNumber, UpdateWorkItemInput{
		ParentID: &p2.ID,
	})
	if err != nil {
		t.Fatalf("Update reparent: %v", err)
	}
	if reparented.Parent == nil || reparented.Parent.ID != p2.ID {
		t.Fatalf("expected reparented Parent=%s, got %+v", p2.ID, reparented.Parent)
	}
	if findEvent(s.eventRepo.events[p1.ID], "sub_item_removed") == nil ||
		findEvent(s.eventRepo.events[p2.ID], "sub_item_added") == nil ||
		findEvent(s.eventRepo.events[child.ID], "parent_changed") == nil {
		t.Fatalf("expected reparent dual-sided events on Update")
	}

	// Update rejects cycle via PATCH parent_id
	if _, err := s.svc.Update(ctx, owner, proj.Key, p2.ItemNumber, UpdateWorkItemInput{
		ParentID: &child.ID,
	}); !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected cycle error on Update, got %v", err)
	}

	// Update ClearParent detaches and records sub_item_removed + parent_removed
	cleared, err := s.svc.Update(ctx, owner, proj.Key, child.ItemNumber, UpdateWorkItemInput{
		ClearParent: true,
	})
	if err != nil {
		t.Fatalf("Update ClearParent: %v", err)
	}
	if cleared.ParentID != nil || cleared.Parent != nil {
		t.Fatalf("expected cleared parent, got ParentID=%v Parent=%+v", cleared.ParentID, cleared.Parent)
	}
	if findEvent(s.eventRepo.events[p2.ID], "sub_item_removed") == nil ||
		findEvent(s.eventRepo.events[child.ID], "parent_removed") == nil {
		t.Fatalf("expected parent_removed and sub_item_removed on ClearParent")
	}
}

func TestSubItems_EnrichmentListAndWatchlist(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	admin := adminAuthInfo()
	caller := userAuthInfo()
	nsID := uuid.New()

	projA := setupNamedProjectInNamespace(t, s, "ENRA", &nsID, caller, model.ProjectRoleMember)
	projB := setupNamedProjectInNamespace(t, s, "ENRB", &nsID, admin, model.ProjectRoleOwner)

	// Parent in projB (unreadable to caller) with child in projA (readable to caller)
	parentB, err := s.svc.Create(ctx, admin, projB.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	childA, err := s.svc.CreateSubItem(ctx, admin, projB.Key, parentB.ItemNumber, CreateSubItemInput{
		Title:      "Child in A",
		ProjectKey: projA.Key,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Grandchild in projB (unreadable to caller) under childA
	if _, err := s.svc.CreateSubItem(ctx, admin, projA.Key, childA.ItemNumber, CreateSubItemInput{
		Title:      "Hidden grandchild in B",
		ProjectKey: projB.Key,
	}); err != nil {
		t.Fatal(err)
	}

	// Watch childA as caller
	if _, err := s.svc.ToggleWatch(ctx, caller, projA.Key, childA.ItemNumber); err != nil {
		t.Fatal(err)
	}

	// List in projA: childA should have SubItemSummary (Total=1) and redacted Parent/ParentID
	listRes, err := s.svc.List(ctx, caller, projA.Key, &model.WorkItemFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listRes.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(listRes.Items))
	}
	got := listRes.Items[0]
	if got.SubItemSummary == nil || got.SubItemSummary.Total != 1 {
		t.Fatalf("expected SubItemSummary total=1, got %+v", got.SubItemSummary)
	}
	if got.Parent != nil || got.ParentID != nil {
		t.Fatalf("expected hidden parent redacted in List, got Parent=%+v ParentID=%v", got.Parent, got.ParentID)
	}

	// Admin List in projA sees Parent summary
	adminList, err := s.svc.List(ctx, admin, projA.Key, &model.WorkItemFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if adminList.Items[0].Parent == nil || adminList.Items[0].Parent.ID != parentB.ID {
		t.Fatalf("expected admin to see Parent=%s, got %+v", parentB.ID, adminList.Items[0].Parent)
	}

	// ListWatchedItems single-project & all-projects enrich SubItemSummary and redact hidden Parent
	for _, keys := range [][]string{{projA.Key}, nil} {
		watched, err := s.svc.ListWatchedItems(ctx, caller, keys, &model.WorkItemFilter{})
		if err != nil {
			t.Fatalf("ListWatchedItems(%v): %v", keys, err)
		}
		if len(watched.Items) != 1 {
			t.Fatalf("expected 1 watched item for %v, got %d", keys, len(watched.Items))
		}
		if watched.Items[0].SubItemSummary == nil || watched.Items[0].SubItemSummary.Total != 1 {
			t.Fatalf("expected SubItemSummary on watched item, got %+v", watched.Items[0].SubItemSummary)
		}
		if watched.Items[0].Parent != nil || watched.Items[0].ParentID != nil {
			t.Fatalf("expected hidden Parent redacted on watched item, got %+v", watched.Items[0].Parent)
		}
	}
}

func TestSubItems_PermissionsAndCustomerDenied(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	viewer := userAuthInfo()
	customer := userAuthInfo()
	nsID := uuid.New()

	proj := setupNamedProjectInNamespace(t, s, "PERM", &nsID, owner, model.ProjectRoleOwner)
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{ID: uuid.New(), ProjectID: proj.ID, UserID: viewer.UserID, Role: model.ProjectRoleViewer})
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{ID: uuid.New(), ProjectID: proj.ID, UserID: customer.UserID, Role: model.ProjectRoleCustomer})

	parent, err := s.svc.Create(ctx, owner, proj.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.CreateSubItem(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemInput{Title: "Item"}); err != nil {
		t.Fatal(err)
	}

	// Viewer can list, cannot create/link/reorder
	res, err := s.svc.ListSubItems(ctx, viewer, proj.Key, parent.ItemNumber)
	if err != nil || res.Total != 1 {
		t.Fatalf("expected viewer to list sub-items, got res=%+v err=%v", res, err)
	}
	if _, err := s.svc.CreateSubItem(ctx, viewer, proj.Key, parent.ItemNumber, CreateSubItemInput{Title: "No"}); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for viewer CreateSubItem, got %v", err)
	}
	if err := s.svc.ReorderSubItems(ctx, viewer, proj.Key, parent.ItemNumber, nil); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for viewer ReorderSubItems, got %v", err)
	}

	// Customer cannot list/create sub-items
	if _, err := s.svc.ListSubItems(ctx, customer, proj.Key, parent.ItemNumber); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for customer ListSubItems, got %v", err)
	}

	// Unknown parent returns ErrNotFound
	if _, err := s.svc.ListSubItems(ctx, owner, proj.Key, 9999); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown parent, got %v", err)
	}
}

func TestSubItems_AdminCustomerNilNamespaceAndErrorBranches(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	admin := adminAuthInfo()
	owner := userAuthInfo()
	customer := userAuthInfo()
	viewer := userAuthInfo()
	nsID := uuid.New()

	projA := setupNamedProjectInNamespace(t, s, "BRNA", &nsID, owner, model.ProjectRoleOwner)
	projB := setupNamedProjectInNamespace(t, s, "BRNB", &nsID, admin, model.ProjectRoleOwner)
	projNilNS := setupNamedProjectInNamespace(t, s, "BRNC", nil, owner, model.ProjectRoleOwner)
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{ID: uuid.New(), ProjectID: projB.ID, UserID: customer.UserID, Role: model.ProjectRoleCustomer})
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{ID: uuid.New(), ProjectID: projA.ID, UserID: viewer.UserID, Role: model.ProjectRoleViewer})

	parentB, err := s.svc.Create(ctx, admin, projB.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	parentA, err := s.svc.Create(ctx, owner, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	childA1, err := s.svc.CreateSubItem(ctx, admin, projB.Key, parentB.ItemNumber, CreateSubItemInput{Title: "A1", ProjectKey: projA.Key})
	if err != nil {
		t.Fatal(err)
	}
	childA2, err := s.svc.CreateSubItem(ctx, admin, projB.Key, parentB.ItemNumber, CreateSubItemInput{Title: "A2", ProjectKey: projA.Key})
	if err != nil {
		t.Fatal(err)
	}
	// Make owner a member of projA only -> ListSubItems as admin sees all cross-project children
	adminList, err := s.svc.ListSubItems(ctx, admin, projB.Key, parentB.ItemNumber)
	if err != nil || len(adminList.Items) != 2 || adminList.Total != 2 {
		t.Fatalf("expected admin ListSubItems to return 2 items, got %+v err=%v", adminList, err)
	}

	// Admin hasReadAccess + List caching across multiple items sharing cross-project parent
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{ID: uuid.New(), ProjectID: projB.ID, UserID: viewer.UserID, Role: model.ProjectRoleViewer})
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{ID: uuid.New(), ProjectID: projA.ID, UserID: owner.UserID, Role: model.ProjectRoleMember})
	viewerListA, err := s.svc.List(ctx, viewer, projA.Key, &model.WorkItemFilter{})
	if err != nil || len(viewerListA.Items) != 3 {
		t.Fatalf("expected 3 items in projA, got %+v err=%v", viewerListA, err)
	}
	// childA1 and childA2 both have parentB -> exercises parentProjectCache hit
	for _, it := range viewerListA.Items {
		if (it.ID == childA1.ID || it.ID == childA2.ID) && (it.Parent == nil || it.Parent.ID != parentB.ID) {
			t.Fatalf("expected viewer to see parentB on %s, got %+v", it.DisplayID, it.Parent)
		}
	}

	// Customer on P_old (projB) linking childA1 (with ReplaceParent: false) must see hidden_parent error
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{ID: uuid.New(), ProjectID: projA.ID, UserID: customer.UserID, Role: model.ProjectRoleMember})
	_, err = s.svc.LinkSubItem(ctx, customer, projA.Key, parentA.ItemNumber, LinkSubItemInput{
		ChildDisplayID: childA1.DisplayID,
		ReplaceParent:  false,
	})
	assertKeyedError(t, err, model.ErrConflict, "sub_item_already_has_hidden_parent", nil)

	// Nil namespace vs non-nil namespace rejects cross-namespace
	itemNilNS, err := s.svc.Create(ctx, owner, projNilNS.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.svc.LinkSubItem(ctx, owner, projA.Key, parentA.ItemNumber, LinkSubItemInput{
		ChildDisplayID: itemNilNS.DisplayID,
	})
	assertKeyedError(t, err, model.ErrValidation, "sub_item_cross_namespace", nil)

	// Both nil namespace allowed
	projNilNS2 := setupNamedProjectInNamespace(t, s, "BRND", nil, owner, model.ProjectRoleOwner)
	parentNil, err := s.svc.Create(ctx, owner, projNilNS2.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.LinkSubItem(ctx, owner, projNilNS2.Key, parentNil.ItemNumber, LinkSubItemInput{
		ChildDisplayID: itemNilNS.DisplayID,
	}); err != nil {
		t.Fatalf("expected both-nil namespaces to link cleanly, got %v", err)
	}

	// Missing parent/child error branches
	if _, err := s.svc.CreateSubItem(ctx, owner, "NOPE", 1, CreateSubItemInput{Title: "x"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := s.svc.CreateSubItem(ctx, owner, projA.Key, 9999, CreateSubItemInput{Title: "x"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := s.svc.LinkSubItem(ctx, owner, "NOPE", 1, LinkSubItemInput{ChildDisplayID: "BRNA-1"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := s.svc.LinkSubItem(ctx, owner, projA.Key, 9999, LinkSubItemInput{ChildDisplayID: "BRNA-1"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := s.svc.LinkSubItem(ctx, owner, projA.Key, parentA.ItemNumber, LinkSubItemInput{ChildDisplayID: "NOPE-1"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := s.svc.LinkSubItem(ctx, owner, projA.Key, parentA.ItemNumber, LinkSubItemInput{ChildDisplayID: "BRNA-9999"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := s.svc.ReorderSubItems(ctx, owner, "NOPE", 1, nil); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := s.svc.ReorderSubItems(ctx, owner, projA.Key, 9999, nil); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := s.svc.UnlinkSubItem(ctx, owner, "NOPE", 1, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := s.svc.UnlinkSubItem(ctx, owner, projA.Key, 9999, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := s.svc.UnlinkSubItem(ctx, owner, projA.Key, parentA.ItemNumber, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Nil auth / empty items in enrichWorkItemsWithHierarchy & workItemDisplayID fallback
	s.svc.enrichWorkItemsWithHierarchy(ctx, nil, nil)
	items := []model.WorkItem{{ID: childA1.ID, ProjectID: projA.ID, ParentID: &parentB.ID}}
	s.svc.enrichWorkItemsWithHierarchy(ctx, nil, items)
	if items[0].ParentID != nil || items[0].Parent != nil {
		t.Fatalf("expected nil auth to redact ParentID and Parent")
	}
	if got := workItemDisplayID(&model.WorkItem{ItemNumber: 7}, &model.Project{Key: "ABC"}); got != "ABC-7" {
		t.Fatalf("expected ABC-7, got %q", got)
	}
}
