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
	// Auto, Reason and ReasonParams are set by the API on a run's
	// approval_requested, never by the runner: the unattended rule answered the
	// request, and Reason (with ReasonParams) says why a refusal was refused.
	Auto         bool              `json:"auto,omitempty"`
	Reason       string            `json:"reason,omitempty"`
	ReasonParams map[string]string `json:"reason_params,omitempty"`
}

// TurnRequest is one user turn sent to the runner. WeaverAPIKey,
// SystemPrompt, Model, Effort and Auth are used only when the turn starts a
// new claude process; an empty Model or Effort leaves the runner's default.
type TurnRequest struct {
	Text            string `json:"text"`
	SystemPrompt    string `json:"system_prompt"`
	WeaverAPIKey    string `json:"weaver_api_key"`
	ResumeSessionID string `json:"resume_session_id,omitempty"`
	Model           string `json:"model,omitempty"`
	Effort          string `json:"effort,omitempty"`
	// Auth is the credential a process this turn starts uses (AuthSubscription
	// or AuthAPIKey; empty means the subscription). A running process keeps
	// the one it started with.
	Auth string `json:"auth,omitempty"`
	// Context7 gives a process this turn starts Context7's doc lookups (the
	// assistant_context7 setting). A running process keeps what it started with.
	Context7 bool `json:"context7,omitempty"`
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
//
// Message is the text a denial gives the model; empty gives the runner's
// default. Only the API sets it, for a run's refusals.
type ApprovalAnswer struct {
	Allow   bool   `json:"allow"`
	ForChat bool   `json:"for_chat"`
	Message string `json:"message,omitempty"`
}

// Status is Claude Code's state in the runner's container, and the model and
// effort the runner starts it with.
type Status struct {
	// SignedIn is the subscription's sign-in state, probed without any API key.
	SignedIn bool   `json:"signed_in"`
	Version  string `json:"version"`
	Error    string `json:"error,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// APIKeySet says the runner has an Anthropic API key; not that it works.
	APIKeySet bool `json:"api_key_set"`
	// Context7KeySet says the runner has a Context7 key; not that it works.
	Context7KeySet bool `json:"context7_key_set"`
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
// approval: the read tools of mcp/toolset.json's assistant set. Every other
// Weaver tool asks the user first. The assistant's server registers that set
// alone (WEAVER_TOOLSET=assistant), so the tools it must never have, which
// handle credentials or the runner's own files, do not exist for it.
var ReadOnlyTools = []string{
	"get_items", "find_items", "get_projects", "read_code", "search_code", "get_symbols", "find_symbols", "find_references", "find_memories",
	"get_workflows", "find_users",
}

// AlwaysAskTools are the Weaver MCP tools (short names) that ask the user
// every time, even after "approve for this chat": what they destroy cannot be
// put back.
var AlwaysAskTools = []string{"delete"}
