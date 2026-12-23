package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// LoomWorkspaceClient is the part of loom's integration API the workspace
// service calls (*loom.Client).
type LoomWorkspaceClient interface {
	Workspaces(ctx context.Context) ([]loom.Workspace, error)
	EnsureWorkspace(ctx context.Context, repoID uuid.UUID, retry bool) (loom.WorkspaceSetup, error)
	SetWorkspaceOrigin(ctx context.Context, repoID uuid.UUID, workspace, target string) (loom.OriginMove, error)
}

// LoomSetupStore keeps each repository's loom set-up state
// (*repository.LoomSetupRepository).
type LoomSetupStore interface {
	Request(ctx context.Context, repoID uuid.UUID, retry bool) error
	Get(ctx context.Context, repoID uuid.UUID) (*model.LoomSetup, error)
	Clear(ctx context.Context, repoID uuid.UUID) error
	ListDue(ctx context.Context, now time.Time, limit int) ([]model.LoomSetup, error)
	RecordCloning(ctx context.Context, repoID uuid.UUID, next time.Time) error
	RecordFailed(ctx context.Context, repoID uuid.UUID, key, detail string, countAttempt bool, next time.Time) error
	Complete(ctx context.Context, repoID uuid.UUID, workspace string) (bool, error)
	Postpone(ctx context.Context, repoID uuid.UUID, next time.Time) error
}

// LoomWorkspaceUsers finds the Loom Agent's user.
type LoomWorkspaceUsers interface {
	GetByEmail(ctx context.Context, email string) (*model.User, error)
}

// LoomWorkspaceDeps groups LoomWorkspaceService's dependencies.
type LoomWorkspaceDeps struct {
	Loom           LoomWorkspaceClient // nil when loom is not configured
	Repos          RepoCodeRepos
	Namespaces     SourceRepoNamespaceLookup
	NSMembers      SourceRepoNamespaceMembers
	Access         RepoWriteProjectAccess
	Mirrors        SourceRepoMirrors
	Setups         LoomSetupStore
	Users          LoomWorkspaceUsers
	AgentUserEmail string
	Hosting        bool             // Weaver hosts copies of repositories (MIRROR_DIR is set); loom clones from them
	Now            func() time.Time // nil = time.Now
}

// LoomWorkspaceService answers what a repository's loom workspace is cloned
// from, asks for a workspace to be set up, and moves a workspace's origin.
type LoomWorkspaceService struct {
	d LoomWorkspaceDeps
}

// NewLoomWorkspaceService creates a LoomWorkspaceService.
func NewLoomWorkspaceService(d LoomWorkspaceDeps) *LoomWorkspaceService {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &LoomWorkspaceService{d: d}
}

// What a repository's workspace is cloned from.
const (
	RepoOriginWeaver    = "weaver"     // Weaver's copy of this repository
	RepoOriginGitHub    = "github"     // some other remote, the repository's own host
	RepoOriginOtherCopy = "other_copy" // Weaver's copy of a different repository
	RepoOriginNone      = "none"       // no origin remote
	RepoOriginUnknown   = "unknown"    // loom did not say, or could not be asked
)

// LoomSetupView is a repository's pending, cloning or failed set-up; every
// field is nil when none is wanted.
type LoomSetupView struct {
	State  *string    // pending, cloning, failed; nil when none
	Error  *string    // an error key
	Detail *string    // loom's own text
	At     *time.Time // the last attempt
}

// LoomRepoState is what the repository settings show about loom.
type LoomRepoState struct {
	Workspace *string
	Origin    *string // one of RepoOrigin*; nil with no workspace
	Setup     LoomSetupView
	Warning   string // loom's caveat on a move that went through
}

// The worker's loom.workspaces task.
const (
	loomWorkspaceBudget   = time.Minute // one loom.workspaces run
	loomWorkspaceBatch    = 20
	loomSetupPoll         = 15 * time.Second // a pending or cloning repository is asked about this often: under the task's 30 s interval, so the next run finds it due
	loomSetupRetryFloor   = 10 * time.Minute // a failed one is retried no sooner
	loomSetupRetryCeiling = 6 * time.Hour
	loomSetupUnsupported  = time.Hour // an older loom is asked again this often
)

// loomSetupBackoff is loomSetupRetryFloor doubled per earlier failure, capped
// at loomSetupRetryCeiling.
func loomSetupBackoff(attempts int) time.Duration {
	d := loomSetupRetryFloor
	for i := 0; i < attempts && d < loomSetupRetryCeiling; i++ {
		d *= 2
	}
	return min(d, loomSetupRetryCeiling)
}

// --- errors ---

func errLoomWorkspaceSetupUnsupported() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_workspace_setup_unsupported",
		"this loom cannot set up workspaces for Weaver; update loom", nil)
}

func errLoomOriginUnconfirmed() error {
	return model.NewKeyedError(model.ErrUnavailable, "loom_origin_unconfirmed",
		"loom didn't confirm the move; it may still be running, check again in a minute", nil)
}

func errLoomAgentNoRepoAccess() error {
	return model.NewKeyedError(model.ErrConflict, "loom_agent_no_repo_access",
		"the Loom Agent can't push to this repository; add it as a member of a project that uses it", nil)
}

func errLoomRepoNotSynced() error {
	return model.NewKeyedError(model.ErrConflict, "loom_repo_not_synced",
		"Weaver's copy of this repository has not synced yet", nil)
}

func errLoomSetupHasWorkspace() error {
	return model.NewKeyedError(model.ErrConflict, "loom_setup_has_workspace",
		"this repository already has a loom workspace", nil)
}

func errLoomHostingOff() error {
	return model.NewKeyedError(model.ErrConflict, "loom_hosting_off",
		"Weaver does not host copies of repositories (MIRROR_DIR is unset), so loom cannot clone from it", nil)
}

func errLoomOriginTargetInvalid() error {
	return model.NewKeyedError(model.ErrValidation, "loom_origin_target_invalid",
		"the target must be weaver or github", nil)
}

// --- methods ---

// State reports the repository's workspace, what it is cloned from and any
// set-up in flight. A loom that cannot be asked makes the origin unknown; it
// is never an error.
func (s *LoomWorkspaceService) State(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*LoomRepoState, error) {
	repo, err := s.repoFor(ctx, info, slug, repoID)
	if err != nil {
		return nil, err
	}
	return s.stateOf(ctx, repo)
}

// RequestSetup asks for a workspace to be set up for a repository that has
// none (and retries a failed set-up). The worker calls loom, not this method.
func (s *LoomWorkspaceService) RequestSetup(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*LoomRepoState, error) {
	repo, err := s.repoFor(ctx, info, slug, repoID)
	if err != nil {
		return nil, err
	}
	if workspaceOf(repo) != "" {
		return nil, errLoomSetupHasWorkspace()
	}
	if !s.d.Hosting {
		return nil, errLoomHostingOff()
	}
	if err := s.d.Setups.Request(ctx, repoID, true); err != nil {
		return nil, fmt.Errorf("requesting loom set-up: %w", err)
	}
	return s.stateOf(ctx, repo)
}

// MoveOrigin has loom point the repository's workspace at target (weaver or
// github) and answers the state read again from loom, with loom's warning.
func (s *LoomWorkspaceService) MoveOrigin(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID, target string) (*LoomRepoState, error) {
	repo, err := s.repoFor(ctx, info, slug, repoID)
	if err != nil {
		return nil, err
	}
	if target != loom.TargetWeaver && target != loom.TargetGitHub {
		return nil, errLoomOriginTargetInvalid()
	}
	workspace := workspaceOf(repo)
	if workspace == "" {
		return nil, errAgentRepoNoWorkspace()
	}
	if target == loom.TargetWeaver {
		if !s.d.Hosting {
			return nil, errLoomHostingOff()
		}
		if err := s.checkMoveToWeaver(ctx, repoID); err != nil {
			return nil, err
		}
	}
	move, err := s.d.Loom.SetWorkspaceOrigin(ctx, repoID, workspace, target)
	if err != nil {
		return nil, moveOriginError(err)
	}
	// The origin in loom's answer can be empty; the list is the truth.
	st, err := s.stateOf(ctx, repo)
	if err != nil {
		return nil, err
	}
	st.Warning = move.Warning
	return st, nil
}

// checkMoveToWeaver refuses a move to Weaver's copy that loom could not
// clone from or push to.
func (s *LoomWorkspaceService) checkMoveToWeaver(ctx context.Context, repoID uuid.UUID) error {
	statuses, err := s.d.Mirrors.Statuses(ctx, []uuid.UUID{repoID})
	if err != nil {
		return fmt.Errorf("reading the mirror status: %w", err)
	}
	if m, ok := statuses[repoID]; !ok || m.LastSyncedAt == nil {
		return errLoomRepoNotSynced()
	}
	key, err := s.agentMayPush(ctx, repoID)
	if err != nil {
		return err
	}
	switch key {
	case "":
		return nil
	case "agent_user_missing":
		return errAgentUserMissing()
	default:
		return errLoomAgentNoRepoAccess()
	}
}

// moveOriginError maps an error from loom's origin move. A failure after the
// request went out may still have moved the origin, so it is "unconfirmed".
func moveOriginError(err error) error {
	switch {
	case errors.Is(err, loom.ErrWorkspaceSetupUnsupported):
		return errLoomWorkspaceSetupUnsupported()
	case errors.Is(err, loom.ErrNotSent): // an ErrUnreachable that sent nothing: checked first
		return loomError(err)
	case errors.Is(err, loom.ErrUnreachable), errors.Is(err, loom.ErrInvalidBody):
		return errLoomOriginUnconfirmed()
	default:
		return loomError(err)
	}
}

// Advance is the worker's loom.workspaces task: it asks loom about each due
// set-up, up to loomWorkspaceBatch of them and for at most loomWorkspaceBudget,
// and records the answer. Only a failure to list the due set-ups is an error;
// a loom that is down or too old ends the run quietly.
func (s *LoomWorkspaceService) Advance(ctx context.Context) error {
	if s.d.Loom == nil {
		return nil
	}
	start := s.d.Now()
	rows, err := s.d.Setups.ListDue(ctx, start, loomWorkspaceBatch)
	if err != nil {
		return fmt.Errorf("listing due loom set-ups: %w", err)
	}
	deadline := start.Add(loomWorkspaceBudget)
	for _, row := range rows {
		if ctx.Err() != nil || !s.d.Now().Before(deadline) {
			return nil
		}
		if stop := s.advanceOne(ctx, row); stop {
			return nil
		}
	}
	return nil
}

// advanceOne asks loom about one due set-up and records the answer. It
// reports whether the run should stop: every other row would get the same
// answer from a loom that is down, too old or refusing the token.
func (s *LoomWorkspaceService) advanceOne(ctx context.Context, row model.LoomSetup) (stop bool) {
	logger := log.Ctx(ctx).With().Str("repository_id", row.RepoID.String()).Logger()
	record := func(what string, err error) {
		if err != nil {
			logger.Error().Err(err).Msg("recording a loom set-up " + what)
		}
	}
	key, err := s.agentMayPush(ctx, row.RepoID)
	if err != nil {
		logger.Error().Err(err).Msg("checking the Loom Agent's access for a loom set-up")
		return false
	}
	if key != "" {
		record("failure", s.d.Setups.RecordFailed(ctx, row.RepoID, key, "", false, s.d.Now().Add(loomSetupPoll)))
		return false
	}
	answer, err := s.d.Loom.EnsureWorkspace(ctx, row.RepoID, row.Retry || row.State == model.LoomSetupFailed)
	var rejected *loom.RejectedError
	switch {
	case errors.As(err, &rejected):
		record("refusal", s.d.Setups.RecordFailed(ctx, row.RepoID, "loom_setup_refused", rejected.Message, true, s.d.Now().Add(loomSetupBackoff(row.Attempts))))
	case errors.Is(err, loom.ErrWorkspaceSetupUnsupported):
		record("failure", s.d.Setups.RecordFailed(ctx, row.RepoID, "loom_workspace_setup_unsupported", "", false, s.d.Now().Add(loomSetupUnsupported)))
		return true
	case errors.Is(err, loom.ErrUnauthorized), errors.Is(err, loom.ErrUnreachable):
		logger.Warn().Err(err).Msg("loom cannot be asked to set up workspaces; trying again next run")
		return true
	case err != nil:
		logger.Error().Err(err).Msg("asking loom to set up a workspace")
		// Such an answer won't heal in a poll, and a row left first in line
		// would be re-asked every run, starving the rest of the batch.
		record("postponement", s.d.Setups.Postpone(ctx, row.RepoID, s.d.Now().Add(loomSetupRetryFloor)))
	case answer.State == loom.SetupReady && answer.Workspace != "":
		set, err := s.d.Setups.Complete(ctx, row.RepoID, answer.Workspace)
		if err != nil {
			logger.Error().Err(err).Str("workspace", answer.Workspace).Msg("completing a loom set-up")
			return false
		}
		logger.Info().Str("workspace", answer.Workspace).Bool("set", set).Msg("loom workspace set up")
	case answer.State == loom.SetupCloning:
		record("clone", s.d.Setups.RecordCloning(ctx, row.RepoID, s.d.Now().Add(loomSetupPoll)))
	case answer.State == loom.SetupFailed:
		record("failure", s.d.Setups.RecordFailed(ctx, row.RepoID, "loom_clone_failed", answer.Error, true, s.d.Now().Add(loomSetupBackoff(row.Attempts))))
	default:
		logger.Error().Str("state", answer.State).Str("workspace", answer.Workspace).Msg("loom answered a set-up with a state or workspace Weaver cannot use")
		record("postponement", s.d.Setups.Postpone(ctx, row.RepoID, s.d.Now().Add(loomSetupRetryFloor)))
	}
	return false
}

// agentMayPush reports whether the Loom Agent may push to the repository:
// "" when it may, else the error key ("agent_user_missing" or
// "loom_agent_no_repo_access").
func (s *LoomWorkspaceService) agentMayPush(ctx context.Context, repoID uuid.UUID) (string, error) {
	u, err := s.d.Users.GetByEmail(ctx, s.d.AgentUserEmail)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return "agent_user_missing", nil
		}
		return "", fmt.Errorf("looking up the agent user: %w", err)
	}
	if !u.IsActive {
		return "agent_user_missing", nil
	}
	agent := &model.AuthInfo{UserID: u.ID, Email: u.Email, GlobalRole: u.GlobalRole, Kind: u.Kind}
	_, canWrite, err := resolveRepoWriteAccess(ctx, s.d.Repos, s.d.NSMembers, s.d.Access, agent, repoID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return "loom_agent_no_repo_access", nil
		}
		return "", err
	}
	if !canWrite {
		return "loom_agent_no_repo_access", nil
	}
	return "", nil
}

// --- helpers ---

// repoFor checks loom is configured and the caller owns or administers the
// namespace, then loads the repository. A repository of another namespace is
// a bare model.ErrNotFound.
func (s *LoomWorkspaceService) repoFor(ctx context.Context, info *model.AuthInfo, slug string, repoID uuid.UUID) (*model.SourceRepo, error) {
	if s.d.Loom == nil {
		return nil, errLoomNotConfigured()
	}
	ns, err := resolveNamespace(ctx, s.d.Namespaces, s.d.NSMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
	if err != nil {
		return nil, err
	}
	repo, err := s.d.Repos.GetByID(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("loading source repository: %w", err)
	}
	if repo.NamespaceID != ns.ID {
		return nil, model.ErrNotFound
	}
	return repo, nil
}

func workspaceOf(repo *model.SourceRepo) string {
	if repo.LoomWorkspace == nil {
		return ""
	}
	return *repo.LoomWorkspace
}

// stateOf builds the repository's state: the workspace, its origin read from
// loom (unknown when loom can't say) and the set-up row.
func (s *LoomWorkspaceService) stateOf(ctx context.Context, repo *model.SourceRepo) (*LoomRepoState, error) {
	st := &LoomRepoState{}
	if ws := workspaceOf(repo); ws != "" {
		origin := RepoOriginUnknown
		list, err := s.d.Loom.Workspaces(ctx)
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("repository_id", repo.ID.String()).Msg("reading loom's workspaces for a repository's origin")
		} else {
			origin = repoOrigin(repo.ID, ws, list)
		}
		st.Workspace, st.Origin = &ws, &origin
	}
	setup, err := s.d.Setups.Get(ctx, repo.ID)
	switch {
	case err == nil:
		state := setup.State
		st.Setup = LoomSetupView{State: &state, Error: setup.ErrorKey, Detail: setup.Detail, At: setup.AttemptedAt}
	case errors.Is(err, model.ErrNotFound):
	default:
		return nil, fmt.Errorf("reading loom set-up: %w", err)
	}
	return st, nil
}

// repoOrigin maps loom's list to one repository's origin.
func repoOrigin(repoID uuid.UUID, workspace string, list []loom.Workspace) string {
	for _, w := range list {
		if w.Name != workspace {
			continue
		}
		if w.Origin == nil {
			return RepoOriginUnknown
		}
		switch w.Origin.Kind {
		case loom.OriginWeaver:
			if strings.EqualFold(w.Origin.RepositoryID, repoID.String()) {
				return RepoOriginWeaver
			}
			return RepoOriginOtherCopy
		case loom.OriginOther:
			return RepoOriginGitHub
		case loom.OriginNone:
			return RepoOriginNone
		}
		return RepoOriginUnknown
	}
	return RepoOriginUnknown
}
