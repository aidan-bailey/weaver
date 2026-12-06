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

	contextCalls      [][2]*uuid.UUID // (namespaceID, projectID) of each ListForContext
	listForContextErr error
	getErr            error // when set, GetByID fails with it
	softDeleteErr     error // when set, SoftDelete fails with it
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

// ListForContext mirrors the real query: live global rows, plus live rows of
// the namespace, project and user when given.
func (f *fakeSkillRepo) ListForContext(_ context.Context, namespaceID, projectID *uuid.UUID, userID uuid.UUID) ([]model.AssistantSkill, error) {
	f.contextCalls = append(f.contextCalls, [2]*uuid.UUID{namespaceID, projectID})
	if f.listForContextErr != nil {
		return nil, f.listForContextErr
	}
	out := []model.AssistantSkill{}
	for _, s := range f.skills {
		if s.DeletedAt != nil {
			continue
		}
		switch {
		case s.Scope == model.AssistantSkillScopeGlobal,
			s.Scope == model.AssistantSkillScopeNamespace && namespaceID != nil && sameScopeID(s.ScopeID, namespaceID),
			s.Scope == model.AssistantSkillScopeProject && projectID != nil && sameScopeID(s.ScopeID, projectID),
			s.Scope == model.AssistantSkillScopeUser && *s.ScopeID == userID:
			out = append(out, *s)
		}
	}
	return out, nil
}

func (f *fakeSkillRepo) GetByID(_ context.Context, id uuid.UUID, includeDeleted bool) (*model.AssistantSkill, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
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
	if f.softDeleteErr != nil {
		return f.softDeleteErr
	}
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

// GetByKey honours the namespace in ctx the way the real repository does.
func (f *fakeSkillProjects) GetByKey(ctx context.Context, key string) (*model.Project, error) {
	nsID := model.NamespaceIDFromContext(ctx)
	for _, p := range f.byID {
		if p.Key == key && (nsID == uuid.Nil || (p.NamespaceID != nil && *p.NamespaceID == nsID)) {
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
	ns2     *model.Namespace // a second namespace, "beta", holding project BETA
	projC   *model.Project
	admin   *model.AuthInfo
	regular *model.AuthInfo
	other   *model.AuthInfo
}

func newSkillHarness() *skillHarness {
	ns := &model.Namespace{ID: uuid.New(), Slug: "acme"}
	nsID := ns.ID
	projA := &model.Project{ID: uuid.New(), Key: "AAA", NamespaceID: &nsID}
	projB := &model.Project{ID: uuid.New(), Key: "BBB", NamespaceID: &nsID}
	ns2 := &model.Namespace{ID: uuid.New(), Slug: "beta"}
	ns2ID := ns2.ID
	projC := &model.Project{ID: uuid.New(), Key: "BETA", NamespaceID: &ns2ID}
	repo := newFakeSkillRepo()
	nsMem := &fakeSkillNamespaceMembers{roles: map[[2]uuid.UUID]string{}}
	projMem := &fakeSkillProjectMembers{roles: map[[2]uuid.UUID]string{}}
	return &skillHarness{
		svc: NewAssistantSkillService(AssistantSkillDeps{
			Repo:             repo,
			Namespaces:       &fakeSkillNamespaces{byID: map[uuid.UUID]*model.Namespace{ns.ID: ns, ns2.ID: ns2}},
			NamespaceMembers: nsMem,
			Projects:         &fakeSkillProjects{byID: map[uuid.UUID]*model.Project{projA.ID: projA, projB.ID: projB, projC.ID: projC}},
			ProjectMembers:   projMem,
		}),
		repo: repo, nsMem: nsMem, projMem: projMem, ns: ns, projA: projA, projB: projB, ns2: ns2, projC: projC,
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
		t.Run(who, func(t *testing.T) {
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
		})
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

func TestAssistantSkill_DeletedPersonal_HistoryHidden(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	id := mustCreateSkill(t, h, h.regular, personalRef, "mine").Skill.ID
	if err := h.svc.Delete(ctx, h.regular, id); err != nil {
		t.Fatal(err)
	}
	// The owner still reads the history of a deleted skill.
	if vs, err := h.svc.ListVersions(ctx, h.regular, id); err != nil || len(vs) != 1 {
		t.Fatalf("owner ListVersions = %v, %v", vs, err)
	}
	for who, caller := range map[string]*model.AuthInfo{"other user": h.other, "system admin": h.admin} {
		t.Run(who, func(t *testing.T) {
			_, err := h.svc.ListVersions(ctx, caller, id)
			requireSkillKey(t, err, "assistant_skill_not_found")
			_, err = h.svc.GetVersion(ctx, caller, id, 1)
			requireSkillKey(t, err, "assistant_skill_not_found")
		})
	}
}

func TestAssistantSkill_Delete_RepoFailures(t *testing.T) {
	boom := errors.New("db down")

	t.Run("soft delete finds no row", func(t *testing.T) {
		h := newSkillHarness()
		id := mustCreateSkill(t, h, h.admin, globalRef, "s").Skill.ID
		h.repo.softDeleteErr = model.ErrNotFound
		requireSkillKey(t, h.svc.Delete(context.Background(), h.admin, id), "assistant_skill_not_found")
	})
	t.Run("soft delete fails", func(t *testing.T) {
		h := newSkillHarness()
		id := mustCreateSkill(t, h, h.admin, globalRef, "s").Skill.ID
		h.repo.softDeleteErr = boom
		err := h.svc.Delete(context.Background(), h.admin, id)
		if !errors.Is(err, boom) || errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want the failure wrapped, not a 404", err)
		}
		if key, _ := model.ErrorKey(err); key != "" {
			t.Errorf("error key %q, want none", key)
		}
	})
	t.Run("lookup fails", func(t *testing.T) {
		h := newSkillHarness()
		id := mustCreateSkill(t, h, h.admin, globalRef, "s").Skill.ID
		h.repo.getErr = boom
		err := h.svc.Delete(context.Background(), h.admin, id)
		if !errors.Is(err, boom) || errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want the failure passed through, not hidden as 404", err)
		}
	})
}

func TestMapAssistantSkillWriteError(t *testing.T) {
	boom := errors.New("db down")
	tests := []struct {
		name    string
		err     error
		wantKey string
		wantIs  error
	}{
		{name: "name clash", err: model.ErrAlreadyExists, wantKey: "assistant_skill_name_taken", wantIs: model.ErrAlreadyExists},
		{name: "deleted mid-request", err: model.ErrNotFound, wantKey: "assistant_skill_not_found", wantIs: model.ErrNotFound},
		{name: "anything else", err: boom, wantIs: boom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := mapAssistantSkillWriteError(tt.err, "writing")
			if key, _ := model.ErrorKey(got); key != tt.wantKey {
				t.Errorf("key = %q, want %q", key, tt.wantKey)
			}
			if !errors.Is(got, tt.wantIs) {
				t.Errorf("err = %v, want errors.Is %v", got, tt.wantIs)
			}
			if tt.wantKey == "" && !strings.Contains(got.Error(), "writing") {
				t.Errorf("err = %q, want it wrapped with the operation", got)
			}
		})
	}
}

// A skill whose namespace or project is gone is unreachable by ID, even for
// those whose membership rows survive and for system admins (spec §6.2), and a
// write to it commits nothing.
func TestAssistantSkill_DeletedScope_Unreachable(t *testing.T) {
	ctx := context.Background()
	setups := map[string]func(h *skillHarness) *uuid.UUID{
		"project": func(h *skillHarness) *uuid.UUID {
			id := mustCreateSkill(t, h, h.admin, projRef(h.projA), "s").Skill.ID
			delete(h.svc.projects.(*fakeSkillProjects).byID, h.projA.ID)
			return &id
		},
		"namespace": func(h *skillHarness) *uuid.UUID {
			id := mustCreateSkill(t, h, h.admin, h.nsRef(), "s").Skill.ID
			delete(h.svc.namespaces.(*fakeSkillNamespaces).byID, h.ns.ID)
			return &id
		},
	}
	for scope, setup := range setups {
		t.Run(scope, func(t *testing.T) {
			h := newSkillHarness()
			id := *setup(h)
			// The former owner keeps a membership row.
			owner := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
			h.projMem.roles[[2]uuid.UUID{h.projA.ID, owner.UserID}] = model.ProjectRoleOwner
			h.nsMem.roles[[2]uuid.UUID{h.ns.ID, owner.UserID}] = model.NamespaceRoleOwner
			versions := len(h.repo.versions[id])

			for who, caller := range map[string]*model.AuthInfo{"system admin": h.admin, "former owner": owner} {
				t.Run(who, func(t *testing.T) {
					_, err := h.svc.Get(ctx, caller, id)
					requireSkillKey(t, err, "assistant_skill_not_found")
					_, err = h.svc.Update(ctx, caller, id, AssistantSkillPatch{Body: strp("changed")})
					requireSkillKey(t, err, "assistant_skill_not_found")
					requireSkillKey(t, h.svc.Delete(ctx, caller, id), "assistant_skill_not_found")
					_, err = h.svc.ListVersions(ctx, caller, id)
					requireSkillKey(t, err, "assistant_skill_not_found")
					_, err = h.svc.GetVersion(ctx, caller, id, 1)
					requireSkillKey(t, err, "assistant_skill_not_found")
					_, err = h.svc.Restore(ctx, caller, id, 1)
					requireSkillKey(t, err, "assistant_skill_not_found")
				})
			}
			if got := len(h.repo.versions[id]); got != versions {
				t.Errorf("versions = %d, want %d: a write reached a skill whose scope is gone", got, versions)
			}
			if sk, _ := h.repo.GetByID(ctx, id, false); sk == nil || sk.Body != "Body of s" || sk.DeletedAt != nil {
				t.Errorf("skill changed: %+v", sk)
			}
		})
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

// --- resolution ---

func skillNames(skills []model.AssistantSkill) []string {
	out := make([]string, 0, len(skills))
	for _, s := range skills {
		out = append(out, s.Name)
	}
	return out
}

func requireNames(t *testing.T, what string, skills []model.AssistantSkill, want ...string) {
	t.Helper()
	got := skillNames(skills)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestEffectiveSkills_Precedence(t *testing.T) {
	scopeID := uuid.New()
	row := func(scope, name string) model.AssistantSkill {
		sk := model.AssistantSkill{ID: uuid.New(), Scope: scope, Name: name}
		if scope != model.AssistantSkillScopeGlobal {
			sk.ScopeID = &scopeID
		}
		return sk
	}
	rows := []model.AssistantSkill{
		row("global", "a"), row("namespace", "a"), row("project", "a"),
		row("global", "b"), row("user", "a"),
	}
	got := effectiveSkills(rows)
	if len(got.Shared) != 2 || got.Shared[0].Scope != "project" || got.Shared[0].Name != "a" ||
		got.Shared[1].Scope != "global" || got.Shared[1].Name != "b" {
		t.Errorf("Shared = %+v, want [project a, global b]", got.Shared)
	}
	if len(got.Personal) != 1 || got.Personal[0].Scope != "user" || got.Personal[0].Name != "a" {
		t.Errorf("Personal = %+v, want [user a]", got.Personal)
	}

	// Row order does not matter, and both lists come back sorted by name.
	reversed := []model.AssistantSkill{
		row("user", "z"), row("user", "c"), row("global", "a"), row("project", "a"),
		row("namespace", "m"), row("global", "b"), row("namespace", "a"),
	}
	got = effectiveSkills(reversed)
	requireNames(t, "Shared", got.Shared, "a", "b", "m")
	requireNames(t, "Personal", got.Personal, "c", "z")
	if got.Shared[0].Scope != "project" {
		t.Errorf("a resolved to %s, want project", got.Shared[0].Scope)
	}

	empty := effectiveSkills(nil)
	if empty.Shared == nil || empty.Personal == nil {
		t.Errorf("empty result has nil lists: %+v", empty)
	}
}

// seedResolution creates, as the admin, a global, namespace, project and
// personal skill named "a", a skill named for each level, and a personal skill
// of another user.
func seedResolution(t *testing.T, h *skillHarness) {
	t.Helper()
	for _, c := range []struct {
		info *model.AuthInfo
		ref  AssistantSkillScopeRef
		name string
	}{
		{h.admin, globalRef, "a"}, {h.admin, globalRef, "g-only"},
		{h.admin, h.nsRef(), "a"}, {h.admin, h.nsRef(), "ns-only"},
		{h.admin, projRef(h.projA), "a"}, {h.admin, projRef(h.projA), "proj-only"},
		{h.admin, projRef(h.projB), "other-proj"},
		{h.admin, personalRef, "a"}, {h.admin, personalRef, "mine"},
		{h.other, personalRef, "theirs"},
	} {
		mustCreateSkill(t, h, c.info, c.ref, c.name)
	}
}

func TestInEffect_ContextLevels(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	seedResolution(t, h)

	tests := []struct {
		ns, project string
		shared      []string
	}{
		{"acme", "AAA", []string{"a", "g-only", "ns-only", "proj-only"}},
		{"acme", "", []string{"a", "g-only", "ns-only"}},
		{"", "", []string{"a", "g-only"}},
	}
	for _, tt := range tests {
		got, err := h.svc.InEffect(ctx, h.admin, tt.ns, tt.project)
		if err != nil {
			t.Fatalf("InEffect(%q, %q): %v", tt.ns, tt.project, err)
		}
		requireNames(t, "Shared("+tt.ns+","+tt.project+")", got.Shared, tt.shared...)
		requireNames(t, "Personal("+tt.ns+","+tt.project+")", got.Personal, "a", "mine")
	}

	// The project level overrides the others for the shared "a".
	got, _ := h.svc.InEffect(ctx, h.admin, "acme", "AAA")
	if got.Shared[0].Scope != model.AssistantSkillScopeProject {
		t.Errorf("shared a is %s, want project", got.Shared[0].Scope)
	}

	// Another user's personal skills show only to them.
	got, err := h.svc.InEffect(ctx, h.other, "", "")
	if err != nil {
		t.Fatal(err)
	}
	requireNames(t, "other's Personal", got.Personal, "theirs")
}

func TestInEffect_SkipsMissingOrUnreadableLevels(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	seedResolution(t, h)
	mustCreateSkill(t, h, h.admin, AssistantSkillScopeRef{Scope: model.AssistantSkillScopeProject, ProjectKey: "BETA"}, "beta-only")

	// A non-admin who administers the namespace but is only a project member.
	h.nsMem.roles[[2]uuid.UUID{h.ns.ID, h.regular.UserID}] = model.NamespaceRoleAdmin
	h.projMem.roles[[2]uuid.UUID{h.projA.ID, h.regular.UserID}] = model.ProjectRoleMember
	mustCreateSkill(t, h, h.regular, personalRef, "mine-too")
	// A project admin who is not in the namespace.
	projOnly := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	h.projMem.roles[[2]uuid.UUID{h.projA.ID, projOnly.UserID}] = model.ProjectRoleAdmin

	tests := []struct {
		what        string
		info        *model.AuthInfo
		ns, project string
		shared      []string
		personal    []string
		wantNS      bool // ListForContext got the namespace
		wantProject bool // ListForContext got the project
	}{
		{"unknown namespace", h.admin, "nope", "AAA", []string{"a", "g-only"}, []string{"a", "mine"}, false, false},
		{"project of another namespace", h.admin, "acme", "BETA", []string{"a", "g-only", "ns-only"}, []string{"a", "mine"}, true, false},
		{"unknown project", h.admin, "acme", "NOPE", []string{"a", "g-only", "ns-only"}, []string{"a", "mine"}, true, false},
		{"project without a namespace", h.admin, "", "AAA", []string{"a", "g-only"}, []string{"a", "mine"}, false, false},
		{"unreadable project", h.regular, "acme", "AAA", []string{"a", "g-only", "ns-only"}, []string{"mine-too"}, true, false},
		{"unreadable namespace", h.other, "acme", "AAA", []string{"a", "g-only"}, []string{"theirs"}, false, false},
		{"readable project in an unreadable namespace", projOnly, "acme", "AAA", []string{"a", "g-only", "proj-only"}, []string{}, false, true},
	}
	for _, tt := range tests {
		h.repo.contextCalls = nil
		got, err := h.svc.InEffect(ctx, tt.info, tt.ns, tt.project)
		if err != nil {
			t.Fatalf("%s: unexpected error %v", tt.what, err)
		}
		requireNames(t, tt.what+": Shared", got.Shared, tt.shared...)
		requireNames(t, tt.what+": Personal", got.Personal, tt.personal...)
		if len(h.repo.contextCalls) != 1 {
			t.Fatalf("%s: ListForContext called %d times, want 1", tt.what, len(h.repo.contextCalls))
		}
		c := h.repo.contextCalls[0]
		if (c[0] != nil) != tt.wantNS || (c[1] != nil) != tt.wantProject {
			t.Errorf("%s: ListForContext got namespace set=%v project set=%v, want %v / %v", tt.what, c[0] != nil, c[1] != nil, tt.wantNS, tt.wantProject)
		}
	}
}

func TestInEffect_OtherProjectNeverListed(t *testing.T) {
	h := newSkillHarness()
	seedResolution(t, h)
	got, err := h.svc.InEffect(context.Background(), h.admin, "acme", "AAA")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got.Shared {
		if s.Name == "other-proj" {
			t.Errorf("project BBB's skill listed for AAA: %+v", s)
		}
	}
}

func TestInEffect_RepoFailureIsAnError(t *testing.T) {
	h := newSkillHarness()
	boom := errors.New("db down")
	h.repo.listForContextErr = boom
	_, err := h.svc.InEffect(context.Background(), h.admin, "acme", "AAA")
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want it to wrap the repo failure", err)
	}
	_, err = h.svc.Find(context.Background(), h.admin, "acme", "AAA", false, "a")
	if !errors.Is(err, boom) {
		t.Errorf("Find err = %v, want it to wrap the repo failure", err)
	}
}

// failingNamespaces fails every lookup with a non-sentinel error.
type failingNamespaces struct{ fakeSkillNamespaces }

func (*failingNamespaces) GetBySlug(context.Context, string) (*model.Namespace, error) {
	return nil, errors.New("db down")
}

func TestInEffect_LookupFailureIsAnError(t *testing.T) {
	h := newSkillHarness()
	h.svc.namespaces = &failingNamespaces{}
	if _, err := h.svc.InEffect(context.Background(), h.admin, "acme", ""); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("err = %v, want a non-NotFound failure", err)
	}
}

func TestFind(t *testing.T) {
	h := newSkillHarness()
	ctx := context.Background()
	seedResolution(t, h)

	sk, err := h.svc.Find(ctx, h.admin, "acme", "AAA", false, "a")
	if err != nil {
		t.Fatal(err)
	}
	if sk.Scope != model.AssistantSkillScopeProject || sk.Body != "Body of a" {
		t.Errorf("Find shared a = %s scope, body %q; want the project skill with its body", sk.Scope, sk.Body)
	}
	sk, err = h.svc.Find(ctx, h.admin, "acme", "", false, "a")
	if err != nil || sk.Scope != model.AssistantSkillScopeNamespace {
		t.Errorf("Find in namespace = %+v, %v; want the namespace skill", sk, err)
	}
	sk, err = h.svc.Find(ctx, h.admin, "", "", false, "a")
	if err != nil || sk.Scope != model.AssistantSkillScopeGlobal {
		t.Errorf("Find with no context = %+v, %v; want the global skill", sk, err)
	}
	sk, err = h.svc.Find(ctx, h.admin, "acme", "AAA", true, "a")
	if err != nil || sk.Scope != model.AssistantSkillScopeUser || *sk.ScopeID != h.admin.UserID {
		t.Errorf("Find personal a = %+v, %v; want the caller's own", sk, err)
	}

	// Personal and shared names are separate lists.
	if _, err := h.svc.Find(ctx, h.admin, "acme", "AAA", true, "g-only"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("personal lookup of a shared name: err = %v, want ErrNotFound", err)
	}
	if _, err := h.svc.Find(ctx, h.admin, "acme", "AAA", false, "mine"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("shared lookup of a personal name: err = %v, want ErrNotFound", err)
	}
	// Another user's personal skill is not found.
	if _, err := h.svc.Find(ctx, h.admin, "acme", "AAA", true, "theirs"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("other user's skill: err = %v, want ErrNotFound", err)
	}
	// A skill of a level the context lacks is not found.
	if _, err := h.svc.Find(ctx, h.admin, "acme", "", false, "proj-only"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("project skill without project: err = %v, want ErrNotFound", err)
	}

	_, err = h.svc.Find(ctx, h.admin, "acme", "AAA", false, "zzz")
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("Find zzz: err = %v, want ErrNotFound", err)
	}
	requireSkillKey(t, err, "assistant_skill_not_found")

	// A deleted skill is gone; the next level up shows through.
	projA, _ := h.svc.Find(ctx, h.admin, "acme", "AAA", false, "proj-only")
	if err := h.svc.Delete(ctx, h.admin, projA.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Find(ctx, h.admin, "acme", "AAA", false, "proj-only"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("deleted skill: err = %v, want ErrNotFound", err)
	}
}
