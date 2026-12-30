package service

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/attention"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/modelprovider"
	"github.com/aidan-bailey/weaver/internal/weburl"
)

const (
	assistantKeyName     = "AI assistant (automatic)"
	assistantKeyLifetime = 24 * time.Hour
	assistantMaxText     = 16 << 10 // bytes
	// assistantSweepGrace keeps the sweep off a conversation whose key was just
	// minted, before the runner lists its process.
	assistantSweepGrace = 2 * time.Minute
	assistantMaxRetry   = 30 * time.Second
	// assistantStopTimeout bounds stopping one chat for a changed setting.
	assistantStopTimeout = 30 * time.Second
	// assistantMaxRereads is how many reads in a row for a gone process's last
	// events may bring none before it counts as crashed.
	assistantMaxRereads = 5
	assistantPageLimit  = 200
	// assistantTempIdle is how long a temp chat with no live process may sit
	// untouched before the sweep deletes it (its browser closed without
	// closing the modal).
	assistantTempIdle = time.Hour

	assistantKindGeneral = "general"
	assistantKindItem    = "item"
	assistantKindTemp    = "temp"
)

// AssistantRunner is the assistant runner's API (*assistant.Client).
type AssistantRunner interface {
	Status(ctx context.Context) (assistant.Status, error)
	Live(ctx context.Context) (assistant.LiveList, error)
	SendTurn(ctx context.Context, conv uuid.UUID, req assistant.TurnRequest) (assistant.TurnAccepted, error)
	// Line says what became of a line, whichever process of conv was given it.
	Line(ctx context.Context, conv, line uuid.UUID) (assistant.LineAnswer, error)
	Answer(ctx context.Context, conv uuid.UUID, approvalID string, a assistant.ApprovalAnswer) error
	// Interrupt stops conv's running turn, dropping the lines still waiting for
	// a turn with cancelQueued.
	Interrupt(ctx context.Context, conv uuid.UUID, cancelQueued bool) (assistant.InterruptResult, error)
	Stop(ctx context.Context, conv uuid.UUID) error
	Events(ctx context.Context, conv uuid.UUID, after int64, fn func(assistant.Event) error) error
}

// AssistantRepo persists conversations and transcripts (*repository.AssistantRepository).
// A user's General conversation has the user's ID as its own.
type AssistantRepo interface {
	GetConversation(ctx context.Context, id uuid.UUID) (*model.AssistantConversation, error)
	EnsureGeneral(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error)
	// GetItemConversation returns the user's conversation with the agent on
	// the item, open or closed.
	GetItemConversation(ctx context.Context, userID, workItemID, agentID uuid.UUID) (*model.AssistantConversation, error)
	// EnsureItemConversation creates the user's conversation with the agent
	// on the item, or returns (and reopens) the existing one.
	EnsureItemConversation(ctx context.Context, userID, workItemID, agentID uuid.UUID) (*model.AssistantConversation, error)
	ListOpenItemConversations(ctx context.Context, userID uuid.UUID) ([]model.AssistantItemConversation, error)
	// ListOpenByAgent returns the agent's open chats, never a temp one.
	ListOpenByAgent(ctx context.Context, agentID uuid.UUID) ([]model.AssistantConversation, error)
	// GetItemRef returns model.ErrNotFound for General or a deleted item.
	GetItemRef(ctx context.Context, conversationID uuid.UUID) (*model.AssistantItemRef, error)
	ListUserConversationIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
	// CreateTemp creates a temp chat for the user: no item, never a tab.
	CreateTemp(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error)
	// DeleteTemp deletes a temp chat and its transcript; any other
	// conversation is left alone.
	DeleteTemp(ctx context.Context, id uuid.UUID) error
	// DeleteStaleTemp deletes the temp chats last active before idleBefore
	// whose ID is not in keep, and returns them (for their keys).
	DeleteStaleTemp(ctx context.Context, idleBefore time.Time, keep []uuid.UUID) ([]model.AssistantConversation, error)
	SetClosed(ctx context.Context, id uuid.UUID, closed bool) error
	Touch(ctx context.Context, id uuid.UUID) error
	SetAPIKey(ctx context.Context, id uuid.UUID, keyID *uuid.UUID) error
	// ClearAPIKey clears api_key_id only while it still holds keyID.
	ClearAPIKey(ctx context.Context, id, keyID uuid.UUID) error
	SetSession(ctx context.Context, id uuid.UUID, sessionID string) error
	SetProgress(ctx context.Context, id uuid.UUID, epoch string, lastSeq int64) error
	ListWithKeys(ctx context.Context) ([]model.AssistantConversation, error)
	ResetConversation(ctx context.Context, id uuid.UUID) error
	AppendMessage(ctx context.Context, m *model.AssistantMessage) error
	// DeleteMessage takes a user message out of the transcript.
	DeleteMessage(ctx context.Context, conv, id uuid.UUID) error
	// ListWaiting returns the chat's waiting messages in the order they go.
	ListWaiting(ctx context.Context, conv uuid.UUID) ([]model.AssistantWaitingMessage, error)
	// AddWaiting stores m as the chat's last waiting message, or its first,
	// giving it its ID, Position and CreatedAt.
	AddWaiting(ctx context.Context, m *model.AssistantWaitingMessage, first bool) error
	// RequeueWaiting puts the chat's failed message m.ID back as a held one, last
	// or first, with m's fields, and gives m its Position, CreatedAt and LineID,
	// which stay the row's own. It reports false when there is no such failed one.
	RequeueWaiting(ctx context.Context, m *model.AssistantWaitingMessage, first bool) (bool, error)
	// SetWaitingState sets a waiting message's state and line, whatever they
	// were; a message that is gone is no error.
	SetWaitingState(ctx context.Context, id uuid.UUID, state string, line *uuid.UUID) error
	// PromoteWaiting puts a held or handed message first with mode now, and
	// reports whether it did.
	PromoteWaiting(ctx context.Context, conv, id uuid.UUID) (bool, error)
	// CancelWaiting deletes a message that has failed, or is held with no line
	// written, and reports whether it did.
	CancelWaiting(ctx context.Context, conv, id uuid.UUID) (bool, error)
	// DeleteWaiting deletes a waiting message, whatever its state.
	DeleteWaiting(ctx context.Context, conv, id uuid.UUID) error
	// TakeWaiting moves the message written as line into the transcript and
	// returns its row there, or nil when no waiting message has that line.
	TakeWaiting(ctx context.Context, conv, line uuid.UUID) (*model.AssistantMessage, uuid.UUID, error)
	// FailWaiting fails every held or handed message of the chat but except
	// (uuid.Nil: all of them), and reports whether any did.
	FailWaiting(ctx context.Context, conv, except uuid.UUID) (bool, error)
	// FailWaitingElsewhere fails every held or handed message of the chats not in
	// keep.
	FailWaitingElsewhere(ctx context.Context, keep []uuid.UUID) error
	// ClearWaiting deletes all of the chat's waiting messages.
	ClearWaiting(ctx context.Context, conv uuid.UUID) error
	// ListSentWaiting returns the chats with a waiting message that a user message
	// of theirs names as its waiting_id, and DeleteSentWaiting deletes the chat's.
	ListSentWaiting(ctx context.Context) ([]uuid.UUID, error)
	DeleteSentWaiting(ctx context.Context, conv uuid.UUID) error
	SetApprovalOutcome(ctx context.Context, conversationID uuid.UUID, approvalID, outcome string) error
	ListMessages(ctx context.Context, conversationID uuid.UUID, before *uuid.UUID, limit int) ([]model.AssistantMessage, error)
	// ClearAttention drops the stored verdict and bumps the attention turn,
	// returning the new one.
	ClearAttention(ctx context.Context, id uuid.UUID) (int64, error)
	// SetAttention stores a verdict only while the chat is open and still at
	// turn, and reports whether it did.
	SetAttention(ctx context.Context, id uuid.UUID, turn int64, a model.AssistantAttention) (bool, error)
}

// AssistantJudge judges one finished turn (*AttentionJudge), returning the
// tokens it spent, an error included. nil in AssistantDeps.Judge: no turn is judged.
type AssistantJudge interface {
	Judge(ctx context.Context, t attention.Turn) (attention.Answer, modelprovider.Usage, error)
}

// AssistantAgentResolver resolves stored agents into the agent that runs
// (*AssistantAgentService).
type AssistantAgentResolver interface {
	ResolveByKey(ctx context.Context, key string) (*ResolvedAgent, error)
	ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error)
	ListResolved(ctx context.Context) ([]ResolvedAgent, error)
}

// AssistantSettings reads system settings.
type AssistantSettings interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}

// AssistantSavedSearches loads a saved search by ID, with no visibility check.
type AssistantSavedSearches interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SavedSearch, error)
}

// AssistantProjects resolves a project by key.
type AssistantProjects interface {
	GetByKey(ctx context.Context, key string) (*model.Project, error)
}

// AssistantWorkflows loads a workflow by ID.
type AssistantWorkflows interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Workflow, error)
}

// AssistantNamespaces resolves a namespace by slug.
type AssistantNamespaces interface {
	GetBySlug(ctx context.Context, slug string) (*model.Namespace, error)
}

// AssistantWorkItems resolves a work item by project and number.
type AssistantWorkItems interface {
	GetByProjectAndNumber(ctx context.Context, projectID uuid.UUID, n int) (*model.WorkItem, error)
}

// AssistantUsers loads a user, for the system prompt.
type AssistantUsers interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.User, error)
}

// AssistantTags searches and renders @ tags (*AssistantTagService).
type AssistantTags interface {
	Search(ctx context.Context, info *model.AuthInfo, q string, c model.AssistantTagContext) ([]model.AssistantTagResult, error)
	Render(ctx context.Context, info *model.AuthInfo, refs []model.AssistantTagRef, c model.AssistantTagContext) (string, []model.AssistantStoredTag, error)
}

// AssistantPush hears that an approval an item chat's agent asks for has waited
// on its owner (FeedPushService).
type AssistantPush interface {
	// ApprovalWaiting says an approval on this conversation has been pending for PushWaitDelay.
	ApprovalWaiting(ctx context.Context, conversationID uuid.UUID)
}

// AssistantDeps groups AssistantService's dependencies. Leave Runner unset
// when the assistant is not configured: a nil *assistant.Client stored in the
// interface would not compare equal to nil.
type AssistantDeps struct {
	Repo          AssistantRepo
	Runner        AssistantRunner
	Settings      AssistantSettings
	KeyMinter     AgentKeyMinter
	KeyRevoker    AgentKeyRevoker
	SavedSearches AssistantSavedSearches
	Projects      AssistantProjects
	Workflows     AssistantWorkflows
	Namespaces    AssistantNamespaces
	WorkItems     AssistantWorkItems
	Users         AssistantUsers
	Skills        AssistantSkills // nil: every slash command is unknown
	Tags          AssistantTags   // nil: search returns no results, and a message with tags fails assistant_tag_unavailable
	// Agents resolves agents; nil (the worker, whose sweep needs none) makes
	// every path that needs an agent answer assistant_agent_unknown.
	Agents AssistantAgentResolver
	Judge  AssistantJudge // nil: no item chat's turn is judged
	// Screens stores the screens agents show; nil makes every screen method
	// answer model.ErrUnavailable.
	Screens AssistantScreenStore
	// Push buzzes the owner's devices when an approval has waited PushWaitDelay;
	// nil: approvals never notify (the worker, which never sees one).
	Push AssistantPush
	// AfterFunc runs f in its own goroutine after d, for the approval timers and
	// a waiting message's next try; nil: time.AfterFunc. A timer is never stopped, f checks the state when it fires.
	AfterFunc func(d time.Duration, f func())
	BaseURL   string
	// RunConcurrency is ASSISTANT_RUN_CONCURRENCY, the run limit's default
	// that Status reports; zero means 2.
	RunConcurrency int
	Now            func() time.Time
	// Logger is what background work with no request logs to (a turn's
	// judgement); nil means log.Logger.
	Logger *zerolog.Logger
	// Log is optional: it gets one server log entry per judged turn.
	Log ActivityRecorder
}

// AssistantService runs the AI assistant panel: it sends turns to the runner,
// consumes each live conversation's events in the background, persists the
// transcript, and fans events out to browser streams. Each user has a General
// conversation and one per work item, each with its own claude process.
type AssistantService struct {
	repo          AssistantRepo
	runner        AssistantRunner
	settings      AssistantSettings
	keys          AgentKeyMinter
	revoker       AgentKeyRevoker
	savedSearches AssistantSavedSearches
	projects      AssistantProjects
	workflows     AssistantWorkflows
	namespaces    AssistantNamespaces
	workItems     AssistantWorkItems
	users         AssistantUsers
	skills        AssistantSkills
	tags          AssistantTags
	agents        AssistantAgentResolver
	judge         AssistantJudge
	screens       AssistantScreenStore
	log           ActivityRecorder
	push          AssistantPush
	afterFunc     func(d time.Duration, f func())
	baseURL       string
	runDefault    int
	now           func() time.Time
	retryBase     time.Duration
	exitWait      time.Duration // assistantExitWait
	resumeWait    time.Duration // assistantResumeWait

	// judging counts the turn judgements dispatched and not yet finished;
	// tests wait on it. freeProcess Adds under mu, before its caller starts
	// the judgement's goroutine, so a Wait that follows the turn's end never
	// races an Add: keep the Add there, not inside judgeTurn.
	judging sync.WaitGroup
	// hooking counts the run hook calls started and not yet returned; tests
	// wait on it. runTurnEnded and runCallRefused Add before they start the
	// hook's goroutine, on the goroutine that saw the turn end or the call
	// refused, so a Wait that follows that event never races the Add.
	hooking sync.WaitGroup

	// delivering counts the deliveries startDeliver began and not yet returned, and
	// the events being handled that may begin one (mayDeliver). Production code
	// never waits on it, only tests do. handle counts such an event under mu before
	// the event changes anything a test can see, so that a test which waits after
	// seeing an effect never races the Add, and lets go once the delivery is
	// counted: keep the Add there, not where the step is known. A Wait beside an
	// event no test has seen an effect of still races it.
	delivering sync.WaitGroup

	hub *assistantHub
	// runHooks hears when a run's turn ends (SetRunHooks); guarded by mu.
	runHooks AssistantRunHooks

	bg     context.Context
	stopBg context.CancelFunc

	// states, convLocks and views are keyed by conversation ID.
	mu     sync.Mutex
	states map[uuid.UUID]*assistantState
	// convLocks serialise Send, NewChat, Close, process cleanup and the hand-over
	// of a waiting message per conversation. capLocks, keyed by user, serialise the
	// live-chat cap's decision. Take a conv lock before a cap lock, never the
	// reverse. They are separate maps because a General conversation's ID is its
	// user's ID.
	convLocks map[uuid.UUID]*sync.Mutex
	capLocks  map[uuid.UUID]*sync.Mutex
	// views makes an event's stored message and its in-memory state appear
	// together to Conversation, so a reader's LastSeq never runs ahead of
	// (or behind) the messages it was given.
	views map[uuid.UUID]*sync.RWMutex
	// retrying and unlisted are keyed by a waiting message's ID and guarded by
	// mu. retrying holds the messages a Retry is out for; unlisted the ones a send
	// has stored as its own (storeTurn).
	retrying map[uuid.UUID]bool
	unlisted map[uuid.UUID]unlistedMessage
	// consumers counts the consumers started, whose number tells one from another, a
	// chat's from the one before New chat too; guarded by mu.
	consumers int
	// runsUnsettled says a turn in flight may be a run's that is not marked yet
	// (HoldForRuns); guarded by mu.
	runsUnsettled bool
	// sentCleared says clearSent is done; guarded by mu.
	sentCleared bool
}

// assistantState is the in-memory view of one live conversation.
type assistantState struct {
	user         uuid.UUID // the conversation's owner, for the messages it stores
	turnInFlight bool
	turnGen      int // bumped by each Send, so cleanup can tell a newer turn apart
	partial      strings.Builder
	pending      []assistant.Event
	tools        []AssistantRunningTool // the turn's running tools, in start order
	opening      *openingLine           // a plain send's line until it has started
	// procFree says the runner's process has nothing to do. A waiting message
	// handed to a free process leaves it set until its line has started.
	procFree bool
	lastStop bool // the last turn of this busy stretch was stopped
	lastSeq  int64
	// toldSeq numbers the last of the events that processGone made up for a crash,
	// 0 for none. The runner may give the same numbers to the next turn's events.
	toldSeq    int64
	epoch      string // "" until the chat is taken up (catchUp) or sent to
	consumer   context.CancelFunc
	gen        int               // the running consumer's generation
	restart    bool              // a Send wants a consumer that finds its process gone to keep reading
	run        *assistantRunMark // the run whose turn this is, if any
	retryArmed bool              // a timer will run deliver again
	recheck    bool              // the next delivery asks the runner what became of the waiting messages

	stopping   bool      // a Stop's interrupt is out
	nowID      uuid.UUID // the waiting message a now's interrupt is out for (claimNow), else uuid.Nil
	takingBack uuid.UUID // the line that the last now's interrupt may have dropped: its message is held again, not failed
	// exited hears from processGone, for a now, that the process is gone. Its
	// buffer holds the one report.
	exited chan<- struct{}

	// doubt is the waiting message whose last send got no answer, else uuid.Nil:
	// the runner is asked about its line (followDoubt). doubtAsked says the timer
	// has asked and the runner didn't know the line.
	doubt      uuid.UUID
	doubtAsked bool
	// olderExits says which process an exit ends: one up to this number is
	// an earlier process's than the last line's, whose events come after it.
	olderExits int64
	// unreadTo, unless 0, keeps the turn in flight until this event is handled
	// (awaitLine), and ends it there when unreadOver.
	unreadTo   int64
	unreadOver bool

	// approvalNotified says this stretch of pending approvals (from the first
	// request to the list emptying) has already buzzed the owner.
	approvalNotified bool

	// The judgement of a busy stretch: the turns from a send until the process
	// is free. attnTurn is the conversation's attention turn the send got from
	// ClearAttention, 0 when the stretch isn't judged; turnFrom and turnPrompt
	// say who started it and with what (the text as typed, or a run's move);
	// lastReply is its last text_done that was no stop's; turnErr says an error
	// event came in the turn under way, and lastErr that one came in the last
	// turn that ended.
	attnTurn   int64
	turnFrom   string
	turnPrompt string
	lastReply  string
	turnErr    bool
	lastErr    bool
}

// NewAssistantService creates an AssistantService.
func NewAssistantService(d AssistantDeps) *AssistantService {
	now := d.Now
	if now == nil {
		now = time.Now
	}
	logger := log.Logger
	if d.Logger != nil {
		logger = *d.Logger
	}
	afterFunc := d.AfterFunc
	if afterFunc == nil {
		afterFunc = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	// bg carries the service's logger: nothing sets zerolog's default context
	// logger, so a log.Ctx(bg) line would otherwise be dropped.
	bg, stop := context.WithCancel(logger.WithContext(context.Background()))
	return &AssistantService{
		repo: d.Repo, runner: d.Runner, settings: d.Settings, keys: d.KeyMinter, revoker: d.KeyRevoker,
		savedSearches: d.SavedSearches, projects: d.Projects, workflows: d.Workflows, namespaces: d.Namespaces, workItems: d.WorkItems,
		users: d.Users, skills: d.Skills, tags: d.Tags, agents: d.Agents, judge: d.Judge, screens: d.Screens, push: d.Push, afterFunc: afterFunc, log: d.Log, baseURL: strings.TrimRight(d.BaseURL, "/"), runDefault: runConcurrencyDefault(d.RunConcurrency), now: now, retryBase: time.Second, exitWait: assistantExitWait, resumeWait: assistantResumeWait,
		hub: newAssistantHub(), bg: bg, stopBg: stop, states: map[uuid.UUID]*assistantState{},
		convLocks: map[uuid.UUID]*sync.Mutex{}, capLocks: map[uuid.UUID]*sync.Mutex{},
		views: map[uuid.UUID]*sync.RWMutex{}, retrying: map[uuid.UUID]bool{}, unlisted: map[uuid.UUID]unlistedMessage{},
	}
}

// close stops every background consumer (tests and shutdown).
func (s *AssistantService) close() { s.stopBg() }

// Close stops every background consumer; the runner's processes keep running
// and the next API start resumes them.
func (s *AssistantService) Close() { s.close() }

// Configured reports whether ASSISTANT_URL is set.
func (s *AssistantService) Configured() bool { return s.runner != nil }

// Available reports whether the assistant is configured and switched on.
func (s *AssistantService) Available(ctx context.Context) bool {
	return s.Configured() && s.enabled(ctx)
}

func (s *AssistantService) enabled(ctx context.Context) bool {
	if s.settings == nil {
		return false
	}
	st, err := s.settings.Get(ctx, model.SettingAssistantEnabled)
	if err != nil {
		return false
	}
	var on bool
	return json.Unmarshal(st.Value, &on) == nil && on
}

// waitingOn reports whether feature_assistant_waiting is on: item chats'
// turns are judged and the chat list reports their verdicts.
func (s *AssistantService) waitingOn(ctx context.Context) bool {
	if s.settings == nil {
		return false
	}
	st, err := s.settings.Get(ctx, model.SettingFeatureAssistantWaiting)
	if err != nil {
		return false
	}
	var on bool
	return json.Unmarshal(st.Value, &on) == nil && on
}

var (
	errAssistantEffortInvalid = model.NewKeyedError(model.ErrValidation, "assistant_effort_invalid",
		"assistant_effort must be one of "+strings.Join(assistant.Efforts, ", "),
		map[string]string{"allowed": strings.Join(assistant.Efforts, ", ")})
	errAssistantModelInvalid = model.NewKeyedError(model.ErrValidation, "assistant_model_invalid",
		"assistant_model must be a model alias or ID, such as opus or claude-opus-5-5", nil)
	errAssistantTempEffortInvalid = model.NewKeyedError(model.ErrValidation, "assistant_temp_effort_invalid",
		"assistant_temp_effort must be one of "+strings.Join(assistant.Efforts, ", "),
		map[string]string{"allowed": strings.Join(assistant.Efforts, ", ")})
	errAssistantTempModelInvalid = model.NewKeyedError(model.ErrValidation, "assistant_temp_model_invalid",
		"assistant_temp_model must be a model alias or ID, such as sonnet or claude-sonnet-5-5", nil)
	errAssistantAuthInvalid = model.NewKeyedError(model.ErrValidation, "assistant_auth_invalid",
		"assistant_auth must be subscription or api_key", nil)
	errAssistantContext7Invalid = model.NewKeyedError(model.ErrValidation, "assistant_context7_invalid",
		"assistant_context7 must be true or false", nil)
)

// A temp chat's model and effort when their settings are unset or unusable.
const (
	assistantTempDefaultModel  = "sonnet"
	assistantTempDefaultEffort = "high"
)

// assistantModelSetting decodes and checks a value of assistant_model,
// assistant_effort or their temp chat pair against the runner's own
// validators. ok is false for any other key; err is the keyed refusal for a
// value that is not a valid string.
func assistantModelSetting(key string, raw json.RawMessage) (value string, ok bool, err error) {
	var valid func(string) bool
	var refusal error
	switch key {
	case model.SettingAssistantModel:
		valid, refusal = assistant.ValidModel, errAssistantModelInvalid
	case model.SettingAssistantEffort:
		valid, refusal = assistant.ValidEffort, errAssistantEffortInvalid
	case model.SettingAssistantTempModel:
		valid, refusal = assistant.ValidModel, errAssistantTempModelInvalid
	case model.SettingAssistantTempEffort:
		valid, refusal = assistant.ValidEffort, errAssistantTempEffortInvalid
	default:
		return "", false, nil
	}
	if json.Unmarshal(raw, &value) != nil || !valid(value) {
		return "", true, refusal
	}
	return value, true, nil
}

// modelSettings is the model and effort a new claude process starts with:
// the admin's settings, each empty when unset or unusable, which leaves the
// runner's default.
func (s *AssistantService) modelSettings(ctx context.Context) (modelName, effort string) {
	return s.modelSetting(ctx, model.SettingAssistantModel), s.modelSetting(ctx, model.SettingAssistantEffort)
}

// tempModelSettings is the model and effort a temp chat's process starts
// with: the admin's temp settings, each falling back to sonnet or high, so the
// runner's defaults and the main chat's settings never apply.
func (s *AssistantService) tempModelSettings(ctx context.Context) (modelName, effort string) {
	modelName, effort = s.modelSetting(ctx, model.SettingAssistantTempModel), s.modelSetting(ctx, model.SettingAssistantTempEffort)
	if modelName == "" {
		modelName = assistantTempDefaultModel
	}
	if effort == "" {
		effort = assistantTempDefaultEffort
	}
	return modelName, effort
}

// modelSetting reads one of the model or effort settings. A read error or a
// stored value that fails validation logs a warning and falls back, so a
// broken setting never stops a chat from starting.
func (s *AssistantService) modelSetting(ctx context.Context, key string) string {
	if s.settings == nil {
		return ""
	}
	st, err := s.settings.Get(ctx, key)
	if errors.Is(err, model.ErrNotFound) {
		return ""
	}
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("key", key).Msg("reading an assistant setting; using the runner's default")
		return ""
	}
	v, _, err := assistantModelSetting(key, st.Value)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("key", key).Msg("stored assistant setting is invalid; using the runner's default")
		return ""
	}
	return v
}

// assistantAuthSetting decodes and checks a value of assistant_auth: a JSON
// string assistant.ValidAuth accepts, else errAssistantAuthInvalid.
func assistantAuthSetting(raw json.RawMessage) (string, error) {
	var v string
	if json.Unmarshal(raw, &v) != nil || !assistant.ValidAuth(v) {
		return "", errAssistantAuthInvalid
	}
	return v, nil
}

// authSetting is the credential a new claude process starts with: the
// admin's assistant_auth, the subscription when unset. Unlike the model
// settings it never falls back on a failed read or a stored value that no
// longer validates: that error refuses the turn, so a chat is never billed to
// the credential the admin didn't pick.
func (s *AssistantService) authSetting(ctx context.Context) (string, error) {
	if s.settings == nil {
		return assistant.AuthSubscription, nil
	}
	st, err := s.settings.Get(ctx, model.SettingAssistantAuth)
	if errors.Is(err, model.ErrNotFound) {
		return assistant.AuthSubscription, nil
	}
	if err != nil {
		return "", fmt.Errorf("reading assistant_auth: %w", err)
	}
	v, err := assistantAuthSetting(st.Value)
	if err != nil {
		return "", fmt.Errorf("stored assistant_auth: %w", err)
	}
	return v, nil
}

// assistantContext7Setting decodes and checks a value of assistant_context7:
// a JSON boolean (null is refused), else errAssistantContext7Invalid.
func assistantContext7Setting(raw json.RawMessage) (bool, error) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, errAssistantContext7Invalid
}

// context7Setting is whether a new claude process gets Context7's lookups:
// the admin's assistant_context7, off when unset. A failed read or a stored
// value that no longer validates logs a warning and counts as off, so a broken
// setting never sends anything out of Weaver and never stops a chat.
func (s *AssistantService) context7Setting(ctx context.Context) bool {
	if s.settings == nil {
		return false
	}
	st, err := s.settings.Get(ctx, model.SettingAssistantContext7)
	if errors.Is(err, model.ErrNotFound) {
		return false
	}
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("reading assistant_context7; Context7 stays off")
		return false
	}
	on, err := assistantContext7Setting(st.Value)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("stored assistant_context7 is invalid; Context7 stays off")
		return false
	}
	return on
}

// AssistantSettingStopsChats reports whether saving key=value must stop every
// running conversation: switching the assistant off, changing the credential
// (assistant_auth), so no process keeps using the old one, or saving
// assistant_context7, so no process keeps a Context7 server the admin turned
// off or misses one turned on. The settings change hook runs on Set only, so
// deleting either setting stops nothing; the card always saves a value.
func AssistantSettingStopsChats(key string, value json.RawMessage) bool {
	switch key {
	case model.SettingAssistantAuth, model.SettingAssistantContext7:
		return true
	case model.SettingAssistantEnabled:
		var on bool
		return json.Unmarshal(value, &on) != nil || !on
	}
	return false
}

var (
	errAssistantUnavailable = model.NewKeyedError(model.ErrConflict, "assistant_unavailable",
		"the AI assistant is not available", nil)
	errAssistantTurnInFlight = model.NewKeyedError(model.ErrConflict, "assistant_turn_in_flight",
		"the assistant is still answering the previous message", nil)
	errAssistantApprovalGone = model.NewKeyedError(model.ErrConflict, "assistant_approval_gone",
		"that approval is no longer waiting for an answer", nil)
	errAssistantUnreachable = model.NewKeyedError(model.ErrUnavailable, "assistant_runner_unreachable",
		"the assistant runner is unreachable", nil)
	errAssistantConversationNotFound = model.NewKeyedError(model.ErrNotFound, "assistant_conversation_not_found",
		"no such assistant conversation", nil)
	errAssistantGeneralNotClosable = model.NewKeyedError(model.ErrValidation, "assistant_general_not_closable",
		"the general assistant chat cannot be closed", nil)
	errAssistantAPIKeyMissing = model.NewKeyedError(model.ErrConflict, "assistant_api_key_missing",
		"the assistant is set to use an API key, but the assistant container has none", nil)
)

// gate checks the caller is a system admin and the assistant is available.
func (s *AssistantService) gate(ctx context.Context, info *model.AuthInfo) error {
	if err := requireAdmin(info); err != nil {
		return err
	}
	if !s.Available(ctx) {
		return errAssistantUnavailable
	}
	return nil
}

// errAssistantRunnerOutdated refuses a turn that would start a process on a
// tool set the runner doesn't list: an older runner ignores the turn's
// toolset and would run it on the assistant set.
func errAssistantRunnerOutdated(set string) error {
	return model.NewKeyedError(model.ErrConflict, "assistant_runner_outdated",
		"the assistant runner is too old for this agent's tool set; update the assistant container",
		map[string]string{"tool_set": set})
}

// runnerKnows checks that the runner starts processes on the tool set, from
// its status, read afresh each time: the runner may be replaced at any moment.
func (s *AssistantService) runnerKnows(ctx context.Context, set string) error {
	st, err := s.runner.Status(ctx)
	if err != nil {
		return runnerError("reading the assistant runner's status", err)
	}
	if !slices.Contains(st.ToolSets, set) {
		return errAssistantRunnerOutdated(set)
	}
	return nil
}

// runnerError maps a runner client error to the service's keyed errors.
func runnerError(op string, err error) error {
	switch {
	case errors.Is(err, assistant.ErrTurnInFlight):
		return errAssistantTurnInFlight
	case errors.Is(err, assistant.ErrApprovalGone), errors.Is(err, assistant.ErrNoConversation):
		return errAssistantApprovalGone
	case errors.Is(err, assistant.ErrAPIKeyMissing):
		return errAssistantAPIKeyMissing
	case errors.Is(err, assistant.ErrUnknownToolSet):
		return errAssistantToolSetUnknown
	case errors.Is(err, assistant.ErrRunnerUnreachable), errors.Is(err, assistant.ErrRunnerUnauthorized):
		log.Warn().Err(err).Str("op", op).Msg("assistant runner unreachable")
		return errAssistantUnreachable
	}
	return fmt.Errorf("%s: %w", op, err)
}

// AssistantStatusView is what the Integrations card and the panel show.
type AssistantStatusView struct {
	Configured bool   `json:"configured"`
	Enabled    bool   `json:"enabled"`
	Reachable  bool   `json:"reachable"`
	SignedIn   bool   `json:"signed_in"`
	Version    string `json:"version,omitempty"`
	Error      string `json:"error,omitempty"`
	// Model and Effort are the runner's defaults (ASSISTANT_MODEL,
	// ASSISTANT_EFFORT on the assistant container).
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
	// ModelSetting and EffortSetting are the admin's assistant_model and
	// assistant_effort settings, which override Model and Effort for new
	// processes; empty when unset.
	ModelSetting  string `json:"model_setting,omitempty"`
	EffortSetting string `json:"effort_setting,omitempty"`
	// TempModelSetting and TempEffortSetting are the admin's
	// assistant_temp_model and assistant_temp_effort settings, empty when
	// unset (a temp chat then starts on sonnet at high).
	TempModelSetting  string `json:"temp_model_setting,omitempty"`
	TempEffortSetting string `json:"temp_effort_setting,omitempty"`
	// AuthSetting is the admin's assistant_auth setting, "subscription" when
	// unset; empty when it can't be read.
	AuthSetting string `json:"auth_setting,omitempty"`
	// APIKeySet says the runner has an Anthropic API key (not that it works).
	APIKeySet bool `json:"api_key_set"`
	// Context7Setting is the admin's assistant_context7 setting: whether new
	// chats get Context7's library docs lookups (false when unset or unreadable).
	Context7Setting bool `json:"context7_setting"`
	// Context7KeySet says the runner has a Context7 key (not that it works).
	Context7KeySet bool `json:"context7_key_set"`
	// MaxChatsSetting and RunConcurrencySetting are the admin's
	// assistant_max_chats and assistant_run_concurrency, zero when unset or
	// unusable; MaxChatsDefault and RunConcurrencyDefault are what applies
	// then (4, and ASSISTANT_RUN_CONCURRENCY or 2).
	MaxChatsSetting       int `json:"max_chats_setting,omitempty"`
	MaxChatsDefault       int `json:"max_chats_default"`
	RunConcurrencySetting int `json:"run_concurrency_setting,omitempty"`
	RunConcurrencyDefault int `json:"run_concurrency_default"`
	// WebURL is Weaver's configured BASE_URL, which the assistant's links use;
	// the panel opens links on it in the app, on whatever origin it runs.
	WebURL string `json:"web_url,omitempty"`
}

// Status reports the assistant's state. Unlike the other methods it answers
// while the assistant is switched off, so an admin can see what is missing.
func (s *AssistantService) Status(ctx context.Context, info *model.AuthInfo) (AssistantStatusView, error) {
	if err := requireAdmin(info); err != nil {
		return AssistantStatusView{}, err
	}
	v := AssistantStatusView{Configured: s.Configured(), Enabled: s.enabled(ctx), WebURL: s.baseURL}
	if !v.Configured {
		return v, nil
	}
	v.ModelSetting, v.EffortSetting = s.modelSettings(ctx)
	v.TempModelSetting = s.modelSetting(ctx, model.SettingAssistantTempModel)
	v.TempEffortSetting = s.modelSetting(ctx, model.SettingAssistantTempEffort)
	if auth, err := s.authSetting(ctx); err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("reading the assistant's credential setting for its status")
	} else {
		v.AuthSetting = auth
	}
	v.Context7Setting = s.context7Setting(ctx)
	v.MaxChatsDefault, v.RunConcurrencyDefault = model.DefaultAssistantMaxChats, s.runDefault
	if n, set := assistantLimit(ctx, s.settings, model.SettingAssistantMaxChats, 0); set {
		v.MaxChatsSetting = n
	}
	if n, set := assistantLimit(ctx, s.settings, model.SettingAssistantRunConcurrency, 0); set {
		v.RunConcurrencySetting = n
	}
	st, err := s.runner.Status(ctx)
	if err != nil {
		v.Error = err.Error()
		return v, nil
	}
	v.Reachable, v.SignedIn, v.Version, v.Error = true, st.SignedIn, st.Version, st.Error
	v.Model, v.Effort, v.APIKeySet = st.Model, st.Effort, st.APIKeySet
	v.Context7KeySet = st.Context7KeySet
	return v, nil
}

// GeneralID is the caller's General conversation's ID, which is their user ID.
func (s *AssistantService) GeneralID(info *model.AuthInfo) uuid.UUID { return info.UserID }

// assistantConv is a conversation the caller owns.
type assistantConv struct {
	id   uuid.UUID
	user uuid.UUID
	row  *model.AssistantConversation // nil: a General conversation not created yet
	item *model.AssistantItemRef      // nil: General or a temp chat
	temp bool                         // a temp chat: no page context, its own model settings
}

// resolve finds the caller's conversation conv. General (conv is the caller's
// ID) is created when ensure is set, and otherwise may have no row yet. Any
// other ID must be the caller's own temp chat or their conversation on an
// undeleted item, or it answers errAssistantConversationNotFound, so IDs
// cannot be probed.
func (s *AssistantService) resolve(ctx context.Context, info *model.AuthInfo, conv uuid.UUID, ensure bool) (*assistantConv, error) {
	c := &assistantConv{id: conv, user: info.UserID}
	if conv == info.UserID {
		var err error
		if ensure {
			c.row, err = s.repo.EnsureGeneral(ctx, conv)
		} else if c.row, err = s.repo.GetConversation(ctx, conv); errors.Is(err, model.ErrNotFound) {
			return c, nil
		}
		if err != nil {
			return nil, fmt.Errorf("loading assistant conversation: %w", err)
		}
		return c, nil
	}
	row, err := s.repo.GetConversation(ctx, conv)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errAssistantConversationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading assistant conversation: %w", err)
	}
	if row.UserID != info.UserID {
		return nil, errAssistantConversationNotFound
	}
	if row.Temporary {
		c.row, c.temp = row, true
		return c, nil
	}
	ref, err := s.repo.GetItemRef(ctx, conv)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errAssistantConversationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading assistant conversation's item: %w", err)
	}
	c.row, c.item = row, ref
	return c, nil
}

// AssistantConversationView is the stored transcript plus the live turn's state.
type AssistantConversationView struct {
	Messages         []model.AssistantMessage `json:"messages"`
	NextCursor       *uuid.UUID               `json:"next_cursor,omitempty"`
	TurnInFlight     bool                     `json:"turn_in_flight"`
	PartialText      string                   `json:"partial_text"`
	PendingApprovals []assistant.Event        `json:"pending_approvals"`
	RunningTools     []AssistantRunningTool   `json:"running_tools"` // [] when none
	// Waiting are the messages sent while the assistant replied that Claude Code
	// has not read, in the order they go; [] when none.
	Waiting []AssistantWaitingView `json:"waiting"`
	// CanSteer says a send may carry a mode while a turn runs.
	CanSteer bool  `json:"can_steer"`
	LastSeq  int64 `json:"last_seq"`
}

// Conversation returns up to limit of conv's messages before the cursor
// (oldest first) and the in-flight turn's state; open the stream after LastSeq.
func (s *AssistantService) Conversation(ctx context.Context, info *model.AuthInfo, conv uuid.UUID, before *uuid.UUID, limit int) (*AssistantConversationView, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > assistantPageLimit {
		limit = 50
	}
	canSteer := s.checkSteer(ctx, c.id) == nil // asks the runner, so not under the view lock
	view := s.viewLock(c.id)
	view.RLock()
	defer view.RUnlock()
	msgs, err := s.repo.ListMessages(ctx, c.id, before, limit)
	if err != nil {
		return nil, fmt.Errorf("listing assistant messages: %w", err)
	}
	waiting, err := s.listedWaiting(ctx, c.id)
	if err != nil {
		return nil, err
	}
	v := &AssistantConversationView{Messages: msgs, PendingApprovals: []assistant.Event{}, RunningTools: []AssistantRunningTool{},
		Waiting: waitingViews(waiting), CanSteer: canSteer}
	if len(msgs) == limit {
		id := msgs[0].ID
		v.NextCursor = &id
	}
	s.mu.Lock()
	st := s.states[c.id]
	if st != nil {
		v.TurnInFlight = st.turnInFlight
		v.PartialText = st.partial.String()
		v.PendingApprovals = append(v.PendingApprovals, st.pending...)
		v.RunningTools = append(v.RunningTools, st.tools...)
		v.LastSeq = max(st.lastSeq, st.toldSeq) // a crash is in the transcript already
	}
	s.mu.Unlock()
	if st == nil {
		// Read again: the row resolve loaded predates the view lock.
		row, err := s.repo.GetConversation(ctx, c.id)
		switch {
		case err == nil:
			v.LastSeq = row.LastSeq
		case !errors.Is(err, model.ErrNotFound):
			return nil, fmt.Errorf("loading assistant conversation: %w", err)
		}
	}
	return v, nil
}

func lockFor(m map[uuid.UUID]*sync.Mutex, id uuid.UUID) *sync.Mutex {
	l := m[id]
	if l == nil {
		l = &sync.Mutex{}
		m[id] = l
	}
	return l
}

// convLock serialises Send, NewChat, Close and process cleanup for one conversation.
func (s *AssistantService) convLock(conv uuid.UUID) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	return lockFor(s.convLocks, conv)
}

// capLock serialises one user's live-chat cap decisions. Take it after a
// conv lock, never before one.
func (s *AssistantService) capLock(user uuid.UUID) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	return lockFor(s.capLocks, user)
}

func (s *AssistantService) viewLock(conv uuid.UUID) *sync.RWMutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.views[conv]
	if l == nil {
		l = &sync.RWMutex{}
		s.views[conv] = l
	}
	return l
}

func (s *AssistantService) state(conv uuid.UUID) *assistantState {
	st := s.states[conv]
	if st == nil {
		st = &assistantState{procFree: true}
		s.states[conv] = st
	}
	return st
}

// AssistantSendInput is what a user sends to a chat: their words, the page
// they are on (used only for General), the entities they @-tagged and the
// picks they made on screens the chat's agent showed. A waiting message keeps
// it as JSON (AssistantWaitingMessage.Request).
type AssistantSendInput struct {
	Text    string                      `json:"text"`
	Context *model.AssistantPageContext `json:"context,omitempty"`
	Tags    []model.AssistantTagRef     `json:"tags,omitempty"`
	Picks   []model.AssistantPick       `json:"picks,omitempty"`
	// Mode says when a message sent during a turn is read: AssistantModeNextStep,
	// AssistantModeNow or AssistantModeWhenFinished. Empty refuses the send then.
	Mode string `json:"-"`
}

// AssistantSendResult is what a send became: the stored Message of a turn it
// began, or, sent with a mode while a turn ran, the Waiting message.
type AssistantSendResult struct {
	Message *model.AssistantMessage
	Waiting *AssistantWaitingView
}

// Send sends one user turn with no picks and no mode; see SendMessage.
func (s *AssistantService) Send(ctx context.Context, info *model.AuthInfo, conv uuid.UUID, text string, pc *model.AssistantPageContext, tags ...model.AssistantTagRef) (*model.AssistantMessage, error) {
	res, err := s.SendMessage(ctx, info, conv, AssistantSendInput{Text: text, Context: pc, Tags: tags})
	if err != nil {
		return nil, err
	}
	return res.Message, nil
}

// SendMessage sends one user turn to conv. It mints the chat's Weaver key when
// no live process holds one, making room under the live-chat cap first, and
// stores the user's text without the preamble. An item conversation's
// preamble always describes its item; in.Context is used only for General.
// in.Tags are the entities the user @-tagged: they are rendered into a context
// block before the turn is claimed, so a tag that cannot be resolved fails the
// send with nothing stored or sent, and the resolved tags are stored with the
// message. in.Picks are checked the same way and go in a block after the tags;
// a turn of picks alone may have no text. While a turn runs a send without a
// mode is refused; one with a mode joins the waiting messages.
func (s *AssistantService) SendMessage(ctx context.Context, info *model.AuthInfo, conv uuid.UUID, in AssistantSendInput) (*AssistantSendResult, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	switch in.Mode {
	case "", model.AssistantModeNextStep, model.AssistantModeNow, model.AssistantModeWhenFinished:
	default:
		return nil, errAssistantSendModeInvalid
	}
	text, err := assistantTurnText(in.Text, len(in.Picks) > 0)
	if err != nil {
		return nil, err
	}
	c, err := s.resolve(ctx, info, conv, true)
	if err != nil {
		return nil, err
	}
	turn, err := s.renderInput(ctx, info, c, text, in)
	if err != nil {
		return nil, err
	}
	if in.Mode != "" {
		return s.sendOrWait(ctx, info, c, turn, in)
	}
	m, err := s.send(ctx, info, c, turn, nil)
	if err != nil {
		return nil, err
	}
	return &AssistantSendResult{Message: m}, nil
}

// renderInput checks in's picks and renders in as a turn of c, with text as its
// checked words.
func (s *AssistantService) renderInput(ctx context.Context, info *model.AuthInfo, c *assistantConv, text string, in AssistantSendInput) (*renderedTurn, error) {
	picks, err := s.resolvePicks(ctx, c.id, in.Picks)
	if err != nil {
		return nil, err
	}
	pc := in.Context
	if c.temp {
		pc = nil // a temp chat never sees the page: no preamble, no skill context
	}
	return s.renderTurn(ctx, info, c, text, pc, in.Tags, picks, false)
}

// assistantTurnText trims a turn's text and refuses an oversized one, and an
// empty one unless the turn carries picks.
func assistantTurnText(text string, hasPicks bool) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" && !hasPicks {
		return "", model.NewKeyedError(model.ErrValidation, "assistant_text_empty", "the message is empty", nil)
	}
	if len(text) > assistantMaxText {
		return "", model.NewKeyedError(model.ErrValidation, "assistant_text_too_long",
			"the message is longer than 16 KiB", map[string]string{"max": "16384"})
	}
	return text, nil
}

// assistantUserContent is a user message as the transcript stores it.
type assistantUserContent struct {
	Text  string                      `json:"text"`
	Skill *model.AssistantSkillRef    `json:"skill,omitempty"`
	Run   *model.AssistantRunRef      `json:"run,omitempty"`
	Tags  []model.AssistantStoredTag  `json:"tags,omitempty"`
	Picks []model.AssistantStoredPick `json:"picks,omitempty"`
	// WaitingID is the waiting message this was sent from as a turn of its own. An
	// API that starts takes that one off the list if it is still there (clearSent).
	WaitingID *uuid.UUID `json:"waiting_id,omitempty"`
}

// prompt is what a judgement is told a person's message was: the text as typed,
// never the expanded request.
func (c assistantUserContent) prompt() string { return personTurnPrompt(c.Text, c.Picks) }

// renderedTurn is a user message ready to go: what the transcript stores of it
// and the line Claude Code gets.
type renderedTurn struct {
	content assistantUserContent
	line    string
	waiting uuid.UUID // the waiting message this sends again, else uuid.Nil
}

// renderTurn renders one user message of c, whose text and picks are already
// checked: the skill it invokes, the page's preamble, the tags, the picks and
// the request, joined into the line. Every message goes through it, one that
// waits too, so the two never differ. With plain the text is never parsed for a
// skill. It holds no lock, and a skill or tag it cannot resolve refuses the
// message.
func (s *AssistantService) renderTurn(ctx context.Context, info *model.AuthInfo, c *assistantConv, text string, pc *model.AssistantPageContext, tags []model.AssistantTagRef, picks []model.AssistantStoredPick, plain bool) (*renderedTurn, error) {
	request, skill := text, (*model.AssistantSkill)(nil)
	if !plain {
		var err error
		if request, skill, err = s.invokedSkill(ctx, info, c, text, pc); err != nil {
			return nil, err
		}
	}
	tagBlock, storedTags, err := s.renderTags(ctx, info, c, pc, tags)
	if err != nil {
		return nil, err
	}
	if c.item != nil {
		pc = &model.AssistantPageContext{Namespace: c.item.Namespace, ProjectKey: c.item.ProjectKey,
			Page: "item", ItemNumber: c.item.Number}
	}
	t := &renderedTurn{content: assistantUserContent{Text: text, Tags: storedTags, Picks: picks}}
	var block string
	if skill != nil {
		block = skillBlock(skill)
		t.content.Skill = &model.AssistantSkillRef{ID: skill.ID, Scope: skill.Scope, Name: skill.Name, Version: skill.Version}
	}
	t.line = joinTurn(block, s.preambleFor(ctx, info, pc), tagBlock, buildPicksBlock(picks), request)
	return t, nil
}

// send takes the conv lock and sends turn as one turn of c; see sendLocked.
func (s *AssistantService) send(ctx context.Context, info *model.AuthInfo, c *assistantConv, turn *renderedTurn, run *assistantRunMark) (*model.AssistantMessage, error) {
	lock := s.convLock(c.id)
	lock.Lock()
	defer lock.Unlock()
	if err := s.catchUp(ctx, c.id); err != nil {
		return nil, err
	}
	return s.sendLocked(ctx, info, c, turn, run)
}

// sendLocked sends turn as one turn of c. With run set the turn is that run's:
// it always starts a fresh process (stopping a live one, so no "approve for
// this chat" carries over), the conversation's state is marked as the run's
// before SendTurn, and the stored message carries the run. A mark a run left
// behind (its turn's end never read) is replaced, and that stale run ends with
// chat_stopped. The message is stored before SendTurn, so a fast reply can't
// sort before it, and leaves the transcript when the send fails. A turn that is
// a waiting message sent again takes that one off the list, or puts it back when
// the send fails; a now's may take over the turn that is kept for it. When the
// runner has its line already, unread, it waits on the list and the answer is
// errAssistantMessageNotWaiting. A message that an earlier send left in doubt is
// followed first, and with no answer about it nothing is sent: it may have been
// read before this one. Once it has claimed the chat it goes on when the caller has
// gone (detachAction). Call it holding the conv lock, after catchUp.
func (s *AssistantService) sendLocked(ctx context.Context, info *model.AuthInfo, c *assistantConv, turn *renderedTurn, run *assistantRunMark) (*model.AssistantMessage, error) {
	id, user := c.id, c.user
	if err := s.settleGone(ctx, id); err != nil {
		return nil, err
	}
	if err := s.followDoubt(ctx, id, false); err != nil {
		return nil, err
	}
	if turn.waiting != uuid.Nil {
		// It may have gone with its chat, which is not reopened for it then.
		row, err := s.waitingRow(ctx, id, turn.waiting)
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, errAssistantMessageNotWaiting
		}
	}
	s.mu.Lock()
	st := s.state(id)
	kept := turn.waiting != uuid.Nil && st.nowID == turn.waiting && st.procFree
	if st.turnInFlight && !kept {
		s.mu.Unlock()
		return nil, errAssistantTurnInFlight
	}
	// Claimed, and the last turn's state cleared, before SendTurn, so neither a
	// fast turn_done nor the turn's first events are lost.
	st.turnInFlight, st.procFree = true, false
	st.clearTurn()
	st.user = user
	gen := st.beginStretch(attention.FromPerson, turn.content.prompt())
	if run != nil {
		run.turnGen = gen // marked before SendTurn, so the turn's first event is the run's
		// A judgement is told a run's move and skill.
		var skillName string
		if turn.content.Skill != nil {
			skillName = turn.content.Skill.Name
		}
		st.turnFrom, st.turnPrompt = attention.FromMove, attention.MovePrompt(run.ref.FromName, run.ref.ToName, skillName)
	}
	stale := takeRun(st)
	st.run = run
	s.mu.Unlock()
	s.runChatStopped(id, stale)
	// From here on the caller going away changes nothing: once the runner has the
	// line, Claude carries it out, so the message must be kept and followed.
	ctx, cancel := detachAction(ctx)
	defer cancel()
	sent := false
	var opening *openingLine
	var sendErr error // the runner's, of a turn it did not take
	defer func() {
		if !sent {
			s.unsend(ctx, id, st, gen, run, opening, sendErr)
		}
	}()

	// Read the row again under the lock: a Send that held it may have
	// recorded a newer key.
	row, err := s.repo.GetConversation(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("loading assistant conversation: %w", err)
	}
	// The chat's agent first: a deleted agent's chat, closed when it was
	// deleted, is never reopened, keyed or stored to.
	agent, err := s.agentByID(ctx, row.AgentID)
	if err != nil {
		return nil, err
	}
	// A message typed into a closed chat (a stale tab, or a Close that ran
	// while this Send waited for the lock) reopens it, so a closed chat never
	// has a live process.
	if row.ClosedAt != nil {
		if err := s.repo.SetClosed(ctx, id, false); err != nil {
			return nil, fmt.Errorf("reopening assistant conversation: %w", err)
		}
		row.ClosedAt = nil
		if err := s.closeIfAgentGone(ctx, id, row.AgentID); err != nil {
			return nil, err
		}
	}
	// Only a turn that starts a process can meet an older runner, which would
	// run it on the assistant set. Checked before a run retires the chat's
	// process and before making room, so no process is stopped for a turn that
	// is refused.
	knows := func() error {
		if agent.Set.Name == assistant.ToolSetAssistant {
			return nil
		}
		return s.runnerKnows(ctx, agent.Set.Name)
	}
	needKey := row.APIKeyID == nil
	if run != nil {
		if err := knows(); err != nil {
			return nil, err
		}
		if err := s.retireForRun(ctx, id, row.APIKeyID); err != nil {
			return nil, err
		}
		needKey = true
	} else if !needKey {
		live, err := s.runner.Live(ctx)
		if err != nil {
			return nil, runnerError("listing live conversations", err)
		}
		if !isLive(live, id) {
			s.revoke(ctx, id, row.APIKeyID)
			needKey = true
		}
	}
	if needKey {
		if run == nil { // a run's turn was checked before its retire
			if err := knows(); err != nil {
				return nil, err
			}
		}
		// This turn starts a process. Hold the user's cap lock until the
		// runner lists it, so two sends cannot both pass the check.
		capLock := s.capLock(user)
		capLock.Lock()
		defer capLock.Unlock()
		if err := s.makeRoom(ctx, user, id); err != nil {
			return nil, err
		}
	}

	req := assistant.TurnRequest{Text: turn.line, ResumeSessionID: deref(row.ClaudeSessionID), ToolSet: agent.Set.Name}
	req.Context7 = s.context7Setting(ctx)
	if req.SystemPrompt, err = s.systemPrompt(ctx, info, c.item, req.Context7, agent.promptAgent()); err != nil {
		return nil, err
	}
	if c.temp {
		req.Model, req.Effort = s.tempModelSettings(ctx)
	} else {
		modelName, effort := s.modelSettings(ctx)
		req.Model, req.Effort = cmp.Or(deref(agent.Model), modelName), cmp.Or(deref(agent.Effort), effort)
	}
	if req.Auth, err = s.authSetting(ctx); err != nil {
		return nil, err
	}

	stored := turn.content
	if run != nil {
		ref := run.ref
		stored.Run = &ref
	}
	if turn.waiting != uuid.Nil {
		stored.WaitingID = &turn.waiting
	}
	m := &model.AssistantMessage{ConversationID: id, UserID: user, Role: model.AssistantRoleUser,
		Content: mustJSON(stored)}
	if opening, err = s.storeTurn(ctx, st, m, turn.waiting); err != nil {
		return nil, err
	}
	req.LineID = opening.line.String()

	var minted *uuid.UUID
	mint := func() error {
		key, secret, err := s.mintKey(ctx, user, id)
		if err != nil {
			return err
		}
		minted, req.WeaverAPIKey = &key, secret
		return nil
	}
	if needKey {
		if err := mint(); err != nil {
			return nil, err
		}
	}
	s.startJudgedTurn(ctx, row, st, gen)
	if opening.waiting == uuid.Nil { // else storeTurn has, and an event may have let go of it
		s.mu.Lock()
		st.opening = opening
		s.mu.Unlock()
	}
	acc, err := s.runner.SendTurn(ctx, id, req)
	if errors.Is(err, assistant.ErrKeyRequired) && minted == nil {
		// The retry starts a process too.
		if err := knows(); err != nil {
			return nil, err
		}
		s.revoke(ctx, id, row.APIKeyID)
		if err := mint(); err != nil {
			return nil, err
		}
		acc, err = s.runner.SendTurn(ctx, id, req)
	}
	if err != nil {
		sendErr = err
		// With no answer a process may be running with the key. It stays recorded:
		// the next send, or the sweep, revokes it when no process is listed.
		if minted != nil && assistant.Answered(err) {
			s.revoke(ctx, id, minted)
		}
		return nil, runnerError("sending assistant turn", err)
	}
	if acc.State == assistant.LineCancelled {
		// Given to the runner before, late, and dropped unread: the next Retry
		// writes a line of its own.
		opening.dropped = true
		if minted != nil {
			s.revoke(ctx, id, minted)
		}
		return nil, errAssistantMessageNotWaiting
	}
	sent = true
	if err := s.repo.Touch(ctx, id); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("touching assistant conversation")
	}

	// The message is announced under the view lock, ahead of its turn's events; an
	// announcement the reset drops is made again. The runner may have had the line
	// already, and its turn may be over.
	line := assistant.LineAnswer(acc)
	view := s.viewLock(id)
	view.Lock()
	s.mu.Lock()
	// The line came late and waits behind another turn, where a now can still drop
	// it: its message goes back on the list until it is read, as a steer's does.
	queued := acc.State == assistant.LineQueued && opening.waiting != uuid.Nil && !opening.started
	if queued {
		st.opening, st.procFree = nil, true
	}
	newEpoch, renumbered := st.follow(row, line)
	if minted != nil {
		st.restart = true
	}
	done := st.awaitLine(line)
	if done {
		st.freeProcess()
	}
	announce := !queued && (renumbered || !opening.announced)
	opening.announced = true
	s.mu.Unlock()
	if renumbered {
		s.hub.reset(id)
	}
	if announce {
		s.publishUserMessage(id, opening.message, opening.waiting)
	}
	switch {
	case queued:
		s.handOpening(ctx, id, opening)
		s.publishWaiting(ctx, id)
	case opening.waiting != uuid.Nil:
		s.dropWaiting(ctx, id, opening.waiting)
		s.publishWaiting(ctx, id)
	}
	view.Unlock()
	if newEpoch {
		s.recordEpoch(ctx, id, line)
	}
	if !done {
		s.startConsumer(id, newEpoch)
	}
	if queued {
		return nil, errAssistantMessageNotWaiting
	}
	return opening.message, nil
}

// The error keys of an assistant.judge entry: a judgement that failed (it adds
// the failure's judgeErrorKind as metadata "kind"), and a verdict that could
// not be stored.
const (
	assistantJudgeFailed   = "judge_failed"
	assistantJudgeUnstored = "attention_store_failed"
)

// recordJudged records the assistant.judge entry of a judged turn of conv, on
// item, with the duration, the token counts and meta: an error with key, or ok
// for "". It never carries the turn's text, the item's title or the gist.
func (s *AssistantService) recordJudged(ctx context.Context, conv, item uuid.UUID, took time.Duration, usage modelprovider.Usage, key string, meta map[string]any) {
	e := actionEntry("assistant.judge", model.ServerLogTriggerEvent)
	e.ConversationID, e.WorkItemID, e.DurationMS = uuidRef(conv), uuidRef(item), took.Milliseconds()
	if key != "" {
		e = withErrorKey(e, key)
	}
	e.Metadata = map[string]any{"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens}
	for k, v := range meta {
		e.Metadata[k] = v
	}
	recordActivity(ctx, s.log, e)
}

// renderTags resolves the tags a message carries, by the chat's context: an
// item chat's own namespace and project, or General's page context. It runs
// before the turn is claimed, so an unresolvable tag touches neither the
// runner nor the transcript. Without tags it returns nothing.
func (s *AssistantService) renderTags(ctx context.Context, info *model.AuthInfo, c *assistantConv, pc *model.AssistantPageContext, tags []model.AssistantTagRef) (string, []model.AssistantStoredTag, error) {
	if len(tags) == 0 {
		return "", nil, nil
	}
	if s.tags == nil {
		return "", nil, errTagUnavailable(tagFallbackLabel(tags[0]))
	}
	return s.tags.Render(ctx, info, tags, tagContext(c, pc))
}

// tagContext is the namespace and project a chat's tags resolve against.
func tagContext(c *assistantConv, pc *model.AssistantPageContext) model.AssistantTagContext {
	if c != nil && c.item != nil {
		return model.AssistantTagContext{Namespace: c.item.Namespace, ProjectKey: c.item.ProjectKey}
	}
	if v := validatePageContext(pc); v != nil {
		return model.AssistantTagContext{Namespace: v.Namespace, ProjectKey: v.ProjectKey}
	}
	return model.AssistantTagContext{}
}

// SearchTags lists what the @ popup offers for q, in the page's context.
func (s *AssistantService) SearchTags(ctx context.Context, info *model.AuthInfo, q, namespace, project string) ([]model.AssistantTagResult, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	if s.tags == nil {
		return []model.AssistantTagResult{}, nil
	}
	pc := &model.AssistantPageContext{Namespace: namespace, ProjectKey: project}
	res, err := s.tags.Search(ctx, info, q, tagContext(nil, pc))
	if err != nil {
		return nil, err
	}
	if res == nil {
		res = []model.AssistantTagResult{}
	}
	return res, nil
}

// invokedSkill resolves the slash command text starts with, by the chat's
// context: an item chat's own namespace and project, or General's page
// context. It returns the request the skill applies to, which is text itself
// when there is no command and a nil skill. It runs before the turn is
// claimed, so an unknown skill touches neither the runner nor the transcript.
func (s *AssistantService) invokedSkill(ctx context.Context, info *model.AuthInfo, c *assistantConv, text string, pc *model.AssistantPageContext) (string, *model.AssistantSkill, error) {
	inv, ok := parseSkillInvocation(text)
	if !ok {
		return text, nil, nil
	}
	var namespace, projectKey string
	if c.item != nil {
		namespace, projectKey = c.item.Namespace, c.item.ProjectKey
	} else if v := validatePageContext(pc); v != nil {
		namespace, projectKey = v.Namespace, v.ProjectKey
	}
	if s.skills == nil {
		return "", nil, errAssistantSkillUnknown(inv.Token)
	}
	skill, err := s.skills.Find(ctx, info, namespace, projectKey, inv.Personal, inv.Name)
	if errors.Is(err, model.ErrNotFound) {
		return "", nil, errAssistantSkillUnknown(inv.Token)
	}
	if err != nil {
		return "", nil, fmt.Errorf("finding assistant skill: %w", err)
	}
	return inv.Request, skill, nil
}

// SkillsInEffect lists what the user can invoke in a context, for the
// panel's slash-command picker.
func (s *AssistantService) SkillsInEffect(ctx context.Context, info *model.AuthInfo, namespace, projectKey string) (*model.AssistantSkillsInEffect, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	if s.skills == nil {
		return &model.AssistantSkillsInEffect{Shared: []model.AssistantSkill{}, Personal: []model.AssistantSkill{}}, nil
	}
	return s.skills.InEffect(ctx, info, namespace, projectKey)
}

// makeRoom keeps the user under the chat limit (assistant_max_chats, read
// here on each call) before conv starts a process, stopping the least
// recently active idle chats. It answers errAssistantTooManyChats when too
// few of them are idle. A lowered limit stops nothing busy: chats over it go
// only as they go idle and another needs a process. Call it holding the user's
// cap lock.
func (s *AssistantService) makeRoom(ctx context.Context, user, conv uuid.UUID) error {
	live, err := s.runner.Live(ctx)
	if err != nil {
		return runnerError("listing live conversations", err)
	}
	ids, err := s.repo.ListUserConversationIDs(ctx, user)
	if err != nil {
		return fmt.Errorf("listing assistant conversations: %w", err)
	}
	mine := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		mine[id] = true
	}
	type candidate struct {
		id         uuid.UUID
		lastActive time.Time
	}
	var idle []candidate
	count := 0
	for _, lc := range live.Conversations {
		if !mine[lc.ConversationID] {
			continue
		}
		if lc.ConversationID == conv {
			return nil // already live: it takes no new slot
		}
		count++
		if lc.TurnInFlight {
			continue
		}
		row, err := s.repo.GetConversation(ctx, lc.ConversationID)
		if err != nil {
			continue
		}
		idle = append(idle, candidate{id: lc.ConversationID, lastActive: row.LastActiveAt})
	}
	maxChats := s.maxChats(ctx)
	excess := count - (maxChats - 1)
	if excess <= 0 {
		return nil
	}
	sort.Slice(idle, func(i, j int) bool { return idle[i].lastActive.Before(idle[j].lastActive) })
	for _, c := range idle {
		if excess == 0 {
			break
		}
		if s.stopIdle(ctx, c.id) {
			excess--
		}
	}
	if excess > 0 {
		return errAssistantTooManyChats(maxChats)
	}
	return nil
}

// stopIdle stops conv's process and revokes its key, as an idle exit would,
// unless the conversation is busy: a turn in flight, an approval pending, or
// its conv lock held (a Send, New chat or Close under way). It only tries the
// conv lock, since its caller holds a cap lock, which a conv lock never waits
// behind. A chat that is not taken up yet is taken up first: its last reply may
// still be to be read.
func (s *AssistantService) stopIdle(ctx context.Context, conv uuid.UUID) bool {
	lock := s.convLock(conv)
	if !lock.TryLock() {
		return false
	}
	defer lock.Unlock()
	if err := s.catchUp(ctx, conv); err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conv.String()).Msg("taking up an assistant chat before stopping it for the cap")
		return false
	}
	s.mu.Lock()
	st := s.states[conv]
	busy := st != nil && (st.turnInFlight || len(st.pending) > 0)
	s.mu.Unlock()
	if busy {
		return false
	}
	if err := s.runner.Stop(ctx, conv); err != nil && !errors.Is(err, assistant.ErrNoConversation) {
		log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conv.String()).Msg("stopping assistant chat for the cap")
		return false
	}
	s.dropState(conv)
	_ = s.revokeStored(ctx, conv)
	return true
}

// systemPrompt renders the prompt a new process starts with, the frame around
// agent's instructions; docLookup adds the Library docs rules, matching the
// turn's Context7 value.
func (s *AssistantService) systemPrompt(ctx context.Context, info *model.AuthInfo, item *model.AssistantItemRef, docLookup bool, agent promptAgent) (string, error) {
	d := assistantPromptData{UserEmail: info.Email, BaseURL: s.baseURL, DocLookup: docLookup}
	d.setAgent(agent)
	if s.users != nil {
		if u, err := s.users.GetByID(ctx, info.UserID); err == nil {
			d.UserName, d.UserEmail = u.DisplayName, u.Email
		}
	}
	if d.UserName == "" {
		d.UserName = d.UserEmail
	}
	if item != nil {
		d.Item = &assistantPromptItem{Ref: qualifiedItem(item.Namespace, item.ProjectKey, item.Number),
			URL: weburl.WorkItem(s.baseURL, item.Namespace, item.ProjectKey, item.Number)}
	}
	return renderAssistantPrompt(d)
}

// mintKey creates the chat's key for its owner and records it on conv at
// once, so the sweep can always find it.
func (s *AssistantService) mintKey(ctx context.Context, user, conv uuid.UUID) (uuid.UUID, string, error) {
	exp := s.now().UTC().Add(assistantKeyLifetime)
	key, secret, err := s.keys.CreateAPIKey(ctx, user, assistantKeyName, []string{"read", "write"}, &exp)
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("minting assistant key: %w", err)
	}
	if err := s.repo.SetAPIKey(ctx, conv, &key.ID); err != nil {
		_ = s.revoker.DeleteByID(ctx, key.ID)
		return uuid.Nil, "", fmt.Errorf("recording assistant key: %w", err)
	}
	return key.ID, secret, nil
}

// revoke deletes keyID (if any) and clears the conversation's api_key_id if
// it still names keyID: a caller acting on an older read (the worker's sweep
// runs in another process) must not forget a newer key a Send recorded.
func (s *AssistantService) revoke(ctx context.Context, conv uuid.UUID, keyID *uuid.UUID) {
	if keyID == nil {
		return
	}
	if err := s.revoker.DeleteByID(ctx, *keyID); err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("key_id", keyID.String()).Msg("revoking assistant key")
	}
	if err := s.repo.ClearAPIKey(ctx, conv, *keyID); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("clearing assistant key")
	}
}

// revokeStored revokes whatever key the conversation row holds. When the row can't
// be read the key stays valid, which it logs and returns.
func (s *AssistantService) revokeStored(ctx context.Context, conv uuid.UUID) error {
	c, err := s.repo.GetConversation(ctx, conv)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("reading the assistant key to revoke; it stays valid")
		return fmt.Errorf("reading the key of assistant conversation %s to revoke it: %w", conv, err)
	}
	s.revoke(ctx, conv, c.APIKeyID)
	return nil
}

// Answer forwards an approval answer in conv to the runner.
func (s *AssistantService) Answer(ctx context.Context, info *model.AuthInfo, conv uuid.UUID, approvalID string, a assistant.ApprovalAnswer) error {
	if err := s.gate(ctx, info); err != nil {
		return err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return err
	}
	// A run's approvals are answered by the unattended rule alone: nobody
	// else's answer reaches the runner while the chat carries a run's mark.
	// The mark alone decides, since a reattached run has it before
	// ResumeConsumers marks its turn in flight; turn_done, a crash and a
	// failed send clear it.
	s.mu.Lock()
	st := s.states[c.id]
	inRun := st != nil && st.run != nil
	s.mu.Unlock()
	if inRun {
		return errAssistantApprovalGone
	}
	if err := s.runner.Answer(ctx, c.id, approvalID, a); err != nil {
		return runnerError("answering assistant approval", err)
	}
	return nil
}

// NewChat stops conv's process, revokes its key and clears its transcript and its
// waiting messages. An item conversation's row (its tab) stays. When the process
// can't be stopped the chat stays as it was, and is taken up again.
func (s *AssistantService) NewChat(ctx context.Context, info *model.AuthInfo, conv uuid.UUID) error {
	if err := s.gate(ctx, info); err != nil {
		return err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return err
	}
	lock := s.convLock(c.id)
	lock.Lock()
	defer lock.Unlock()
	view := s.viewLock(c.id)
	view.Lock()
	s.dropState(c.id)
	view.Unlock()
	if err := s.runner.Stop(ctx, c.id); err != nil && !errors.Is(err, assistant.ErrNoConversation) {
		s.deliverLater(c.id)
		return runnerError("stopping assistant", err)
	}
	_ = s.revokeStored(ctx, c.id)
	if err := s.endWaiting(ctx, c.id, s.repo.ResetConversation); err != nil {
		return fmt.Errorf("resetting assistant conversation: %w", err)
	}
	if c.item != nil {
		s.clearAttention(ctx, c.id)
	}
	s.hub.reset(c.id)
	return nil
}

// endWaiting runs clear, which deletes conv's waiting messages, and tells every
// tab. If that fails they are taken up again. Call it holding the conv lock, with
// the state dropped.
func (s *AssistantService) endWaiting(ctx context.Context, conv uuid.UUID, clear func(context.Context, uuid.UUID) error) error {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	if err := clear(ctx, conv); err != nil {
		s.deliverLater(conv)
		return err
	}
	s.mu.Lock()
	s.forgetUnlisted(conv)
	s.mu.Unlock()
	s.publishWaiting(ctx, conv)
	return nil
}

// dropState stops the conversation's consumer and forgets its live state. A
// run the state was marked for ends at once with chat_stopped: no event of
// its turn will be read now.
func (s *AssistantService) dropState(conv uuid.UUID) {
	s.mu.Lock()
	st := s.states[conv]
	if st != nil && st.consumer != nil {
		st.consumer()
	}
	delete(s.states, conv)
	run := takeRun(st)
	s.mu.Unlock()
	s.runChatStopped(conv, run)
}

// forget drops everything this process holds for a deleted conversation: its
// streams (closing their subscribers), live state, locks and view lock, ending
// a marked run as dropState does. A caller still holding the old conv lock
// unlocks its own pointer.
func (s *AssistantService) forget(conv uuid.UUID) {
	s.hub.forget(conv)
	s.mu.Lock()
	run := takeRun(s.states[conv])
	delete(s.states, conv)
	s.forgetUnlisted(conv)
	delete(s.convLocks, conv)
	delete(s.views, conv)
	s.mu.Unlock()
	s.runChatStopped(conv, run)
}

// Subscribe streams conv's events after `after`: the hub's backlog, then live.
func (s *AssistantService) Subscribe(ctx context.Context, info *model.AuthInfo, conv uuid.UUID, after int64) ([]assistant.Event, <-chan assistant.Event, func(), error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, nil, nil, err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return nil, nil, nil, err
	}
	backlog, live, cancel := s.hub.subscribe(c.id, after)
	return backlog, live, cancel, nil
}

// AssistantTabItem is the work item an item conversation is about.
type AssistantTabItem struct {
	Namespace  string `json:"namespace"`
	ProjectKey string `json:"project_key"`
	Number     int    `json:"number"`
	DisplayID  string `json:"display_id"`
	Title      string `json:"title"`
}

// AssistantTabView is one conversation in the panel's tab list (or, with
// Kind "temp", the temp chat the create route returns, which is never listed).
type AssistantTabView struct {
	ID   uuid.UUID         `json:"id"`
	Kind string            `json:"kind"` // "general" | "item" | "temp"
	Item *AssistantTabItem `json:"item,omitempty"`
	// Agent is the agent the chat talks to; General and temp chats are the
	// Assistant's.
	Agent            model.AssistantAgentRef `json:"agent"`
	TurnInFlight     bool                    `json:"turn_in_flight"`
	AwaitingApproval bool                    `json:"awaiting_approval"`
	LastActiveAt     time.Time               `json:"last_active_at"`
	// CreatedAt is when the conversation was created (UTC); zero for a General
	// chat with no row yet.
	CreatedAt time.Time `json:"created_at"`
	// Attention is an item chat's stored verdict on its last turn; nil with
	// none, on General and temp chats, and while feature_assistant_waiting is off.
	Attention *AssistantTabAttention `json:"attention"`
}

// AssistantTabAttention is the verdict on an item chat's last turn: needs_you,
// done or stopped, a one-line gist, and when that turn ended (UTC).
type AssistantTabAttention struct {
	Verdict string    `json:"verdict"`
	Gist    string    `json:"gist"`
	At      time.Time `json:"at"`
}

func tabItem(ref model.AssistantItemRef) *AssistantTabItem {
	return &AssistantTabItem{Namespace: ref.Namespace, ProjectKey: ref.ProjectKey, Number: ref.Number,
		DisplayID: ref.DisplayID(), Title: ref.Title}
}

// tabView describes conv, with its agent; row is nil for a General
// conversation not created yet. waiting is feature_assistant_waiting: an item
// chat's verdict is shown only while it is on.
func (s *AssistantService) tabView(conv uuid.UUID, row *model.AssistantConversation, item *AssistantTabItem, agent model.AssistantAgentRef, waiting bool) AssistantTabView {
	v := AssistantTabView{ID: conv, Kind: assistantKindGeneral, Item: item, Agent: agent}
	switch {
	case item != nil:
		v.Kind = assistantKindItem
	case row != nil && row.Temporary:
		v.Kind = assistantKindTemp
	}
	if row != nil {
		v.LastActiveAt = row.LastActiveAt
		v.CreatedAt = row.CreatedAt.UTC()
		if a := row.Attention; a != nil && item != nil && waiting {
			v.Attention = &AssistantTabAttention{Verdict: a.Verdict, Gist: a.Gist, At: a.At.UTC()}
		}
	}
	s.mu.Lock()
	if st := s.states[conv]; st != nil {
		v.TurnInFlight, v.AwaitingApproval = st.turnInFlight, len(st.pending) > 0
	}
	s.mu.Unlock()
	return v
}

// ListConversations returns the caller's tabs: General first, then their open
// item conversations on undeleted items with undeleted agents, oldest first,
// one per agent on an item.
func (s *AssistantService) ListConversations(ctx context.Context, info *model.AuthInfo) ([]AssistantTabView, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	general, err := s.agentByKey(ctx, assistant.AgentKeyAssistant)
	if err != nil {
		return nil, err
	}
	row, err := s.repo.GetConversation(ctx, info.UserID)
	if errors.Is(err, model.ErrNotFound) {
		row, err = nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading assistant conversation: %w", err)
	}
	items, err := s.repo.ListOpenItemConversations(ctx, info.UserID)
	if err != nil {
		return nil, fmt.Errorf("listing assistant item conversations: %w", err)
	}
	waiting := s.waitingOn(ctx)
	out := make([]AssistantTabView, 0, len(items)+1)
	out = append(out, s.tabView(info.UserID, row, nil, general.Ref(), waiting))
	for i := range items {
		ic := &items[i]
		out = append(out, s.tabView(ic.Conversation.ID, &ic.Conversation, tabItem(ic.Item), ic.Agent, waiting))
	}
	return out, nil
}

// agentByKey resolves the live agent with the key. Without a resolver (the
// worker) every key answers errAssistantAgentUnknown.
func (s *AssistantService) agentByKey(ctx context.Context, key string) (*ResolvedAgent, error) {
	if s.agents == nil {
		return nil, errAssistantAgentUnknown
	}
	return s.agents.ResolveByKey(ctx, key)
}

// agentByID resolves the live agent with the id, answering as agentByKey.
func (s *AssistantService) agentByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error) {
	if s.agents == nil {
		return nil, errAssistantAgentUnknown
	}
	return s.agents.ResolveByID(ctx, id)
}

// closeIfAgentGone checks that the agent of conv, a closed chat send has just
// reopened, is still live. Delete closes the agent's open chats after it
// soft-deletes the agent: if the agent is live now, the reopen committed before
// that, so Delete will list and close the chat; if not, it closes the chat
// again here and answers as agentByID does. The chat was closed a moment ago,
// so it has no process to stop. Call it holding conv's lock.
func (s *AssistantService) closeIfAgentGone(ctx context.Context, conv, agentID uuid.UUID) error {
	if _, err := s.agentByID(ctx, agentID); err != nil {
		if cerr := s.repo.SetClosed(ctx, conv, true); cerr != nil {
			log.Ctx(ctx).Error().Err(cerr).Msg("closing the chat of a deleted agent again")
		}
		return err
	}
	return nil
}

// closeIfAgentDeleted checks, as closeIfAgentGone does, that the agent of row,
// a chat just written open without its lock, is still live. The write may have
// been an upsert of a chat that was already open with a live process, which a
// Delete that listed the agent's open chats before this close would miss: so a
// deleted agent's chat is closed as Delete closes it (closeConv: its process
// stopped, its key revoked, its state dropped), and the answer is
// errAssistantAgentUnknown. Any other lookup error is returned and leaves the
// chat as it is. Call it holding no conversation lock.
func (s *AssistantService) closeIfAgentDeleted(ctx context.Context, row *model.AssistantConversation) error {
	_, err := s.agentByID(ctx, row.AgentID)
	switch {
	case errors.Is(err, errAssistantAgentUnknown):
		c := &assistantConv{id: row.ID, user: row.UserID, row: row, temp: row.Temporary}
		if cerr := s.closeConv(ctx, c, true); cerr != nil {
			log.Ctx(ctx).Error().Err(cerr).Str("conversation_id", row.ID.String()).Msg("closing the chat of a deleted agent")
		}
		return errAssistantAgentUnknown
	case err != nil:
		return fmt.Errorf("checking the assistant chat's agent: %w", err)
	}
	return nil
}

// AssistantAgentSummary is an agent as the panel's picker lists it.
type AssistantAgentSummary struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
	Builtin     bool   `json:"builtin"`
	// Screens is whether the agent's tool set has show_screen: its chat gets a
	// screens panel.
	Screens bool `json:"screens"`
}

// ListAgents lists the agents a chat can talk to: the Assistant first, then
// the rest by name.
func (s *AssistantService) ListAgents(ctx context.Context, info *model.AuthInfo) ([]AssistantAgentSummary, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	out := []AssistantAgentSummary{}
	if s.agents == nil {
		return out, nil
	}
	agents, err := s.agents.ListResolved(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range agents {
		out = append(out, AssistantAgentSummary{Key: a.Key, Name: a.Name, Description: a.Description, Icon: a.Icon, Builtin: a.Builtin,
			Screens: a.Set.Has(assistant.ToolShowScreen)})
	}
	return out, nil
}

// OpenItemConversation returns the caller's conversation with ref's agent (the
// Assistant when ref names none) on the item, reopening it if closed. With
// create it creates one if missing; without, a missing one answers
// errAssistantConversationNotFound, as does an unknown or deleted item. An
// unknown or deleted agent answers errAssistantAgentUnknown.
func (s *AssistantService) OpenItemConversation(ctx context.Context, info *model.AuthInfo, ref model.AssistantItemLookup, create bool) (*AssistantTabView, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	item, err := s.lookupItem(ctx, ref)
	if err != nil {
		return nil, err
	}
	agent, err := s.agentByKey(ctx, cmp.Or(ref.Agent, assistant.AgentKeyAssistant))
	if err != nil {
		return nil, err
	}
	var row *model.AssistantConversation
	if create {
		if row, err = s.repo.EnsureItemConversation(ctx, info.UserID, item.WorkItemID, agent.ID); err != nil {
			return nil, fmt.Errorf("ensuring assistant item conversation: %w", err)
		}
		if err := s.closeIfAgentDeleted(ctx, row); err != nil {
			return nil, err
		}
	} else {
		row, err = s.repo.GetItemConversation(ctx, info.UserID, item.WorkItemID, agent.ID)
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAssistantConversationNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("loading assistant item conversation: %w", err)
		}
		if row.ClosedAt != nil {
			if err := s.repo.SetClosed(ctx, row.ID, false); err != nil {
				return nil, fmt.Errorf("reopening assistant item conversation: %w", err)
			}
			row.ClosedAt = nil
			if err := s.closeIfAgentDeleted(ctx, row); err != nil {
				return nil, err
			}
		}
	}
	v := s.tabView(row.ID, row, tabItem(*item), agent.Ref(), s.waitingOn(ctx))
	return &v, nil
}

// CreateTempConversation creates a temp chat for the caller. It is never
// listed, sends no page context, starts on the temp model settings, and
// closing it deletes it.
func (s *AssistantService) CreateTempConversation(ctx context.Context, info *model.AuthInfo) (*AssistantTabView, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	agent, err := s.agentByKey(ctx, assistant.AgentKeyAssistant)
	if err != nil {
		return nil, err
	}
	row, err := s.repo.CreateTemp(ctx, info.UserID)
	if err != nil {
		return nil, fmt.Errorf("creating temp assistant conversation: %w", err)
	}
	v := s.tabView(row.ID, row, nil, agent.Ref(), s.waitingOn(ctx))
	return &v, nil
}

// lookupItem resolves a client's item reference: the namespace by slug first,
// since project lookups are scoped by the context's namespace.
func (s *AssistantService) lookupItem(ctx context.Context, ref model.AssistantItemLookup) (*model.AssistantItemRef, error) {
	fail := func(what string, err error) error {
		if errors.Is(err, model.ErrNotFound) {
			return errAssistantConversationNotFound
		}
		return fmt.Errorf("resolving assistant item's %s: %w", what, err)
	}
	ns, err := s.namespaces.GetBySlug(ctx, ref.Namespace)
	if err != nil {
		return nil, fail("namespace", err)
	}
	nsCtx := model.ContextWithNamespaceID(ctx, ns.ID)
	project, err := s.projects.GetByKey(nsCtx, ref.ProjectKey)
	if err != nil {
		return nil, fail("project", err)
	}
	wi, err := s.workItems.GetByProjectAndNumber(nsCtx, project.ID, ref.ItemNumber)
	if err != nil {
		return nil, fail("work item", err)
	}
	return &model.AssistantItemRef{WorkItemID: wi.ID, Namespace: ns.Slug, ProjectKey: project.Key,
		Number: wi.ItemNumber, Title: wi.Title}, nil
}

// CloseConversation closes an item conversation's tab: it stops the process
// (cancelling any pending approval), revokes the key and sets closed_at. The
// transcript stays, the waiting messages go. A temp chat is stopped and revoked
// the same way, then deleted with its transcript and forgotten. General cannot be
// closed.
func (s *AssistantService) CloseConversation(ctx context.Context, info *model.AuthInfo, conv uuid.UUID) error {
	if err := s.gate(ctx, info); err != nil {
		return err
	}
	if conv == info.UserID {
		return errAssistantGeneralNotClosable
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return err
	}
	return s.closeConv(ctx, c, false)
}

// closeConv closes the conversation c as CloseConversation does, with no
// runner to stop when the assistant is unconfigured. With tolerateUnreachable,
// an unreachable or unauthorized runner is logged and the chat closes anyway:
// its key is revoked, so a process the runner still holds can do nothing more.
func (s *AssistantService) closeConv(ctx context.Context, c *assistantConv, tolerateUnreachable bool) error {
	lock := s.convLock(c.id)
	lock.Lock()
	defer lock.Unlock()

	// Under the view lock, so no event handler is midway through storing an
	// approval this close would miss.
	view := s.viewLock(c.id)
	view.Lock()
	s.mu.Lock()
	var pending []string
	if st := s.states[c.id]; st != nil {
		for _, ev := range st.pending {
			pending = append(pending, ev.ApprovalID)
		}
	}
	s.mu.Unlock()
	s.dropState(c.id)
	view.Unlock()

	if s.runner != nil {
		err := s.runner.Stop(ctx, c.id)
		switch {
		case err == nil, errors.Is(err, assistant.ErrNoConversation):
		case tolerateUnreachable && (errors.Is(err, assistant.ErrRunnerUnreachable) || errors.Is(err, assistant.ErrRunnerUnauthorized)):
			log.Ctx(ctx).Warn().Err(err).Str("conversation_id", c.id.String()).
				Msg("assistant runner unreachable; closing the conversation anyway")
		default:
			s.deliverLater(c.id)
			return runnerError("stopping assistant", err)
		}
	}
	if c.temp {
		_ = s.revokeStored(ctx, c.id)
		if err := s.repo.DeleteTemp(ctx, c.id); err != nil {
			return fmt.Errorf("deleting temp assistant conversation: %w", err)
		}
		s.forget(c.id)
		return nil
	}
	// The stopped consumer will never record these, and the kept transcript
	// must not offer them for approval.
	for _, ap := range pending {
		if err := s.repo.SetApprovalOutcome(ctx, c.id, ap, assistant.OutcomeCancelled); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("cancelling assistant approval")
		}
	}
	_ = s.revokeStored(ctx, c.id)
	s.clearAttention(ctx, c.id)
	if err := s.endWaiting(ctx, c.id, s.repo.ClearWaiting); err != nil {
		return fmt.Errorf("clearing the waiting assistant messages: %w", err)
	}
	if err := s.repo.SetClosed(ctx, c.id, true); err != nil {
		return fmt.Errorf("closing assistant conversation: %w", err)
	}
	s.hub.reset(c.id)
	return nil
}

// StopAll stops every process that holds a key and revokes the keys, for the
// setting being switched off.
func (s *AssistantService) StopAll(ctx context.Context) error {
	rows, err := s.repo.ListWithKeys(ctx)
	if err != nil {
		return fmt.Errorf("listing assistant keys: %w", err)
	}
	return s.stopEach(ctx, rows)
}

// stopEach runs stopKeyed for each of rows at once: a chat whose send is under way
// is stopped after it, and keeps no other waiting.
func (s *AssistantService) stopEach(ctx context.Context, rows []model.AssistantConversation) error {
	errs := make([]error, len(rows))
	var wg sync.WaitGroup
	for i, c := range rows {
		wg.Go(func() { errs[i] = s.stopKeyed(ctx, c.ID) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// stopKeyed stops the conversation's process, forgets its live state, fails the
// messages that waited for it and revokes the stored key. The chat stays open. An
// unreachable runner or a process already gone is no error. It takes the conv
// lock, so a send under way ends first and leaves no process behind.
func (s *AssistantService) stopKeyed(ctx context.Context, conv uuid.UUID) error {
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	// The wait for the lock may have used up the caller's time.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantStopTimeout)
	defer cancel()
	var err error
	if s.runner != nil {
		if e := s.runner.Stop(ctx, conv); e != nil &&
			!errors.Is(e, assistant.ErrRunnerUnreachable) && !errors.Is(e, assistant.ErrNoConversation) {
			err = fmt.Errorf("stopping assistant conversation %s: %w", conv, e)
		}
	}
	err = errors.Join(err, s.dropFailing(ctx, conv))
	return errors.Join(err, s.revokeStored(ctx, conv))
}

// dropFailing is dropState, with the waiting messages failed in the same step for
// every reader. The worker stops chats too: it follows none, so it tells nobody and
// leaves a query that failed to the API. Call it holding the conv lock.
func (s *AssistantService) dropFailing(ctx context.Context, conv uuid.UUID) error {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	s.mu.Lock()
	followed := s.states[conv] != nil
	s.mu.Unlock()
	s.dropState(conv)
	_, err := s.repo.FailWaiting(ctx, conv, uuid.Nil)
	if followed || slices.Contains(s.hub.subscribed(), conv) {
		s.publishWaiting(ctx, conv)
	}
	if err == nil {
		return nil
	}
	if followed {
		s.deliverLater(conv)
	}
	return fmt.Errorf("failing the waiting assistant messages: %w", err)
}

// StopAgentChats stops the process of each open chat of the agent that holds
// a key and revokes the key, for an agent whose tool set changed: the next
// turn starts a process on the new set. The chats stay open.
func (s *AssistantService) StopAgentChats(ctx context.Context, agentID uuid.UUID) error {
	rows, err := s.repo.ListOpenByAgent(ctx, agentID)
	if err != nil {
		return fmt.Errorf("listing the assistant agent's chats: %w", err)
	}
	return s.stopEach(ctx, slices.DeleteFunc(rows, func(c model.AssistantConversation) bool { return c.APIKeyID == nil }))
}

// CloseAgentChats closes each open chat of the agent as CloseConversation
// closes one, for a deleted agent. An unreachable runner doesn't keep a chat
// open: the agent is already gone, and nothing could close the chat later.
func (s *AssistantService) CloseAgentChats(ctx context.Context, agentID uuid.UUID) error {
	rows, err := s.repo.ListOpenByAgent(ctx, agentID)
	if err != nil {
		return fmt.Errorf("listing the assistant agent's chats: %w", err)
	}
	var errs []error
	for i := range rows {
		row := &rows[i]
		c := &assistantConv{id: row.ID, user: row.UserID, row: row, temp: row.Temporary}
		if err := s.closeConv(ctx, c, true); err != nil {
			errs = append(errs, fmt.Errorf("closing assistant conversation %s: %w", row.ID, err))
		}
	}
	return errors.Join(errs...)
}

// Sweep revokes keys whose process is gone (the worker runs it every 60 s).
// It skips a conversation touched in the last 2 minutes, whose process may not
// be listed yet, and revokes nothing when the runner cannot be asked. It also
// deletes temp chats idle over assistantTempIdle with no live process, which a
// browser closed without closing the modal leaves behind. The sweep runs in the
// worker, so it holds no in-memory state to drop and none of the API's locks: a
// Send that resolved such a row just before the delete fails, and the key it
// minted expires with its 24 h lifetime.
func (s *AssistantService) Sweep(ctx context.Context) error {
	if !s.Available(ctx) {
		return s.StopAll(ctx)
	}
	live, err := s.runner.Live(ctx)
	if err != nil {
		return fmt.Errorf("listing live assistant conversations: %w", err)
	}
	rows, err := s.repo.ListWithKeys(ctx)
	if err != nil {
		return fmt.Errorf("listing assistant keys: %w", err)
	}
	cutoff := s.now().Add(-assistantSweepGrace)
	for _, c := range rows {
		if isLive(live, c.ID) || c.UpdatedAt.After(cutoff) {
			continue
		}
		s.revoke(ctx, c.ID, c.APIKeyID)
	}
	keep := make([]uuid.UUID, 0, len(live.Conversations))
	for _, lc := range live.Conversations {
		keep = append(keep, lc.ConversationID)
	}
	gone, err := s.repo.DeleteStaleTemp(ctx, s.now().Add(-assistantTempIdle), keep)
	if err != nil {
		return fmt.Errorf("deleting abandoned temp assistant conversations: %w", err)
	}
	for _, c := range gone {
		s.revoke(ctx, c.ID, c.APIKeyID)
	}
	return nil
}

func isLive(l assistant.LiveList, conv uuid.UUID) bool { return liveConversation(l, conv) != nil }

// startConsumer starts the conversation's background consumer from the state's epoch
// and lastSeq. With one running it keeps it, or, with replace (a new epoch, whose
// old stream is dead), cancels it and starts afresh. A Send that started a process
// has set restart, for a consumer that is about to find the old one gone. An exit
// that is read says itself whose it is (olderExits).
func (s *AssistantService) startConsumer(conv uuid.UUID, replace bool) {
	s.mu.Lock()
	st := s.state(conv)
	if st.consumer != nil && !replace {
		s.mu.Unlock()
		return
	}
	if st.consumer != nil {
		st.consumer()
	}
	ctx, cancel := context.WithCancel(s.bg)
	s.consumers++
	gen := s.consumers
	st.gen, st.consumer, st.restart = gen, cancel, false
	epoch, from := st.epoch, st.lastSeq
	s.mu.Unlock()
	go func() {
		defer cancel()
		s.consume(ctx, conv, gen, epoch, from)
	}()
}

var errProcessExited = errors.New("assistant process exited")

// consume follows the conversation's runner events until the process exits,
// the runner loses it, or ctx ends. An exit up to olderExits is an earlier
// process's, and is read past. A process that is gone when the stream
// breaks has not crashed yet: its last events, the exit among them, are still
// the runner's to give, unless it started over or knows no such conversation.
// Reading them is not tried for ever: one of them may be an event this can't
// decode.
//
// A stream that broke is opened again only once the runner has answered, after
// any pause, that its epoch is still this one. A runner that started over may
// have a later process of the conversation: its stream would stay open with every
// event dropped as already read.
func (s *AssistantService) consume(ctx context.Context, conv uuid.UUID, gen int, epoch string, from int64) {
	last := from
	backoff := s.retryBase
	rereads := 0 // reads for a gone process's last events since the last event
	for {
		err := s.runner.Events(ctx, conv, last, func(ev assistant.Event) error {
			if ev.Seq <= last || ctx.Err() != nil {
				return nil // replayed after a reconnect, or this consumer is done
			}
			last = ev.Seq
			backoff, rereads = s.retryBase, 0
			s.handle(ctx, conv, gen, epoch, ev)
			if ev.Type == assistant.EventProcessExited {
				return errProcessExited
			}
			return nil
		})
		if ctx.Err() != nil {
			return
		}
		crashed, sameEpoch := false, true
		if !errors.Is(err, errProcessExited) {
			judged := false // the read that broke has been judged, which it is once
			for paused := false; ; paused = true {
				live, lerr := s.runner.Live(ctx)
				if lerr == nil {
					sameEpoch = live.Epoch == epoch
					switch {
					case !sameEpoch:
						crashed = true
					case judged:
					case isLive(live, conv):
						rereads = 0 // this one's, or a later send's process
					case errors.Is(err, assistant.ErrNoConversation), rereads > 0 && err == nil, rereads >= assistantMaxRereads:
						crashed = true
					default:
						rereads++
					}
					judged = true
					if crashed || paused || rereads == 1 {
						break
					}
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(backoff):
				}
				backoff = min(backoff*2, assistantMaxRetry)
			}
			if !crashed {
				continue
			}
		}

		s.mu.Lock()
		st := s.states[conv]
		if st == nil || st.gen != gen {
			s.mu.Unlock()
			return // dropped by a new chat or replaced
		}
		// The exit is an earlier process's, or a Send arrived as the process was
		// found gone: the events of the one that runs follow.
		if !crashed && last <= st.olderExits || crashed && sameEpoch && st.restart {
			st.restart, rereads = false, 0
			s.mu.Unlock()
			continue
		}
		st.consumer = nil
		inFlight, turnGen := st.turnInFlight, st.turnGen
		s.mu.Unlock()
		s.processGone(ctx, conv, crashed, last, inFlight, turnGen)
		return
	}
}

// handle applies one runner event: transcript first, then in-memory state,
// then the hub, all under the conversation's view lock.
func (s *AssistantService) handle(ctx context.Context, conv uuid.UUID, gen int, epoch string, ev assistant.Event) {
	// Deferred first, so it runs after the view lock is released.
	var ended *assistantRunMark
	// answer is a run's approval to answer from the unattended rule, and
	// refusal the refusal to report, if it was one.
	var answer func()
	var refusedRun uuid.UUID
	var refusal *model.AssistantRunRefusal
	// judge is the finished stretch to judge, if any; judging counts it already.
	var judge *attentionJob
	// approval is the pending approval to start the push timer of, if any.
	var approval string
	var step waitingStep
	counted := false // delivering counts this event
	defer func() {
		s.runTurnEnded(conv, ended, "")
		if refusal != nil {
			s.runCallRefused(refusedRun, *refusal)
		}
		if answer != nil {
			go answer()
		}
		if judge != nil {
			go s.judgeTurn(s.bg, *judge)
		}
		if step.next {
			s.startDeliver(conv)
		}
		if counted {
			s.delivering.Done()
		}
	}()
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()

	s.mu.Lock()
	st := s.states[conv]
	if st == nil || st.gen != gen {
		s.mu.Unlock()
		return
	}
	user := st.user
	aboutOpening := st.opening != nil && ev.LineID == st.opening.line.String()
	// awaited says ev is the last event the turn waits for (awaitLine), and ends
	// that the turn is over with it, which the end of another turn doesn't say.
	awaited := st.unreadTo != 0 && ev.Seq >= st.unreadTo
	ends := awaited && st.unreadOver && ev.Type != assistant.EventTurnDone
	if counted = mayDeliver(ev, ends); counted {
		s.delivering.Add(1)
	}
	opened := st.openedBy(ev)
	var msg *model.AssistantMessage
	persist := true
	autoApproval := false // a run's approval, answered by the unattended rule
	switch ev.Type {
	case assistant.EventTextDone:
		content := map[string]any{"text": ev.Text}
		if ev.Stopped {
			// The reply so far, or no text: a stop leaves a trace either way.
			ev.Text = cmp.Or(ev.Text, st.partial.String())
			content = map[string]any{"text": ev.Text, "interrupted": true}
		}
		msg = &model.AssistantMessage{Role: model.AssistantRoleAssistant, Content: mustJSON(content)}
	case assistant.EventToolStarted:
		st.tools = append(st.tools, AssistantRunningTool{ToolUseID: ev.ToolUseID, Tool: ev.Tool, Summary: ev.Summary})
		persist = false
	case assistant.EventToolFinished:
		summary := st.finishTool(ev.ToolUseID)
		msg = &model.AssistantMessage{Role: model.AssistantRoleTool,
			Content: mustJSON(map[string]any{"tool": ev.Tool, "summary": summary, "is_error": ev.IsError})}
	case assistant.EventApprovalRequested:
		content := map[string]any{"approval_id": ev.ApprovalID, "tool": ev.Tool, "summary": ev.Summary, "outcome": ""}
		if len(ev.Input) > 0 {
			content["input"] = ev.Input
		}
		if r := st.run; r != nil && r.turnGen == st.turnGen && st.turnInFlight {
			// A run has nobody to ask: the unattended rule answers.
			d := assistant.DecideUnattended(r.rule, r.item, ev.Tool, ev.Input)
			ev.Auto, ev.Reason, ev.ReasonParams = true, d.Reason, d.Params
			content["auto"] = true
			if d.Reason != "" {
				content["reason"] = d.Reason
			}
			if len(d.Params) > 0 {
				content["reason_params"] = d.Params
			}
			autoApproval = true
			approvalID := ev.ApprovalID
			answer = func() {
				a := assistant.ApprovalAnswer{Allow: d.Allow, Message: d.Message()}
				if err := s.runner.Answer(s.bg, conv, approvalID, a); err != nil {
					level := zerolog.ErrorLevel
					if errors.Is(err, assistant.ErrApprovalGone) {
						level = zerolog.WarnLevel // the turn ended or was stopped first: an expected race
					}
					log.Ctx(ctx).WithLevel(level).Err(err).Str("approval", approvalID).Msg("answering a run's approval")
				}
			}
			if !d.Allow {
				refusedRun = r.id
				refusal = &model.AssistantRunRefusal{Tool: ev.Tool, Reason: d.Reason, Params: d.Params}
			}
		}
		msg = &model.AssistantMessage{Role: model.AssistantRoleApproval, Content: mustJSON(content)}
	case assistant.EventError:
		msg = &model.AssistantMessage{Role: model.AssistantRoleError, Content: mustJSON(map[string]any{"code": ev.Code})}
	case assistant.EventSession, assistant.EventApprovalResolved, assistant.EventTurnDone, assistant.EventIdle, assistant.EventProcessExited:
	default:
		persist = false
	}
	s.mu.Unlock()
	if opened != nil {
		s.publishUserMessage(conv, opened.message, opened.waiting)
	}

	switch {
	case msg != nil:
		msg.ConversationID, msg.UserID = conv, user
		if err := s.repo.AppendMessage(ctx, msg); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("event", string(ev.Type)).Msg("storing assistant message")
		}
	case ev.Type == assistant.EventSession && ev.SessionID != "":
		if err := s.repo.SetSession(ctx, conv, ev.SessionID); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("storing assistant session")
		}
	case ev.Type == assistant.EventApprovalResolved:
		if err := s.repo.SetApprovalOutcome(ctx, conv, ev.ApprovalID, ev.Outcome); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("storing approval outcome")
		}
	}
	step = s.stepWaiting(ctx, conv, ev, aboutOpening, ends)

	free := false // ev leaves the process with nothing to do
	s.mu.Lock()
	// older says ev came before the runner's answer that the turn in flight goes by
	// (unreadTo), and that turn is not over with it: an end is an older turn's, and
	// the opening line is still to be read.
	older, opening := st.unreadTo != 0 && ev.Seq <= st.unreadTo && !(awaited && st.unreadOver), st.opening
	st.lastSeq = ev.Seq
	st.recheck = st.recheck || step.recheck
	switch ev.Type {
	case assistant.EventTextDelta:
		st.partial.WriteString(ev.Text)
	case assistant.EventTextDone:
		st.partial.Reset()
		if !ev.Stopped {
			st.lastReply = ev.Text
		}
	case assistant.EventApprovalRequested:
		if !autoApproval { // an auto approval is never pending
			st.pending = append(st.pending, ev)
			if s.push != nil {
				approval = ev.ApprovalID
			}
		}
	case assistant.EventApprovalResolved:
		st.pending = removeApproval(st.pending, ev.ApprovalID)
		st.pendingChanged()
	case assistant.EventError:
		st.turnErr = true
		if r := st.run; r != nil && r.turnGen == st.turnGen && r.errCode == "" {
			r.errCode = cmp.Or(ev.Code, assistant.ErrCodeTurnFailed)
		}
	case assistant.EventLine:
		if ev.State == assistant.LineStarted {
			st.procFree = false
		}
		if m := step.taken; m != nil {
			st.turnInFlight = true
			st.readMessage(m)
		}
	case assistant.EventTurnDone:
		st.endTurn(ev.Stopped)
		free = !ev.Busy
	case assistant.EventIdle:
		st.clearTurn()
		free = true
	}
	if older {
		st.opening = opening
		if free {
			free, ev.Busy = false, true
		}
	}
	if awaited {
		st.unreadTo, free = 0, free || ends
	}
	switch {
	case free && step.keeps:
		// The turn stays in flight for a waiting message, so no tab reads the
		// chat as idle before it goes. A run ends all the same.
		ended = st.endRun()
		st.turnInFlight, st.procFree, ev.Busy = true, true, true
	case free:
		ended, judge = s.freeProcess(conv, st)
	}
	s.mu.Unlock()
	if approval != "" {
		// Not under the lock: a timer function may run at once. A timer is never
		// stopped; when it fires it checks that the approval is still pending.
		s.afterFunc(PushWaitDelay, func() { s.approvalWaited(conv, approval) })
	}
	if step.taken != nil {
		s.publishUserMessage(conv, step.taken, step.takenID)
	}
	if step.changed {
		s.publishWaiting(ctx, conv)
	}
	s.hub.publish(conv, ev)

	if persist {
		if err := s.repo.SetProgress(ctx, conv, epoch, ev.Seq); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("recording assistant progress")
		}
	}
}

// processGone cleans up after a process ends. The waiting messages it did not
// read fail before the chat is free, so no send comes between; the one a now's
// interrupt is out for is spared, since the now decides what becomes of it
// (goNow). If that query fails the chat is freed all the same, and the retry or
// the next send, which settles first (settleGone), fails them. When the runner lost the process
// (crashed) with this process's turn still in flight, it closes the turn with
// a claude_crashed error, ending a run's turn as well. It revokes the stored
// key unless the conversation is live again, which only a later Send can
// cause and whose key it then is. A Send that started a new process and its
// consumer after this one ended (a run stops the live process before its
// turn) owns the turn in flight and the stored key, so this does nothing.
func (s *AssistantService) processGone(ctx context.Context, conv uuid.UUID, crashed bool, last int64, inFlight bool, turnGen int) {
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	view := s.viewLock(conv)
	view.Lock()

	s.mu.Lock()
	st := s.states[conv]
	if st != nil && st.consumer != nil {
		s.mu.Unlock()
		view.Unlock()
		return
	}
	s.mu.Unlock()
	failed, ferr := false, error(nil)
	if st != nil {
		if failed, ferr = s.repo.FailWaiting(ctx, conv, s.nowOf(conv)); ferr != nil {
			log.Ctx(ctx).Error().Err(ferr).Str("conversation_id", conv.String()).Msg("failing an ended process's waiting assistant messages")
		}
	}
	s.mu.Lock()
	crash := crashed && inFlight && st != nil && st.turnGen == turnGen && st.turnInFlight
	var judge *attentionJob
	var user uuid.UUID
	var ended *assistantRunMark
	if st != nil {
		st.tools, st.opening, st.procFree, st.unreadTo = nil, nil, true, 0
		if st.exited != nil {
			st.exited <- struct{}{} // heard once the conv lock is free
			st.exited = nil
		}
	}
	if crash {
		st.toldSeq = last + 2 // the two events below
		st.clearTurn()
		user = st.user
		ended, _ = st.freeProcess()
	} else if ferr != nil && st.turnInFlight { // kept for a message this fails to end
		_, judge = s.freeProcess(conv, st)
	}
	tell := failed || ferr != nil || st != nil && st.turnInFlight
	s.mu.Unlock()
	if judge != nil {
		go s.judgeTurn(s.bg, *judge)
	}
	if crash {
		code := assistant.ErrCodeClaudeCrashed
		m := &model.AssistantMessage{ConversationID: conv, UserID: user, Role: model.AssistantRoleError, Content: mustJSON(map[string]any{"code": code})}
		if err := s.repo.AppendMessage(ctx, m); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("storing assistant crash")
		}
		at := s.now().UTC()
		s.hub.publish(conv, assistant.Event{Seq: last + 1, Type: assistant.EventError, At: at, Code: code})
		s.hub.publish(conv, assistant.Event{Seq: last + 2, Type: assistant.EventTurnDone, At: at})
	}
	if tell {
		s.publishWaiting(ctx, conv) // a turn kept for one of them ends here
	}
	if ferr != nil {
		s.deliverLater(conv)
	}
	view.Unlock()
	s.runTurnEnded(conv, ended, assistant.ErrCodeClaudeCrashed)
	if live, err := s.runner.Live(ctx); err == nil && isLive(live, conv) {
		return
	}
	_ = s.revokeStored(ctx, conv)
}

// pendingChanged ends the stretch of pending approvals when the list has emptied, so
// the next approval can buzz the owner again. Call it, under s.mu, after each change to
// st.pending that can empty it.
func (st *assistantState) pendingChanged() {
	if len(st.pending) == 0 {
		st.approvalNotified = false
	}
}

// approvalWaited is a push timer firing: approvalID was requested PushWaitDelay ago. It
// tells AssistantPush when that approval is still pending and the stretch of pending
// approvals it belongs to has not told yet, so a chat asking for several approvals in a row
// buzzes once. The call is made outside the lock: it sends over the network.
func (s *AssistantService) approvalWaited(conv uuid.UUID, approvalID string) {
	s.mu.Lock()
	st := s.states[conv]
	if st == nil || s.push == nil || st.approvalNotified ||
		!slices.ContainsFunc(st.pending, func(ev assistant.Event) bool { return ev.ApprovalID == approvalID }) {
		s.mu.Unlock()
		return
	}
	st.approvalNotified = true
	push := s.push
	s.mu.Unlock()

	// s.bg carries the service's logger.
	ctx := zerolog.Ctx(s.bg).With().Str("conversation_id", conv.String()).Logger().WithContext(s.bg)
	// A timer runs on its own goroutine: a panic there would end the API.
	defer func() {
		if r := recover(); r != nil {
			zerolog.Ctx(ctx).Error().Interface("panic", r).Msg("telling that an approval waited")
		}
	}()
	push.ApprovalWaiting(ctx, conv)
}

func removeApproval(evs []assistant.Event, id string) []assistant.Event {
	out := evs[:0]
	for _, e := range evs {
		if e.ApprovalID != id {
			out = append(out, e)
		}
	}
	return out
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("encoding %T: %v", v, err)) // maps of strings and bools always encode
	}
	return b
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
