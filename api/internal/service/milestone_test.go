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

func newTestMilestoneService() (*MilestoneService, *mockMilestoneRepo, *mockProjectRepo, *mockProjectMemberRepo) {
	milestoneRepo := newMockMilestoneRepo()
	projectRepo := newMockProjectRepo()
	memberRepo := newMockProjectMemberRepo()
	svc := NewMilestoneService(milestoneRepo, projectRepo, memberRepo)
	return svc, milestoneRepo, projectRepo, memberRepo
}

func setupMilestoneProject(t *testing.T, projectRepo *mockProjectRepo, memberRepo *mockProjectMemberRepo, info *model.AuthInfo, role string) *model.Project {
	t.Helper()
	project := &model.Project{
		ID:   uuid.New(),
		Name: "Test Project",
		Key:  "MILE",
	}
	projectRepo.Create(context.Background(), project)
	memberRepo.Add(context.Background(), &model.ProjectMember{
		ID:        uuid.New(),
		ProjectID: project.ID,
		UserID:    info.UserID,
		Role:      role,
	})
	return project
}

func validCreateMilestoneInput() CreateMilestoneInput {
	return CreateMilestoneInput{
		Name: "v1.0",
	}
}

// --- Tests ---

func TestMilestoneCreate_Success(t *testing.T) {
	svc, _, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	mp, err := svc.Create(context.Background(), info, "MILE", validCreateMilestoneInput())
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if mp.Name != "v1.0" {
		t.Fatalf("expected name 'v1.0', got %s", mp.Name)
	}
	if mp.Status != model.MilestoneStatusOpen {
		t.Fatalf("expected status 'open', got %s", mp.Status)
	}
}

func TestMilestoneCreate_WithDueDate(t *testing.T) {
	svc, _, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	dueDate := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	input := CreateMilestoneInput{
		Name:    "v2.0",
		DueDate: &dueDate,
	}

	mp, err := svc.Create(context.Background(), info, "MILE", input)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if mp.DueDate == nil {
		t.Fatal("expected due date to be set")
	}
}

func TestMilestoneCreate_EmptyName(t *testing.T) {
	svc, _, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	input := CreateMilestoneInput{Name: ""}
	_, err := svc.Create(context.Background(), info, "MILE", input)
	if err == nil {
		t.Fatal("expected validation error for empty name")
	}
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation, got %v", err)
	}
}

func TestMilestoneCreate_MemberForbidden(t *testing.T) {
	svc, _, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleMember)

	_, err := svc.Create(context.Background(), info, "MILE", validCreateMilestoneInput())
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestMilestoneCreate_AdminAllowed(t *testing.T) {
	svc, _, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleAdmin)

	_, err := svc.Create(context.Background(), info, "MILE", validCreateMilestoneInput())
	if err != nil {
		t.Fatalf("expected no error for admin, got %v", err)
	}
}

func TestMilestoneGet_Success(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleMember)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	result, err := svc.Get(context.Background(), info, "MILE", m.ID)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if result.Name != "v1.0" {
		t.Fatalf("expected name 'v1.0', got %s", result.Name)
	}
}

func TestMilestoneGet_WrongProject(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleMember)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: uuid.New(), // different project
		Name:      "Other",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	_, err := svc.Get(context.Background(), info, "MILE", m.ID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for wrong project, got %v", err)
	}
}

func TestMilestoneList_Success(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleMember)

	milestoneRepo.Create(context.Background(), &model.Milestone{
		ID: uuid.New(), ProjectID: project.ID, Name: "v1.0", Status: model.MilestoneStatusOpen,
	})
	milestoneRepo.Create(context.Background(), &model.Milestone{
		ID: uuid.New(), ProjectID: project.ID, Name: "v2.0", Status: model.MilestoneStatusOpen,
	})

	milestones, err := svc.List(context.Background(), info, "MILE")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(milestones) != 2 {
		t.Fatalf("expected 2 milestones, got %d", len(milestones))
	}
}

func TestMilestoneUpdate_Success(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	newName := "v1.1"
	updated, err := svc.Update(context.Background(), info, "MILE", m.ID, UpdateMilestoneInput{
		Name: &newName,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.Name != "v1.1" {
		t.Fatalf("expected name 'v1.1', got %s", updated.Name)
	}
}

func TestMilestoneUpdate_CloseStatus(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	closed := model.MilestoneStatusClosed
	updated, err := svc.Update(context.Background(), info, "MILE", m.ID, UpdateMilestoneInput{
		Status: &closed,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if updated.Status != model.MilestoneStatusClosed {
		t.Fatalf("expected status 'closed', got %s", updated.Status)
	}
}

func TestMilestoneUpdate_InvalidStatus(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	invalid := "invalid"
	_, err := svc.Update(context.Background(), info, "MILE", m.ID, UpdateMilestoneInput{
		Status: &invalid,
	})
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("expected ErrValidation, got %v", err)
	}
}

func TestMilestoneDelete_Success(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	err := svc.Delete(context.Background(), info, "MILE", m.ID)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	_, err = milestoneRepo.GetByID(context.Background(), m.ID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected milestone to be deleted")
	}
}

func TestMilestoneDelete_MemberForbidden(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleMember)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	err := svc.Delete(context.Background(), info, "MILE", m.ID)
	if !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}

func TestMilestoneUpdate_AllFields(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	newName := "v2.0"
	desc := "Release milestone"
	due := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	updated, err := svc.Update(context.Background(), info, "MILE", m.ID, UpdateMilestoneInput{
		Name:        &newName,
		Description: &desc,
		DueDate:     &due,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Name != "v2.0" {
		t.Fatalf("expected name 'v2.0', got %s", updated.Name)
	}
	if updated.Description == nil || *updated.Description != "Release milestone" {
		t.Fatal("expected description to be set")
	}
}

func TestMilestoneUpdate_ClearFields(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	desc := "desc"
	due := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	m := &model.Milestone{
		ID:          uuid.New(),
		ProjectID:   project.ID,
		Name:        "v1.0",
		Description: &desc,
		DueDate:     &due,
		Status:      model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	updated, err := svc.Update(context.Background(), info, "MILE", m.ID, UpdateMilestoneInput{
		ClearDescription: true,
		ClearDueDate:     true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Description != nil {
		t.Fatal("expected description to be cleared")
	}
	if updated.DueDate != nil {
		t.Fatal("expected due date to be cleared")
	}
}

func TestMilestoneUpdate_EmptyName(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	empty := "   "
	_, err := svc.Update(context.Background(), info, "MILE", m.ID, UpdateMilestoneInput{
		Name: &empty,
	})
	if err == nil {
		t.Fatal("expected error for empty name")
	}
}

func TestMilestoneUpdate_WrongProject(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleOwner)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: uuid.New(), // different project
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	newName := "Hacked"
	_, err := svc.Update(context.Background(), info, "MILE", m.ID, UpdateMilestoneInput{
		Name: &newName,
	})
	if err != model.ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestMilestoneList_AdminBypass(t *testing.T) {
	svc, milestoneRepo, projectRepo, _ := newTestMilestoneService()
	admin := adminAuthInfo()

	project := &model.Project{ID: uuid.New(), Name: "Test", Key: "MILE"}
	projectRepo.Create(context.Background(), project)

	milestoneRepo.Create(context.Background(), &model.Milestone{
		ID: uuid.New(), ProjectID: project.ID, Name: "v1", Status: model.MilestoneStatusOpen,
	})

	milestones, err := svc.List(context.Background(), admin, "MILE")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(milestones) != 1 {
		t.Fatalf("expected 1 milestone, got %d", len(milestones))
	}
}

func TestMilestoneGet_AdminBypass(t *testing.T) {
	svc, milestoneRepo, projectRepo, _ := newTestMilestoneService()
	admin := adminAuthInfo()

	project := &model.Project{ID: uuid.New(), Name: "Test", Key: "MILE"}
	projectRepo.Create(context.Background(), project)

	m := &model.Milestone{
		ID: uuid.New(), ProjectID: project.ID, Name: "v1", Status: model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	result, err := svc.Get(context.Background(), admin, "MILE", m.ID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Name != "v1" {
		t.Fatalf("expected name 'v1', got %s", result.Name)
	}
}

func TestMilestoneStats_Success(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	project := setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleMember)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	stats, err := svc.Stats(context.Background(), info, "MILE", m.ID)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if stats == nil {
		t.Fatal("expected stats to be non-nil")
	}
	if stats.ByType == nil || stats.ByPriority == nil || stats.ByLabel == nil {
		t.Fatal("expected all stats maps to be initialized")
	}
}

func TestMilestoneStats_WrongProject(t *testing.T) {
	svc, milestoneRepo, projectRepo, memberRepo := newTestMilestoneService()
	info := userAuthInfo()
	setupMilestoneProject(t, projectRepo, memberRepo, info, model.ProjectRoleMember)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: uuid.New(), // different project
		Name:      "Other",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	_, err := svc.Stats(context.Background(), info, "MILE", m.ID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for wrong project, got %v", err)
	}
}

func TestMilestoneStats_NonMemberDenied(t *testing.T) {
	svc, milestoneRepo, projectRepo, _ := newTestMilestoneService()
	info := userAuthInfo()

	project := &model.Project{ID: uuid.New(), Name: "Test", Key: "MILE"}
	projectRepo.Create(context.Background(), project)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	_, err := svc.Stats(context.Background(), info, "MILE", m.ID)
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for non-member, got %v", err)
	}
}

func TestMilestoneStats_AdminBypass(t *testing.T) {
	svc, milestoneRepo, projectRepo, _ := newTestMilestoneService()
	admin := adminAuthInfo()

	project := &model.Project{ID: uuid.New(), Name: "Test", Key: "MILE"}
	projectRepo.Create(context.Background(), project)

	m := &model.Milestone{
		ID:        uuid.New(),
		ProjectID: project.ID,
		Name:      "v1.0",
		Status:    model.MilestoneStatusOpen,
	}
	milestoneRepo.Create(context.Background(), m)

	stats, err := svc.Stats(context.Background(), admin, "MILE", m.ID)
	if err != nil {
		t.Fatalf("expected no error for admin, got %v", err)
	}
	if stats == nil {
		t.Fatal("expected stats to be non-nil")
	}
}

// --- EnsureNamed ---

// scriptedMilestoneRepo wraps the shared mock to fail or observe specific calls.
type scriptedMilestoneRepo struct {
	*mockMilestoneRepo
	creates   []*model.Milestone
	createErr error
	// onCreateFail runs before a failing Create returns, to simulate a
	// concurrent caller winning the race.
	onCreateFail func()
	listErr      error
}

func (r *scriptedMilestoneRepo) Create(ctx context.Context, m *model.Milestone) error {
	r.creates = append(r.creates, m)
	if r.createErr != nil {
		if r.onCreateFail != nil {
			r.onCreateFail()
		}
		return r.createErr
	}
	return r.mockMilestoneRepo.Create(ctx, m)
}

func (r *scriptedMilestoneRepo) List(ctx context.Context, projectID uuid.UUID) ([]model.Milestone, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	return r.mockMilestoneRepo.List(ctx, projectID)
}

func newEnsureNamedService() (*MilestoneService, *scriptedMilestoneRepo) {
	repo := &scriptedMilestoneRepo{mockMilestoneRepo: newMockMilestoneRepo()}
	svc := NewMilestoneService(repo, newMockProjectRepo(), newMockProjectMemberRepo())
	return svc, repo
}

func seedMilestone(repo *mockMilestoneRepo, projectID uuid.UUID, name, status string) *model.Milestone {
	m := &model.Milestone{ID: uuid.New(), ProjectID: projectID, Name: name, Status: status}
	repo.milestones[m.ID] = m
	return m
}

func TestMilestoneEnsureNamed_ReusesCaseInsensitive(t *testing.T) {
	svc, repo := newEnsureNamedService()
	projectID := uuid.New()
	existing := seedMilestone(repo.mockMilestoneRepo, projectID, "minors", model.MilestoneStatusOpen)

	got, err := svc.EnsureNamed(context.Background(), projectID, "Minors", "desc")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if got.ID != existing.ID {
		t.Fatalf("expected existing milestone %s, got %s", existing.ID, got.ID)
	}
	if len(repo.creates) != 0 {
		t.Fatalf("expected no create, got %d", len(repo.creates))
	}
}

func TestMilestoneEnsureNamed_ReusesClosed(t *testing.T) {
	svc, repo := newEnsureNamedService()
	projectID := uuid.New()
	existing := seedMilestone(repo.mockMilestoneRepo, projectID, "Minors", model.MilestoneStatusClosed)

	got, err := svc.EnsureNamed(context.Background(), projectID, "Minors", "desc")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if got.ID != existing.ID || got.Status != model.MilestoneStatusClosed {
		t.Fatalf("expected the closed milestone back, got %+v", got)
	}
	if len(repo.creates) != 0 {
		t.Fatalf("expected no create, got %d", len(repo.creates))
	}
}

func TestMilestoneEnsureNamed_IgnoresOtherProjects(t *testing.T) {
	svc, repo := newEnsureNamedService()
	projectID := uuid.New()
	seedMilestone(repo.mockMilestoneRepo, uuid.New(), "Minors", model.MilestoneStatusOpen)

	got, err := svc.EnsureNamed(context.Background(), projectID, "Minors", "desc")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if got.ProjectID != projectID || len(repo.creates) != 1 {
		t.Fatalf("expected a new milestone in the project, got %+v (%d creates)", got, len(repo.creates))
	}
}

func TestMilestoneEnsureNamed_CreatesAndIndexes(t *testing.T) {
	svc, repo := newEnsureNamedService()
	pub := &mockPublisher{}
	settings := &mockFlagSettings{settings: map[string]*model.SystemSetting{
		"test_flag": {Key: "test_flag", Value: []byte("true")},
	}}
	svc.SetPublisher(pub)
	svc.SetEmbedCache(NewFeatureFlagCache("test_flag", time.Hour, settings))
	projectID := uuid.New()

	got, err := svc.EnsureNamed(context.Background(), projectID, "Minors", "Small follow-ups")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(repo.creates) != 1 {
		t.Fatalf("expected one create, got %d", len(repo.creates))
	}
	c := repo.creates[0]
	if c.ProjectID != projectID || c.Name != "Minors" || c.Status != model.MilestoneStatusOpen {
		t.Fatalf("unexpected created milestone %+v", c)
	}
	if c.Description == nil || *c.Description != "Small follow-ups" {
		t.Fatalf("expected description %q, got %v", "Small follow-ups", c.Description)
	}
	if got.ID != c.ID {
		t.Fatalf("expected the created milestone returned, got %s", got.ID)
	}

	pub.mu.Lock()
	defer pub.mu.Unlock()
	if len(pub.events) != 1 || pub.events[0].subject != "embed.index" {
		t.Fatalf("expected one embed.index event, got %+v", pub.events)
	}
	evt, ok := pub.events[0].payload.(model.EmbedIndexEvent)
	if !ok || evt.EntityType != model.EntityTypeMilestone || evt.EntityID != c.ID {
		t.Fatalf("unexpected embed.index payload %+v", pub.events[0].payload)
	}
}

func TestMilestoneEnsureNamed_ConflictRelists(t *testing.T) {
	svc, repo := newEnsureNamedService()
	projectID := uuid.New()
	var winner *model.Milestone
	repo.createErr = fmt.Errorf("inserting milestone: %w", model.ErrConflict)
	repo.onCreateFail = func() {
		winner = seedMilestone(repo.mockMilestoneRepo, projectID, "Minors", model.MilestoneStatusOpen)
	}

	got, err := svc.EnsureNamed(context.Background(), projectID, "Minors", "desc")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if got.ID != winner.ID {
		t.Fatalf("expected the concurrent milestone %s, got %s", winner.ID, got.ID)
	}
}

func TestMilestoneEnsureNamed_UnclassifiedCreateErrorRelists(t *testing.T) {
	// The real repository returns the driver's unique violation unclassified.
	svc, repo := newEnsureNamedService()
	projectID := uuid.New()
	var winner *model.Milestone
	repo.createErr = errors.New("pq: duplicate key value violates unique constraint")
	repo.onCreateFail = func() {
		winner = seedMilestone(repo.mockMilestoneRepo, projectID, "Minors", model.MilestoneStatusOpen)
	}

	got, err := svc.EnsureNamed(context.Background(), projectID, "Minors", "desc")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if got.ID != winner.ID {
		t.Fatalf("expected the concurrent milestone %s, got %s", winner.ID, got.ID)
	}
}

func TestMilestoneEnsureNamed_CreateErrorWithNoMatch(t *testing.T) {
	svc, repo := newEnsureNamedService()
	boom := errors.New("db down")
	repo.createErr = boom

	_, err := svc.EnsureNamed(context.Background(), uuid.New(), "Minors", "desc")
	if !errors.Is(err, boom) {
		t.Fatalf("expected wrapped create error, got %v", err)
	}
}

func TestMilestoneEnsureNamed_ConflictWithNoMatch(t *testing.T) {
	svc, repo := newEnsureNamedService()
	repo.createErr = model.ErrConflict

	_, err := svc.EnsureNamed(context.Background(), uuid.New(), "Minors", "desc")
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("expected the conflict error when nothing matches, got %v", err)
	}
}

func TestMilestoneEnsureNamed_CreateAndRelistBothFail(t *testing.T) {
	svc, repo := newEnsureNamedService()
	listBoom := errors.New("db down")
	repo.createErr = fmt.Errorf("inserting milestone: %w", model.ErrConflict)
	repo.onCreateFail = func() { repo.listErr = listBoom } // the first list succeeded; the re-list fails

	_, err := svc.EnsureNamed(context.Background(), uuid.New(), "Minors", "desc")
	if !errors.Is(err, model.ErrConflict) {
		t.Errorf("expected the create error (ErrConflict) in %v", err)
	}
	if !errors.Is(err, listBoom) {
		t.Errorf("expected the re-list error in %v", err)
	}
}

func TestMilestoneEnsureNamed_ListError(t *testing.T) {
	svc, repo := newEnsureNamedService()
	boom := errors.New("db down")
	repo.listErr = boom

	_, err := svc.EnsureNamed(context.Background(), uuid.New(), "Minors", "desc")
	if !errors.Is(err, boom) {
		t.Fatalf("expected wrapped list error, got %v", err)
	}
	if len(repo.creates) != 0 {
		t.Fatalf("expected no create after a list error, got %d", len(repo.creates))
	}
}
