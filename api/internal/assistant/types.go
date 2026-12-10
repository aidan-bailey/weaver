// Package assistant holds the wire types the AI assistant's runner
// (api/cmd/assistant) and the API's runner client share, and the client
// itself. Only the runner parses Claude Code's stream-json; everything above
// it speaks these types (spec docs/superpowers/specs/2026-12-02-ai-assistant-design.md).
package assistant

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// EventType names one kind of conversation event.
type EventType string

// The runner's event set.
const (
	EventSession           EventType = "session"
	EventTextDelta         EventType = "text_delta"
	EventTextDone          EventType = "text_done"
	EventToolStarted       EventType = "tool_started"
	EventToolFinished      EventType = "tool_finished"
	EventApprovalRequested EventType = "approval_requested"
	EventApprovalResolved  EventType = "approval_resolved"
	EventTurnDone          EventType = "turn_done"
	EventError             EventType = "error"
	EventProcessExited     EventType = "process_exited"
)

// Approval outcomes, carried by EventApprovalResolved.
const (
	OutcomeAllowed   = "allowed"
	OutcomeDenied    = "denied"
	OutcomeTimedOut  = "timed_out"
	OutcomeCancelled = "cancelled"
)

// Error codes, carried by EventError.
const (
	ErrCodeNotSignedIn    = "not_signed_in"
	ErrCodeUsageLimit     = "usage_limit"
	ErrCodeClaudeCrashed  = "claude_crashed"
	ErrCodeMCPUnavailable = "mcp_unavailable"
	ErrCodeTurnFailed     = "turn_failed"
)

// Event is one conversation event. Seq is monotonic per conversation for the
// lifetime of one runner (its Epoch).
type Event struct {
	Seq        int64     `json:"seq"`
	Type       EventType `json:"type"`
	At         time.Time `json:"at"`
	SessionID  string    `json:"session_id,omitempty"`
	Text       string    `json:"text,omitempty"`
	ToolUseID  string    `json:"tool_use_id,omitempty"`
	Tool       string    `json:"tool,omitempty"` // short name, MCP prefix stripped
	Summary    string    `json:"summary,omitempty"`
	IsError    bool      `json:"is_error,omitempty"`
	ApprovalID string    `json:"approval_id,omitempty"`
	Outcome    string    `json:"outcome,omitempty"`
	Code       string    `json:"code,omitempty"`
	// Input is the tool call's input, on approval_requested only; omitted over approvalInputMaxBytes.
	Input json.RawMessage `json:"input,omitempty"`
}

// TurnRequest is one user turn sent to the runner. WeaverAPIKey, Namespace,
// SystemPrompt, Model and Effort are used only when the turn starts a new
// claude process; an empty Model or Effort leaves the runner's default.
type TurnRequest struct {
	Text            string `json:"text"`
	SystemPrompt    string `json:"system_prompt"`
	WeaverAPIKey    string `json:"weaver_api_key"`
	Namespace       string `json:"namespace"`
	ResumeSessionID string `json:"resume_session_id,omitempty"`
	Model           string `json:"model,omitempty"`
	Effort          string `json:"effort,omitempty"`
}

// TurnAccepted is the runner's answer to a turn: the epoch its event
// sequence numbers belong to, and the sequence number after which the turn's
// events start (a consumer starting fresh reads from there).
type TurnAccepted struct {
	Epoch string `json:"epoch"`
	After int64  `json:"after"`
}

// ApprovalAnswer answers one approval request; ForChat with Allow approves
// every later request for the life of the claude process.
type ApprovalAnswer struct {
	Allow   bool `json:"allow"`
	ForChat bool `json:"for_chat"`
}

// Status is Claude Code's state in the runner's container, and the model and
// effort the runner starts it with.
type Status struct {
	SignedIn bool   `json:"signed_in"`
	Version  string `json:"version"`
	Error    string `json:"error,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// LiveConversation is one conversation with a running claude process.
type LiveConversation struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	LastSeq        int64     `json:"last_seq"`
	TurnInFlight   bool      `json:"turn_in_flight"`
}

// LiveList is the runner's live conversations under its current epoch.
type LiveList struct {
	Epoch         string             `json:"epoch"`
	Conversations []LiveConversation `json:"conversations"`
}

// ReadOnlyTools are the Weaver MCP tools (short names) that run without
// approval. Every other Weaver tool asks the user first.
var ReadOnlyTools = []string{
	"whoami", "get_work_item", "list_work_items", "list_comments", "list_projects", "get_project",
	"list_statuses", "list_events", "list_relations", "list_attachments", "list_time_entries",
	"list_project_repositories", "list_members", "search_users", "list_milestones", "get_milestone",
	"list_queues", "get_queue", "list_inbox", "inbox_count", "list_namespaces", "list_sub_items",
	"set_namespace",
	"list_repository_branches", "list_repository_files", "read_repository_file", "search_repository_code",
	"search_memories", "read_memory", "semantic_search",
	"list_workflows", "get_workflow", "list_transition_actions",
	"list_labels",
}

// DisallowedTools are the Weaver MCP tools (short names) the assistant never
// gets: credential handling, and tools that read or write the runner's own
// filesystem.
var DisallowedTools = []string{"login", "logout", "download_attachment", "upload_attachment"}
