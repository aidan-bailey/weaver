package model

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Roles of an assistant transcript message.
const (
	AssistantRoleUser      = "user"
	AssistantRoleAssistant = "assistant"
	AssistantRoleTool      = "tool"
	AssistantRoleApproval  = "approval"
	AssistantRoleError     = "error"
)

// AssistantConversation is one assistant conversation: a user's General one
// (WorkItemID nil), one bound to a work item, or a temp chat (Temporary,
// WorkItemID nil), which is never listed and is deleted when closed.
type AssistantConversation struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	WorkItemID      *uuid.UUID // nil = General or a temp chat
	ClaudeSessionID *string
	APIKeyID        *uuid.UUID
	RunnerEpoch     *string
	LastSeq         int64
	ClosedAt        *time.Time
	LastActiveAt    time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Temporary       bool
	Attention       *AssistantAttention // nil: no stored verdict
	AttentionTurn   int64               // bumped by every ClearAttention; 0 before the first
}

// AssistantAttention is the stored verdict of the background judgement of an
// item chat's last turn: needs_you, done or stopped, with a one-line gist and
// when the judged turn ended (UTC).
type AssistantAttention struct {
	Verdict string
	Gist    string
	At      time.Time
}

// AssistantRunRef ties a run's user message to the run and the move that
// queued it. It is stored on the message as JSON.
type AssistantRunRef struct {
	ID       uuid.UUID  `json:"id"`
	ActionID *uuid.UUID `json:"action_id,omitempty"`
	From     string     `json:"from"`
	To       string     `json:"to"`
	FromName string     `json:"from_name"`
	ToName   string     `json:"to_name"`
}

// AssistantItemRef is the work item a conversation is bound to.
type AssistantItemRef struct {
	WorkItemID uuid.UUID
	Namespace  string // slug
	ProjectKey string
	Number     int
	Title      string
}

// DisplayID is the item's "KEY-N" display ID.
func (r AssistantItemRef) DisplayID() string {
	return fmt.Sprintf("%s-%d", r.ProjectKey, r.Number)
}

// AssistantItemConversation is an open item conversation with its item, for
// the tab list.
type AssistantItemConversation struct {
	Conversation AssistantConversation
	Item         AssistantItemRef
}

// AssistantItemLookup is how a client names an item (never by UUID).
type AssistantItemLookup struct {
	Namespace  string `json:"namespace"`
	ProjectKey string `json:"project_key"`
	ItemNumber int    `json:"item_number"`
}

// AssistantMessage is one transcript entry. Content by role: user and
// assistant {"text"}; tool {"tool","summary","is_error"}; approval
// {"approval_id","tool","summary","outcome"} (outcome "" while pending);
// error {"code"}.
type AssistantMessage struct {
	ID             uuid.UUID       `json:"id"`
	ConversationID uuid.UUID       `json:"-"`
	UserID         uuid.UUID       `json:"-"`
	Role           string          `json:"role"`
	Content        json.RawMessage `json:"content"`
	CreatedAt      time.Time       `json:"created_at"`
}

// AssistantPageContext is what the panel says the user is looking at.
type AssistantPageContext struct {
	Namespace     string              `json:"namespace,omitempty"`
	ProjectKey    string              `json:"project_key,omitempty"`
	Page          string              `json:"page,omitempty"` // overview|items|item|board|milestones|milestone|queues|queue|settings|workflow_actions|other
	ItemNumber    int                 `json:"item_number,omitempty"`
	MilestoneID   string              `json:"milestone_id,omitempty"`
	QueueID       string              `json:"queue_id,omitempty"`
	SavedSearchID string              `json:"saved_search_id,omitempty"`
	WorkflowID    string              `json:"workflow_id,omitempty"`
	Filters       map[string][]string `json:"filters,omitempty"`
	Path          string              `json:"path,omitempty"`
}
