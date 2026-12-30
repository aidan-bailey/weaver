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

// When a message sent while the assistant replies is read.
const (
	AssistantModeNextStep     = "next_step"
	AssistantModeNow          = "now"
	AssistantModeWhenFinished = "when_finished"
)

// States of a waiting message.
const (
	AssistantWaitingHeld   = "held"
	AssistantWaitingHanded = "handed"
	AssistantWaitingFailed = "failed"
)

// AssistantConversation is one assistant conversation: a user's General one
// (WorkItemID nil), one bound to a work item for each agent, or a temp chat
// (Temporary, WorkItemID nil), which is never listed and is deleted when
// closed. General and temp chats are always the built-in Assistant's.
type AssistantConversation struct {
	ID              uuid.UUID
	UserID          uuid.UUID
	WorkItemID      *uuid.UUID // nil = General or a temp chat
	AgentID         uuid.UUID  // the agent the chat talks to (assistant_agents.id)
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

// AssistantItemConversation is an open item conversation with its item and
// its agent, for the tab list.
type AssistantItemConversation struct {
	Conversation AssistantConversation
	Item         AssistantItemRef
	Agent        AssistantAgentRef
}

// AssistantItemLookup is how a client names an item (never by UUID), and
// which agent's chat on it it wants: Agent is the agent's key, "" for the
// built-in Assistant.
type AssistantItemLookup struct {
	Namespace  string `json:"namespace"`
	ProjectKey string `json:"project_key"`
	ItemNumber int    `json:"item_number"`
	Agent      string `json:"agent,omitempty"`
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

// AssistantWaitingMessage is a message sent while the assistant replies, kept
// until Claude Code has read it, when it becomes a user AssistantMessage.
type AssistantWaitingMessage struct {
	ID             uuid.UUID // UUIDv7
	ConversationID uuid.UUID
	UserID         uuid.UUID
	Position       int64
	Mode           string          // next_step, now, when_finished
	State          string          // held, handed, failed
	LineID         *uuid.UUID      // the line it was last written as; nil: not written, or taken back
	Content        json.RawMessage // as its transcript row's: text, skill?, tags?, picks?
	Line           string          // the text for Claude Code, rendered when accepted
	Request        json.RawMessage // text, context, tags and picks as sent, for Retry
	CreatedAt      time.Time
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
