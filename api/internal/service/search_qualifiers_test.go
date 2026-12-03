package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type listSpyWorkItemRepo struct {
	*mockWorkItemRepo
	listCalls  int
	lastFilter *model.WorkItemFilter
}

func (s *listSpyWorkItemRepo) List(ctx context.Context, projectID uuid.UUID, filter *model.WorkItemFilter) (*model.WorkItemList, error) {
	s.listCalls++
	cp := *filter
	if filter.HasParent != nil {
		v := *filter.HasParent
		cp.HasParent = &v
	}
	if filter.HasSubItems != nil {
		v := *filter.HasSubItems
		cp.HasSubItems = &v
	}
	if filter.ParentID != nil {
		v := *filter.ParentID
		cp.ParentID = &v
	}
	s.lastFilter = &cp

	res, err := s.mockWorkItemRepo.List(ctx, projectID, filter)
	if err != nil {
		return nil, err
	}

	filtered := make([]model.WorkItem, 0, len(res.Items))
	for _, it := range res.Items {
		if filter.ParentNone && it.ParentID != nil {
			continue
		}
		if !filter.ParentNone && filter.ParentID != nil {
			if it.ParentID == nil || *it.ParentID != *filter.ParentID {
				continue
			}
		}
		filtered = append(filtered, it)
	}
	res.Items = filtered
	res.Total = len(filtered)
	return res, nil
}

func boolPtr(v bool) *bool {
	return &v
}

func TestParseSearchQualifiers(t *testing.T) {
	tests := []struct {
		name           string
		raw            string
		wantRemainder  string
		wantParentID   string
		wantHasParent  *bool
		wantHasSubItem *bool
	}{
		{
			name:           "plan example combined",
			raw:            "has:sub-items parent:PROJ-12 oauth login",
			wantRemainder:  "oauth login",
			wantParentID:   "PROJ-12",
			wantHasParent:  nil,
			wantHasSubItem: boolPtr(true),
		},
		{
			name:          "has:parent only",
			raw:           "has:parent",
			wantHasParent: boolPtr(true),
		},
		{
			name:          "negated -has:parent",
			raw:           "-has:parent",
			wantHasParent: boolPtr(false),
		},
		{
			name:           "has:sub-items only",
			raw:            "has:sub-items",
			wantHasSubItem: boolPtr(true),
		},
		{
			name:           "negated -has:sub-items",
			raw:            "-has:sub-items",
			wantHasSubItem: boolPtr(false),
		},
		{
			name:         "case-insensitive PARENT:proj-5 normalizes key uppercase",
			raw:          "PARENT:proj-5",
			wantParentID: "PROJ-5",
		},
		{
			name:           "case-insensitive boolean qualifiers",
			raw:            "HAS:PARENT -Has:Sub-Items",
			wantHasParent:  boolPtr(true),
			wantHasSubItem: boolPtr(false),
		},
		{
			name:           "interleaved qualifiers and free text",
			raw:            "oauth -has:parent login has:sub-items token",
			wantRemainder:  "oauth login token",
			wantHasParent:  boolPtr(false),
			wantHasSubItem: boolPtr(true),
		},
		{
			name:          "pure free text untouched",
			raw:           "oauth login",
			wantRemainder: "oauth login",
		},
		{
			name:          "whitespace only",
			raw:           "   \t  ",
			wantRemainder: "",
		},
		{
			name:          "bare parent colon without id stays in remainder",
			raw:           "parent: oauth",
			wantRemainder: "parent: oauth",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseSearchQualifiers(tc.raw)
			if got.Remainder != tc.wantRemainder {
				t.Errorf("Remainder = %q, want %q", got.Remainder, tc.wantRemainder)
			}
			if got.ParentDisplayID != tc.wantParentID {
				t.Errorf("ParentDisplayID = %q, want %q", got.ParentDisplayID, tc.wantParentID)
			}
			if (got.HasParent == nil) != (tc.wantHasParent == nil) ||
				(got.HasParent != nil && *got.HasParent != *tc.wantHasParent) {
				t.Errorf("HasParent = %v, want %v", got.HasParent, tc.wantHasParent)
			}
			if (got.HasSubItems == nil) != (tc.wantHasSubItem == nil) ||
				(got.HasSubItems != nil && *got.HasSubItems != *tc.wantHasSubItem) {
				t.Errorf("HasSubItems = %v, want %v", got.HasSubItems, tc.wantHasSubItem)
			}
		})
	}
}

func TestWorkItemServiceList_HierarchyQualifiers(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	spy := &listSpyWorkItemRepo{mockWorkItemRepo: s.itemRepo}
	s.svc.items = spy

	owner := userAuthInfo()
	otherOwner := userAuthInfo()
	admin := adminAuthInfo()
	nsA := uuid.New()
	nsB := uuid.New()

	proj := setupNamedProjectInNamespace(t, s, "PROJ", &nsA, owner, model.ProjectRoleOwner)
	siblingProj := setupNamedProjectInNamespace(t, s, "SIB", &nsA, otherOwner, model.ProjectRoleOwner)
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{
		ID:        uuid.New(),
		ProjectID: siblingProj.ID,
		UserID:    owner.UserID,
		Role:      model.ProjectRoleViewer,
	})
	hiddenProj := setupNamedProjectInNamespace(t, s, "HID", &nsA, otherOwner, model.ProjectRoleOwner)
	_ = s.memberRepo.Add(ctx, &model.ProjectMember{
		ID:        uuid.New(),
		ProjectID: hiddenProj.ID,
		UserID:    owner.UserID,
		Role:      model.ProjectRoleCustomer,
	})
	otherNSProj := setupNamedProjectInNamespace(t, s, "OTHERNS", &nsB, owner, model.ProjectRoleOwner)

	parent, err := s.svc.Create(ctx, owner, proj.Key, validCreateInput())
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child, err := s.svc.Create(ctx, owner, proj.Key, CreateWorkItemInput{
		Type:     model.WorkItemTypeTask,
		Title:    "Child item",
		Priority: model.PriorityMedium,
		ParentID: &parent.ID,
	})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	siblingParent, err := s.svc.Create(ctx, otherOwner, siblingProj.Key, validCreateInput())
	if err != nil {
		t.Fatalf("create sibling parent: %v", err)
	}
	siblingChild, err := s.svc.Create(ctx, admin, proj.Key, CreateWorkItemInput{
		Type:     model.WorkItemTypeTask,
		Title:    "Child of sibling",
		Priority: model.PriorityMedium,
		ParentID: &siblingParent.ID,
	})
	if err != nil {
		t.Fatalf("create sibling child: %v", err)
	}
	if _, err := s.svc.Create(ctx, otherOwner, hiddenProj.Key, validCreateInput()); err != nil {
		t.Fatalf("create hidden parent: %v", err)
	}
	if _, err := s.svc.Create(ctx, owner, otherNSProj.Key, validCreateInput()); err != nil {
		t.Fatalf("create otherNS parent: %v", err)
	}

	t.Run("parent qualifier resolves within namespace and sets ParentID", func(t *testing.T) {
		spy.listCalls = 0
		origFilter := &model.WorkItemFilter{Search: fmt.Sprintf("parent:%s oauth", "proj-1")}
		res, err := s.svc.List(ctx, owner, proj.Key, origFilter)
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		if spy.listCalls != 1 {
			t.Fatalf("expected 1 repo List call, got %d", spy.listCalls)
		}
		if spy.lastFilter.ParentID == nil || *spy.lastFilter.ParentID != parent.ID {
			t.Fatalf("expected ParentID=%s, got %v", parent.ID, spy.lastFilter.ParentID)
		}
		if spy.lastFilter.Search != "oauth" {
			t.Fatalf("expected Search='oauth', got %q", spy.lastFilter.Search)
		}
		if len(res.Items) != 1 || res.Items[0].ID != child.ID {
			t.Fatalf("expected only child %s, got %+v", child.ID, res.Items)
		}
		if origFilter.ParentID != nil || origFilter.Search != "parent:proj-1 oauth" {
			t.Fatalf("caller filter mutated unexpectedly: %+v", origFilter)
		}
	})

	t.Run("cross-project parent in same namespace with read access resolves", func(t *testing.T) {
		spy.listCalls = 0
		res, err := s.svc.List(ctx, owner, proj.Key, &model.WorkItemFilter{
			Search: fmt.Sprintf("parent:%s", siblingParent.DisplayID),
		})
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		if spy.listCalls != 1 || spy.lastFilter.ParentID == nil || *spy.lastFilter.ParentID != siblingParent.ID {
			t.Fatalf("expected ParentID=%s, got %v", siblingParent.ID, spy.lastFilter.ParentID)
		}
		if len(res.Items) != 1 || res.Items[0].ID != siblingChild.ID {
			t.Fatalf("expected sibling child %s, got %+v", siblingChild.ID, res.Items)
		}
	})

	emptyCases := []struct {
		name   string
		filter *model.WorkItemFilter
	}{
		{
			name:   "nonexistent project key returns empty without error",
			filter: &model.WorkItemFilter{Search: "parent:NOPE-999"},
		},
		{
			name:   "nonexistent item number returns empty without error",
			filter: &model.WorkItemFilter{Search: "parent:PROJ-9999"},
		},
		{
			name:   "malformed display id returns empty without error",
			filter: &model.WorkItemFilter{Search: "parent:not-a-num"},
		},
		{
			name:   "display id with trailing non-digits returns empty without error",
			filter: &model.WorkItemFilter{Search: "parent:PROJ-1abc"},
		},
		{
			name:   "project in another namespace returns empty without error",
			filter: &model.WorkItemFilter{Search: "parent:OTHERNS-1"},
		},
		{
			name:   "unreadable project in same namespace returns empty without error",
			filter: &model.WorkItemFilter{Search: "parent:HID-1"},
		},
		{
			name:   "explicit ParentDisplayID invalid returns empty without error",
			filter: &model.WorkItemFilter{ParentDisplayID: "OTHERNS-1"},
		},
	}

	for _, tc := range emptyCases {
		t.Run(tc.name, func(t *testing.T) {
			spy.listCalls = 0
			res, err := s.svc.List(ctx, owner, proj.Key, tc.filter)
			if err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
			if res == nil || res.Items == nil || len(res.Items) != 0 {
				t.Fatalf("expected empty non-nil Items slice, got %+v", res)
			}
			if spy.listCalls != 0 {
				t.Fatalf("expected repo List not to be called, got %d calls", spy.listCalls)
			}
		})
	}

	t.Run("explicit structured filter fields take precedence over qualifiers", func(t *testing.T) {
		spy.listCalls = 0
		_, err := s.svc.List(ctx, owner, proj.Key, &model.WorkItemFilter{
			ParentNone:  true,
			HasParent:   boolPtr(false),
			HasSubItems: boolPtr(false),
			Search:      "parent:NOPE-999 has:parent has:sub-items login",
		})
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		if spy.listCalls != 1 {
			t.Fatalf("expected repo List to be called once, got %d", spy.listCalls)
		}
		if !spy.lastFilter.ParentNone || spy.lastFilter.ParentID != nil {
			t.Fatalf("expected ParentNone=true and ParentID=nil, got %+v", spy.lastFilter)
		}
		if spy.lastFilter.HasParent == nil || *spy.lastFilter.HasParent {
			t.Fatalf("expected HasParent=false, got %v", spy.lastFilter.HasParent)
		}
		if spy.lastFilter.HasSubItems == nil || *spy.lastFilter.HasSubItems {
			t.Fatalf("expected HasSubItems=false, got %v", spy.lastFilter.HasSubItems)
		}
		if spy.lastFilter.Search != "login" {
			t.Fatalf("expected Search='login', got %q", spy.lastFilter.Search)
		}

		// Explicit ParentID takes precedence over parent qualifier
		spy.listCalls = 0
		explicitID := child.ID
		_, err = s.svc.List(ctx, owner, proj.Key, &model.WorkItemFilter{
			ParentID: &explicitID,
			Search:   "parent:NOPE-999 -has:parent",
		})
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		if spy.lastFilter.ParentID == nil || *spy.lastFilter.ParentID != explicitID {
			t.Fatalf("expected explicit ParentID=%s, got %v", explicitID, spy.lastFilter.ParentID)
		}
		if spy.lastFilter.HasParent != nil {
			t.Fatalf("expected explicit ParentID to supersede -has:parent, got HasParent=%v", spy.lastFilter.HasParent)
		}

		// Explicit ParentDisplayID takes precedence over parent qualifier
		spy.listCalls = 0
		_, err = s.svc.List(ctx, owner, proj.Key, &model.WorkItemFilter{
			ParentDisplayID: "proj-1",
			Search:          "parent:NOPE-999 has:sub-items",
		})
		if err != nil {
			t.Fatalf("List failed: %v", err)
		}
		if spy.lastFilter.ParentID == nil || *spy.lastFilter.ParentID != parent.ID {
			t.Fatalf("expected ParentID=%s, got %v", parent.ID, spy.lastFilter.ParentID)
		}
		if spy.lastFilter.HasSubItems == nil || !*spy.lastFilter.HasSubItems {
			t.Fatalf("expected HasSubItems=true, got %v", spy.lastFilter.HasSubItems)
		}
	})

	t.Run("boolean qualifiers propagate to repo filter", func(t *testing.T) {
		for _, tc := range []struct {
			search          string
			wantHasParent   *bool
			wantHasSubItems *bool
		}{
			{"has:parent", boolPtr(true), nil},
			{"-has:parent", boolPtr(false), nil},
			{"has:sub-items", nil, boolPtr(true)},
			{"-has:sub-items", nil, boolPtr(false)},
		} {
			spy.listCalls = 0
			if _, err := s.svc.List(ctx, owner, proj.Key, &model.WorkItemFilter{Search: tc.search}); err != nil {
				t.Fatalf("List(%q) failed: %v", tc.search, err)
			}
			if spy.lastFilter.Search != "" {
				t.Fatalf("List(%q): expected empty remainder, got %q", tc.search, spy.lastFilter.Search)
			}
			if (spy.lastFilter.HasParent == nil) != (tc.wantHasParent == nil) ||
				(spy.lastFilter.HasParent != nil && *spy.lastFilter.HasParent != *tc.wantHasParent) {
				t.Fatalf("List(%q): HasParent = %v, want %v", tc.search, spy.lastFilter.HasParent, tc.wantHasParent)
			}
			if (spy.lastFilter.HasSubItems == nil) != (tc.wantHasSubItems == nil) ||
				(spy.lastFilter.HasSubItems != nil && *spy.lastFilter.HasSubItems != *tc.wantHasSubItems) {
				t.Fatalf("List(%q): HasSubItems = %v, want %v", tc.search, spy.lastFilter.HasSubItems, tc.wantHasSubItems)
			}
		}
	})

	t.Run("nil filter handled safely", func(t *testing.T) {
		spy.listCalls = 0
		res, err := s.svc.List(ctx, owner, proj.Key, nil)
		if err != nil {
			t.Fatalf("List(nil) failed: %v", err)
		}
		if spy.listCalls != 1 || len(res.Items) == 0 {
			t.Fatalf("expected items from List(nil), got %+v", res)
		}
	})
}

type nsAwareProjectRepo struct {
	*mockProjectRepo
}

func (r *nsAwareProjectRepo) GetByKeyAndNamespace(_ context.Context, namespaceID uuid.UUID, key string) (*model.Project, error) {
	for _, p := range r.projects {
		if p.DeletedAt == nil && p.Key == key && p.NamespaceID != nil && *p.NamespaceID == namespaceID {
			return p, nil
		}
	}
	return nil, model.ErrNotFound
}

func TestWorkItemServiceList_HierarchyQualifiers_SharedKeyAcrossNamespaces(t *testing.T) {
	ctx := context.Background()
	s := newTestWorkItemSetup()
	spy := &listSpyWorkItemRepo{mockWorkItemRepo: s.itemRepo}
	s.svc.items = spy
	s.svc.projects = &nsAwareProjectRepo{mockProjectRepo: s.projectRepo}

	owner := userAuthInfo()
	nsA := uuid.New()
	nsB := uuid.New()

	projA := setupNamedProjectInNamespace(t, s, "PROJ", &nsA, owner, model.ProjectRoleOwner)
	sharedA := setupNamedProjectInNamespace(t, s, "SHARED", &nsA, owner, model.ProjectRoleOwner)
	parentInSharedA, err := s.svc.Create(ctx, owner, sharedA.Key, validCreateInput())
	if err != nil {
		t.Fatalf("create parent in sharedA: %v", err)
	}
	childInProjA, err := s.svc.Create(ctx, owner, projA.Key, CreateWorkItemInput{
		Type:     model.WorkItemTypeTask,
		Title:    "Child linked to SHARED-1 in nsA",
		Priority: model.PriorityMedium,
		ParentID: &parentInSharedA.ID,
	})
	if err != nil {
		t.Fatalf("create child in projA: %v", err)
	}

	// Register a second project with the same key "SHARED" in another namespace so
	// un-scoped GetByKey("SHARED") resolves to nsB instead of nsA.
	_ = setupNamedProjectInNamespace(t, s, "SHARED", &nsB, owner, model.ProjectRoleOwner)

	// No namespace ID is set in ctx.
	res, err := s.svc.List(ctx, owner, projA.Key, &model.WorkItemFilter{Search: "parent:SHARED-1"})
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if spy.listCalls != 1 {
		t.Fatalf("expected 1 repo List call, got %d", spy.listCalls)
	}
	if spy.lastFilter.ParentID == nil || *spy.lastFilter.ParentID != parentInSharedA.ID {
		t.Fatalf("expected ParentID=%s, got %v", parentInSharedA.ID, spy.lastFilter.ParentID)
	}
	if len(res.Items) != 1 || res.Items[0].ID != childInProjA.ID {
		t.Fatalf("expected child %s, got %+v", childInProjA.ID, res.Items)
	}
}

func TestParseSearchQualifiers_Dependency(t *testing.T) {
	for raw, want := range map[string]ParsedSearchQuery{
		"is:blocked fix": {Remainder: "fix", Dependency: model.DependencyBlocked},
		"IS:READY":       {Dependency: model.DependencyReady},
		"is:open later":  {Remainder: "is:open later"},
	} {
		got := ParseSearchQualifiers(raw)
		if got.Dependency != want.Dependency || got.Remainder != want.Remainder {
			t.Errorf("%q: got dependency %q remainder %q, want %q / %q", raw, got.Dependency, got.Remainder, want.Dependency, want.Remainder)
		}
	}
}

func TestWorkItemServiceListAcross_SearchQualifiers(t *testing.T) {
	ctx := context.Background()
	scope := &model.ProjectScope{Projects: []model.ScopedProject{{ProjectID: uuid.New(), ProjectKey: "TF"}}}
	yes, no := true, false

	tests := []struct {
		name       string
		filter     model.WorkItemFilter
		wantSearch string
		check      func(t *testing.T, f *model.WorkItemFilter)
	}{
		{"is:blocked", model.WorkItemFilter{Search: "is:blocked crash"}, "crash", func(t *testing.T, f *model.WorkItemFilter) {
			if f.Dependency != model.DependencyBlocked {
				t.Errorf("Dependency = %q, want blocked", f.Dependency)
			}
		}},
		{"is:ready", model.WorkItemFilter{Search: "is:ready"}, "", func(t *testing.T, f *model.WorkItemFilter) {
			if f.Dependency != model.DependencyReady {
				t.Errorf("Dependency = %q, want ready", f.Dependency)
			}
		}},
		{"has:parent and has:sub-items", model.WorkItemFilter{Search: "has:parent has:sub-items"}, "", func(t *testing.T, f *model.WorkItemFilter) {
			if f.HasParent == nil || !*f.HasParent || f.HasSubItems == nil || !*f.HasSubItems {
				t.Errorf("HasParent = %v, HasSubItems = %v, want both true", f.HasParent, f.HasSubItems)
			}
		}},
		{"negated has:parent", model.WorkItemFilter{Search: "-has:parent"}, "", func(t *testing.T, f *model.WorkItemFilter) {
			if f.HasParent == nil || *f.HasParent {
				t.Errorf("HasParent = %v, want false", f.HasParent)
			}
		}},
		{"explicit fields win over qualifiers", model.WorkItemFilter{Search: "is:ready has:parent has:sub-items", Dependency: model.DependencyBlocked, HasParent: &no, HasSubItems: &no}, "", func(t *testing.T, f *model.WorkItemFilter) {
			if f.Dependency != model.DependencyBlocked || *f.HasParent || *f.HasSubItems {
				t.Errorf("filter = %+v, want the explicit fields kept", f)
			}
		}},
		{"has:parent yields to parent=none", model.WorkItemFilter{Search: "has:parent", ParentNone: true}, "", func(t *testing.T, f *model.WorkItemFilter) {
			if f.HasParent != nil {
				t.Errorf("HasParent = %v, want nil beside an explicit parent", *f.HasParent)
			}
		}},
		{"plain text untouched", model.WorkItemFilter{Search: "is:open later", HasParent: &yes}, "is:open later", func(t *testing.T, f *model.WorkItemFilter) {
			if f.Dependency != "" {
				t.Errorf("Dependency = %q, want none", f.Dependency)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestWorkItemSetup()
			spy := &listSpyWorkItemRepo{mockWorkItemRepo: s.itemRepo}
			s.svc.items = spy

			if _, err := s.svc.ListAcross(ctx, userAuthInfo(), scope, &tt.filter); err != nil {
				t.Fatalf("ListAcross: %v", err)
			}
			if spy.lastFilter == nil {
				t.Fatal("repository List was not called")
			}
			if spy.lastFilter.Search != tt.wantSearch {
				t.Errorf("Search = %q, want %q", spy.lastFilter.Search, tt.wantSearch)
			}
			tt.check(t, spy.lastFilter)
		})
	}
}

func TestWorkItemServiceListAcross_ParentQualifierRejected(t *testing.T) {
	ctx := context.Background()
	scopes := map[string]*model.ProjectScope{
		"with projects": {Projects: []model.ScopedProject{{ProjectID: uuid.New(), ProjectKey: "TF"}}},
		"empty scope":   {},
	}
	for name, scope := range scopes {
		t.Run(name, func(t *testing.T) {
			s := newTestWorkItemSetup()
			spy := &listSpyWorkItemRepo{mockWorkItemRepo: s.itemRepo}
			s.svc.items = spy

			_, err := s.svc.ListAcross(ctx, userAuthInfo(), scope, &model.WorkItemFilter{Search: "parent:tf-1 crash"})
			if !errors.Is(err, model.ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			if key, _ := model.ErrorKey(err); key != "parent_needs_project" {
				t.Errorf("error key = %q, want parent_needs_project", key)
			}
			if spy.listCalls != 0 {
				t.Errorf("repository List called %d times, want 0", spy.listCalls)
			}
		})
	}
}
