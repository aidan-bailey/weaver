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
	EventLine              EventType = "line"         // a line's life: LineID, State
	EventIdle              EventType = "idle"         // the process became free with no turn_done to say so
	EventUserMessage       EventType = "user_message" // set by the API only: Message
	EventWaiting           EventType = "waiting"      // set by the API only: Waiting, Busy
)

// Line states, carried by EventLine and LiveLine. A line is one user message
// written to claude.
const (
	LineQueued    = "queued"
	LineStarted   = "started"
	LineCancelled = "cancelled" // claude reported it dropped, unread
	LineEnded     = "ended"     // LiveLine, LineAnswer and TurnAccepted only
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
	LineID     string    `json:"line_id,omitempty"`
	State      string    `json:"state,omitempty"`
	Stopped    bool      `json:"stopped,omitempty"` // on turn_done and text_done
	Busy       bool      `json:"busy,omitempty"`    // on turn_done, idle and waiting: the process is not free, or a waiting message goes next
	// Message, WaitingID and Waiting are the API's: the runner never sets them.
	Message json.RawMessage `json:"message,omitempty"`
	// WaitingID is on user_message: the waiting message the stored one was;
	// absent for a plain send, which was never on the list.
	WaitingID string          `json:"waiting_id,omitempty"`
	Waiting   json.RawMessage `json:"waiting,omitempty"`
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
	// ToolSet names the Weaver tool set (ToolSetByName) a process this turn
	// starts runs with; empty means ToolSetAssistant. A running process keeps
	// its set: a turn on another one restarts it, resuming the session.
	ToolSet string `json:"toolset,omitempty"`
	// LineID is the line's uuid; empty, the runner makes one.
	LineID string `json:"line_id,omitempty"`
	// Steer writes to the running process as it is, mid-turn too, and never
	// starts one.
	Steer bool `json:"steer,omitempty"`
}

// TurnAccepted is the runner's answer to a turn: the epoch its event
// sequence numbers belong to, and the sequence number after which the turn's
// events start (a consumer starting fresh reads from there). For a line the chat
// had been given before, which is not written again, LastSeq and State are a
// LineAnswer's; State is empty for a line just written.
type TurnAccepted struct {
	Epoch   string `json:"epoch"`
	LastSeq int64  `json:"last_seq,omitempty"`
	State   string `json:"state,omitempty"`
	After   int64  `json:"after"`
}

// LineAnswer is what the runner knows of one line of a chat, whichever process
// it was given to.
type LineAnswer struct {
	Epoch string `json:"epoch"`
	// LastSeq is the chat's last event so far.
	LastSeq int64 `json:"last_seq"`
	// State is a Line constant, or empty for a line this runner was never given.
	// One whose process ended with it unread counts as never given: an
	// earlier runner's process may have read it, so that is no LineCancelled.
	State string `json:"state"`
	// After is the sequence number the line's events come after.
	After int64 `json:"after"`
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
	// ToolSets names the tool sets the runner starts a process with. A runner
	// that lists none is older than tool sets and runs the assistant set only.
	ToolSets []string `json:"tool_sets,omitempty"`
	// Steer says the runner takes a turn's Steer. A runner that doesn't say so
	// is older and refuses a line mid-turn.
	Steer bool `json:"steer,omitempty"`
}

// LiveConversation is one conversation with a running claude process.
type LiveConversation struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	LastSeq        int64     `json:"last_seq"`
	TurnInFlight   bool      `json:"turn_in_flight"`
	// Lines are the lines the process was given and where each stands.
	Lines []LiveLine `json:"lines,omitempty"`
}

// LiveLine is one line of a live conversation; State is a Line constant.
type LiveLine struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// LiveList is the runner's live conversations under its current epoch.
type LiveList struct {
	Epoch         string             `json:"epoch"`
	Conversations []LiveConversation `json:"conversations"`
	// Steer is Status.Steer.
	Steer bool `json:"steer,omitempty"`
}

// InterruptRequest stops a conversation's running turn; CancelQueued also
// drops the lines still waiting for a turn.
type InterruptRequest struct {
	CancelQueued bool `json:"cancel_queued"`
}

// InterruptResult is the runner's answer to an interrupt.
type InterruptResult struct {
	// Interrupted says that Claude Code took the interrupt, or was Killed for not
	// taking it. It does not say how the turn ended, which the events do: the turn
	// may have ended by itself just before, and the process may still crash after.
	// False means that nothing was stopped: no turn ran, or the turn or the
	// process ended first.
	Interrupted bool     `json:"interrupted"`
	Cancelled   []string `json:"cancelled,omitempty"` // the line ids dropped
	Killed      bool     `json:"killed,omitempty"`    // no answer came: the process was killed
}
