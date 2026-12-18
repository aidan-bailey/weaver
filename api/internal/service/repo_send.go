package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// RepoSendReader reads the hosted copy for a send (gitmirror.Reader). It is
// RepoCodeReader's reads plus the four a send needs.
type RepoSendReader interface {
	Exists(repoID uuid.UUID) bool
	HasLayout(repoID uuid.UUID) bool
	BranchTips(ctx context.Context, repoID uuid.UUID, branch string) (local, upstream string, err error)
	AheadBehind(ctx context.Context, repoID uuid.UUID, upstream, local string) (ahead, behind int, err error)
	Commits(ctx context.Context, repoID uuid.UUID, base, head string) (model.CodeCommitList, error)
	NewBranchCommits(ctx context.Context, repoID uuid.UUID, head string) (model.CodeCommitList, int, error)
}

// RepoSendStore records requests to send (*repository.RepoSendRepository).
// Create reports a send of the branch that is already pending or sending as an
// error wrapping model.ErrConflict; Latest reports none as model.ErrNotFound.
type RepoSendStore interface {
	Create(ctx context.Context, s *model.RepoSend) error
	Latest(ctx context.Context, repoID uuid.UUID, branch string) (*model.RepoSend, error)
}

// RepoSendInstallations finds a namespace's active granted GitHub App
// installation for an owner (*repository.GitHubInstallationRepository).
type RepoSendInstallations interface {
	FindActiveGrantedInstallation(ctx context.Context, namespaceID uuid.UUID, owner string) (*model.GitHubInstallation, error)
}

// RepoSendDeps are the collaborators of RepoSendService. A nil Reader means
// mirroring is off; a nil Installations means the GitHub App is not configured.
// A nil interface only: do not store a nil *gitmirror.Reader here.
type RepoSendDeps struct {
	Repos            RepoCodeRepos
	NamespaceMembers RepoCodeNamespaceMembers
	ProjectAccess    RepoCodeProjectAccess
	Mirrors          RepoCodeMirrors
	Reader           RepoSendReader
	Sends            RepoSendStore
	Installations    RepoSendInstallations
}

// RepoSendService says how a branch of a repository's hosted copy stands
// against GitHub's, and checks and records a request to send it. It pushes
// nothing: the worker does, from the record this makes.
type RepoSendService struct {
	repos         RepoCodeRepos
	members       RepoCodeNamespaceMembers
	access        RepoCodeProjectAccess
	mirrors       RepoCodeMirrors
	reader        RepoSendReader
	sends         RepoSendStore
	installations RepoSendInstallations
}

// NewRepoSendService creates a RepoSendService.
func NewRepoSendService(d RepoSendDeps) *RepoSendService {
	return &RepoSendService{
		repos:         d.Repos,
		members:       d.NamespaceMembers,
		access:        d.ProjectAccess,
		mirrors:       d.Mirrors,
		reader:        d.Reader,
		sends:         d.Sends,
		installations: d.Installations,
	}
}

// repoSendMaxCommits is how many commits a state lists.
const repoSendMaxCommits = 50

// fullCommitPattern is a full object ID as the reader returns it.
var fullCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// RepoSendState is how a branch stands against GitHub's. Commit,
// UpstreamCommit and Relation are "" where the answer has null.
type RepoSendState struct {
	Branch           string
	Commit           string
	UpstreamCommit   string
	Relation         string
	Ahead, Behind    int
	Commits          []model.CodeCommit
	CommitsTruncated bool
	SyncedAt         *time.Time
	MaySend          bool
	Blocked          string // an error key, or ""
	Send             *model.RepoSend

	// branchMissing is set when Weaver has no such branch; State refuses it
	// and Request reads it as a branch that moved.
	branchMissing bool
}

// State reports how branch stands against GitHub's, for any caller who may
// read the repository. A repository that is not a GitHub one, or whose copy is
// not synced, comes back with only Blocked set.
func (s *RepoSendService) State(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, branch string) (*RepoSendState, error) {
	repo, reach, err := resolveRepoAccess(ctx, s.repos, s.members, s.access, info, repoID)
	if err != nil {
		return nil, err
	}
	if s.reader == nil {
		return nil, errSendMirrorUnavailable()
	}
	if err := validateSendBranch(branch); err != nil {
		return nil, err
	}
	maySend, err := s.maySend(ctx, info, repo, reach)
	if err != nil {
		return nil, err
	}
	st, err := s.compute(ctx, repo, branch, true)
	if err != nil {
		return nil, err
	}
	if st.branchMissing {
		return nil, errSendBranchNotFound()
	}
	st.MaySend = maySend
	return st, nil
}

// RepoSendInput is what a caller asks to send: the branch, and the commits
// they saw in State. UpstreamCommit is nil when GitHub had no such branch.
type RepoSendInput struct {
	Branch         string
	Commit         string
	UpstreamCommit *string
}

// Request checks that the caller may send the branch and that it still stands
// as they saw it, then records a pending send for the worker. The refusals come
// in the order of the spec's table, and a refused request records nothing.
func (s *RepoSendService) Request(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, in RepoSendInput) (*model.RepoSend, error) {
	if info.KeyType != "" {
		return nil, sendRefusal(model.ErrForbidden, model.SendErrRequiresSignIn)
	}
	repo, reach, err := resolveRepoAccess(ctx, s.repos, s.members, s.access, info, repoID)
	if err != nil {
		return nil, err
	}
	may, err := s.maySend(ctx, info, repo, reach)
	if err != nil {
		return nil, err
	}
	if !may {
		return nil, model.ErrForbidden
	}
	if s.reader == nil {
		return nil, errSendMirrorUnavailable()
	}
	if err := validateSendBranch(in.Branch); err != nil {
		return nil, err
	}
	if !fullCommitPattern.MatchString(in.Commit) {
		return nil, fmt.Errorf("commit must be a full 40-character commit hash: %w", model.ErrValidation)
	}
	if in.UpstreamCommit != nil && !fullCommitPattern.MatchString(*in.UpstreamCommit) {
		return nil, fmt.Errorf("upstream_commit must be a full 40-character commit hash: %w", model.ErrValidation)
	}

	st, err := s.compute(ctx, repo, in.Branch, false)
	if err != nil {
		return nil, err
	}
	// The reasons that come before the branch is compared with what the caller saw.
	switch st.Blocked {
	case model.SendErrProviderUnsupported, model.SendErrNotSynced, model.SendErrNoCredential, model.SendErrInProgress:
		return nil, sendRefusal(model.ErrConflict, st.Blocked)
	}
	if st.branchMissing || st.Commit != in.Commit {
		return nil, sendRefusal(model.ErrConflict, model.SendErrBranchMoved)
	}
	if (in.UpstreamCommit == nil) != (st.UpstreamCommit == "") || (in.UpstreamCommit != nil && *in.UpstreamCommit != st.UpstreamCommit) {
		return nil, sendRefusal(model.ErrConflict, model.SendErrUpstreamMoved)
	}
	if st.Blocked != "" {
		return nil, sendRefusal(model.ErrConflict, st.Blocked)
	}

	send, raced, err := s.record(ctx, repoID, in.Branch, st, &info.UserID, nil)
	if err != nil {
		return nil, err
	}
	if raced {
		return nil, sendRefusal(model.ErrConflict, model.SendErrInProgress)
	}
	return send, nil
}

// Relation is the branch's relation to GitHub's (model.SendRelation*), "" when
// Weaver has no such branch or the repository cannot be compared, and the first
// block that stops a send (a model.SendErr* key), "" when none. It checks no
// caller: the pull request path, which has none, reads it.
func (s *RepoSendService) Relation(ctx context.Context, repo *model.SourceRepo, branch string) (relation, blocked string, err error) {
	if s.reader == nil {
		return "", "", errSendMirrorUnavailable()
	}
	if err := validateSendBranch(branch); err != nil {
		return "", "", err
	}
	st, err := s.compute(ctx, repo, branch, false)
	if err != nil {
		return "", "", err
	}
	return st.Relation, st.Blocked, nil
}

// RequestForPullRequest requests a send of pr's head branch at pr's stored head,
// for the pull request's author. It checks no caller and keeps every other
// refusal of Request. A send already pending or sending for the branch is not an
// error: it answers (nil, nil), as does a create that loses the race to one.
// A pull request of another repository is an error: it never sends repo's
// branch. A head branch that is the pull request's base or the repository's
// default branch is refused with pull_request_already_on_base: this path never
// pushes a base, whatever the stored row says.
func (s *RepoSendService) RequestForPullRequest(ctx context.Context, repo *model.SourceRepo, pr *model.PullRequest) (*model.RepoSend, error) {
	if pr.RepositoryID != repo.ID {
		return nil, fmt.Errorf("pull request %s belongs to repository %s, not %s", pr.ID, pr.RepositoryID, repo.ID)
	}
	if pr.HeadBranch == pr.BaseBranch || (repo.DefaultBranch != nil && pr.HeadBranch == *repo.DefaultBranch) {
		return nil, pullRequestAlreadyOnBase(pr.HeadBranch)
	}
	if s.reader == nil {
		return nil, errSendMirrorUnavailable()
	}
	if err := validateSendBranch(pr.HeadBranch); err != nil {
		return nil, err
	}
	st, err := s.compute(ctx, repo, pr.HeadBranch, false)
	if err != nil {
		return nil, err
	}
	switch st.Blocked {
	case model.SendErrProviderUnsupported, model.SendErrNotSynced, model.SendErrNoCredential:
		return nil, sendRefusal(model.ErrConflict, st.Blocked)
	case model.SendErrInProgress:
		return nil, nil
	}
	if st.branchMissing || pr.HeadCommit == nil || st.Commit != *pr.HeadCommit {
		return nil, sendRefusal(model.ErrConflict, model.SendErrBranchMoved)
	}
	if st.Blocked != "" {
		return nil, sendRefusal(model.ErrConflict, st.Blocked)
	}
	send, raced, err := s.record(ctx, repo.ID, pr.HeadBranch, st, pr.AuthorID, &pr.ID)
	if err != nil || raced {
		return nil, err
	}
	return send, nil
}

// LatestSend is the branch's latest send, nil when it has none.
func (s *RepoSendService) LatestSend(ctx context.Context, repoID uuid.UUID, branch string) (*model.RepoSend, error) {
	latest, err := s.sends.Latest(ctx, repoID, branch)
	if errors.Is(err, model.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading the branch's latest send: %w", err)
	}
	return latest, nil
}

// record stores a pending send of the commit st computed, expecting GitHub's tip
// to be the one st read. raced is true when a send of the branch was requested
// between the check and the insert (the index allows one active send a branch);
// nothing is recorded then.
func (s *RepoSendService) record(ctx context.Context, repoID uuid.UUID, branch string, st *RepoSendState, requestedBy, pullRequestID *uuid.UUID) (send *model.RepoSend, raced bool, err error) {
	send = &model.RepoSend{
		RepositoryID:  repoID,
		Branch:        branch,
		Commit:        st.Commit,
		State:         model.RepoSendPending,
		RequestedBy:   requestedBy,
		PullRequestID: pullRequestID,
	}
	if st.UpstreamCommit != "" {
		upstream := st.UpstreamCommit
		send.ExpectedUpstream = &upstream
	}
	if err := s.sends.Create(ctx, send); err != nil {
		if errors.Is(err, model.ErrConflict) {
			return nil, true, nil
		}
		return nil, false, fmt.Errorf("recording send: %w", err)
	}
	// Create leaves the requester's display name unset; the answer shows it, so
	// read the row back the way State does. The send is recorded either way:
	// a failed read answers with the row as created.
	latest, err := s.sends.Latest(ctx, repoID, branch)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("send_id", send.ID.String()).Msg("reading back the requested send failed; answering with the row as created")
		return send, false, nil
	}
	if latest.ID == send.ID {
		return latest, false, nil
	}
	return send, false, nil
}

// maySend reports whether the caller may press Send: signed in with a browser
// session, and a system admin or an owner or admin of the repository's
// namespace.
func (s *RepoSendService) maySend(ctx context.Context, info *model.AuthInfo, repo *model.SourceRepo, reach repoReach) (bool, error) {
	if info.KeyType != "" {
		return false, nil
	}
	if reach == reachAdmin {
		return true, nil
	}
	member, err := s.members.GetByNamespaceAndUser(ctx, repo.NamespaceID, info.UserID)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking namespace role: %w", err)
	}
	return member.Role == model.NamespaceRoleOwner || member.Role == model.NamespaceRoleAdmin, nil
}

// compute works out a branch's state for a repository the caller may read. State
// and Request both use it, so they cannot disagree about a relation or a
// block. withCommits asks for the commits a send would add, which a request has
// no use for. The first reason that applies, in the spec's order, is Blocked.
func (s *RepoSendService) compute(ctx context.Context, repo *model.SourceRepo, branch string, withCommits bool) (*RepoSendState, error) {
	st := &RepoSendState{Branch: branch}
	if repo.Provider != model.SourceRepoProviderGitHub {
		st.Blocked = model.SendErrProviderUnsupported
		return st, nil
	}
	syncedAt, synced, err := s.synced(ctx, repo.ID)
	if err != nil {
		return nil, err
	}
	if !synced {
		st.Blocked = model.SendErrNotSynced
		return st, nil
	}
	st.SyncedAt = syncedAt

	// The reasons that need no read of the branch, in the spec's order.
	hasCredential, err := s.hasCredential(ctx, repo)
	if err != nil {
		return nil, err
	}
	latest, err := s.sends.Latest(ctx, repo.ID, branch)
	switch {
	case errors.Is(err, model.ErrNotFound):
		latest = nil
	case err != nil:
		return nil, fmt.Errorf("loading the branch's latest send: %w", err)
	}
	switch {
	case !hasCredential:
		st.Blocked = model.SendErrNoCredential
	case latest != nil && (latest.State == model.RepoSendPending || latest.State == model.RepoSendSending):
		st.Blocked = model.SendErrInProgress
	}

	local, upstream, err := s.reader.BranchTips(ctx, repo.ID, branch)
	if errors.Is(err, gitmirror.ErrMirrorMissing) {
		// The copy vanished after the check above.
		return &RepoSendState{Branch: branch, Blocked: model.SendErrNotSynced}, nil
	}
	if err != nil {
		return nil, mapRepoCodeError(fmt.Errorf("reading branch tips: %w", err))
	}
	if local == "" {
		st.branchMissing = true
		return st, nil
	}
	st.Commit, st.UpstreamCommit, st.Send = local, upstream, latest
	if err := s.relate(ctx, repo.ID, st, withCommits); err != nil {
		return nil, err
	}

	if st.Blocked != "" {
		return st, nil
	}
	switch st.Relation {
	case model.SendRelationDiverged:
		st.Blocked = model.SendErrDiverged
	case model.SendRelationSame, model.SendRelationBehind:
		st.Blocked = model.SendErrNothingToSend
	}
	return st, nil
}

// relate fills in how Weaver's branch (st.Commit) stands against GitHub's
// (st.UpstreamCommit), with the counts and, when asked, the commits a send
// would add.
func (s *RepoSendService) relate(ctx context.Context, repoID uuid.UUID, st *RepoSendState, withCommits bool) error {
	switch {
	case st.UpstreamCommit == "":
		st.Relation = model.SendRelationNew
		if !withCommits {
			return nil
		}
		list, count, err := s.reader.NewBranchCommits(ctx, repoID, st.Commit)
		if err != nil {
			return mapRepoCodeError(fmt.Errorf("listing a new branch's commits: %w", err))
		}
		st.Ahead = count
		st.setCommits(list)
	case st.UpstreamCommit == st.Commit:
		st.Relation = model.SendRelationSame
	default:
		ahead, behind, err := s.reader.AheadBehind(ctx, repoID, st.UpstreamCommit, st.Commit)
		if err != nil {
			return mapRepoCodeError(fmt.Errorf("counting ahead and behind: %w", err))
		}
		st.Ahead, st.Behind = ahead, behind
		switch {
		case ahead > 0 && behind > 0:
			st.Relation = model.SendRelationDiverged
		case ahead > 0:
			st.Relation = model.SendRelationAhead
		case behind > 0:
			st.Relation = model.SendRelationBehind
		default:
			st.Relation = model.SendRelationSame
		}
		if st.Relation == model.SendRelationAhead && withCommits {
			list, err := s.reader.Commits(ctx, repoID, st.UpstreamCommit, st.Commit)
			if err != nil {
				return mapRepoCodeError(fmt.Errorf("listing the commits to send: %w", err))
			}
			st.setCommits(list)
		}
	}
	return nil
}

// setCommits keeps the newest repoSendMaxCommits of list and says whether
// the send adds more than were kept.
func (st *RepoSendState) setCommits(list model.CodeCommitList) {
	commits := list.Commits
	if len(commits) > repoSendMaxCommits {
		commits = commits[:repoSendMaxCommits]
	}
	st.Commits = commits
	st.CommitsTruncated = list.Truncated || st.Ahead > len(commits)
}

// synced reports whether the copy can be sent from, and when it last synced
// successfully: it has a mirror status other than none, has synced at least
// once, exists on disk and is in the fork layout.
func (s *RepoSendService) synced(ctx context.Context, repoID uuid.UUID) (*time.Time, bool, error) {
	statuses, err := s.mirrors.Statuses(ctx, []uuid.UUID{repoID})
	if err != nil {
		return nil, false, fmt.Errorf("loading mirror status: %w", err)
	}
	st, ok := statuses[repoID]
	if !ok || st.Status == model.MirrorStatusNone || st.Status == "" || st.LastSyncedAt == nil {
		return nil, false, nil
	}
	if !s.reader.Exists(repoID) || !s.reader.HasLayout(repoID) {
		return nil, false, nil
	}
	return st.LastSyncedAt, true, nil
}

// hasCredential reports whether Weaver has something to send with: the
// repository's own token, else an active granted GitHub App installation for
// its owner, in the order workers.RepoCredentials.Resolve tries them. It
// checks that one exists, not that it can still write.
func (s *RepoSendService) hasCredential(ctx context.Context, repo *model.SourceRepo) (bool, error) {
	if repo.HasToken() {
		return true, nil
	}
	if s.installations == nil {
		return false, nil
	}
	owner, ok := vcs.GitHubOwner(repo.URL)
	if !ok {
		return false, nil
	}
	_, err := s.installations.FindActiveGrantedInstallation(ctx, repo.NamespaceID, owner)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("finding github app installation for repository %s: %w", repo.ID, err)
	}
	return true, nil
}

// validateSendBranch refuses a name the reader would refuse, and a leading '+',
// which a refspec would read as a force.
func validateSendBranch(branch string) error {
	if err := gitmirror.ValidateRef(branch); err != nil || branch[0] == '+' {
		return model.NewKeyedError(model.ErrValidation, "invalid_ref", "invalid ref", nil)
	}
	return nil
}

func errSendMirrorUnavailable() error {
	return model.NewKeyedError(model.ErrUnavailable, "mirror_unavailable", "repository mirroring is not available", nil)
}

func errSendBranchNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, model.SendErrBranchNotFound, "Weaver has no such branch.", nil)
}

// sendMessages are the English texts of the send error keys.
var sendMessages = map[string]string{
	model.SendErrRequiresSignIn:      "Sending to GitHub needs you signed in to Weaver. An API key can't do it.",
	model.SendErrProviderUnsupported: "Weaver can send only to GitHub repositories.",
	model.SendErrNotSynced:           "Weaver has no synced copy of this repository yet.",
	model.SendErrNoCredential:        "This repository has no token and no GitHub App installation, so Weaver has nothing to send with. Add a token with write access in the repository's settings.",
	model.SendErrInProgress:          "A send of this branch is already under way.",
	model.SendErrBranchMoved:         "The branch changed in Weaver since you opened this. Check it again.",
	model.SendErrUpstreamMoved:       "GitHub's branch changed since Weaver last synced. Weaver is syncing now; check again in a moment.",
	model.SendErrDiverged:            "GitHub's branch has commits Weaver's doesn't. Merge GitHub's branch in first.",
	model.SendErrNothingToSend:       "GitHub already has everything on this branch.",
}

// sendRefusal is the keyed error for one of the keys in sendMessages.
func sendRefusal(sentinel error, key string) error {
	return model.NewKeyedError(sentinel, key, sendMessages[key], nil)
}
