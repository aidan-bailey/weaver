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
// SessionGroup, Verdict, WaitReason, StatusSince and StatusLabel are loom's values as last seen.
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
	// QueuedStartID marks a session a queued start created: the start's ID, kept
	// after the start row is gone, so a start whose answer never arrived can find
	// its session. nil for a hand start. PendingKeyIDs are agent keys minted for
	// a start loom has not confirmed; ending the session empties them.
	QueuedStartID    *uuid.UUID
	PendingKeyIDs    []uuid.UUID
	EnvNames         []string // names of the environment variables the session was given; written by Create, not read back by scanLoomSession
	Status           string
	SessionGroup     *string
	Verdict          *string
	WaitReason       *string
	StatusSince      *string // loom's since for the status as last synced, as loom wrote it
	StatusLabel      *string // loom's own word for the status as last synced, as loom wrote it; nil from a loom that sends none
	SyncedAt         *time.Time
	SyncError        *string // an error key: loom_unreachable or loom_unauthorized
	EndedAt          *time.Time
	CloseRequestedAt *time.Time // set by Close, cleared when a close fails for good
	CloseRequestedBy *uuid.UUID
	CloseStep        *string // one of the LoomCloseStep values
	CloseError       *string // error key of the last failed attempt
	CloseSkipJobs    bool    // "Copy now": stop waiting for loom's jobs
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
	// Usage is what the session has used, as loom last reported it; nil for none.
	Usage *LoomSessionUsage
	// Branch is the session's git branch as loom first reported it; nil until then.
	// MergedAt and MergeCommit are when and where the branch was first seen merged
	// into the repository's default branch; nil until it was.
	Branch      *string
	MergedAt    *time.Time
	MergeCommit *string
	// LoomSessionWhereabouts is where the work is, from loom's reads; the Landed
	// and Pushed fields are what Weaver's own Land and Push recorded.
	LoomSessionWhereabouts
	LandedBase *string
	LandedHead *string
	LandedAt   *time.Time
	PushedAt   *time.Time
	// AgentID is the assistant agent the session runs as; nil for none. Agent is
	// its name and icon, which no repository query reads: the service fills it
	// (AssistantAgentRepository.RefsByID) when a response needs it.
	AgentID   *uuid.UUID
	Agent     *AssistantAgentRef `json:"-"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// LoomWhereaboutsRead is what one read of loom's session said about where its work is.
// "", a nil Ahead (parity unknown) or a nil PR means "not reported" and never replaces a
// stored value. The branch itself is loom.SessionState.Branch, stored once.
type LoomWhereaboutsRead struct {
	Head  string
	Ahead *int
	PR    *LoomPullRequest
	// Push is loom's push block; nil when loom sent none (a loom that predates pushing on commit).
	Push *LoomPushRead
}

// LoomPushRead is loom's report of the session branch's pushes. Head is the last SHA pushed since
// loom's daemon started and At when; Error is the latest push failure ("" once a push succeeds) and
// ErrorAt when. "" and a nil time mean "not reported" and never replace a stored value.
type LoomPushRead struct {
	Head    string
	At      *time.Time
	Error   string
	ErrorAt *time.Time
}

// LoomPullRequest is the branch's pull request as loom names it; URL is "" when loom sent none.
type LoomPullRequest struct {
	Number int
	URL    string
}

// LoomSessionWhereabouts is what a row records from loom's reads; nil is never reported.
type LoomSessionWhereabouts struct {
	HeadCommit *string
	Ahead      *int
	AheadHead  *string // the head Ahead was counted at
	PRNumber   *int
	PRURL      *string
	PushedHead *string // the head a read showed pushHeadSettle after the last push
	// Loom's own push report (its push block): the last head it pushed and when, and its latest
	// push failure and when, nil once a later push succeeded. A new LoomPushHead requests a
	// mirror sync of the session's repository.
	LoomPushHead    *string
	LoomPushAt      *time.Time
	LoomPushError   *string
	LoomPushErrorAt *time.Time
}

// UsableAhead is Ahead when it was counted at the recorded head (AheadHead and
// HeadCommit both set and equal), else nil.
func (b LoomSessionWhereabouts) UsableAhead() *int {
	if b.Ahead == nil || b.AheadHead == nil || b.HeadCommit == nil || *b.AheadHead != *b.HeadCommit {
		return nil
	}
	return b.Ahead
}

// LoomSessionUsage is what a loom session has used, as loom last reported it
// (its Session object's usage block). Dollars are at API list prices. It is
// also the loom_sessions.usage JSONB value and the API's usage field.
type LoomSessionUsage struct {
	Account     string           `json:"account"`
	USD         float64          `json:"usd"`
	USDThinking float64          `json:"usd_thinking"`
	Unpriced    []string         `json:"unpriced"`
	Tokens      LoomTokens       `json:"tokens"`
	ByModel     []LoomModelUsage `json:"by_model"`
	Plan        *LoomPlanShare   `json:"plan"`
	At          string           `json:"at"` // RFC 3339; stored in UTC, or "" when it is not a time
}

// LoomTokens is a token count by kind.
type LoomTokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Thinking   int64 `json:"thinking"` // estimated
}

// LoomModelUsage is one model's share of a session's usage.
type LoomModelUsage struct {
	Model       string   `json:"model"`
	USD         *float64 `json:"usd"`          // nil: unpriced
	USDThinking *float64 `json:"usd_thinking"` // nil: unpriced
	LoomTokens
}

// LoomPlanShare is loom's estimate of the plan-window points a session used.
type LoomPlanShare struct {
	FiveHour *float64 `json:"five_hour"`
	SevenDay *float64 `json:"seven_day"`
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

// The kinds of document a session writes.
const (
	LoomDocumentDesign = "design"
	LoomDocumentPlan   = "plan"
)

// LoomSessionDocument is Weaver's copy of one document a session wrote.
type LoomSessionDocument struct {
	ID               uuid.UUID
	LoomSessionRowID uuid.UUID
	Kind             string     // LoomDocumentDesign or LoomDocumentPlan
	Path             string     // from the worktree's top level
	Title            string     // the flow's title, may be empty
	FlowPlan         string     // the plan value the document was read with
	LoomUpdatedAt    *time.Time // the flow's updated when the copy was taken
	Cut              bool
	Bytes            int64
	StorageKey       string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// LoomSessionState is the part of loom's session record Weaver stores.
// Empty strings mean loom sent no value.
type LoomSessionState struct {
	Status     string
	Group      string
	Verdict    string
	WaitReason string
	Since      string // loom's since, as loom wrote it
	Label      string // loom's word for the status, as loom wrote it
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

// What a queued start waits for (AgentQueuedStart.WaitFor): the anchor session
// to be closed, or to be able to take a prompt.
const (
	AgentQueuedStartWaitClosed = "closed"
	AgentQueuedStartWaitReady  = "ready"
)

// AgentQueuedStart is an agent session start waiting for the item's closing
// session (AfterSessionID) to close, or to be able to take a prompt (WaitFor)
// (agent_session_queued_starts). It holds a snapshot of every start input,
// taken at the move and never re-read from the action. At most one exists per
// work item. AfterSessionID is nil when the anchor session row was deleted or
// the start never had one.
type AgentQueuedStart struct {
	ID, WorkItemID               uuid.UUID
	AfterSessionID               *uuid.UUID
	WaitFor                      string // AgentQueuedStartWaitClosed or AgentQueuedStartWaitReady
	Prompt                       string
	PostOutput                   bool
	AllowHomeRepo                bool // the action's home-repository switch
	ContinueBranch               bool // the action's continue-branch switch
	ActionID                     *uuid.UUID
	ActionType                   string
	ActionPosition, ActionNumber int
	WorkflowID                   *uuid.UUID
	FromStatus, ToStatus         string
	FromName, ToName             string
	RequestedBy                  uuid.UUID
	AgentID                      *uuid.UUID // the assistant agent the session will run as; nil for none
	State                        string
	Error                        *string           // an error key, when State is failed
	ErrorParams                  map[string]string // the error key's params; nil when it has none
	FailedAt                     *time.Time
	// The retry's backoff, written by the worker: tries so far, when the next is
	// due (nil: now), when to give up (fixed at the first transient failure) and
	// the error key of the last try.
	Attempts             int
	NextAttemptAt        *time.Time
	RetryUntil           *time.Time
	RetryError           *string
	CreatedAt, UpdatedAt time.Time
}

// PendingMerge is a session whose branch has not yet been found merged: the
// branch loom reported, the repository it lives in, and when the session began
// (loom_sessions.created_at), before which no merge can be its own.
type PendingMerge struct {
	SessionID    uuid.UUID
	RepositoryID uuid.UUID
	Branch       string
	StartedAt    time.Time
}
