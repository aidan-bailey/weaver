package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// --- fakes ---

type fakeSkillRepo struct {
	skills   map[uuid.UUID]*model.AssistantSkill
	versions map[uuid.UUID][]model.AssistantSkillVersion
}

func newFakeSkillRepo() *fakeSkillRepo {
	return &fakeSkillRepo{
		skills:   map[uuid.UUID]*model.AssistantSkill{},
		versions: map[uuid.UUID][]model.AssistantSkillVersion{},
	}
}

func sameScopeID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// taken reports whether a live skill other than except holds name in the scope.
func (f *fakeSkillRepo) taken(scope string, scopeID *uuid.UUID, name string, except uuid.UUID) bool {
	for _, s := range f.skills {
		if s.ID != except && s.DeletedAt == nil && s.Scope == scope && sameScopeID(s.ScopeID, scopeID) && s.Name == name {
			return true
		}
	}
	return false
}

func (f *fakeSkillRepo) ListByScope(_ context.Context, scope string, scopeID *uuid.UUID) ([]model.AssistantSkill, error) {
	out := []model.AssistantSkill{}
	for _, s := range f.skills {
		if s.DeletedAt == nil && s.Scope == scope && sameScopeID(s.ScopeID, scopeID) {
			out = append(out, *s)
		}
	}
	return out, nil
}

func (f *fakeSkillRepo) ListForContext(context.Context, *uuid.UUID, *uuid.UUID, uuid.UUID) ([]model.AssistantSkill, error) {
	return nil, nil
}

func (f *fakeSkillRepo) GetByID(_ context.Context, id uuid.UUID, includeDeleted bool) (*model.AssistantSkill, error) {
	s, ok := f.skills[id]
	if !ok || (s.DeletedAt != nil && !includeDeleted) {
		return nil, model.ErrNotFound
	}
	c := *s
	return &c, nil
}

func (f *fakeSkillRepo) addVersion(s *model.AssistantSkill, restoredFrom *int, by uuid.UUID) {
	f.versions[s.ID] = append(f.versions[s.ID], model.AssistantSkillVersion{
		ID: uuid.New(), SkillID: s.ID, Version: s.Version, Name: s.Name, Description: s.Description,
		Body: s.Body, RestoredFrom: restoredFrom, EditedBy: &by, EditedAt: time.Now().UTC(),
	})
}

func (f *fakeSkillRepo) Create(_ context.Context, s *model.AssistantSkill) error {
	if f.taken(s.Scope, s.ScopeID, s.Name, uuid.Nil) {
		return model.ErrAlreadyExists
	}
	s.ID, s.Version = uuid.New(), 1
	c := *s
	f.skills[s.ID] = &c
	f.addVersion(&c, nil, *s.CreatedBy)
	return nil
}

func (f *fakeSkillRepo) Update(_ context.Context, w model.AssistantSkillWrite) (*model.AssistantSkill, bool, error) {
	cur, ok := f.skills[w.SkillID]
	if !ok || cur.DeletedAt != nil {
		return nil, false, model.ErrNotFound
	}
	next, changed := w.Apply(*cur)
	if !changed {
		c := *cur
		return &c, false, nil
	}
	if f.taken(next.Scope, next.ScopeID, next.Name, next.ID) {
		return nil, false, model.ErrAlreadyExists
	}
	next.Version++
	*cur = next
	f.addVersion(cur, w.RestoredFrom, w.EditedBy)
	c := *cur
	return &c, true, nil
}

func (f *fakeSkillRepo) SoftDelete(_ context.Context, id, _ uuid.UUID) error {
	s, ok := f.skills[id]
	if !ok || s.DeletedAt != nil {
		return model.ErrNotFound
	}
	now := time.Now().UTC()
	s.DeletedAt = &now
	return nil
}

func (f *fakeSkillRepo) ListVersions(_ context.Context, id uuid.UUID) ([]model.AssistantSkillVersion, error) {
	vs := f.versions[id]
	out := make([]model.AssistantSkillVersion, 0, len(vs))
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		v.Body = ""
		out = append(out, v)
	}
	return out, nil
}

func (f *fakeSkillRepo) GetVersion(_ context.Context, id uuid.UUID, version int) (*model.AssistantSkillVersion, error) {
	for _, v := range f.versions[id] {
		if v.Version == version {
			c := v
			return &c, nil
		}
	}
	return nil, model.ErrNotFound
}

type fakeSkillNamespaces struct {
	byID map[uuid.UUID]*model.Namespace
}

func (f *fakeSkillNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	for _, n := range f.byID {
		if n.Slug == slug {
			return n, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *fakeSkillNamespaces) GetByID(_ context.Context, id uuid.UUID) (*model.Namespace, error) {
	if n, ok := f.byID[id]; ok {
		return n, nil
	}
	return nil, model.ErrNotFound
}

type fakeSkillNamespaceMembers struct{ roles map[[2]uuid.UUID]string }

func (f *fakeSkillNamespaceMembers) GetByNamespaceAndUser(_ context.Context, ns, user uuid.UUID) (*model.NamespaceMember, error) {
	role, ok := f.roles[[2]uuid.UUID{ns, user}]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.NamespaceMember{NamespaceID: ns, UserID: user, Role: role}, nil
}

type fakeSkillProjects struct{ byID map[uuid.UUID]*model.Project }

func (f *fakeSkillProjects) GetByKey(_ context.Context, key string) (*model.Project, error) {
	for _, p := range f.byID {
		if p.Key == key {
			return p, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *fakeSkillProjects) GetByID(_ context.Context, id uuid.UUID) (*model.Project, error) {
	if p, ok := f.byID[id]; ok {
		return p, nil
	}
	return nil, model.ErrNotFound
}

type fakeSkillProjectMembers struct{ roles map[[2]uuid.UUID]string }

func (f *fakeSkillProjectMembers) GetByProjectAndUser(_ context.Context, project, user uuid.UUID) (*model.ProjectMember, error) {
	role, ok := f.roles[[2]uuid.UUID{project, user}]
	if !ok {
		return nil, model.ErrNotFound
	}
	return &model.ProjectMember{ProjectID: project, UserID: user, Role: role}, nil
}

// --- harness ---

type skillHarness struct {
	svc     *AssistantSkillService
	repo    *fakeSkillRepo
	nsMem   *fakeSkillNamespaceMembers
	projMem *fakeSkillProjectMembers

	ns      *model.Namespace
	projA   *model.Project
	projB   *model.Project
	admin   *model.AuthInfo
	regular *model.AuthInfo
	other   *model.AuthInfo
}

func newSkillHarness() *skillHarness {
	ns := &model.Namespace{ID: uuid.New(), Slug: "acme"}
	nsID := ns.ID
	projA := &model.Project{ID: uuid.New(), Key: "AAA", NamespaceID: &nsID}
	projB := &model.Project{ID: uuid.New(), Key: "BBB", NamespaceID: &nsID}
	repo := newFakeSkillRepo()
	nsMem := &fakeSkillNamespaceMembers{roles: map[[2]uuid.UUID]string{}}
	projMem := &fakeSkillProjectMembers{roles: map[[2]uuid.UUID]string{}}
	return &skillHarness{
		svc: NewAssistantSkillService(AssistantSkillDeps{
			Repo:             repo,
			Namespaces:       &fakeSkillNamespaces{byID: map[uuid.UUID]*model.Namespace{ns.ID: ns}},
			NamespaceMembers: nsMem,
			Projects:         &fakeSkillProjects{byID: map[uuid.UUID]*model.Project{projA.ID: projA, projB.ID: projB}},
			ProjectMembers:   projMem,
		}),
		repo: repo, nsMem: nsMem, projMem: projMem, ns: ns, projA: projA, projB: projB,
		admin:   &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin},
		regular: &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
		other:   &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
	}
}

func (h *skillHarness) nsRef() AssistantSkillScopeRef {
	return AssistantSkillScopeRef{Scope: model.AssistantSkillScopeNamespace, Namespace: h.ns.Slug}
}

func projRef(p *model.Project) AssistantSkillScopeRef {
	return AssistantSkillScopeRef{Scope: model.AssistantSkillScopeProject, ProjectKey: p.Key}
}

var (
	globalRef   = AssistantSkillScopeRef{Scope: model.AssistantSkillScopeGlobal}
	personalRef = AssistantSkillScopeRef{Scope: model.AssistantSkillScopeUser}
)

func skillInput(name string) AssistantSkillInput {
	return AssistantSkillInput{Name: name, Description: "Does " + name, Body: "Body of " + name}
}

func requireSkillKey(t *testing.T, err error, key string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error key %q, got nil", key)
	}
	got, _ := model.ErrorKey(err)
	if got != key {
		t.Fatalf("error key = %q (%v), want %q", got, err, key)
	}
}

func mustCreateSkill(t *testing.T, h *skillHarness, info *model.AuthInfo, ref AssistantSkillScopeRef, name string) *AssistantSkillView {
	t.Helper()
	v, err := h.svc.Create(context.Background(), info, ref, skillInput(name))
	if err != nil {
		t.Fatalf("Create %s: %v", name, err)
	}
	return v
}

// --- tests ---

func TestValidateAssistantSkill(t *testing.T) {
	tests := []struct {
		name, desc, body string
		wantKey          string
		wantParams       map[string]string
	}{
		{name: "New-Item", desc: "d", body: "b", wantKey: "assistant_skill_name_invalid"},
		{name: "-x", desc: "d", body: "b", wantKey: "assistant_skill_name_invalid"},
		{name: strings.Repeat("a", 65), desc: "d", body: "b", wantKey: "assistant_skill_name_invalid"},
		{name: "", desc: "d", body: "b", wantKey: "assistant_skill_name_invalid"},
		{name: strings.Repeat("a", 64), desc: "d", body: "b"},
		{name: "me", desc: "d", body: "b", wantKey: "assistant_skill_name_reserved"},
		{name: "meeting-notes", desc: "d", body: "b"},
		{name: "x", desc: strings.Repeat("é", 201), body: "b", wantKey: "assistant_skill_description_invalid"},
		{name: "x", desc: strings.Repeat("é", 200), body: "b"},
		{name: "x", desc: "two\nlines", body: "b", wantKey: "assistant_skill_description_invalid"},
		{name: "x", desc: "", body: "b", wantKey: "assistant_skill_description_invalid"},
		{name: "x", desc: "   ", body: "b", wantKey: "assistant_skill_description_invalid"},
		{name: "x", desc: " \t ", body: "b", wantKey: "assistant_skill_description_invalid"},
		{name: "x", desc: "d", body: "  \n", wantKey: "assistant_skill_body_required"},
		{name: "x", desc: "d", body: strings.Repeat("a", 16385), wantKey: "assistant_skill_body_too_long", wantParams: map[string]string{"max": "16384"}},
		{name: "x", desc: "d", body: strings.Repeat("a", 16384)},
	}
	for _, tt := range tests {
		err := validateAssistantSkill(&tt.name, &tt.desc, &tt.body)
		if tt.wantKey == "" {
			if err != nil {
				t.Errorf("(%.20q, %.20q): unexpected error %v", tt.name, tt.desc, err)
			}
			continue
		}
		key, params := model.ErrorKey(err)
		if key != tt.wantKey {
			t.Errorf("(%.20q, %.20q, len %d): key = %q, want %q", tt.name, tt.desc, len(tt.body), key, tt.wantKey)
		}
		if !errors.Is(err, model.ErrValidation) {
			t.Errorf("%s: not a validation error", tt.wantKey)
		}
		for k, v := range tt.wantParams {
			if params[k] != v {
				t.Errorf("%s: param %s = %q, want %q", tt.wantKey, k, params[k], v)
			}
		}
	}

	// Only non-nil fields are checked.
	if err := validateAssistantSkill(nil, nil, nil); err != nil {
		t.Errorf("all nil: %v", err)
	}
	bad := "Bad"
	if err := validateAssistantSkill(&bad, nil, nil); err == nil {
		t.Error("name alone not checked")
	}
	// Order: name before description before body.
	empty := ""
	if key, _ := model.ErrorKey(validateAssistantSkill(&bad, &empty, &empty)); key != "assistant_skill_name_invalid" {
		t.Errorf("order: got %q", key)
	}
	if key, _ := model.ErrorKey(validateAssistantSkill(nil, &empty, &empty)); key != "assistant_skill_description_invalid" {
		t.Errorf("order: got %q", key)
	}
}

func TestAssistantSkill_GlobalManage_AdminOnly(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()

	if _, err := h.svc.Create(ctx, h.regular, globalRef, skillInput("g")); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin create: err = %v, want ErrForbidden", err)
	}
	if _, err := h.svc.List(ctx, h.regular, globalRef); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("non-admin list: err = %v, want ErrForbidden", err)
	}
	v, err := h.svc.Create(ctx, h.admin, globalRef, skillInput("g"))
	if err != nil {
		t.Fatalf("admin create: %v", err)
	}
	if v.Skill.Version != 1 || v.Skill.ScopeID != nil || v.Namespace != "" || v.ProjectKey != "" {
		t.Errorf("view = %+v", v)
	}
	vs := h.repo.versions[v.Skill.ID]
	if len(vs) != 1 || vs[0].Version != 1 || vs[0].EditedBy == nil || *vs[0].EditedBy != h.admin.UserID {
		t.Errorf("versions = %+v, want v1 edited by the admin", vs)
	}
	got, err := h.svc.List(ctx, h.admin, globalRef)
	if err != nil || len(got) != 1 {
		t.Fatalf("admin list = %v, %v", got, err)
	}
}

func TestAssistantSkill_NamespaceManage_Roles(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	owner, adm, member, stranger := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	h.nsMem.roles[[2]uuid.UUID{h.ns.ID, owner}] = model.NamespaceRoleOwner
	h.nsMem.roles[[2]uuid.UUID{h.ns.ID, adm}] = model.NamespaceRoleAdmin
	h.nsMem.roles[[2]uuid.UUID{h.ns.ID, member}] = model.NamespaceRoleMember
	info := func(id uuid.UUID) *model.AuthInfo { return &model.AuthInfo{UserID: id, GlobalRole: model.RoleUser} }

	if _, err := h.svc.Create(ctx, info(owner), h.nsRef(), skillInput("o")); err != nil {
		t.Errorf("owner: %v", err)
	}
	if _, err := h.svc.Create(ctx, info(adm), h.nsRef(), skillInput("a")); err != nil {
		t.Errorf("admin: %v", err)
	}
	if _, err := h.svc.Create(ctx, info(member), h.nsRef(), skillInput("m")); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("member: err = %v, want ErrForbidden", err)
	}
	if _, err := h.svc.Create(ctx, info(stranger), h.nsRef(), skillInput("s")); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member: err = %v, want ErrNotFound", err)
	}
	if _, err := h.svc.Create(ctx, h.admin, h.nsRef(), skillInput("sys")); err != nil {
		t.Errorf("system admin: %v", err)
	}
	missing := AssistantSkillScopeRef{Scope: model.AssistantSkillScopeNamespace, Namespace: "nope"}
	if _, err := h.svc.Create(ctx, h.admin, missing, skillInput("x")); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("missing namespace: err = %v, want ErrNotFound", err)
	}
}

func TestAssistantSkill_ProjectManage_Roles(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	info := func(role string) *model.AuthInfo {
		u := uuid.New()
		if role != "" {
			h.projMem.roles[[2]uuid.UUID{h.projA.ID, u}] = role
		}
		return &model.AuthInfo{UserID: u, GlobalRole: model.RoleUser}
	}

	for _, role := range []string{model.ProjectRoleOwner, model.ProjectRoleAdmin} {
		if _, err := h.svc.Create(ctx, info(role), projRef(h.projA), skillInput("p-"+role)); err != nil {
			t.Errorf("%s: %v", role, err)
		}
	}
	for _, role := range []string{model.ProjectRoleMember, model.ProjectRoleViewer, model.ProjectRoleCustomer} {
		if _, err := h.svc.Create(ctx, info(role), projRef(h.projA), skillInput("p-"+role)); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: err = %v, want ErrForbidden", role, err)
		}
	}
	if _, err := h.svc.Create(ctx, info(""), projRef(h.projA), skillInput("p-none")); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("non-member: err = %v, want ErrNotFound", err)
	}

	// A namespace admin who is not in the project gets no project access.
	nsAdmin := uuid.New()
	h.nsMem.roles[[2]uuid.UUID{h.ns.ID, nsAdmin}] = model.NamespaceRoleAdmin
	if _, err := h.svc.Create(ctx, &model.AuthInfo{UserID: nsAdmin, GlobalRole: model.RoleUser}, projRef(h.projA), skillInput("p-ns")); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("namespace admin outside the project: err = %v, want ErrNotFound", err)
	}
	if _, err := h.svc.Create(ctx, h.admin, projRef(h.projA), skillInput("p-sys")); err != nil {
		t.Errorf("system admin: %v", err)
	}
}

func TestAssistantSkill_Personal_OwnerOnly(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	v := mustCreateSkill(t, h, h.regular, personalRef, "mine")
	if v.Skill.ScopeID == nil || *v.Skill.ScopeID != h.regular.UserID {
		t.Fatalf("scope_id = %v, want the owner's ID", v.Skill.ScopeID)
	}
	id := v.Skill.ID

	if _, err := h.svc.Get(ctx, h.regular, id); err != nil {
		t.Errorf("owner Get: %v", err)
	}
	if got, err := h.svc.List(ctx, h.regular, personalRef); err != nil || len(got) != 1 {
		t.Errorf("owner List = %v, %v", got, err)
	}
	if got, _ := h.svc.List(ctx, h.admin, personalRef); len(got) != 0 {
		t.Errorf("admin's personal list shows another user's skills: %v", got)
	}

	for who, caller := range map[string]*model.AuthInfo{"other user": h.other, "system admin": h.admin} {
		_, err := h.svc.Get(ctx, caller, id)
		requireSkillKey(t, err, "assistant_skill_not_found")
		_, err = h.svc.Update(ctx, caller, id, AssistantSkillPatch{Body: strp("x")})
		requireSkillKey(t, err, "assistant_skill_not_found")
		requireSkillKey(t, h.svc.Delete(ctx, caller, id), "assistant_skill_not_found")
		_, err = h.svc.ListVersions(ctx, caller, id)
		requireSkillKey(t, err, "assistant_skill_not_found")
		_, err = h.svc.GetVersion(ctx, caller, id, 1)
		requireSkillKey(t, err, "assistant_skill_not_found")
		_, err = h.svc.Restore(ctx, caller, id, 1)
		requireSkillKey(t, err, "assistant_skill_not_found")
		_ = who
	}
	if got, _ := h.repo.GetByID(ctx, id, false); got == nil || got.Body != "Body of mine" {
		t.Errorf("a denied caller changed the skill: %+v", got)
	}
}

func TestAssistantSkill_ByID_HiddenAs404(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	v := mustCreateSkill(t, h, h.admin, projRef(h.projA), "p")
	member := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	h.projMem.roles[[2]uuid.UUID{h.projA.ID, member.UserID}] = model.ProjectRoleMember

	_, err := h.svc.Get(ctx, member, v.Skill.ID)
	requireSkillKey(t, err, "assistant_skill_not_found")
	if errors.Is(err, model.ErrForbidden) {
		t.Error("Get answered ErrForbidden")
	}
	_, err = h.svc.Update(ctx, member, v.Skill.ID, AssistantSkillPatch{Body: strp("x")})
	requireSkillKey(t, err, "assistant_skill_not_found")
	requireSkillKey(t, h.svc.Delete(ctx, member, v.Skill.ID), "assistant_skill_not_found")

	// A missing ID answers the same.
	_, err = h.svc.Get(ctx, h.admin, uuid.New())
	requireSkillKey(t, err, "assistant_skill_not_found")
}

func TestAssistantSkill_EditWritesVersion(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	v := mustCreateSkill(t, h, h.admin, globalRef, "s")
	id := v.Skill.ID

	v2, err := h.svc.Update(ctx, h.admin, id, AssistantSkillPatch{Body: strp("new body")})
	if err != nil {
		t.Fatal(err)
	}
	if v2.Skill.Version != 2 || v2.Skill.Body != "new body" {
		t.Errorf("after edit: version %d body %q", v2.Skill.Version, v2.Skill.Body)
	}
	v3, err := h.svc.Update(ctx, h.admin, id, AssistantSkillPatch{Body: strp("new body"), Name: strp("s")})
	if err != nil {
		t.Fatal(err)
	}
	if v3.Skill.Version != 2 || len(h.repo.versions[id]) != 2 {
		t.Errorf("identical edit: version %d, %d rows; want 2, 2", v3.Skill.Version, len(h.repo.versions[id]))
	}

	// Validation of the given fields only.
	_, err = h.svc.Update(ctx, h.admin, id, AssistantSkillPatch{Name: strp("Bad Name")})
	requireSkillKey(t, err, "assistant_skill_name_invalid")
	_, err = h.svc.Update(ctx, h.admin, id, AssistantSkillPatch{Body: strp(" ")})
	requireSkillKey(t, err, "assistant_skill_body_required")
	if _, err = h.svc.Update(ctx, h.admin, id, AssistantSkillPatch{Description: strp("only the description")}); err != nil {
		t.Errorf("description-only patch: %v", err)
	}
}

func TestAssistantSkill_RestoreWritesNewVersion(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	v := mustCreateSkill(t, h, h.admin, globalRef, "s")
	id := v.Skill.ID
	if _, err := h.svc.Update(ctx, h.admin, id, AssistantSkillPatch{Body: strp("edited")}); err != nil {
		t.Fatal(err)
	}

	r, err := h.svc.Restore(ctx, h.admin, id, 1)
	if err != nil {
		t.Fatal(err)
	}
	if r.Skill.Version != 3 || r.Skill.Body != "Body of s" {
		t.Errorf("restore: version %d body %q", r.Skill.Version, r.Skill.Body)
	}
	v3, err := h.svc.GetVersion(ctx, h.admin, id, 3)
	if err != nil {
		t.Fatal(err)
	}
	if v3.RestoredFrom == nil || *v3.RestoredFrom != 1 || v3.Body != "Body of s" {
		t.Errorf("v3 = %+v, want restored_from 1 with the v1 body", v3)
	}

	same, err := h.svc.Restore(ctx, h.admin, id, 3)
	if err != nil {
		t.Fatal(err)
	}
	if same.Skill.Version != 3 || len(h.repo.versions[id]) != 3 {
		t.Errorf("restoring the current version: version %d, %d rows; want 3, 3", same.Skill.Version, len(h.repo.versions[id]))
	}
	_, err = h.svc.Restore(ctx, h.admin, id, 9)
	requireSkillKey(t, err, "assistant_skill_version_not_found")
	_, err = h.svc.GetVersion(ctx, h.admin, id, 9)
	requireSkillKey(t, err, "assistant_skill_version_not_found")
}

func TestAssistantSkill_NameTaken(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	a := mustCreateSkill(t, h, h.admin, projRef(h.projA), "dup")
	_ = a

	_, err := h.svc.Create(ctx, h.admin, projRef(h.projA), skillInput("dup"))
	requireSkillKey(t, err, "assistant_skill_name_taken")
	if !errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("name taken should wrap ErrAlreadyExists: %v", err)
	}
	if _, err := h.svc.Create(ctx, h.admin, projRef(h.projB), skillInput("dup")); err != nil {
		t.Errorf("same name in another project: %v", err)
	}

	other := mustCreateSkill(t, h, h.admin, projRef(h.projA), "other")
	_, err = h.svc.Update(ctx, h.admin, other.Skill.ID, AssistantSkillPatch{Name: strp("dup")})
	requireSkillKey(t, err, "assistant_skill_name_taken")
	if got, _ := h.repo.GetByID(ctx, other.Skill.ID, false); got.Name != "other" || got.Version != 1 {
		t.Errorf("a failed rename changed the skill: %+v", got)
	}

	// Rename v2, then take the old name with another skill: restoring v1 clashes.
	if _, err := h.svc.Update(ctx, h.admin, other.Skill.ID, AssistantSkillPatch{Name: strp("renamed")}); err != nil {
		t.Fatal(err)
	}
	mustCreateSkill(t, h, h.admin, projRef(h.projA), "other")
	_, err = h.svc.Restore(ctx, h.admin, other.Skill.ID, 1)
	requireSkillKey(t, err, "assistant_skill_name_taken")
	if got, _ := h.repo.GetByID(ctx, other.Skill.ID, false); got.Name != "renamed" || got.Version != 2 {
		t.Errorf("a failed restore changed the skill: %+v", got)
	}
}

func TestAssistantSkill_DeleteKeepsHistory(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	v := mustCreateSkill(t, h, h.admin, globalRef, "s")
	id := v.Skill.ID
	if _, err := h.svc.Update(ctx, h.admin, id, AssistantSkillPatch{Body: strp("two")}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.Delete(ctx, h.admin, id); err != nil {
		t.Fatal(err)
	}

	_, err := h.svc.Get(ctx, h.admin, id)
	requireSkillKey(t, err, "assistant_skill_not_found")
	requireSkillKey(t, h.svc.Delete(ctx, h.admin, id), "assistant_skill_not_found")
	_, err = h.svc.Update(ctx, h.admin, id, AssistantSkillPatch{Body: strp("x")})
	requireSkillKey(t, err, "assistant_skill_not_found")
	_, err = h.svc.Restore(ctx, h.admin, id, 1)
	requireSkillKey(t, err, "assistant_skill_not_found")

	vs, err := h.svc.ListVersions(ctx, h.admin, id)
	if err != nil || len(vs) != 2 {
		t.Fatalf("ListVersions = %v, %v; want 2 versions", vs, err)
	}
	v1, err := h.svc.GetVersion(ctx, h.admin, id, 1)
	if err != nil || v1.Body != "Body of s" {
		t.Fatalf("GetVersion(1) = %+v, %v", v1, err)
	}
	// A non-admin still cannot read the deleted skill's history.
	_, err = h.svc.ListVersions(ctx, h.regular, id)
	requireSkillKey(t, err, "assistant_skill_not_found")

	if _, err := h.svc.Create(ctx, h.admin, globalRef, skillInput("s")); err != nil {
		t.Errorf("recreating the deleted name: %v", err)
	}
}

func TestAssistantSkill_ViewLabels(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	p := mustCreateSkill(t, h, h.admin, projRef(h.projA), "p")
	n := mustCreateSkill(t, h, h.admin, h.nsRef(), "n")

	got, err := h.svc.Get(ctx, h.admin, p.Skill.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Namespace != "acme" || got.ProjectKey != "AAA" {
		t.Errorf("project skill labels = %q / %q, want acme / AAA", got.Namespace, got.ProjectKey)
	}
	got, err = h.svc.Get(ctx, h.admin, n.Skill.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Namespace != "acme" || got.ProjectKey != "" {
		t.Errorf("namespace skill labels = %q / %q, want acme / empty", got.Namespace, got.ProjectKey)
	}
	list, err := h.svc.List(ctx, h.admin, projRef(h.projA))
	if err != nil || len(list) != 1 || list[0].ProjectKey != "AAA" || list[0].Namespace != "acme" {
		t.Errorf("List labels = %+v, %v", list, err)
	}
}
