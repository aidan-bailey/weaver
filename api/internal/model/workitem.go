package model

import (
	"time"

	"github.com/google/uuid"
)

// Work item type constants.
const (
	WorkItemTypeTask     = "task"
	WorkItemTypeTicket   = "ticket"
	WorkItemTypeBug      = "bug"
	WorkItemTypeFeedback = "feedback"
	WorkItemTypeEpic     = "epic"
)

// Work item priority constants.
const (
	PriorityCritical = "critical"
	PriorityHigh     = "high"
	PriorityMedium   = "medium"
	PriorityLow      = "low"
)

// Work item complexity levels, from lowest to highest. An item's complexity is
// one of these or unset (NULL); there is no default.
const (
	ComplexityLow    = "low"
	ComplexityMedium = "medium"
	ComplexityHigh   = "high"
	ComplexityXHigh  = "xhigh"
)

// Complexities lists the levels in ascending order. It returns a new slice
// each call, so no caller can change the level set.
func Complexities() []string {
	return []string{ComplexityLow, ComplexityMedium, ComplexityHigh, ComplexityXHigh}
}

// IsValidComplexity reports whether s is one of the four complexity levels.
func IsValidComplexity(s string) bool {
	switch s {
	case ComplexityLow, ComplexityMedium, ComplexityHigh, ComplexityXHigh:
		return true
	}
	return false
}

// Work item visibility constants.
const (
	VisibilityInternal = "internal"
	VisibilityPortal   = "portal"
	VisibilityPublic   = "public"
)

// Work item input size limits. Enforced at the service layer to prevent
// pathological payloads from hitting the database.
const (
	MaxWorkItemTitleLen       = 500
	MaxWorkItemDescriptionLen = 100_000
	MaxWorkItemLabels         = 50
	MaxWorkItemCustomFields   = 50
	MaxWorkItemCustomFieldKey = 100
	MaxSearchQueryLen         = 200
	MaxSubItemDepth           = 8
)

// ParentSummary is a compact summary of a work item's parent.
type ParentSummary struct {
	ID             uuid.UUID `json:"id"`
	ProjectKey     string    `json:"project_key"`
	ItemNumber     int       `json:"item_number"`
	DisplayID      string    `json:"display_id"`
	Title          string    `json:"title"`
	Status         string    `json:"status"`
	StatusCategory string    `json:"status_category"`
}

// Values of WorkItemFilter.Dependency.
const (
	// DependencyBlocked matches open items with at least one open blocker.
	DependencyBlocked = "blocked"
	// DependencyReady matches items in a todo status with no open blocker.
	DependencyReady = "ready"
)

// IsValidDependency reports whether v is a WorkItemFilter.Dependency value.
func IsValidDependency(v string) bool {
	return v == DependencyBlocked || v == DependencyReady
}

// WarningBlockedItemStarted is the code of the warning returned when an update
// moves a work item with open blockers into an in-progress status.
const WarningBlockedItemStarted = "blocked_item_started"

// WarningTransitionActionFailed is the code of the warning returned when a
// transition action fails after the status change was saved.
const WarningTransitionActionFailed = "transition_action_failed"

// WorkItemWarning is advice returned alongside a successful update. It never
// stops the update.
type WorkItemWarning struct {
	Code           string   `json:"code"`
	Blockers       []string `json:"blockers"`        // display IDs of open blockers the caller can read
	HiddenBlockers int      `json:"hidden_blockers"` // open blockers in projects the caller can't read

	// Params and ReasonParams carry the values a client interpolates into the
	// message for Code and into the message for Params["reason"].
	Params       map[string]string `json:"params,omitempty"`
	ReasonParams map[string]string `json:"reason_params,omitempty"`
}

// SubItemSummary holds rollup counts of a work item's direct sub-items.
type SubItemSummary struct {
	Total     int `json:"total"`
	Completed int `json:"completed"`
	// Blocked counts direct sub-items that are open and have an open blocker.
	// It never affects Total or Completed.
	Blocked int `json:"blocked"`
}

// SubItemDetail represents a direct sub-item with status, assignee, nested rollup info and open-blocker count.
type SubItemDetail struct {
	ID                  uuid.UUID       `json:"id"`
	ProjectID           uuid.UUID       `json:"project_id"`
	ProjectKey          string          `json:"project_key"`
	ItemNumber          int             `json:"item_number"`
	DisplayID           string          `json:"display_id"`
	Type                string          `json:"type"`
	Title               string          `json:"title"`
	Status              string          `json:"status"`
	StatusCategory      string          `json:"status_category"`
	Priority            string          `json:"priority"`
	AssigneeID          *uuid.UUID      `json:"assignee_id,omitempty"`
	AssigneeDisplayName *string         `json:"assignee_display_name,omitempty"`
	AssigneeKind        string          `json:"assignee_kind"`
	AssigneeAgentIcon   string          `json:"assignee_agent_icon,omitempty"`
	Position            int             `json:"position"`
	SubItemSummary      *SubItemSummary `json:"sub_item_summary,omitempty"`
	BlockerSummary      BlockerSummary  `json:"blocker_summary"`
}

// DetachedSubItemLink records a parent-child link severed during project deletion or namespace migration.
type DetachedSubItemLink struct {
	ChildID         uuid.UUID `json:"child_id"`
	ChildDisplayID  string    `json:"child_display_id"`
	ChildTitle      string    `json:"child_title"`
	ParentID        uuid.UUID `json:"parent_id"`
	ParentDisplayID string    `json:"parent_display_id"`
	ParentTitle     string    `json:"parent_title"`
}

// WorkItem represents a task, ticket, bug, feedback item, or epic.
type WorkItem struct {
	ID             uuid.UUID       `json:"id"`
	ProjectID      uuid.UUID       `json:"project_id"`
	QueueID        *uuid.UUID      `json:"queue_id,omitempty"`
	MilestoneID    *uuid.UUID      `json:"milestone_id,omitempty"`
	ParentID       *uuid.UUID      `json:"parent_id,omitempty"`
	ParentPosition int             `json:"parent_position"`
	Parent         *ParentSummary  `json:"parent,omitempty"`
	SubItemSummary *SubItemSummary `json:"sub_item_summary,omitempty"`
	BlockerSummary BlockerSummary  `json:"blocker_summary"`
	// OpenFindingsCount is the number of undismissed item-check findings the
	// item shows. Only the item reads and lists that enrich the item set it:
	// it is 0 with item checks off, and wherever the item is embedded
	// unenriched, as in an event's payload.
	OpenFindingsCount int                    `json:"open_findings_count"`
	ItemNumber        int                    `json:"item_number"`
	DisplayID         string                 `json:"display_id"`
	Type              string                 `json:"type"`
	Title             string                 `json:"title"`
	Description       *string                `json:"description,omitempty"`
	Status            string                 `json:"status"`
	Priority          string                 `json:"priority"`
	AssigneeID        *uuid.UUID             `json:"assignee_id,omitempty"`
	ReporterID        uuid.UUID              `json:"reporter_id"`
	ReporterName      string                 `json:"reporter_name"`
	ReporterKind      string                 `json:"reporter_kind"`
	ReporterAgentIcon string                 `json:"reporter_agent_icon,omitempty"`
	PortalContactID   *uuid.UUID             `json:"portal_contact_id,omitempty"`
	Visibility        string                 `json:"visibility"`
	Labels            []string               `json:"labels"`        // qualified names, derived from LabelDetails
	LabelDetails      []ItemLabel            `json:"label_details"` // filled by every read; the label tables are the only store
	Repositories      []WorkItemRepoSummary  `json:"repositories,omitempty"`
	Complexity        *string                `json:"complexity,omitempty"`
	CustomFields      map[string]interface{} `json:"custom_fields"`
	DueDate           *time.Time             `json:"due_date,omitempty"`
	ResolvedAt        *time.Time             `json:"resolved_at,omitempty"`
	EstimatedSeconds  *int                   `json:"estimated_seconds,omitempty"`
	SLATargetAt       *time.Time             `json:"sla_target_at,omitempty"`
	StatusCategory    string                 `json:"status_category,omitempty"` // set only by ListAcross
	CreatedAt         time.Time              `json:"created_at"`
	UpdatedAt         time.Time              `json:"updated_at"`
	DeletedAt         *time.Time             `json:"-"`
}

// Actor type constants for work item events.
const (
	ActorTypeUser      = "user"
	ActorTypeSystemKey = "system_key"
)

// WorkItemEvent records a state change on a work item (audit trail).
type WorkItemEvent struct {
	ID         uuid.UUID              `json:"id"`
	WorkItemID uuid.UUID              `json:"work_item_id"`
	ActorID    *uuid.UUID             `json:"actor_id,omitempty"`
	ActorType  string                 `json:"actor_type"`
	EventType  string                 `json:"event_type"`
	FieldName  *string                `json:"field_name,omitempty"`
	OldValue   *string                `json:"old_value,omitempty"`
	NewValue   *string                `json:"new_value,omitempty"`
	Metadata   map[string]interface{} `json:"metadata"`
	Visibility string                 `json:"visibility"`
	CreatedAt  time.Time              `json:"created_at"`
}

// LabelFilterList is one of the label lists of a work item filter: label ids
// and label names. A name is as the caller typed it (the query compares it
// case-insensitively) and is either a label's own name or, for a repository
// label, "<repository name>/<label name>".
type LabelFilterList struct {
	IDs   []uuid.UUID
	Names []string // as typed, trimmed
}

// Empty reports whether the list names no label.
func (l LabelFilterList) Empty() bool {
	return len(l.IDs) == 0 && len(l.Names) == 0
}

// WorkItemFilter holds all possible filter criteria for listing work items.
type WorkItemFilter struct {
	Types                            []string        // filter by type (multiple allowed)
	Statuses                         []string        // filter by status (multiple allowed)
	Priorities                       []string        // filter by priority (multiple allowed)
	AssigneeID                       *uuid.UUID      // specific assignee (deprecated, single-value)
	AssigneeIDs                      []uuid.UUID     // specific assignees (multiple allowed)
	Unassigned                       bool            // true = include WHERE assignee_id IS NULL
	AssigneeMe                       bool            // true = include the caller's user ID
	QueueID                          *uuid.UUID      // filter by queue
	ReporterID                       *uuid.UUID      // filter by reporter (customer's own tickets)
	MilestoneIDs                     []uuid.UUID     // filter by milestone (multiple allowed)
	MilestoneNone                    bool            // true = WHERE milestone_id IS NULL
	Complexities                     []string        // filter by complexity level (any of)
	ComplexityNone                   bool            // true = include items with no complexity set
	SourceRepoIDs                    []uuid.UUID     // filter by linked source repository (any of)
	SourceRepoNone                   bool            // true = items with no linked (non-deleted) repository
	ParentID                         *uuid.UUID      // children of a specific parent
	ParentDisplayID                  string          // filter children of parent by display ID (resolved in service layer)
	ParentNone                       bool            // true = top-level items only (parent_id IS NULL)
	HasParent                        *bool           // true = has parent; false = top-level only (parent_id IS NULL)
	HasSubItems                      *bool           // true = has non-deleted direct sub-items; false = has none
	Dependency                       string          // "", DependencyBlocked or DependencyReady
	HasProblems                      bool            // true = only items that show at least one open item check finding
	LabelsAll, LabelsAny, LabelsNone LabelFilterList // carries every label / at least one / none of them
	ItemIDs                          []uuid.UUID     // filter to specific item IDs (used by watchlist)
	SkipProjectFilter                bool            // when true, do not add project_id condition (cross-project queries)
	ProjectIDs                       []uuid.UUID     // when non-empty, restrict to these projects (replaces the single project_id condition)
	StatusCategories                 []string        // filter by workflow status category: todo, in_progress, done, cancelled
	Search                           string          // full-text search query
	Sort                             string          // sort field: created_at, updated_at, priority, due_date, item_number
	Order                            string          // asc or desc
	ExcludeResolved                  bool            // true = WHERE resolved_at IS NULL (hide completed)
	Cursor                           *uuid.UUID      // cursor-based pagination: items after this ID
	Limit                            int             // page size (max 100, default 50)
}

// WorkItemList is the paginated result for work item listings.
type WorkItemList struct {
	Items   []WorkItem `json:"items"`
	Cursor  string     `json:"cursor"`
	HasMore bool       `json:"has_more"`
	Total   int        `json:"total"`
}

// WorkItemEventWithActor is a WorkItemEvent enriched with actor display info.
type WorkItemEventWithActor struct {
	WorkItemEvent
	ActorDisplayName *string `json:"actor_display_name,omitempty"`
	ActorKind        string  `json:"actor_kind"`
	ActorAgentIcon   string  `json:"actor_agent_icon,omitempty"`
}
