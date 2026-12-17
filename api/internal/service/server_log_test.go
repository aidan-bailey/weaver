package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// logTestStore is a ServerLogStore that records the filter it was given.
type logTestStore struct {
	gotFilter model.ServerLogFilter
	lists     int
	page      *model.ServerLogPage
	entries   map[uuid.UUID]*model.ServerLogEntry
	stats     model.ServerLogStats
}

func (s *logTestStore) List(_ context.Context, f model.ServerLogFilter) (*model.ServerLogPage, error) {
	s.gotFilter = f
	s.lists++
	if s.page == nil {
		return &model.ServerLogPage{}, nil
	}
	return s.page, nil
}

func (s *logTestStore) Get(_ context.Context, id uuid.UUID) (*model.ServerLogEntry, error) {
	if e, ok := s.entries[id]; ok {
		return e, nil
	}
	return nil, model.ErrNotFound
}

func (s *logTestStore) Stats(context.Context) (model.ServerLogStats, error) { return s.stats, nil }

type logTestNamespaces struct{ bySlug map[string]*model.Namespace }

func (n *logTestNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if ns, ok := n.bySlug[slug]; ok {
		return ns, nil
	}
	return nil, model.ErrNotFound
}

func (n *logTestNamespaces) List(context.Context) ([]model.Namespace, error) { return nil, nil }

// logTestMembers maps "<namespace id>/<user id>" to a role.
type logTestMembers struct{ roles map[string]string }

func (m *logTestMembers) GetByNamespaceAndUser(_ context.Context, nsID, userID uuid.UUID) (*model.NamespaceMember, error) {
	if role, ok := m.roles[nsID.String()+"/"+userID.String()]; ok {
		return &model.NamespaceMember{NamespaceID: nsID, UserID: userID, Role: role}, nil
	}
	return nil, model.ErrNotFound
}

func (m *logTestMembers) ListNamespaceIDsByUser(context.Context, uuid.UUID) ([]uuid.UUID, error) {
	return nil, nil
}

type logTestQueue struct {
	n   int64
	err error
}

func (q logTestQueue) Pending(context.Context) (int64, error) { return q.n, q.err }

type logFixture struct {
	svc            *ServerLogService
	store          *logTestStore
	acme, other    *model.Namespace
	members        *logTestMembers
	owner, admin   *model.AuthInfo
	member, nobody *model.AuthInfo
	sysAdmin       *model.AuthInfo
}

func newLogFixture(queue ServerLogQueue) *logFixture {
	fx := &logFixture{
		store: &logTestStore{entries: map[uuid.UUID]*model.ServerLogEntry{}},
		acme:  &model.Namespace{ID: uuid.New(), Slug: "acme"},
		other: &model.Namespace{ID: uuid.New(), Slug: "other"},
		owner: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
	}
	fx.admin = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	fx.member = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	fx.nobody = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	fx.sysAdmin = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	fx.members = &logTestMembers{roles: map[string]string{
		fx.acme.ID.String() + "/" + fx.owner.UserID.String():  model.NamespaceRoleOwner,
		fx.acme.ID.String() + "/" + fx.admin.UserID.String():  model.NamespaceRoleAdmin,
		fx.acme.ID.String() + "/" + fx.member.UserID.String(): model.NamespaceRoleMember,
	}}
	fx.svc = NewServerLogService(ServerLogDeps{
		Store:      fx.store,
		Namespaces: &logTestNamespaces{bySlug: map[string]*model.Namespace{"acme": fx.acme, "other": fx.other}},
		NSMembers:  fx.members,
		Queue:      queue,
	})
	return fx
}

func TestServerLogService_ListSystem_NonAdminForbidden(t *testing.T) {
	fx := newLogFixture(nil)
	for name, info := range map[string]*model.AuthInfo{"user": fx.owner, "nil": nil} {
		if _, err := fx.svc.ListSystem(context.Background(), info, model.ServerLogFilter{}, ""); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("ListSystem as %s: %v, want ErrForbidden", name, err)
		}
		if _, err := fx.svc.GetSystem(context.Background(), info, "not-a-uuid"); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("GetSystem as %s: %v, want ErrForbidden", name, err)
		}
		if _, err := fx.svc.Stats(context.Background(), info); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("Stats as %s: %v, want ErrForbidden", name, err)
		}
	}
	if fx.store.lists != 0 {
		t.Errorf("the store was queried %d times for a caller who may not read", fx.store.lists)
	}
}

func TestServerLogService_ListSystem_NamespaceFilter(t *testing.T) {
	fx := newLogFixture(nil)
	ctx := context.Background()
	stale := uuid.New()

	// "" leaves the namespace open, even if the caller's filter named one.
	if _, err := fx.svc.ListSystem(ctx, fx.sysAdmin, model.ServerLogFilter{}, ""); err != nil {
		t.Fatalf(`namespace "": %v`, err)
	}
	if f := fx.store.gotFilter; f.NamespaceID != nil || f.NoNamespace {
		t.Errorf(`namespace "": filter = %+v, want it open`, f)
	}

	if _, err := fx.svc.ListSystem(ctx, fx.sysAdmin, model.ServerLogFilter{NamespaceID: &stale}, "none"); err != nil {
		t.Fatalf(`namespace "none": %v`, err)
	}
	if f := fx.store.gotFilter; f.NamespaceID != nil || !f.NoNamespace {
		t.Errorf(`namespace "none": filter = %+v, want NoNamespace only`, f)
	}

	if _, err := fx.svc.ListSystem(ctx, fx.sysAdmin, model.ServerLogFilter{NoNamespace: true}, "acme"); err != nil {
		t.Fatalf(`namespace "acme": %v`, err)
	}
	if f := fx.store.gotFilter; f.NamespaceID == nil || *f.NamespaceID != fx.acme.ID || f.NoNamespace {
		t.Errorf(`namespace "acme": filter = %+v, want acme's ID only`, f)
	}

	lists := fx.store.lists
	if _, err := fx.svc.ListSystem(ctx, fx.sysAdmin, model.ServerLogFilter{}, "ghost"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf(`namespace "ghost": %v, want ErrNotFound`, err)
	}
	if fx.store.lists != lists {
		t.Error("an unknown namespace still queried the store")
	}
}

func TestServerLogService_ListSystem_ReturnsThePage(t *testing.T) {
	fx := newLogFixture(nil)
	want := &model.ServerLogPage{Entries: []model.ServerLogEntry{{ID: uuid.New()}}, HasMore: true}
	fx.store.page = want
	got, err := fx.svc.ListSystem(context.Background(), fx.sysAdmin, model.ServerLogFilter{Limit: 7}, "")
	if err != nil || got != want {
		t.Errorf("ListSystem = %v, %v; want the store's page", got, err)
	}
	if fx.store.gotFilter.Limit != 7 {
		t.Errorf("limit = %d, want it passed through", fx.store.gotFilter.Limit)
	}
}

func TestServerLogService_ListNamespace_RoleRules(t *testing.T) {
	fx := newLogFixture(nil)
	for _, c := range []struct {
		who  string
		info *model.AuthInfo
		want error
	}{
		{"owner", fx.owner, nil},
		{"admin", fx.admin, nil},
		{"system admin", fx.sysAdmin, nil},
		{"member", fx.member, model.ErrForbidden},
		{"non-member", fx.nobody, model.ErrNotFound},
	} {
		_, err := fx.svc.ListNamespace(context.Background(), c.info, "acme", model.ServerLogFilter{})
		if !errors.Is(err, c.want) || (c.want == nil && err != nil) {
			t.Errorf("%s: %v, want %v", c.who, err, c.want)
		}
	}
	if _, err := fx.svc.ListNamespace(context.Background(), fx.sysAdmin, "ghost", model.ServerLogFilter{}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown namespace: %v, want ErrNotFound", err)
	}
	// An owner of acme has no role in "other".
	if _, err := fx.svc.ListNamespace(context.Background(), fx.owner, "other", model.ServerLogFilter{}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("owner of another namespace: %v, want ErrNotFound", err)
	}
}

// The caller sends another namespace's ID and NoNamespace: the store still
// receives acme's ID and NoNamespace off. The stored slug is never a filter.
func TestServerLogService_ListNamespace_FiltersByIDNotStoredSlug(t *testing.T) {
	fx := newLogFixture(nil)
	for _, info := range []*model.AuthInfo{fx.owner, fx.sysAdmin} {
		f := model.ServerLogFilter{NamespaceID: &fx.other.ID, NoNamespace: true, Limit: 5}
		if _, err := fx.svc.ListNamespace(context.Background(), info, "acme", f); err != nil {
			t.Fatalf("ListNamespace: %v", err)
		}
		got := fx.store.gotFilter
		if got.NamespaceID == nil || *got.NamespaceID != fx.acme.ID || got.NoNamespace {
			t.Errorf("the store received %+v, want NamespaceID acme and NoNamespace false", got)
		}
		if got.Limit != 5 {
			t.Errorf("limit = %d, want the caller's other fields kept", got.Limit)
		}
	}
	// The caller's filter is not changed behind its back.
	f := model.ServerLogFilter{NoNamespace: true}
	if _, err := fx.svc.ListNamespace(context.Background(), fx.owner, "acme", f); err != nil {
		t.Fatal(err)
	}
	if !f.NoNamespace || f.NamespaceID != nil {
		t.Errorf("the caller's filter was modified: %+v", f)
	}
}

func TestServerLogService_GetNamespace_OtherNamespaceIsNotFound(t *testing.T) {
	fx := newLogFixture(nil)
	mine := &model.ServerLogEntry{ID: uuid.New(), NamespaceID: &fx.acme.ID, NamespaceSlug: "acme"}
	theirs := &model.ServerLogEntry{ID: uuid.New(), NamespaceID: &fx.other.ID, NamespaceSlug: "acme"} // a reused slug
	none := &model.ServerLogEntry{ID: uuid.New()}
	for _, e := range []*model.ServerLogEntry{mine, theirs, none} {
		fx.store.entries[e.ID] = e
	}
	ctx := context.Background()

	if got, err := fx.svc.GetNamespace(ctx, fx.admin, "acme", mine.ID.String()); err != nil || got != mine {
		t.Errorf("own entry: %v, %v; want it", got, err)
	}
	if got, err := fx.svc.GetNamespace(ctx, fx.sysAdmin, "acme", mine.ID.String()); err != nil || got != mine {
		t.Errorf("own entry as system admin: %v, %v; want it", got, err)
	}
	for name, id := range map[string]uuid.UUID{"another namespace's": theirs.ID, "no namespace": none.ID, "unknown": uuid.New()} {
		got, err := fx.svc.GetNamespace(ctx, fx.admin, "acme", id.String())
		if !errors.Is(err, model.ErrNotFound) || got != nil {
			t.Errorf("%s entry: %v, %v; want nil and ErrNotFound", name, got, err)
		}
	}
	// A caller without access gets the access error whatever the ID is.
	if _, err := fx.svc.GetNamespace(ctx, fx.member, "acme", "not-a-uuid"); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("member: %v, want ErrForbidden", err)
	}
	if _, err := fx.svc.GetNamespace(ctx, fx.nobody, "acme", "not-a-uuid"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member: %v, want ErrNotFound", err)
	}
	if _, err := fx.svc.GetNamespace(ctx, fx.admin, "acme", "not-a-uuid"); !errors.Is(err, model.ErrValidation) {
		t.Errorf("malformed ID as the namespace's admin: %v, want ErrValidation", err)
	}
}

func TestServerLogService_GetSystem(t *testing.T) {
	fx := newLogFixture(nil)
	e := &model.ServerLogEntry{ID: uuid.New()}
	fx.store.entries[e.ID] = e
	if got, err := fx.svc.GetSystem(context.Background(), fx.sysAdmin, e.ID.String()); err != nil || got != e {
		t.Errorf("GetSystem = %v, %v", got, err)
	}
	if _, err := fx.svc.GetSystem(context.Background(), fx.sysAdmin, uuid.NewString()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown ID: %v, want ErrNotFound", err)
	}
	_, err := fx.svc.GetSystem(context.Background(), fx.sysAdmin, "not-a-uuid")
	if !errors.Is(err, model.ErrValidation) || err.Error() != "invalid log entry ID" {
		t.Errorf("malformed ID: %v, want ErrValidation with the handler's message", err)
	}
}

func TestServerLogService_Stats_AddsPending(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		name    string
		queue   ServerLogQueue
		want    *int64
		wantErr bool
	}{
		{"a queue", logTestQueue{n: 7}, ptr64(7), false},
		{"no queue", nil, nil, false},
		{"a failing queue", logTestQueue{err: errors.New("nats down")}, nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := newLogFixture(c.queue)
			fx.store.stats = model.ServerLogStats{TotalBytes: 10, Entries: 3, OldestAt: &now}
			got, err := fx.svc.Stats(context.Background(), fx.sysAdmin)
			if err != nil {
				t.Fatalf("Stats: %v", err)
			}
			if got.TotalBytes != 10 || got.Entries != 3 || got.OldestAt != &now {
				t.Errorf("Stats = %+v, want the store's numbers", got)
			}
			if (got.Pending == nil) != (c.want == nil) || (c.want != nil && *got.Pending != *c.want) {
				t.Errorf("Pending = %v, want %v", got.Pending, c.want)
			}
		})
	}
}

func ptr64(n int64) *int64 { return &n }
