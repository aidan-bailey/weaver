package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MilestoneRepository defines persistence operations for milestones.
type MilestoneRepository interface {
	Create(ctx context.Context, m *model.Milestone) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.Milestone, error)
	GetByIDWithProgress(ctx context.Context, id uuid.UUID) (*model.MilestoneWithProgress, error)
	List(ctx context.Context, projectID uuid.UUID) ([]model.Milestone, error)
	ListWithProgress(ctx context.Context, projectID uuid.UUID) ([]model.MilestoneWithProgress, error)
	ListWithProgressAcross(ctx context.Context, projectIDs []uuid.UUID, page model.MilestonePage) ([]model.MilestoneWithProgress, bool, error)
	Update(ctx context.Context, m *model.Milestone) error
	Delete(ctx context.Context, id uuid.UUID) error
	Stats(ctx context.Context, milestoneID uuid.UUID) (*model.MilestoneStats, error)
}

// CreateMilestoneInput holds the input for creating a milestone.
type CreateMilestoneInput struct {
	Name        string
	Description *string
	DueDate     *time.Time
}

// UpdateMilestoneInput holds the input for updating a milestone.
type UpdateMilestoneInput struct {
	Name             *string
	Description      *string
	ClearDescription bool
	DueDate          *time.Time
	ClearDueDate     bool
	Status           *string
}

// MilestoneService handles milestone business logic and authorization.
type MilestoneService struct {
	milestones MilestoneRepository
	projects   ProjectRepository
	members    ProjectMemberRepository
	publisher  EventPublisher
	embedCache *FeatureFlagCache
}

// SetPublisher configures the event publisher for embed events.
func (s *MilestoneService) SetPublisher(p EventPublisher) {
	s.publisher = p
}

// SetEmbedCache configures the feature flag cache for semantic search indexing.
func (s *MilestoneService) SetEmbedCache(cache *FeatureFlagCache) {
	s.embedCache = cache
}

// NewMilestoneService creates a new MilestoneService.
func NewMilestoneService(milestones MilestoneRepository, projects ProjectRepository, members ProjectMemberRepository) *MilestoneService {
	return &MilestoneService{
		milestones: milestones,
		projects:   projects,
		members:    members,
	}
}

// Create creates a new milestone in the given project.
func (s *MilestoneService) Create(ctx context.Context, info *model.AuthInfo, projectKey string, input CreateMilestoneInput) (*model.MilestoneWithProgress, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID, model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
		return nil, err
	}

	if strings.TrimSpace(input.Name) == "" {
		return nil, fmt.Errorf("milestone name is required: %w", model.ErrValidation)
	}

	m := &model.Milestone{
		ID:          uuid.New(),
		ProjectID:   project.ID,
		Name:        strings.TrimSpace(input.Name),
		Description: input.Description,
		DueDate:     input.DueDate,
		Status:      model.MilestoneStatusOpen,
	}

	if err := s.milestones.Create(ctx, m); err != nil {
		return nil, fmt.Errorf("creating milestone: %w", err)
	}

	log.Ctx(ctx).Info().
		Str("milestone_id", m.ID.String()).
		Str("project_key", projectKey).
		Str("name", m.Name).
		Msg("milestone created")

	// Publish embed.index event
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeMilestone, m.ID, &project.ID)

	return s.milestones.GetByIDWithProgress(ctx, m.ID)
}

// EnsureNamed returns the project's milestone called name, creating it when
// none exists. It is a system call with no role check: Weaver, not the acting
// user, owns the decision (an agent's bot user may lack the owner or admin
// role that Create needs). The name match ignores case and milestone status,
// so a closed "Minors" milestone is reused rather than duplicated.
//
// MilestoneRepository.Create does not classify the UNIQUE (project_id, name)
// violation (it returns the driver error wrapped), so a failed create of any
// kind re-lists: if a concurrent caller created the milestone, that one is
// returned, otherwise the create error is (joined with the list error when the
// re-list failed too).
func (s *MilestoneService) EnsureNamed(ctx context.Context, projectID uuid.UUID, name, description string) (*model.Milestone, error) {
	existing, err := s.findNamed(ctx, projectID, name)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}

	m := &model.Milestone{
		ID:          uuid.New(),
		ProjectID:   projectID,
		Name:        name,
		Description: &description,
		Status:      model.MilestoneStatusOpen,
	}
	if err := s.milestones.Create(ctx, m); err != nil {
		createErr := fmt.Errorf("creating milestone %q: %w", name, err)
		existing, listErr := s.findNamed(ctx, projectID, name)
		if listErr != nil {
			return nil, errors.Join(createErr, fmt.Errorf("re-listing milestones after the failed create: %w", listErr))
		}
		if existing != nil {
			return existing, nil
		}
		return nil, createErr
	}

	log.Ctx(ctx).Info().
		Str("milestone_id", m.ID.String()).
		Str("project_id", projectID.String()).
		Str("name", m.Name).
		Msg("milestone created")

	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeMilestone, m.ID, &projectID)

	return m, nil
}

// findNamed returns the project's milestone whose name equals name ignoring
// case, or nil when there is none.
func (s *MilestoneService) findNamed(ctx context.Context, projectID uuid.UUID, name string) (*model.Milestone, error) {
	list, err := s.milestones.List(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing milestones: %w", err)
	}
	for i := range list {
		if strings.EqualFold(list[i].Name, name) {
			return &list[i], nil
		}
	}
	return nil, nil
}

// Get returns a milestone with progress by ID.
func (s *MilestoneService) Get(ctx context.Context, info *model.AuthInfo, projectKey string, milestoneID uuid.UUID) (*model.MilestoneWithProgress, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	mp, err := s.milestones.GetByIDWithProgress(ctx, milestoneID)
	if err != nil {
		return nil, err
	}

	if mp.ProjectID != project.ID {
		return nil, model.ErrNotFound
	}

	return mp, nil
}

// List returns all milestones with progress for a project.
func (s *MilestoneService) List(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.MilestoneWithProgress, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	return s.milestones.ListWithProgress(ctx, project.ID)
}

// ListAcross returns one page of milestones with progress across every project
// in scope. The scope is the authorization boundary (built by
// ProjectService.ResolveScope), so no per-project membership check runs here.
func (s *MilestoneService) ListAcross(ctx context.Context, scope *model.ProjectScope, page model.MilestonePage) ([]model.MilestoneWithProgress, bool, error) {
	if len(scope.Projects) == 0 {
		return []model.MilestoneWithProgress{}, false, nil
	}
	return s.milestones.ListWithProgressAcross(ctx, scope.IDs(), page)
}

// Update modifies a milestone.
func (s *MilestoneService) Update(ctx context.Context, info *model.AuthInfo, projectKey string, milestoneID uuid.UUID, input UpdateMilestoneInput) (*model.MilestoneWithProgress, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID, model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
		return nil, err
	}

	m, err := s.milestones.GetByID(ctx, milestoneID)
	if err != nil {
		return nil, err
	}

	if m.ProjectID != project.ID {
		return nil, model.ErrNotFound
	}

	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return nil, fmt.Errorf("milestone name cannot be empty: %w", model.ErrValidation)
		}
		m.Name = name
	}

	if input.ClearDescription {
		m.Description = nil
	} else if input.Description != nil {
		m.Description = input.Description
	}

	if input.ClearDueDate {
		m.DueDate = nil
	} else if input.DueDate != nil {
		m.DueDate = input.DueDate
	}

	if input.Status != nil {
		if !isValidMilestoneStatus(*input.Status) {
			return nil, fmt.Errorf("invalid milestone status %q: %w", *input.Status, model.ErrValidation)
		}
		m.Status = *input.Status
	}

	if err := s.milestones.Update(ctx, m); err != nil {
		return nil, fmt.Errorf("updating milestone: %w", err)
	}

	// Reindex milestone embedding
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeMilestone, m.ID, &project.ID)

	return s.milestones.GetByIDWithProgress(ctx, m.ID)
}

// Delete removes a milestone.
func (s *MilestoneService) Delete(ctx context.Context, info *model.AuthInfo, projectKey string, milestoneID uuid.UUID) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return err
	}

	if err := s.requireRole(ctx, info, project.ID, model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
		return err
	}

	m, err := s.milestones.GetByID(ctx, milestoneID)
	if err != nil {
		return err
	}

	if m.ProjectID != project.ID {
		return model.ErrNotFound
	}

	if err := s.milestones.Delete(ctx, milestoneID); err != nil {
		return err
	}

	// Delete milestone embedding
	publishEmbedDelete(ctx, s.publisher, s.embedCache, model.EntityTypeMilestone, milestoneID)

	return nil
}

// Stats returns aggregate statistics for a milestone's work items.
func (s *MilestoneService) Stats(ctx context.Context, info *model.AuthInfo, projectKey string, milestoneID uuid.UUID) (*model.MilestoneStats, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	m, err := s.milestones.GetByID(ctx, milestoneID)
	if err != nil {
		return nil, err
	}

	if m.ProjectID != project.ID {
		return nil, model.ErrNotFound
	}

	return s.milestones.Stats(ctx, milestoneID)
}

func (s *MilestoneService) requireMembership(ctx context.Context, info *model.AuthInfo, projectID uuid.UUID) error {
	if info.GlobalRole == model.RoleAdmin {
		return nil
	}
	_, err := s.members.GetByProjectAndUser(ctx, projectID, info.UserID)
	if err != nil {
		if err == model.ErrNotFound {
			return model.ErrNotFound
		}
		return fmt.Errorf("checking membership: %w", err)
	}
	return nil
}

func (s *MilestoneService) requireRole(ctx context.Context, info *model.AuthInfo, projectID uuid.UUID, allowedRoles ...string) error {
	if info.GlobalRole == model.RoleAdmin {
		return nil
	}
	member, err := s.members.GetByProjectAndUser(ctx, projectID, info.UserID)
	if err != nil {
		if err == model.ErrNotFound {
			return model.ErrNotFound
		}
		return fmt.Errorf("checking membership: %w", err)
	}
	for _, role := range allowedRoles {
		if member.Role == role {
			return nil
		}
	}
	return model.ErrForbidden
}

func isValidMilestoneStatus(s string) bool {
	switch s {
	case model.MilestoneStatusOpen, model.MilestoneStatusClosed:
		return true
	}
	return false
}
