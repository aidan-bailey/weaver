package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/storage"
)

// WorkItemRepository defines persistence operations for work items.
type WorkItemRepository interface {
	Create(ctx context.Context, item *model.WorkItem) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.WorkItem, error)
	GetByProjectAndNumber(ctx context.Context, projectID uuid.UUID, itemNumber int) (*model.WorkItem, error)
	List(ctx context.Context, projectID uuid.UUID, filter *model.WorkItemFilter) (*model.WorkItemList, error)
	Update(ctx context.Context, item *model.WorkItem) error
	Delete(ctx context.Context, id uuid.UUID) error
	TouchUpdatedAt(ctx context.Context, id uuid.UUID) error
	ListSubItems(ctx context.Context, parentID uuid.UUID) ([]model.SubItemDetail, error)
	GetSubItemSummaries(ctx context.Context, parentIDs []uuid.UUID) (map[uuid.UUID]model.SubItemSummary, error)
	GetBlockerSummaries(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]model.BlockerSummary, error)
	GetParentSummaries(ctx context.Context, childIDs []uuid.UUID) (map[uuid.UUID]model.ParentSummary, error)
	CategoriesFor(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]string, error)
	GetAncestorChain(ctx context.Context, itemID uuid.UUID) ([]uuid.UUID, error)
	GetMaxDescendantDepth(ctx context.Context, itemID uuid.UUID) (int, error)
	CountIncompleteDescendants(ctx context.Context, itemID uuid.UUID) (int, error)
	NextSubItemPosition(ctx context.Context, parentID uuid.UUID) (int, error)
	SetParent(ctx context.Context, childID uuid.UUID, parentID *uuid.UUID, position int) error
	ReorderSubItems(ctx context.Context, parentID uuid.UUID, orderedIDs []uuid.UUID) error
	DetachDirectChildren(ctx context.Context, parentID uuid.UUID) ([]model.WorkItem, error)
	DetachCrossProjectLinksForProject(ctx context.Context, projectID uuid.UUID) ([]model.DetachedSubItemLink, error)
	CreateWithParentDescriptionUpdate(ctx context.Context, child *model.WorkItem, parentID uuid.UUID, expectedOldDesc *string, rewriteFn func(displayID string) (string, error)) (string, error)
}

// WorkItemEventRepository defines persistence operations for work item events.
type WorkItemEventRepository interface {
	Create(ctx context.Context, event *model.WorkItemEvent) error
	ListByWorkItem(ctx context.Context, workItemID uuid.UUID) ([]model.WorkItemEvent, error)
	ListByWorkItemFiltered(ctx context.Context, workItemID uuid.UUID, visibility string) ([]model.WorkItemEventWithActor, error)
}

// CommentRepository defines persistence operations for comments.
type CommentRepository interface {
	Create(ctx context.Context, comment *model.Comment) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.Comment, error)
	ListByWorkItem(ctx context.Context, workItemID uuid.UUID, visibility string) ([]model.Comment, error)
	ListInlineByWorkItem(ctx context.Context, workItemID uuid.UUID) ([]model.Comment, error)
	Update(ctx context.Context, comment *model.Comment) error
	UpdateAnchor(ctx context.Context, commentID uuid.UUID, anchor *model.CommentAnchor) error
	Delete(ctx context.Context, id uuid.UUID) error
}

// DescriptionRevisionRepository persists work item description revisions.
type DescriptionRevisionRepository interface {
	Create(ctx context.Context, rev *model.DescriptionRevision) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.DescriptionRevision, error)
	GetLatest(ctx context.Context, workItemID uuid.UUID) (*model.DescriptionRevision, error)
	ListByWorkItem(ctx context.Context, workItemID uuid.UUID) ([]model.DescriptionRevision, error)
}

// WorkItemRelationRepository defines persistence operations for work item relations.
type WorkItemRelationRepository interface {
	Create(ctx context.Context, relation *model.WorkItemRelation) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.WorkItemRelation, error)
	ListByWorkItem(ctx context.Context, workItemID uuid.UUID) ([]model.WorkItemRelation, error)
	ListByWorkItemWithDetails(ctx context.Context, workItemID uuid.UUID) ([]model.WorkItemRelationWithDetails, error)
	// ListTouchingItems returns the relations with an end in itemIDs, with both
	// ends' items, in (created_at, id) order. A relation whose end, or its
	// project, is soft-deleted is left out.
	ListTouchingItems(ctx context.Context, itemIDs []uuid.UUID) ([]model.RelationWithEnds, error)
	Delete(ctx context.Context, id uuid.UUID) error
	// BlockingEdgeExists reports whether blockerID blocks blockedID, in either spelling.
	BlockingEdgeExists(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error)
	// BlockingPathExists reports whether toID is reachable from fromID along
	// blocker -> blocked edges, whatever the items' status, and whether the walk
	// hit maxDepth with edges still left to follow.
	BlockingPathExists(ctx context.Context, fromID, toID uuid.UUID, maxDepth int) (found, depthExceeded bool, err error)
	// ListOpenBlockers returns the open items that block blockedID.
	ListOpenBlockers(ctx context.Context, blockedID uuid.UUID) ([]model.BlockerRef, error)
	// ListUnblockedBy returns the open items blockerID blocks that have no open blocker left.
	ListUnblockedBy(ctx context.Context, blockerID uuid.UUID) ([]model.UnblockedItem, error)
}

// AttachmentRepository defines persistence operations for attachments.
type AttachmentRepository interface {
	Create(ctx context.Context, attachment *model.Attachment) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.Attachment, error)
	ListByWorkItem(ctx context.Context, workItemID uuid.UUID) ([]model.Attachment, error)
	UpdateComment(ctx context.Context, id uuid.UUID, comment string) error
	Delete(ctx context.Context, id uuid.UUID) error
}

// TimeEntryRepository defines persistence operations for time entries.
type TimeEntryRepository interface {
	Create(ctx context.Context, entry *model.TimeEntry) error
	GetByID(ctx context.Context, id uuid.UUID) (*model.TimeEntry, error)
	ListByWorkItem(ctx context.Context, workItemID uuid.UUID) ([]model.TimeEntry, error)
	Update(ctx context.Context, entry *model.TimeEntry) error
	Delete(ctx context.Context, id uuid.UUID) error
	SumByWorkItem(ctx context.Context, workItemID uuid.UUID) (int, error)
}

// WatcherRepository defines persistence operations for work item watchers.
type WatcherRepository interface {
	Create(ctx context.Context, watcher *model.WorkItemWatcher) error
	Delete(ctx context.Context, workItemID, userID uuid.UUID) error
	ListByWorkItem(ctx context.Context, workItemID uuid.UUID) ([]model.WorkItemWatcherWithUser, error)
	CountByWorkItem(ctx context.Context, workItemID uuid.UUID) (int, error)
	IsWatching(ctx context.Context, workItemID, userID uuid.UUID) (bool, error)
	ListWatchedItemIDs(ctx context.Context, userID uuid.UUID, projectID *uuid.UUID) ([]uuid.UUID, error)
	RemoveByProjectID(ctx context.Context, projectID uuid.UUID) (int, error)
}

// SLANotificationRepository tracks which SLA breach notifications have been sent.
type SLANotificationRepository interface {
	RecordSent(ctx context.Context, workItemID uuid.UUID, statusName string, level, thresholdPct int) error
	HasBeenSent(ctx context.Context, workItemID uuid.UUID, statusName string, level, thresholdPct int) (bool, error)
	ClearForStatus(ctx context.Context, workItemID uuid.UUID, statusName string) error
}

// EventPublisher publishes async events (e.g. notifications) to a message broker.
type EventPublisher interface {
	Publish(subject string, data any) error
}

// CreateWorkItemInput holds the input for creating a work item.
type CreateWorkItemInput struct {
	Type          string
	Title         string
	Description   *string
	Priority      string
	Status        string // optional initial status; must be an open status of the item's workflow
	AssigneeID    *uuid.UUID
	Labels        []string
	Complexity    *string
	ParentID      *uuid.UUID
	QueueID       *uuid.UUID
	MilestoneID   *uuid.UUID
	Visibility    string
	DueDate       *time.Time
	CustomFields  map[string]interface{}
	WatcherIDs    []uuid.UUID
	RepositoryIDs []uuid.UUID // source repositories to link; each must be assigned to the project
	// GitHubIssues are copied issues to link, each of a repository assigned to
	// the project. A system API key may not send any.
	GitHubIssues []model.GitHubIssueRef
}

// UpdateWorkItemInput holds the input for updating a work item.
type UpdateWorkItemInput struct {
	Title            *string
	Description      *string
	ClearDescription bool
	Status           *string
	Priority         *string
	Type             *string
	AssigneeID       *uuid.UUID
	ClearAssignee    bool
	Labels           *[]string
	Complexity       *string
	ClearComplexity  bool
	Visibility       *string
	DueDate          *time.Time
	ClearDueDate     bool
	ParentID         *uuid.UUID
	ClearParent      bool
	QueueID          *uuid.UUID
	ClearQueue       bool
	MilestoneID      *uuid.UUID
	ClearMilestone   bool
	EstimatedSeconds *int
	ClearEstimate    bool
	CustomFields     map[string]interface{}
	// RunTransitionActions asks UpdateWithWarnings to run the transition's
	// actions after a status change. Only a person's move sets it.
	RunTransitionActions bool
}

// CreateTimeEntryInput holds the input for logging a time entry.
type CreateTimeEntryInput struct {
	StartedAt       time.Time
	DurationSeconds int
	Description     string
}

// UpdateTimeEntryInput holds the input for updating a time entry.
type UpdateTimeEntryInput struct {
	StartedAt        *time.Time
	DurationSeconds  *int
	Description      *string
	ClearDescription bool
}

// CreateCommentInput holds the input for creating a comment.
//
// ID fixes the new comment's ID, which lets a caller that may retry (the
// transition output worker) tell whether an earlier attempt's insert landed.
// A zero ID means a fresh UUIDv7; the handler never sets it.
type CreateCommentInput struct {
	ID         uuid.UUID
	Body       string
	Visibility string
}

// CreateRelationInput holds the input for creating a relation.
type CreateRelationInput struct {
	TargetDisplayID string
	RelationType    string
}

// CreateAttachmentInput holds the input for uploading an attachment.
type CreateAttachmentInput struct {
	Filename    string
	ContentType string
	Size        int64
	Comment     string
	Reader      io.Reader
}

// RelationWithDisplay is a relation enriched with display IDs and titles.
type RelationWithDisplay struct {
	model.WorkItemRelation
	SourceDisplayID      string
	SourceTitle          string
	SourceStatus         string
	SourceStatusCategory string
	SourcePriority       string
	TargetDisplayID      string
	TargetTitle          string
	TargetStatus         string
	TargetStatusCategory string
	TargetPriority       string
}

// WorkItemService handles work item business logic and authorization.
// AgentSessionEnder ends a work item's loom agent session
// (*AgentSessionService).
type AgentSessionEnder interface {
	EndForItem(ctx context.Context, workItemID uuid.UUID) error
}

type WorkItemService struct {
	items            WorkItemRepository
	events           WorkItemEventRepository
	comments         CommentRepository
	revisions        DescriptionRevisionRepository
	relations        WorkItemRelationRepository
	attachments      AttachmentRepository
	timeEntries      TimeEntryRepository
	watchers         WatcherRepository
	projects         ProjectRepository
	members          ProjectMemberRepository
	users            UserReader
	workflows        WorkflowRepository
	typeWorkflows    ProjectTypeWorkflowRepository
	queues           QueueRepository
	milestones       MilestoneRepository
	sla              SLARepository
	slaService       *SLAService
	slaNotifications SLANotificationRepository
	fileStorage      storage.Storage
	maxUploadSize    int64
	publisher        EventPublisher
	embedCache       *FeatureFlagCache
	agentSessions    AgentSessionEnder
	trigger          TransitionTrigger
	repoLinks        WorkItemSourceRepoRepository
	repoCatalog      WorkItemSourceRepoCatalog
	repoAssignments  WorkItemSourceRepoAssignments
	issueLinks       WorkItemGitHubIssueLinks
	issueLookup      WorkItemGitHubIssueLookup
	labels           WorkItemLabelStore

	// itemCheckCache gates the item_check.mark events of relation and parent changes.
	itemCheckCache *FeatureFlagCache
	// findings reads and changes the findings item checks store.
	findings ItemFindingStore
}

// WorkItemServiceOption configures a WorkItemService at construction time.
// See the functional-options pattern: https://dave.cheney.net/2014/10/17/functional-options-for-friendly-apis
type WorkItemServiceOption func(*WorkItemService)

// WithWorkItemRepos sets the core work-item repositories.
func WithWorkItemRepos(
	items WorkItemRepository,
	events WorkItemEventRepository,
	comments CommentRepository,
	relations WorkItemRelationRepository,
	attachments AttachmentRepository,
	timeEntries TimeEntryRepository,
	watchers WatcherRepository,
) WorkItemServiceOption {
	return func(s *WorkItemService) {
		s.items = items
		s.events = events
		s.comments = comments
		s.relations = relations
		s.attachments = attachments
		s.timeEntries = timeEntries
		s.watchers = watchers
	}
}

// WithProjectContext sets project / workflow / queue / milestone repositories
// used for cross-entity validation and lookups.
func WithProjectContext(
	projects ProjectRepository,
	members ProjectMemberRepository,
	workflows WorkflowRepository,
	typeWorkflows ProjectTypeWorkflowRepository,
	queues QueueRepository,
	milestones MilestoneRepository,
	users UserReader,
) WorkItemServiceOption {
	return func(s *WorkItemService) {
		s.projects = projects
		s.members = members
		s.workflows = workflows
		s.typeWorkflows = typeWorkflows
		s.queues = queues
		s.milestones = milestones
		s.users = users
	}
}

// WithDescriptionRevisions wires the revision repository used by inline
// comments (TF-350). Optional — if not set, description saves do not write
// revisions and inline-comment APIs return errors.
func WithDescriptionRevisions(repo DescriptionRevisionRepository) WorkItemServiceOption {
	return func(s *WorkItemService) { s.revisions = repo }
}

// WithSLA wires SLA storage, service, and (optionally) notification clearing.
func WithSLA(sla SLARepository, svc *SLAService) WorkItemServiceOption {
	return func(s *WorkItemService) {
		s.sla = sla
		s.slaService = svc
	}
}

// WithSLANotifications enables clearing of sent SLA notifications on status
// transitions. Optional — leaving it unset skips that behavior.
func WithSLANotifications(repo SLANotificationRepository) WorkItemServiceOption {
	return func(s *WorkItemService) { s.slaNotifications = repo }
}

// WithStorage configures file attachment storage and the max upload size.
func WithStorage(store storage.Storage, maxUploadSize int64) WorkItemServiceOption {
	return func(s *WorkItemService) {
		s.fileStorage = store
		s.maxUploadSize = maxUploadSize
	}
}

// WithPublisher wires an async event publisher for downstream notifications.
// Optional.
func WithPublisher(p EventPublisher) WorkItemServiceOption {
	return func(s *WorkItemService) { s.publisher = p }
}

// WithEmbedCache enables the semantic-search feature-flag cache. Optional.
func WithEmbedCache(cache *FeatureFlagCache) WorkItemServiceOption {
	return func(s *WorkItemService) { s.embedCache = cache }
}

// WithSourceRepos wires work item <-> source repository links.
func WithSourceRepos(links WorkItemSourceRepoRepository, catalog WorkItemSourceRepoCatalog, assignments WorkItemSourceRepoAssignments) WorkItemServiceOption {
	return func(s *WorkItemService) {
		s.repoLinks = links
		s.repoCatalog = catalog
		s.repoAssignments = assignments
	}
}

// NewWorkItemService creates a WorkItemService from the given options. Callers
// are expected to supply the core repository options (WithWorkItemRepos,
// WithProjectContext, WithSLA, WithStorage); optional features are enabled by
// additional With*/options.
func NewWorkItemService(opts ...WorkItemServiceOption) *WorkItemService {
	s := &WorkItemService{}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// The setters below cover genuinely-late dependencies (NATS publisher, SLA
// notifications, embed-cache feature flag) that are created after the service
// during application startup. They are not escape hatches for argument sprawl.

// SetPublisher configures the event publisher for async notifications.
func (s *WorkItemService) SetPublisher(p EventPublisher) { s.publisher = p }

// SetAgentSessions makes Delete end a deleted item's agent session.
func (s *WorkItemService) SetAgentSessions(e AgentSessionEnder) { s.agentSessions = e }

// SetSLANotifications configures the SLA notification repository for clearing
// sent notifications on status transitions.
func (s *WorkItemService) SetSLANotifications(repo SLANotificationRepository) {
	s.slaNotifications = repo
}

// TransitionMove describes a saved status change within one workflow.
type TransitionMove struct {
	Project    *model.Project
	Item       *model.WorkItem // as saved, after the move
	WorkflowID uuid.UUID
	From, To   string
}

// TransitionTrigger runs the actions bound to a status transition and returns
// a warning for each one that failed. It never stops the update.
type TransitionTrigger interface {
	Run(ctx context.Context, info *model.AuthInfo, move TransitionMove) []model.WorkItemWarning
}

// SetTransitionTrigger configures the trigger UpdateWithWarnings runs after a
// flagged status change.
func (s *WorkItemService) SetTransitionTrigger(t TransitionTrigger) { s.trigger = t }

// SetEmbedCache configures the feature flag cache for semantic search indexing.
func (s *WorkItemService) SetEmbedCache(cache *FeatureFlagCache) { s.embedCache = cache }

// Create creates a new work item in the given project.
func (s *WorkItemService) Create(ctx context.Context, info *model.AuthInfo, projectKey string, input CreateWorkItemInput) (*model.WorkItem, error) {
	return s.createWorkItem(ctx, info, projectKey, input, func(item *model.WorkItem) error {
		return s.items.Create(ctx, item)
	})
}

func (s *WorkItemService) createWorkItem(
	ctx context.Context,
	info *model.AuthInfo,
	projectKey string,
	input CreateWorkItemInput,
	persistFn func(*model.WorkItem) error,
) (*model.WorkItem, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	// Issue links are for people: a system key is refused by its kind, since
	// requireRole lets it through.
	if len(input.GitHubIssues) > 0 && info.IsSystemKey() {
		return nil, model.ErrForbidden
	}
	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	// Validate type
	if !isValidWorkItemType(input.Type) {
		return nil, fmt.Errorf("invalid work item type %q: %w", input.Type, model.ErrValidation)
	}

	// Validate title
	if strings.TrimSpace(input.Title) == "" {
		return nil, fmt.Errorf("title is required: %w", model.ErrValidation)
	}
	if err := validateWorkItemTitle(input.Title); err != nil {
		return nil, err
	}
	if err := validateWorkItemDescription(input.Description); err != nil {
		return nil, err
	}
	if err := validateWorkItemCustomFields(input.CustomFields); err != nil {
		return nil, err
	}

	// Default and validate priority
	if input.Priority == "" {
		input.Priority = model.PriorityMedium
	}
	if !isValidPriority(input.Priority) {
		return nil, fmt.Errorf("invalid priority %q: %w", input.Priority, model.ErrValidation)
	}

	// Default and validate visibility
	if input.Visibility == "" {
		input.Visibility = model.VisibilityInternal
	}
	if !isValidVisibility(input.Visibility) {
		return nil, fmt.Errorf("invalid visibility %q: %w", input.Visibility, model.ErrValidation)
	}

	// Validate assignee is a project member and not a viewer or customer
	if input.AssigneeID != nil {
		member, err := s.members.GetByProjectAndUser(ctx, project.ID, *input.AssigneeID)
		if err != nil {
			return nil, fmt.Errorf("assignee must be a project member: %w", model.ErrValidation)
		}
		if member.Role == model.ProjectRoleViewer || member.Role == model.ProjectRoleCustomer {
			return nil, fmt.Errorf("viewers and customers cannot be assigned to work items: %w", model.ErrValidation)
		}
		if err := refuseByID(ctx, s.users, *input.AssigneeID, agentNotAssignable); err != nil {
			return nil, err
		}
	}

	// Validate queue belongs to this project
	if input.QueueID != nil {
		q, err := s.queues.GetByID(ctx, *input.QueueID)
		if err != nil {
			return nil, fmt.Errorf("queue not found: %w", model.ErrValidation)
		}
		if q.ProjectID != project.ID {
			return nil, fmt.Errorf("queue does not belong to this project: %w", model.ErrValidation)
		}
	}

	// Validate milestone belongs to this project
	if input.MilestoneID != nil {
		m, err := s.milestones.GetByID(ctx, *input.MilestoneID)
		if err != nil {
			return nil, fmt.Errorf("milestone not found: %w", model.ErrValidation)
		}
		if m.ProjectID != project.ID {
			return nil, fmt.Errorf("milestone does not belong to this project: %w", model.ErrValidation)
		}
	}

	createRepos, repoErr := s.reposForCreate(ctx, project, input.RepositoryIDs)
	if repoErr != nil {
		return nil, repoErr
	}
	createIssues, issueErr := s.issuesForCreate(ctx, project, input.GitHubIssues)
	if issueErr != nil {
		return nil, issueErr
	}

	// Resolve the labels against what reaches the new item: the repositories
	// it will be linked to count.
	linkedRepoIDs := make([]uuid.UUID, len(createRepos))
	for i, r := range createRepos {
		linkedRepoIDs[i] = r.ID
	}
	reach, err := s.itemReach(ctx, project.ID, linkedRepoIDs)
	if err != nil {
		return nil, err
	}
	newLabels, err := resolveLabelEntries(input.Labels, reach)
	if err != nil {
		return nil, err
	}
	if len(newLabels) > model.MaxWorkItemLabels {
		return nil, labelLimitError()
	}

	// Validate complexity
	if input.Complexity != nil {
		if err := validateComplexity(*input.Complexity); err != nil {
			return nil, err
		}
	}

	// Validate watcher IDs are project members
	for _, watcherID := range input.WatcherIDs {
		if _, err := s.members.GetByProjectAndUser(ctx, project.ID, watcherID); err != nil {
			return nil, fmt.Errorf("watcher must be a project member: %w", model.ErrValidation)
		}
		if err := refuseByID(ctx, s.users, watcherID, agentNotAllowed); err != nil {
			return nil, err
		}
	}

	customFields := input.CustomFields
	if customFields == nil {
		customFields = map[string]interface{}{}
	}

	startingStatus := s.startingStatus
	if info.IsAgent() {
		startingStatus = s.agentStartingStatus
	}
	wfID, initialStatus, err := startingStatus(ctx, project, input.Type, input.Status)
	if err != nil {
		return nil, err
	}
	var slaTargetAt *time.Time
	if wfID != nil {
		// Compute SLA deadline for the initial status (elapsed is 0 for new items)
		if target, err := s.sla.GetTarget(ctx, project.ID, input.Type, *wfID, initialStatus, input.Priority); err == nil {
			slaTargetAt = ComputeSLATargetAtSimple(target.TargetSeconds, target.CalendarMode, project.BusinessHours)
		}
	}

	itemID := uuid.Must(uuid.NewV7())
	var (
		parentItem    *model.WorkItem
		parentProject *model.Project
		parentPos     int
	)
	if input.ParentID != nil {
		p, err := s.items.GetByID(ctx, *input.ParentID)
		if err != nil {
			return nil, fmt.Errorf("resolving parent work item: %w", err)
		}
		pp, err := s.projects.GetByID(ctx, p.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("resolving parent project: %w", err)
		}
		_, _, pos, err := s.validateParentAttachment(ctx, info, pp, p, project, &model.WorkItem{
			ID:        itemID,
			ProjectID: project.ID,
		}, false, true)
		if err != nil {
			return nil, err
		}
		parentItem = p
		parentProject = pp
		parentPos = pos
	}

	item := &model.WorkItem{
		ID:             itemID,
		ProjectID:      project.ID,
		QueueID:        input.QueueID,
		MilestoneID:    input.MilestoneID,
		ParentID:       input.ParentID,
		ParentPosition: parentPos,
		Type:           input.Type,
		Title:          input.Title,
		Description:    input.Description,
		Status:         initialStatus,
		Priority:       input.Priority,
		AssigneeID:     input.AssigneeID,
		ReporterID:     info.UserID,
		Visibility:     input.Visibility,
		Complexity:     input.Complexity,
		CustomFields:   customFields,
		DueDate:        input.DueDate,
		SLATargetAt:    slaTargetAt,
	}

	if err := persistFn(item); err != nil {
		return nil, fmt.Errorf("creating work item: %w", err)
	}

	// Record "created" event
	s.recordEvent(ctx, item.ID, info, "created", nil, nil, nil)
	if parentItem != nil {
		s.recordParentAttachmentEvents(ctx, info, parentProject, parentItem, project, item, nil, nil)
	}

	// Initialize SLA elapsed tracking for the initial status
	if err := s.sla.InitElapsedOnCreate(ctx, item.ID, item.Status, time.Now()); err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to initialize SLA elapsed tracking")
	}

	// Bulk-insert watchers specified at creation time
	for _, watcherUserID := range input.WatcherIDs {
		w := &model.WorkItemWatcher{
			ID:         uuid.New(),
			WorkItemID: item.ID,
			UserID:     watcherUserID,
			AddedBy:    info.UserID,
		}
		if err := s.watchers.Create(ctx, w); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("user_id", watcherUserID.String()).Msg("failed to add watcher on create")
		}
	}
	s.linkReposOnCreate(ctx, info, item.ID, createRepos)
	s.linkIssuesOnCreate(ctx, info, item.ID, createIssues)

	// Labels are attached after the repository links, which a repository
	// label needs to reach the item. Creating an item with labels records no
	// labeled events: they are part of its start, and the created event
	// covers them. The item exists now, so a failed attach is logged and
	// create carries on, as linkReposOnCreate does: a 500 here would hide the
	// item from a client that then retries into a duplicate. The response is
	// re-fetched below, so it shows the item without the labels.
	item.LabelDetails = itemLabels(newLabels)
	item.Labels = labelNames(item.LabelDetails)
	if len(newLabels) > 0 {
		if err := s.labels.ChangeItemLabels(ctx, item.ID, labelIDs(item.LabelDetails), nil, labelActor(info)); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("work_item_id", item.ID.String()).Msg("failed to attach labels on create")
			item.LabelDetails, item.Labels = []model.ItemLabel{}, []string{}
		}
	}

	// Publish assignment notification if item was created with an assignee
	s.publishAssignment(ctx, projectKey, item, info.UserID)

	// Publish new item notification for project members
	s.publishNewItem(ctx, projectKey, project.ID, item, info.UserID)

	log.Ctx(ctx).Info().
		Str("project_key", projectKey).
		Int("item_number", item.ItemNumber).
		Str("type", item.Type).
		Msg("work item created")

	// Re-fetch to get DB-assigned timestamps
	created, err := s.items.GetByProjectAndNumber(ctx, project.ID, item.ItemNumber)
	if err != nil {
		return nil, fmt.Errorf("fetching created work item: %w", err)
	}

	enriched := []model.WorkItem{*created}
	s.enrichWorkItemsWithHierarchy(ctx, info, enriched)
	created = &enriched[0]

	// Publish embed.index event for semantic search
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, created.ID, &created.ProjectID)

	// A new sub-item changes its parent's sub-item list, so both are rechecked.
	// Create, CreateSubItem and the checkbox promotion all come through here.
	if created.ParentID != nil {
		publishItemCheckMark(ctx, s.publisher, s.itemCheckCache, created.ID, *created.ParentID)
	}

	return created, nil
}

// Get returns a work item by project key and item number.
func (s *WorkItemService) Get(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*model.WorkItem, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	enriched := []model.WorkItem{*item}
	s.enrichWorkItemsWithHierarchy(ctx, info, enriched)
	return &enriched[0], nil
}

// List returns work items matching the given filter.
func (s *WorkItemService) List(ctx context.Context, info *model.AuthInfo, projectKey string, filter *model.WorkItemFilter) (*model.WorkItemList, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	effective, ok, err := s.applyHierarchyFilter(ctx, info, project, filter)
	if err != nil {
		return nil, err
	}
	if !ok {
		return &model.WorkItemList{Items: []model.WorkItem{}}, nil
	}

	if effective.HasProblems && !s.itemChecksOn(ctx) {
		return &model.WorkItemList{Items: []model.WorkItem{}}, nil
	}

	prepareListFilter(info, &effective)

	result, err := s.items.List(ctx, project.ID, &effective)
	if err != nil {
		return nil, err
	}
	s.attachRepoSummaries(ctx, result.Items)
	s.enrichWorkItemsWithHierarchy(ctx, info, result.Items)
	return result, nil
}

// prepareListFilter resolves "assignee=me" into AssigneeIDs and clamps limit,
// sort and order to supported values.
func prepareListFilter(info *model.AuthInfo, effective *model.WorkItemFilter) {
	if effective.AssigneeMe {
		effective.AssigneeIDs = append(effective.AssigneeIDs, info.UserID)
	}

	if effective.Limit <= 0 {
		effective.Limit = 50
	}
	if effective.Limit > 100 {
		effective.Limit = 100
	}
	if effective.Sort == "" || !isValidSortField(effective.Sort) {
		effective.Sort = "created_at"
	}
	if effective.Order != "asc" && effective.Order != "desc" {
		effective.Order = "desc"
	}
}

// ListAcross returns work items across every project in scope. The scope is
// the authorization boundary (built by ProjectService.ResolveScope), so no
// per-project membership check runs here. Each item carries its StatusCategory.
// Search qualifiers (is:blocked, is:ready, has:parent, has:sub-items) apply as
// in a project's list; parent:<id> is rejected. It leaves SLA to the caller
// (SLAService.ComputeSLAAcross).
func (s *WorkItemService) ListAcross(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, filter *model.WorkItemFilter) (*model.WorkItemList, error) {
	effective := *filter
	if err := applyQualifiersAcross(&effective); err != nil {
		return nil, err
	}
	if len(scope.Projects) == 0 {
		return &model.WorkItemList{Items: []model.WorkItem{}}, nil
	}
	if effective.HasProblems && !s.itemChecksOn(ctx) {
		return &model.WorkItemList{Items: []model.WorkItem{}}, nil
	}
	effective.ProjectIDs = scope.IDs()
	prepareListFilter(info, &effective)

	result, err := s.items.List(ctx, uuid.Nil, &effective)
	if err != nil {
		return nil, err
	}

	if err := s.FillStatusCategories(ctx, result.Items); err != nil {
		return nil, err
	}

	s.attachRepoSummaries(ctx, result.Items)
	s.enrichWorkItemsWithHierarchy(ctx, info, result.Items)
	return result, nil
}

// Update modifies a work item, recording events for each field change.
func (s *WorkItemService) Update(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input UpdateWorkItemInput) (*model.WorkItem, error) {
	item, _, err := s.UpdateWithWarnings(ctx, info, projectKey, itemNumber, input)
	return item, err
}

// UpdateWithWarnings is Update, also returning advice about the change: a
// blocked_item_started warning when the update moves an item with open
// blockers into an in-progress status, and a transition_action_failed warning
// for each transition action that failed when input.RunTransitionActions is
// set. Warnings never stop the update.
func (s *WorkItemService) UpdateWithWarnings(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input UpdateWorkItemInput) (*model.WorkItem, []model.WorkItemWarning, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, nil, err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, nil, err
	}
	// change is set only for an agent whose status or type change passed the
	// walls. What follows then takes the workflow, the status and the categories
	// from it, so what was checked is what is written.
	change, err := s.checkAgentStatusChange(ctx, info, project, item, input)
	if err != nil {
		return nil, nil, err
	}

	// Resolve the labels before anything is written, so a name that matches
	// nothing refuses the whole request.
	var labelPlan *pendingLabels
	if input.Labels != nil {
		reach, err := s.existingItemReach(ctx, item)
		if err != nil {
			return nil, nil, err
		}
		// A label already on the item is kept even if it no longer reaches
		// it, so writing back what a read returned never fails.
		wanted, err := resolveLabelEntries(*input.Labels, reachAndCurrent(reach, item.LabelDetails))
		if err != nil {
			return nil, nil, err
		}
		if len(wanted) > model.MaxWorkItemLabels {
			return nil, nil, labelLimitError()
		}
		labelPlan = planLabels(item, itemLabels(wanted))
	}

	// Track field changes for watcher notifications
	type fieldChange struct {
		field, oldVal, newVal string
	}
	var watcherChanges []fieldChange
	var statusOld, statusNew, statusCategory string // for status change notification
	var statusOldCategory string                    // category before the status change
	var statusWorkflowID uuid.UUID                  // workflow that validated the status change

	// Apply changes and record events
	if input.Title != nil && *input.Title != item.Title {
		if strings.TrimSpace(*input.Title) == "" {
			return nil, nil, fmt.Errorf("title cannot be empty: %w", model.ErrValidation)
		}
		if err := validateWorkItemTitle(*input.Title); err != nil {
			return nil, nil, err
		}
		s.recordFieldChange(ctx, item.ID, info, "title", item.Title, *input.Title)
		watcherChanges = append(watcherChanges, fieldChange{"title", item.Title, *input.Title})
		item.Title = *input.Title
	}

	descriptionChanged := false
	if input.Description != nil {
		if err := validateWorkItemDescription(input.Description); err != nil {
			return nil, nil, err
		}
		oldDesc := ""
		if item.Description != nil {
			oldDesc = *item.Description
		}
		if *input.Description != oldDesc {
			s.recordFieldChange(ctx, item.ID, info, "description", oldDesc, *input.Description)
			watcherChanges = append(watcherChanges, fieldChange{"description", oldDesc, *input.Description})
			item.Description = input.Description
			descriptionChanged = true
		}
	}

	// Process type change BEFORE status change so workflow resolution uses the new type
	typeChanged := false
	if input.Type != nil && *input.Type != item.Type {
		if !isValidWorkItemType(*input.Type) {
			return nil, nil, fmt.Errorf("invalid work item type %q: %w", *input.Type, model.ErrValidation)
		}

		// Check if current status is valid in the new type's workflow.
		// If incompatible, auto-reset to the target workflow's initial status.
		if newWfID, err := s.updateWorkflowID(ctx, project, *input.Type, change); err == nil {
			effectiveStatus := item.Status
			if input.Status != nil {
				effectiveStatus = *input.Status
			}
			statusExists := false
			if change != nil {
				statusExists = change.NewStatus == effectiveStatus
			} else {
				statuses, _ := s.workflows.ListStatuses(ctx, newWfID)
				for _, st := range statuses {
					if st.Name == effectiveStatus {
						statusExists = true
						break
					}
				}
			}
			if !statusExists {
				var initialStatus, newCategory, oldCategory string
				if change != nil {
					initialStatus, newCategory, oldCategory = change.NewStatus, change.NewCategory, change.OldCategory
				} else {
					initial, err := s.workflows.GetInitialStatus(ctx, newWfID)
					if err != nil {
						return nil, nil, fmt.Errorf("getting initial status for workflow: %w", err)
					}
					initialStatus = initial.Name
					newCategory, _ = s.workflows.GetStatusCategory(ctx, newWfID, initialStatus)
					oldCategory, _ = s.workflows.GetStatusCategory(ctx, newWfID, item.Status)
				}
				log.Ctx(ctx).Info().
					Str("old_status", effectiveStatus).
					Str("new_status", initialStatus).
					Str("new_type", *input.Type).
					Msg("auto-resetting status to initial for new workflow")
				if newCategory == model.CategoryDone {
					incomplete, err := s.items.CountIncompleteDescendants(ctx, item.ID)
					if err != nil {
						return nil, nil, fmt.Errorf("counting incomplete sub-items: %w", err)
					}
					if incomplete > 0 {
						return nil, nil, model.NewKeyedError(
							model.ErrConflict,
							"sub_items_incomplete",
							fmt.Sprintf("cannot complete item while %d sub-item(s) remain open", incomplete),
							map[string]string{"count": strconv.Itoa(incomplete)},
						)
					}
				}
				s.recordFieldChange(ctx, item.ID, info, "status", item.Status, initialStatus)
				// Manage resolved_at based on status category change
				if oldCategory != newCategory {
					now := time.Now()
					if newCategory == "done" || newCategory == "cancelled" {
						item.ResolvedAt = &now
					} else {
						item.ResolvedAt = nil
					}
				}
				item.Status = initialStatus
				input.Status = nil // prevent duplicate status processing below
			}
		}

		s.recordFieldChange(ctx, item.ID, info, "type", item.Type, *input.Type)
		watcherChanges = append(watcherChanges, fieldChange{"type", item.Type, *input.Type})
		item.Type = *input.Type
		typeChanged = true
	}

	if input.Status != nil && *input.Status != item.Status {
		// Resolve workflow for the item's (potentially updated) type
		if wfID, err := s.updateWorkflowID(ctx, project, item.Type, change); err == nil {
			// Skip transition validation when type changed — the type-change block
			// already verified the new status exists in the target workflow.
			// Normal transition rules don't apply across workflow boundaries.
			if !typeChanged {
				statusWorkflowID = wfID
				valid, err := s.workflows.ValidateTransition(ctx, wfID, item.Status, *input.Status)
				if err != nil {
					return nil, nil, fmt.Errorf("validating transition: %w", err)
				}
				if !valid {
					return nil, nil, fmt.Errorf("transition from %q to %q is not allowed in this workflow: %w",
						item.Status, *input.Status, model.ErrInvalidTransition)
				}
			}

			// Manage resolved_at based on status category
			var newCategory, oldCategory string
			if change != nil {
				newCategory, oldCategory = change.NewCategory, change.OldCategory
			} else {
				newCategory, _ = s.workflows.GetStatusCategory(ctx, wfID, *input.Status)
				oldCategory, _ = s.workflows.GetStatusCategory(ctx, wfID, item.Status)
			}
			statusOldCategory = oldCategory

			if newCategory == model.CategoryDone {
				incomplete, err := s.items.CountIncompleteDescendants(ctx, item.ID)
				if err != nil {
					return nil, nil, fmt.Errorf("counting incomplete sub-items: %w", err)
				}
				if incomplete > 0 {
					return nil, nil, model.NewKeyedError(
						model.ErrConflict,
						"sub_items_incomplete",
						fmt.Sprintf("cannot complete item while %d sub-item(s) remain open", incomplete),
						map[string]string{"count": strconv.Itoa(incomplete)},
					)
				}
			}

			if (newCategory == model.CategoryDone || newCategory == model.CategoryCancelled) &&
				oldCategory != model.CategoryDone && oldCategory != model.CategoryCancelled {
				now := time.Now()
				item.ResolvedAt = &now
			} else if (newCategory == model.CategoryTodo || newCategory == model.CategoryInProgress) &&
				(oldCategory == model.CategoryDone || oldCategory == model.CategoryCancelled) {
				item.ResolvedAt = nil
			}
		}

		// SLA elapsed tracking: leave old status, enter new status
		now := time.Now()
		if err := s.accumulateElapsedOnLeave(ctx, project, item, change, now); err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("failed to update SLA elapsed on leave")
		}
		if err := s.sla.UpsertElapsedOnEnter(ctx, item.ID, *input.Status, now); err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("failed to upsert SLA elapsed on enter")
		}

		// Clear SLA notification history for the old status so that
		// re-entering this status will re-trigger escalation notifications.
		if s.slaNotifications != nil {
			if err := s.slaNotifications.ClearForStatus(ctx, item.ID, item.Status); err != nil {
				log.Ctx(ctx).Warn().Err(err).Msg("failed to clear SLA notifications for old status")
			}
		}

		s.recordFieldChange(ctx, item.ID, info, "status", item.Status, *input.Status)
		watcherChanges = append(watcherChanges, fieldChange{"status", item.Status, *input.Status})
		statusOld = item.Status
		statusNew = *input.Status
		if change != nil {
			statusCategory = change.NewCategory
		} else if wfID, err := s.resolveWorkflowID(ctx, project.ID, item.Type, project.DefaultWorkflowID); err == nil {
			statusCategory, _ = s.workflows.GetStatusCategory(ctx, wfID, statusNew)
		}
		item.Status = *input.Status

		// Recompute SLA deadline for the new status
		if s.slaService != nil {
			if wfID, err := s.updateWorkflowID(ctx, project, item.Type, change); err == nil {
				item.SLATargetAt = s.slaService.ComputeSLATargetAt(ctx, item, wfID, project.BusinessHours)
			}
		}
	}

	// If type changed but status didn't, recompute SLA (different type may have different SLA target)
	if typeChanged && (input.Status == nil || *input.Status == item.Status) {
		if s.slaService != nil {
			if wfID, err := s.updateWorkflowID(ctx, project, item.Type, change); err == nil {
				item.SLATargetAt = s.slaService.ComputeSLATargetAt(ctx, item, wfID, project.BusinessHours)
			}
		}
	}

	priorityChanged := false
	if input.Priority != nil && *input.Priority != item.Priority {
		if !isValidPriority(*input.Priority) {
			return nil, nil, fmt.Errorf("invalid priority %q: %w", *input.Priority, model.ErrValidation)
		}
		s.recordFieldChange(ctx, item.ID, info, "priority", item.Priority, *input.Priority)
		watcherChanges = append(watcherChanges, fieldChange{"priority", item.Priority, *input.Priority})
		item.Priority = *input.Priority
		priorityChanged = true
	}

	// If priority changed (but status didn't), recompute SLA (different priority may have different SLA target)
	if priorityChanged && (input.Status == nil || *input.Status == item.Status) {
		if s.slaService != nil {
			if wfID, err := s.updateWorkflowID(ctx, project, item.Type, change); err == nil {
				item.SLATargetAt = s.slaService.ComputeSLATargetAt(ctx, item, wfID, project.BusinessHours)
			}
		}
	}

	if input.ClearAssignee {
		if item.AssigneeID != nil {
			s.recordEvent(ctx, item.ID, info, "unassigned", strPtr("assignee_id"), strPtr(item.AssigneeID.String()), nil)
			watcherChanges = append(watcherChanges, fieldChange{"assignee", item.AssigneeID.String(), ""})
			item.AssigneeID = nil
		}
	} else if input.AssigneeID != nil {
		oldAssignee := ""
		if item.AssigneeID != nil {
			oldAssignee = item.AssigneeID.String()
		}
		newAssignee := input.AssigneeID.String()
		if oldAssignee != newAssignee {
			// Validate assignee is a project member and not a viewer or customer
			member, err := s.members.GetByProjectAndUser(ctx, project.ID, *input.AssigneeID)
			if err != nil {
				return nil, nil, fmt.Errorf("assignee must be a project member: %w", model.ErrValidation)
			}
			if member.Role == model.ProjectRoleViewer || member.Role == model.ProjectRoleCustomer {
				return nil, nil, fmt.Errorf("viewers and customers cannot be assigned to work items: %w", model.ErrValidation)
			}
			if err := refuseByID(ctx, s.users, *input.AssigneeID, agentNotAssignable); err != nil {
				return nil, nil, err
			}
			s.recordEvent(ctx, item.ID, info, "assigned", strPtr("assignee_id"), strPtr(oldAssignee), strPtr(newAssignee))
			watcherChanges = append(watcherChanges, fieldChange{"assignee", oldAssignee, newAssignee})
			item.AssigneeID = input.AssigneeID
			s.publishAssignment(ctx, project.Key, item, info.UserID)
		}
	}

	if input.ClearComplexity {
		if item.Complexity != nil {
			s.recordEvent(ctx, item.ID, info, "complexity_cleared", strPtr("complexity"), strPtr(*item.Complexity), nil)
			item.Complexity = nil
		}
	} else if input.Complexity != nil {
		if err := validateComplexity(*input.Complexity); err != nil {
			return nil, nil, err
		}
		oldVal := ""
		if item.Complexity != nil {
			oldVal = *item.Complexity
		}
		newVal := *input.Complexity
		if oldVal != newVal {
			s.recordFieldChange(ctx, item.ID, info, "complexity", oldVal, newVal)
			item.Complexity = input.Complexity
		}
	}

	if input.Visibility != nil && *input.Visibility != item.Visibility {
		if !isValidVisibility(*input.Visibility) {
			return nil, nil, fmt.Errorf("invalid visibility %q: %w", *input.Visibility, model.ErrValidation)
		}
		s.recordFieldChange(ctx, item.ID, info, "visibility", item.Visibility, *input.Visibility)
		item.Visibility = *input.Visibility
	}

	if input.ClearDueDate {
		if item.DueDate != nil {
			s.recordEvent(ctx, item.ID, info, "due_date_cleared", strPtr("due_date"), strPtr(item.DueDate.Format(time.DateOnly)), nil)
			watcherChanges = append(watcherChanges, fieldChange{"due_date", item.DueDate.Format(time.DateOnly), ""})
			item.DueDate = nil
		}
	} else if input.DueDate != nil {
		oldDueDate := ""
		if item.DueDate != nil {
			oldDueDate = item.DueDate.Format(time.DateOnly)
		}
		newDueDate := input.DueDate.Format(time.DateOnly)
		if oldDueDate != newDueDate {
			s.recordEvent(ctx, item.ID, info, "due_date_set", strPtr("due_date"), strPtr(oldDueDate), strPtr(newDueDate))
			watcherChanges = append(watcherChanges, fieldChange{"due_date", oldDueDate, newDueDate})
			item.DueDate = input.DueDate
		}
	}

	var (
		clearedOldParent        *model.WorkItem
		clearedOldParentProject *model.Project
		clearedOldParentID      *uuid.UUID // set whenever a persisted parent is cleared, even if its lookup fails
		attachedNewParent       *model.WorkItem
		attachedNewParentProj   *model.Project
		attachedOldParent       *model.WorkItem
		attachedOldParentProj   *model.Project
	)
	if input.ClearParent {
		if item.ParentID != nil {
			oldID := *item.ParentID
			clearedOldParentID = &oldID
			if op, err := s.items.GetByID(ctx, *item.ParentID); err == nil {
				if opp, projErr := s.projects.GetByID(ctx, op.ProjectID); projErr == nil {
					clearedOldParent = op
					clearedOldParentProject = opp
				}
			}
			item.ParentID = nil
			item.ParentPosition = 0
		}
	} else if input.ParentID != nil {
		if item.ParentID == nil || *item.ParentID != *input.ParentID {
			newParent, err := s.items.GetByID(ctx, *input.ParentID)
			if err != nil {
				return nil, nil, fmt.Errorf("resolving parent work item: %w", err)
			}
			newParentProj, err := s.projects.GetByID(ctx, newParent.ProjectID)
			if err != nil {
				return nil, nil, fmt.Errorf("resolving parent project: %w", err)
			}
			oldParent, oldParentProj, nextPos, err := s.validateParentAttachment(ctx, info, newParentProj, newParent, project, item, true, false)
			if err != nil {
				return nil, nil, err
			}
			item.ParentID = &newParent.ID
			item.ParentPosition = nextPos
			attachedNewParent = newParent
			attachedNewParentProj = newParentProj
			attachedOldParent = oldParent
			attachedOldParentProj = oldParentProj
		}
	}

	if input.ClearQueue {
		item.QueueID = nil
	} else if input.QueueID != nil {
		// Validate queue belongs to this project
		q, err := s.queues.GetByID(ctx, *input.QueueID)
		if err != nil {
			return nil, nil, fmt.Errorf("queue not found: %w", model.ErrValidation)
		}
		if q.ProjectID != project.ID {
			return nil, nil, fmt.Errorf("queue does not belong to this project: %w", model.ErrValidation)
		}
		item.QueueID = input.QueueID
	}

	if input.ClearMilestone {
		if item.MilestoneID != nil {
			watcherChanges = append(watcherChanges, fieldChange{"milestone", item.MilestoneID.String(), ""})
		}
		item.MilestoneID = nil
	} else if input.MilestoneID != nil {
		// Validate milestone belongs to this project
		m, err := s.milestones.GetByID(ctx, *input.MilestoneID)
		if err != nil {
			return nil, nil, fmt.Errorf("milestone not found: %w", model.ErrValidation)
		}
		if m.ProjectID != project.ID {
			return nil, nil, fmt.Errorf("milestone does not belong to this project: %w", model.ErrValidation)
		}
		oldMilestone := ""
		if item.MilestoneID != nil {
			oldMilestone = item.MilestoneID.String()
		}
		if oldMilestone != input.MilestoneID.String() {
			watcherChanges = append(watcherChanges, fieldChange{"milestone", oldMilestone, input.MilestoneID.String()})
		}
		item.MilestoneID = input.MilestoneID
	}

	if input.CustomFields != nil {
		if err := validateWorkItemCustomFields(input.CustomFields); err != nil {
			return nil, nil, err
		}
		item.CustomFields = input.CustomFields
	}

	if input.ClearEstimate {
		if item.EstimatedSeconds != nil {
			s.recordEvent(ctx, item.ID, info, "estimate_cleared", strPtr("estimated_seconds"), strPtr(strconv.Itoa(*item.EstimatedSeconds)), nil)
			item.EstimatedSeconds = nil
		}
	} else if input.EstimatedSeconds != nil {
		if *input.EstimatedSeconds <= 0 {
			return nil, nil, fmt.Errorf("estimated_seconds must be positive: %w", model.ErrValidation)
		}
		oldVal := ""
		if item.EstimatedSeconds != nil {
			oldVal = strconv.Itoa(*item.EstimatedSeconds)
		}
		newVal := strconv.Itoa(*input.EstimatedSeconds)
		if oldVal != newVal {
			s.recordEvent(ctx, item.ID, info, "estimate_set", strPtr("estimated_seconds"), strPtr(oldVal), strPtr(newVal))
			item.EstimatedSeconds = input.EstimatedSeconds
		}
	}

	if labelPlan != nil {
		oldNames, newNames, err := s.applyLabels(ctx, info, item, labelPlan)
		if err != nil {
			return nil, nil, err
		}
		watcherChanges = append(watcherChanges, fieldChange{"labels", oldNames, newNames})
	}

	if err := s.items.Update(ctx, item); err != nil {
		return nil, nil, fmt.Errorf("updating work item: %w", err)
	}

	if clearedOldParent != nil {
		s.recordParentRemovedEvents(
			ctx, info,
			clearedOldParent.ID, workItemDisplayID(clearedOldParent, clearedOldParentProject), clearedOldParent.Title,
			item.ID, workItemDisplayID(item, project), item.Title,
		)
	}
	if attachedNewParent != nil {
		s.recordParentAttachmentEvents(ctx, info, attachedNewParentProj, attachedNewParent, project, item, attachedOldParent, attachedOldParentProj)
	}

	// TF-350: when the description changed, persist a new revision and try
	// to re-anchor active inline comments against the new content. Best-effort —
	// failures here must not break the update.
	if descriptionChanged && s.revisions != nil {
		newDesc := ""
		if item.Description != nil {
			newDesc = *item.Description
		}
		if err := s.recordDescriptionRevision(ctx, item.ID, info, newDesc); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("work_item_id", item.ID.String()).
				Msg("failed to record description revision")
		}
	}

	// Publish watcher notifications for all field changes (best-effort, after DB update)
	for _, ch := range watcherChanges {
		s.publishWatcherNotification(ctx, project.Key, project.ID, item, info.UserID, "field_change", ch.field, ch.oldVal, ch.newVal, "")
	}

	// Publish status change notification for assignee (best-effort)
	if statusNew != "" && statusCategory != "" {
		s.publishStatusChange(ctx, project.Key, project.ID, item, info.UserID, statusOld, statusNew, statusCategory)
	}

	// Tell the people on any item this one was the last open blocker of.
	if statusNew != "" && isClosedCategory(statusCategory) && !isClosedCategory(statusOldCategory) {
		s.publishBlockersResolved(ctx, info.UserID, item, fmt.Sprintf("%s-%d", project.Key, item.ItemNumber), statusCategory)
	}

	// Publish embed.index event for semantic search (reindex on update)
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, item.ID, &project.ID)

	// A parent set, cleared or changed rechecks the item and every parent it
	// left or joined.
	if clearedOldParentID != nil || attachedNewParent != nil {
		markIDs := []uuid.UUID{item.ID}
		if clearedOldParentID != nil {
			markIDs = append(markIDs, *clearedOldParentID)
		}
		for _, p := range []*model.WorkItem{attachedNewParent, attachedOldParent} {
			if p != nil {
				markIDs = append(markIDs, p.ID)
			}
		}
		publishItemCheckMark(ctx, s.publisher, s.itemCheckCache, markIDs...)
	}

	// Run the transition's actions, only for a flagged status change inside one
	// workflow: a type change crosses workflows and has no transition to run.
	var triggerWarnings []model.WorkItemWarning
	triggerRan := false
	if input.RunTransitionActions && statusNew != "" && !typeChanged && statusWorkflowID != uuid.Nil && s.trigger != nil {
		triggerWarnings = s.trigger.Run(ctx, info, TransitionMove{
			Project:    project,
			Item:       item,
			WorkflowID: statusWorkflowID,
			From:       statusOld,
			To:         statusNew,
		})
		triggerRan = true
	}

	// Re-fetch to get updated timestamp. The trigger can run for a minute or
	// more, and a browser that left meanwhile cancels ctx: the move and its
	// actions stand, so the re-fetch must not fail the response.
	fetchCtx := ctx
	if triggerRan {
		fetchCtx = context.WithoutCancel(ctx)
	}
	updated, err := s.items.GetByProjectAndNumber(fetchCtx, project.ID, item.ItemNumber)
	if err != nil {
		return nil, nil, fmt.Errorf("fetching updated work item: %w", err)
	}
	enriched := []model.WorkItem{*updated}
	s.enrichWorkItemsWithHierarchy(ctx, info, enriched)

	var warnings []model.WorkItemWarning
	if statusNew != "" && statusCategory == model.CategoryInProgress && statusOldCategory != model.CategoryInProgress {
		if w := s.blockedStartWarning(ctx, info, item.ID); w != nil {
			warnings = append(warnings, *w)
		}
	}
	warnings = append(warnings, triggerWarnings...)
	return &enriched[0], warnings, nil
}

// Delete soft-deletes a work item. An agent user is refused while the project's
// delete switch is on.
func (s *WorkItemService) Delete(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return err
	}

	if err := requirePerson(info, project, AgentActDelete); err != nil {
		return err
	}

	return s.deleteItem(ctx, info, project, itemNumber)
}

// deleteItem is Delete without its checks on the caller: Delete makes them, and
// a split that failed takes back the items it made itself, whoever asked.
func (s *WorkItemService) deleteItem(ctx context.Context, info *model.AuthInfo, project *model.Project, itemNumber int) error {
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return err
	}

	var parentItem *model.WorkItem
	if item.ParentID != nil {
		if p, err := s.items.GetByID(ctx, *item.ParentID); err == nil {
			parentItem = p
		}
		if err := s.items.SetParent(ctx, item.ID, nil, 0); err != nil {
			return fmt.Errorf("clearing deleted item parent: %w", err)
		}
	}

	if err := s.items.Delete(ctx, item.ID); err != nil {
		return fmt.Errorf("deleting work item: %w", err)
	}

	if parentItem != nil {
		s.recordEventWithMetadata(ctx, parentItem.ID, info, "sub_item_removed", model.VisibilityInternal, map[string]interface{}{
			"child_id":         item.ID.String(),
			"child_display_id": workItemDisplayID(item, project),
			"child_title":      item.Title,
		})
	}

	detachedChildren, err := s.items.DetachDirectChildren(ctx, item.ID)
	if err != nil {
		return fmt.Errorf("detaching direct sub-items: %w", err)
	}
	parentDisplayID := workItemDisplayID(item, project)
	var markIDs []uuid.UUID
	if parentItem != nil {
		markIDs = append(markIDs, parentItem.ID)
	}
	for i := range detachedChildren {
		markIDs = append(markIDs, detachedChildren[i].ID)
		s.recordEventWithMetadata(ctx, detachedChildren[i].ID, info, "parent_removed", model.VisibilityInternal, map[string]interface{}{
			"parent_id":         item.ID.String(),
			"parent_display_id": parentDisplayID,
			"parent_title":      item.Title,
		})
	}
	// The item itself is dropped by its embed.delete event; its old parent and
	// the children it leaves parentless are rechecked here.
	publishItemCheckMark(ctx, s.publisher, s.itemCheckCache, markIDs...)

	if s.agentSessions != nil {
		if err := s.agentSessions.EndForItem(ctx, item.ID); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("work_item_id", item.ID.String()).Msg("ending a deleted item's agent session")
		}
	}

	// Publish embed.delete event for semantic search
	publishEmbedDelete(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, item.ID)

	log.Ctx(ctx).Info().
		Str("project_key", project.Key).
		Int("item_number", itemNumber).
		Str("user_id", info.UserID.String()).
		Msg("work item deleted")

	return nil
}

// --- Portal methods ---

// CreatePortalTicketInput holds the input for creating a portal ticket.
type CreatePortalTicketInput struct {
	Title       string
	Description *string
	Priority    string
	QueueID     uuid.UUID
	CategoryID  *uuid.UUID
}

// CreatePortalTicket creates a new ticket in the portal context (customer-facing).
// It forces type="ticket", visibility="portal" and sets the reporter to the authenticated user.
// The caller must be a customer (or higher role) on the project.
func (s *WorkItemService) CreatePortalTicket(ctx context.Context, info *model.AuthInfo, projectKey string, input CreatePortalTicketInput) (*model.WorkItem, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleCustomer); err != nil {
		return nil, err
	}

	// Validate title
	if strings.TrimSpace(input.Title) == "" {
		return nil, fmt.Errorf("title is required: %w", model.ErrValidation)
	}
	if err := validateWorkItemTitle(input.Title); err != nil {
		return nil, err
	}
	if err := validateWorkItemDescription(input.Description); err != nil {
		return nil, err
	}

	// Default and validate priority
	if input.Priority == "" {
		input.Priority = model.PriorityMedium
	}
	if !isValidPriority(input.Priority) {
		return nil, fmt.Errorf("invalid priority %q: %w", input.Priority, model.ErrValidation)
	}

	// Validate queue belongs to this project
	q, err := s.queues.GetByID(ctx, input.QueueID)
	if err != nil {
		return nil, fmt.Errorf("queue not found: %w", model.ErrValidation)
	}
	if q.ProjectID != project.ID {
		return nil, fmt.Errorf("queue does not belong to this project: %w", model.ErrValidation)
	}

	// Determine initial status from the type-specific workflow
	initialStatus := "open"
	var slaTargetAt *time.Time
	if wfID, err := s.resolveWorkflowID(ctx, project.ID, model.WorkItemTypeTicket, project.DefaultWorkflowID); err == nil {
		if status, err := s.workflows.GetInitialStatus(ctx, wfID); err == nil {
			initialStatus = status.Name
		}
		if target, err := s.sla.GetTarget(ctx, project.ID, model.WorkItemTypeTicket, wfID, initialStatus, input.Priority); err == nil {
			slaTargetAt = ComputeSLATargetAtSimple(target.TargetSeconds, target.CalendarMode, project.BusinessHours)
		}
	}

	queueID := input.QueueID
	item := &model.WorkItem{
		ID:           uuid.Must(uuid.NewV7()),
		ProjectID:    project.ID,
		QueueID:      &queueID,
		Type:         model.WorkItemTypeTicket,
		Title:        strings.TrimSpace(input.Title),
		Description:  input.Description,
		Status:       initialStatus,
		Priority:     input.Priority,
		ReporterID:   info.UserID,
		Visibility:   model.VisibilityPortal,
		Labels:       []string{},
		CustomFields: map[string]interface{}{},
		SLATargetAt:  slaTargetAt,
	}

	if err := s.items.Create(ctx, item); err != nil {
		return nil, fmt.Errorf("creating portal ticket: %w", err)
	}

	// Record "created" event
	s.recordEvent(ctx, item.ID, info, "created", nil, nil, nil)

	// Initialize SLA elapsed tracking for the initial status
	if err := s.sla.InitElapsedOnCreate(ctx, item.ID, item.Status, time.Now()); err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to initialize SLA elapsed tracking")
	}

	log.Ctx(ctx).Info().
		Str("project_key", projectKey).
		Int("item_number", item.ItemNumber).
		Str("type", item.Type).
		Msg("portal ticket created")

	// Re-fetch to get DB-assigned timestamps
	created, err := s.items.GetByProjectAndNumber(ctx, project.ID, item.ItemNumber)
	if err != nil {
		return nil, fmt.Errorf("fetching created portal ticket: %w", err)
	}

	// Publish embed.index event for semantic search
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeWorkItem, created.ID, &created.ProjectID)

	return created, nil
}

// UpdatePortalTicketInput holds the allowed fields a customer can update on their own ticket.
type UpdatePortalTicketInput struct {
	Title       *string
	Description *string
}

// UpdatePortalTicket updates the title and/or description of a portal ticket.
// Only the reporter (customer) can update their own ticket.
func (s *WorkItemService) UpdatePortalTicket(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input UpdatePortalTicketInput) (*model.WorkItem, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleCustomer); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	// Customer can only update their own tickets
	if item.ReporterID != info.UserID {
		return nil, model.ErrNotFound
	}

	updateInput := UpdateWorkItemInput{
		Title:       input.Title,
		Description: input.Description,
	}
	if input.Description == nil && input.Title == nil {
		// Explicit null description = clear it
		updateInput.ClearDescription = true
	}

	return s.Update(ctx, &model.AuthInfo{
		UserID:     info.UserID,
		GlobalRole: model.RoleAdmin, // bypass role check in Update — we already validated
		Kind:       info.Kind,       // an agent stays one: the walls still apply
	}, projectKey, itemNumber, updateInput)
}

// viaAgentID is the id of the assistant agent whose chat's key made the
// request, or nil for a person, a JWT, a system key or no info at all.
func viaAgentID(info *model.AuthInfo) *uuid.UUID {
	if info == nil || info.ViaAgent == nil {
		return nil
	}
	id := info.ViaAgent.ID
	return &id
}

// CreatePortalComment creates a public comment on a work item in the portal context.
// The caller must be a customer (or higher role) on the project.
// Visibility is forced to "public".
// The comment row never takes a mark: it leaves ViaAgentID unset whatever
// info.ViaAgent says. Its comment_added event would still carry the mark's keys
// through eventActorFromAuthInfo; toPortalEventResponse drops them for customers.
func (s *WorkItemService) CreatePortalComment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, body string) (*model.Comment, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleCustomer); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("body is required: %w", model.ErrValidation)
	}

	comment := &model.Comment{
		ID:         uuid.Must(uuid.NewV7()),
		WorkItemID: item.ID,
		AuthorID:   &info.UserID,
		Body:       body,
		Visibility: model.VisibilityPublic,
	}

	if err := s.comments.Create(ctx, comment); err != nil {
		return nil, fmt.Errorf("creating portal comment: %w", err)
	}

	// Bump work item updated_at
	_ = s.items.TouchUpdatedAt(ctx, item.ID)

	// Record "comment_added" event
	s.recordEventWithMetadata(ctx, item.ID, info, "comment_added", model.VisibilityPublic, map[string]interface{}{
		"comment_id": comment.ID.String(),
		"preview":    body,
	})

	// Publish embed.index event for the new comment
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeComment, comment.ID, &project.ID)

	// Re-fetch to get DB-assigned timestamps
	return s.comments.GetByID(ctx, comment.ID)
}

// --- Comment methods ---

// CreateComment creates a new comment on a work item.
func (s *WorkItemService) CreateComment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input CreateCommentInput) (*model.Comment, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(input.Body) == "" {
		return nil, fmt.Errorf("body is required: %w", model.ErrValidation)
	}

	if input.Visibility == "" {
		input.Visibility = model.VisibilityInternal
	}
	if input.Visibility != model.VisibilityInternal && input.Visibility != model.VisibilityPublic {
		return nil, fmt.Errorf("invalid comment visibility %q: %w", input.Visibility, model.ErrValidation)
	}

	if input.ID == uuid.Nil {
		input.ID = uuid.Must(uuid.NewV7())
	}
	comment := &model.Comment{
		ID:         input.ID,
		WorkItemID: item.ID,
		AuthorID:   &info.UserID,
		Body:       input.Body,
		Visibility: input.Visibility,
		ViaAgentID: viaAgentID(info),
	}

	if err := s.comments.Create(ctx, comment); err != nil {
		return nil, fmt.Errorf("creating comment: %w", err)
	}

	// Bump work item updated_at
	_ = s.items.TouchUpdatedAt(ctx, item.ID)

	// Record "comment_added" event
	s.recordEventWithMetadata(ctx, item.ID, info, "comment_added", input.Visibility, map[string]interface{}{
		"comment_id": comment.ID.String(),
		"preview":    input.Body,
	})

	// Publish watcher notification for the new comment
	preview := input.Body
	if len(preview) > 100 {
		preview = preview[:100] + "..."
	}
	s.publishWatcherNotification(ctx, projectKey, project.ID, item, info.UserID, "comment_added", "", "", "", preview)

	// Publish comment-on-assigned notification for assignee
	s.publishCommentOnAssigned(ctx, projectKey, project.ID, item, info.UserID, preview)

	// Publish embed.index event for the new comment
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeComment, comment.ID, &project.ID)

	// Re-fetch to get DB-assigned timestamps
	return s.comments.GetByID(ctx, comment.ID)
}

// ListComments returns comments for a work item.
func (s *WorkItemService) ListComments(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, visibility string) ([]model.Comment, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	return s.comments.ListByWorkItem(ctx, item.ID, visibility)
}

// UpdateComment updates a comment's body and optionally its visibility. Only the author can edit their own comments.
func (s *WorkItemService) UpdateComment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, commentID uuid.UUID, body string, visibility string) (*model.Comment, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	comment, err := s.comments.GetByID(ctx, commentID)
	if err != nil {
		return nil, err
	}

	if comment.WorkItemID != item.ID {
		return nil, model.ErrNotFound
	}

	// Only the author can edit their own comments
	if comment.AuthorID == nil || *comment.AuthorID != info.UserID {
		return nil, model.ErrForbidden
	}

	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("body is required: %w", model.ErrValidation)
	}

	oldBody := comment.Body
	comment.Body = body
	if visibility != "" && isValidVisibility(visibility) {
		comment.Visibility = visibility
	}
	if err := s.comments.Update(ctx, comment); err != nil {
		return nil, fmt.Errorf("updating comment: %w", err)
	}

	// Record "comment_updated" event
	s.recordEventWithMetadata(ctx, item.ID, info, "comment_updated", comment.Visibility, map[string]interface{}{
		"comment_id":  commentID.String(),
		"old_preview": oldBody,
		"preview":     body,
	})

	// Reindex comment embedding
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeComment, commentID, &project.ID)

	return s.comments.GetByID(ctx, commentID)
}

// DeleteComment soft-deletes a comment, inline ones included. Only the author or
// project owner/admin can delete, and an agent user not while the project's
// delete switch is on.
func (s *WorkItemService) DeleteComment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, commentID uuid.UUID) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return err
	}

	if err := requirePerson(info, project, AgentActDelete); err != nil {
		return err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return err
	}

	comment, err := s.comments.GetByID(ctx, commentID)
	if err != nil {
		return err
	}

	if comment.WorkItemID != item.ID {
		return model.ErrNotFound
	}

	isAuthor := comment.AuthorID != nil && *comment.AuthorID == info.UserID
	if !isAuthor {
		if err := s.requireRole(ctx, info, project.ID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
			return model.ErrForbidden
		}
	}

	if err := s.comments.Delete(ctx, commentID); err != nil {
		return fmt.Errorf("deleting comment: %w", err)
	}

	s.recordEventWithMetadata(ctx, item.ID, info, "comment_deleted", model.VisibilityInternal, map[string]interface{}{
		"comment_id": commentID.String(),
	})

	// Delete comment embedding
	publishEmbedDelete(ctx, s.publisher, s.embedCache, model.EntityTypeComment, commentID)

	return nil
}

// --- Relation methods ---

// CreateRelation creates a relationship between two work items.
func (s *WorkItemService) CreateRelation(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input CreateRelationInput) (*RelationWithDisplay, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	sourceItem, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	// Validate relation type
	if input.RelationType == "parent_of" || input.RelationType == "child_of" {
		return nil, model.NewKeyedError(model.ErrValidation, "relation_type_use_sub_items", "use sub-items endpoints for parent/child hierarchy", nil)
	}
	if !isValidRelationType(input.RelationType) {
		return nil, fmt.Errorf("invalid relation type %q: %w", input.RelationType, model.ErrValidation)
	}

	// Parse target display ID (e.g. "INFRA-38")
	targetKey, targetNumber, err := parseDisplayID(input.TargetDisplayID)
	if err != nil {
		return nil, fmt.Errorf("invalid target_display_id %q: %w", input.TargetDisplayID, model.ErrValidation)
	}

	// A target in another namespace, or in a project the caller can't read,
	// gets the same error as a missing one so its existence isn't revealed.
	errTargetNotFound := fmt.Errorf("target work item not found: %w", model.ErrValidation)

	targetProject, err := s.projects.GetByKey(ctx, targetKey)
	if err != nil {
		return nil, errTargetNotFound
	}
	if !projectsInSameNamespace(project, targetProject) {
		return nil, errTargetNotFound
	}
	canRead, err := s.hasReadAccess(ctx, info, targetProject.ID)
	if err != nil {
		return nil, fmt.Errorf("checking target project access: %w", err)
	}
	if !canRead {
		return nil, errTargetNotFound
	}

	targetItem, err := s.items.GetByProjectAndNumber(ctx, targetProject.ID, targetNumber)
	if err != nil {
		return nil, errTargetNotFound
	}

	// Prevent self-relation
	if sourceItem.ID == targetItem.ID {
		return nil, fmt.Errorf("cannot create relation to self: %w", model.ErrValidation)
	}

	if err := s.checkBlockingLink(ctx, input.RelationType, sourceItem.ID, targetItem.ID); err != nil {
		return nil, err
	}

	relation := &model.WorkItemRelation{
		ID:           uuid.Must(uuid.NewV7()),
		SourceID:     sourceItem.ID,
		TargetID:     targetItem.ID,
		RelationType: input.RelationType,
		CreatedBy:    info.UserID,
	}

	if err := s.relations.Create(ctx, relation); err != nil {
		if errors.Is(err, model.ErrConflict) {
			return nil, errRelationExists
		}
		return nil, fmt.Errorf("creating relation: %w", err)
	}

	publishItemCheckMark(ctx, s.publisher, s.itemCheckCache, sourceItem.ID, targetItem.ID)

	sourceDisplayID := fmt.Sprintf("%s-%d", projectKey, itemNumber)
	targetDisplayID := fmt.Sprintf("%s-%d", targetKey, targetItem.ItemNumber)

	s.recordEventWithMetadata(ctx, sourceItem.ID, info, "relation_added", model.VisibilityInternal, map[string]interface{}{
		"relation_id":   relation.ID.String(),
		"relation_type": input.RelationType,
		"target":        targetDisplayID,
	})

	// Re-fetch to get DB-assigned created_at
	fetched, err := s.relations.GetByID(ctx, relation.ID)
	if err != nil {
		return nil, fmt.Errorf("fetching created relation: %w", err)
	}

	sourceCategory := ""
	if wfID, err := s.resolveWorkflowID(ctx, project.ID, sourceItem.Type, project.DefaultWorkflowID); err == nil {
		sourceCategory, _ = s.workflows.GetStatusCategory(ctx, wfID, sourceItem.Status)
	}
	targetCategory := ""
	if wfID, err := s.resolveWorkflowID(ctx, targetProject.ID, targetItem.Type, targetProject.DefaultWorkflowID); err == nil {
		targetCategory, _ = s.workflows.GetStatusCategory(ctx, wfID, targetItem.Status)
	}

	return &RelationWithDisplay{
		WorkItemRelation:     *fetched,
		SourceDisplayID:      sourceDisplayID,
		SourceTitle:          sourceItem.Title,
		SourceStatus:         sourceItem.Status,
		SourceStatusCategory: sourceCategory,
		SourcePriority:       sourceItem.Priority,
		TargetDisplayID:      targetDisplayID,
		TargetTitle:          targetItem.Title,
		TargetStatus:         targetItem.Status,
		TargetStatusCategory: targetCategory,
		TargetPriority:       targetItem.Priority,
	}, nil
}

var errRelationExists = model.NewKeyedError(model.ErrConflict, "relation_already_exists", "this link already exists", nil)

// checkBlockingLink rejects a blocks/blocked_by link between source and target
// that already exists in either spelling or would close a dependency cycle.
// Other relation types pass unchecked.
func (s *WorkItemService) checkBlockingLink(ctx context.Context, relationType string, sourceID, targetID uuid.UUID) error {
	var blocker, blocked uuid.UUID
	switch relationType {
	case model.RelationBlocks:
		blocker, blocked = sourceID, targetID
	case model.RelationBlockedBy:
		blocker, blocked = targetID, sourceID
	default:
		return nil
	}

	exists, err := s.relations.BlockingEdgeExists(ctx, blocker, blocked)
	if err != nil {
		return fmt.Errorf("checking existing blocking link: %w", err)
	}
	if exists {
		return errRelationExists
	}

	// The new edge blocker -> blocked closes a cycle if blocker is already
	// reachable from blocked.
	found, depthExceeded, err := s.relations.BlockingPathExists(ctx, blocked, blocker, model.MaxBlockingPathDepth)
	if err != nil {
		return fmt.Errorf("checking for a dependency cycle: %w", err)
	}
	if found {
		return model.NewKeyedError(model.ErrValidation, "relation_cycle", "this link would create a dependency loop", nil)
	}
	if depthExceeded {
		return model.NewKeyedError(model.ErrValidation, "relation_chain_too_deep",
			"this dependency chain is too long to check for loops", map[string]string{"max": strconv.Itoa(model.MaxBlockingPathDepth)})
	}
	return nil
}

// blockedStartWarning returns the blocked_item_started warning for itemID, or
// nil when it has no open blocker. A lookup failure is logged and yields nil:
// a warning must never fail the update it describes.
func (s *WorkItemService) blockedStartWarning(ctx context.Context, info *model.AuthInfo, itemID uuid.UUID) *model.WorkItemWarning {
	readable, hidden, err := s.splitReadableBlockers(ctx, info, itemID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("work_item_id", itemID.String()).Msg("failed to load open blockers for start warning")
		return nil
	}
	if len(readable) == 0 && hidden == 0 {
		return nil
	}
	ids := make([]string, len(readable))
	for i, b := range readable {
		ids[i] = b.DisplayID
	}
	return &model.WorkItemWarning{Code: model.WarningBlockedItemStarted, Blockers: ids, HiddenBlockers: hidden}
}

// splitReadableBlockers returns itemID's open blockers that info can read,
// and how many others there are.
func (s *WorkItemService) splitReadableBlockers(ctx context.Context, info *model.AuthInfo, itemID uuid.UUID) ([]model.BlockerRef, int, error) {
	blockers, err := s.relations.ListOpenBlockers(ctx, itemID)
	if err != nil {
		return nil, 0, fmt.Errorf("listing open blockers: %w", err)
	}
	readable := make([]model.BlockerRef, 0, len(blockers))
	hidden := 0
	canRead := map[uuid.UUID]bool{}
	for _, b := range blockers {
		ok, seen := canRead[b.ProjectID]
		if !seen {
			ok, err = s.hasReadAccess(ctx, info, b.ProjectID)
			if err != nil {
				return nil, 0, fmt.Errorf("checking blocker project access: %w", err)
			}
			canRead[b.ProjectID] = ok
		}
		if ok {
			readable = append(readable, b)
		} else {
			hidden++
		}
	}
	return readable, hidden, nil
}

// ListReadableOpenBlockers returns the open blockers of an item that the caller
// can read, and how many open blockers sit in projects they can't. The caller
// must be a member of the item's project, as for Get.
func (s *WorkItemService) ListReadableOpenBlockers(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]model.BlockerRef, int, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, 0, err
	}
	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, 0, err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, 0, err
	}
	return s.splitReadableBlockers(ctx, info, item.ID)
}

// ListRelations returns all relations for a work item, enriched with display IDs.
func (s *WorkItemService) ListRelations(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]RelationWithDisplay, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	relations, err := s.relations.ListByWorkItemWithDetails(ctx, item.ID)
	if err != nil {
		return nil, fmt.Errorf("listing relations: %w", err)
	}

	result := make([]RelationWithDisplay, len(relations))
	for i, rel := range relations {
		result[i] = RelationWithDisplay{
			WorkItemRelation:     rel.WorkItemRelation,
			SourceDisplayID:      fmt.Sprintf("%s-%d", rel.SourceProjectKey, rel.SourceItemNumber),
			SourceTitle:          rel.SourceTitle,
			SourceStatus:         rel.SourceStatus,
			SourceStatusCategory: rel.SourceStatusCategory,
			SourcePriority:       rel.SourcePriority,
			TargetDisplayID:      fmt.Sprintf("%s-%d", rel.TargetProjectKey, rel.TargetItemNumber),
			TargetTitle:          rel.TargetTitle,
			TargetStatus:         rel.TargetStatus,
			TargetStatusCategory: rel.TargetStatusCategory,
			TargetPriority:       rel.TargetPriority,
		}
	}

	return result, nil
}

// DeleteRelation removes a work item relation.
func (s *WorkItemService) DeleteRelation(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, relationID uuid.UUID) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return err
	}

	relation, err := s.relations.GetByID(ctx, relationID)
	if err != nil {
		return err
	}

	// Verify relation belongs to this work item
	if relation.SourceID != item.ID && relation.TargetID != item.ID {
		return model.ErrNotFound
	}

	if err := s.relations.Delete(ctx, relationID); err != nil {
		return fmt.Errorf("deleting relation: %w", err)
	}

	publishItemCheckMark(ctx, s.publisher, s.itemCheckCache, relation.SourceID, relation.TargetID)

	s.recordEventWithMetadata(ctx, item.ID, info, "relation_removed", model.VisibilityInternal, map[string]interface{}{
		"relation_id":   relationID.String(),
		"relation_type": relation.RelationType,
	})

	return nil
}

// --- Attachment methods ---

// UploadAttachment uploads a file and creates an attachment record.
func (s *WorkItemService) UploadAttachment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input CreateAttachmentInput) (*model.Attachment, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	safeFilename := filepath.Base(strings.TrimSpace(input.Filename))
	if safeFilename == "" || safeFilename == "." || safeFilename == ".." {
		return nil, fmt.Errorf("filename is required: %w", model.ErrValidation)
	}
	if input.Size <= 0 {
		return nil, fmt.Errorf("file is empty: %w", model.ErrValidation)
	}
	if input.Size > s.maxUploadSize {
		return nil, fmt.Errorf("file exceeds maximum size of %d bytes: %w", s.maxUploadSize, model.ErrValidation)
	}

	attachmentID := uuid.Must(uuid.NewV7())
	storageKey := fmt.Sprintf("%s/%s/%s/%s", project.ID, item.ID, attachmentID, safeFilename)

	if _, err := s.fileStorage.Put(ctx, storageKey, input.Reader, input.Size, input.ContentType); err != nil {
		return nil, fmt.Errorf("uploading file to storage: %w", err)
	}

	attachment := &model.Attachment{
		ID:          attachmentID,
		WorkItemID:  item.ID,
		UploaderID:  info.UserID,
		Filename:    safeFilename,
		ContentType: input.ContentType,
		SizeBytes:   input.Size,
		StorageKey:  storageKey,
		Comment:     input.Comment,
	}

	if err := s.attachments.Create(ctx, attachment); err != nil {
		// Best-effort cleanup of storage on DB failure
		_ = s.fileStorage.Delete(ctx, storageKey)
		return nil, fmt.Errorf("creating attachment record: %w", err)
	}

	// Bump work item updated_at
	_ = s.items.TouchUpdatedAt(ctx, item.ID)

	s.recordEventWithMetadata(ctx, item.ID, info, "attachment_added", model.VisibilityInternal, map[string]interface{}{
		"attachment_id": attachmentID.String(),
		"filename":      input.Filename,
		"size_bytes":    input.Size,
	})

	log.Ctx(ctx).Info().
		Str("project_key", projectKey).
		Int("item_number", itemNumber).
		Str("filename", input.Filename).
		Int64("size_bytes", input.Size).
		Msg("attachment uploaded")

	// Publish embed.index event for the new attachment
	publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeAttachment, attachmentID, &project.ID)

	return s.attachments.GetByID(ctx, attachmentID)
}

// ListAttachments returns all attachments for a work item.
func (s *WorkItemService) ListAttachments(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]model.Attachment, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	return s.attachments.ListByWorkItem(ctx, item.ID)
}

// GetAttachmentFile returns the attachment metadata and a reader for the file content.
func (s *WorkItemService) GetAttachmentFile(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, attachmentID uuid.UUID) (*model.Attachment, io.ReadCloser, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, nil, err
	}

	attachment, err := s.attachments.GetByID(ctx, attachmentID)
	if err != nil {
		return nil, nil, err
	}

	if attachment.WorkItemID != item.ID {
		return nil, nil, model.ErrNotFound
	}

	reader, _, err := s.fileStorage.Get(ctx, attachment.StorageKey)
	if err != nil {
		return nil, nil, fmt.Errorf("retrieving file from storage: %w", err)
	}

	return attachment, reader, nil
}

// DeleteAttachment soft-deletes an attachment. Only the uploader or project
// owner/admin can delete, and an agent user not while the project's delete switch
// is on.
func (s *WorkItemService) DeleteAttachment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, attachmentID uuid.UUID) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return err
	}

	if err := requirePerson(info, project, AgentActDelete); err != nil {
		return err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return err
	}

	attachment, err := s.attachments.GetByID(ctx, attachmentID)
	if err != nil {
		return err
	}

	if attachment.WorkItemID != item.ID {
		return model.ErrNotFound
	}

	isUploader := attachment.UploaderID == info.UserID
	if !isUploader {
		if err := s.requireRole(ctx, info, project.ID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
			return model.ErrForbidden
		}
	}

	if err := s.attachments.Delete(ctx, attachmentID); err != nil {
		return fmt.Errorf("deleting attachment: %w", err)
	}

	s.recordEventWithMetadata(ctx, item.ID, info, "attachment_removed", model.VisibilityInternal, map[string]interface{}{
		"attachment_id": attachmentID.String(),
		"filename":      attachment.Filename,
	})

	// Delete attachment embedding
	publishEmbedDelete(ctx, s.publisher, s.embedCache, model.EntityTypeAttachment, attachmentID)

	return nil
}

// UpdateAttachmentComment updates the comment on an attachment. Only the uploader or project owner/admin can update.
func (s *WorkItemService) UpdateAttachmentComment(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, attachmentID uuid.UUID, comment string) (*model.Attachment, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	attachment, err := s.attachments.GetByID(ctx, attachmentID)
	if err != nil {
		return nil, err
	}

	if attachment.WorkItemID != item.ID {
		return nil, model.ErrNotFound
	}

	isUploader := attachment.UploaderID == info.UserID
	if !isUploader {
		if err := s.requireRole(ctx, info, project.ID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
			return nil, model.ErrForbidden
		}
	}

	if err := s.attachments.UpdateComment(ctx, attachmentID, comment); err != nil {
		return nil, fmt.Errorf("updating attachment comment: %w", err)
	}

	attachment.Comment = comment
	return attachment, nil
}

// --- Event methods ---

// ListEvents returns events for a work item with optional visibility filter and actor info.
func (s *WorkItemService) ListEvents(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, visibility string) ([]model.WorkItemEventWithActor, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	return s.events.ListByWorkItemFiltered(ctx, item.ID, visibility)
}

// --- Authorization helpers ---

func (s *WorkItemService) requireMembership(ctx context.Context, info *model.AuthInfo, projectID uuid.UUID) error {
	if info.GlobalRole == model.RoleAdmin {
		return nil
	}
	if info.IsSystemKey() {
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

func (s *WorkItemService) requireRole(ctx context.Context, info *model.AuthInfo, projectID uuid.UUID, allowedRoles ...string) error {
	if info.GlobalRole == model.RoleAdmin {
		return nil
	}
	if info.IsSystemKey() {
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

// eventActorFromAuthInfo returns actor fields for a WorkItemEvent based on the auth info.
// System keys get ActorType "system_key" with key metadata; regular users get ActorType "user" with their UserID.
// A user whose key an assistant chat holds also gets the agent's key and name
// as they are now (ADEVT-918), so the event outlives a rename or deletion.
func eventActorFromAuthInfo(info *model.AuthInfo) (actorID *uuid.UUID, actorType string, metadata map[string]interface{}) {
	if info == nil {
		return nil, model.ActorTypeSystemKey, nil
	}
	if info.IsSystemKey() {
		return nil, model.ActorTypeSystemKey, map[string]interface{}{
			"key_id":   info.KeyID.String(),
			"key_name": info.KeyName,
		}
	}
	uid := info.UserID
	if info.ViaAgent != nil {
		return &uid, model.ActorTypeUser, map[string]interface{}{
			"via_agent_key":  info.ViaAgent.Key,
			"via_agent_name": info.ViaAgent.Name,
		}
	}
	return &uid, model.ActorTypeUser, nil
}

// --- Time entry methods ---

// LogTime creates a new time entry on a work item.
func (s *WorkItemService) LogTime(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input CreateTimeEntryInput) (*model.TimeEntry, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireRole(ctx, info, project.ID,
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	if input.DurationSeconds <= 0 {
		return nil, fmt.Errorf("duration_seconds must be positive: %w", model.ErrValidation)
	}

	if input.StartedAt.IsZero() {
		return nil, fmt.Errorf("started_at is required: %w", model.ErrValidation)
	}

	entry := &model.TimeEntry{
		ID:              uuid.Must(uuid.NewV7()),
		WorkItemID:      item.ID,
		UserID:          info.UserID,
		StartedAt:       input.StartedAt,
		DurationSeconds: input.DurationSeconds,
	}

	if strings.TrimSpace(input.Description) != "" {
		desc := input.Description
		entry.Description = &desc
	}

	if err := s.timeEntries.Create(ctx, entry); err != nil {
		return nil, fmt.Errorf("creating time entry: %w", err)
	}

	s.recordEventWithMetadata(ctx, item.ID, info, "time_logged", model.VisibilityInternal, map[string]interface{}{
		"time_entry_id":    entry.ID.String(),
		"duration_seconds": input.DurationSeconds,
	})

	return s.timeEntries.GetByID(ctx, entry.ID)
}

// ListTimeEntries returns all time entries for a work item.
func (s *WorkItemService) ListTimeEntries(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]model.TimeEntry, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	return s.timeEntries.ListByWorkItem(ctx, item.ID)
}

// GetTimeEntrySummary returns the total logged seconds for a work item.
func (s *WorkItemService) GetTimeEntrySummary(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (int, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return 0, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return 0, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return 0, err
	}

	return s.timeEntries.SumByWorkItem(ctx, item.ID)
}

// UpdateTimeEntry updates a time entry. Only the author or project owner/admin can edit.
func (s *WorkItemService) UpdateTimeEntry(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, entryID uuid.UUID, input UpdateTimeEntryInput) (*model.TimeEntry, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	entry, err := s.timeEntries.GetByID(ctx, entryID)
	if err != nil {
		return nil, err
	}

	if entry.WorkItemID != item.ID {
		return nil, model.ErrNotFound
	}

	// Author can edit, otherwise need owner/admin
	if entry.UserID != info.UserID {
		if err := s.requireRole(ctx, info, project.ID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
			return nil, model.ErrForbidden
		}
	}

	if input.StartedAt != nil {
		entry.StartedAt = *input.StartedAt
	}
	if input.DurationSeconds != nil {
		if *input.DurationSeconds <= 0 {
			return nil, fmt.Errorf("duration_seconds must be positive: %w", model.ErrValidation)
		}
		entry.DurationSeconds = *input.DurationSeconds
	}
	if input.ClearDescription {
		entry.Description = nil
	} else if input.Description != nil {
		entry.Description = input.Description
	}

	if err := s.timeEntries.Update(ctx, entry); err != nil {
		return nil, fmt.Errorf("updating time entry: %w", err)
	}

	s.recordEventWithMetadata(ctx, item.ID, info, "time_entry_updated", model.VisibilityInternal, map[string]interface{}{
		"time_entry_id": entryID.String(),
	})

	return s.timeEntries.GetByID(ctx, entryID)
}

// DeleteTimeEntry soft-deletes a time entry. Only the author or project owner/admin can delete.
func (s *WorkItemService) DeleteTimeEntry(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, entryID uuid.UUID) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return err
	}

	entry, err := s.timeEntries.GetByID(ctx, entryID)
	if err != nil {
		return err
	}

	if entry.WorkItemID != item.ID {
		return model.ErrNotFound
	}

	// Author can delete, otherwise need owner/admin
	if entry.UserID != info.UserID {
		if err := s.requireRole(ctx, info, project.ID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
			return model.ErrForbidden
		}
	}

	if err := s.timeEntries.Delete(ctx, entryID); err != nil {
		return fmt.Errorf("deleting time entry: %w", err)
	}

	s.recordEventWithMetadata(ctx, item.ID, info, "time_entry_deleted", model.VisibilityInternal, map[string]interface{}{
		"time_entry_id": entryID.String(),
	})

	return nil
}

// --- Event recording helpers ---

func (s *WorkItemService) recordEvent(ctx context.Context, workItemID uuid.UUID, info *model.AuthInfo, eventType string, fieldName, oldValue, newValue *string) {
	actorID, actorType, actorMeta := eventActorFromAuthInfo(info)
	md := map[string]interface{}{}
	for k, v := range actorMeta {
		md[k] = v
	}
	event := &model.WorkItemEvent{
		ID:         uuid.Must(uuid.NewV7()),
		WorkItemID: workItemID,
		ActorID:    actorID,
		ActorType:  actorType,
		EventType:  eventType,
		FieldName:  fieldName,
		OldValue:   oldValue,
		NewValue:   newValue,
		Metadata:   md,
		Visibility: model.VisibilityInternal,
	}
	if err := s.events.Create(ctx, event); err != nil {
		log.Ctx(ctx).Error().Err(err).
			Str("event_type", eventType).
			Str("work_item_id", workItemID.String()).
			Msg("failed to record work item event")
	}
}

func (s *WorkItemService) recordEventWithMetadata(ctx context.Context, workItemID uuid.UUID, info *model.AuthInfo, eventType, visibility string, metadata map[string]interface{}) {
	actorID, actorType, actorMeta := eventActorFromAuthInfo(info)
	for k, v := range actorMeta {
		metadata[k] = v
	}
	event := &model.WorkItemEvent{
		ID:         uuid.Must(uuid.NewV7()),
		WorkItemID: workItemID,
		ActorID:    actorID,
		ActorType:  actorType,
		EventType:  eventType,
		Metadata:   metadata,
		Visibility: visibility,
	}
	if err := s.events.Create(ctx, event); err != nil {
		log.Ctx(ctx).Error().Err(err).
			Str("event_type", eventType).
			Str("work_item_id", workItemID.String()).
			Msg("failed to record work item event")
	}
}

func (s *WorkItemService) recordFieldChange(ctx context.Context, workItemID uuid.UUID, info *model.AuthInfo, fieldName, oldValue, newValue string) {
	eventType := fieldName + "_updated"
	switch fieldName {
	case "status":
		eventType = "status_changed"
	case "priority":
		eventType = "priority_changed"
	}
	s.recordEvent(ctx, workItemID, info, eventType, &fieldName, &oldValue, &newValue)
}

// publishWatcherNotification publishes a watcher notification event (best-effort).
func (s *WorkItemService) publishWatcherNotification(_ context.Context, projectKey string, projectID uuid.UUID, item *model.WorkItem, actorID uuid.UUID, eventType, fieldName, oldValue, newValue, summary string) {
	if s.publisher == nil {
		return
	}
	evt := model.WatcherEvent{
		WorkItemID: item.ID,
		ProjectKey: projectKey,
		ProjectID:  projectID,
		ItemNumber: item.ItemNumber,
		Title:      item.Title,
		ActorID:    actorID,
		EventType:  eventType,
		FieldName:  fieldName,
		OldValue:   oldValue,
		NewValue:   newValue,
		Summary:    summary,
	}
	if err := s.publisher.Publish("notification.watcher", evt); err != nil {
		log.Ctx(context.Background()).Warn().Err(err).Msg("failed to publish watcher notification")
	}
}

// publishAssignment publishes an assignment notification event (best-effort).
func (s *WorkItemService) publishAssignment(_ context.Context, projectKey string, item *model.WorkItem, assignerID uuid.UUID) {
	if s.publisher == nil || item.AssigneeID == nil {
		return
	}
	// Don't notify when users assign to themselves
	if *item.AssigneeID == assignerID {
		return
	}
	evt := model.AssignmentEvent{
		WorkItemID: item.ID,
		ProjectKey: projectKey,
		ItemNumber: item.ItemNumber,
		Title:      item.Title,
		AssigneeID: *item.AssigneeID,
		AssignerID: assignerID,
		ProjectID:  item.ProjectID,
	}
	if err := s.publisher.Publish("notification.assignment", evt); err != nil {
		log.Ctx(context.Background()).Warn().Err(err).Msg("failed to publish assignment notification")
	}
}

// publishNewItem publishes a new-item notification event (best-effort).
func (s *WorkItemService) publishNewItem(_ context.Context, projectKey string, projectID uuid.UUID, item *model.WorkItem, creatorID uuid.UUID) {
	if s.publisher == nil {
		return
	}
	evt := model.NewItemEvent{
		WorkItemID: item.ID,
		ProjectKey: projectKey,
		ProjectID:  projectID,
		ItemNumber: item.ItemNumber,
		Title:      item.Title,
		CreatorID:  creatorID,
		Type:       item.Type,
	}
	if err := s.publisher.Publish("notification.new_item", evt); err != nil {
		log.Ctx(context.Background()).Warn().Err(err).Msg("failed to publish new item notification")
	}
}

// publishCommentOnAssigned publishes a comment-on-assigned notification event (best-effort).
func (s *WorkItemService) publishCommentOnAssigned(_ context.Context, projectKey string, projectID uuid.UUID, item *model.WorkItem, commenterID uuid.UUID, preview string) {
	if s.publisher == nil || item.AssigneeID == nil {
		return
	}
	// Don't notify when assignees comment on their own items
	if *item.AssigneeID == commenterID {
		return
	}
	evt := model.CommentOnAssignedEvent{
		WorkItemID:  item.ID,
		ProjectKey:  projectKey,
		ProjectID:   projectID,
		ItemNumber:  item.ItemNumber,
		Title:       item.Title,
		AssigneeID:  *item.AssigneeID,
		CommenterID: commenterID,
		Preview:     preview,
	}
	if err := s.publisher.Publish("notification.comment_assigned", evt); err != nil {
		log.Ctx(context.Background()).Warn().Err(err).Msg("failed to publish comment on assigned notification")
	}
}

func isClosedCategory(category string) bool {
	return category == model.CategoryDone || category == model.CategoryCancelled
}

// publishBlockersResolved publishes one blockers_resolved event for each open
// item that blocker blocked and that now has no open blocker. Recipients are
// each item's assignee and watchers who can read its project, without the
// actor; an item left with none publishes nothing. Best-effort: failures are
// logged, never returned.
func (s *WorkItemService) publishBlockersResolved(ctx context.Context, actorID uuid.UUID, blocker *model.WorkItem, blockerDisplayID, newCategory string) {
	if s.publisher == nil {
		return
	}
	unblocked, err := s.relations.ListUnblockedBy(ctx, blocker.ID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("work_item_id", blocker.ID.String()).Msg("failed to list items unblocked by status change")
		return
	}
	for _, x := range unblocked {
		recipients, err := s.blockersResolvedRecipients(ctx, actorID, x)
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("work_item_id", x.ID.String()).Msg("failed to resolve unblocked-item recipients")
			continue
		}
		readers, others, err := s.splitByProjectReadAccess(ctx, blocker.ProjectID, recipients)
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("work_item_id", x.ID.String()).Msg("failed to check blocker visibility for recipients")
			continue
		}
		// Only recipients who can read the blocker's project learn which item it was.
		for _, group := range []struct {
			ids         []uuid.UUID
			nameBlocker bool
		}{{readers, true}, {others, false}} {
			if len(group.ids) == 0 {
				continue
			}
			evt := model.BlockersResolvedEvent{
				WorkItemID:      x.ID,
				ProjectKey:      x.ProjectKey,
				ProjectID:       x.ProjectID,
				ItemNumber:      x.ItemNumber,
				Title:           x.Title,
				BlockerCategory: newCategory,
				ActorID:         actorID,
				RecipientIDs:    group.ids,
			}
			if group.nameBlocker {
				evt.BlockerDisplayID = blockerDisplayID
				evt.BlockerTitle = blocker.Title
			}
			if err := s.publisher.Publish(model.SubjectBlockersResolved, evt); err != nil {
				log.Ctx(ctx).Warn().Err(err).Msg("failed to publish blockers resolved notification")
			}
		}
	}
}

// splitByProjectReadAccess splits userIDs into those with a read role in
// projectID and the rest, keeping their order.
func (s *WorkItemService) splitByProjectReadAccess(ctx context.Context, projectID uuid.UUID, userIDs []uuid.UUID) (readers, others []uuid.UUID, err error) {
	for _, userID := range userIDs {
		member, err := s.members.GetByProjectAndUser(ctx, projectID, userID)
		switch {
		case err == nil && isReadRole(member.Role):
			readers = append(readers, userID)
		case err == nil || errors.Is(err, model.ErrNotFound):
			others = append(others, userID)
		default:
			return nil, nil, fmt.Errorf("checking blocker project membership: %w", err)
		}
	}
	return readers, others, nil
}

// blockersResolvedRecipients returns x's assignee and watchers, once each,
// without the actor or anyone who can't read x's project.
func (s *WorkItemService) blockersResolvedRecipients(ctx context.Context, actorID uuid.UUID, x model.UnblockedItem) ([]uuid.UUID, error) {
	candidates := []uuid.UUID{}
	if x.AssigneeID != nil {
		candidates = append(candidates, *x.AssigneeID)
	}
	watchers, err := s.watchers.ListByWorkItem(ctx, x.ID)
	if err != nil {
		return nil, fmt.Errorf("listing watchers: %w", err)
	}
	for _, w := range watchers {
		candidates = append(candidates, w.UserID)
	}

	seen := map[uuid.UUID]bool{actorID: true}
	var recipients []uuid.UUID
	for _, userID := range candidates {
		if seen[userID] {
			continue
		}
		seen[userID] = true
		member, err := s.members.GetByProjectAndUser(ctx, x.ProjectID, userID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				continue
			}
			return nil, fmt.Errorf("checking project membership: %w", err)
		}
		if isReadRole(member.Role) {
			recipients = append(recipients, userID)
		}
	}
	return recipients, nil
}

// publishStatusChange publishes a status-change notification event (best-effort).
func (s *WorkItemService) publishStatusChange(_ context.Context, projectKey string, projectID uuid.UUID, item *model.WorkItem, actorID uuid.UUID, oldStatus, newStatus, category string) {
	if s.publisher == nil || item.AssigneeID == nil {
		return
	}
	// Don't notify when assignees change their own item's status
	if *item.AssigneeID == actorID {
		return
	}
	// Only notify for in_progress, done, or cancelled categories
	if category != model.CategoryInProgress && category != model.CategoryDone && category != model.CategoryCancelled {
		return
	}
	evt := model.StatusChangeEvent{
		WorkItemID: item.ID,
		ProjectKey: projectKey,
		ProjectID:  projectID,
		ItemNumber: item.ItemNumber,
		Title:      item.Title,
		AssigneeID: *item.AssigneeID,
		ActorID:    actorID,
		OldStatus:  oldStatus,
		NewStatus:  newStatus,
		Category:   category,
	}
	if err := s.publisher.Publish("notification.status_change", evt); err != nil {
		log.Ctx(context.Background()).Warn().Err(err).Msg("failed to publish status change notification")
	}
}

// resolveWorkflowID returns the workflow ID for a given project and item type.
// It checks the type-workflow mapping first, then falls back to the project's default.
func (s *WorkItemService) resolveWorkflowID(ctx context.Context, projectID uuid.UUID, itemType string, fallback *uuid.UUID) (uuid.UUID, error) {
	mapping, err := s.typeWorkflows.GetByProjectAndType(ctx, projectID, itemType)
	if err == nil {
		return mapping.WorkflowID, nil
	}
	if fallback != nil {
		return *fallback, nil
	}
	return uuid.Nil, model.ErrNotFound
}

// startingStatus is the workflow and status a new item of itemType starts on:
// the type-specific workflow's initial status, or requested, as long as the
// workflow declares it and it is still open. Creating an item straight into a
// done/cancelled status would skip the resolution bookkeeping (resolved_at, SLA
// stop) that transitions do. The workflow is nil when none resolves. An agent
// user's create takes agentStartingStatus instead.
func (s *WorkItemService) startingStatus(ctx context.Context, project *model.Project, itemType, requested string) (*uuid.UUID, string, error) {
	status := "open"
	wfID, err := s.resolveWorkflowID(ctx, project.ID, itemType, project.DefaultWorkflowID)
	if err != nil {
		if requested != "" {
			// Without a resolvable workflow there is nothing to validate the status
			// against, so refuse rather than silently dropping the caller's choice.
			return nil, "", fmt.Errorf("cannot set status: no workflow resolved for type %q: %w", itemType, model.ErrValidation)
		}
		return nil, status, nil
	}
	if initial, err := s.workflows.GetInitialStatus(ctx, wfID); err == nil {
		status = initial.Name
	}
	if requested != "" {
		statuses, err := s.workflows.ListStatuses(ctx, wfID)
		if err != nil {
			return nil, "", fmt.Errorf("listing workflow statuses: %w", err)
		}
		if err := validateInitialStatus(requested, statuses); err != nil {
			return nil, "", err
		}
		status = requested
	}
	return &wfID, status, nil
}

// updateWorkflowID is the workflow an update leaves an item of itemType on:
// the one an agent's change was checked against, or, when there is no such
// change, resolveWorkflowID's answer.
func (s *WorkItemService) updateWorkflowID(ctx context.Context, project *model.Project, itemType string, change *statusChange) (uuid.UUID, error) {
	if change != nil {
		return change.NewWorkflow.ID, nil
	}
	return s.resolveWorkflowID(ctx, project.ID, itemType, project.DefaultWorkflowID)
}

// accumulateElapsedOnLeave computes the elapsed time for the current status
// using business-hours-aware calculation when applicable, then persists it.
// change is the update's checked change, as updateWorkflowID takes it.
func (s *WorkItemService) accumulateElapsedOnLeave(ctx context.Context, project *model.Project, item *model.WorkItem, change *statusChange, now time.Time) error {
	// Try to resolve the SLA target to check calendar mode
	if s.slaService != nil {
		wfID, err := s.updateWorkflowID(ctx, project, item.Type, change)
		if err == nil {
			target, err := s.sla.GetTarget(ctx, project.ID, item.Type, wfID, item.Status, item.Priority)
			if err == nil && target.CalendarMode == model.CalendarModeBusinessHours && project.BusinessHours != nil {
				// Compute business-aware elapsed seconds
				elapsed, err := s.sla.GetElapsed(ctx, item.ID, item.Status)
				if err == nil && elapsed.LastEnteredAt != nil {
					additionalSeconds := CalculateBusinessSeconds(*elapsed.LastEnteredAt, now, *project.BusinessHours)
					return s.sla.UpdateElapsedOnLeaveWithSeconds(ctx, item.ID, item.Status, additionalSeconds)
				}
			}
		}
	}

	// Fallback: wall-clock time (no SLA target, or 24x7 mode)
	return s.sla.UpdateElapsedOnLeave(ctx, item.ID, item.Status, now)
}

// --- Validation helpers ---

// validateWorkItemTitle checks length bounds on a work item title.
// Empty-title checks remain with callers since some paths allow empty (e.g. no-op update).
func validateWorkItemTitle(title string) error {
	if len(title) > model.MaxWorkItemTitleLen {
		return fmt.Errorf("title exceeds %d characters: %w", model.MaxWorkItemTitleLen, model.ErrValidation)
	}
	return nil
}

// validateWorkItemDescription enforces a max length on description content.
func validateWorkItemDescription(desc *string) error {
	if desc == nil {
		return nil
	}
	if utf8.RuneCountInString(*desc) > model.MaxWorkItemDescriptionLen {
		return fmt.Errorf("description exceeds %d characters: %w", model.MaxWorkItemDescriptionLen, model.ErrValidation)
	}
	return nil
}

// validateWorkItemCustomFields caps both the number of custom fields and the
// size of each key. Values aren't individually sized — the serialized blob
// size is capped by MaxWorkItemDescriptionLen in effect, since the repository
// stores the whole map as a JSON column.
func validateWorkItemCustomFields(cf map[string]interface{}) error {
	if len(cf) > model.MaxWorkItemCustomFields {
		return fmt.Errorf("too many custom fields (max %d): %w", model.MaxWorkItemCustomFields, model.ErrValidation)
	}
	for k := range cf {
		if len(k) > model.MaxWorkItemCustomFieldKey {
			return fmt.Errorf("custom field key exceeds %d characters: %w", model.MaxWorkItemCustomFieldKey, model.ErrValidation)
		}
	}
	return nil
}

func isValidWorkItemType(t string) bool {
	switch t {
	case model.WorkItemTypeTask, model.WorkItemTypeTicket, model.WorkItemTypeBug,
		model.WorkItemTypeFeedback, model.WorkItemTypeEpic:
		return true
	}
	return false
}

func isValidPriority(p string) bool {
	switch p {
	case model.PriorityCritical, model.PriorityHigh, model.PriorityMedium, model.PriorityLow:
		return true
	}
	return false
}

func isValidVisibility(v string) bool {
	switch v {
	case model.VisibilityInternal, model.VisibilityPortal, model.VisibilityPublic:
		return true
	}
	return false
}

// validateInitialStatus checks that a caller-supplied creation status names an
// open status of the given workflow. Done and cancelled statuses are rejected:
// items reach those through transitions, which is what records resolved_at.
func validateInitialStatus(status string, statuses []model.WorkflowStatus) error {
	for _, st := range statuses {
		if st.Name != status {
			continue
		}
		if st.Category == model.CategoryDone || st.Category == model.CategoryCancelled {
			return fmt.Errorf("status %q is not an open status: %w", status, model.ErrValidation)
		}
		return nil
	}
	return fmt.Errorf("status %q is not part of this work item's workflow: %w", status, model.ErrValidation)
}

func isValidSortField(s string) bool {
	switch s {
	case "created_at", "updated_at", "priority", "due_date", "item_number", "type", "title", "status", "sla_target_at", "complexity":
		return true
	}
	return false
}

func isValidRelationType(t string) bool {
	switch t {
	case model.RelationBlocks, model.RelationBlockedBy, model.RelationRelatesTo,
		model.RelationDuplicates, model.RelationCausedBy:
		return true
	}
	return false
}

// --- Watcher methods ---

// AddWatcher adds a user as a watcher on a work item.
// Members/admins/owners can add any project member. Viewers can only add themselves.
func (s *WorkItemService) AddWatcher(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, targetUserID uuid.UUID) (*model.WorkItemWatcher, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	// Viewers can only add themselves
	if info.GlobalRole != model.RoleAdmin {
		member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
		if err != nil {
			return nil, fmt.Errorf("checking membership: %w", err)
		}
		if member.Role == model.ProjectRoleViewer && targetUserID != info.UserID {
			return nil, model.ErrForbidden
		}
	}

	// Verify target user is a project member
	if _, err := s.members.GetByProjectAndUser(ctx, project.ID, targetUserID); err != nil {
		if err == model.ErrNotFound {
			return nil, fmt.Errorf("target user is not a project member: %w", model.ErrValidation)
		}
		return nil, fmt.Errorf("checking target membership: %w", err)
	}
	if err := refuseByID(ctx, s.users, targetUserID, agentNotAllowed); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	watcher := &model.WorkItemWatcher{
		ID:         uuid.Must(uuid.NewV7()),
		WorkItemID: item.ID,
		UserID:     targetUserID,
		AddedBy:    info.UserID,
	}

	if err := s.watchers.Create(ctx, watcher); err != nil {
		return nil, fmt.Errorf("adding watcher: %w", err)
	}

	s.recordEventWithMetadata(ctx, item.ID, info, "watcher_added", model.VisibilityInternal, map[string]interface{}{
		"watcher_user_id": targetUserID.String(),
	})

	return watcher, nil
}

// RemoveWatcher removes a user from a work item's watchers.
// Owners/admins can remove anyone. Members/viewers can only remove themselves.
func (s *WorkItemService) RemoveWatcher(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, targetUserID uuid.UUID) error {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return err
	}

	// Only owners/admins can remove other users
	if targetUserID != info.UserID {
		if err := s.requireRole(ctx, info, project.ID,
			model.ProjectRoleOwner, model.ProjectRoleAdmin); err != nil {
			return model.ErrForbidden
		}
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return err
	}

	if err := s.watchers.Delete(ctx, item.ID, targetUserID); err != nil {
		return fmt.Errorf("removing watcher: %w", err)
	}

	s.recordEventWithMetadata(ctx, item.ID, info, "watcher_removed", model.VisibilityInternal, map[string]interface{}{
		"watcher_user_id": targetUserID.String(),
	})

	return nil
}

// WatcherListResponse holds the response for listing watchers, which varies by role.
type WatcherListResponse struct {
	Watchers   []model.WorkItemWatcherWithUser `json:"watchers,omitempty"`
	Me         *model.WorkItemWatcher          `json:"me,omitempty"`
	OtherCount int                             `json:"other_count"`
	IsViewer   bool                            `json:"-"`
}

// ListWatchers returns watchers for a work item.
// Members/admins/owners see the full list. Viewers see only themselves + count.
func (s *WorkItemService) ListWatchers(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*WatcherListResponse, error) {
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return nil, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, err
	}

	// Determine if user is a viewer
	isViewer := false
	if info.GlobalRole != model.RoleAdmin {
		member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
		if err != nil {
			return nil, fmt.Errorf("checking membership: %w", err)
		}
		isViewer = member.Role == model.ProjectRoleViewer
	}

	if isViewer {
		// Viewers: return their own entry + total count
		isWatching, err := s.watchers.IsWatching(ctx, item.ID, info.UserID)
		if err != nil {
			return nil, fmt.Errorf("checking watch status: %w", err)
		}

		count, err := s.watchers.CountByWorkItem(ctx, item.ID)
		if err != nil {
			return nil, fmt.Errorf("counting watchers: %w", err)
		}

		resp := &WatcherListResponse{IsViewer: true}
		if isWatching {
			resp.Me = &model.WorkItemWatcher{
				WorkItemID: item.ID,
				UserID:     info.UserID,
			}
			resp.OtherCount = count - 1
		} else {
			resp.OtherCount = count
		}
		return resp, nil
	}

	// Non-viewers: return full list
	watchers, err := s.watchers.ListByWorkItem(ctx, item.ID)
	if err != nil {
		return nil, fmt.Errorf("listing watchers: %w", err)
	}

	return &WatcherListResponse{
		Watchers:   watchers,
		OtherCount: len(watchers),
	}, nil
}

// ToggleWatch toggles the current user's watch status on a work item.
func (s *WorkItemService) ToggleWatch(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (bool, error) {
	// An agent is never a watcher, so it can't toggle either way.
	if err := agentCallerNotAllowed(info); err != nil {
		return false, err
	}

	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return false, err
	}

	if err := s.requireMembership(ctx, info, project.ID); err != nil {
		return false, err
	}

	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return false, err
	}

	watching, err := s.watchers.IsWatching(ctx, item.ID, info.UserID)
	if err != nil {
		return false, fmt.Errorf("checking watch status: %w", err)
	}

	if watching {
		if err := s.watchers.Delete(ctx, item.ID, info.UserID); err != nil {
			return false, fmt.Errorf("removing watch: %w", err)
		}
		s.recordEventWithMetadata(ctx, item.ID, info, "watcher_removed", model.VisibilityInternal, map[string]interface{}{
			"watcher_user_id": info.UserID.String(),
		})
		return false, nil
	}

	watcher := &model.WorkItemWatcher{
		ID:         uuid.Must(uuid.NewV7()),
		WorkItemID: item.ID,
		UserID:     info.UserID,
		AddedBy:    info.UserID,
	}
	if err := s.watchers.Create(ctx, watcher); err != nil {
		return false, fmt.Errorf("adding watch: %w", err)
	}
	s.recordEventWithMetadata(ctx, item.ID, info, "watcher_added", model.VisibilityInternal, map[string]interface{}{
		"watcher_user_id": info.UserID.String(),
	})
	return true, nil
}

// ListWatchedItemIDs returns the IDs of work items the current user is watching, optionally scoped to a project.
func (s *WorkItemService) ListWatchedItemIDs(ctx context.Context, info *model.AuthInfo, projectKey string) ([]uuid.UUID, error) {
	var projectID *uuid.UUID
	if projectKey != "" {
		project, err := s.projects.GetByKey(ctx, projectKey)
		if err != nil {
			return nil, err
		}
		if err := s.requireMembership(ctx, info, project.ID); err != nil {
			return nil, err
		}
		projectID = &project.ID
	}

	return s.watchers.ListWatchedItemIDs(ctx, info.UserID, projectID)
}

// ListWatchedItems returns work items that the current user is watching, with standard filters and pagination.
// When projectKeys is empty, returns watched items across all projects the user is a member of.
// When projectKeys has one entry, scopes to that project. When multiple, scopes to those projects.
func (s *WorkItemService) ListWatchedItems(ctx context.Context, info *model.AuthInfo, projectKeys []string, filter *model.WorkItemFilter) (*model.WorkItemList, error) {
	if len(projectKeys) == 1 {
		// Single project: use original optimized path
		project, err := s.projects.GetByKey(ctx, projectKeys[0])
		if err != nil {
			return nil, err
		}
		if err := s.requireMembership(ctx, info, project.ID); err != nil {
			return nil, err
		}
		ids, err := s.watchers.ListWatchedItemIDs(ctx, info.UserID, &project.ID)
		if err != nil {
			return nil, fmt.Errorf("listing watched item IDs: %w", err)
		}
		if len(ids) == 0 {
			return &model.WorkItemList{Items: []model.WorkItem{}}, nil
		}
		filter.ItemIDs = ids
		result, err := s.items.List(ctx, project.ID, filter)
		if err != nil {
			return nil, err
		}
		s.attachRepoSummaries(ctx, result.Items)
		s.enrichWorkItemsWithHierarchy(ctx, info, result.Items)
		return result, nil
	}

	// Multi-project or all-projects path
	var projectIDs []uuid.UUID
	if len(projectKeys) > 0 {
		for _, key := range projectKeys {
			project, err := s.projects.GetByKey(ctx, key)
			if err != nil {
				return nil, err
			}
			if err := s.requireMembership(ctx, info, project.ID); err != nil {
				return nil, err
			}
			projectIDs = append(projectIDs, project.ID)
		}
	}

	// Get watched item IDs across all or selected projects
	var allIDs []uuid.UUID
	if len(projectIDs) == 0 {
		// All projects
		ids, err := s.watchers.ListWatchedItemIDs(ctx, info.UserID, nil)
		if err != nil {
			return nil, fmt.Errorf("listing watched item IDs: %w", err)
		}
		allIDs = ids
	} else {
		for _, pid := range projectIDs {
			pid := pid
			ids, err := s.watchers.ListWatchedItemIDs(ctx, info.UserID, &pid)
			if err != nil {
				return nil, fmt.Errorf("listing watched item IDs: %w", err)
			}
			allIDs = append(allIDs, ids...)
		}
	}

	if len(allIDs) == 0 {
		return &model.WorkItemList{Items: []model.WorkItem{}}, nil
	}

	filter.ItemIDs = allIDs
	filter.SkipProjectFilter = true
	result, err := s.items.List(ctx, uuid.Nil, filter)
	if err != nil {
		return nil, err
	}
	s.attachRepoSummaries(ctx, result.Items)
	s.enrichWorkItemsWithHierarchy(ctx, info, result.Items)
	return result, nil
}

func (s *WorkItemService) attachRepoSummaries(ctx context.Context, items []model.WorkItem) {
	if s.repoLinks == nil || len(items) == 0 {
		return
	}
	ids := make([]uuid.UUID, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	byItem, err := s.repoLinks.ListSummariesByWorkItems(ctx, ids)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("failed to load work item repository summaries")
		return
	}
	for i := range items {
		if repos := byItem[items[i].ID]; len(repos) > 0 {
			items[i].Repositories = repos
		}
	}
}

// ResolveProjectNamespaces returns namespace info for the given project keys.
func (s *WorkItemService) ResolveProjectNamespaces(ctx context.Context, projectKeys []string) (map[string]model.ProjectNamespaceInfo, error) {
	return s.projects.ResolveNamespaces(ctx, projectKeys)
}

// parseDisplayID parses a display ID like "INFRA-38" into project key and item number.
func parseDisplayID(displayID string) (string, int, error) {
	idx := strings.LastIndex(displayID, "-")
	if idx < 1 || idx >= len(displayID)-1 {
		return "", 0, fmt.Errorf("invalid display ID format")
	}
	key := displayID[:idx]
	numStr := displayID[idx+1:]
	num, err := strconv.Atoi(numStr)
	if err != nil || num <= 0 {
		return "", 0, fmt.Errorf("invalid item number in display ID")
	}
	return key, num, nil
}

// validateComplexity accepts one of the four complexity levels. Unset is not
// a value: callers clear with ClearComplexity.
func validateComplexity(value string) error {
	if !model.IsValidComplexity(value) {
		return model.NewKeyedError(model.ErrValidation, "complexity_invalid",
			"complexity must be one of low, medium, high or xhigh", map[string]string{"value": value})
	}
	return nil
}

func strPtr(s string) *string {
	return &s
}
