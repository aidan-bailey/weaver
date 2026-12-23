package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// --- Mock repositories ---

type mockNamespaceRepo struct {
	namespaces map[uuid.UUID]*model.Namespace
	bySlug     map[string]*model.Namespace
}

func newMockNamespaceRepo() *mockNamespaceRepo {
	return &mockNamespaceRepo{
		namespaces: make(map[uuid.UUID]*model.Namespace),
		bySlug:     make(map[string]*model.Namespace),
	}
}

func (r *mockNamespaceRepo) Create(_ context.Context, ns *model.Namespace) error {
	if _, ok := r.bySlug[ns.Slug]; ok {
		return model.ErrAlreadyExists
	}
	r.namespaces[ns.ID] = ns
	r.bySlug[ns.Slug] = ns
	return nil
}

func (r *mockNamespaceRepo) GetByID(_ context.Context, id uuid.UUID) (*model.Namespace, error) {
	ns, ok := r.namespaces[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return ns, nil
}

func (r *mockNamespaceRepo) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	ns, ok := r.bySlug[slug]
	if !ok {
		return nil, model.ErrNotFound
	}
	return ns, nil
}

func (r *mockNamespaceRepo) GetDefault(_ context.Context) (*model.Namespace, error) {
	for _, ns := range r.namespaces {
		if ns.IsDefault {
			return ns, nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *mockNamespaceRepo) List(_ context.Context) ([]model.Namespace, error) {
	var result []model.Namespace
	for _, ns := range r.namespaces {
		result = append(result, *ns)
	}
	return result, nil
}

func (r *mockNamespaceRepo) ListByUser(_ context.Context, _ uuid.UUID) ([]model.Namespace, error) {
	return r.List(context.Background())
}

func (r *mockNamespaceRepo) Update(_ context.Context, ns *model.Namespace) error {
	existing, ok := r.namespaces[ns.ID]
	if !ok {
		return model.ErrNotFound
	}
	delete(r.bySlug, existing.Slug)
	r.namespaces[ns.ID] = ns
	r.bySlug[ns.Slug] = ns
	return nil
}

func (r *mockNamespaceRepo) Delete(_ context.Context, id uuid.UUID) error {
	ns, ok := r.namespaces[id]
	if !ok {
		return model.ErrNotFound
	}
	if ns.IsDefault {
		return model.ErrNotFound // Cannot delete default
	}
	delete(r.namespaces, id)
	delete(r.bySlug, ns.Slug)
	return nil
}

func (r *mockNamespaceRepo) DetachDeletedProjects(_ context.Context, _ uuid.UUID) error {
	return nil
}

func (r *mockNamespaceRepo) HasProjects(_ context.Context, _ uuid.UUID) (bool, error) {
	return false, nil
}

func (r *mockNamespaceRepo) CountNonDefault(_ context.Context) (int, error) {
	count := 0
	for _, ns := range r.namespaces {
		if !ns.IsDefault {
			count++
		}
	}
	return count, nil
}

type mockNamespaceMemberRepo struct {
	members map[string]*model.NamespaceMember // key: "namespaceID:userID"
}

func newMockNamespaceMemberRepo() *mockNamespaceMemberRepo {
	return &mockNamespaceMemberRepo{
		members: make(map[string]*model.NamespaceMember),
	}
}

func nsMemberKey(nsID, userID uuid.UUID) string {
	return nsID.String() + ":" + userID.String()
}

func (r *mockNamespaceMemberRepo) Add(_ context.Context, m *model.NamespaceMember) error {
	key := nsMemberKey(m.NamespaceID, m.UserID)
	if _, ok := r.members[key]; ok {
		return model.ErrAlreadyExists
	}
	r.members[key] = m
	return nil
}

func (r *mockNamespaceMemberRepo) GetByNamespaceAndUser(_ context.Context, nsID, userID uuid.UUID) (*model.NamespaceMember, error) {
	m, ok := r.members[nsMemberKey(nsID, userID)]
	if !ok {
		return nil, model.ErrNotFound
	}
	return m, nil
}

func (r *mockNamespaceMemberRepo) ListByNamespace(_ context.Context, nsID uuid.UUID) ([]model.NamespaceMemberWithUser, error) {
	var result []model.NamespaceMemberWithUser
	for _, m := range r.members {
		if m.NamespaceID == nsID {
			result = append(result, model.NamespaceMemberWithUser{
				NamespaceMember: *m,
				DisplayName:     "Test User",
				Email:           "test@example.com",
			})
		}
	}
	return result, nil
}

func (r *mockNamespaceMemberRepo) UpdateRole(_ context.Context, nsID, userID uuid.UUID, role string) error {
	m, ok := r.members[nsMemberKey(nsID, userID)]
	if !ok {
		return model.ErrNotFound
	}
	m.Role = role
	return nil
}

func (r *mockNamespaceMemberRepo) Remove(_ context.Context, nsID, userID uuid.UUID) error {
	key := nsMemberKey(nsID, userID)
	if _, ok := r.members[key]; !ok {
		return model.ErrNotFound
	}
	delete(r.members, key)
	return nil
}

func (r *mockNamespaceMemberRepo) RemoveAllByNamespace(_ context.Context, nsID uuid.UUID) error {
	for key, m := range r.members {
		if m.NamespaceID == nsID {
			delete(r.members, key)
		}
	}
	return nil
}

func (r *mockNamespaceMemberRepo) CountByRole(_ context.Context, nsID uuid.UUID, role string) (int, error) {
	count := 0
	for _, m := range r.members {
		if m.NamespaceID == nsID && m.Role == role {
			count++
		}
	}
	return count, nil
}

func (r *mockNamespaceMemberRepo) ListNamespaceIDsByUser(_ context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for _, m := range r.members {
		if m.UserID == userID {
			ids = append(ids, m.NamespaceID)
		}
	}
	return ids, nil
}

func (r *mockNamespaceMemberRepo) CountOwnedByUser(_ context.Context, _ uuid.UUID) (int, error) {
	return 0, nil
}

type mockNamespaceProjectRepo struct {
	projects []model.Project
}

func newMockNamespaceProjectRepo() *mockNamespaceProjectRepo {
	return &mockNamespaceProjectRepo{}
}

func (r *mockNamespaceProjectRepo) ListAll(_ context.Context) ([]model.Project, error) {
	return r.projects, nil
}

func (r *mockNamespaceProjectRepo) SetNamespaceID(_ context.Context, projectID, namespaceID uuid.UUID) error {
	for i := range r.projects {
		if r.projects[i].ID == projectID {
			r.projects[i].NamespaceID = &namespaceID
			return nil
		}
	}
	return model.ErrNotFound
}

func (r *mockNamespaceProjectRepo) GetByKeyAndNamespace(_ context.Context, namespaceID uuid.UUID, key string) (*model.Project, error) {
	for i := range r.projects {
		if r.projects[i].Key == key && r.projects[i].NamespaceID != nil && *r.projects[i].NamespaceID == namespaceID {
			return &r.projects[i], nil
		}
	}
	return nil, model.ErrNotFound
}

type mockNamespaceUserRepo struct {
	users []model.User
}

func newMockNamespaceUserRepo() *mockNamespaceUserRepo {
	return &mockNamespaceUserRepo{}
}

func (r *mockNamespaceUserRepo) ListAll(_ context.Context) ([]model.User, error) {
	return r.users, nil
}

func (r *mockNamespaceUserRepo) GetByID(_ context.Context, id uuid.UUID) (*model.User, error) {
	for _, u := range r.users {
		if u.ID == id {
			return &u, nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *mockNamespaceUserRepo) GetByEmail(_ context.Context, email string) (*model.User, error) {
	for _, u := range r.users {
		if u.Email == email {
			return &u, nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *mockNamespaceUserRepo) addUser(role string) uuid.UUID {
	id := uuid.New()
	r.users = append(r.users, model.User{
		ID:          id,
		Email:       id.String() + "@test.com",
		DisplayName: "User " + id.String()[:8],
		GlobalRole:  role,
		IsActive:    true,
	})
	return id
}

type mockNamespaceSystemSettingsRepo struct {
	settings map[string]*model.SystemSetting
}

func newMockNamespaceSystemSettingsRepo() *mockNamespaceSystemSettingsRepo {
	return &mockNamespaceSystemSettingsRepo{
		settings: make(map[string]*model.SystemSetting),
	}
}

func (r *mockNamespaceSystemSettingsRepo) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	s, ok := r.settings[key]
	if !ok {
		return nil, model.ErrNotFound
	}
	return s, nil
}

type mockNamespaceProjectMemberRepo struct {
	members map[string]*model.ProjectMember // key: "projectID:userID"
}

func newMockNamespaceProjectMemberRepo() *mockNamespaceProjectMemberRepo {
	return &mockNamespaceProjectMemberRepo{
		members: make(map[string]*model.ProjectMember),
	}
}

func (r *mockNamespaceProjectMemberRepo) GetByProjectAndUser(_ context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error) {
	key := projectID.String() + ":" + userID.String()
	m, ok := r.members[key]
	if !ok {
		return nil, model.ErrNotFound
	}
	return m, nil
}

func (r *mockNamespaceProjectMemberRepo) addMember(projectID, userID uuid.UUID, role string) {
	key := projectID.String() + ":" + userID.String()
	r.members[key] = &model.ProjectMember{
		ID:        uuid.New(),
		ProjectID: projectID,
		UserID:    userID,
		Role:      role,
	}
}

// --- Test helper ---

func newTestNamespaceService() (*NamespaceService, *mockNamespaceRepo, *mockNamespaceMemberRepo, *mockNamespaceProjectRepo, *mockNamespaceUserRepo) {
	nsRepo := newMockNamespaceRepo()
	memberRepo := newMockNamespaceMemberRepo()
	projectRepo := newMockNamespaceProjectRepo()
	userRepo := newMockNamespaceUserRepo()
	settingsRepo := newMockNamespaceSystemSettingsRepo()
	svc := NewNamespaceService(nsRepo, memberRepo, projectRepo, newMockNamespaceProjectMemberRepo(), userRepo, settingsRepo, nil, nil)
	return svc, nsRepo, memberRepo, projectRepo, userRepo
}

// --- Tests ---

func TestSeedDefaultNamespace_CreatesNew(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo := newTestNamespaceService()
	adminID := userRepo.addUser(model.RoleAdmin)

	err := svc.SeedDefaultNamespace(context.Background())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	// Verify default namespace was created
	ns, err := nsRepo.GetDefault(context.Background())
	if err != nil {
		t.Fatalf("expected to find default namespace, got %v", err)
	}
	if ns.Slug != model.DefaultNamespaceSlug {
		t.Fatalf("expected slug %q, got %q", model.DefaultNamespaceSlug, ns.Slug)
	}
	if !ns.IsDefault {
		t.Fatal("expected is_default to be true")
	}
	if ns.DisplayName != model.DefaultBrandName {
		t.Fatalf("expected display name %q, got %q", model.DefaultBrandName, ns.DisplayName)
	}

	// Verify admin was added as owner
	member, err := memberRepo.GetByNamespaceAndUser(context.Background(), ns.ID, adminID)
	if err != nil {
		t.Fatalf("expected admin to be a member, got %v", err)
	}
	if member.Role != model.NamespaceRoleOwner {
		t.Fatalf("expected admin role 'owner', got %q", member.Role)
	}
}

func TestSeedDefaultNamespace_Idempotent(t *testing.T) {
	svc, nsRepo, _, _, userRepo := newTestNamespaceService()
	userRepo.addUser(model.RoleAdmin)

	// Seed twice
	if err := svc.SeedDefaultNamespace(context.Background()); err != nil {
		t.Fatalf("first seed failed: %v", err)
	}
	if err := svc.SeedDefaultNamespace(context.Background()); err != nil {
		t.Fatalf("second seed failed: %v", err)
	}

	// Should still have exactly one namespace
	all, _ := nsRepo.List(context.Background())
	if len(all) != 1 {
		t.Fatalf("expected 1 namespace, got %d", len(all))
	}
}

func TestSeedDefaultNamespace_BackfillsProjects(t *testing.T) {
	svc, _, _, projectRepo, userRepo := newTestNamespaceService()
	userRepo.addUser(model.RoleAdmin)

	// Add projects without namespace
	p1ID := uuid.New()
	p2ID := uuid.New()
	projectRepo.projects = []model.Project{
		{ID: p1ID, Name: "Project 1", Key: "P1"},
		{ID: p2ID, Name: "Project 2", Key: "P2"},
	}

	err := svc.SeedDefaultNamespace(context.Background())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	// Both projects should now have namespace_id set
	for _, p := range projectRepo.projects {
		if p.NamespaceID == nil {
			t.Fatalf("project %s still has nil namespace_id", p.Key)
		}
	}
}

func TestSeedDefaultNamespace_SkipsAlreadyBackfilled(t *testing.T) {
	svc, _, _, projectRepo, userRepo := newTestNamespaceService()
	userRepo.addUser(model.RoleAdmin)

	existingNS := uuid.New()
	p1ID := uuid.New()
	p2ID := uuid.New()
	projectRepo.projects = []model.Project{
		{ID: p1ID, Name: "Project 1", Key: "P1", NamespaceID: &existingNS},
		{ID: p2ID, Name: "Project 2", Key: "P2"},
	}

	err := svc.SeedDefaultNamespace(context.Background())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	// P1 should keep its original namespace
	if *projectRepo.projects[0].NamespaceID != existingNS {
		t.Fatal("expected P1 to keep its original namespace_id")
	}
	// P2 should be backfilled
	if projectRepo.projects[1].NamespaceID == nil {
		t.Fatal("expected P2 to be backfilled")
	}
}

func TestSeedDefaultNamespace_NoUsersError(t *testing.T) {
	svc, _, _, _, _ := newTestNamespaceService()

	err := svc.SeedDefaultNamespace(context.Background())
	if err == nil {
		t.Fatal("expected error when no users exist")
	}
}

func TestSeedDefaultNamespace_FallsBackToNonAdmin(t *testing.T) {
	svc, nsRepo, _, _, userRepo := newTestNamespaceService()
	userRepo.addUser(model.RoleUser) // non-admin user

	err := svc.SeedDefaultNamespace(context.Background())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	ns, err := nsRepo.GetDefault(context.Background())
	if err != nil {
		t.Fatalf("expected default namespace, got %v", err)
	}
	if ns.CreatedBy != userRepo.users[0].ID {
		t.Fatal("expected namespace to be created by the fallback user")
	}
}

// An agent user is never the default namespace's owner, though its name sorts
// before every person's.
func TestFindAdminUser_SkipsAgents(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo := newTestNamespaceService()
	agentID := userRepo.addUser(model.RoleUser)
	userRepo.users[0].DisplayName, userRepo.users[0].Kind = "Aardvark", model.UserKindAgent
	personID := userRepo.addUser(model.RoleUser)
	userRepo.users[1].DisplayName, userRepo.users[1].Kind = "Zed", model.UserKindPerson

	if err := svc.SeedDefaultNamespace(context.Background()); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	ns, err := nsRepo.GetDefault(context.Background())
	if err != nil {
		t.Fatalf("expected default namespace, got %v", err)
	}
	if ns.CreatedBy != personID {
		t.Errorf("created by %s, want the person %s", ns.CreatedBy, personID)
	}
	member, err := memberRepo.GetByNamespaceAndUser(context.Background(), ns.ID, personID)
	if err != nil || member.Role != model.NamespaceRoleOwner {
		t.Errorf("person's membership = %+v, %v; want owner", member, err)
	}
	if _, err := memberRepo.GetByNamespaceAndUser(context.Background(), ns.ID, agentID); err == nil {
		t.Error("the agent became a namespace member")
	}
}

// With agents alone the seed finds nobody, as with no user at all.
func TestFindAdminUser_SkipsAgents_OnlyAgents(t *testing.T) {
	svc, nsRepo, _, _, userRepo := newTestNamespaceService()
	userRepo.addUser(model.RoleUser)
	userRepo.users[0].Kind = model.UserKindAgent

	if err := svc.SeedDefaultNamespace(context.Background()); err == nil {
		t.Fatal("expected error when only agents exist")
	}
	if all, _ := nsRepo.List(context.Background()); len(all) != 0 {
		t.Errorf("expected no namespace, got %d", len(all))
	}
}

func TestSeedDefaultNamespace_BackfillOnReseed(t *testing.T) {
	svc, _, _, projectRepo, userRepo := newTestNamespaceService()
	userRepo.addUser(model.RoleAdmin)

	// First seed with no projects
	if err := svc.SeedDefaultNamespace(context.Background()); err != nil {
		t.Fatalf("first seed failed: %v", err)
	}

	// Add a project without namespace (simulating a project created before namespace was required)
	p1ID := uuid.New()
	projectRepo.projects = append(projectRepo.projects, model.Project{
		ID: p1ID, Name: "Late Project", Key: "LP",
	})

	// Second seed should backfill the new project
	if err := svc.SeedDefaultNamespace(context.Background()); err != nil {
		t.Fatalf("second seed failed: %v", err)
	}

	for _, p := range projectRepo.projects {
		if p.NamespaceID == nil {
			t.Fatalf("project %s should have been backfilled", p.Key)
		}
	}
}

// --- Model-level tests ---

func TestNamespaceConstants(t *testing.T) {
	if model.NamespaceRoleOwner != "owner" {
		t.Fatalf("expected owner, got %s", model.NamespaceRoleOwner)
	}
	if model.NamespaceRoleAdmin != "admin" {
		t.Fatalf("expected admin, got %s", model.NamespaceRoleAdmin)
	}
	if model.NamespaceRoleMember != "member" {
		t.Fatalf("expected member, got %s", model.NamespaceRoleMember)
	}
	if model.DefaultNamespaceSlug != "default" {
		t.Fatalf("expected 'default', got %s", model.DefaultNamespaceSlug)
	}
}

func TestErrorTypes(t *testing.T) {
	if !errors.Is(model.ErrNamespacesDisabled, model.ErrNamespacesDisabled) {
		t.Fatal("ErrNamespacesDisabled should match itself")
	}
	if !errors.Is(model.ErrNamespaceNotEmpty, model.ErrNamespaceNotEmpty) {
		t.Fatal("ErrNamespaceNotEmpty should match itself")
	}
}

// --- Phase 3 CRUD tests ---

func newTestNamespaceServiceWithSettings() (*NamespaceService, *mockNamespaceRepo, *mockNamespaceMemberRepo, *mockNamespaceProjectRepo, *mockNamespaceUserRepo, *mockNamespaceSystemSettingsRepo) {
	nsRepo := newMockNamespaceRepo()
	memberRepo := newMockNamespaceMemberRepo()
	projectRepo := newMockNamespaceProjectRepo()
	userRepo := newMockNamespaceUserRepo()
	settingsRepo := newMockNamespaceSystemSettingsRepo()
	svc := NewNamespaceService(nsRepo, memberRepo, projectRepo, newMockNamespaceProjectMemberRepo(), userRepo, settingsRepo, nil, nil)
	return svc, nsRepo, memberRepo, projectRepo, userRepo, settingsRepo
}

func enableNamespaces(settingsRepo *mockNamespaceSystemSettingsRepo) {
	settingsRepo.settings[model.SettingNamespacesEnabled] = &model.SystemSetting{
		Key:   model.SettingNamespacesEnabled,
		Value: []byte(`true`),
	}
}

func nsAdminAuthInfo() *model.AuthInfo {
	return &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "admin@test.com",
		GlobalRole: model.RoleAdmin,
	}
}

func nsUserAuthInfo(userID uuid.UUID) *model.AuthInfo {
	return &model.AuthInfo{
		UserID:     userID,
		Email:      "user@test.com",
		GlobalRole: model.RoleUser,
	}
}

func TestCreateNamespace_Success(t *testing.T) {
	svc, _, memberRepo, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	ns, err := svc.CreateNamespace(context.Background(), info, "acme", "Acme Corp")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if ns.Slug != "acme" {
		t.Fatalf("expected slug 'acme', got %q", ns.Slug)
	}
	if ns.DisplayName != "Acme Corp" {
		t.Fatalf("expected display name 'Acme Corp', got %q", ns.DisplayName)
	}
	if ns.IsDefault {
		t.Fatal("should not be default")
	}

	// Creator should be owner
	member, err := memberRepo.GetByNamespaceAndUser(context.Background(), ns.ID, userID)
	if err != nil {
		t.Fatalf("expected creator to be member, got %v", err)
	}
	if member.Role != model.NamespaceRoleOwner {
		t.Fatalf("expected owner role, got %q", member.Role)
	}
}

func TestCreateNamespace_DisabledFeature(t *testing.T) {
	svc, _, _, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	// Don't enable namespaces
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	_, err := svc.CreateNamespace(context.Background(), info, "acme", "Acme Corp")
	if !errors.Is(err, model.ErrNamespacesDisabled) {
		t.Fatalf("expected ErrNamespacesDisabled, got %v", err)
	}
}

func TestCreateNamespace_InvalidSlug(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	cases := []string{"A", "ABC", "1abc", "-abc", "a"} // too short, uppercase, starts with number, starts with hyphen, too short
	for _, slug := range cases {
		_, err := svc.CreateNamespace(context.Background(), info, slug, "Test")
		if !errors.Is(err, model.ErrValidation) {
			t.Fatalf("expected ErrValidation for slug %q, got %v", slug, err)
		}
	}
}

func TestCreateNamespace_ReservedSlug(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	for slug := range reservedSlugs {
		_, err := svc.CreateNamespace(context.Background(), info, slug, "Test")
		if !errors.Is(err, model.ErrValidation) {
			t.Fatalf("expected ErrValidation for reserved slug %q, got %v", slug, err)
		}
	}
}

// "assistant-skills" is mounted as a top-level route ahead of /{namespace}/...,
// so a namespace of that name would be unreachable.
func TestCreateNamespace_AssistantSkillsSlugRefused(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	info := nsUserAuthInfo(userRepo.addUser(model.RoleUser))

	_, err := svc.CreateNamespace(context.Background(), info, "assistant-skills", "Assistant skills")
	if key, _ := model.ErrorKey(err); key != "namespace_slug_reserved" {
		t.Fatalf("err = %v, key %q, want namespace_slug_reserved", err, key)
	}
}

// "ci-runs" is mounted as a top-level route ahead of /{namespace}/..., so a
// namespace of that name would be unreachable. The loop in
// TestCreateNamespace_ReservedSlug would pass if the slug were dropped.
func TestCreateNamespace_CIRunsSlugRefused(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	info := nsUserAuthInfo(userRepo.addUser(model.RoleUser))

	_, err := svc.CreateNamespace(context.Background(), info, "ci-runs", "CI runs")
	if key, _ := model.ErrorKey(err); key != "namespace_slug_reserved" {
		t.Fatalf("err = %v, key %q, want namespace_slug_reserved", err, key)
	}
}

// "repositories" is the first segment of the code routes (/repositories/{id}),
// so a namespace slug of that name must stay refused. The loop above would
// pass if the slug were dropped from reservedSlugs.
func TestCreateNamespace_RepositoriesSlugRefused(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	info := nsUserAuthInfo(userRepo.addUser(model.RoleUser))

	_, err := svc.CreateNamespace(context.Background(), info, "repositories", "Repositories")
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("err = %v, want ErrValidation", err)
	}
	if key, _ := model.ErrorKey(err); key != "namespace_slug_reserved" {
		t.Errorf("key = %q, want namespace_slug_reserved", key)
	}
}

// "none" is the server log's marker for entries without a namespace
// (ServerLogNoNamespace), so a namespace of that slug could not be picked on
// the system log's namespace filter. The loop in
// TestCreateNamespace_ReservedSlug would pass if the slug were dropped.
func TestCreateNamespace_NoneSlugRefused(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	info := nsUserAuthInfo(userRepo.addUser(model.RoleUser))

	_, err := svc.CreateNamespace(context.Background(), info, ServerLogNoNamespace, "None")
	if key, _ := model.ErrorKey(err); !errors.Is(err, model.ErrValidation) || key != "namespace_slug_reserved" {
		t.Fatalf("err = %v, key %q, want ErrValidation namespace_slug_reserved", err, key)
	}
}

func TestUpdateNamespace_NoneSlugRefused(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	info := nsUserAuthInfo(userRepo.addUser(model.RoleUser))
	if _, err := svc.CreateNamespace(context.Background(), info, "myns", "My Namespace"); err != nil {
		t.Fatalf("create failed: %v", err)
	}

	none := ServerLogNoNamespace
	_, err := svc.UpdateNamespace(context.Background(), info, "myns", &none, nil, nil, nil)
	if key, _ := model.ErrorKey(err); !errors.Is(err, model.ErrValidation) || key != "namespace_slug_reserved" {
		t.Fatalf("err = %v, key %q, want ErrValidation namespace_slug_reserved", err, key)
	}
}

// A namespace that took the slug before it was reserved keeps it: an update
// that sends its own slug back, as a script may, is not a rename.
func TestUpdateNamespace_KeepsItsOwnReservedSlug(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)
	ns := &model.Namespace{ID: uuid.New(), Slug: ServerLogNoNamespace, DisplayName: "Old Name"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: userID, Role: model.NamespaceRoleOwner})

	same, newName := ServerLogNoNamespace, "New Name"
	updated, err := svc.UpdateNamespace(context.Background(), info, ServerLogNoNamespace, &same, &newName, nil, nil)
	if err != nil {
		t.Fatalf("update with its own slug: %v", err)
	}
	if updated.Slug != ServerLogNoNamespace || updated.DisplayName != "New Name" {
		t.Fatalf("updated = %+v", updated)
	}
}

func TestCreateNamespace_DuplicateSlug(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	_, err := svc.CreateNamespace(context.Background(), info, "acme", "Acme")
	if err != nil {
		t.Fatalf("first create failed: %v", err)
	}

	_, err = svc.CreateNamespace(context.Background(), info, "acme", "Acme 2")
	if !errors.Is(err, model.ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}
}

func TestCreateNamespace_DenyListSlug(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	// Add a slug to the deny list
	settingsRepo.settings[model.SettingReservedNamespaceSlugs] = &model.SystemSetting{
		Key:   model.SettingReservedNamespaceSlugs,
		Value: []byte(`["forbidden","blocked"]`),
	}

	_, err := svc.CreateNamespace(context.Background(), info, "forbidden", "Forbidden NS")
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation for deny-listed slug, got %v", err)
	}

	// A non-denied slug should succeed
	ns, err := svc.CreateNamespace(context.Background(), info, "allowed", "Allowed NS")
	if err != nil {
		t.Fatalf("expected no error for allowed slug, got %v", err)
	}
	if ns.Slug != "allowed" {
		t.Fatalf("expected slug 'allowed', got %q", ns.Slug)
	}
}

func TestUpdateNamespace_DenyListSlug(t *testing.T) {
	svc, _, _, _, userRepo, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	// Create a namespace first
	ns, err := svc.CreateNamespace(context.Background(), info, "myns", "My Namespace")
	if err != nil {
		t.Fatalf("create failed: %v", err)
	}
	_ = ns

	// Add deny list
	settingsRepo.settings[model.SettingReservedNamespaceSlugs] = &model.SystemSetting{
		Key:   model.SettingReservedNamespaceSlugs,
		Value: []byte(`["forbidden"]`),
	}

	// Try to rename to a denied slug
	denied := "forbidden"
	_, err = svc.UpdateNamespace(context.Background(), info, "myns", &denied, nil, nil, nil)
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation for deny-listed slug rename, got %v", err)
	}
}

func TestGetNamespace_AsGlobalAdmin(t *testing.T) {
	svc, nsRepo, _, _, _, _ := newTestNamespaceServiceWithSettings()
	info := nsAdminAuthInfo()

	// Create a namespace directly in the repo
	ns := &model.Namespace{ID: uuid.New(), Slug: "test-ns", DisplayName: "Test", CreatedBy: info.UserID}
	nsRepo.Create(context.Background(), ns)

	result, err := svc.GetNamespace(context.Background(), info, "test-ns")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if result.Slug != "test-ns" {
		t.Fatalf("expected slug 'test-ns', got %q", result.Slug)
	}
}

func TestGetNamespace_NonMemberDenied(t *testing.T) {
	svc, nsRepo, _, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "secret", DisplayName: "Secret"}
	nsRepo.Create(context.Background(), ns)

	_, err := svc.GetNamespace(context.Background(), info, "secret")
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestUpdateNamespace_Success(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "test-ns", DisplayName: "Old Name"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: userID, Role: model.NamespaceRoleOwner})

	newName := "New Name"
	updated, err := svc.UpdateNamespace(context.Background(), info, "test-ns", nil, &newName, nil, nil)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.DisplayName != "New Name" {
		t.Fatalf("expected 'New Name', got %q", updated.DisplayName)
	}
}

func TestUpdateNamespace_DefaultDenied(t *testing.T) {
	svc, nsRepo, _, _, _, _ := newTestNamespaceServiceWithSettings()
	info := nsAdminAuthInfo()

	ns := &model.Namespace{ID: uuid.New(), Slug: model.DefaultNamespaceSlug, DisplayName: "Default", IsDefault: true}
	nsRepo.Create(context.Background(), ns)

	newName := "Not Default"
	_, err := svc.UpdateNamespace(context.Background(), info, model.DefaultNamespaceSlug, nil, &newName, nil, nil)
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestDeleteNamespace_Success(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "doomed", DisplayName: "Doomed"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: userID, Role: model.NamespaceRoleOwner})

	err := svc.DeleteNamespace(context.Background(), info, "doomed")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	_, err = nsRepo.GetBySlug(context.Background(), "doomed")
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatal("expected namespace to be deleted")
	}
}

func TestDeleteNamespace_DefaultDenied(t *testing.T) {
	svc, nsRepo, _, _, _, _ := newTestNamespaceServiceWithSettings()
	info := nsAdminAuthInfo()

	ns := &model.Namespace{ID: uuid.New(), Slug: model.DefaultNamespaceSlug, DisplayName: "Default", IsDefault: true}
	nsRepo.Create(context.Background(), ns)

	err := svc.DeleteNamespace(context.Background(), info, model.DefaultNamespaceSlug)
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestDeleteNamespace_NotEmptyDenied(t *testing.T) {
	// Use a custom namespace repo that returns true for HasProjects
	nsRepo := &mockNamespaceRepoWithProjects{mockNamespaceRepo: newMockNamespaceRepo()}
	memberRepo := newMockNamespaceMemberRepo()
	projectRepo := newMockNamespaceProjectRepo()
	userRepo := newMockNamespaceUserRepo()
	settingsRepo := newMockNamespaceSystemSettingsRepo()
	svc := NewNamespaceService(nsRepo, memberRepo, projectRepo, newMockNamespaceProjectMemberRepo(), userRepo, settingsRepo, nil, nil)

	userID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(userID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "has-projects", DisplayName: "Has Projects"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: userID, Role: model.NamespaceRoleOwner})

	err := svc.DeleteNamespace(context.Background(), info, "has-projects")
	if !errors.Is(err, model.ErrNamespaceNotEmpty) {
		t.Fatalf("expected ErrNamespaceNotEmpty, got %v", err)
	}
}

// mockNamespaceRepoWithProjects always reports that namespaces have projects.
type mockNamespaceRepoWithProjects struct {
	*mockNamespaceRepo
}

func (r *mockNamespaceRepoWithProjects) HasProjects(_ context.Context, _ uuid.UUID) (bool, error) {
	return true, nil
}

// --- Namespace Member Management Tests ---

func TestAddNamespaceMember_Success(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	ownerID := userRepo.addUser(model.RoleUser)
	targetID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(ownerID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "team", DisplayName: "Team"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: ownerID, Role: model.NamespaceRoleOwner})

	member, err := svc.AddNamespaceMember(context.Background(), info, "team", targetID, model.NamespaceRoleAdmin)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if member.Role != model.NamespaceRoleAdmin {
		t.Fatalf("expected admin role, got %q", member.Role)
	}
}

func TestAddNamespaceMember_DuplicateDenied(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	ownerID := userRepo.addUser(model.RoleUser)
	targetID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(ownerID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "team", DisplayName: "Team"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: ownerID, Role: model.NamespaceRoleOwner})
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: targetID, Role: model.NamespaceRoleMember})

	_, err := svc.AddNamespaceMember(context.Background(), info, "team", targetID, model.NamespaceRoleMember)
	if !errors.Is(err, model.ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}
}

func TestUpdateNamespaceMemberRole_Success(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	ownerID := userRepo.addUser(model.RoleUser)
	targetID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(ownerID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "team", DisplayName: "Team"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: ownerID, Role: model.NamespaceRoleOwner})
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: targetID, Role: model.NamespaceRoleMember})

	err := svc.UpdateNamespaceMemberRole(context.Background(), info, "team", targetID, model.NamespaceRoleAdmin)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	updated, _ := memberRepo.GetByNamespaceAndUser(context.Background(), ns.ID, targetID)
	if updated.Role != model.NamespaceRoleAdmin {
		t.Fatalf("expected admin, got %q", updated.Role)
	}
}

func TestUpdateNamespaceMemberRole_ProtectLastOwner(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	ownerID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(ownerID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "solo", DisplayName: "Solo"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: ownerID, Role: model.NamespaceRoleOwner})

	err := svc.UpdateNamespaceMemberRole(context.Background(), info, "solo", ownerID, model.NamespaceRoleAdmin)
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("expected ErrConflict for last owner demotion, got %v", err)
	}
}

func TestRemoveNamespaceMember_Success(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	ownerID := userRepo.addUser(model.RoleUser)
	targetID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(ownerID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "team", DisplayName: "Team"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: ownerID, Role: model.NamespaceRoleOwner})
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: targetID, Role: model.NamespaceRoleMember})

	err := svc.RemoveNamespaceMember(context.Background(), info, "team", targetID)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	_, err = memberRepo.GetByNamespaceAndUser(context.Background(), ns.ID, targetID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatal("expected member to be removed")
	}
}

func TestRemoveNamespaceMember_ProtectLastOwner(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	ownerID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(ownerID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "solo", DisplayName: "Solo"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: ownerID, Role: model.NamespaceRoleOwner})

	err := svc.RemoveNamespaceMember(context.Background(), info, "solo", ownerID)
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("expected ErrConflict for last owner removal, got %v", err)
	}
}

// --- Project Migration Tests ---

func TestMigrateProject_Success(t *testing.T) {
	svc, nsRepo, memberRepo, projectRepo, userRepo, _ := newTestNamespaceServiceWithSettings()
	info := nsAdminAuthInfo()
	userRepo.addUser(model.RoleAdmin)

	fromNs := &model.Namespace{ID: uuid.New(), Slug: "source", DisplayName: "Source"}
	toNs := &model.Namespace{ID: uuid.New(), Slug: "target", DisplayName: "Target"}
	nsRepo.Create(context.Background(), fromNs)
	nsRepo.Create(context.Background(), toNs)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: fromNs.ID, UserID: info.UserID, Role: model.NamespaceRoleOwner})
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: toNs.ID, UserID: info.UserID, Role: model.NamespaceRoleOwner})

	projectRepo.projects = []model.Project{
		{ID: uuid.New(), Key: "PROJ", Name: "Test Project", NamespaceID: &fromNs.ID},
	}
	svc.SetProjectMover(&fakeProjectMover{projects: projectRepo}, &srFakeStripRecorder{})

	err := svc.MigrateProject(context.Background(), info, "PROJ", "source", "target")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	// Project should now be in target namespace
	if *projectRepo.projects[0].NamespaceID != toNs.ID {
		t.Fatal("expected project to be in target namespace")
	}
}

func TestMigrateProject_KeyCollision(t *testing.T) {
	svc, nsRepo, _, projectRepo, _, _ := newTestNamespaceServiceWithSettings()
	info := nsAdminAuthInfo()

	fromNs := &model.Namespace{ID: uuid.New(), Slug: "source", DisplayName: "Source"}
	toNs := &model.Namespace{ID: uuid.New(), Slug: "target", DisplayName: "Target"}
	nsRepo.Create(context.Background(), fromNs)
	nsRepo.Create(context.Background(), toNs)

	projectRepo.projects = []model.Project{
		{ID: uuid.New(), Key: "DUP", Name: "Source Project", NamespaceID: &fromNs.ID},
		{ID: uuid.New(), Key: "DUP", Name: "Target Project", NamespaceID: &toNs.ID},
	}

	err := svc.MigrateProject(context.Background(), info, "DUP", "source", "target")
	if !errors.Is(err, model.ErrAlreadyExists) {
		t.Fatalf("expected ErrAlreadyExists, got %v", err)
	}
}

func TestListUserNamespaces_AdminSeesAll(t *testing.T) {
	svc, nsRepo, _, _, _, _ := newTestNamespaceServiceWithSettings()
	info := nsAdminAuthInfo()

	nsRepo.Create(context.Background(), &model.Namespace{ID: uuid.New(), Slug: "ns1", DisplayName: "NS1"})
	nsRepo.Create(context.Background(), &model.Namespace{ID: uuid.New(), Slug: "ns2", DisplayName: "NS2"})

	result, err := svc.ListUserNamespaces(context.Background(), info)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(result) != 2 {
		t.Fatalf("expected 2 namespaces, got %d", len(result))
	}
}

func TestIsNamespacesEnabled_DefaultFalse(t *testing.T) {
	svc, _, _, _, _, _ := newTestNamespaceServiceWithSettings()

	enabled, err := svc.IsNamespacesEnabled(context.Background())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if enabled {
		t.Fatal("expected namespaces to be disabled by default")
	}
}

func TestIsNamespacesEnabled_Enabled(t *testing.T) {
	svc, _, _, _, _, settingsRepo := newTestNamespaceServiceWithSettings()
	enableNamespaces(settingsRepo)

	enabled, err := svc.IsNamespacesEnabled(context.Background())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !enabled {
		t.Fatal("expected namespaces to be enabled")
	}
}

func TestAddNamespaceMember_InvalidRole(t *testing.T) {
	svc, nsRepo, memberRepo, _, userRepo, _ := newTestNamespaceServiceWithSettings()
	ownerID := userRepo.addUser(model.RoleUser)
	targetID := userRepo.addUser(model.RoleUser)
	info := nsUserAuthInfo(ownerID)

	ns := &model.Namespace{ID: uuid.New(), Slug: "team", DisplayName: "Team"}
	nsRepo.Create(context.Background(), ns)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: ns.ID, UserID: ownerID, Role: model.NamespaceRoleOwner})

	_, err := svc.AddNamespaceMember(context.Background(), info, "team", targetID, "invalid-role")
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation for invalid role, got %v", err)
	}
}

// --- ListUserNamespaces with hide_non_member_projects tests ---

// mockNamespaceRepoWithMembership differentiates List (all) from ListByUser (member-only).
type mockNamespaceRepoWithMembership struct {
	*mockNamespaceRepo
	memberNamespaces []model.Namespace
}

func (r *mockNamespaceRepoWithMembership) ListByUser(_ context.Context, _ uuid.UUID) ([]model.Namespace, error) {
	return r.memberNamespaces, nil
}

// mockNamespaceUserSettingsRepo stores per-user global preferences.
type mockNamespaceUserSettingsRepo struct {
	settings map[string]*model.UserSetting // key: "userID:settingKey"
}

func newMockNamespaceUserSettingsRepo() *mockNamespaceUserSettingsRepo {
	return &mockNamespaceUserSettingsRepo{settings: make(map[string]*model.UserSetting)}
}

func (r *mockNamespaceUserSettingsRepo) Get(_ context.Context, userID uuid.UUID, _ *uuid.UUID, key string) (*model.UserSetting, error) {
	s, ok := r.settings[userID.String()+":"+key]
	if !ok {
		return nil, model.ErrNotFound
	}
	return s, nil
}

func (r *mockNamespaceUserSettingsRepo) setHideNonMember(userID uuid.UUID, hide bool) {
	r.settings[userID.String()+":hide_non_member_projects"] = &model.UserSetting{
		UserID: userID,
		Key:    "hide_non_member_projects",
		Value: json.RawMessage(func() string {
			if hide {
				return "true"
			}
			return "false"
		}()),
	}
}

func TestListUserNamespaces_AdminSeesAllWithoutPreference(t *testing.T) {
	nsRepo := &mockNamespaceRepoWithMembership{
		mockNamespaceRepo: newMockNamespaceRepo(),
		memberNamespaces:  []model.Namespace{{Slug: "mine"}},
	}
	nsRepo.Create(context.Background(), &model.Namespace{ID: uuid.New(), Slug: "mine", DisplayName: "Mine"})
	nsRepo.Create(context.Background(), &model.Namespace{ID: uuid.New(), Slug: "other", DisplayName: "Other"})

	svc := NewNamespaceService(nsRepo, newMockNamespaceMemberRepo(), newMockNamespaceProjectRepo(), newMockNamespaceProjectMemberRepo(), newMockNamespaceUserRepo(), newMockNamespaceSystemSettingsRepo(), nil, nil)
	info := nsAdminAuthInfo()

	namespaces, err := svc.ListUserNamespaces(context.Background(), info)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(namespaces) != 2 {
		t.Fatalf("expected 2 namespaces (all), got %d", len(namespaces))
	}
}

func TestListUserNamespaces_AdminHidesNonMemberNamespaces(t *testing.T) {
	nsRepo := &mockNamespaceRepoWithMembership{
		mockNamespaceRepo: newMockNamespaceRepo(),
		memberNamespaces:  []model.Namespace{{Slug: "mine"}},
	}
	nsRepo.Create(context.Background(), &model.Namespace{ID: uuid.New(), Slug: "mine", DisplayName: "Mine"})
	nsRepo.Create(context.Background(), &model.Namespace{ID: uuid.New(), Slug: "other", DisplayName: "Other"})

	userSettingsRepo := newMockNamespaceUserSettingsRepo()
	svc := NewNamespaceService(nsRepo, newMockNamespaceMemberRepo(), newMockNamespaceProjectRepo(), newMockNamespaceProjectMemberRepo(), newMockNamespaceUserRepo(), newMockNamespaceSystemSettingsRepo(), userSettingsRepo, nil)

	info := nsAdminAuthInfo()
	userSettingsRepo.setHideNonMember(info.UserID, true)

	namespaces, err := svc.ListUserNamespaces(context.Background(), info)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(namespaces) != 1 {
		t.Fatalf("expected 1 namespace (member-only), got %d", len(namespaces))
	}
	if namespaces[0].Slug != "mine" {
		t.Fatalf("expected slug 'mine', got %q", namespaces[0].Slug)
	}
}

func TestListUserNamespaces_AdminHideDisabledSeesAll(t *testing.T) {
	nsRepo := &mockNamespaceRepoWithMembership{
		mockNamespaceRepo: newMockNamespaceRepo(),
		memberNamespaces:  []model.Namespace{{Slug: "mine"}},
	}
	nsRepo.Create(context.Background(), &model.Namespace{ID: uuid.New(), Slug: "mine", DisplayName: "Mine"})
	nsRepo.Create(context.Background(), &model.Namespace{ID: uuid.New(), Slug: "other", DisplayName: "Other"})

	userSettingsRepo := newMockNamespaceUserSettingsRepo()
	svc := NewNamespaceService(nsRepo, newMockNamespaceMemberRepo(), newMockNamespaceProjectRepo(), newMockNamespaceProjectMemberRepo(), newMockNamespaceUserRepo(), newMockNamespaceSystemSettingsRepo(), userSettingsRepo, nil)

	info := nsAdminAuthInfo()
	userSettingsRepo.setHideNonMember(info.UserID, false)

	namespaces, err := svc.ListUserNamespaces(context.Background(), info)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(namespaces) != 2 {
		t.Fatalf("expected 2 namespaces (hide disabled), got %d", len(namespaces))
	}
}

// fakeProjectMover is a ProjectMover that sets the project's namespace in the
// mock project repository, or returns what the test set.
type fakeProjectMover struct {
	projects *mockNamespaceProjectRepo
	clash    []string
	stripped []model.StrippedLabel
	err      error
	calls    [][2]uuid.UUID
}

func (f *fakeProjectMover) MoveProject(ctx context.Context, projectID, toNamespaceID uuid.UUID) ([]string, []model.StrippedLabel, error) {
	f.calls = append(f.calls, [2]uuid.UUID{projectID, toNamespaceID})
	if f.err != nil || len(f.clash) > 0 {
		return f.clash, nil, f.err
	}
	if f.projects != nil {
		if err := f.projects.SetNamespaceID(ctx, projectID, toNamespaceID); err != nil {
			return nil, nil, err
		}
	}
	return nil, f.stripped, nil
}

// migrationWorld sets up project PROJ in namespace source and an empty
// namespace target, with an owner of both.
func migrationWorld(t *testing.T) (svc *NamespaceService, projectRepo *mockNamespaceProjectRepo, info *model.AuthInfo, projectID, targetID uuid.UUID) {
	t.Helper()
	svc, nsRepo, memberRepo, projectRepo, userRepo, _ := newTestNamespaceServiceWithSettings()
	info = nsAdminAuthInfo()
	userRepo.addUser(model.RoleAdmin)
	fromNs := &model.Namespace{ID: uuid.New(), Slug: "source", DisplayName: "Source"}
	toNs := &model.Namespace{ID: uuid.New(), Slug: "target", DisplayName: "Target"}
	nsRepo.Create(context.Background(), fromNs)
	nsRepo.Create(context.Background(), toNs)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: fromNs.ID, UserID: info.UserID, Role: model.NamespaceRoleOwner})
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: toNs.ID, UserID: info.UserID, Role: model.NamespaceRoleOwner})
	projectID = uuid.New()
	projectRepo.projects = []model.Project{{ID: projectID, Key: "PROJ", Name: "Test Project", NamespaceID: &fromNs.ID}}
	return svc, projectRepo, info, projectID, toNs.ID
}

func TestMigrateProject_MovesThroughTheMoverAndRecordsStrips(t *testing.T) {
	svc, projectRepo, info, projectID, targetID := migrationWorld(t)
	stripped := []model.StrippedLabel{{WorkItemID: uuid.New(), ProjectID: projectID}}
	mover := &fakeProjectMover{projects: projectRepo, stripped: stripped}
	rec := &srFakeStripRecorder{}
	svc.SetProjectMover(mover, rec)

	if err := svc.MigrateProject(context.Background(), info, "PROJ", "source", "target"); err != nil {
		t.Fatalf("MigrateProject: %v", err)
	}
	if len(mover.calls) != 1 || mover.calls[0] != [2]uuid.UUID{projectID, targetID} {
		t.Errorf("mover calls = %v, want one for the project and the target namespace", mover.calls)
	}
	if len(rec.stripped) != 1 || len(rec.stripped[0]) != 1 || rec.stripped[0][0].WorkItemID != stripped[0].WorkItemID {
		t.Errorf("recorded strips = %v, want the mover's", rec.stripped)
	}
}

func TestMigrateProject_LabelClash(t *testing.T) {
	svc, projectRepo, info, _, _ := migrationWorld(t)
	from := *projectRepo.projects[0].NamespaceID
	mover := &fakeProjectMover{projects: projectRepo, clash: []string{"urgent", "Docs"}}
	rec := &srFakeStripRecorder{}
	svc.SetProjectMover(mover, rec)
	detacher := &fakeSubItemDetacher{}
	svc.SetSubItemDetacher(detacher)

	err := svc.MigrateProject(context.Background(), info, "PROJ", "source", "target")
	var keyed *model.KeyedError
	if !errors.Is(err, model.ErrConflict) || !errors.As(err, &keyed) || keyed.Key != "project_label_clash" ||
		keyed.Params["names"] != "urgent, Docs" || keyed.Params["namespace"] != "target" {
		t.Fatalf("error = %v, want a project_label_clash conflict naming urgent, Docs and target", err)
	}
	if *projectRepo.projects[0].NamespaceID != from {
		t.Errorf("a blocked move changed the namespace")
	}
	if len(rec.stripped) != 0 || len(detacher.called) != 0 {
		t.Errorf("a blocked move recorded strips %v and detached %v", rec.stripped, detacher.called)
	}
}

func TestMigrateProject_MoverFailure(t *testing.T) {
	svc, projectRepo, info, _, _ := migrationWorld(t)
	boom := errors.New("boom")
	rec := &srFakeStripRecorder{}
	svc.SetProjectMover(&fakeProjectMover{projects: projectRepo, err: boom}, rec)
	detacher := &fakeSubItemDetacher{}
	svc.SetSubItemDetacher(detacher)

	if err := svc.MigrateProject(context.Background(), info, "PROJ", "source", "target"); !errors.Is(err, boom) {
		t.Fatalf("error = %v, want the mover's", err)
	}
	if len(rec.stripped) != 0 || len(detacher.called) != 0 {
		t.Errorf("a failed move recorded strips %v and detached %v", rec.stripped, detacher.called)
	}
}

func TestMigrateProject_RefusesWithoutMover(t *testing.T) {
	svc, projectRepo, info, _, _ := migrationWorld(t)
	from := *projectRepo.projects[0].NamespaceID
	if err := svc.MigrateProject(context.Background(), info, "PROJ", "source", "target"); err == nil {
		t.Fatal("MigrateProject succeeded with no mover configured")
	}
	if *projectRepo.projects[0].NamespaceID != from {
		t.Errorf("the project moved with no mover")
	}
}

func TestMigrateProject_DetachesCrossProjectSubItems(t *testing.T) {
	svc, nsRepo, memberRepo, projectRepo, userRepo, _ := newTestNamespaceServiceWithSettings()
	info := nsAdminAuthInfo()
	userRepo.addUser(model.RoleAdmin)

	fromNs := &model.Namespace{ID: uuid.New(), Slug: "source", DisplayName: "Source"}
	toNs := &model.Namespace{ID: uuid.New(), Slug: "target", DisplayName: "Target"}
	nsRepo.Create(context.Background(), fromNs)
	nsRepo.Create(context.Background(), toNs)
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: fromNs.ID, UserID: info.UserID, Role: model.NamespaceRoleOwner})
	memberRepo.Add(context.Background(), &model.NamespaceMember{NamespaceID: toNs.ID, UserID: info.UserID, Role: model.NamespaceRoleOwner})
	projectID := uuid.New()
	projectRepo.projects = []model.Project{{ID: projectID, Key: "PROJ", Name: "Test Project", NamespaceID: &fromNs.ID}}

	detacher := &fakeSubItemDetacher{}
	svc.SetSubItemDetacher(detacher)
	svc.SetProjectMover(&fakeProjectMover{projects: projectRepo}, &srFakeStripRecorder{})

	if err := svc.MigrateProject(context.Background(), info, "PROJ", "source", "target"); err != nil {
		t.Fatalf("MigrateProject: %v", err)
	}
	if len(detacher.called) != 1 || detacher.called[0] != projectID {
		t.Fatalf("expected DetachCrossProjectSubItems called with %s, got %v", projectID, detacher.called)
	}
}
