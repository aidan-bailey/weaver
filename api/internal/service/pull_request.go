package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
	"github.com/aidan-bailey/weaver/internal/weburl"
)

// PullRequestStore persists pull requests (repository.PullRequestRepository).
type PullRequestStore interface {
	Create(ctx context.Context, pr *model.PullRequest, sessionItemID uuid.UUID, opened *model.PullRequestEvent) error
	GetByNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.PullRequest, error)
	OpenForSession(ctx context.Context, sessionID uuid.UUID) (*model.PullRequest, error)
	// ListForBranch answers the repository's pull requests from branch, in
	// every state, newest first.
	ListForBranch(ctx context.Context, repoID uuid.UUID, branch string) ([]model.PullRequest, error)
	List(ctx context.Context, f model.PullRequestFilter) ([]model.PullRequest, bool, error)
	Update(ctx context.Context, id uuid.UUID, title, description *string, ev *model.PullRequestEvent) error
	SetState(ctx context.Context, id uuid.UUID, from, to string, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error)
	// SetMerged marks an open or closed pull request merged at landedCommit,
	// at mergedAt (the zero time stamps now), and records ev; false when it
	// is already merged.
	SetMerged(ctx context.Context, id uuid.UUID, landedCommit string, mergedAt time.Time, ev *model.PullRequestEvent) (bool, error)
	Items(ctx context.Context, prID uuid.UUID) ([]model.PullRequestItem, error)
	LinkItem(ctx context.Context, prID, workItemID uuid.UUID, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error)
	UnlinkItem(ctx context.Context, prID, workItemID uuid.UUID, ev *model.PullRequestEvent) (bool, error)
	Events(ctx context.Context, prID uuid.UUID) ([]model.PullRequestEvent, error)
	// ClearGitHubError forgets the stored GitHub error, its next attempt and
	// its attempt count; model.ErrNotFound for a missing pull request.
	ClearGitHubError(ctx context.Context, id uuid.UUID) error
}

// PullRequestSessions reads agent sessions (repository.LoomSessionRepository).
type PullRequestSessions interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.LoomSession, error)
	ListBranchedForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSession, error)
	// ActiveByAPIKey answers model.ErrNotFound when no running session in a
	// live project holds the key.
	ActiveByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.LoomSession, error)
}

// PullRequestProjects reads projects (repository.ProjectRepository): by key
// for a project route, by ID for an agent's own session, and the namespace
// slug the pull request's link needs.
type PullRequestProjects interface {
	GetByKey(ctx context.Context, key string) (*model.Project, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error)
	ResolveNamespacesByIDs(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]model.ProjectNamespaceInfo, error)
}

// PullRequestItems reads work items (repository.WorkItemRepository). Both
// lookups answer model.ErrNotFound for a deleted item.
type PullRequestItems interface {
	GetByProjectAndNumber(ctx context.Context, projectID uuid.UUID, n int) (*model.WorkItem, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.WorkItem, error)
}

// PullRequestRepos reads the repository catalog (repository.SourceRepoRepository).
// GetByID answers model.ErrNotFound for a deleted repository.
type PullRequestRepos interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
}

// PullRequestProjectRepos asks whether a repository is assigned to a project
// (repository.ProjectSourceRepoRepository).
type PullRequestProjectRepos interface {
	IsAssigned(ctx context.Context, projectID, repoID uuid.UUID) (bool, error)
}

// PullRequestItemEvents records work item events (repository.WorkItemEventRepository).
type PullRequestItemEvents interface {
	Create(ctx context.Context, event *model.WorkItemEvent) error
}

// PullRequestMirrorSync queues a mirror sync (repository.RepoMirrorRepository).
type PullRequestMirrorSync interface {
	RequestSync(ctx context.Context, id uuid.UUID) (bool, error)
}

// PullRequestMirror reads a repository's mirror (gitmirror.Reader). The
// service holds it as a nil interface when mirroring is off.
type PullRequestMirror interface {
	Exists(repoID uuid.UUID) bool
	Resolve(ctx context.Context, repoID uuid.UUID, ref string) (model.CodeRef, error)
	MergeBase(ctx context.Context, repoID uuid.UUID, a, b string) (string, error)
}

// PullRequestGitHub reads, merges and changes a repository's pull requests on
// GitHub (github.RepoPulls), resolving the repository's credential itself.
// Its errors carry the vcs sentinels and GitHub's message (github.PullMessage).
type PullRequestGitHub interface {
	Get(ctx context.Context, repo *model.SourceRepo, number int) (model.GitHubPull, error)
	Merge(ctx context.Context, repo *model.SourceRepo, number int, sha, commitTitle string) (string, error)
	Patch(ctx context.Context, repo *model.SourceRepo, number int, patch model.GitHubPullPatch) (model.GitHubPull, error)
}

// PullRequestBranches compares a branch of Weaver's copy with GitHub's
// (RepoSendService.Relation): relation is a model.SendRelation*, "" when
// Weaver has no such branch. RequestForPullRequest requests a send of a pull
// request's own head branch (RepoSendService.RequestForPullRequest).
type PullRequestBranches interface {
	Relation(ctx context.Context, repo *model.SourceRepo, branch string) (relation, blocked string, err error)
	RequestForPullRequest(ctx context.Context, repo *model.SourceRepo, pr *model.PullRequest) (*model.RepoSend, error)
}

// PullRequestPullSync asks the worker's repository.pulls task to read the
// repositories' pull requests from GitHub soon
// (repository.GitHubPullSyncRepository).
type PullRequestPullSync interface {
	RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error)
}

// PullRequestItemMover moves a linked item at the merge (WorkItemService).
type PullRequestItemMover interface {
	UpdateWithWarnings(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int,
		input UpdateWorkItemInput) (*model.WorkItem, []model.WorkItemWarning, error)
}

// PullRequestItemWorkflows finds a linked item's workflow (ItemWorkflowResolver).
// It answers model.ErrNotFound for an item with no workflow.
type PullRequestItemWorkflows interface {
	For(ctx context.Context, project *model.Project, itemType string) (*model.Workflow, error)
}

// PullRequestDeps groups PullRequestService's dependencies. Mirror is nil
// when mirroring is off. GitHub and Branches let Merge merge on GitHub; with
// either nil it refuses. PullSync is optional: without it no pull sync is
// requested. Code is the repository code service, which reads the compare. BaseURL is
// Weaver's web URL, for the link an agent's open returns; "" leaves the link
// out. ItemMover and ItemWorkflows together let a merge move the linked items
// to their workflows' merged status; with either nil no item moves. Log is
// optional: it gets one server log entry per item the merge moved or failed
// to move.
type PullRequestDeps struct {
	PullRequests PullRequestStore
	Comments     PullRequestCommentStore
	Sessions     PullRequestSessions
	Projects     PullRequestProjects
	Members      SourceRepoProjectMembers
	Items        PullRequestItems
	Repos        PullRequestRepos
	ProjectRepos PullRequestProjectRepos
	ItemEvents   PullRequestItemEvents
	MirrorSync   PullRequestMirrorSync
	Mirror       PullRequestMirror
	GitHub       PullRequestGitHub
	Branches     PullRequestBranches
	PullSync     PullRequestPullSync
	Code         PullRequestCode
	BaseURL      string

	ItemMover     PullRequestItemMover
	ItemWorkflows PullRequestItemWorkflows
	Log           ActivityRecorder
}

// PullRequestService serves pull requests: a session branch's request to land
// on its base, reviewed in Weaver. Anyone with a project role but customer
// may read them; owners, admins and members may change them.
type PullRequestService struct {
	prs          PullRequestStore
	comments     PullRequestCommentStore
	sessions     PullRequestSessions
	projects     PullRequestProjects
	members      SourceRepoProjectMembers
	items        PullRequestItems
	repos        PullRequestRepos
	projectRepos PullRequestProjectRepos
	itemEvents   PullRequestItemEvents
	mirrorSync   PullRequestMirrorSync
	mirror       PullRequestMirror
	github       PullRequestGitHub
	branches     PullRequestBranches
	pullSync     PullRequestPullSync
	code         PullRequestCode
	baseURL      string

	// moves moves a merge's linked items, as the merging user with the
	// transition's actions.
	moves *mergedItemMover
}

// NewPullRequestService creates a PullRequestService.
func NewPullRequestService(d PullRequestDeps) *PullRequestService {
	return &PullRequestService{
		prs:          d.PullRequests,
		comments:     d.Comments,
		sessions:     d.Sessions,
		projects:     d.Projects,
		members:      d.Members,
		items:        d.Items,
		repos:        d.Repos,
		projectRepos: d.ProjectRepos,
		itemEvents:   d.ItemEvents,
		mirrorSync:   d.MirrorSync,
		mirror:       d.Mirror,
		github:       d.GitHub,
		branches:     d.Branches,
		pullSync:     d.PullSync,
		code:         d.Code,
		baseURL:      d.BaseURL,

		moves: &mergedItemMover{
			links: d.PullRequests, items: d.Items, projects: d.Projects,
			workflows: d.ItemWorkflows, mover: d.ItemMover, log: d.Log,
		},
	}
}

// GitHubEnabled says whether pull requests reach GitHub: the mirror and the
// GitHub client are both configured.
func (s *PullRequestService) GitHubEnabled() bool {
	return s.mirror != nil && s.github != nil
}

var (
	pullRequestReadRoles  = []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember, model.ProjectRoleViewer}
	pullRequestWriteRoles = []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember}
)

// PullRequestDetail is a pull request with the items it links and its
// session. Session is nil once the session row is gone. MayWrite says the
// caller it was built for may change the pull request, which decides whether
// they are shown GitHub's words about an error.
type PullRequestDetail struct {
	model.PullRequest
	Items    []model.PullRequestItem
	Session  *model.LoomSession
	MayWrite bool
}

// PullRequestPage is one page of a project's pull requests.
type PullRequestPage struct {
	PullRequests []model.PullRequest
	HasMore      bool
}

// OpenPullRequestInput is an Open request.
type OpenPullRequestInput struct {
	SessionID          uuid.UUID
	Title, Description string
}

// PullRequestListInput filters List. State is "" (open), open, closed,
// merged or all.
type PullRequestListInput struct {
	State        string
	RepositoryID *uuid.UUID
	Cursor       *uuid.UUID
	Limit        int
}

// OpenableSession is a session of an item that has a branch and a
// repository, for the Open dialog. OpenPullRequest is the session's open pull
// request, nil when it has none.
type OpenableSession struct {
	Session         model.LoomSession
	RepositoryName  string
	OpenPullRequest *model.PullRequest
}

// project resolves the project and checks the caller may read (write false)
// or change (write true) its pull requests. A system administrator may do
// both; a system API key may do neither, since a pull request and its
// comments need an author. A non-member and a customer get model.ErrNotFound,
// so the project's existence is not revealed; a viewer who writes gets
// model.ErrForbidden.
func (s *PullRequestService) project(ctx context.Context, info *model.AuthInfo, projectKey string, write bool) (*model.Project, error) {
	project, _, err := s.access(ctx, info, projectKey, write)
	return project, err
}

// access is project that also returns the caller's project role, from the
// same membership lookup. A system administrator has no membership, so their
// role is "".
func (s *PullRequestService) access(ctx context.Context, info *model.AuthInfo, projectKey string, write bool) (*model.Project, string, error) {
	if info == nil || info.IsSystemKey() {
		return nil, "", model.ErrForbidden
	}
	project, err := s.projects.GetByKey(ctx, projectKey)
	if err != nil {
		return nil, "", fmt.Errorf("resolving project: %w", err)
	}
	role, err := s.accessProject(ctx, info, project, write)
	if err != nil {
		return nil, "", err
	}
	return project, role, nil
}

// accessProject is access for a project already resolved: it checks the
// caller may read (write false) or change (write true) its pull requests and
// returns their role, "" for a system administrator.
func (s *PullRequestService) accessProject(ctx context.Context, info *model.AuthInfo, project *model.Project, write bool) (string, error) {
	if info == nil || info.IsSystemKey() {
		return "", model.ErrForbidden
	}
	if info.GlobalRole == model.RoleAdmin {
		return "", nil
	}
	member, err := s.members.GetByProjectAndUser(ctx, project.ID, info.UserID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return "", model.ErrNotFound
		}
		return "", fmt.Errorf("checking project membership: %w", err)
	}
	if !hasRole(member.Role, pullRequestReadRoles) {
		return "", model.ErrNotFound
	}
	if write && !hasRole(member.Role, pullRequestWriteRoles) {
		return "", model.ErrForbidden
	}
	return member.Role, nil
}

// load resolves the project and one of its pull requests. A pull request of
// another project is model.ErrNotFound.
func (s *PullRequestService) load(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, write bool) (*model.Project, *model.PullRequest, error) {
	project, _, pr, err := s.loadAs(ctx, info, projectKey, repoID, number, write)
	return project, pr, err
}

// loadAs is load that also returns the caller's project role (see access).
func (s *PullRequestService) loadAs(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, write bool) (*model.Project, string, *model.PullRequest, error) {
	project, role, err := s.access(ctx, info, projectKey, write)
	if err != nil {
		return nil, "", nil, err
	}
	pr, err := s.prs.GetByNumber(ctx, repoID, number)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, "", nil, model.ErrNotFound
		}
		return nil, "", nil, fmt.Errorf("loading pull request: %w", err)
	}
	if pr.ProjectID != project.ID {
		return nil, "", nil, model.ErrNotFound
	}
	return project, role, pr, nil
}

// detail adds a pull request's linked items and session, for a caller who may
// write the pull request when mayWrite is set.
func (s *PullRequestService) detail(ctx context.Context, pr *model.PullRequest, mayWrite bool) (*PullRequestDetail, error) {
	items, err := s.prs.Items(ctx, pr.ID)
	if err != nil {
		return nil, fmt.Errorf("loading pull request items: %w", err)
	}
	d := &PullRequestDetail{PullRequest: *pr, Items: items, MayWrite: mayWrite}
	if pr.SessionID != nil {
		sess, err := s.sessions.GetByID(ctx, *pr.SessionID)
		switch {
		case err == nil:
			d.Session = sess
		case errors.Is(err, model.ErrNotFound):
		default:
			return nil, fmt.Errorf("loading pull request session: %w", err)
		}
	}
	return d, nil
}

// validatePullRequestTitle returns the trimmed title, or the keyed 400 for a
// blank or over-long one.
func validatePullRequestTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", model.NewKeyedError(model.ErrValidation, "pull_request_title_required", "title is required", nil)
	}
	if len(title) > model.MaxWorkItemTitleLen {
		return "", model.NewKeyedError(model.ErrValidation, "pull_request_title_too_long",
			fmt.Sprintf("title exceeds %d characters", model.MaxWorkItemTitleLen),
			map[string]string{"max": strconv.Itoa(model.MaxWorkItemTitleLen)})
	}
	return title, nil
}

// validatePullRequestDescription returns the keyed 400 for an over-long
// description.
func validatePullRequestDescription(description string) error {
	if utf8.RuneCountInString(description) > model.MaxWorkItemDescriptionLen {
		return model.NewKeyedError(model.ErrValidation, "pull_request_description_too_long",
			fmt.Sprintf("description exceeds %d characters", model.MaxWorkItemDescriptionLen),
			map[string]string{"max": strconv.Itoa(model.MaxWorkItemDescriptionLen)})
	}
	return nil
}

func pullRequestNoRepository() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_no_repository",
		"the session's repository is missing or no longer assigned to the project", nil)
}

func pullRequestAlreadyOpen() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_already_open",
		"this session already has an open pull request", nil)
}

// pullRequestOpenOnBranch is pullRequestAlreadyOpen for a branch that already
// has open, an open pull request another session may hold (a continuing start
// moves it to the new session, and the old one is still listed).
func pullRequestOpenOnBranch(open *model.PullRequest) error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_already_open",
		fmt.Sprintf("branch %s already has an open pull request, #%d", open.HeadBranch, open.Number),
		map[string]string{"number": strconv.Itoa(open.Number), "branch": open.HeadBranch})
}

// openOnBranch returns the newest open pull request from branch in repoID, nil
// when it has none. A repository's branch has one open pull request at most,
// held here rather than by an index, since older data may hold two.
func (s *PullRequestService) openOnBranch(ctx context.Context, repoID uuid.UUID, branch string) (*model.PullRequest, error) {
	prs, err := s.prs.ListForBranch(ctx, repoID, branch)
	if err != nil {
		return nil, fmt.Errorf("listing the branch's pull requests: %w", err)
	}
	for i := range prs {
		if prs[i].State == model.PullRequestOpen {
			return &prs[i], nil
		}
	}
	return nil, nil
}

// sessionRepository resolves the repository a session's pull request would
// target: the session must have one, it must not be deleted and it must be
// assigned to the project. Anything else is the keyed 409.
func (s *PullRequestService) sessionRepository(ctx context.Context, projectID uuid.UUID, sess *model.LoomSession) (*model.SourceRepo, error) {
	if sess.SourceRepositoryID == nil {
		return nil, pullRequestNoRepository()
	}
	repo, err := s.repos.GetByID(ctx, *sess.SourceRepositoryID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, pullRequestNoRepository()
		}
		return nil, fmt.Errorf("loading repository: %w", err)
	}
	assigned, err := s.projectRepos.IsAssigned(ctx, projectID, repo.ID)
	if err != nil {
		return nil, fmt.Errorf("checking repository assignment: %w", err)
	}
	if !assigned {
		return nil, pullRequestNoRepository()
	}
	return repo, nil
}

// baseBranch names the branch a pull request lands on: the mirror's default
// branch, else the catalog's. "" means neither knows one. A busy or timed-out
// mirror is the keyed 503 rather than a fall back, since the catalog may
// have nothing and "unknown" would read as permanent.
func (s *PullRequestService) baseBranch(ctx context.Context, repo *model.SourceRepo) (string, error) {
	if s.mirror != nil && s.mirror.Exists(repo.ID) {
		ref, err := s.mirror.Resolve(ctx, repo.ID, "")
		if err == nil && ref.Name != "" {
			return ref.Name, nil
		}
		if errors.Is(err, gitmirror.ErrBusy) || errors.Is(err, gitmirror.ErrTimeout) {
			return "", mapRepoCodeError(fmt.Errorf("resolving the repository's default branch: %w", err))
		}
		if err != nil && !mirrorAnswersMissing(err) {
			log.Ctx(ctx).Warn().Err(err).Str("repository_id", repo.ID.String()).
				Msg("reading the mirror's default branch for a pull request")
		}
	}
	if repo.DefaultBranch != nil {
		return *repo.DefaultBranch, nil
	}
	return "", nil
}

// Open opens a pull request for one of the project's sessions: its branch
// onto the repository's default branch. The session's item is linked, and the
// repository's mirror is asked to sync so the branch shows up.
func (s *PullRequestService) Open(ctx context.Context, info *model.AuthInfo, projectKey string, in OpenPullRequestInput) (*PullRequestDetail, error) {
	project, err := s.project(ctx, info, projectKey, true)
	if err != nil {
		return nil, err
	}
	title, err := validatePullRequestTitle(in.Title)
	if err != nil {
		return nil, err
	}
	if err := validatePullRequestDescription(in.Description); err != nil {
		return nil, err
	}

	sess, err := s.sessions.GetByID(ctx, in.SessionID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading session: %w", err)
	}
	item, err := s.sessionItem(ctx, sess)
	if err != nil {
		return nil, err
	}
	return s.openSession(ctx, info, project, sess, item, title, in.Description)
}

// sessionItem loads the work item sess works on.
func (s *PullRequestService) sessionItem(ctx context.Context, sess *model.LoomSession) (*model.WorkItem, error) {
	item, err := s.items.GetByID(ctx, sess.WorkItemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading the session's item: %w", err)
	}
	return item, nil
}

// openSession opens the pull request for sess, a session of project working
// on item, whose title is already validated and whose caller already holds
// write access. It checks the session's branch and repository, then links
// item, queues a mirror sync and a pull sync and returns the pull request's detail.
func (s *PullRequestService) openSession(ctx context.Context, info *model.AuthInfo, project *model.Project, sess *model.LoomSession, item *model.WorkItem, title, description string) (*PullRequestDetail, error) {
	if item.ProjectID != project.ID {
		return nil, model.ErrNotFound
	}
	if sess.Branch == nil || *sess.Branch == "" {
		return nil, model.NewKeyedError(model.ErrConflict, "pull_request_no_branch",
			"the session has no branch yet", nil)
	}
	repo, err := s.sessionRepository(ctx, project.ID, sess)
	if err != nil {
		return nil, err
	}
	switch _, err := s.prs.OpenForSession(ctx, sess.ID); {
	case err == nil:
		return nil, pullRequestAlreadyOpen()
	case !errors.Is(err, model.ErrNotFound):
		return nil, fmt.Errorf("checking the session's open pull request: %w", err)
	}
	switch open, err := s.openOnBranch(ctx, repo.ID, *sess.Branch); {
	case err != nil:
		return nil, err
	case open != nil:
		return nil, pullRequestOpenOnBranch(open)
	}

	base, err := s.baseBranch(ctx, repo)
	if err != nil {
		return nil, err
	}
	if base == "" {
		return nil, model.NewKeyedError(model.ErrConflict, "pull_request_base_unknown",
			"the repository's default branch is unknown", nil)
	}
	tip, err := readPullRequestTip(ctx, s.mirror, repo.ID, *sess.Branch, base)
	if err != nil {
		return nil, err
	}
	if tip.OnBase {
		return nil, pullRequestAlreadyOnBase(base)
	}

	pr := &model.PullRequest{
		ID:           uuid.Must(uuid.NewV7()),
		RepositoryID: repo.ID,
		ProjectID:    project.ID,
		SessionID:    &sess.ID,
		HeadBranch:   *sess.Branch,
		BaseBranch:   base,
		Title:        title,
		Description:  description,
		AuthorID:     &info.UserID,
		State:        model.PullRequestOpen,
	}
	if tip.Found {
		head := tip.Head
		pr.OpenedCommit, pr.HeadCommit = &head, &head
		if tip.MergeBase != "" {
			mb := tip.MergeBase
			pr.MergeBase = &mb
		}
	} else {
		pr.OpenedCommit = sess.HeadCommit
	}
	opened := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		ActorID:   &info.UserID,
		EventType: model.PullRequestEventOpened,
	}
	if err := s.prs.Create(ctx, pr, item.ID, opened); err != nil {
		if errors.Is(err, model.ErrAlreadyExists) {
			return nil, pullRequestAlreadyOpen()
		}
		return nil, fmt.Errorf("opening pull request: %w", err)
	}

	s.recordItemEvent(ctx, info, item.ID, model.WorkItemEventPullRequestLinked, pr, repo.Name)
	if s.mirrorSync != nil {
		if _, err := s.mirrorSync.RequestSync(ctx, repo.ID); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("repository_id", repo.ID.String()).
				Msg("requesting a mirror sync for a new pull request")
		}
	}
	// The worker's repository.pulls task opens it on GitHub; ask it now
	// rather than after a whole interval.
	s.requestPullSync(ctx, repo.ID)
	log.Ctx(ctx).Info().
		Str("project_key", project.Key).
		Str("pull_request_id", pr.ID.String()).
		Int("number", pr.Number).
		Str("user_id", info.UserID.String()).
		Msg("pull request opened")

	return s.get(ctx, repo.ID, pr.Number, true)
}

// AgentPullRequestInput is an OpenForAgentSession request.
type AgentPullRequestInput struct {
	Title, Description string
}

// AgentPullRequest is what an agent's open answers: the pull request, whether
// the session already had it open (nothing was changed), and its web URL, ""
// when the server has no base URL.
type AgentPullRequest struct {
	Detail      *PullRequestDetail
	AlreadyOpen bool
	URL         string
}

// AgentSession resolves the running session the caller's own API key was
// minted for. Any other caller (a login, a system key, a key of no running
// session) gets the keyed 404 agent_env_session_not_found. A handler calls it
// before reading the request body, so such a caller gets that 404 whatever it
// sends.
func (s *PullRequestService) AgentSession(ctx context.Context, info *model.AuthInfo) (*model.LoomSession, error) {
	if info == nil || info.KeyType != model.KeyTypeUser || info.KeyID == uuid.Nil {
		return nil, agentEnvSessionNotFound()
	}
	sess, err := s.sessions.ActiveByAPIKey(ctx, info.KeyID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, agentEnvSessionNotFound()
		}
		return nil, fmt.Errorf("finding the key's session: %w", err)
	}
	return sess, nil
}

// OpenForAgentSession opens a pull request for the session AgentSession
// resolves for the caller, as the key's user.
func (s *PullRequestService) OpenForAgentSession(ctx context.Context, info *model.AuthInfo, in AgentPullRequestInput) (*AgentPullRequest, error) {
	sess, err := s.AgentSession(ctx, info)
	if err != nil {
		return nil, err
	}
	return s.OpenForResolvedSession(ctx, info, sess, in)
}

// OpenForResolvedSession opens a pull request for sess, the session
// AgentSession resolved for info. When the session already has an open pull
// request, that one is returned unchanged with AlreadyOpen set, whatever the
// title sent and whatever state the branch and repository are in now, and
// also when a concurrent open wins the race. So is its branch's open pull
// request when another session holds it (a continuing start's move failed or
// raced): it is answered, not moved.
func (s *PullRequestService) OpenForResolvedSession(ctx context.Context, info *model.AuthInfo, sess *model.LoomSession, in AgentPullRequestInput) (*AgentPullRequest, error) {
	item, err := s.sessionItem(ctx, sess)
	if err != nil {
		return nil, err
	}
	project, err := s.projects.GetByID(ctx, item.ProjectID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading the session's project: %w", err)
	}
	if _, err := s.accessProject(ctx, info, project, true); err != nil {
		return nil, err
	}
	// A retry is answered before the checks of a new pull request: its title
	// goes unused, and the branch and repository may have changed since the
	// pull request opened.
	switch existing, err := s.prs.OpenForSession(ctx, sess.ID); {
	case err == nil:
		return s.agentAlreadyOpen(ctx, project, existing)
	case !errors.Is(err, model.ErrNotFound):
		return nil, fmt.Errorf("reading the session's open pull request: %w", err)
	}
	title, err := validatePullRequestTitle(in.Title)
	if err != nil {
		return nil, err
	}
	if err := validatePullRequestDescription(in.Description); err != nil {
		return nil, err
	}

	detail, err := s.openSession(ctx, info, project, sess, item, title, in.Description)
	if err != nil {
		if key, _ := model.ErrorKey(err); key != "pull_request_already_open" {
			return nil, err
		}
		existing, lookupErr := s.prs.OpenForSession(ctx, sess.ID)
		switch {
		case errors.Is(lookupErr, model.ErrNotFound):
			if existing, lookupErr = s.openOnBranch(ctx, *sess.SourceRepositoryID, *sess.Branch); lookupErr != nil {
				return nil, lookupErr
			}
			if existing == nil {
				return nil, err
			}
		case lookupErr != nil:
			return nil, fmt.Errorf("reading the session's open pull request: %w", lookupErr)
		}
		return s.agentAlreadyOpen(ctx, project, existing)
	}
	return &AgentPullRequest{Detail: detail, URL: s.pullRequestURL(ctx, project, detail)}, nil
}

// agentAlreadyOpen is OpenForAgentSession's answer for pr, a pull request
// that was open before the call.
func (s *PullRequestService) agentAlreadyOpen(ctx context.Context, project *model.Project, pr *model.PullRequest) (*AgentPullRequest, error) {
	detail, err := s.detail(ctx, pr, true)
	if err != nil {
		return nil, fmt.Errorf("loading the open pull request: %w", err)
	}
	return &AgentPullRequest{Detail: detail, AlreadyOpen: true, URL: s.pullRequestURL(ctx, project, detail)}, nil
}

// pullRequestURL is the pull request's web URL, "" when there is no base URL
// or the project's namespace can't be resolved: the link is a convenience, so
// a failure there never fails the open.
func (s *PullRequestService) pullRequestURL(ctx context.Context, project *model.Project, d *PullRequestDetail) string {
	if s.baseURL == "" {
		return ""
	}
	infos, err := s.projects.ResolveNamespacesByIDs(ctx, []uuid.UUID{project.ID})
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("project_id", project.ID.String()).
			Msg("resolving the namespace for a pull request link")
		return ""
	}
	return weburl.PullRequest(s.baseURL, infos[project.ID].NamespaceSlug, project.Key, d.RepositoryID, d.Number)
}

// recordItemEvent writes a linked item's Activity entry for a pull request
// (eventType is model.WorkItemEventPullRequestLinked or ...Unlinked). A
// failure is logged: the change it records is already made.
func (s *PullRequestService) recordItemEvent(ctx context.Context, info *model.AuthInfo, itemID uuid.UUID, eventType string, pr *model.PullRequest, repoName string) {
	actorID, actorType, metadata := eventActorFromAuthInfo(info)
	if metadata == nil {
		metadata = map[string]interface{}{}
	}
	metadata["pull_request_id"] = pr.ID.String()
	metadata["repository_id"] = pr.RepositoryID.String()
	metadata["repository_name"] = repoName
	metadata["number"] = pr.Number
	ev := &model.WorkItemEvent{
		ID:         uuid.Must(uuid.NewV7()),
		WorkItemID: itemID,
		ActorID:    actorID,
		ActorType:  actorType,
		EventType:  eventType,
		Metadata:   metadata,
		Visibility: model.VisibilityInternal,
	}
	if err := s.itemEvents.Create(ctx, ev); err != nil {
		log.Ctx(ctx).Error().Err(err).
			Str("event_type", ev.EventType).
			Str("work_item_id", itemID.String()).
			Msg("failed to record work item event")
	}
}

// get reads a pull request by repository and number, with its detail, for a
// caller that already holds access and may write it when mayWrite is set.
func (s *PullRequestService) get(ctx context.Context, repoID uuid.UUID, number int, mayWrite bool) (*PullRequestDetail, error) {
	pr, err := s.prs.GetByNumber(ctx, repoID, number)
	if err != nil {
		return nil, fmt.Errorf("loading pull request: %w", err)
	}
	return s.detail(ctx, pr, mayWrite)
}

// Get returns one of the project's pull requests.
func (s *PullRequestService) Get(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) (*PullRequestDetail, error) {
	_, role, pr, err := s.loadAs(ctx, info, projectKey, repoID, number, false)
	if err != nil {
		return nil, err
	}
	// A system administrator has no membership, so no role, and may write.
	return s.detail(ctx, pr, role == "" || hasRole(role, pullRequestWriteRoles))
}

// List returns one page of the project's pull requests, newest first. An
// empty state lists the open ones; "all" lists every state.
func (s *PullRequestService) List(ctx context.Context, info *model.AuthInfo, projectKey string, in PullRequestListInput) (*PullRequestPage, error) {
	project, err := s.project(ctx, info, projectKey, false)
	if err != nil {
		return nil, err
	}
	state := in.State
	switch state {
	case "":
		state = model.PullRequestOpen
	case "all":
		state = ""
	case model.PullRequestOpen, model.PullRequestClosed, model.PullRequestMerged:
	default:
		return nil, model.NewKeyedError(model.ErrValidation, "invalid_pull_request_state",
			"state must be open, closed, merged or all", nil)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = model.DefaultPullRequestPageLimit
	}
	limit = min(limit, model.MaxPullRequestPageLimit)
	prs, more, err := s.prs.List(ctx, model.PullRequestFilter{
		ProjectID:    project.ID,
		State:        state,
		RepositoryID: in.RepositoryID,
		Cursor:       in.Cursor,
		Limit:        limit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing pull requests: %w", err)
	}
	return &PullRequestPage{PullRequests: prs, HasMore: more}, nil
}

// itemFor resolves the project and one of its work items for a read.
func (s *PullRequestService) itemFor(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*model.WorkItem, error) {
	project, err := s.project(ctx, info, projectKey, false)
	if err != nil {
		return nil, err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("resolving work item: %w", err)
	}
	return item, nil
}

// ListForItem returns the pull requests linked to a work item, newest first.
func (s *PullRequestService) ListForItem(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]model.PullRequest, error) {
	item, err := s.itemFor(ctx, info, projectKey, itemNumber)
	if err != nil {
		return nil, err
	}
	prs, _, err := s.prs.List(ctx, model.PullRequestFilter{
		ProjectID:  item.ProjectID,
		WorkItemID: &item.ID,
		Limit:      model.MaxPullRequestPageLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("listing the item's pull requests: %w", err)
	}
	return prs, nil
}

// OpenableSessions returns the item's sessions that have a branch and a
// repository the project can still open a pull request on, newest first. A
// session that already has an open pull request is returned with it, and so is
// one whose branch has an open pull request another session holds, so the
// Open dialog offers neither.
func (s *PullRequestService) OpenableSessions(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]OpenableSession, error) {
	item, err := s.itemFor(ctx, info, projectKey, itemNumber)
	if err != nil {
		return nil, err
	}
	sessions, err := s.sessions.ListBranchedForItem(ctx, item.ID)
	if err != nil {
		return nil, fmt.Errorf("listing the item's sessions: %w", err)
	}
	out := make([]OpenableSession, 0, len(sessions))
	for i := range sessions {
		repo, err := s.sessionRepository(ctx, item.ProjectID, &sessions[i])
		if err != nil {
			if errors.Is(err, model.ErrConflict) {
				continue // its repository is gone or no longer the project's
			}
			return nil, err
		}
		o := OpenableSession{Session: sessions[i], RepositoryName: repo.Name}
		open, err := s.prs.OpenForSession(ctx, sessions[i].ID)
		switch {
		case err == nil:
			o.OpenPullRequest = open
		case !errors.Is(err, model.ErrNotFound):
			return nil, fmt.Errorf("checking the session's open pull request: %w", err)
		default:
			if o.OpenPullRequest, err = s.openOnBranch(ctx, repo.ID, *sessions[i].Branch); err != nil {
				return nil, err
			}
		}
		out = append(out, o)
	}
	return out, nil
}

// UpdatePullRequestInput is an Update request: a nil field is left as it is.
type UpdatePullRequestInput struct {
	Title, Description *string
}

func pullRequestMerged() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_merged",
		"this pull request is merged and can no longer change state", nil)
}

// Update changes a pull request's title and description. A field that equals
// the current value is not a change; with nothing to change the pull request
// is returned as it is, recording nothing. The edited event names the changed
// fields, and carries the old and new title when the title changed. A pull
// request with a GitHub number first sends the changed fields to GitHub, and
// is saved only when GitHub took them.
func (s *PullRequestService) Update(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, in UpdatePullRequestInput) (*PullRequestDetail, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, err
	}
	var title, description *string
	fields := []string{}
	meta := map[string]any{}
	if in.Title != nil {
		t, err := validatePullRequestTitle(*in.Title)
		if err != nil {
			return nil, err
		}
		if t != pr.Title {
			title = &t
			fields = append(fields, "title")
			meta["old_title"], meta["new_title"] = pr.Title, t
		}
	}
	if in.Description != nil {
		if err := validatePullRequestDescription(*in.Description); err != nil {
			return nil, err
		}
		if *in.Description != pr.Description {
			description = in.Description
			fields = append(fields, "description")
		}
	}
	if len(fields) == 0 {
		return s.detail(ctx, pr, true)
	}
	meta["fields"] = fields
	// GitHub first, and from here the record must not depend on the request:
	// a client that disconnected after GitHub took the edit would leave the two
	// disagreeing.
	ctx = context.WithoutCancel(ctx)
	if err := s.patchOnGitHub(ctx, pr, model.GitHubPullPatch{Title: title, Body: description}, false); err != nil {
		return nil, err
	}
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		ActorID:   &info.UserID,
		EventType: model.PullRequestEventEdited,
		Metadata:  meta,
	}
	if err := s.prs.Update(ctx, pr.ID, title, description, ev); err != nil {
		s.syncAfterFailedRecord(ctx, pr)
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("updating pull request: %w", err)
	}
	return s.get(ctx, repoID, number, true)
}

// Close moves an open pull request to closed. Closing a closed one returns it
// unchanged; a merged one is the keyed 409.
func (s *PullRequestService) Close(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) (*PullRequestDetail, error) {
	return s.setState(ctx, info, projectKey, repoID, number, model.PullRequestOpen, model.PullRequestClosed, model.PullRequestEventClosed)
}

// Reopen moves a closed pull request back to open. Reopening an open one
// returns it unchanged; a merged one is the keyed 409, and so is a session
// that has another open pull request.
func (s *PullRequestService) Reopen(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) (*PullRequestDetail, error) {
	return s.setState(ctx, info, projectKey, repoID, number, model.PullRequestClosed, model.PullRequestOpen, model.PullRequestEventReopened)
}

// setState moves a pull request from one state to the other of open and
// closed. A change made at the same moment by someone else answers the
// current detail rather than an error. A reopen is refused while another pull
// request from the branch is open. A pull request with a GitHub number first
// sets the state on GitHub and is recorded only when GitHub took it; Close
// records anyway when the pull request is gone from GitHub.
func (s *PullRequestService) setState(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, from, to, eventType string) (*PullRequestDetail, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, err
	}
	switch pr.State {
	case model.PullRequestMerged:
		return nil, pullRequestMerged()
	case to:
		return s.detail(ctx, pr, true)
	}
	if to == model.PullRequestOpen {
		switch open, err := s.openOnBranch(ctx, repoID, pr.HeadBranch); {
		case err != nil:
			return nil, err
		case open != nil:
			return nil, pullRequestOpenOnBranch(open)
		}
	}
	// GitHub first, and from here the record must not depend on the request: a
	// client that disconnected after GitHub took the change would leave the two
	// disagreeing.
	ctx = context.WithoutCancel(ctx)
	if err := s.patchOnGitHub(ctx, pr, model.GitHubPullPatch{State: &to}, to == model.PullRequestClosed); err != nil {
		return nil, err
	}
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		ActorID:   &info.UserID,
		EventType: eventType,
		Metadata:  map[string]any{"via": "weaver"},
	}
	moved, err := s.prs.SetState(ctx, pr.ID, from, to, &info.UserID, ev)
	if err != nil {
		s.syncAfterFailedRecord(ctx, pr)
		if errors.Is(err, model.ErrAlreadyExists) {
			return nil, pullRequestAlreadyOpen()
		}
		return nil, fmt.Errorf("setting pull request state: %w", err)
	}
	if moved && to == model.PullRequestOpen {
		s.forgetReopenBlock(ctx, pr)
	}
	return s.get(ctx, repoID, number, true)
}

// pullRequestAlreadyOnBase refuses a pull request whose branch is already
// on base: there is nothing to review, and nothing of it to send.
func pullRequestAlreadyOnBase(base string) error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_already_on_base",
		fmt.Sprintf("this branch is already on %s; there is nothing to review", base),
		map[string]string{"base": base})
}

// forgetReopenBlock clears pr's stored pull_request_reopen_blocked once a
// Reopen in Weaver went through: GitHub's state need not move for that (its
// pull request may be open already), so the mirror step would not clear it,
// and the open pull request would show a failure. Any other stored error
// stays. A failure to clear is logged: the reopen itself stands.
func (s *PullRequestService) forgetReopenBlock(ctx context.Context, pr *model.PullRequest) {
	if pr.GitHubErrorKey == nil || *pr.GitHubErrorKey != keyPullReopenBlocked {
		return
	}
	if err := s.prs.ClearGitHubError(ctx, pr.ID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("pull_request_id", pr.ID.String()).
			Msg("clearing the reopen block of a pull request reopened in Weaver")
	}
}

// patchOnGitHub sends patch to pr's GitHub pull request. A failure is the
// keyed error to return, with a pull sync requested: nothing has changed in
// Weaver, and GitHub's side is known only when the error says it refused. With
// goneIsOK, GitHub's answer that the pull request or repository is gone (404
// or 410) is no failure: the caller records the change in Weaver alone. It
// does nothing for a pull request without a GitHub number, or when GitHub is
// not configured.
func (s *PullRequestService) patchOnGitHub(ctx context.Context, pr *model.PullRequest, patch model.GitHubPullPatch, goneIsOK bool) error {
	if !s.writtenToGitHub(pr) {
		return nil
	}
	repo, err := s.repos.GetByID(ctx, pr.RepositoryID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return pullRequestNoRepository()
		}
		return fmt.Errorf("loading the pull request's repository: %w", err)
	}
	_, err = s.github.Patch(ctx, repo, *pr.GitHubNumber, patch)
	switch {
	case err == nil:
		return nil
	case goneIsOK && errors.Is(err, vcs.ErrNotFound):
		return nil
	}
	return s.githubCallFailed(ctx, pr, err, githubWriteError(err), keyGitHubUnconfirmed,
		"GitHub did not confirm a pull request change")
}

// syncAfterFailedRecord requests a pull sync after Weaver failed to record a
// change that was sent to GitHub first, so the worker's mirror step brings
// Weaver to what GitHub holds.
func (s *PullRequestService) syncAfterFailedRecord(ctx context.Context, pr *model.PullRequest) {
	if s.writtenToGitHub(pr) {
		s.requestPullSync(ctx, pr.RepositoryID)
	}
}

// writtenToGitHub says whether a change to pr goes to GitHub first.
func (s *PullRequestService) writtenToGitHub(pr *model.PullRequest) bool {
	return pr.GitHubNumber != nil && s.github != nil
}

// linkTarget loads the pull request for a write and the project's item to
// link to it or unlink from it. An item of another project is
// model.ErrNotFound.
func (s *PullRequestService) linkTarget(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number, itemNumber int) (*model.PullRequest, *model.WorkItem, error) {
	project, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, nil, err
	}
	item, err := s.items.GetByProjectAndNumber(ctx, project.ID, itemNumber)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, nil, model.ErrNotFound
		}
		return nil, nil, fmt.Errorf("resolving work item: %w", err)
	}
	return pr, item, nil
}

// LinkItem links one of the project's items to a pull request. It reports
// whether the link is new, and returns the pull request as it was loaded
// before the link, so a caller whose read after the link fails can still
// answer it; linking a linked item changes nothing.
func (s *PullRequestService) LinkItem(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number, itemNumber int) (bool, *model.PullRequest, error) {
	pr, item, err := s.linkTarget(ctx, info, projectKey, repoID, number, itemNumber)
	if err != nil {
		return false, nil, err
	}
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		ActorID:   &info.UserID,
		EventType: model.PullRequestEventItemLinked,
		Metadata:  map[string]any{"work_item_id": item.ID.String(), "item_number": item.ItemNumber},
	}
	linked, err := s.prs.LinkItem(ctx, pr.ID, item.ID, &info.UserID, ev)
	if err != nil {
		return false, nil, fmt.Errorf("linking pull request item: %w", err)
	}
	if linked {
		s.recordItemEvent(ctx, info, item.ID, model.WorkItemEventPullRequestLinked, pr, pr.RepositoryName)
	}
	return linked, pr, nil
}

// UnlinkItem removes an item's link to a pull request. The item the session
// belongs to cannot be unlinked (409), and an item that is not linked is
// model.ErrNotFound.
func (s *PullRequestService) UnlinkItem(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number, itemNumber int) error {
	pr, item, err := s.linkTarget(ctx, info, projectKey, repoID, number, itemNumber)
	if err != nil {
		return err
	}
	// The repository's UnlinkItem answers false for both "not linked" and "the
	// session's item", so the links say which.
	links, err := s.prs.Items(ctx, pr.ID)
	if err != nil {
		return fmt.Errorf("loading pull request items: %w", err)
	}
	linked := false
	for _, l := range links {
		if l.WorkItemID != item.ID {
			continue
		}
		if l.SessionItem {
			return model.NewKeyedError(model.ErrConflict, "pull_request_session_item",
				"the session's item stays linked to its pull request", nil)
		}
		linked = true
	}
	if !linked {
		return model.ErrNotFound
	}
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		ActorID:   &info.UserID,
		EventType: model.PullRequestEventItemUnlinked,
		Metadata:  map[string]any{"work_item_id": item.ID.String(), "item_number": item.ItemNumber},
	}
	removed, err := s.prs.UnlinkItem(ctx, pr.ID, item.ID, ev)
	if err != nil {
		return fmt.Errorf("unlinking pull request item: %w", err)
	}
	if !removed {
		return model.ErrNotFound // unlinked at the same moment by someone else
	}
	s.recordItemEvent(ctx, info, item.ID, model.WorkItemEventPullRequestUnlinked, pr, pr.RepositoryName)
	return nil
}

// ListEvents returns a pull request's timeline events, oldest first.
func (s *PullRequestService) ListEvents(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) ([]model.PullRequestEvent, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, false)
	if err != nil {
		return nil, err
	}
	events, err := s.prs.Events(ctx, pr.ID)
	if err != nil {
		return nil, fmt.Errorf("listing pull request events: %w", err)
	}
	return events, nil
}
