package model

import (
	"time"

	"github.com/google/uuid"
)

// Milestone status constants.
const (
	MilestoneStatusOpen   = "open"
	MilestoneStatusClosed = "closed"
)

// Milestone represents a progress tracking target within a project.
type Milestone struct {
	ID          uuid.UUID  `json:"id"`
	ProjectID   uuid.UUID  `json:"project_id"`
	Name        string     `json:"name"`
	Description *string    `json:"description,omitempty"`
	DueDate     *time.Time `json:"due_date,omitempty"`
	Status      string     `json:"status"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// MilestoneWithProgress is a Milestone enriched with work item counts and time aggregates.
type MilestoneWithProgress struct {
	Milestone
	OpenCount             int `json:"open_count"`
	ClosedCount           int `json:"closed_count"`
	TotalCount            int `json:"total_count"`
	TotalEstimatedSeconds int `json:"total_estimated_seconds"`
	TotalSpentSeconds     int `json:"total_spent_seconds"`
}

// Page bounds for MilestonePage.Limit.
const (
	DefaultMilestonePageLimit = 50
	MaxMilestonePageLimit     = 100
)

// MilestonePage selects one keyset page of a cross-project milestone listing.
// Status is "", MilestoneStatusOpen or MilestoneStatusClosed; Cursor is the ID
// of the last milestone of the previous page; a Limit outside 1..max falls back
// to the default (or the max).
type MilestonePage struct {
	Status string
	Cursor *uuid.UUID
	Limit  int
}

// MilestoneStats holds aggregate counts for a milestone's work items.
type MilestoneStats struct {
	ByType     map[string]StatusCount `json:"by_type"`
	ByPriority map[string]StatusCount `json:"by_priority"`
	ByLabel    map[string]int         `json:"by_label"` // keyed by qualified label name
	// LabelCounts holds the same counts with each label's details, most used first.
	LabelCounts []MilestoneLabelCount `json:"label_counts"`
}

// MilestoneLabelCount is the number of a milestone's items carrying a label.
type MilestoneLabelCount struct {
	Label ItemLabel `json:"label"`
	Count int       `json:"count"`
}

// StatusCount holds open and closed counts for an aggregate bucket.
type StatusCount struct {
	Open   int `json:"open"`
	Closed int `json:"closed"`
}
