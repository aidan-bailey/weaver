package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// relationsEnv is two projects, HOME (the caller owns it) and OTHER, with
// helpers to store items and relations straight into the mocks.
type relationsEnv struct {
	t     *testing.T
	s     *testWorkItemSetup
	info  *model.AuthInfo
	home  *model.Project
	other *model.Project
	nums  map[uuid.UUID]int
	clock time.Time
}

func newRelationsEnv(t *testing.T) *relationsEnv {
	t.Helper()
	s := newTestWorkItemSetup()
	e := &relationsEnv{
		t:     t,
		s:     s,
		info:  userAuthInfo(),
		nums:  map[uuid.UUID]int{},
		clock: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	mk := func(key string) *model.Project {
		p := &model.Project{ID: uuid.New(), Name: key, Key: key}
		if err := s.projectRepo.Create(context.Background(), p); err != nil {
			t.Fatalf("creating project %s: %v", key, err)
		}
		s.itemRepo.projectKeys[p.ID] = key
		return p
	}
	e.home = mk("HOME")
	e.other = mk("OTHER")
	e.join(e.home, model.ProjectRoleOwner)
	return e
}

// item stores an open task in p and returns a copy.
func (e *relationsEnv) item(p *model.Project, n int) model.WorkItem {
	e.t.Helper()
	it := &model.WorkItem{
		ID:         uuid.New(),
		ProjectID:  p.ID,
		ItemNumber: n,
		Type:       "task",
		Title:      p.Key + " item",
		Status:     "open",
	}
	e.s.itemRepo.items[it.ID] = it
	return *it
}

// relate stores a relation with a CreatedAt later than the last one's.
func (e *relationsEnv) relate(src, dst model.WorkItem, typ string) model.WorkItemRelation {
	e.t.Helper()
	e.clock = e.clock.Add(time.Minute)
	rel := &model.WorkItemRelation{
		ID:           uuid.New(),
		SourceID:     src.ID,
		TargetID:     dst.ID,
		RelationType: typ,
		CreatedAt:    e.clock,
	}
	e.s.relationRepo.relations[rel.ID] = rel
	return *rel
}

// join adds the caller to p with role; an empty role adds no membership.
func (e *relationsEnv) join(p *model.Project, role string) {
	e.t.Helper()
	if role == "" {
		return
	}
	err := e.s.memberRepo.Add(context.Background(), &model.ProjectMember{
		ID: uuid.New(), ProjectID: p.ID, UserID: e.info.UserID, Role: role,
	})
	if err != nil {
		e.t.Fatalf("adding member: %v", err)
	}
}

func relationItemOf(p *model.Project, it model.WorkItem) model.RelationItem {
	return model.RelationItem{
		ID:            it.ID,
		ProjectID:     p.ID,
		ProjectKey:    p.Key,
		NamespaceSlug: "default",
		ItemNumber:    it.ItemNumber,
		Type:          "task",
		Title:         it.Title,
		Status:        "open",
	}
}

func TestRelationsForItems_BothEndsOnPage(t *testing.T) {
	e := newRelationsEnv(t)
	a, b := e.item(e.home, 1), e.item(e.home, 2)
	rel := e.relate(a, b, model.RelationBlocks)

	got, err := e.s.svc.RelationsForItems(context.Background(), e.info, []model.WorkItem{a, b})
	if err != nil {
		t.Fatalf("RelationsForItems: %v", err)
	}
	if len(got.Relations) != 1 {
		t.Fatalf("relations = %d, want 1", len(got.Relations))
	}
	r := got.Relations[0]
	if r.ID != rel.ID || r.SourceID != a.ID || r.TargetID != b.ID || r.RelationType != "blocks" {
		t.Errorf("relation = %+v, want %+v", r, rel)
	}
	if got.RelatedItems == nil || len(got.RelatedItems) != 0 {
		t.Errorf("RelatedItems = %#v, want empty non-nil", got.RelatedItems)
	}
}

func TestRelationsForItems_OffPageEndBecomesRelatedItem(t *testing.T) {
	e := newRelationsEnv(t)
	a, c := e.item(e.home, 1), e.item(e.home, 2)
	e.relate(a, c, model.RelationRelatesTo)

	got, err := e.s.svc.RelationsForItems(context.Background(), e.info, []model.WorkItem{a})
	if err != nil {
		t.Fatalf("RelationsForItems: %v", err)
	}
	if len(got.Relations) != 1 {
		t.Fatalf("relations = %d, want 1", len(got.Relations))
	}
	want := []model.RelationItem{relationItemOf(e.home, c)}
	if len(got.RelatedItems) != 1 || got.RelatedItems[0] != want[0] {
		t.Errorf("RelatedItems = %+v, want %+v", got.RelatedItems, want)
	}
}

func TestRelationsForItems_ReadableByRole(t *testing.T) {
	tests := []struct {
		name     string
		role     string
		readable bool
	}{
		{"no membership", "", false},
		{"customer", model.ProjectRoleCustomer, false},
		{"viewer", model.ProjectRoleViewer, true},
		{"member", model.ProjectRoleMember, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRelationsEnv(t)
			e.join(e.other, tt.role)
			a, c := e.item(e.home, 1), e.item(e.other, 1)
			e.relate(a, c, model.RelationBlocks)

			got, err := e.s.svc.RelationsForItems(context.Background(), e.info, []model.WorkItem{a})
			if err != nil {
				t.Fatalf("RelationsForItems: %v", err)
			}
			if !tt.readable {
				if len(got.Relations) != 0 || len(got.RelatedItems) != 0 {
					t.Errorf("got %d relations, %d related items, want none", len(got.Relations), len(got.RelatedItems))
				}
				if got.Relations == nil || got.RelatedItems == nil {
					t.Errorf("slices must be non-nil: %#v", got)
				}
				return
			}
			if len(got.Relations) != 1 {
				t.Fatalf("relations = %d, want 1", len(got.Relations))
			}
			if len(got.RelatedItems) != 1 || got.RelatedItems[0] != relationItemOf(e.other, c) {
				t.Errorf("RelatedItems = %+v, want [%+v]", got.RelatedItems, relationItemOf(e.other, c))
			}
		})
	}
}

// One call with an unreadable end before a readable one: the unreadable relation is
// left out and the readable one still comes back (a break instead of a continue would drop it).
func TestRelationsForItems_MixedReadableAndUnreadableEnds(t *testing.T) {
	e := newRelationsEnv(t)
	secret := &model.Project{ID: uuid.New(), Name: "SECRET", Key: "SECRET"}
	if err := e.s.projectRepo.Create(context.Background(), secret); err != nil {
		t.Fatalf("creating project: %v", err)
	}
	e.s.itemRepo.projectKeys[secret.ID] = secret.Key
	e.join(secret, model.ProjectRoleCustomer)
	e.join(e.other, model.ProjectRoleViewer)

	a := e.item(e.home, 1)
	hidden, shown := e.item(secret, 1), e.item(e.other, 1)
	e.relate(a, hidden, model.RelationBlocks) // the earlier relation is the unreadable one
	e.relate(a, shown, model.RelationRelatesTo)

	got, err := e.s.svc.RelationsForItems(context.Background(), e.info, []model.WorkItem{a})
	if err != nil {
		t.Fatalf("RelationsForItems: %v", err)
	}
	if len(got.Relations) != 1 || got.Relations[0].TargetID != shown.ID {
		t.Fatalf("Relations = %+v, want only the relation to the readable item", got.Relations)
	}
	if len(got.RelatedItems) != 1 || got.RelatedItems[0] != relationItemOf(e.other, shown) {
		t.Errorf("RelatedItems = %+v, want only [%+v]", got.RelatedItems, relationItemOf(e.other, shown))
	}
}

func TestRelationsForItems_PrivilegedReadsEveryEnd(t *testing.T) {
	tests := []struct {
		name string
		info *model.AuthInfo
	}{
		{"global admin", adminAuthInfo()},
		{"system key", &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newRelationsEnv(t)
			a, c := e.item(e.home, 1), e.item(e.other, 1)
			e.relate(a, c, model.RelationBlocks)

			got, err := e.s.svc.RelationsForItems(context.Background(), tt.info, []model.WorkItem{a})
			if err != nil {
				t.Fatalf("RelationsForItems: %v", err)
			}
			if len(got.Relations) != 1 {
				t.Fatalf("relations = %d, want 1", len(got.Relations))
			}
			if len(got.RelatedItems) != 1 || got.RelatedItems[0].ID != c.ID {
				t.Errorf("RelatedItems = %+v, want [c]", got.RelatedItems)
			}
		})
	}
}

func TestRelationsForItems_RelatedItemListedOnce(t *testing.T) {
	e := newRelationsEnv(t)
	a, b, c := e.item(e.home, 1), e.item(e.home, 2), e.item(e.home, 3)
	e.relate(a, c, model.RelationRelatesTo)
	e.relate(b, c, model.RelationRelatesTo)

	got, err := e.s.svc.RelationsForItems(context.Background(), e.info, []model.WorkItem{a, b})
	if err != nil {
		t.Fatalf("RelationsForItems: %v", err)
	}
	if len(got.Relations) != 2 {
		t.Errorf("relations = %d, want 2", len(got.Relations))
	}
	if len(got.RelatedItems) != 1 || got.RelatedItems[0].ID != c.ID {
		t.Errorf("RelatedItems = %+v, want [c] once", got.RelatedItems)
	}
}

func TestRelationsForItems_NoItemsSkipsQuery(t *testing.T) {
	e := newRelationsEnv(t)
	e.s.relationRepo.listTouchingErr = errors.New("must not be called")

	got, err := e.s.svc.RelationsForItems(context.Background(), e.info, nil)
	if err != nil {
		t.Fatalf("RelationsForItems: %v", err)
	}
	if got.Relations == nil || len(got.Relations) != 0 {
		t.Errorf("Relations = %#v, want empty non-nil", got.Relations)
	}
	if got.RelatedItems == nil || len(got.RelatedItems) != 0 {
		t.Errorf("RelatedItems = %#v, want empty non-nil", got.RelatedItems)
	}
}

func TestRelationsForItems_RepositoryErrorWrapped(t *testing.T) {
	e := newRelationsEnv(t)
	a := e.item(e.home, 1)
	boom := errors.New("boom")
	e.s.relationRepo.listTouchingErr = boom

	_, err := e.s.svc.RelationsForItems(context.Background(), e.info, []model.WorkItem{a})
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap boom", err)
	}
}

func TestFillStatusCategories(t *testing.T) {
	e := newRelationsEnv(t)
	a, b := e.item(e.home, 1), e.item(e.home, 2)
	e.s.itemRepo.categories = map[uuid.UUID]string{a.ID: "todo", b.ID: "in_progress"}
	items := []model.WorkItem{a, b}

	if err := e.s.svc.FillStatusCategories(context.Background(), items); err != nil {
		t.Fatalf("FillStatusCategories: %v", err)
	}
	if items[0].StatusCategory != "todo" || items[1].StatusCategory != "in_progress" {
		t.Errorf("categories = %q, %q; want todo, in_progress", items[0].StatusCategory, items[1].StatusCategory)
	}

	boom := errors.New("boom")
	e.s.itemRepo.categoriesErr = boom
	if err := e.s.svc.FillStatusCategories(context.Background(), items); !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap boom", err)
	}
	if err := e.s.svc.FillStatusCategories(context.Background(), []model.WorkItem{}); err != nil {
		t.Errorf("empty slice: err = %v, want nil (no lookup)", err)
	}
}
