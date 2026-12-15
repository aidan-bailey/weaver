package model

import (
	"time"

	"github.com/google/uuid"
)

// Kinds of entity the assistant chat can tag with @.
const (
	AssistantTagWorkItem   = "work_item"
	AssistantTagProject    = "project"
	AssistantTagNamespace  = "namespace"
	AssistantTagMilestone  = "milestone"
	AssistantTagRepository = "repository"
	AssistantTagMemories   = "memories"
)

// AssistantTagRef identifies one tagged entity (the send body's tags[]).
type AssistantTagRef struct {
	Kind         string `json:"kind"`
	Namespace    string `json:"namespace,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
	Number       int    `json:"number,omitempty"`
	MilestoneID  string `json:"milestone_id,omitempty"`
	RepositoryID string `json:"repository_id,omitempty"`
}

// AssistantStoredTag is a resolved tag as the transcript stores it.
type AssistantStoredTag struct {
	Kind  string          `json:"kind"`
	Label string          `json:"label"`
	Path  string          `json:"path,omitempty"`
	Ref   AssistantTagRef `json:"ref"`
}

// AssistantTagResult is one row of the @ popup.
type AssistantTagResult struct {
	Kind     string          `json:"kind"`
	Label    string          `json:"label"`
	Title    string          `json:"title"`
	Subtitle string          `json:"subtitle,omitempty"`
	Path     string          `json:"path,omitempty"`
	Ref      AssistantTagRef `json:"ref"`
}

// AssistantTagContext is the chat's namespace and project; it ranks search
// results and picks a repository's link.
type AssistantTagContext struct {
	Namespace  string
	ProjectKey string
}

// TagItemSearch is a work item prefix search for the @ popup.
type TagItemSearch struct {
	ProjectIDs     []uuid.UUID
	Query          string    // raw, trimmed; "" lists the most recently updated
	Pattern        string    // escapeLike(Query)
	ContextProject uuid.UUID // uuid.Nil when none
	Limit          int
}

// TagItemHit is one work item the search found.
type TagItemHit struct {
	ProjectID uuid.UUID
	Number    int
	Title     string
	Status    string
}

// TagMilestoneHit is one milestone the search found.
type TagMilestoneHit struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Name      string
	Status    string
	DueDate   *time.Time
}

// TagWorkItemDetail is what a work item's tag block reports.
type TagWorkItemDetail struct {
	Title, Type, Status, StatusCategory, Priority string
	Complexity                                    *string
	AssigneeName, MilestoneName                   *string
	Labels                                        []string
	DueDate                                       *time.Time
	Description                                   *string
}

// TagItemLine is one in-progress item in a project's tag block.
type TagItemLine struct {
	Number       int
	Title        string
	AssigneeName *string
}

// TagActivity is one recent event in a project's tag block.
type TagActivity struct {
	At                            time.Time
	Actor                         string
	ItemNumber                    int
	EventType                     string
	FieldName, OldValue, NewValue *string
}
