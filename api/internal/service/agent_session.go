package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/storage"
	"github.com/aidan-bailey/weaver/internal/weburl"
)

const (
	// agentKeyLifetime is the backstop expiry of a session's minted key.
	agentKeyLifetime = 30 * 24 * time.Hour
	// agentStaleStart is how long a row may wait for loom's ID before the
	// sync task gives it up.
	agentStaleStart = 5 * time.Minute
	// agentMaxInstructions caps the Start dialog's extra instructions, in bytes.
	agentMaxInstructions = 8 << 10
	// agentMaxTransitionPrompt caps a workflow transition's rendered prompt, in
	// bytes. The prompt is the agent's task, and loom's limit on the whole
	// prompt leaves the room.
	agentMaxTransitionPrompt = 48 << 10
	// agentMaxLaunchOption caps the Start dialog's model and effort, in bytes
	// after trimming. Loom checks the value against its own lists; the cap
	// only keeps a script's oversized value out of the row.
	agentMaxLaunchOption = 64
	// agentCleanupTimeout bounds the cleanup of a start that failed, which runs
	// on a context its caller can no longer cancel.
	agentCleanupTimeout = 5 * time.Second
	// agentCloseBudget is how long one loom.close run spends advancing closes
	// before it leaves the rest, and the chats still to copy, to the next run.
	agentCloseBudget = 2 * time.Minute
	// agentDocumentsBudget is how long one loom.documents run spends copying
	// before it leaves the rest to the next run.
	agentDocumentsBudget = time.Minute
	// agentDocumentRefusalTTL is how long a document loom refused to give stays
	// unasked at the stamp it was refused at. Loom's 409 covers states that
	// pass (a Loading or Recoverable session, one being deleted), so a refusal
	// is asked again after this even though the document did not change.
	agentDocumentRefusalTTL = 10 * time.Minute
)

var (
	agentReadRoles  = []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleViewer}
	agentWriteRoles = []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember}
)

// AgentSessionRepository persists loom agent sessions
// (*repository.LoomSessionRepository).
type AgentSessionRepository interface {
	Create(ctx context.Context, s *model.LoomSession) error
	SetAPIKey(ctx context.Context, id, keyID uuid.UUID) error
	SetLoomSessionID(ctx context.Context, id uuid.UUID, loomID int64) error
	UpdateState(ctx context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error
	SetSyncError(ctx context.Context, id uuid.UUID, key string, at time.Time) error
	SetUsage(ctx context.Context, id uuid.UUID, u *model.LoomSessionUsage) error
	SetBranch(ctx context.Context, id uuid.UUID, branch string) error
	SetWhereabouts(ctx context.Context, id uuid.UUID, b model.LoomWhereaboutsRead, at time.Time) (*model.LoomSessionWhereabouts, error)
	SetLanded(ctx context.Context, id uuid.UUID, base, head string, at time.Time) error
	SetPushed(ctx context.Context, id uuid.UUID, at time.Time) error
	End(ctx context.Context, id uuid.UUID, at time.Time) error
	Delete(ctx context.Context, id uuid.UUID) error
	LatestForItem(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error)
	LatestForProject(ctx context.Context, projectID uuid.UUID) ([]model.LoomSession, error)
	ActiveForProject(ctx context.Context, projectID uuid.UUID) ([]model.ActiveLoomSession, error)
	ActiveAcross(ctx context.Context, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error)
	LatestAcross(ctx context.Context, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error)
	NeedsYouForUser(ctx context.Context, userID uuid.UUID) ([]model.NeedsYouLoomSession, error)
	ActiveForUser(ctx context.Context, userID uuid.UUID) ([]model.NeedsYouLoomSession, error)
	ListActive(ctx context.Context) ([]model.LoomSession, error)
	RequestClose(ctx context.Context, id, by uuid.UUID, at time.Time, prompt *string, skipWrapUp bool) error
	SetCloseStep(ctx context.Context, id uuid.UUID, step string, at time.Time) error
	SetCloseError(ctx context.Context, id uuid.UUID, key string, at time.Time) error
	SetCloseSkipJobs(ctx context.Context, id uuid.UUID, at time.Time) error
	SetWrapUpSent(ctx context.Context, id uuid.UUID, sentAt time.Time, since string, at time.Time) error
	SetClosePromptSent(ctx context.Context, id uuid.UUID, sentAt time.Time, since string, at time.Time) error
	SetCloseSkipWrapUp(ctx context.Context, id uuid.UUID, at time.Time) error
	FailClose(ctx context.Context, id uuid.UUID, key string, at time.Time) error
	SetArchived(ctx context.Context, id uuid.UUID, zipKey *string, zipBytes *int64, at time.Time) error
	EndClose(ctx context.Context, id uuid.UUID, step string, closeErr *string, at time.Time) error
	EndGone(ctx context.Context, id uuid.UUID, at time.Time) error
	GetForItem(ctx context.Context, id, workItemID uuid.UUID) (*model.LoomSession, error)
	AddPendingKey(ctx context.Context, id, keyID uuid.UUID) error
	ClearPendingKeys(ctx context.Context, id uuid.UUID) error
	RemovePendingKey(ctx context.Context, id, keyID uuid.UUID) error
	// LoomSessionIDHeld reports whether a row other than exceptRowID, ended or
	// not, holds loomID.
	LoomSessionIDHeld(ctx context.Context, loomID int64, exceptRowID uuid.UUID) (bool, error)
	ListArchivedForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSession, error)
	// ListBranchedForItem returns the item's sessions that have a branch and
	// a repository, newest first.
	ListBranchedForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSession, error)
}

// AgentChatRepository persists the chats copied from a closing session
// (*repository.LoomSessionChatRepository).
type AgentChatRepository interface {
	Upsert(ctx context.Context, c *model.LoomSessionChat) error
	ListBySession(ctx context.Context, rowID uuid.UUID) ([]model.LoomSessionChat, error)
	Get(ctx context.Context, rowID, chatID uuid.UUID) (*model.LoomSessionChat, error)
}

// AgentDocumentRepository persists the documents copied from a session
// (*repository.LoomSessionDocumentRepository).
type AgentDocumentRepository interface {
	Upsert(ctx context.Context, d *model.LoomSessionDocument) error
	ListBySession(ctx context.Context, rowID uuid.UUID) ([]model.LoomSessionDocument, error)
	ListForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSessionDocument, error)
	GetForItem(ctx context.Context, documentID, workItemID uuid.UUID) (*model.LoomSessionDocument, error)
}

// AgentArchiveStorage holds the copied chats (storage.Storage).
type AgentArchiveStorage interface {
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) (*storage.ObjectInfo, error)
	Get(ctx context.Context, key string) (io.ReadCloser, *storage.ObjectInfo, error)
}

// LoomClient calls loom's integration API (*loom.Client).
type LoomClient interface {
	Workspaces(ctx context.Context) ([]loom.Workspace, error)
	LaunchDefaults(ctx context.Context, workspace string) (loom.LaunchDefaults, error)
	Create(ctx context.Context, req loom.CreateRequest) (int64, error)
	Session(ctx context.Context, id int64) (json.RawMessage, loom.SessionState, error)
	Turns(ctx context.Context, id int64, query url.Values) (json.RawMessage, error)
	Mockup(ctx context.Context, id int64) (json.RawMessage, error)
	Diff(ctx context.Context, id int64, against string) (json.RawMessage, error)
	Commands(ctx context.Context, id int64) (json.RawMessage, error)
	FlowDoc(ctx context.Context, id int64, plan, doc string) (json.RawMessage, error)
	JobLog(ctx context.Context, id, job int64, after string) (json.RawMessage, error)
	Land(ctx context.Context, id int64, head string) (json.RawMessage, error)
	Push(ctx context.Context, id int64) (json.RawMessage, error)
	Send(ctx context.Context, id int64, body json.RawMessage) error
	SendMessage(ctx context.Context, id int64, text, mode string) (string, error)
	Interrupt(ctx context.Context, id int64) (bool, error)
	CancelMessage(ctx context.Context, id int64, msg string) error
	Answer(ctx context.Context, id int64, ask string, body json.RawMessage) error
	Kill(ctx context.Context, id int64) error
	FindSessions(ctx context.Context, workspace, title string) ([]loom.FoundSession, error)
	Resume(ctx context.Context, id int64) error
	Pause(ctx context.Context, id int64) error
	Chats(ctx context.Context, id int64) (loom.Chats, error)
	ChatTurns(ctx context.Context, id int64, of, agent, before string) (loom.ChatPage, error)
	ChatsArchive(ctx context.Context, id int64) (io.ReadCloser, int64, error)
}

// LoomStreamer reads loom's integration stream (*loom.Client).
type LoomStreamer interface {
	Stream(ctx context.Context, onEvent func(loom.StreamEvent)) error
}

// AgentProjectMembers looks up a user's project role.
type AgentProjectMembers interface {
	GetByProjectAndUser(ctx context.Context, projectID, userID uuid.UUID) (*model.ProjectMember, error)
}

// AgentWorkItems resolves a work item by project and number.
type AgentWorkItems interface {
	GetByProjectAndNumber(ctx context.Context, projectID uuid.UUID, itemNumber int) (*model.WorkItem, error)
}

// AgentItemFindings reads the open item-check findings an item shows, for its
// starting prompt; empty while item checks are off.
type AgentItemFindings interface {
	OpenFindings(ctx context.Context, itemID uuid.UUID) ([]model.ItemFinding, error)
}

// AgentItemWorkflows finds the workflow an item of itemType in project runs
// on, for the prompt's Status section: model.ErrNotFound when it has none.
// *ItemWorkflowResolver implements it.
type AgentItemWorkflows interface {
	For(ctx context.Context, project *model.Project, itemType string) (*model.Workflow, error)
}

// AgentRepoLinks lists a work item's linked repositories.
type AgentRepoLinks interface {
	ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error)
}

// AgentHomeRepos reads a project's home repository: model.ErrNotFound when
// none is set (or it is deleted or outside the project's namespace).
type AgentHomeRepos interface {
	HomeRepo(ctx context.Context, projectID uuid.UUID) (*model.SourceRepo, error)
}

// AgentLoomWorkspaces finds the loom workspace a set of projects can reach
// (*repository.ProjectSourceRepoRepository): that of a non-deleted repository
// assigned to one of them, "" when none has one.
type AgentLoomWorkspaces interface {
	LoomWorkspaceForProjects(ctx context.Context, projectIDs []uuid.UUID) (string, error)
}

// AgentNamespaceResolver resolves a project's namespace slug.
type AgentNamespaceResolver interface {
	ResolveNamespacesByIDs(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error)
}

// AgentUsers looks up the bot user.
type AgentUsers interface {
	GetByEmail(ctx context.Context, email string) (*model.User, error)
}

// AgentKeyMinter mints the agent's per-session key (*AuthService).
type AgentKeyMinter interface {
	CreateAPIKey(ctx context.Context, userID uuid.UUID, name string, permissions []string, expiresAt *time.Time) (*model.APIKey, string, error)
}

// AgentKeyRevoker deletes a key by ID (*repository.APIKeyRepository).
type AgentKeyRevoker interface {
	DeleteByID(ctx context.Context, id uuid.UUID) error
}

// AgentMilestones finds or creates a project's milestone by name, as the
// system (*MilestoneService.EnsureNamed).
type AgentMilestones interface {
	EnsureNamed(ctx context.Context, projectID uuid.UUID, name, description string) (*model.Milestone, error)
}

// AgentWrapUpItems loads the work item a closing session works on
// (*repository.WorkItemRepository).
type AgentWrapUpItems interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.WorkItem, error)
}

// AgentWrapUpProjects loads the project of that work item
// (*repository.ProjectRepository).
type AgentWrapUpProjects interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error)
}

// AgentOutputHold reports whether a session still has an agent output run to
// collect (*repository.TransitionActionRunRepository).
type AgentOutputHold interface {
	HasPendingForSession(ctx context.Context, rowID uuid.UUID) (bool, error)
}

// AgentSessionEnvOptions lists the environment variables a session in a
// repository can be given (*AgentEnvService). It does no RBAC: the session
// service has checked the caller's role on the work item.
type AgentSessionEnvOptions interface {
	Options(ctx context.Context, namespaceID *uuid.UUID, projectID, repositoryID uuid.UUID) ([]AgentEnvOption, error)
}

// AgentLaunchOptions is loom's launch defaults and the environment variables
// the Start dialog offers.
type AgentLaunchOptions struct {
	loom.LaunchDefaults
	Env []AgentEnvOption
	// Agents are the session agents a start may run as, in ListResolved's
	// order; never nil.
	Agents []ResolvedAgent
	// Repo is the repository a session started now would run in; HomeRepo
	// says it is the project's home repository, not the item's linked one.
	Repo     model.SourceRepo
	HomeRepo bool
}

// AgentSessionPullRequests reads the pull request a session shows on its view
// (*repository.PullRequestRepository): its open one, else its newest, or
// model.ErrNotFound. A continuing start reads the pull requests from a branch
// (every state, newest first) and moves the open one to the new session
// (model.ErrNotFound when it is no longer open).
type AgentSessionPullRequests interface {
	LatestForSession(ctx context.Context, sessionID uuid.UUID) (*model.PullRequest, error)
	ListForBranch(ctx context.Context, repoID uuid.UUID, branch string) ([]model.PullRequest, error)
	MoveToSession(ctx context.Context, prID, sessionID uuid.UUID) error
}

// AgentSessionAgents resolves the session agents a start may run as
// (AssistantAgentService.In(assistant.PlaceSession)). An agent that is
// missing, deleted or of another place answers errAssistantAgentUnknown.
type AgentSessionAgents interface {
	ResolveByKey(ctx context.Context, key string) (*ResolvedAgent, error)
	ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error)
	ListResolved(ctx context.Context) ([]ResolvedAgent, error)
	// Refs names the agents of stored rows, whatever their place and deleted
	// mark (PlacedAgents.Refs); an unknown id is absent.
	Refs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error)
}

// AgentSessionDeps groups AgentSessionService's dependencies. Leave Loom
// (and Stream) unset when the integration is off: a nil *loom.Client stored in
// the interface would not compare equal to nil. The worker sets every field
// except QueuedStarts and Now: it starts sessions only for queued starts and
// runs closes, and never applies a transition action; it sets PullRequests and
// BranchMirror for a queued start that continues the item's branch. Now
// defaults to time.Now. A close without Milestones, WrapUpItems or
// WrapUpProjects skips the wrap-up rather than block. Without QueuedStarts, a
// start_session action that finds the session closing fails instead of
// queueing. Leave Env nil and no variable is in reach of a session. Leave
// HomeRepos nil and no project has a home repository: such an item is refused
// as before.
type AgentSessionDeps struct {
	Sessions          AgentSessionRepository
	Chats             AgentChatRepository
	Documents         AgentDocumentRepository // optional: unset, a session's documents are not copied
	Storage           AgentArchiveStorage
	Loom              LoomClient
	Stream            LoomStreamer // optional: the server sets it, for the live agent chat; unset (the worker), Subscribe answers loom_not_configured
	Projects          SourceRepoProjectLookup
	Members           AgentProjectMembers
	Items             AgentWorkItems
	RepoLinks         AgentRepoLinks
	Findings          AgentItemFindings        // optional: unset, the prompt has no findings section
	Workflows         AgentItemWorkflows       // optional: unset, the prompt has no status section
	PullRequests      AgentSessionPullRequests // optional: unset, a view carries no pull request, and a continuing start checks and moves none
	BranchMirror      AgentBranchMirror        // optional: nil when mirroring is off, and a continuing start then sends the branch unchecked
	HomeRepos         AgentHomeRepos
	Workspaces        AgentLoomWorkspaces // the server sets it; the worker leaves it nil, and AccountUsage then returns no accounts
	ProjectNamespaces AgentNamespaceResolver
	Namespaces        SourceRepoNamespaceLookup
	NSMembers         SourceRepoNamespaceMembers
	Users             AgentUsers
	KeyMinter         AgentKeyMinter
	KeyRevoker        AgentKeyRevoker
	AgentUserEmail    string
	AgentWeaverURL    string
	AgentMCPCommand   string
	Env               AgentSessionEnvOptions
	Agents            AgentSessionAgents // optional: unset, a start that names an agent fails with agent_session_agent_unknown and the launch options list none
	Milestones        AgentMilestones
	Attachments       AgentAttachments // optional: unset (the worker), a send with attachments fails agent_attachment_unavailable
	WrapUpItems       AgentWrapUpItems
	WrapUpProjects    AgentWrapUpProjects
	QueuedStarts      AgentQueuedStartRepository // optional: unset, a start on a closing session fails with agent_session_closing
	Log               ActivityRecorder           // optional: gets one server log entry per step of a session's life
	BaseURL           string                     // Weaver's web URL, for the item link in the prompt
	Now               func() time.Time           // defaults to time.Now
	// TrackMerges: the mirror is on, so loom.merges can find a stored branch's merge. Off, no branch
	// is stored and the session's merged state stays unknown.
	TrackMerges bool
	// Mirrors requests a mirror sync of a session's repository when loom reports a new pushed head
	// (repository.RepoMirrorRepository). Set only with the mirror on; nil requests none.
	Mirrors AgentMirrorSyncs
}

// AgentMirrorSyncs queues a fetch of a repository's mirror, and only that: no metadata sync
// (repository.RepoMirrorRepository's requestSyncQuery). It reports whether the repository is
// mirrored, so a request was written.
type AgentMirrorSyncs interface {
	RequestSync(ctx context.Context, id uuid.UUID) (bool, error)
}

// AgentSessionService starts loom agent sessions for work items, relays
// their state and conversation, and ends them, revoking the agent's key.
type AgentSessionService struct {
	sessions          AgentSessionRepository
	chats             AgentChatRepository
	documents         AgentDocumentRepository
	docSkips          *docSkips
	docInflight       *docInflight
	storage           AgentArchiveStorage
	loom              LoomClient
	feed              *agentFeed // nil without a Stream dep
	projects          SourceRepoProjectLookup
	members           AgentProjectMembers
	items             AgentWorkItems
	repoLinks         AgentRepoLinks
	findings          AgentItemFindings
	workflows         AgentItemWorkflows
	pullRequests      AgentSessionPullRequests
	branchMirror      AgentBranchMirror
	homeRepos         AgentHomeRepos
	workspaces        AgentLoomWorkspaces
	projectNamespaces AgentNamespaceResolver
	namespaces        SourceRepoNamespaceLookup
	nsMembers         SourceRepoNamespaceMembers
	users             AgentUsers
	keyMinter         AgentKeyMinter
	keyRevoker        AgentKeyRevoker
	agentUserEmail    string
	agentWeaverURL    string
	agentMCPCommand   string
	env               AgentSessionEnvOptions
	agents            AgentSessionAgents
	baseURL           string
	milestones        AgentMilestones
	attachments       AgentAttachments
	wrapUpItems       AgentWrapUpItems
	wrapUpProjects    AgentWrapUpProjects
	queuedStarts      AgentQueuedStartRepository
	outputHold        AgentOutputHold
	closeFailures     AgentCloseFailures
	log               ActivityRecorder
	now               func() time.Time
	trackMerges       bool
	mirrors           AgentMirrorSyncs
	tags              AgentTags
}

// NewAgentSessionService creates an AgentSessionService.
func NewAgentSessionService(d AgentSessionDeps) *AgentSessionService {
	now := d.Now
	if now == nil {
		now = time.Now
	}
	s := &AgentSessionService{
		sessions: d.Sessions, chats: d.Chats, documents: d.Documents, docSkips: newDocSkips(), docInflight: newDocInflight(), storage: d.Storage, loom: d.Loom, projects: d.Projects, members: d.Members, items: d.Items,
		repoLinks: d.RepoLinks, findings: d.Findings, workflows: d.Workflows, pullRequests: d.PullRequests, branchMirror: d.BranchMirror, homeRepos: d.HomeRepos, workspaces: d.Workspaces, projectNamespaces: d.ProjectNamespaces, namespaces: d.Namespaces,
		nsMembers: d.NSMembers, users: d.Users, keyMinter: d.KeyMinter, keyRevoker: d.KeyRevoker,
		agentUserEmail: d.AgentUserEmail, agentWeaverURL: d.AgentWeaverURL, agentMCPCommand: d.AgentMCPCommand,
		env: d.Env, agents: d.Agents, baseURL: d.BaseURL, milestones: d.Milestones, attachments: d.Attachments, wrapUpItems: d.WrapUpItems, wrapUpProjects: d.WrapUpProjects, queuedStarts: d.QueuedStarts, log: d.Log, now: now, trackMerges: d.TrackMerges,
		mirrors: d.Mirrors,
	}
	if d.Stream != nil {
		s.feed = newAgentFeed(d.Stream, s.sessions.ListActive, s.applyState, now)
	}
	return s
}

// RunFeed holds the live agent chat's one connection to loom's integration
// stream, open while any item is subscribed, until ctx ends. Without a Stream
// dep it only waits for ctx. Call it once: a second call logs an error and returns.
func (s *AgentSessionService) RunFeed(ctx context.Context) {
	if s.feed == nil {
		<-ctx.Done()
		return
	}
	s.feed.run(ctx)
}

// Subscribe listens for changes to a work item's agent session: its state,
// stored before the signal, and its conversation's growth. It needs the
// session view's roles and no session, so a session started later is picked
// up by its first event. The caller closes the subscription.
func (s *AgentSessionService) Subscribe(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentFeedSubscription, error) {
	if !s.Enabled() || s.feed == nil {
		return nil, errLoomNotConfigured()
	}
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	return s.feed.subscribe(item.ID), nil
}

// SetOutputHold sets what a close asks before pausing a Ready session: while
// the session has an agent output run to collect, the pause waits. It is a
// setter, not a dependency, because only the worker sets it; left nil, a
// close never waits.
func (s *AgentSessionService) SetOutputHold(h AgentOutputHold) { s.outputHold = h }

// AgentCloseFailures hears of a close that failed for good, after the row is
// an ordinary active session again (*QueuedStartService, which records the
// failed event of the start that was waiting on it).
type AgentCloseFailures interface {
	CloseFailed(ctx context.Context, row *model.LoomSession)
}

// SetCloseFailures sets what hears of a failed close. It is a setter because
// the queued start service is built from this service's collaborators; left
// nil, a failed close tells no one.
func (s *AgentSessionService) SetCloseFailures(f AgentCloseFailures) { s.closeFailures = f }

// Enabled reports whether the loom integration is configured.
func (s *AgentSessionService) Enabled() bool {
	return s.loom != nil
}

// --- errors ---

func errLoomNotConfigured() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_not_configured", "the loom integration is not configured", nil)
}

func errLoomUnreachable() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_unreachable", "loom is unreachable", nil)
}

func errLoomUnauthorized() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_unauthorized", "loom refused Weaver's integration token", nil)
}

// errLoomLaunchDefaultsUnsupported is a loom older than launch-defaults on
// the integration listener, which answers that route 404.
func errLoomLaunchDefaultsUnsupported() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_launch_defaults_unsupported", "this loom does not serve launch defaults to Weaver; update loom", nil)
}

func errLoomRejected(status int, msg string) error {
	sentinel := model.ErrValidation
	if status == 409 {
		sentinel = model.ErrConflict
	}
	return model.NewKeyedError(sentinel, "loom_rejected", "loom rejected the request: "+msg, map[string]string{"message": msg})
}

func errAgentSessionNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_session_not_found", "this work item has no agent session", nil)
}

func errAgentSessionGone() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_session_gone", "loom no longer has this agent session", nil)
}

// errAgentMockupUnavailable is loom answering 404 to the mockup read.
func errAgentMockupUnavailable() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_mockup_unavailable", "loom can't serve this session's mockup", nil)
}

// errAgentDiffUnavailable is loom answering 404 to the diff read.
func errAgentDiffUnavailable() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_diff_unavailable", "loom can't serve this session's diff", nil)
}

// errAgentLandUnavailable is loom answering 404 to the land.
func errAgentLandUnavailable() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_land_unavailable", "loom can't land this session", nil)
}

// errAgentLandUnconfirmed is a land loom may have received and never
// answered: a repeat is safe, since a landed branch answers already.
func errAgentLandUnconfirmed() error {
	return model.NewKeyedError(model.ErrUnavailable, "agent_land_unconfirmed", "loom didn't confirm the land; try again, a repeat is safe", nil)
}

// errAgentPushUnavailable is loom answering 404 to the push.
func errAgentPushUnavailable() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_push_unavailable", "loom can't push this session", nil)
}

// errAgentPushUnconfirmed is a push loom may have received and never
// answered, and may still be running.
func errAgentPushUnconfirmed() error {
	return model.NewKeyedError(model.ErrUnavailable, "agent_push_unconfirmed", "loom didn't confirm the push; it may still be running, try again in a minute", nil)
}

// errAgentDiffAgainstInvalid is a diff read asking for a mode loom doesn't have.
func errAgentDiffAgainstInvalid() error {
	return model.NewKeyedError(model.ErrValidation, "agent_diff_against_invalid", "changes can be read against base or head only", nil)
}

// errAgentDiffUnreadable is loom's diff arriving cut short or malformed: too
// large for the relay, or not JSON at all.
func errAgentDiffUnreadable() error {
	return model.NewKeyedError(model.ErrUnavailable, "agent_diff_unreadable", "loom's diff could not be read (it may be too large)", nil)
}

// errAgentDocumentUnavailable is loom answering 404 to the flow-document read.
func errAgentDocumentUnavailable() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_document_unavailable", "loom can't serve this session's documents", nil)
}

// errAgentDocumentUnreadable is loom's document arriving cut short or malformed.
func errAgentDocumentUnreadable() error {
	return model.NewKeyedError(model.ErrUnavailable, "agent_document_unreadable", "loom's document is too large to read", nil)
}

// errAgentDocumentInvalid is a document query naming no plan, or a doc that
// is neither the design (spec) nor the plan.
func errAgentDocumentInvalid() error {
	return model.NewKeyedError(model.ErrValidation, "agent_document_invalid", "plan is required and doc must be spec or plan", nil)
}

// errAgentJobLogUnavailable is loom answering 404 to the job log read.
func errAgentJobLogUnavailable() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_job_log_unavailable", "loom can't serve this session's job logs", nil)
}

// errAgentJobLogGone is loom answering 409 to the job log read: the job isn't
// the session's, or has left the queue.
func errAgentJobLogGone() error {
	return model.NewKeyedError(model.ErrConflict, "agent_job_log_gone", "loom no longer holds this job's log", nil)
}

func errAgentSessionActive() error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_active", "this work item already has an active agent session", nil)
}

func errAgentSessionClosing() error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_closing", "this agent session is being closed", nil)
}

func errAgentSessionNotClosing() error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_not_closing", "this agent session is not being closed", nil)
}

func errAgentAskClosed(msg string) error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_ask_closed", "the question is no longer open: "+msg, map[string]string{"message": msg})
}

func errAgentSendModeInvalid() error {
	return model.NewKeyedError(model.ErrValidation, "agent_send_mode_invalid", "that send mode isn't known", nil)
}

func errAgentCommandTakesNoExtras() error {
	return model.NewKeyedError(model.ErrValidation, "agent_command_takes_no_extras",
		"a slash command goes without tags and files; remove them or send them in a message of their own", nil)
}

// errAgentCommandsUnavailable is loom failing to list a session's commands:
// with its words in msg, or "" from a loom that predates the list.
func errAgentCommandsUnavailable(msg string) error {
	english := "loom can't list this session's commands"
	var params map[string]string
	if msg != "" {
		english += ": " + msg
		params = map[string]string{"message": msg}
	}
	return model.NewKeyedError(model.ErrConflict, "agent_commands_unavailable", english, params)
}

// errAgentAttachmentUnavailable is one answer for every file that can't be
// sent, so that it never tells whether another item's attachment exists.
func errAgentAttachmentUnavailable() error {
	return model.NewKeyedError(model.ErrValidation, "agent_attachment_unavailable",
		"a file of this message can't be sent: it is no longer on the item, or there are more than "+strconv.Itoa(agentMessageMaxFiles)+" files", nil)
}

func errAgentInterruptRefused(msg string) error {
	return model.NewKeyedError(model.ErrConflict, "agent_interrupt_refused", "loom didn't stop the turn: "+msg, map[string]string{"message": msg})
}

// errAgentMessageNotHeld is loom answering 409 to a cancel: it no longer holds
// the message.
func errAgentMessageNotHeld(msg string) error {
	return model.NewKeyedError(model.ErrConflict, "agent_message_not_held", "that message can no longer be cancelled: "+msg, map[string]string{"message": msg})
}

// errAgentMessageNotWaiting is a "send now" of a message that no longer waits.
func errAgentMessageNotWaiting() error {
	return model.NewKeyedError(model.ErrConflict, "agent_message_not_waiting", "that message is no longer waiting", nil)
}

// errAgentSendModesUnavailable is loom answering 404 to a route that came with
// send modes.
func errAgentSendModesUnavailable() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_send_modes_unavailable", "this loom can't do that yet; update loom to use Stop and send modes", nil)
}

func errAgentRepoNotLinked() error {
	return model.NewKeyedError(model.ErrUnprocessable, "agent_repo_not_linked", "pick a repository linked to this work item", nil)
}

func errAgentMultipleRepos(n int) error {
	return model.NewKeyedError(model.ErrUnprocessable, "agent_multiple_repos",
		"this work item is linked to more than one repository; split it into one work item per repository",
		map[string]string{"count": fmt.Sprint(n)})
}

func errAgentRepoNotHome() error {
	return model.NewKeyedError(model.ErrUnprocessable, "agent_repo_not_home",
		"The repository this session would run in has changed. Close this dialog and start again.", nil)
}

func errAgentRepoNoWorkspace() error {
	return model.NewKeyedError(model.ErrUnprocessable, "agent_repo_no_workspace", "the repository has no loom workspace", nil)
}

func errAgentLaunchOptionTooLong() error {
	return model.NewKeyedError(model.ErrValidation, "agent_launch_option_too_long", "the model or effort is too long",
		map[string]string{"max": fmt.Sprint(agentMaxLaunchOption)})
}

func errAgentInstructionsTooLong() error {
	return model.NewKeyedError(model.ErrValidation, "agent_instructions_too_long", "the extra instructions are too long",
		map[string]string{"max": fmt.Sprint(agentMaxInstructions)})
}

func errAgentTransitionPromptTooLong() error {
	return model.NewKeyedError(model.ErrValidation, "agent_transition_prompt_too_long", "the transition prompt is too long",
		map[string]string{"max": fmt.Sprint(agentMaxTransitionPrompt)})
}

// errAgentSessionAgentTooLarge refuses a start whose agent's instructions and
// task text together pass agentMaxTransitionPrompt.
func errAgentSessionAgentTooLarge() error {
	return model.NewKeyedError(model.ErrUnprocessable, "agent_session_agent_too_large",
		"the agent's instructions and the task together are too large to send to the session",
		map[string]string{"max": fmt.Sprint(agentMaxTransitionPrompt)})
}

// errAgentSessionAgentRefused refuses the agent bot a start that names an
// agent.
func errAgentSessionAgentRefused() error {
	return model.NewKeyedError(model.ErrForbidden, "agent_session_agent_refused",
		"an agent can't start a session as another agent", nil)
}

// errAgentSessionAgentUnknown is a start naming a session agent that is
// missing, deleted or not a session agent; named is its key, or its id.
func errAgentSessionAgentUnknown(named string) error {
	return model.NewKeyedError(model.ErrValidation, "agent_session_agent_unknown",
		"there is no session agent "+named, map[string]string{"agent": named})
}

func errAgentNotAssignee() error {
	return model.NewKeyedError(model.ErrForbidden, "agent_not_assignee",
		"only the item's assignee can start an agent; assign it to yourself first", nil)
}

func errAgentUserMissing() error {
	return model.NewKeyedError(model.ErrConflict, "agent_user_missing", "the agent user does not exist or is inactive", nil)
}

func errAgentUserNotMember() error {
	return model.NewKeyedError(model.ErrConflict, "agent_user_not_member", "the agent user is not a member of this project", nil)
}

// loomError maps a loom client error (other than loom.ErrNotFound, which
// callers handle) to a keyed service error.
func loomError(err error) error {
	var rej *loom.RejectedError
	switch {
	case errors.Is(err, loom.ErrUnauthorized):
		return errLoomUnauthorized()
	case errors.Is(err, loom.ErrUnreachable):
		return errLoomUnreachable()
	case errors.As(err, &rej):
		return errLoomRejected(rej.Status, rej.Message)
	default:
		return fmt.Errorf("calling loom: %w", err)
	}
}

// syncErrorKey is the sync_error key for a failed read of loom.
func syncErrorKey(err error) string {
	if errors.Is(err, loom.ErrUnauthorized) {
		return "loom_unauthorized"
	}
	return "loom_unreachable"
}

// --- access ---

// itemFor resolves the project and work item and checks the caller holds
// one of roles in the project. System admins pass; system keys never do.
func (s *AgentSessionService) itemFor(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, roles []string) (*model.Project, *model.WorkItem, error) {
	project, err := s.projectFor(ctx, info, projectKey, roles)
	if err != nil {
		return nil, nil, err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving work item: %w", err)
	}
	return project, item, nil
}

// projectFor resolves the project and checks the caller holds one of roles
// in it. System admins pass; system keys never do.
func (s *AgentSessionService) projectFor(ctx context.Context, info *model.AuthInfo, projectKey string, roles []string) (*model.Project, error) {
	if info == nil || info.IsSystemKey() {
		return nil, model.ErrForbidden
	}
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, fmt.Errorf("resolving project: %w", err)
	}
	if info.GlobalRole != model.RoleAdmin {
		member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
		if err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return nil, model.ErrNotFound
			}
			return nil, fmt.Errorf("checking project membership: %w", err)
		}
		if !hasRole(member.Role, roles) {
			return nil, model.ErrForbidden
		}
	}
	return project, nil
}

// --- start ---

// StartAgentInput is a start request: the repository (optional; the item must
// have exactly one linked repository, with a loom workspace, unless
// AllowHomeRepo lets the project's home repository stand in), the Start
// dialog's extra instructions, account, model and effort, and, for a start a
// workflow transition triggers, the rendered prompt that is the agent's task
// and whether to leave the item's status alone.
type StartAgentInput struct {
	SourceRepositoryID *uuid.UUID
	// AllowHomeRepo lets an item linked to no repository, or to several, run
	// in the project's home repository. Set it only on a path whose caller
	// agreed to that: the hand-start dialog, or an action with its switch on.
	AllowHomeRepo bool
	Instructions  string
	// Account is loom's name for the account the session runs on, chosen in
	// the Start dialog; "" leaves it to the workspace's default. Workflow
	// starts never set it.
	Account string
	// Model and Effort are loom's values for the session's --model and
	// --effort, chosen in the Start dialog and stored on the row; "" leaves
	// each to the workspace's setting. Workflow starts never set them.
	Model  string
	Effort string
	// Agent is the key of the session agent to run as (the hand start's), and
	// AgentID its id (an action's or a queued start's); "" and nil run as no
	// agent. Callers set at most one; AgentID wins when both are set. The
	// agent is resolved when the session starts, and its model, effort and
	// account are the defaults of the ones above.
	Agent   string
	AgentID *uuid.UUID
	// TransitionPrompt is the agent's task, rendered by the caller. It is
	// trimmed and capped at agentMaxTransitionPrompt bytes.
	TransitionPrompt string
	// PostOutput says Weaver posts the agent's reply as a comment, so the
	// prompt tells the agent not to. It applies only with a TransitionPrompt.
	PostOutput bool
	// Env names the variables to give the session; it takes effect only with
	// EnvPicked. Without EnvPicked the session gets the repository's defaults.
	Env       []string
	EnvPicked bool
	// QueuedStartID marks a start a queued start triggers (a workflow start):
	// it is stored on the row, and a create loom gives no clear answer to then
	// keeps the row and key for the queued start to confirm. nil for a hand
	// start, which undoes such a create.
	QueuedStartID *uuid.UUID
	// ContinueBranch starts the session on the item's newest branch in the
	// picked repository instead of a new one, unless that branch's pull
	// request was merged or closed, or the mirror lacks it, and moves the
	// branch's open pull request to the new session. Hand starts never set it.
	ContinueBranch bool
}

// Start starts a loom session for the work item. It records the row first,
// so the active-session index refuses a concurrent start, then mints the
// agent's key and stores its ID, then asks loom to create the session. Any
// failure undoes what came before it, on a context its caller's cancellation
// does not reach, so a start cut short by a deadline leaves nothing behind.
// Requires project owner/admin/member, and the caller must be the item's
// assignee, whatever their role. Start leaves the item's status as it is:
// moving it is the person's call, never the start's.
// in.TransitionPrompt, when set, is added to the agent's prompt as its task.
// A create that never connected undoes the start and returns errStartNotSent; a
// create loom gave no clear answer to returns errStartUnconfirmed and keeps the
// row and key when in.QueuedStartID is set, and undoes the start when not.
func (s *AgentSessionService) Start(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput) (*model.LoomSession, error) {
	row, err := s.start(ctx, info, projectKey, itemNumber, in, startTrigger(in, false))
	if err != nil {
		return row, err
	}
	s.attachAgents(ctx, row)
	return row, nil
}

// start is Start for a start of the given trigger (a model.ServerLogTrigger…
// value), which says in the server log what asked for it. It records one
// session.start entry at each return: the item once it is known, and the
// session once its row is stored, whether the start then keeps it or undoes it.
func (s *AgentSessionService) start(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput, trigger string) (row *model.LoomSession, err error) {
	var item *model.WorkItem
	var stored *uuid.UUID
	defer func() {
		e := actorFromInfo(actionEntry("session.start", trigger), info)
		if item != nil {
			e.WorkItemID = uuidRef(item.ID)
		}
		e.SessionID = stored
		s.record(ctx, withOutcome(e, err))
	}()

	project, item, err := s.startTarget(ctx, info, projectKey, itemNumber)
	if err != nil {
		return nil, err
	}
	plan, err := s.planStartFor(ctx, info, project, item, in)
	if err != nil {
		return nil, err
	}
	sess := plan.row
	if err := s.sessions.Create(ctx, sess); err != nil {
		if errors.Is(err, model.ErrConflict) {
			return nil, errAgentSessionActive()
		}
		return nil, fmt.Errorf("recording agent session: %w", err)
	}
	stored = uuidRef(sess.ID)

	key, secret, err := s.mintAgentKey(ctx, plan)
	if err != nil {
		s.undoStart(ctx, sess, nil, nil)
		return nil, err
	}
	if err := s.sessions.SetAPIKey(ctx, sess.ID, key.ID); err != nil {
		s.undoStart(ctx, sess, &key.ID, nil)
		return nil, fmt.Errorf("recording the agent key: %w", err)
	}
	sess.APIKeyID = &key.ID

	loomID, err := s.createInLoom(ctx, plan, sess, secret)
	if err != nil {
		switch {
		case errors.Is(err, loom.ErrNotSent):
			// No connection was opened, so loom has nothing: undo and say so.
			s.undoStart(ctx, sess, &key.ID, nil)
			return nil, fmt.Errorf("%w: %w", errStartNotSent, loomError(err))
		case errors.Is(err, loom.ErrUnreachable) && in.QueuedStartID != nil:
			// The request may have reached loom: keep the row and key, so the
			// queued start can find the session it may have made.
			return nil, fmt.Errorf("%w: %w", errStartUnconfirmed, loomError(err))
		}
		s.undoStart(ctx, sess, &key.ID, nil)
		return nil, loomError(err)
	}
	if err := s.sessions.SetLoomSessionID(ctx, sess.ID, loomID); err != nil {
		s.undoStart(ctx, sess, &key.ID, &loomID)
		return nil, fmt.Errorf("recording the loom session id: %w", err)
	}
	sess.LoomSessionID = &loomID
	s.takePullRequest(ctx, sess, plan.continued)
	return sess, nil
}

// startPlan is what a start's checks resolve: the row to record (not yet
// recorded) and what the create sends loom besides the row's workspace and
// title. continued is the earlier branch a ContinueBranch start sends loom,
// nil for a new branch. agent is the session agent the start runs as, nil for
// a plain session; permissionMode is its permission mode ("" leaves it to the
// workspace) and toolSet the tool set of the session's MCP server: the
// agent's, else assistant.ToolSetAgent.
type startPlan struct {
	item           *model.WorkItem
	row            *model.LoomSession
	prompt         string
	account        string
	model          string
	effort         string
	agent          *ResolvedAgent
	permissionMode string
	toolSet        string
	botID          uuid.UUID
	displayID      string
	slug           string
	continued      *continuedBranch
}

// startTarget resolves the project and item a start is for, checking that loom
// is configured and the caller may start sessions there.
func (s *AgentSessionService) startTarget(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*model.Project, *model.WorkItem, error) {
	if !s.Enabled() {
		return nil, nil, errLoomNotConfigured()
	}
	return s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles)
}

// planStart makes Start's checks and renders the agent's prompt; a failed
// check returns its keyed error. It writes nothing.
func (s *AgentSessionService) planStart(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput) (*startPlan, error) {
	project, item, err := s.startTarget(ctx, info, projectKey, itemNumber)
	if err != nil {
		return nil, err
	}
	return s.planStartFor(ctx, info, project, item, in)
}

// planStartFor is planStart for the project and item startTarget resolved.
func (s *AgentSessionService) planStartFor(ctx context.Context, info *model.AuthInfo, project *model.Project, item *model.WorkItem, in StartAgentInput) (*startPlan, error) {
	// An agent user starts no session, plain or not: a hands-on session is a
	// person's.
	if err := agentCallerNotAllowed(info); err != nil {
		return nil, err
	}
	// The agent bot may start a session (on an item it assigned itself) but
	// never choose its variables: it gets the repository's defaults, so a
	// prompt-injected session can't hand a sibling a variable nobody picked.
	isBot := s.agentUserEmail != "" && strings.EqualFold(info.Email, s.agentUserEmail)
	if in.EnvPicked && isBot {
		return nil, errAgentEnvAgentRefused()
	}
	// Nor may it name an agent: a session could then start another under a
	// looser permission mode than its own.
	if isBot && (in.AgentID != nil || strings.TrimSpace(in.Agent) != "") {
		return nil, errAgentSessionAgentRefused()
	}
	if item.AssigneeID == nil || *item.AssigneeID != info.UserID {
		return nil, errAgentNotAssignee()
	}
	instructions := strings.TrimSpace(in.Instructions)
	if len(instructions) > agentMaxInstructions {
		return nil, errAgentInstructionsTooLong()
	}
	transitionPrompt := strings.TrimSpace(in.TransitionPrompt)
	if len(transitionPrompt) > agentMaxTransitionPrompt {
		return nil, errAgentTransitionPromptTooLong()
	}
	launchModel, launchEffort := strings.TrimSpace(in.Model), strings.TrimSpace(in.Effort)
	if len(launchModel) > agentMaxLaunchOption || len(launchEffort) > agentMaxLaunchOption {
		return nil, errAgentLaunchOptionTooLong()
	}
	agent, err := s.resolveStartAgent(ctx, in)
	if err != nil {
		return nil, err
	}
	// The agent's instructions travel in the prompt beside the task, so the two
	// share the transition prompt's cap.
	if agent != nil && len(agent.Text)+len(transitionPrompt) > agentMaxTransitionPrompt {
		return nil, errAgentSessionAgentTooLarge()
	}
	launchAccount, permissionMode, toolSet := strings.TrimSpace(in.Account), "", assistant.ToolSetAgent
	if agent != nil {
		launchAccount = firstNonEmpty(launchAccount, deref(agent.Account))
		launchModel = firstNonEmpty(launchModel, deref(agent.Model))
		launchEffort = firstNonEmpty(launchEffort, deref(agent.Effort))
		permissionMode = deref(agent.PermissionMode)
		toolSet = firstNonEmpty(agent.ToolSet, toolSet)
	}
	picked, err := s.pickRepo(ctx, project, item, in.SourceRepositoryID, in.AllowHomeRepo)
	if err != nil {
		return nil, err
	}
	repo := &picked.Repo
	var continued *continuedBranch
	if in.ContinueBranch {
		if continued, err = s.continueBranch(ctx, item.ID, repo.ID); err != nil {
			return nil, err
		}
	}
	options, err := s.envOptions(ctx, project, repo)
	if err != nil {
		return nil, err
	}
	envNames, err := resolveAgentEnvPicks(options, in.Env, in.EnvPicked)
	if err != nil {
		return nil, err
	}
	bot, err := s.agentUser(ctx, project.ID)
	if err != nil {
		return nil, err
	}
	slug, err := s.namespaceSlug(ctx, project.ID)
	if err != nil {
		return nil, err
	}

	displayID := fmt.Sprintf("%s-%d", project.Key, item.ItemNumber)
	repoName := agentRepoName(repo)
	data := agentPromptData{
		DisplayID:        displayID,
		Title:            item.Title,
		Type:             item.Type,
		ItemURL:          weburl.WorkItem(s.baseURL, slug, project.Key, item.ItemNumber),
		RepoName:         repoName,
		Instructions:     instructions,
		TransitionPrompt: transitionPrompt,
		PostOutput:       in.PostOutput && transitionPrompt != "",
		HomeRepo:         picked.Home,
	}
	if agent != nil {
		// Where the agent's instructions travel: in the first prompt, as a
		// section of their own.
		data.Agent = &agentPromptAgent{Name: agent.Name, Instructions: agent.Text}
	}
	for i := range picked.Linked {
		l := agentPromptRepo{Name: agentRepoName(&picked.Linked[i])}
		if b := picked.Linked[i].DefaultBranch; b != nil {
			l.DefaultBranch = *b
		}
		data.LinkedRepos = append(data.LinkedRepos, l)
	}
	if continued != nil {
		data.ContinueBranch = continued.Branch
		if pr := continued.PullRequest; pr != nil {
			data.PullRequestRef = fmt.Sprintf("%s!%d", pr.RepositoryName, pr.Number)
			data.PullRequestURL = weburl.PullRequest(s.baseURL, slug, project.Key, pr.RepositoryID, pr.Number)
		}
	}
	data.SymbolRepos, data.SymbolWorktree = agentSymbolRepos(repo, picked.Linked)
	data.EnvList, data.EnvMore = agentEnvPromptList(envNames)
	if repo.DefaultBranch != nil {
		data.DefaultBranch = *repo.DefaultBranch
	}
	if item.Description != nil {
		data.Description = strings.TrimSpace(*item.Description)
	}
	for _, l := range item.LabelDetails {
		data.Labels = append(data.Labels, agentPromptLabel{
			Name:        neutralizeDataTags(oneLine(l.QualifiedName())),
			Description: neutralizeDataTags(oneLine(l.Description)),
		})
	}
	if s.findings != nil {
		findings, err := s.findings.OpenFindings(ctx, item.ID)
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("reading item findings for the agent prompt")
		} else {
			data.Findings = agentPromptFindingLines(findings)
		}
	}
	if s.workflows != nil {
		wf, err := s.workflows.For(ctx, project, item.Type)
		switch {
		case errors.Is(err, model.ErrNotFound):
			// The item has no workflow: no status section.
		case err != nil:
			log.Ctx(ctx).Warn().Err(err).Msg("reading the item's workflow for the agent prompt")
		default:
			data.Status = agentPromptStatusFor(wf, item.Status)
		}
	}
	prompt, err := renderAgentPrompt(data)
	if err != nil {
		return nil, err
	}

	return &startPlan{
		item: item,
		row: &model.LoomSession{
			ID:                 uuid.New(),
			WorkItemID:         item.ID,
			SourceRepositoryID: &repo.ID,
			LoomWorkspace:      *repo.LoomWorkspace,
			Title:              agentSessionTitle(displayID, item.Title),
			Model:              optionalString(launchModel),
			Effort:             optionalString(launchEffort),
			EnvNames:           envNames,
			StartedBy:          &info.UserID,
			Status:             model.LoomSessionStarting,
			QueuedStartID:      in.QueuedStartID,
			AgentID:            agentID(agent),
		},
		prompt:         prompt,
		account:        launchAccount,
		model:          launchModel,
		effort:         launchEffort,
		agent:          agent,
		permissionMode: permissionMode,
		toolSet:        toolSet,
		botID:          bot.ID,
		displayID:      displayID,
		slug:           slug,
		continued:      continued,
	}, nil
}

// resolveStartAgent resolves the session agent in names, nil when it names
// none. An agent that is gone, of another place, whose tool set is not a
// session tool set, or that is looked up with no agent service wired is
// agent_session_agent_unknown; a failed lookup is returned as such.
func (s *AgentSessionService) resolveStartAgent(ctx context.Context, in StartAgentInput) (*ResolvedAgent, error) {
	key := strings.TrimSpace(in.Agent)
	if in.AgentID == nil && key == "" {
		return nil, nil
	}
	named := key
	if in.AgentID != nil {
		named = in.AgentID.String()
	}
	if s.agents == nil {
		return nil, errAgentSessionAgentUnknown(named)
	}
	var (
		agent *ResolvedAgent
		err   error
	)
	if in.AgentID != nil {
		agent, err = s.agents.ResolveByID(ctx, *in.AgentID)
	} else {
		agent, err = s.agents.ResolveByKey(ctx, key)
	}
	switch {
	case isAgentGone(err), isToolSetUnknown(err):
		return nil, errAgentSessionAgentUnknown(named)
	case err != nil:
		return nil, fmt.Errorf("resolving the session agent %q: %w", named, err)
	}
	return agent, nil
}

// agentID is the agent's id, nil for no agent.
func agentID(a *ResolvedAgent) *uuid.UUID {
	if a == nil {
		return nil
	}
	id := a.ID
	return &id
}

// firstNonEmpty is the first of values that is not "", or "".
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// mintAgentKey mints the agent bot's key for a session of plan's item.
func (s *AgentSessionService) mintAgentKey(ctx context.Context, plan *startPlan) (*model.APIKey, string, error) {
	expires := s.now().UTC().Add(agentKeyLifetime)
	key, secret, err := s.keyMinter.CreateAPIKey(ctx, plan.botID, "loom "+plan.displayID,
		[]string{model.PermissionRead, model.PermissionWrite}, &expires)
	if err != nil {
		return nil, "", fmt.Errorf("minting the agent key: %w", err)
	}
	return key, secret, nil
}

// createInLoom asks loom to create the session in row's workspace under row's
// title, with plan's prompt and launch options and the agent key's secret, on
// plan's continued branch when it has one. It returns loom's error unmapped:
// a refused branch fails the start, never falling back to a new branch.
func (s *AgentSessionService) createInLoom(ctx context.Context, plan *startPlan, row *model.LoomSession, secret string) (int64, error) {
	var branch string
	if plan.continued != nil {
		branch = plan.continued.Branch
	}
	return s.loom.Create(ctx, loom.CreateRequest{
		Workspace: row.LoomWorkspace,
		Title:     row.Title,
		Prompt:    plan.prompt,
		Account:   plan.account,
		Model:     plan.model,
		Effort:    plan.effort,
		Branch:    branch,
		// The agent's mode; "" leaves it to the workspace.
		PermissionMode: plan.permissionMode,
		MCPServers: map[string]loom.MCPServer{"weaver": {
			Command: s.agentMCPCommand,
			Env: map[string]string{
				"WEAVER_URL":       s.agentWeaverURL,
				"WEAVER_API_KEY":   secret,
				"WEAVER_NAMESPACE": plan.slug, // breaks a tie when a bare key exists in two namespaces
				"WEAVER_TOOLSET":   plan.toolSet,
				"WEAVER_ENV_FILE":  ".env", // the MCP server writes the session's variables there at startup
			},
		}},
	})
}

// LaunchOptions returns what the Start dialog offers for a hand start of the
// item. The repository is the one that start would run in (repoID, optional,
// as for Start, with the home repository allowed), and it is returned too.
// From loom come the accounts, default account and plan usage of that
// repository's workspace, for the account picker. Env lists the variables in
// reach of a session there: the effective list (a repository's variable over
// a project's over a namespace's of one name), each marked Default when the
// session gets it without a pick.
//
// Requires project owner/admin/member; unlike Start, the caller need not be
// the assignee, since reading the options starts nothing.
func (s *AgentSessionService) LaunchOptions(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, repoID *uuid.UUID) (*AgentLaunchOptions, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	project, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	picked, err := s.pickRepo(ctx, project, item, repoID, true)
	if err != nil {
		return nil, err
	}
	repo := &picked.Repo
	env, err := s.envOptions(ctx, project, repo)
	if err != nil {
		return nil, err
	}
	opts, err := s.loom.LaunchDefaults(ctx, *repo.LoomWorkspace)
	if err != nil {
		if errors.Is(err, loom.ErrNotFound) {
			return nil, errLoomLaunchDefaultsUnsupported()
		}
		return nil, loomError(err)
	}
	agents := []ResolvedAgent{}
	if s.agents != nil {
		// A failed read leaves the dialog without "Run as", not without a start.
		if listed, lerr := s.agents.ListResolved(ctx); lerr != nil {
			log.Ctx(ctx).Warn().Err(lerr).Msg("listing the session agents for the launch options")
		} else {
			agents = listed
		}
	}
	return &AgentLaunchOptions{LaunchDefaults: opts, Env: env, Agents: agents, Repo: picked.Repo, HomeRepo: picked.Home}, nil
}

// AgentAccounts is every loom account's plan usage, for the Agents pages'
// account bar.
type AgentAccounts struct {
	Accounts         []loom.AccountUsage
	UsageStaleAfterS int
}

// AccountUsage returns loom's plan usage for every account, read from
// /launch-defaults with the workspace of a repository in a project of scope
// where the caller may start agents (a write role, agentWriteRoles, or a
// system admin). Refuses (ErrForbidden) a missing or system-key caller, and a
// caller with no such project that has a repository with a loom workspace.
// A caller with no such project is refused whether or not loom is on; with
// loom off, one who has it gets no accounts, and nothing is asked.
func (s *AgentSessionService) AccountUsage(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope) (AgentAccounts, error) {
	if info == nil || info.IsSystemKey() || scope == nil {
		return AgentAccounts{}, model.ErrForbidden
	}
	var starters []uuid.UUID
	for _, p := range scope.Projects {
		if info.GlobalRole == model.RoleAdmin || hasRole(p.Role, agentWriteRoles) {
			starters = append(starters, p.ProjectID)
		}
	}
	if len(starters) == 0 {
		return AgentAccounts{}, model.ErrForbidden
	}
	if !s.Enabled() || s.workspaces == nil {
		return AgentAccounts{Accounts: []loom.AccountUsage{}}, nil
	}
	workspace, err := s.workspaces.LoomWorkspaceForProjects(ctx, starters)
	if err != nil {
		return AgentAccounts{}, fmt.Errorf("finding a loom workspace for the account usage: %w", err)
	}
	if workspace == "" {
		return AgentAccounts{}, model.ErrForbidden
	}
	defaults, err := s.loom.LaunchDefaults(ctx, workspace)
	if err != nil {
		if errors.Is(err, loom.ErrNotFound) {
			return AgentAccounts{}, errLoomLaunchDefaultsUnsupported()
		}
		return AgentAccounts{}, loomError(err)
	}
	accounts := defaults.Usage
	if accounts == nil {
		accounts = []loom.AccountUsage{}
	}
	return AgentAccounts{Accounts: accounts, UsageStaleAfterS: defaults.UsageStaleAfterS}, nil
}

// envOptions lists the variables in reach of a session in repo: none when no
// environment service is wired. The result is never nil.
func (s *AgentSessionService) envOptions(ctx context.Context, project *model.Project, repo *model.SourceRepo) ([]AgentEnvOption, error) {
	if s.env == nil {
		return []AgentEnvOption{}, nil
	}
	options, err := s.env.Options(ctx, project.NamespaceID, project.ID, repo.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the agent environment: %w", err)
	}
	return options, nil
}

// optionalString is s as a pointer, nil when s is empty.
func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// resolvedRepo is the repository a session runs in. Home says it is the
// project's home repository, which stood in because the item has no linked
// repository or several; Linked is the item's linked repositories, in
// ListByWorkItem's order, and is set only then.
type resolvedRepo struct {
	Repo   model.SourceRepo
	Home   bool
	Linked []model.SourceRepo
}

// agentRepoName is a repository's full name when it has one, else its name.
func agentRepoName(r *model.SourceRepo) string {
	if r.FullName != nil && *r.FullName != "" {
		return *r.FullName
	}
	return r.Name
}

// pickRepo returns the repository to run in, which must have a loom workspace.
// An item linked to exactly one repository runs there, and id, when set, must
// be it. An item linked to none, or to more than one, is refused (a session
// works in one repository, so such an item is split into one item per
// repository first), unless allowHome is set and the project has a home
// repository: the session then runs there, and id, when set, must be it.
func (s *AgentSessionService) pickRepo(ctx context.Context, project *model.Project, item *model.WorkItem, id *uuid.UUID, allowHome bool) (*resolvedRepo, error) {
	links, err := s.repoLinks.ListByWorkItem(ctx, item.ID, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing work item repositories: %w", err)
	}
	if len(links) == 1 {
		repo := links[0].SourceRepo
		if id != nil && repo.ID != *id {
			return nil, errAgentRepoNotLinked()
		}
		if repo.LoomWorkspace == nil || *repo.LoomWorkspace == "" {
			return nil, errAgentRepoNoWorkspace()
		}
		return &resolvedRepo{Repo: repo}, nil
	}
	refusal := errAgentRepoNotLinked()
	if len(links) > 1 {
		refusal = errAgentMultipleRepos(len(links))
	}
	if !allowHome || s.homeRepos == nil {
		return nil, refusal
	}
	home, err := s.homeRepos.HomeRepo(ctx, project.ID)
	if errors.Is(err, model.ErrNotFound) {
		return nil, refusal
	}
	if err != nil {
		return nil, fmt.Errorf("getting the project's home repository: %w", err)
	}
	if id != nil && home.ID != *id {
		return nil, errAgentRepoNotHome()
	}
	if home.LoomWorkspace == nil || *home.LoomWorkspace == "" {
		return nil, errAgentRepoNoWorkspace()
	}
	out := &resolvedRepo{Repo: *home, Home: true}
	for i := range links {
		out.Linked = append(out.Linked, links[i].SourceRepo)
	}
	return out, nil
}

// agentSymbolRepos names the session's repository and then the linked ones whose
// code intelligence switch is on, each once, and says whether the session's own
// repository is among them. The worktree holds only the session's repository, so
// the linked ones are read through Weaver alone.
func agentSymbolRepos(repo *model.SourceRepo, linked []model.SourceRepo) (names []string, worktree bool) {
	seen := map[string]bool{}
	add := func(r *model.SourceRepo) bool {
		name := agentRepoName(r)
		if !r.CodeIntelligence || seen[name] {
			return false
		}
		seen[name] = true
		names = append(names, name)
		return true
	}
	worktree = add(repo)
	for i := range linked {
		add(&linked[i])
	}
	return names, worktree
}

// agentUser returns the bot user, which must exist, be active and be an
// owner, admin or member of the project.
func (s *AgentSessionService) agentUser(ctx context.Context, projectID uuid.UUID) (*model.User, error) {
	return resolveAgentUser(ctx, s.users, s.members, s.agentUserEmail, projectID)
}

// resolveAgentUser returns the user with the given email, which must exist,
// be active and be an owner, admin or member of the project. It is the bot
// both the agent sessions and the transition output comments act as.
func resolveAgentUser(ctx context.Context, users AgentUsers, members AgentProjectMembers, email string, projectID uuid.UUID) (*model.User, error) {
	u, err := users.GetByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAgentUserMissing()
		}
		return nil, fmt.Errorf("looking up the agent user: %w", err)
	}
	if !u.IsActive {
		return nil, errAgentUserMissing()
	}
	m, err := members.GetByProjectAndUser(ctx, projectID, u.ID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAgentUserNotMember()
		}
		return nil, fmt.Errorf("checking the agent user's membership: %w", err)
	}
	if !hasRole(m.Role, agentWriteRoles) {
		return nil, errAgentUserNotMember()
	}
	return u, nil
}

func (s *AgentSessionService) namespaceSlug(ctx context.Context, projectID uuid.UUID) (string, error) {
	infos, err := s.projectNamespaces.ResolveNamespacesByIDs(ctx, []uuid.UUID{projectID})
	if err != nil {
		return "", fmt.Errorf("resolving the project's namespace: %w", err)
	}
	if e, ok := infos[projectID]; ok && e.NamespaceSlug != "" {
		return e.NamespaceSlug, nil
	}
	return model.DefaultNamespaceSlug, nil
}

// undoStart undoes a failed start: it kills loomID's session, when set, then
// discards the row and keyID. It runs on a context detached from ctx's
// cancellation, with a timeout of its own, because a start fails most often
// when ctx is already done, and a cancelled context would leave the session,
// the key and the row behind. The detached context keeps ctx's logger.
func (s *AgentSessionService) undoStart(ctx context.Context, row *model.LoomSession, keyID *uuid.UUID, loomID *int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentCleanupTimeout)
	defer cancel()
	if loomID != nil {
		if err := s.loom.Kill(ctx, *loomID); err != nil {
			log.Ctx(ctx).Error().Err(err).Int64("loom_session_id", *loomID).Msg("killing an orphaned loom session")
		}
	}
	s.discard(ctx, row, keyID)
}

// discard undoes a start: it revokes keyID, when set, and deletes the row.
func (s *AgentSessionService) discard(ctx context.Context, row *model.LoomSession, keyID *uuid.UUID) {
	if keyID != nil {
		s.revoke(ctx, *keyID)
	}
	if err := s.sessions.Delete(ctx, row.ID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("deleting an abandoned agent session")
	}
}

// errStartNotSent and errStartUnconfirmed classify a failed Start for a queued
// start: the create never connected to loom (everything is undone), or loom
// gave no clear answer (the row and key are kept). Each is joined to the keyed
// loom error, so model.ErrorKey still answers loom_unreachable.
var (
	errStartNotSent     = errors.New("the start never reached loom")
	errStartUnconfirmed = errors.New("loom gave no clear answer to the start")
)

func isStartNotSent(err error) bool     { return errors.Is(err, errStartNotSent) }
func isStartUnconfirmed(err error) bool { return errors.Is(err, errStartUnconfirmed) }

// revokeKeys revokes the row's key and every key minted for a start that has
// not been confirmed. Call it before ending the row: ending empties
// PendingKeyIDs.
func (s *AgentSessionService) revokeKeys(ctx context.Context, row *model.LoomSession) {
	if row.APIKeyID != nil {
		s.revoke(ctx, *row.APIKeyID)
	}
	for _, id := range row.PendingKeyIDs {
		s.revoke(ctx, id)
	}
}

func (s *AgentSessionService) revoke(ctx context.Context, keyID uuid.UUID) {
	if err := s.keyRevoker.DeleteByID(ctx, keyID); err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("api_key_id", keyID.String()).Msg("revoking an agent key")
	}
}

// --- relay ---

// AgentSessionView is a work item's agent session: Weaver's row and, for an
// active session, loom's Session object unchanged. LoomError is an error key
// when loom could not be read; the row then holds the last known state.
type AgentSessionView struct {
	// Session is nil only when the item has no session row and a queued start
	// to show.
	Session   *model.LoomSession
	Loom      json.RawMessage
	LoomError string
	// QueuedStart is the start the Agent tab shows beside the session, or in
	// its place: one waiting to begin, retrying or confirming, or the one that
	// failed since; see queuedStartFor. Nil otherwise.
	QueuedStart *model.AgentQueuedStart
	// QueuedWaitingFor is what QueuedStart waits on (queuedWaitingFor); empty
	// for a failed one.
	QueuedWaitingFor string
	// PullRequest is the session's pull request: its open one, else its newest.
	// Nil when it has none or it could not be read.
	PullRequest *model.PullRequest
}

// attachAgents sets each row's Agent to the agent its AgentID names, with one
// lookup for the rows' distinct ids and none when no row has one. A row whose
// agent is gone from the table, a service without agents and a failed lookup
// all leave Agent nil: the failure is logged, and a response never fails for a
// name.
func (s *AgentSessionService) attachAgents(ctx context.Context, rows ...*model.LoomSession) {
	if s.agents == nil {
		return
	}
	var ids []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, row := range rows {
		if row == nil || row.AgentID == nil || seen[*row.AgentID] {
			continue
		}
		seen[*row.AgentID] = true
		ids = append(ids, *row.AgentID)
	}
	if len(ids) == 0 {
		return
	}
	refs, err := s.agents.Refs(ctx, ids)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("reading the names of the agents sessions ran as")
		return
	}
	for _, row := range rows {
		if row == nil || row.AgentID == nil {
			continue
		}
		if ref, ok := refs[*row.AgentID]; ok {
			row.Agent = &ref
		}
	}
}

// attachActiveAgents is attachAgents for a list of active rows.
func (s *AgentSessionService) attachActiveAgents(ctx context.Context, rows []model.ActiveLoomSession) {
	ptrs := make([]*model.LoomSession, len(rows))
	for i := range rows {
		ptrs[i] = &rows[i].LoomSession
	}
	s.attachAgents(ctx, ptrs...)
}

// completeView names the view's session's agent and fills its pull request:
// the last step of every view an agent session route answers with.
func (s *AgentSessionService) completeView(ctx context.Context, view *AgentSessionView) *AgentSessionView {
	if view.Session != nil {
		s.attachAgents(ctx, view.Session)
	}
	return s.withPullRequest(ctx, view)
}

// withPullRequest fills view.PullRequest from the view's session and returns
// view. A view with no session, or a service without the dependency, is left
// as it is, and so is one whose read failed: the view then shows no pull
// request rather than fail the route.
func (s *AgentSessionService) withPullRequest(ctx context.Context, view *AgentSessionView) *AgentSessionView {
	if view.Session == nil || s.pullRequests == nil {
		return view
	}
	pr, err := s.pullRequests.LatestForSession(ctx, view.Session.ID)
	switch {
	case err == nil:
		view.PullRequest = pr
	case !errors.Is(err, model.ErrNotFound):
		log.Ctx(ctx).Warn().Err(err).Str("session_id", view.Session.ID.String()).Msg("reading an agent session's pull request")
	}
	return view
}

// Get returns the item's active session, else its latest ended one, reading
// an active session's state from loom and storing it. A session loom no
// longer has is ended. An item with no session but a queued start to show
// returns a view with a nil Session. Requires project owner/admin/member/viewer.
func (s *AgentSessionService) Get(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentSessionView, error) {
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	row, err := s.sessions.LatestForItem(ctx, item.ID)
	if errors.Is(err, model.ErrNotFound) {
		row, err = nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading the item's agent session: %w", err)
	}
	view := &AgentSessionView{Session: row, QueuedStart: s.queuedStartFor(ctx, item, row)}
	if view.QueuedStart != nil {
		view.QueuedWaitingFor = s.queuedWaitingFor(view.QueuedStart, row)
	}
	if row == nil {
		if view.QueuedStart == nil {
			return nil, errAgentSessionNotFound()
		}
		return s.completeView(ctx, view), nil
	}
	if row.EndedAt != nil || row.LoomSessionID == nil {
		return s.completeView(ctx, view), nil
	}
	if !s.Enabled() {
		view.LoomError = "loom_not_configured"
		return s.completeView(ctx, view), nil
	}
	raw, st, err := s.loom.Session(ctx, *row.LoomSessionID)
	switch {
	case err == nil:
		s.applyState(ctx, row, st)
		view.Loom = raw
	case errors.Is(err, loom.ErrNotFound):
		if err := s.endGone(ctx, row); err != nil {
			return nil, err
		}
	default:
		view.LoomError = syncErrorKey(err)
		log.Ctx(ctx).Warn().Err(err).Int64("loom_session_id", *row.LoomSessionID).Msg("reading a loom session")
	}
	return s.completeView(ctx, view), nil
}

// queuedStartFor is the item's queued start as the Agent tab shows it; latest
// is the item's latest session, nil when it has none.
//
// A queued or starting one shows when the item has no session, or the latest
// session is the one it waits on (AfterSessionID) or its own marked row, or it
// waits on no session and the latest one was not created after it. Any other
// latest session means a hand Start or a later move superseded it, and the
// worker drops the row on its next run.
//
// A failed one shows only while it still explains the item: the item is still
// in the status the move put it in, and either has no session or the start
// failed after the latest session began (a newer start or a move away hides
// it).
//
// A failed lookup is logged and shows nothing: the session still shows.
func (s *AgentSessionService) queuedStartFor(ctx context.Context, item *model.WorkItem, latest *model.LoomSession) *model.AgentQueuedStart {
	if s.queuedStarts == nil {
		return nil
	}
	q, err := s.queuedStarts.GetForItem(ctx, item.ID)
	if err != nil {
		if !errors.Is(err, model.ErrNotFound) {
			log.Ctx(ctx).Error().Err(err).Str("work_item_id", item.ID.String()).Msg("reading the item's queued agent session start")
		}
		return nil
	}
	if q.State == model.AgentQueuedStartFailed {
		if item.Status != q.ToStatus {
			return nil
		}
		if latest != nil && (q.FailedAt == nil || !q.FailedAt.After(latest.CreatedAt)) {
			return nil
		}
		return q
	}
	switch {
	case latest == nil:
	case q.AfterSessionID != nil && *q.AfterSessionID == latest.ID:
	case ownsQueuedStart(q, latest):
	case q.AfterSessionID == nil && !latest.CreatedAt.After(q.CreatedAt):
	default:
		return nil
	}
	return q
}

// ownsQueuedStart reports whether the session row is the one q's start created.
func ownsQueuedStart(q *model.AgentQueuedStart, row *model.LoomSession) bool {
	return row != nil && row.QueuedStartID != nil && *row.QueuedStartID == q.ID
}

// Values of AgentSessionView.QueuedWaitingFor.
const (
	queuedWaitingForConfirm = "confirm" // its own session's create is unclear and being looked up
	queuedWaitingForLoom    = "loom"    // loom's answer: the next try is due, or backing off after a failure
	queuedWaitingForReady   = "ready"   // the session it waits on to be ready
	queuedWaitingForClosed  = "closed"  // the session it waits on to close
)

// queuedWaitingFor is what a queued or starting start waits on. A failed start
// waits on nothing (empty). A start whose try is under way (starting) is not
// waiting on loom, so it is never confirm or loom: it is ready when it waits
// on a ready session, else closed, which the web reads as "starting". A queued
// start, first match: its own marked row with no loom ID is a start to
// confirm; a next try in the future is loom's backoff; else the session it
// waits on (to be ready, or to close); else loom.
func (s *AgentSessionService) queuedWaitingFor(q *model.AgentQueuedStart, latest *model.LoomSession) string {
	switch {
	case q.State == model.AgentQueuedStartFailed:
		return ""
	case q.State == model.AgentQueuedStartStarting:
		if q.AfterSessionID != nil && q.WaitFor == model.AgentQueuedStartWaitReady {
			return queuedWaitingForReady
		}
		return queuedWaitingForClosed
	case ownsQueuedStart(q, latest) && latest.LoomSessionID == nil:
		return queuedWaitingForConfirm
	case q.NextAttemptAt != nil && q.NextAttemptAt.After(s.now()):
		return queuedWaitingForLoom
	case q.AfterSessionID != nil && q.WaitFor == model.AgentQueuedStartWaitReady:
		return queuedWaitingForReady
	case q.AfterSessionID != nil:
		return queuedWaitingForClosed
	default:
		return queuedWaitingForLoom
	}
}

// ListForProject returns each of the project's work items' latest session,
// as Get picks it, from the rows the sync task keeps fresh; it never calls
// loom. Requires project owner/admin/member/viewer.
func (s *AgentSessionService) ListForProject(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.LoomSession, error) {
	project, err := s.projectFor(ctx, info, projectKey, agentReadRoles)
	if err != nil {
		return nil, err
	}
	rows, err := s.sessions.LatestForProject(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the project's agent sessions: %w", err)
	}
	ptrs := make([]*model.LoomSession, len(rows))
	for i := range rows {
		ptrs[i] = &rows[i]
	}
	s.attachAgents(ctx, ptrs...)
	return rows, nil
}

// ListActiveForProject returns the project's active sessions, newest first,
// with their work item's number and title and their repository's names, from
// the rows the sync task keeps fresh; it never calls loom. Requires project
// owner/admin/member/viewer.
func (s *AgentSessionService) ListActiveForProject(ctx context.Context, info *model.AuthInfo, projectKey string) ([]model.ActiveLoomSession, error) {
	project, err := s.projectFor(ctx, info, projectKey, agentReadRoles)
	if err != nil {
		return nil, err
	}
	rows, err := s.sessions.ActiveForProject(ctx, project.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the project's active agent sessions: %w", err)
	}
	s.attachActiveAgents(ctx, rows)
	return rows, nil
}

// ListActiveAcross returns one keyset page of the active sessions on items in
// the projects of scope, newest first, from the rows the sync task keeps
// fresh; it never calls loom. The scope (from ProjectService.ResolveScope) is
// the authorization. With the loom integration off there are no sessions and
// the repository is not asked.
func (s *AgentSessionService) ListActiveAcross(ctx context.Context, scope *model.ProjectScope, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	ids := scope.IDs()
	if !s.Enabled() || len(ids) == 0 {
		return []model.ActiveLoomSession{}, false, nil
	}
	rows, hasMore, err := s.sessions.ActiveAcross(ctx, ids, cursor, limit)
	if err != nil {
		return nil, false, fmt.Errorf("listing active agent sessions across projects: %w", err)
	}
	s.attachActiveAgents(ctx, rows)
	return rows, hasMore, nil
}

// ListLatestAcross is ListActiveAcross for each item's latest session, ended
// ones included (the one LatestForItem picks): one keyset page, newest first,
// gated by the scope and the integration switch as ListActiveAcross is.
func (s *AgentSessionService) ListLatestAcross(ctx context.Context, scope *model.ProjectScope, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	ids := scope.IDs()
	if !s.Enabled() || len(ids) == 0 {
		return []model.ActiveLoomSession{}, false, nil
	}
	rows, hasMore, err := s.sessions.LatestAcross(ctx, ids, cursor, limit)
	if err != nil {
		return nil, false, fmt.Errorf("listing latest agent sessions across projects: %w", err)
	}
	s.attachActiveAgents(ctx, rows)
	return rows, hasMore, nil
}

// ListNeedsYou returns the active sessions waiting on the user (needs-you, or
// done and awaiting review) on work items assigned to them, across their
// projects, from the rows the sync task keeps fresh; it never calls loom. It
// returns an empty list while the integration is off. Refuses a missing or
// system-key caller.
func (s *AgentSessionService) ListNeedsYou(ctx context.Context, info *model.AuthInfo) ([]model.NeedsYouLoomSession, error) {
	if info == nil || info.IsSystemKey() {
		return nil, model.ErrForbidden
	}
	if !s.Enabled() {
		return []model.NeedsYouLoomSession{}, nil
	}
	rows, err := s.sessions.NeedsYouForUser(ctx, info.UserID)
	if err != nil {
		return nil, fmt.Errorf("listing the user's waiting agent sessions: %w", err)
	}
	ptrs := make([]*model.LoomSession, len(rows))
	for i := range rows {
		ptrs[i] = &rows[i].LoomSession
	}
	s.attachAgents(ctx, ptrs...)
	return rows, nil
}

// ListMine returns every active session on work items assigned to the user,
// across their projects, from the rows the sync task keeps fresh, for the
// Agents dock; it never calls loom. It returns an empty list while the
// integration is off. Refuses a missing or system-key caller.
func (s *AgentSessionService) ListMine(ctx context.Context, info *model.AuthInfo) ([]model.NeedsYouLoomSession, error) {
	if info == nil || info.IsSystemKey() {
		return nil, model.ErrForbidden
	}
	if !s.Enabled() {
		return []model.NeedsYouLoomSession{}, nil
	}
	rows, err := s.sessions.ActiveForUser(ctx, info.UserID)
	if err != nil {
		return nil, fmt.Errorf("listing the user's agent sessions: %w", err)
	}
	ptrs := make([]*model.LoomSession, len(rows))
	for i := range rows {
		ptrs[i] = &rows[i].LoomSession
	}
	s.attachAgents(ctx, ptrs...)
	return rows, nil
}

// CanAnswerAgent reports whether the caller, holding role in the session's
// project, may answer an agent's question or send it a message: the rule
// Send and Answer apply through projectFor. A system admin may, whatever
// their project role; a system key never may.
func CanAnswerAgent(info *model.AuthInfo, role string) bool {
	if info == nil || info.IsSystemKey() {
		return false
	}
	return info.GlobalRole == model.RoleAdmin || hasRole(role, agentWriteRoles)
}

// Turns relays a page of the active session's turns, passing only the
// before, after and conversation parameters. Requires owner/admin/member/viewer.
func (s *AgentSessionService) Turns(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, query url.Values) (json.RawMessage, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	pass := url.Values{}
	for _, k := range []string{"before", "after", "conversation"} {
		if v := query.Get(k); v != "" {
			pass.Set(k, v)
		}
	}
	raw, err := s.loom.Turns(ctx, *row.LoomSessionID, pass)
	if err != nil {
		return nil, s.relayError(ctx, row, err)
	}
	return raw, nil
}

// Mockup relays the brainstorm companion's current page of the active
// session, loom's JSON unchanged. Requires owner/admin/member/viewer.
//
// It never ends the row: unlike Turns it does not use relayError, because a
// 404 here may be a loom that lacks the mockup route while the session is
// live. loom.ErrNotFound is agent_mockup_unavailable; a session that is really
// gone is ended by the session read the page polls.
func (s *AgentSessionService) Mockup(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (json.RawMessage, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	raw, err := s.loom.Mockup(ctx, *row.LoomSessionID)
	if errors.Is(err, loom.ErrNotFound) {
		return nil, errAgentMockupUnavailable()
	}
	if err != nil {
		return nil, loomError(err)
	}
	return raw, nil
}

// Diff relays the active session's changes, loom's JSON unchanged. against is
// loom's mode: "" or "base" (the work against the session's base commit, as
// before the mode existed) or "head" (only what is not committed); anything
// else is agent_diff_against_invalid, checked after access so a caller who
// can't read the session learns nothing. "" sends loom no mode. Requires
// owner/admin/member/viewer.
//
// It never ends the row, and does not use relayError, for Mockup's reason: a
// 404 here may be a loom that lacks the diff route while the session is live.
// loom.ErrNotFound is agent_diff_unavailable; a body that isn't valid JSON is
// agent_diff_unreadable; a session that is really gone is ended by the session
// read the page polls.
func (s *AgentSessionService) Diff(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, against string) (json.RawMessage, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	switch against {
	case "", "base", "head":
	default:
		return nil, errAgentDiffAgainstInvalid()
	}
	raw, err := s.loom.Diff(ctx, *row.LoomSessionID, against)
	switch {
	case errors.Is(err, loom.ErrNotFound):
		return nil, errAgentDiffUnavailable()
	case errors.Is(err, loom.ErrInvalidBody):
		return nil, errAgentDiffUnreadable()
	case err != nil:
		return nil, loomError(err)
	}
	return raw, nil
}

// Commands relays the slash commands of the active session, loom's JSON
// unchanged. Requires owner/admin/member, the roles that may send one.
//
// It never ends the row, and does not use relayError, for Diff's reason: a 404
// here may be a loom that lacks the route while the session is live.
// loom.ErrNotFound and a 409 are both agent_commands_unavailable, the 409 with
// loom's words.
func (s *AgentSessionService) Commands(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (json.RawMessage, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	raw, err := s.loom.Commands(ctx, *row.LoomSessionID)
	var rej *loom.RejectedError
	switch {
	case errors.Is(err, loom.ErrNotFound):
		return nil, errAgentCommandsUnavailable("")
	case errors.As(err, &rej) && rej.Status == http.StatusConflict:
		return nil, errAgentCommandsUnavailable(rej.Message)
	case err != nil:
		return nil, loomError(err)
	}
	return raw, nil
}

// JobLog relays a window of one of the active session's job logs, loom's JSON
// unchanged. Requires owner/admin/member/viewer.
//
// It never ends the row, and does not use relayError, for Diff's reason: a 404
// here may be a loom that lacks the job log route while the session is live.
// loom.ErrNotFound is agent_job_log_unavailable; a 409 (the job isn't the
// session's, or left the queue) is agent_job_log_gone; a session that is really
// gone is ended by the session read the page polls.
func (s *AgentSessionService) JobLog(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, job int64, after string) (json.RawMessage, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	raw, err := s.loom.JobLog(ctx, *row.LoomSessionID, job, after)
	var rej *loom.RejectedError
	switch {
	case errors.Is(err, loom.ErrNotFound):
		return nil, errAgentJobLogUnavailable()
	case errors.As(err, &rej) && rej.Status == http.StatusConflict:
		return nil, errAgentJobLogGone()
	case err != nil:
		return nil, loomError(err)
	}
	return raw, nil
}

// Land asks loom to land the active session's branch on its base. It requires
// owner/admin/member, and a person while the project's merge switch is on, and
// is LandSession for the item's active session.
func (s *AgentSessionService) Land(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, head string) (json.RawMessage, error) {
	row, err := s.activeForAct(ctx, info, projectKey, itemNumber, AgentActMerge)
	if err != nil {
		return nil, err
	}
	return s.LandSession(ctx, row, head)
}

// LandSession asks loom to land row's branch on its base and relays loom's
// {base, head, already, notices} unchanged, after recording the base and head
// on the row (recordLand). head, when not empty, is the commit the caller reviewed,
// and loom refuses a land whose branch has moved. Callers check roles and the
// project's merge switch (requirePerson), and pass a row whose LoomSessionID is
// set. It answers loom_not_configured without loom, and agent_session_closing for
// a row that is closing.
//
// It never ends the row, and does not use relayError, for Diff's reason: a 404
// here may be a loom that lacks the land route while the session is live.
// loom.ErrNotFound is agent_land_unavailable. loom.ErrNotSent is checked before
// loom.ErrUnreachable because it wraps it: a land that never left is a plain
// loom_unreachable, while an unreachable or unreadable answer may follow a land
// loom carried out, and is agent_land_unconfirmed (a repeat answers already).
func (s *AgentSessionService) LandSession(ctx context.Context, row *model.LoomSession, head string) (json.RawMessage, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	if row.Closing() {
		return nil, errAgentSessionClosing()
	}
	raw, err := s.loom.Land(ctx, *row.LoomSessionID, head)
	switch {
	case errors.Is(err, loom.ErrNotFound):
		return nil, errAgentLandUnavailable()
	case errors.Is(err, loom.ErrNotSent):
		return nil, loomError(err)
	case errors.Is(err, loom.ErrUnreachable), errors.Is(err, loom.ErrInvalidBody):
		return nil, errAgentLandUnconfirmed()
	case err != nil:
		return nil, loomError(err)
	}
	s.recordLand(ctx, row, raw)
	return raw, nil
}

// Push asks loom to commit the active session's uncommitted changes and push
// its branch to origin, and relays loom's {notices} unchanged, after recording on
// the row that a push ran (recordPush). Requires owner/admin/member, a person while
// the project's push switch is on, and a session that is not closing.
//
// It never ends the row, and does not use relayError, for Diff's reason: a 404
// here may be a loom that lacks the push route while the session is live.
// loom.ErrNotFound is agent_push_unavailable. loom.ErrNotSent is checked before
// loom.ErrUnreachable because it wraps it: a push that never left is a plain
// loom_unreachable, while an unreachable or unreadable answer may follow a push
// loom is still carrying out, and is agent_push_unconfirmed.
func (s *AgentSessionService) Push(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (json.RawMessage, error) {
	row, err := s.activeForAct(ctx, info, projectKey, itemNumber, AgentActPush)
	if err != nil {
		return nil, err
	}
	if row.Closing() {
		return nil, errAgentSessionClosing()
	}
	raw, err := s.loom.Push(ctx, *row.LoomSessionID)
	switch {
	case errors.Is(err, loom.ErrNotFound):
		return nil, errAgentPushUnavailable()
	case errors.Is(err, loom.ErrNotSent):
		return nil, loomError(err)
	case errors.Is(err, loom.ErrUnreachable), errors.Is(err, loom.ErrInvalidBody):
		return nil, errAgentPushUnconfirmed()
	case err != nil:
		return nil, loomError(err)
	}
	s.recordPush(ctx, row)
	return raw, nil
}

// recordLand stores where a land loom confirmed put the branch, from loom's {base, head}; an
// answer without both stores nothing (logged). A failed store is logged and never fails the land.
func (s *AgentSessionService) recordLand(ctx context.Context, row *model.LoomSession, raw json.RawMessage) {
	var landed struct {
		Base string `json:"base"`
		Head string `json:"head"`
	}
	if err := json.Unmarshal(raw, &landed); err != nil || landed.Base == "" || landed.Head == "" {
		log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", row.ID.String()).Msg("loom's land answer lacks a base and head; not recording the land")
		return
	}
	if err := s.sessions.SetLanded(ctx, row.ID, landed.Base, landed.Head, s.now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("recording loom session land")
	}
}

// recordPush stores that a push ran now. A failed store is logged and never fails the push.
func (s *AgentSessionService) recordPush(ctx context.Context, row *model.LoomSession) {
	if err := s.sessions.SetPushed(ctx, row.ID, s.now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("recording loom session push")
	}
}

// Answer relays an answer to one of the active session's asks. Loom refusing
// it (409) is agent_session_ask_closed. Requires owner/admin/member.
func (s *AgentSessionService) Answer(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, ask string, body json.RawMessage) error {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return err
	}
	if row.Closing() {
		return errAgentSessionClosing()
	}
	err = s.loom.Answer(ctx, *row.LoomSessionID, ask, body)
	if err != nil {
		var rej *loom.RejectedError
		if errors.As(err, &rej) && rej.Status == 409 {
			err = errAgentAskClosed(rej.Message)
		} else {
			err = s.relayError(ctx, row, err)
		}
	}
	e := actorFromInfo(sessionEntry("session.answer", model.ServerLogTriggerRequest, row, nil), info)
	e.Metadata = map[string]any{"ask": ask} // the ask's identifier, never the question or the answer
	s.record(ctx, withOutcome(e, err))
	return err
}

// EndForItem ends the work item's active session, if any, revoking its key.
// The loom session keeps running without Weaver access. A session that is
// closing is left to finish its close, which ends it.
func (s *AgentSessionService) EndForItem(ctx context.Context, workItemID uuid.UUID) error {
	row, err := s.sessions.LatestForItem(ctx, workItemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("loading the item's agent session: %w", err)
	}
	if row.Closing() {
		return nil
	}
	wasOpen := row.EndedAt == nil
	if err := s.end(ctx, row); err != nil {
		return err
	}
	if wasOpen {
		s.recordRow(ctx, "session.ended_with_item", model.ServerLogTriggerRequest, row, startedBy(row), nil)
	}
	return nil
}

func (s *AgentSessionService) latest(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error) {
	row, err := s.sessions.LatestForItem(ctx, workItemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, errAgentSessionNotFound()
		}
		return nil, fmt.Errorf("loading the item's agent session: %w", err)
	}
	return row, nil
}

// active resolves the item's session for a relay: it must be active and
// created in loom.
func (s *AgentSessionService) active(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, roles []string) (*model.LoomSession, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, roles)
	if err != nil {
		return nil, err
	}
	return s.relayRow(ctx, item)
}

// activeForAct is active for a write a project can keep for people: it also
// refuses an agent user while the project's switch for act is on.
func (s *AgentSessionService) activeForAct(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, act AgentAct) (*model.LoomSession, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	project, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	if err := requirePerson(info, project, act); err != nil {
		return nil, err
	}
	return s.relayRow(ctx, item)
}

// relayRow is the item's session, refused unless it is active and created in
// loom.
func (s *AgentSessionService) relayRow(ctx context.Context, item *model.WorkItem) (*model.LoomSession, error) {
	row, err := s.latest(ctx, item.ID)
	if err != nil {
		return nil, err
	}
	if row.EndedAt != nil {
		return nil, errAgentSessionGone()
	}
	if row.LoomSessionID == nil {
		return nil, errAgentSessionNotFound()
	}
	return row, nil
}

// endGone ends a session loom no longer has: through closeGone while it is
// closing, else plainly.
func (s *AgentSessionService) endGone(ctx context.Context, row *model.LoomSession) error {
	if row.Closing() {
		return s.closeGone(ctx, row) // records the session as gone itself
	}
	wasOpen := row.EndedAt == nil
	if err := s.end(ctx, row); err != nil {
		return err
	}
	if wasOpen {
		s.recordGone(ctx, row, startedBy(row), "")
	}
	return nil
}

// recordGone records that row's session, which loom no longer has, was ended,
// on behalf of by. closeStep is the step a close ended in (closed or failed,
// by whether its chats were stored), or "" for a session that was not closing.
// It is the in-memory row's view: EndGone decides the stored step from the
// store's own archived_at, so this one may be a step behind it. The stored row
// and the session.close.* entries carry the stored step.
func (s *AgentSessionService) recordGone(ctx context.Context, row *model.LoomSession, by *uuid.UUID, closeStep string) {
	e := withErrorKey(sessionEntry("session.gone", model.ServerLogTriggerSchedule, row, by), "agent_session_gone")
	if closeStep != "" {
		e.Metadata = map[string]any{"close_step": closeStep}
	}
	s.record(ctx, e)
}

// relayError ends a session loom no longer has, else maps loom's error.
func (s *AgentSessionService) relayError(ctx context.Context, row *model.LoomSession, err error) error {
	if errors.Is(err, loom.ErrNotFound) {
		if eerr := s.endGone(ctx, row); eerr != nil {
			return eerr
		}
		return errAgentSessionGone()
	}
	return loomError(err)
}

// applyState stores loom's state on the row and mirrors it on row. It reports
// whether the state was stored; the usage, branch and whereabouts stores that
// follow are best-effort and do not change the answer.
func (s *AgentSessionService) applyState(ctx context.Context, row *model.LoomSession, st loom.SessionState) bool {
	at := s.now().UTC()
	state := model.LoomSessionState{Status: st.Status, Group: st.Group, Verdict: st.Verdict, WaitReason: st.WaitReason, Since: st.Since, Label: st.Label}
	if err := s.sessions.UpdateState(ctx, row.ID, state, at); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("storing loom session state")
		return false
	}
	row.Status = st.Status
	row.SessionGroup = nilIfBlank(st.Group)
	row.Verdict = nilIfBlank(st.Verdict)
	row.WaitReason = nilIfBlank(st.WaitReason)
	row.StatusSince = nilIfBlank(st.Since)
	row.StatusLabel = nilIfBlank(st.Label)
	row.SyncedAt = &at
	row.SyncError = nil
	s.storeUsage(ctx, row, st.Usage)
	s.storeBranch(ctx, row, st.Branch)
	s.storeWhereabouts(ctx, row, st.Whereabouts)
	return true
}

// storeBranch keeps the branch loom first reported for the session; a stored branch is never
// overwritten (the write is WHERE branch IS NULL). It stores nothing where loom.merges cannot look
// for the merge: with merge tracking off (no mirror) or for a session with no repository, whose
// merged state then stays unknown. The branch is stored trimmed, and one of blanks only is no
// branch. Best-effort: a failure is logged, never returned.
func (s *AgentSessionService) storeBranch(ctx context.Context, row *model.LoomSession, branch string) {
	branch = strings.TrimSpace(branch)
	if !s.trackMerges || row.SourceRepositoryID == nil || row.Branch != nil || branch == "" {
		return
	}
	if err := s.sessions.SetBranch(ctx, row.ID, branch); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("storing loom session branch")
		return
	}
	row.Branch = &branch
}

// storeUsage stores the usage block loom reported and mirrors it on row. A nil
// u (loom sent no block) leaves the stored figures alone, and a failed store is
// logged and never fails the read: the state is already stored.
func (s *AgentSessionService) storeUsage(ctx context.Context, row *model.LoomSession, u *model.LoomSessionUsage) {
	if u == nil {
		return
	}
	if err := s.sessions.SetUsage(ctx, row.ID, u); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("storing loom session usage")
		return
	}
	row.Usage = u
}

// storeWhereabouts stores what a read said about where the session's work is, at
// s.now().UTC(), and mirrors what the row then records onto row. A nil result (an ended row)
// changes nothing, and a failed store is logged and never fails the read. A pushed head that
// differs from the one the row held requests a mirror sync (requestMirrorSync).
func (s *AgentSessionService) storeWhereabouts(ctx context.Context, row *model.LoomSession, b model.LoomWhereaboutsRead) {
	before := row.LoomPushHead
	got, err := s.sessions.SetWhereabouts(ctx, row.ID, b, s.now().UTC())
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("storing loom session whereabouts")
		return
	}
	if got == nil {
		return
	}
	row.LoomSessionWhereabouts = *got
	if after := got.LoomPushHead; after != nil && (before == nil || *before != *after) {
		s.requestMirrorSync(ctx, row)
	}
}

// requestMirrorSync asks for the session's repository mirror to be fetched, because loom
// reported a new pushed head; loom's head moves before its push finishes, so only the pushed
// head is a safe signal. It does nothing with the mirror off (no Mirrors) or for a session with
// no repository. Two reads that race (the API's feed and the worker's loom.sync) can both
// request, which is harmless: the request only stamps sync_requested_at. A failure is logged
// and never fails the read, and is not retried: the next pushed head asks again, and
// MIRROR_SYNC_INTERVAL is the backstop.
func (s *AgentSessionService) requestMirrorSync(ctx context.Context, row *model.LoomSession) {
	if s.mirrors == nil || row.SourceRepositoryID == nil {
		return
	}
	repoID := *row.SourceRepositoryID
	requested, err := s.mirrors.RequestSync(ctx, repoID)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Str("repository_id", repoID.String()).
			Msg("requesting a mirror sync for a pushed head")
		return
	}
	if !requested {
		log.Ctx(ctx).Debug().Str("loom_session_row", row.ID.String()).Str("repository_id", repoID.String()).
			Msg("pushed head not synced: repository not mirrored")
	}
}

func nilIfBlank(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// end marks the row ended and revokes its keys; ending an ended row is a no-op.
func (s *AgentSessionService) end(ctx context.Context, row *model.LoomSession) error {
	if row.EndedAt != nil {
		return nil
	}
	s.revokeKeys(ctx, row)
	at := s.now().UTC()
	if err := s.sessions.End(ctx, row.ID, at); err != nil {
		return fmt.Errorf("ending agent session: %w", err)
	}
	row.EndedAt = &at
	row.APIKeyID, row.PendingKeyIDs = nil, nil
	return nil
}

// --- workspaces and admin ---

// LoomWorkspaces lists loom's workspaces for the repository settings
// dropdown. Requires namespace owner/admin.
func (s *AgentSessionService) LoomWorkspaces(ctx context.Context, info *model.AuthInfo, slug string) ([]loom.Workspace, error) {
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	if _, err := resolveNamespace(ctx, s.namespaces, s.nsMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin); err != nil {
		return nil, err
	}
	ws, err := s.loom.Workspaces(ctx)
	if err != nil {
		return nil, loomError(err)
	}
	return ws, nil
}

// LoomStatus is the admin card's view of the integration.
type LoomStatus struct {
	Configured bool
	Reachable  bool
	AgentUser  AgentUserStatus
	Error      string // an error key when loom could not be reached
}

// AgentUserStatus says whether the configured bot user exists and is active.
type AgentUserStatus struct {
	Email  string
	Found  bool
	Active bool
}

// AdminStatus reports whether the integration is configured, loom answers,
// and the bot user exists. Requires a system admin.
func (s *AgentSessionService) AdminStatus(ctx context.Context, info *model.AuthInfo) (*LoomStatus, error) {
	if err := requireSystemAdmin(info); err != nil {
		return nil, err
	}
	st := &LoomStatus{Configured: s.Enabled(), AgentUser: AgentUserStatus{Email: s.agentUserEmail}}
	if !st.Configured {
		return st, nil
	}
	if _, err := s.loom.Workspaces(ctx); err != nil {
		st.Error = syncErrorKey(err)
	} else {
		st.Reachable = true
	}
	u, err := s.users.GetByEmail(ctx, s.agentUserEmail)
	switch {
	case err == nil:
		st.AgentUser.Found, st.AgentUser.Active = true, u.IsActive
	case !errors.Is(err, model.ErrNotFound):
		return nil, fmt.Errorf("looking up the agent user: %w", err)
	}
	return st, nil
}

// --- sync ---

// Sync refreshes every active session from loom (the worker's loom.sync
// task). A session loom no longer has is ended (a closing one through
// closeGone); a row still waiting for loom's ID after agentStaleStart is given
// up, unless a queued start marks it: that start confirms it with loom. When
// loom is unreachable or refuses the token, every remaining row records the
// error and the run stops. Closes advance in AdvanceCloses, so a slow close
// never delays this refresh.
func (s *AgentSessionService) Sync(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}
	rows, err := s.sessions.ListActive(ctx)
	if err != nil {
		return fmt.Errorf("listing active agent sessions: %w", err)
	}
	now := s.now().UTC()
	for i := range rows {
		row := &rows[i]
		if row.LoomSessionID == nil {
			if row.QueuedStartID != nil {
				continue // a queued start confirms this one with loom
			}
			if now.Sub(row.CreatedAt) > agentStaleStart {
				if err := s.end(ctx, row); err != nil {
					log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("giving up a stale agent session start")
				} else {
					e := sessionEntry("session.start_abandoned", model.ServerLogTriggerSchedule, row, startedBy(row))
					e.Outcome = model.ServerLogOutcomeError
					s.record(ctx, e)
				}
			}
			continue
		}
		_, st, err := s.loom.Session(ctx, *row.LoomSessionID)
		switch {
		case err == nil:
			s.applyState(ctx, row, st)
		case errors.Is(err, loom.ErrNotFound):
			if err := s.endGone(ctx, row); err != nil {
				log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("ending a gone agent session")
			}
		default:
			key := syncErrorKey(err)
			log.Ctx(ctx).Warn().Err(err).Msg("loom sync stopped: loom could not be read")
			for j := i; j < len(rows); j++ {
				if rows[j].LoomSessionID == nil {
					continue
				}
				if err := s.sessions.SetSyncError(ctx, rows[j].ID, key, now); err != nil {
					log.Ctx(ctx).Error().Err(err).Str("loom_session_row", rows[j].ID.String()).Msg("recording a sync error")
				}
			}
			return nil
		}
	}
	return nil
}
