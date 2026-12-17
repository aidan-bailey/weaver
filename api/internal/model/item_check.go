package model

import (
	"bytes"
	"time"

	"github.com/google/uuid"
)

const (
	// SettingFeatureItemChecks is the system_settings key of the item-checks
	// switch, a JSON boolean that is off when the key is absent.
	SettingFeatureItemChecks = "feature_item_checks"
	// SettingItemChecksStatus is the system_settings key the worker writes
	// (an ItemChecksPause) while model calls are paused, and deletes once a
	// call succeeds.
	SettingItemChecksStatus = "item_checks_status"
	// SubjectItemCheckMark is the event subject for marking work items as
	// changed, so their checks are queued. Its payload is ItemCheckMarkEvent.
	SubjectItemCheckMark = "item_check.mark"

	// FindingDuplicate: both items ask for substantially the same work. Both ways.
	FindingDuplicate = "duplicate"
	// FindingOverlap: part of one item's work is also asked for by the other. Both ways.
	FindingOverlap = "overlap"
	// FindingConflict: neither item is done, and they want things that cannot
	// both hold. Both ways.
	FindingConflict = "conflict"
	// FindingStale: the subject states or assumes something that the other
	// item's decision or work made untrue. Subject only.
	FindingStale = "stale"
	// FindingSelfStale: the subject's description contradicts a decision its
	// own comments record. Subject only.
	FindingSelfStale = "self_stale"

	// FindingConfidenceHigh is the confidence of a finding the check is sure of.
	FindingConfidenceHigh = "high"
	// FindingConfidenceMedium is the confidence of a finding the check thinks
	// is probably real. Low-confidence findings are dropped, never stored.
	FindingConfidenceMedium = "medium"

	// ItemCheckStateOpen: the item is not deleted and its status category is
	// todo or in_progress.
	ItemCheckStateOpen = "open"
	// ItemCheckStateClosed: the item is not deleted and its status category is
	// any other category.
	ItemCheckStateClosed = "closed"
	// ItemCheckStateGone: the item is deleted, or its project is.
	ItemCheckStateGone = "gone"
)

// findingKind is the one list of the finding kinds: ok says kind is one of
// them, and bothWays that it describes both of its items equally. A new kind
// is added here, which makes it choose a side.
func findingKind(kind string) (bothWays, ok bool) {
	switch kind {
	case FindingDuplicate, FindingOverlap, FindingConflict:
		return true, true
	case FindingStale, FindingSelfStale:
		return false, true
	}
	return false, false
}

// ValidFindingKind reports whether kind is one of the five finding kinds.
func ValidFindingKind(kind string) bool {
	_, ok := findingKind(kind)
	return ok
}

// FindingKindBothWays reports whether a finding of kind describes both of its
// items equally (duplicate, overlap, conflict), so either item's report lands
// on the same row. The other kinds describe only their subject.
func FindingKindBothWays(kind string) bool {
	bothWays, _ := findingKind(kind)
	return bothWays
}

// FindingKey orders a finding's two items for storage: both-ways kinds by UUID
// bytes (a < b), subject-only kinds as (subject, other). subjectIsA says which
// side the subject landed on. Callers pass other == subject only for
// self_stale: the item check's parser drops any other kind that names the
// subject as its other item (TestParseItemCheckFindings_DropsAPairFindingAgainstTheSubject).
func FindingKey(kind string, subject, other uuid.UUID) (a, b uuid.UUID, subjectIsA bool) {
	if !FindingKindBothWays(kind) {
		return subject, other, true
	}
	if bytes.Compare(subject[:], other[:]) > 0 {
		return other, subject, false
	}
	return subject, other, true
}

// ItemCheckMarkEvent is the payload of a SubjectItemCheckMark event: the work
// items that changed and so need their checks queued.
type ItemCheckMarkEvent struct {
	WorkItemIDs []uuid.UUID `json:"work_item_ids"`
}

// ItemCheckClaim is a queue row a check worker has leased. Seq is the row's
// seq when the claim was read; a finished check clears the row's due time only
// while seq is unchanged, so a change made during the check stays queued.
type ItemCheckClaim struct {
	WorkItemID uuid.UUID
	Seq        int64
	Attempts   int
	InputHash  string // "" when never checked
}

// ItemCheckRelation is a relation touching a subject or candidate item, with
// the display IDs of both ends for the model prompt.
type ItemCheckRelation struct {
	SourceID, TargetID               uuid.UUID
	SourceDisplayID, TargetDisplayID string
	Type                             string
}

// ItemCheckComment is a comment on an item as the model prompt shows it.
type ItemCheckComment struct {
	Author    string
	CreatedAt time.Time
	Body      string
}

// ItemCheckItem is a work item as the item check reads it: its own fields,
// its parent, its relations and its comments.
type ItemCheckItem struct {
	ID, ProjectID   uuid.UUID
	DisplayID       string // KEY-N
	Number          int
	Type, Title     string
	Description     string
	Status          string // the status name
	Category        string // todo, in_progress, done, cancelled or ""
	CreatedAt       time.Time
	ResolvedAt      *time.Time
	ParentID        *uuid.UUID
	ParentDisplayID string              // "" when none or the parent is deleted
	Relations       []ItemCheckRelation // every relation touching the item, oldest first
	Comments        []ItemCheckComment  // oldest first, internal ones included
}

// Open reports whether the item's status category is todo or in_progress.
// Only open items are subjects of a check.
func (i ItemCheckItem) Open() bool {
	return i.Category == CategoryTodo || i.Category == CategoryInProgress
}

// ItemFindingUpsert is one finding a check reports about its subject, as the
// worker stores it.
type ItemFindingUpsert struct {
	Kind             string
	OtherID          uuid.UUID // the subject's own ID for self_stale
	SubjectStatement string
	OtherStatement   string
	Explanation      string
	Confidence       string
}

// ItemCheckApply is one completed check of a subject: the findings it reports,
// with the Seq and InputHash it read. The queue row's due time is cleared only
// while Seq is unchanged.
type ItemCheckApply struct {
	SubjectID uuid.UUID
	Seq       int64
	InputHash string
	Findings  []ItemFindingUpsert
	Now       time.Time
}

// ItemFindingOther is the item on the other side of a finding, as one of the
// finding's items shows it.
type ItemFindingOther struct {
	ID             uuid.UUID
	DisplayID      string
	ProjectKey     string
	ItemNumber     int
	Title          string
	Status         string
	StatusCategory string
}

// ItemFinding is a finding as one of its items shows it: Statement is that
// item's side, OtherStatement the other's.
type ItemFinding struct {
	ID             uuid.UUID
	Kind           string
	Confidence     string
	Explanation    string
	Statement      string
	OtherStatement string
	Other          ItemFindingOther
	DismissedAt    *time.Time
	DismissedBy    *uuid.UUID
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// FindingRestoreResult is what restoring a finding did.
type FindingRestoreResult string

const (
	// FindingRestoreUnchanged: the finding was not dismissed, or no longer
	// exists, so nothing changed.
	FindingRestoreUnchanged FindingRestoreResult = "unchanged"
	// FindingRestored: the finding's dismissal was cleared; some item reports it.
	FindingRestored FindingRestoreResult = "restored"
	// FindingRestoreRemoved: no item reports the finding any more, so it was
	// deleted instead of shown again.
	FindingRestoreRemoved FindingRestoreResult = "removed"
)

// ItemChecksPause is the value of the item_checks_status setting while the
// worker's model calls are paused: why, what the user should know, when the
// pause began, and when the worker next probes the model.
type ItemChecksPause struct {
	Reason  string    `json:"reason"`
	Message string    `json:"message"`
	Since   time.Time `json:"since"`
	RetryAt time.Time `json:"retry_at"`
}

// ItemChecksStatus is the admin view of item checks: whether the feature is
// on, how many items wait for a check, and the pause if the model is down.
type ItemChecksStatus struct {
	Enabled bool             `json:"enabled"`
	Waiting int              `json:"waiting"`
	Paused  *ItemChecksPause `json:"paused"`
}
