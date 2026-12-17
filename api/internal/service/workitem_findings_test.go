package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// fakeItemFindingStore is an ItemFindingStore over a list of findings; it
// records the calls it gets.
type fakeItemFindingStore struct {
	findings []model.ItemFinding
	counts   map[uuid.UUID]int

	listErr, getErr, countErr, dismissErr, restoreErr error
	changed                                           bool                       // what Dismiss answers
	restoreResult                                     model.FindingRestoreResult // what Restore answers

	listCalls, getCalls, countCalls, dismissCalls, restoreCalls int
	listedIncludeDismissed                                      bool
	countedIDs                                                  []uuid.UUID
	dismissedID                                                 uuid.UUID
	dismissedBy                                                 *uuid.UUID
	dismissedAt                                                 time.Time
	restoredID                                                  uuid.UUID
}

func (f *fakeItemFindingStore) ListForItem(_ context.Context, _ uuid.UUID, includeDismissed bool) ([]model.ItemFinding, error) {
	f.listCalls++
	f.listedIncludeDismissed = includeDismissed
	return f.findings, f.listErr
}

func (f *fakeItemFindingStore) GetForItem(_ context.Context, _, findingID uuid.UUID) (*model.ItemFinding, error) {
	f.getCalls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	for i := range f.findings {
		if f.findings[i].ID == findingID {
			return &f.findings[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *fakeItemFindingStore) CountOpen(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]int, error) {
	f.countCalls++
	f.countedIDs = ids
	return f.counts, f.countErr
}

func (f *fakeItemFindingStore) Dismiss(_ context.Context, id uuid.UUID, by *uuid.UUID, now time.Time) (bool, error) {
	f.dismissCalls++
	f.dismissedID, f.dismissedBy, f.dismissedAt = id, by, now
	return f.changed, f.dismissErr
}

func (f *fakeItemFindingStore) Restore(_ context.Context, id uuid.UUID) (model.FindingRestoreResult, error) {
	f.restoreCalls++
	f.restoredID = id
	return f.restoreResult, f.restoreErr
}

func testFinding(otherKey string, otherNumber int) model.ItemFinding {
	return model.ItemFinding{
		ID: uuid.New(), Kind: model.FindingConflict, Confidence: model.FindingConfidenceHigh,
		Explanation: "they disagree", Statement: "this", OtherStatement: "that",
		Other: model.ItemFindingOther{
			ID: uuid.New(), DisplayID: otherKey + "-2", ProjectKey: otherKey, ItemNumber: otherNumber,
			Title: "other", Status: "open", StatusCategory: model.CategoryTodo,
		},
	}
}

// findingsSetup is a service with a project TEST the info's user has role in,
// one item, and a findings store (Dismiss changes, Restore restores) with one
// finding on it.
func findingsSetup(t *testing.T, role string, on bool) (*testWorkItemSetup, *model.AuthInfo, *model.WorkItem, *fakeItemFindingStore) {
	t.Helper()
	s := newTestWorkItemSetup()
	info := userAuthInfo()
	setupProjectWithMember(t, s.projectRepo, s.memberRepo, info, role)
	item, err := s.svc.Create(context.Background(), &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}, "TEST", validCreateInput())
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeItemFindingStore{findings: []model.ItemFinding{testFinding("TEST", 2)}, changed: true, restoreResult: model.FindingRestored}
	s.svc.SetItemFindings(store)
	s.svc.SetItemCheckCache(itemChecksFlag(on))
	return s, info, item, store
}

func findingEvents(s *testWorkItemSetup, itemID uuid.UUID, eventType string) []model.WorkItemEvent {
	var out []model.WorkItemEvent
	for _, e := range s.eventRepo.events[itemID] {
		if e.EventType == eventType {
			out = append(out, e)
		}
	}
	return out
}

func TestListFindings_OffIsEmpty(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, false)
	got, err := s.svc.ListFindings(context.Background(), info, "TEST", item.ItemNumber, false)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("got %#v, want an empty non-nil list", got)
	}
	if store.listCalls != 0 {
		t.Fatalf("the store was listed %d times with the feature off", store.listCalls)
	}
}

func TestListFindings_NoStoreIsEmpty(t *testing.T) {
	s, info, item, _ := findingsSetup(t, model.ProjectRoleMember, true)
	s.svc.SetItemFindings(nil)
	got, err := s.svc.ListFindings(context.Background(), info, "TEST", item.ItemNumber, false)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %#v, %v, want an empty non-nil list", got, err)
	}
}

func TestListFindings_MemberReads(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleViewer, true)
	got, err := s.svc.ListFindings(context.Background(), info, "TEST", item.ItemNumber, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != store.findings[0].ID {
		t.Fatalf("got %#v, want the store's finding", got)
	}
	if !store.listedIncludeDismissed {
		t.Fatal("includeDismissed was not passed to the store")
	}
}

func TestListFindings_NonMemberNotFound(t *testing.T) {
	s, _, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	_, err := s.svc.ListFindings(context.Background(), userAuthInfo(), "TEST", item.ItemNumber, false)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if store.listCalls != 0 {
		t.Fatal("the store was read for a non-member")
	}
}

func TestListFindings_UnknownItemNotFound(t *testing.T) {
	s, info, _, _ := findingsSetup(t, model.ProjectRoleMember, true)
	if _, err := s.svc.ListFindings(context.Background(), info, "TEST", 999, false); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestListFindings_StoreError(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	store.listErr = errors.New("boom")
	if _, err := s.svc.ListFindings(context.Background(), info, "TEST", item.ItemNumber, false); !errors.Is(err, store.listErr) {
		t.Fatalf("err = %v, want the store's error wrapped", err)
	}
}

func TestDismissFinding_RecordsEvent(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	f := store.findings[0]
	before := time.Now().UTC()

	if err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, f.ID); err != nil {
		t.Fatal(err)
	}
	if store.dismissCalls != 1 || store.dismissedID != f.ID {
		t.Fatalf("Dismiss calls = %d, id = %s, want one call for %s", store.dismissCalls, store.dismissedID, f.ID)
	}
	if store.dismissedBy == nil || *store.dismissedBy != info.UserID {
		t.Fatalf("dismissed by %v, want the user %s", store.dismissedBy, info.UserID)
	}
	if store.dismissedAt.Before(before) || store.dismissedAt.Location() != time.UTC {
		t.Fatalf("dismissed at %v, want a UTC time not before %v", store.dismissedAt, before)
	}
	evs := findingEvents(s, item.ID, "finding_dismissed")
	if len(evs) != 1 {
		t.Fatalf("%d finding_dismissed events, want 1", len(evs))
	}
	e := evs[0]
	if e.Visibility != model.VisibilityInternal {
		t.Fatalf("visibility = %q, want internal", e.Visibility)
	}
	if e.ActorID == nil || *e.ActorID != info.UserID || e.ActorType != model.ActorTypeUser {
		t.Fatalf("actor = %v %q, want the user", e.ActorID, e.ActorType)
	}
	if e.Metadata["finding_id"] != f.ID.String() || e.Metadata["kind"] != f.Kind || e.Metadata["other"] != "TEST-2" {
		t.Fatalf("metadata = %v, want finding_id, kind and other TEST-2", e.Metadata)
	}
}

func TestDismissFinding_SystemKeyHasNoUser(t *testing.T) {
	s, _, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	key := &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyID: uuid.New(), KeyName: "ci"}
	if err := s.svc.DismissFinding(context.Background(), key, "TEST", item.ItemNumber, store.findings[0].ID); err != nil {
		t.Fatal(err)
	}
	if store.dismissedBy != nil {
		t.Fatalf("dismissed by %v, want nil for a system key", store.dismissedBy)
	}
	evs := findingEvents(s, item.ID, "finding_dismissed")
	if len(evs) != 1 || evs[0].ActorType != model.ActorTypeSystemKey {
		t.Fatalf("events = %#v, want one by the system key", evs)
	}
}

func TestDismissFinding_SelfStaleNamesTheItself(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	f := testFinding("TEST", item.ItemNumber)
	f.Kind = model.FindingSelfStale
	f.Other.ID = item.ID
	f.Other.DisplayID = fmt.Sprintf("TEST-%d", item.ItemNumber)
	f.Other.ItemNumber = item.ItemNumber
	store.findings = []model.ItemFinding{f}

	if err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, f.ID); err != nil {
		t.Fatal(err)
	}
	evs := findingEvents(s, item.ID, "finding_dismissed")
	if len(evs) != 1 || evs[0].Metadata["other"] != fmt.Sprintf("TEST-%d", item.ItemNumber) {
		t.Fatalf("events = %#v, want other = the item's own display ID", evs)
	}
}

// A finding whose other item comes without a display ID names it as KEY-N,
// built from its project key and number.
func TestDismissFinding_EmptyDisplayIDNamesKeyAndNumber(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	f := testFinding("OTHER", 7)
	f.Other.DisplayID = ""
	store.findings = []model.ItemFinding{f}

	if err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, f.ID); err != nil {
		t.Fatal(err)
	}
	evs := findingEvents(s, item.ID, "finding_dismissed")
	if len(evs) != 1 || evs[0].Metadata["other"] != "OTHER-7" {
		t.Fatalf("events = %#v, want one with other = OTHER-7", evs)
	}
}

func TestDismissFinding_ViewerForbidden(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleViewer, true)
	err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID)
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
	if store.dismissCalls != 0 {
		t.Fatal("Dismiss was called for a viewer")
	}
}

func TestDismissFinding_OffNotFound(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, false)
	err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if store.getCalls != 0 || store.dismissCalls != 0 {
		t.Fatal("the store was used with the feature off")
	}
}

func TestDismissFinding_NotShownByItem(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, uuid.New())
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if store.dismissCalls != 0 {
		t.Fatal("Dismiss was called for a finding the item does not show")
	}
	if len(findingEvents(s, item.ID, "finding_dismissed")) != 0 {
		t.Fatal("an event was recorded")
	}
}

func TestDismissFinding_RepeatRecordsNothing(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	store.changed = false
	if err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID); err != nil {
		t.Fatal(err)
	}
	if store.dismissCalls != 1 {
		t.Fatalf("Dismiss calls = %d, want 1", store.dismissCalls)
	}
	if n := len(findingEvents(s, item.ID, "finding_dismissed")); n != 0 {
		t.Fatalf("%d events recorded for a repeat dismiss, want none", n)
	}
}

func TestDismissFinding_StoreError(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	store.dismissErr = errors.New("boom")
	err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID)
	if !errors.Is(err, store.dismissErr) {
		t.Fatalf("err = %v, want the store's error wrapped", err)
	}
	if len(findingEvents(s, item.ID, "finding_dismissed")) != 0 {
		t.Fatal("an event was recorded for a failed dismiss")
	}
}

func TestDismissFinding_GetError(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	store.getErr = errors.New("boom")
	err := s.svc.DismissFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID)
	if !errors.Is(err, store.getErr) || errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want the store's error, not ErrNotFound", err)
	}
}

func TestRestoreFinding_RecordsEvent(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	f := store.findings[0]
	if err := s.svc.RestoreFinding(context.Background(), info, "TEST", item.ItemNumber, f.ID); err != nil {
		t.Fatal(err)
	}
	if store.restoreCalls != 1 || store.restoredID != f.ID {
		t.Fatalf("Restore calls = %d, id = %s, want one call for %s", store.restoreCalls, store.restoredID, f.ID)
	}
	evs := findingEvents(s, item.ID, "finding_restored")
	if len(evs) != 1 || evs[0].Visibility != model.VisibilityInternal {
		t.Fatalf("events = %#v, want one internal finding_restored", evs)
	}
	if evs[0].Metadata["finding_id"] != f.ID.String() || evs[0].Metadata["kind"] != f.Kind || evs[0].Metadata["other"] != "TEST-2" {
		t.Fatalf("metadata = %v", evs[0].Metadata)
	}
}

// A restore that deleted the finding, because nobody reports it any more,
// says so in its event; a restore that showed it again does not.
func TestRestoreFinding_EventSaysWhetherItWasRemoved(t *testing.T) {
	for _, c := range []struct {
		result      model.FindingRestoreResult
		wantRemoved bool
	}{{model.FindingRestoreRemoved, true}, {model.FindingRestored, false}} {
		t.Run(string(c.result), func(t *testing.T) {
			s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
			store.restoreResult = c.result
			if err := s.svc.RestoreFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID); err != nil {
				t.Fatal(err)
			}
			evs := findingEvents(s, item.ID, "finding_restored")
			if len(evs) != 1 {
				t.Fatalf("%d finding_restored events, want 1", len(evs))
			}
			removed, has := evs[0].Metadata["removed"]
			if c.wantRemoved && removed != true {
				t.Errorf("metadata = %v, want removed: true", evs[0].Metadata)
			}
			if !c.wantRemoved && has {
				t.Errorf("metadata = %v, want no removed field", evs[0].Metadata)
			}
			if evs[0].Metadata["finding_id"] != store.findings[0].ID.String() || evs[0].Metadata["other"] != "TEST-2" {
				t.Errorf("metadata = %v, want finding_id and other kept", evs[0].Metadata)
			}
		})
	}
}

func TestRestoreFinding_ViewerForbidden(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleViewer, true)
	err := s.svc.RestoreFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID)
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("err = %v, want ErrForbidden", err)
	}
	if store.restoreCalls != 0 {
		t.Fatal("Restore was called for a viewer")
	}
}

func TestRestoreFinding_OffNotFound(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, false)
	err := s.svc.RestoreFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestRestoreFinding_RepeatRecordsNothing(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	store.restoreResult = model.FindingRestoreUnchanged
	if err := s.svc.RestoreFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID); err != nil {
		t.Fatal(err)
	}
	if n := len(findingEvents(s, item.ID, "finding_restored")); n != 0 {
		t.Fatalf("%d events recorded for a repeat restore, want none", n)
	}
}

func TestRestoreFinding_NotShownByItem(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	err := s.svc.RestoreFinding(context.Background(), info, "TEST", item.ItemNumber, uuid.New())
	if !errors.Is(err, model.ErrNotFound) || store.restoreCalls != 0 {
		t.Fatalf("err = %v, Restore calls = %d, want ErrNotFound and none", err, store.restoreCalls)
	}
}

func TestRestoreFinding_StoreError(t *testing.T) {
	s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
	store.restoreErr = errors.New("boom")
	err := s.svc.RestoreFinding(context.Background(), info, "TEST", item.ItemNumber, store.findings[0].ID)
	if !errors.Is(err, store.restoreErr) {
		t.Fatalf("err = %v, want the store's error wrapped", err)
	}
}

func TestEnrich_OpenFindingsCount(t *testing.T) {
	ctx := context.Background()

	t.Run("on: Get and List carry the counts from one query per page", func(t *testing.T) {
		s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
		other, err := s.svc.Create(ctx, info, "TEST", validCreateInput())
		if err != nil {
			t.Fatal(err)
		}
		store.counts = map[uuid.UUID]int{item.ID: 2}
		store.countCalls = 0 // Create enriches its result too

		got, err := s.svc.Get(ctx, info, "TEST", item.ItemNumber)
		if err != nil {
			t.Fatal(err)
		}
		if got.OpenFindingsCount != 2 {
			t.Fatalf("Get count = %d, want 2", got.OpenFindingsCount)
		}
		if store.countCalls != 1 {
			t.Fatalf("Get made %d CountOpen calls, want 1", store.countCalls)
		}

		store.countCalls = 0
		list, err := s.svc.List(ctx, info, "TEST", &model.WorkItemFilter{})
		if err != nil {
			t.Fatal(err)
		}
		if store.countCalls != 1 {
			t.Fatalf("List made %d CountOpen calls for the page, want 1", store.countCalls)
		}
		if len(store.countedIDs) != len(list.Items) || len(list.Items) < 2 {
			t.Fatalf("counted %d IDs for a page of %d items", len(store.countedIDs), len(list.Items))
		}
		for _, it := range list.Items {
			want := 0
			if it.ID == item.ID {
				want = 2
			}
			if it.ID == other.ID && it.OpenFindingsCount != 0 {
				t.Fatalf("item without findings has count %d", it.OpenFindingsCount)
			}
			if it.OpenFindingsCount != want {
				t.Fatalf("item %s count = %d, want %d", it.DisplayID, it.OpenFindingsCount, want)
			}
		}
	})

	t.Run("off: zero and no query", func(t *testing.T) {
		s, info, item, store := findingsSetup(t, model.ProjectRoleMember, false)
		store.counts = map[uuid.UUID]int{item.ID: 2}
		got, err := s.svc.Get(ctx, info, "TEST", item.ItemNumber)
		if err != nil {
			t.Fatal(err)
		}
		if got.OpenFindingsCount != 0 || store.countCalls != 0 {
			t.Fatalf("count = %d after %d queries, want 0 and none", got.OpenFindingsCount, store.countCalls)
		}
	})

	t.Run("a store error leaves zero and no error", func(t *testing.T) {
		s, info, item, store := findingsSetup(t, model.ProjectRoleMember, true)
		store.counts = map[uuid.UUID]int{item.ID: 2}
		store.countErr = errors.New("boom")
		got, err := s.svc.Get(ctx, info, "TEST", item.ItemNumber)
		if err != nil {
			t.Fatalf("Get failed on a count error: %v", err)
		}
		if got.OpenFindingsCount != 0 || store.countCalls != 1 {
			t.Fatalf("count = %d after %d queries, want 0 after 1", got.OpenFindingsCount, store.countCalls)
		}
	})

	t.Run("no store configured leaves zero", func(t *testing.T) {
		s, info, item, _ := findingsSetup(t, model.ProjectRoleMember, true)
		s.svc.SetItemFindings(nil)
		got, err := s.svc.Get(ctx, info, "TEST", item.ItemNumber)
		if err != nil || got.OpenFindingsCount != 0 {
			t.Fatalf("got count %d, err %v", got.OpenFindingsCount, err)
		}
	})
}

// has_problems matches nothing with the feature off, and the repository is not
// asked: its query would still run against item_findings.
func TestWorkItemService_List_HasProblemsWithChecksOffIsEmpty(t *testing.T) {
	for name, setup := range map[string]func(*testWorkItemSetup){
		"flag false": func(s *testWorkItemSetup) {
			s.svc.SetItemFindings(&fakeItemFindingStore{})
			s.svc.SetItemCheckCache(itemChecksFlag(false))
		},
		"no cache": func(s *testWorkItemSetup) {
			s.svc.SetItemFindings(&fakeItemFindingStore{})
			s.svc.SetItemCheckCache(nil)
		},
		"no store": func(s *testWorkItemSetup) {
			s.svc.SetItemFindings(nil)
			s.svc.SetItemCheckCache(itemChecksFlag(true))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, info, _, _ := findingsSetup(t, model.ProjectRoleMember, false)
			setup(s)
			s.itemRepo.listFilters = nil
			got, err := s.svc.List(context.Background(), info, "TEST", &model.WorkItemFilter{HasProblems: true})
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || got.Items == nil || len(got.Items) != 0 {
				t.Fatalf("got %#v, want an empty list with non-nil Items", got)
			}
			if len(s.itemRepo.listFilters) != 0 {
				t.Fatalf("the repository was listed %d times", len(s.itemRepo.listFilters))
			}
		})
	}
}

func TestWorkItemService_List_HasProblemsWithChecksOnReachesRepository(t *testing.T) {
	s, info, _, _ := findingsSetup(t, model.ProjectRoleMember, true)
	s.itemRepo.listFilters = nil
	if _, err := s.svc.List(context.Background(), info, "TEST", &model.WorkItemFilter{HasProblems: true}); err != nil {
		t.Fatal(err)
	}
	if len(s.itemRepo.listFilters) != 1 || !s.itemRepo.listFilters[0].HasProblems {
		t.Fatalf("repository filters = %+v, want one with HasProblems", s.itemRepo.listFilters)
	}
}

func TestWorkItemService_List_WithoutHasProblemsIgnoresTheFlag(t *testing.T) {
	s, info, _, _ := findingsSetup(t, model.ProjectRoleMember, false)
	s.itemRepo.listFilters = nil
	if _, err := s.svc.List(context.Background(), info, "TEST", &model.WorkItemFilter{}); err != nil {
		t.Fatal(err)
	}
	if len(s.itemRepo.listFilters) != 1 {
		t.Fatalf("repository listed %d times, want 1", len(s.itemRepo.listFilters))
	}
}

func TestWorkItemService_ListAcross_HasProblemsWithChecksOffIsEmpty(t *testing.T) {
	s, info, _, _ := findingsSetup(t, model.ProjectRoleMember, false)
	s.itemRepo.listFilters = nil
	scope := &model.ProjectScope{Projects: []model.ScopedProject{{ProjectID: uuid.New(), ProjectKey: "TEST"}}}
	got, err := s.svc.ListAcross(context.Background(), info, scope, &model.WorkItemFilter{HasProblems: true})
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Items == nil || len(got.Items) != 0 {
		t.Fatalf("got %#v, want an empty list with non-nil Items", got)
	}
	if len(s.itemRepo.listFilters) != 0 {
		t.Fatalf("the repository was listed %d times", len(s.itemRepo.listFilters))
	}
}

func TestWorkItemService_ListAcross_HasProblemsWithChecksOnReachesRepository(t *testing.T) {
	s, info, _, _ := findingsSetup(t, model.ProjectRoleMember, true)
	s.itemRepo.listFilters = nil
	scope := &model.ProjectScope{Projects: []model.ScopedProject{{ProjectID: uuid.New(), ProjectKey: "TEST"}}}
	if _, err := s.svc.ListAcross(context.Background(), info, scope, &model.WorkItemFilter{HasProblems: true}); err != nil {
		t.Fatal(err)
	}
	if len(s.itemRepo.listFilters) != 1 || !s.itemRepo.listFilters[0].HasProblems {
		t.Fatalf("repository filters = %+v, want one with HasProblems", s.itemRepo.listFilters)
	}
}
