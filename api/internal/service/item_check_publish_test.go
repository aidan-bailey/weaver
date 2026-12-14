package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// itemChecksFlag returns a cache over a settings mock holding the
// feature_item_checks switch.
func itemChecksFlag(on bool) *FeatureFlagCache {
	settings := &mockFlagSettings{settings: map[string]*model.SystemSetting{}}
	if on {
		settings.settings[model.SettingFeatureItemChecks] = &model.SystemSetting{
			Key: model.SettingFeatureItemChecks, Value: []byte("true"),
		}
	}
	return NewFeatureFlagCache(model.SettingFeatureItemChecks, time.Hour, settings)
}

// itemCheckMarks returns the ID sets of the item_check.mark events published.
func itemCheckMarks(t *testing.T, pub *mockPublisher) [][]uuid.UUID {
	t.Helper()
	pub.mu.Lock()
	defer pub.mu.Unlock()
	var out [][]uuid.UUID
	for _, e := range pub.events {
		if e.subject != model.SubjectItemCheckMark {
			continue
		}
		evt, ok := e.payload.(model.ItemCheckMarkEvent)
		if !ok {
			t.Fatalf("item_check.mark payload is %T, want model.ItemCheckMarkEvent", e.payload)
		}
		out = append(out, evt.WorkItemIDs)
	}
	return out
}

func resetPublisher(pub *mockPublisher) {
	pub.mu.Lock()
	defer pub.mu.Unlock()
	pub.events = nil
}

func sortedUUIDs(ids []uuid.UUID) []uuid.UUID {
	out := append([]uuid.UUID(nil), ids...)
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// requireOneMark fails unless exactly one item_check.mark event was published,
// naming exactly want (in any order).
func requireOneMark(t *testing.T, pub *mockPublisher, want ...uuid.UUID) {
	t.Helper()
	marks := itemCheckMarks(t, pub)
	if len(marks) != 1 {
		t.Fatalf("published %d item_check.mark events (%v), want 1", len(marks), marks)
	}
	got, w := sortedUUIDs(marks[0]), sortedUUIDs(want)
	if len(got) != len(w) {
		t.Fatalf("event names %v, want %v", got, w)
	}
	for i := range got {
		if got[i] != w[i] {
			t.Fatalf("event names %v, want %v", got, w)
		}
	}
}

func TestPublishItemCheckMark(t *testing.T) {
	a, b := uuid.New(), uuid.New()

	t.Run("one event with the IDs deduplicated and the nil ID dropped", func(t *testing.T) {
		pub := &mockPublisher{}
		publishItemCheckMark(context.Background(), pub, itemChecksFlag(true), a, uuid.Nil, b, a)
		requireOneMark(t, pub, a, b)
		pub.mu.Lock()
		defer pub.mu.Unlock()
		if pub.events[0].subject != "item_check.mark" {
			t.Fatalf("subject = %q, want item_check.mark", pub.events[0].subject)
		}
	})

	t.Run("nothing without a publisher or a cache", func(t *testing.T) {
		publishItemCheckMark(context.Background(), nil, itemChecksFlag(true), a)
		pub := &mockPublisher{}
		publishItemCheckMark(context.Background(), pub, nil, a)
		if marks := itemCheckMarks(t, pub); len(marks) != 0 {
			t.Fatalf("published %v with a nil cache", marks)
		}
	})

	t.Run("nothing with the flag off", func(t *testing.T) {
		pub := &mockPublisher{}
		publishItemCheckMark(context.Background(), pub, itemChecksFlag(false), a)
		if marks := itemCheckMarks(t, pub); len(marks) != 0 {
			t.Fatalf("published %v with the flag off", marks)
		}
	})

	t.Run("nothing with no IDs or only the nil ID", func(t *testing.T) {
		pub := &mockPublisher{}
		publishItemCheckMark(context.Background(), pub, itemChecksFlag(true))
		publishItemCheckMark(context.Background(), pub, itemChecksFlag(true), uuid.Nil)
		if marks := itemCheckMarks(t, pub); len(marks) != 0 {
			t.Fatalf("published %v with no IDs", marks)
		}
	})

	t.Run("a publisher error is swallowed", func(t *testing.T) {
		pub := &mockPublisher{err: errors.New("nats down")}
		publishItemCheckMark(context.Background(), pub, itemChecksFlag(true), a)
		if marks := itemCheckMarks(t, pub); len(marks) != 1 {
			t.Fatalf("expected the publish to be attempted once, got %v", marks)
		}
	})
}

// itemCheckSetup is a work item service with a publisher and the item-checks
// flag, in a project TEST the caller can write to.
func itemCheckSetup(t *testing.T, on bool) (*testWorkItemSetup, *model.AuthInfo, *mockPublisher) {
	t.Helper()
	s := newTestWorkItemSetup()
	info := userAuthInfo()
	setupProjectWithMember(t, s.projectRepo, s.memberRepo, info, model.ProjectRoleMember)
	pub := &mockPublisher{}
	s.svc.SetPublisher(pub)
	s.svc.SetItemCheckCache(itemChecksFlag(on))
	return s, info, pub
}

func mustCreate(t *testing.T, s *testWorkItemSetup, info *model.AuthInfo) *model.WorkItem {
	t.Helper()
	item, err := s.svc.Create(context.Background(), info, "TEST", validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func TestCreateRelation_PublishesItemCheckMark(t *testing.T) {
	s, info, pub := itemCheckSetup(t, true)
	item1, item2 := mustCreate(t, s, info), mustCreate(t, s, info)
	resetPublisher(pub)

	_, err := s.svc.CreateRelation(context.Background(), info, "TEST", item1.ItemNumber, CreateRelationInput{
		TargetDisplayID: fmt.Sprintf("TEST-%d", item2.ItemNumber),
		RelationType:    model.RelationBlocks,
	})
	if err != nil {
		t.Fatal(err)
	}
	requireOneMark(t, pub, item1.ID, item2.ID)
}

func TestDeleteRelation_PublishesItemCheckMark(t *testing.T) {
	s, info, pub := itemCheckSetup(t, true)
	item1, item2 := mustCreate(t, s, info), mustCreate(t, s, info)
	rel, err := s.svc.CreateRelation(context.Background(), info, "TEST", item1.ItemNumber, CreateRelationInput{
		TargetDisplayID: fmt.Sprintf("TEST-%d", item2.ItemNumber),
		RelationType:    model.RelationBlocks,
	})
	if err != nil {
		t.Fatal(err)
	}
	resetPublisher(pub)

	if err := s.svc.DeleteRelation(context.Background(), info, "TEST", item1.ItemNumber, rel.ID); err != nil {
		t.Fatal(err)
	}
	requireOneMark(t, pub, item1.ID, item2.ID)
}

func TestItemCheckMark_NotPublishedWhenOff(t *testing.T) {
	s, info, pub := itemCheckSetup(t, false)
	item1, item2 := mustCreate(t, s, info), mustCreate(t, s, info)

	_, err := s.svc.CreateRelation(context.Background(), info, "TEST", item1.ItemNumber, CreateRelationInput{
		TargetDisplayID: fmt.Sprintf("TEST-%d", item2.ItemNumber),
		RelationType:    model.RelationBlocks,
	})
	if err != nil {
		t.Fatal(err)
	}
	if marks := itemCheckMarks(t, pub); len(marks) != 0 {
		t.Fatalf("published %v with the flag off", marks)
	}
}

func TestParentChange_PublishesItemCheckMark(t *testing.T) {
	ctx := context.Background()
	newSetup := func(t *testing.T) (*testWorkItemSetup, *model.AuthInfo, *model.Project, *mockPublisher) {
		s := newTestWorkItemSetup()
		owner := userAuthInfo()
		nsID := uuid.New()
		proj := setupNamedProjectInNamespace(t, s, "CHK", &nsID, owner, model.ProjectRoleOwner)
		pub := &mockPublisher{}
		s.svc.SetPublisher(pub)
		s.svc.SetItemCheckCache(itemChecksFlag(true))
		return s, owner, proj, pub
	}
	create := func(t *testing.T, s *testWorkItemSetup, owner *model.AuthInfo, proj *model.Project, parent *model.WorkItem) *model.WorkItem {
		in := validCreateInput()
		if parent != nil {
			in.ParentID = &parent.ID
		}
		item, err := s.svc.Create(ctx, owner, proj.Key, in)
		if err != nil {
			t.Fatal(err)
		}
		return item
	}

	t.Run("Create with a parent names the new item and the parent", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		parent := create(t, s, owner, proj, nil)
		resetPublisher(pub)
		child := create(t, s, owner, proj, parent)
		requireOneMark(t, pub, child.ID, parent.ID)
	})

	t.Run("Create without a parent publishes nothing", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		create(t, s, owner, proj, nil)
		if marks := itemCheckMarks(t, pub); len(marks) != 0 {
			t.Fatalf("published %v for a parentless item", marks)
		}
	})

	t.Run("Update setting a parent", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		parent, child := create(t, s, owner, proj, nil), create(t, s, owner, proj, nil)
		resetPublisher(pub)
		if _, err := s.svc.Update(ctx, owner, proj.Key, child.ItemNumber, UpdateWorkItemInput{ParentID: &parent.ID}); err != nil {
			t.Fatal(err)
		}
		requireOneMark(t, pub, child.ID, parent.ID)
	})

	t.Run("Update clearing a parent", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		parent := create(t, s, owner, proj, nil)
		child := create(t, s, owner, proj, parent)
		resetPublisher(pub)
		if _, err := s.svc.Update(ctx, owner, proj.Key, child.ItemNumber, UpdateWorkItemInput{ClearParent: true}); err != nil {
			t.Fatal(err)
		}
		requireOneMark(t, pub, child.ID, parent.ID)
	})

	t.Run("Update clearing a parent still names it when its lookup fails", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		parent := create(t, s, owner, proj, nil)
		child := create(t, s, owner, proj, parent)
		// The parent can no longer be read (here: soft-deleted since), so the
		// old-parent lookup fails; the clear persists all the same.
		gone := time.Now()
		s.itemRepo.items[parent.ID].DeletedAt = &gone
		resetPublisher(pub)
		got, err := s.svc.Update(ctx, owner, proj.Key, child.ItemNumber, UpdateWorkItemInput{ClearParent: true})
		if err != nil {
			t.Fatal(err)
		}
		if got.ParentID != nil || s.itemRepo.items[child.ID].ParentID != nil {
			t.Fatalf("the parent was not cleared: %v", got.ParentID)
		}
		requireOneMark(t, pub, child.ID, parent.ID)
	})

	t.Run("Update changing a parent names the old and the new", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		p1, p2 := create(t, s, owner, proj, nil), create(t, s, owner, proj, nil)
		child := create(t, s, owner, proj, p1)
		resetPublisher(pub)
		if _, err := s.svc.Update(ctx, owner, proj.Key, child.ItemNumber, UpdateWorkItemInput{ParentID: &p2.ID}); err != nil {
			t.Fatal(err)
		}
		requireOneMark(t, pub, child.ID, p1.ID, p2.ID)
	})

	t.Run("Update without a parent change publishes nothing", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		parent := create(t, s, owner, proj, nil)
		child := create(t, s, owner, proj, parent)
		resetPublisher(pub)
		title := "renamed"
		if _, err := s.svc.Update(ctx, owner, proj.Key, child.ItemNumber, UpdateWorkItemInput{Title: &title}); err != nil {
			t.Fatal(err)
		}
		if marks := itemCheckMarks(t, pub); len(marks) != 0 {
			t.Fatalf("published %v for a title change", marks)
		}
	})

	t.Run("LinkSubItem names the child, the parent and the old parent", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		p1, p2 := create(t, s, owner, proj, nil), create(t, s, owner, proj, nil)
		child := create(t, s, owner, proj, p1)
		resetPublisher(pub)
		_, err := s.svc.LinkSubItem(ctx, owner, proj.Key, p2.ItemNumber, LinkSubItemInput{
			ChildDisplayID: fmt.Sprintf("%s-%d", proj.Key, child.ItemNumber),
			ReplaceParent:  true,
		})
		if err != nil {
			t.Fatal(err)
		}
		requireOneMark(t, pub, child.ID, p2.ID, p1.ID)
	})

	t.Run("LinkSubItem of an unparented item names the child and the parent", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		parent, child := create(t, s, owner, proj, nil), create(t, s, owner, proj, nil)
		resetPublisher(pub)
		_, err := s.svc.LinkSubItem(ctx, owner, proj.Key, parent.ItemNumber, LinkSubItemInput{
			ChildDisplayID: fmt.Sprintf("%s-%d", proj.Key, child.ItemNumber),
		})
		if err != nil {
			t.Fatal(err)
		}
		requireOneMark(t, pub, child.ID, parent.ID)
	})

	t.Run("UnlinkSubItem names the child and the parent", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		parent := create(t, s, owner, proj, nil)
		child := create(t, s, owner, proj, parent)
		resetPublisher(pub)
		if err := s.svc.UnlinkSubItem(ctx, owner, proj.Key, parent.ItemNumber, child.ID); err != nil {
			t.Fatal(err)
		}
		requireOneMark(t, pub, child.ID, parent.ID)
	})

	t.Run("Delete of an item with a parent and a child", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		grand := create(t, s, owner, proj, nil)
		mid := create(t, s, owner, proj, grand)
		leaf := create(t, s, owner, proj, mid)
		resetPublisher(pub)
		if err := s.svc.Delete(ctx, owner, proj.Key, mid.ItemNumber); err != nil {
			t.Fatal(err)
		}
		requireOneMark(t, pub, grand.ID, leaf.ID)
	})

	t.Run("Delete of an item with no parent and no child publishes nothing", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		item := create(t, s, owner, proj, nil)
		resetPublisher(pub)
		if err := s.svc.Delete(ctx, owner, proj.Key, item.ItemNumber); err != nil {
			t.Fatal(err)
		}
		if marks := itemCheckMarks(t, pub); len(marks) != 0 {
			t.Fatalf("published %v", marks)
		}
	})

	t.Run("the checkbox path names the new sub-item and the parent", func(t *testing.T) {
		s, owner, proj, pub := newSetup(t)
		in := validCreateInput()
		desc := "- [ ] write the thing"
		in.Description = &desc
		parent, err := s.svc.Create(ctx, owner, proj.Key, in)
		if err != nil {
			t.Fatal(err)
		}
		resetPublisher(pub)
		result, err := s.svc.CreateSubItemFromCheckbox(ctx, owner, proj.Key, parent.ItemNumber, CreateSubItemFromCheckboxInput{
			LineNumber: 1, ExpectedLine: "- [ ] write the thing",
		})
		if err != nil {
			t.Fatal(err)
		}
		requireOneMark(t, pub, result.SubItem.ID, parent.ID)
	})
}

func TestDetachCrossProjectSubItems_PublishesItemCheckMark(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	owner := userAuthInfo()
	nsID := uuid.New()
	projA := setupNamedProjectInNamespace(t, s, "XPA", &nsID, owner, model.ProjectRoleOwner)
	projB := setupNamedProjectInNamespace(t, s, "XPB", &nsID, owner, model.ProjectRoleOwner)
	pub := &mockPublisher{}
	s.svc.SetPublisher(pub)
	s.svc.SetItemCheckCache(itemChecksFlag(true))

	parent, err := s.svc.Create(ctx, owner, projA.Key, validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	var children []uuid.UUID
	for i := 0; i < 2; i++ {
		c, err := s.svc.CreateSubItem(ctx, owner, projA.Key, parent.ItemNumber, CreateSubItemInput{Title: fmt.Sprintf("c%d", i), ProjectKey: projB.Key})
		if err != nil {
			t.Fatal(err)
		}
		children = append(children, c.ID)
	}
	resetPublisher(pub)

	if err := s.svc.DetachCrossProjectSubItems(ctx, owner, projB.ID); err != nil {
		t.Fatal(err)
	}
	requireOneMark(t, pub, append(children, parent.ID)...)
}
