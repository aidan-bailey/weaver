package model

import (
	"time"

	"github.com/google/uuid"
)

// LoomSessionStarting is a session row's status until Weaver first reads the
// session from loom.
const LoomSessionStarting = "starting"

// Close steps, in the order the close machine runs them (a close_step value),
// then the two ends: closed, or failed for good.
const (
	LoomCloseStepWrappingUp  = "wrapping_up"
	LoomCloseStepPausing     = "pausing"
	LoomCloseStepWaitingJobs = "waiting_jobs"
	LoomCloseStepCopying     = "copying"
	LoomCloseStepArchiving   = "archiving"
	LoomCloseStepKilling     = "killing"
	LoomCloseStepClosed      = "closed"
	LoomCloseStepFailed      = "failed"
)

// The kinds of an archived chat (loom_session_chats.kind).
const (
	LoomChatConversation = "conversation"
	LoomChatAgent        = "agent"
)

// LoomSession is a loom agent session Weaver started for a work item. Status,
// SessionGroup, Verdict and WaitReason are loom's values as last seen.
// Handlers map it to a response DTO.
type LoomSession struct {
	ID                 uuid.UUID
	WorkItemID         uuid.UUID
	SourceRepositoryID *uuid.UUID
	LoomWorkspace      string
	LoomSessionID      *int64 // nil until loom created the session
	Title              string
	Model              *string // the model the Start dialog asked loom for; nil when none was sent (loom reports neither)
	Effort             *string // the effort it asked for; nil likewise
	StartedBy          *uuid.UUID
	APIKeyID           *uuid.UUID // the minted agent key; nil once revoked
	EnvNames           []string   // names of the environment variables the session was given; written by Create, not read back by scanLoomSession
	Status             string
	SessionGroup       *string
	Verdict            *string
	WaitReason         *string
	SyncedAt           *time.Time
	SyncError          *string // an error key: loom_unreachable or loom_unauthorized
	EndedAt            *time.Time
	CloseRequestedAt   *time.Time // set by Close, cleared when a close fails for good
	CloseRequestedBy   *uuid.UUID
	CloseStep          *string // one of the LoomCloseStep values
	CloseError         *string // error key of the last failed attempt
	CloseSkipJobs      bool    // "Copy now": stop waiting for loom's jobs
	// CloseWrapUpSentAt is when the wrap-up message was sent to the agent;
	// CloseWrapUpSince is loom's `since` read just before, so the wait can tell
	// a turn that began after the send. A retried close keeps both.
	CloseWrapUpSentAt *time.Time
	CloseWrapUpSince  *string
	CloseSkipWrapUp   bool // "Skip wrap-up": stop waiting for the agent's wrap-up
	// ClosePrompt is the final prompt of a transition's end_session action (nil
	// when the close has none); ClosePromptSentAt is when it was sent and
	// ClosePromptSince is loom's `since` read just before.
	ClosePrompt       *string
	ClosePromptSentAt *time.Time
	ClosePromptSince  *string
	ArchiveZipKey     *string // object key of the chats zip; nil when none was stored
	ArchiveZipBytes   *int64
	ArchivedAt        *time.Time // when the copy and zip were stored, before the kill
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// Closing reports whether a close was requested and has not ended the session.
func (s *LoomSession) Closing() bool {
	return s.CloseRequestedAt != nil && s.EndedAt == nil
}

// LoomSessionChat is one conversation or subagent copied from a closed loom
// session. For a conversation ConversationID is its own ID; for an agent it is
// the parent's.
type LoomSessionChat struct {
	ID               uuid.UUID
	LoomSessionRowID uuid.UUID
	Kind             string // LoomChatConversation or LoomChatAgent
	LoomChatID       string
	ConversationID   string
	Entrypoint       *string
	AgentType        *string
	Description      *string
	IsCurrent        bool
	StartedAt        *time.Time
	UpdatedAtLoom    *time.Time
	LoomBytes        int64 // loom's reported size
	TurnCount        int
	StorageKey       string
	CreatedAt        time.Time
}

// LoomSessionState is the part of loom's session record Weaver stores.
// Empty strings mean loom sent no value.
type LoomSessionState struct {
	Status     string
	Group      string
	Verdict    string
	WaitReason string
}

// ActiveLoomSession is an active session with the fields the Agents page shows
// from its work item and repository. ProjectID is the work item's project.
// RepoName and RepoFullName are nil when the repository was deleted.
type ActiveLoomSession struct {
	LoomSession
	ProjectID    uuid.UUID
	ItemNumber   int
	ItemTitle    string
	RepoName     *string
	RepoFullName *string
}

// Page sizes of the cross-project active session listing.
const (
	DefaultAgentSessionPageLimit = 50
	MaxAgentSessionPageLimit     = 100
)

// NeedsYouLoomSession is a session waiting on its item's assignee (needs-you or done),
// with what the Feed shows from its item, project, namespace and repository, and
// the assignee's project role.
type NeedsYouLoomSession struct {
	ActiveLoomSession
	ProjectKey    string
	ProjectName   string
	NamespaceSlug string
	NamespaceName string // namespaces.display_name
	Role          string // the user's project role
}

// The states of an AgentQueuedStart.
const (
	AgentQueuedStartQueued   = "queued"
	AgentQueuedStartStarting = "starting"
	AgentQueuedStartFailed   = "failed"
)

// AgentQueuedStart is an agent session start waiting for the item's closing
// session (AfterSessionID) to close (agent_session_queued_starts). It holds a
// snapshot of every start input, taken at the move and never re-read from the
// action. At most one exists per work item.
type AgentQueuedStart struct {
	ID, WorkItemID, AfterSessionID uuid.UUID
	Prompt                         string
	PostOutput                     bool
	AllowHomeRepo                  bool // the action's home-repository switch
	ActionID                       *uuid.UUID
	ActionType                     string
	ActionPosition, ActionNumber   int
	WorkflowID                     *uuid.UUID
	FromStatus, ToStatus           string
	FromName, ToName               string
	RequestedBy                    uuid.UUID
	State                          string
	Error                          *string // an error key, when State is failed
	FailedAt                       *time.Time
	CreatedAt, UpdatedAt           time.Time
}
