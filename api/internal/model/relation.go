package model

import (
	"time"

	"github.com/google/uuid"
)

// WorkItemRelation represents a relationship between two work items.
type WorkItemRelation struct {
	ID           uuid.UUID `json:"id"`
	SourceID     uuid.UUID `json:"source_id"`
	TargetID     uuid.UUID `json:"target_id"`
	RelationType string    `json:"relation_type"`
	CreatedBy    uuid.UUID `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
}

// WorkItemRelationWithDetails is a relation enriched with display info from JOINed work items and projects.
type WorkItemRelationWithDetails struct {
	WorkItemRelation
	SourceProjectKey      string
	SourceItemNumber      int
	SourceTitle           string
	SourceStatus          string
	SourceStatusCategory  string
	SourcePriority        string
	TargetProjectKey      string
	TargetItemNumber      int
	TargetTitle           string
	TargetStatus          string
	TargetStatusCategory  string
	TargetPriority        string
}

// RelationItem is one end of a relation: the item's display fields, its
// project and namespace, and its status category ("" when its status is missing
// from the workflow). It has no JSON tags; the handler shapes the response.
type RelationItem struct {
	ID             uuid.UUID
	ProjectID      uuid.UUID
	ProjectKey     string
	NamespaceSlug  string
	ItemNumber     int
	Type           string
	Title          string
	Status         string
	StatusCategory string
}

// RelationWithEnds is a relation with both of its ends' items.
type RelationWithEnds struct {
	WorkItemRelation
	Source RelationItem
	Target RelationItem
}

// ItemRelations is the relations that touch a page of work items, with the
// items at their ends.
type ItemRelations struct {
	Relations    []WorkItemRelation
	RelatedItems []RelationItem
}

// Relation type constants.
const (
	RelationBlocks     = "blocks"
	RelationBlockedBy  = "blocked_by"
	RelationRelatesTo  = "relates_to"
	RelationDuplicates = "duplicates"
	RelationCausedBy   = "caused_by"
)

// MaxBlockingPathDepth caps the cycle check's walk along blocking edges. A
// chain longer than this is rejected rather than walked further.
const MaxBlockingPathDepth = 50

// BlockerSummary counts a work item's open blockers. Open is 0 for an item
// that is itself done or cancelled.
type BlockerSummary struct {
	Open int `json:"open"`
}

// BlockerRef identifies one open blocker of a work item.
type BlockerRef struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	DisplayID string
	Title     string
}

// UnblockedItem is an open work item left with no open blockers once a given
// blocker closed.
type UnblockedItem struct {
	ID         uuid.UUID
	ProjectID  uuid.UUID
	ProjectKey string
	ItemNumber int
	Title      string
	AssigneeID *uuid.UUID
}
