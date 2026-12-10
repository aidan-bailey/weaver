package service

// Coverage: these tests run the label service against fake stores, so
// the transaction bodies behind it (the rule lock, the clash check, the strips
// on unassign, unlink and move in repository/label.go and label_reach.go) are
// not exercised here. TestDB_* in api/internal/repository covers them, and
// only `make test-db` runs those.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestFilterItemReach(t *testing.T) {
	r1, r2 := uuid.New(), uuid.New()
	label := func(name, scope string, repo *uuid.UUID) model.Label {
		return model.Label{ID: uuid.New(), Name: name, Scope: scope, RepositoryID: repo}
	}
	reach := []model.Label{
		label("project", model.LabelScopeProject, nil),
		label("namespace", model.LabelScopeNamespace, nil),
		label("global", model.LabelScopeGlobal, nil),
		label("linked", model.LabelScopeRepository, &r1),
		label("unlinked", model.LabelScopeRepository, &r2),
		label("orphan", model.LabelScopeRepository, nil),
	}
	got := filterItemReach(reach, []uuid.UUID{r1})
	var names []string
	for _, l := range got {
		names = append(names, l.Name)
	}
	want := []string{"project", "namespace", "global", "linked"}
	if len(names) != len(want) {
		t.Fatalf("got %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("got %v, want %v", names, want)
		}
	}
	if got := filterItemReach(reach, nil); len(got) != 3 {
		t.Errorf("an item linked to nothing keeps only the non-repository labels, got %d", len(got))
	}
	if got := filterItemReach(nil, nil); got == nil || len(got) != 0 {
		t.Errorf("no labels must give an empty, non-nil list, got %#v", got)
	}
}

// --- the service against an in-memory store ---
//
// The handler tests send every request through HTTP; these call the service
// directly so the package's own run covers label.go, including the store and
// lookup failures a request cannot provoke one by one.

type svcLabelStore struct {
	labels   []model.Label
	linked   map[uuid.UUID][]uuid.UUID // label -> LinkedIDs of its peer entry
	refs     map[uuid.UUID][]model.ItemRef
	err      error // returned by every method when set
	insertEr error // returned by tx.Insert when set
	// projectNS is each project's namespace as tx.ProjectNamespace reads it;
	// a project missing from it is gone.
	projectNS map[uuid.UUID]*uuid.UUID
}

func (s *svcLabelStore) find(id uuid.UUID) int {
	for i, l := range s.labels {
		if l.ID == id {
			return i
		}
	}
	return -1
}

func (s *svcLabelStore) GetByID(_ context.Context, id uuid.UUID) (*model.Label, error) {
	if s.err != nil {
		return nil, s.err
	}
	if i := s.find(id); i >= 0 {
		l := s.labels[i]
		return &l, nil
	}
	return nil, model.ErrNotFound
}

func (s *svcLabelStore) ListByOwner(_ context.Context, scope string, owner *uuid.UUID) ([]model.Label, error) {
	if s.err != nil {
		return nil, s.err
	}
	var out []model.Label
	for _, l := range s.labels {
		var id *uuid.UUID
		switch scope {
		case model.LabelScopeNamespace:
			id = l.NamespaceID
		case model.LabelScopeRepository:
			id = l.RepositoryID
		}
		if l.Scope == scope && (owner == nil || id != nil && *id == *owner) {
			out = append(out, l)
		}
	}
	return out, nil
}

func (s *svcLabelStore) ListReachingProject(context.Context, uuid.UUID) ([]model.Label, error) {
	if s.err != nil {
		return nil, s.err
	}
	return append([]model.Label(nil), s.labels...), nil
}

func (s *svcLabelStore) WithRuleLock(_ context.Context, fn func(tx model.LabelTx) error) error {
	if s.err != nil {
		return s.err
	}
	return fn(s)
}

func (s *svcLabelStore) Delete(_ context.Context, id uuid.UUID) ([]model.ItemRef, error) {
	if s.err != nil {
		return nil, s.err
	}
	i := s.find(id)
	if i < 0 {
		return nil, model.ErrNotFound
	}
	s.labels = append(s.labels[:i], s.labels[i+1:]...)
	return s.refs[id], nil
}

func (s *svcLabelStore) ItemRefs(_ context.Context, id uuid.UUID) ([]model.ItemRef, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.refs[id], nil
}

func (s *svcLabelStore) Peers(_ context.Context, name string, exclude *uuid.UUID) ([]model.LabelPeer, error) {
	var out []model.LabelPeer
	for _, l := range s.labels {
		if strings.EqualFold(l.Name, name) && (exclude == nil || l.ID != *exclude) {
			out = append(out, model.LabelPeer{Label: l, LinkedIDs: s.linked[l.ID]})
		}
	}
	return out, nil
}

func (s *svcLabelStore) Insert(_ context.Context, l *model.Label) error {
	if s.insertEr != nil {
		return s.insertEr
	}
	l.ID = uuid.New()
	s.labels = append(s.labels, *l)
	return nil
}

func (s *svcLabelStore) Get(_ context.Context, id uuid.UUID) (*model.Label, error) {
	return s.GetByID(context.Background(), id)
}

func (s *svcLabelStore) ProjectNamespace(_ context.Context, projectID uuid.UUID) (*uuid.UUID, error) {
	ns, ok := s.projectNS[projectID]
	if !ok {
		return nil, model.ErrNotFound
	}
	return ns, nil
}

func (s *svcLabelStore) Update(_ context.Context, l *model.Label) error {
	if s.insertEr != nil {
		return s.insertEr
	}
	i := s.find(l.ID)
	if i < 0 {
		return model.ErrNotFound
	}
	s.labels[i].Name, s.labels[i].Color, s.labels[i].Description = l.Name, l.Color, l.Description
	return nil
}

type svcLabelNamespaces struct{ ns *model.Namespace }

func (n svcLabelNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if slug != n.ns.Slug {
		return nil, model.ErrNotFound
	}
	return n.ns, nil
}

func (n svcLabelNamespaces) GetByID(context.Context, uuid.UUID) (*model.Namespace, error) {
	return n.ns, nil
}

// svcLabelMembers answers a membership lookup from a table of roles by user;
// err, when set, fails it.
type svcLabelMembers struct {
	roles map[uuid.UUID]string
	err   error
}

func (m svcLabelMembers) role(user uuid.UUID) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	role, ok := m.roles[user]
	if !ok {
		return "", model.ErrNotFound
	}
	return role, nil
}

func (m svcLabelMembers) GetByNamespaceAndUser(_ context.Context, ns, user uuid.UUID) (*model.NamespaceMember, error) {
	role, err := m.role(user)
	return &model.NamespaceMember{NamespaceID: ns, UserID: user, Role: role}, err
}

func (m svcLabelMembers) GetByProjectAndUser(_ context.Context, p, user uuid.UUID) (*model.ProjectMember, error) {
	role, err := m.role(user)
	return &model.ProjectMember{ProjectID: p, UserID: user, Role: role}, err
}

type svcLabelProjects struct{ p *model.Project }

func (p svcLabelProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	if key != p.p.Key {
		return nil, model.ErrNotFound
	}
	return p.p, nil
}

func (p svcLabelProjects) GetByID(context.Context, uuid.UUID) (*model.Project, error) {
	return p.p, nil
}

type svcLabelRepos struct{ repo *model.SourceRepo }

func (r svcLabelRepos) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	if id != r.repo.ID {
		return nil, model.ErrNotFound
	}
	return r.repo, nil
}

type svcLabelItems struct {
	item *model.WorkItem
	err  error
}

func (i svcLabelItems) GetByProjectAndNumber(_ context.Context, _ uuid.UUID, n int) (*model.WorkItem, error) {
	if i.err != nil {
		return nil, i.err
	}
	if n != 1 {
		return nil, model.ErrNotFound
	}
	return i.item, nil
}

type svcLabelLinks struct{ repo uuid.UUID }

func (l svcLabelLinks) ListByWorkItem(context.Context, uuid.UUID, uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	return []model.WorkItemSourceRepo{{SourceRepo: model.SourceRepo{ID: l.repo}}}, nil
}

type svcLabelWorld struct {
	svc                                  *LabelService
	store                                *svcLabelStore
	ns, project, repo, item              uuid.UUID
	admin, nsAdmin, projAdmin, member, o *model.AuthInfo
}

func newSvcLabelWorld() *svcLabelWorld {
	w := &svcLabelWorld{ns: uuid.New(), project: uuid.New(), repo: uuid.New(), item: uuid.New(),
		store: &svcLabelStore{linked: map[uuid.UUID][]uuid.UUID{}, refs: map[uuid.UUID][]model.ItemRef{}}}
	w.store.projectNS = map[uuid.UUID]*uuid.UUID{w.project: &w.ns}
	user := func(role string) *model.AuthInfo { return &model.AuthInfo{UserID: uuid.New(), GlobalRole: role} }
	w.admin, w.nsAdmin, w.projAdmin, w.member, w.o = user(model.RoleAdmin), user(model.RoleUser), user(model.RoleUser), user(model.RoleUser), user(model.RoleUser)
	// The project admin and the member belong to the namespace as plain members.
	nsMembers := svcLabelMembers{roles: map[uuid.UUID]string{
		w.nsAdmin.UserID: model.NamespaceRoleAdmin, w.projAdmin.UserID: model.NamespaceRoleMember, w.member.UserID: model.NamespaceRoleMember,
	}}
	projMembers := svcLabelMembers{roles: map[uuid.UUID]string{
		w.projAdmin.UserID: model.ProjectRoleAdmin, w.member.UserID: model.ProjectRoleMember,
	}}
	w.svc = NewLabelService(LabelDeps{
		Store:            w.store,
		Namespaces:       svcLabelNamespaces{&model.Namespace{ID: w.ns, Slug: "one"}},
		NamespaceMembers: nsMembers,
		Projects:         svcLabelProjects{&model.Project{ID: w.project, Key: "P1", NamespaceID: &w.ns}},
		ProjectMembers:   projMembers,
		Repos:            svcLabelRepos{&model.SourceRepo{ID: w.repo, NamespaceID: w.ns, Name: "R1"}},
		Items:            svcLabelItems{item: &model.WorkItem{ID: w.item, ProjectID: w.project}},
		RepoLinks:        svcLabelLinks{w.repo},
	})
	return w
}

func (w *svcLabelWorld) refs() map[string]LabelScopeRef {
	return map[string]LabelScopeRef{
		"global":     {Scope: model.LabelScopeGlobal},
		"namespace":  {Scope: model.LabelScopeNamespace, Namespace: "one"},
		"repository": {Scope: model.LabelScopeRepository, Namespace: "one", RepositoryID: w.repo},
		"project":    {Scope: model.LabelScopeProject, ProjectKey: "P1"},
	}
}

func svcIn(name string) LabelInput { return LabelInput{Name: name, Color: "#2563EB"} }

func TestLabelService_CreateAndList_EveryScope(t *testing.T) {
	w := newSvcLabelWorld()
	ctx := context.Background()
	for scope, ref := range w.refs() {
		v, err := w.svc.Create(ctx, w.admin, ref, svcIn(scope))
		if err != nil {
			t.Fatalf("create %s: %v", scope, err)
		}
		if v.Label.Scope != scope || v.Label.Color != "#2563eb" || !v.CanManage || *v.Label.CreatedBy != w.admin.UserID {
			t.Errorf("create %s: %+v", scope, v)
		}
	}
	for scope, ref := range w.refs() {
		views, err := w.svc.List(ctx, w.admin, ref)
		if err != nil {
			t.Fatalf("list %s: %v", scope, err)
		}
		want := map[string]int{"global": 1, "namespace": 2, "repository": 3, "project": 4}[scope]
		if len(views) != want {
			t.Errorf("list %s: %d labels, want %d", scope, len(views), want)
		}
	}
	ref := w.refs()["project"]
	ref.ItemNumber = 1
	views, err := w.svc.List(ctx, w.projAdmin, ref)
	if err != nil || len(views) != 4 {
		t.Errorf("list for an item linked to R1: %d labels, %v; want all 4", len(views), err)
	}
	ref.ItemNumber = 2
	if _, err := w.svc.List(ctx, w.projAdmin, ref); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown item: %v, want not found", err)
	}
}

func TestLabelService_Permissions(t *testing.T) {
	w := newSvcLabelWorld()
	ctx := context.Background()
	refs := w.refs()
	cases := []struct {
		name string
		who  *model.AuthInfo
		ref  LabelScopeRef
		want error
	}{
		{"member on a project", w.member, refs["project"], model.ErrForbidden},
		{"outsider on a project", w.o, refs["project"], model.ErrNotFound},
		{"namespace admin on global", w.nsAdmin, refs["global"], model.ErrForbidden},
		{"project member on a namespace", w.member, refs["namespace"], model.ErrForbidden},
		{"outsider on a repository", w.o, refs["repository"], model.ErrNotFound},
		{"unknown namespace", w.admin, LabelScopeRef{Scope: model.LabelScopeNamespace, Namespace: "x"}, model.ErrNotFound},
		{"unknown project", w.admin, LabelScopeRef{Scope: model.LabelScopeProject, ProjectKey: "X"}, model.ErrNotFound},
		{"unknown repository", w.admin, LabelScopeRef{Scope: model.LabelScopeRepository, Namespace: "one", RepositoryID: uuid.New()}, model.ErrNotFound},
		{"unknown scope", w.admin, LabelScopeRef{Scope: "galaxy"}, model.ErrValidation},
	}
	for _, tc := range cases {
		if _, err := w.svc.Create(ctx, tc.who, tc.ref, svcIn("x")); !errors.Is(err, tc.want) {
			t.Errorf("%s: create err = %v, want %v", tc.name, err, tc.want)
		}
	}
	if _, err := w.svc.List(ctx, w.member, refs["project"]); err != nil {
		t.Errorf("a member lists the project: %v", err)
	}
	if _, err := w.svc.List(ctx, w.member, refs["global"]); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("a member lists the global labels: %v, want forbidden", err)
	}
	// A repository outside the namespace in the URL reveals nothing.
	other := &model.SourceRepo{ID: uuid.New(), NamespaceID: uuid.New()}
	w.svc.repos = svcLabelRepos{other}
	if _, err := w.svc.List(ctx, w.admin, LabelScopeRef{Scope: model.LabelScopeRepository, Namespace: "one", RepositoryID: other.ID}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("repository of another namespace: %v, want not found", err)
	}
}

func TestLabelService_Create_Rules(t *testing.T) {
	w := newSvcLabelWorld()
	ctx := context.Background()
	refs := w.refs()
	if _, err := w.svc.Create(ctx, w.admin, refs["namespace"], svcIn("Bug")); err != nil {
		t.Fatal(err)
	}
	_, err := w.svc.Create(ctx, w.admin, refs["project"], svcIn("bug"))
	if key, _ := model.ErrorKey(err); key != "label_name_taken_namespace" || !errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("clash: %v", err)
	}
	for in, key := range map[LabelInput]string{
		{Name: "", Color: "#2563eb"}: "label_name_required",
		{Name: "x", Color: "blue"}:   "label_color_invalid",
		{Name: "x", Color: "#2563eb", Description: strings.Repeat("d", 501)}: "label_description_too_long",
	} {
		if _, err := w.svc.Create(ctx, w.admin, refs["global"], in); !errors.Is(err, model.ErrValidation) {
			t.Errorf("%+v: %v", in, err)
		} else if got, _ := model.ErrorKey(err); got != key {
			t.Errorf("%+v: key %q, want %q", in, got, key)
		}
	}
	// A peer lookup that sees nothing, then a unique name that refuses.
	w.store.insertEr = model.ErrAlreadyExists
	_, err = w.svc.Create(ctx, w.admin, refs["project"], svcIn("fresh"))
	if key, params := model.ErrorKey(err); key != "label_name_taken_project" || params["name"] != "fresh" {
		t.Errorf("unique backstop: %v %v", key, params)
	}
	w.store.insertEr = errors.New("disk full")
	if _, err := w.svc.Create(ctx, w.admin, refs["project"], svcIn("fresh")); err == nil || errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("a store failure: %v", err)
	}
}

func TestLabelService_UpdateAndDelete(t *testing.T) {
	w := newSvcLabelWorld()
	ctx := context.Background()
	refs := w.refs()
	v, err := w.svc.Create(ctx, w.projAdmin, refs["project"], svcIn("bug"))
	if err != nil {
		t.Fatal(err)
	}
	id := v.Label.ID
	taken, err := w.svc.Create(ctx, w.nsAdmin, refs["namespace"], svcIn("taken"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(s string) *string { return &s }

	if _, err := w.svc.Update(ctx, w.projAdmin, id, LabelPatch{Name: str("TAKEN")}); !errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("rename onto a namespace label: %v", err)
	}
	if _, err := w.svc.Update(ctx, w.projAdmin, taken.Label.ID, LabelPatch{Color: str("#000000")}); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("project admin editing a namespace label: %v", err)
	}
	if _, err := w.svc.Update(ctx, w.o, id, LabelPatch{}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("outsider: %v", err)
	}
	for _, p := range []LabelPatch{{Name: str(" ")}, {Color: str("x")}, {Description: str(strings.Repeat("d", 501))}} {
		if _, err := w.svc.Update(ctx, w.projAdmin, id, p); !errors.Is(err, model.ErrValidation) {
			t.Errorf("patch %+v: %v", p, err)
		}
	}
	w.store.refs[id] = []model.ItemRef{{ID: w.item, ProjectID: w.project}}
	got, err := w.svc.Update(ctx, w.projAdmin, id, LabelPatch{Name: str("Bug"), Color: str("#DC2626"), Description: str(" d ")})
	if err != nil || got.Label.Name != "Bug" || got.Label.Color != "#dc2626" || got.Label.Description != "d" {
		t.Errorf("update: %+v, %v", got, err)
	}
	w.store.insertEr = model.ErrNotFound // the label vanished before the write
	if _, err := w.svc.Update(ctx, w.projAdmin, id, LabelPatch{Color: str("#000000")}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("update of a vanished label: %v", err)
	}
	w.store.insertEr = nil

	if err := w.svc.Delete(ctx, w.member, id); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("member deleting: %v", err)
	}
	if err := w.svc.Delete(ctx, w.projAdmin, id); err != nil {
		t.Errorf("delete: %v", err)
	}
	if err := w.svc.Delete(ctx, w.projAdmin, id); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
}

func TestLabelService_StoreAndLookupFailures(t *testing.T) {
	boom := errors.New("connection reset")
	ctx := context.Background()
	id := uuid.New()
	str := func(s string) *string { return &s }

	t.Run("store", func(t *testing.T) {
		w := newSvcLabelWorld()
		w.store.err = boom
		refs := w.refs()
		item := refs["project"]
		item.ItemNumber = 1
		calls := map[string]func() error{
			"list namespace": func() error { _, err := w.svc.List(ctx, w.admin, refs["namespace"]); return err },
			"list project":   func() error { _, err := w.svc.List(ctx, w.admin, refs["project"]); return err },
			"list item":      func() error { _, err := w.svc.List(ctx, w.admin, item); return err },
			"create":         func() error { _, err := w.svc.Create(ctx, w.admin, refs["global"], svcIn("x")); return err },
			"update":         func() error { _, err := w.svc.Update(ctx, w.admin, id, LabelPatch{}); return err },
			"delete":         func() error { return w.svc.Delete(ctx, w.admin, id) },
		}
		for name, call := range calls {
			if err := call(); !errors.Is(err, boom) {
				t.Errorf("%s: %v, want the store's error wrapped", name, err)
			}
		}
	})
	t.Run("store after the load", func(t *testing.T) {
		w := newSvcLabelWorld()
		v, _ := w.svc.Create(ctx, w.admin, w.refs()["global"], svcIn("x"))
		w.svc.store = &failAfterGet{svcLabelStore: w.store, err: boom}
		if _, err := w.svc.Update(ctx, w.admin, v.Label.ID, LabelPatch{Name: str("y")}); !errors.Is(err, boom) {
			t.Errorf("rename: %v", err)
		}
		if err := w.svc.Delete(ctx, w.admin, v.Label.ID); !errors.Is(err, boom) {
			t.Errorf("delete: %v", err)
		}
	})
	t.Run("membership", func(t *testing.T) {
		w := newSvcLabelWorld()
		w.svc.namespaceMembers = svcLabelMembers{err: boom}
		w.svc.projectMembers = svcLabelMembers{err: boom}
		for name, ref := range w.refs() {
			if name == "global" {
				continue
			}
			if _, err := w.svc.List(ctx, w.member, ref); !errors.Is(err, boom) {
				t.Errorf("%s: %v, want the lookup's error", name, err)
			}
		}
	})
	t.Run("item", func(t *testing.T) {
		w := newSvcLabelWorld()
		w.svc.items = svcLabelItems{err: boom}
		ref := w.refs()["project"]
		ref.ItemNumber = 1
		if _, err := w.svc.List(ctx, w.admin, ref); !errors.Is(err, boom) {
			t.Errorf("item lookup: %v", err)
		}
	})
}

// failAfterGet is a store whose reads work and whose writes fail.
type failAfterGet struct {
	*svcLabelStore
	err error
}

func (f *failAfterGet) WithRuleLock(context.Context, func(model.LabelTx) error) error { return f.err }
func (f *failAfterGet) Delete(context.Context, uuid.UUID) ([]model.ItemRef, error) {
	return nil, f.err
}

func TestLabelAccess_Check_Shapes(t *testing.T) {
	w := newSvcLabelWorld()
	acc := w.svc.access(context.Background(), w.member)
	for name, l := range map[string]model.Label{
		"namespace without id":  {Scope: model.LabelScopeNamespace},
		"repository without id": {Scope: model.LabelScopeRepository},
		"project without id":    {Scope: model.LabelScopeProject},
	} {
		if err := acc.check(l, false); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("%s: %v, want not found", name, err)
		}
	}
	if err := acc.check(model.Label{Scope: "galaxy"}, false); !errors.Is(err, model.ErrValidation) {
		t.Errorf("unknown scope: %v", err)
	}
	if ok, err := acc.canManage(model.Label{Scope: "galaxy"}); ok || !errors.Is(err, model.ErrValidation) {
		t.Errorf("canManage on an unknown scope: %v, %v", ok, err)
	}
	// The second lookup of one owner comes from the cache.
	l := model.Label{Scope: model.LabelScopeProject, ProjectID: &w.project}
	w.svc.projectMembers = svcLabelMembers{err: errors.New("must not be asked again")}
	acc.proj[w.project] = model.ProjectRoleMember
	if err := acc.check(l, false); err != nil {
		t.Errorf("cached role: %v", err)
	}
}

type svcLabelPublisher struct{ subjects []string }

func (p *svcLabelPublisher) Publish(subject string, _ any) error {
	p.subjects = append(p.subjects, subject)
	return nil
}

func TestLabelService_ReindexesItemsOnlyWhenSearchIsOn(t *testing.T) {
	for _, on := range []bool{false, true} {
		w := newSvcLabelWorld()
		pub := &svcLabelPublisher{}
		w.svc.SetPublisher(pub)
		value := "false"
		if on {
			value = "true"
		}
		w.svc.SetEmbedCache(NewFeatureFlagCache("flag", time.Minute, &mockFlagSettings{
			settings: map[string]*model.SystemSetting{"flag": {Key: "flag", Value: []byte(value)}},
		}))
		ctx := context.Background()
		v, err := w.svc.Create(ctx, w.admin, w.refs()["global"], svcIn("x"))
		if err != nil {
			t.Fatal(err)
		}
		w.store.refs[v.Label.ID] = []model.ItemRef{{ID: w.item, ProjectID: w.project}}
		name := "y"
		if _, err := w.svc.Update(ctx, w.admin, v.Label.ID, LabelPatch{Name: &name}); err != nil {
			t.Fatal(err)
		}
		if err := w.svc.Delete(ctx, w.admin, v.Label.ID); err != nil {
			t.Fatal(err)
		}
		want := 0
		if on {
			want = 2 // the rename and the delete
		}
		if len(pub.subjects) != want {
			t.Errorf("search on = %v: published %v, want %d", on, pub.subjects, want)
		}
		for _, s := range pub.subjects {
			if s != "embed.index" {
				t.Errorf("published %q, want only embed.index", s)
			}
		}
	}
}
