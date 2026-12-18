package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
)

// PullRequestGitHubSession is GitHub for one repository's sync: one resolved
// credential, one request budget.
type PullRequestGitHubSession interface {
	ListOpenByHead(ctx context.Context, branch, base string) ([]model.GitHubPull, error)
	ListUpdated(ctx context.Context, etag string) (pulls []model.GitHubPull, newETag string, notModified bool, err error)
	Get(ctx context.Context, number int) (model.GitHubPull, error)
	Create(ctx context.Context, title, head, base, body string) (model.GitHubPull, error)
	Spent() bool // the budget is used up or the credential's reserve is reached: send nothing more
}

// PullRequestGitHubStore is what the sync reads and writes of pull requests
// (*repository.PullRequestRepository). SetGitHubOpened answers an error
// wrapping model.ErrAlreadyExists for a number another pull request of the
// repository holds; SetState answers model.ErrAlreadyExists for a reopen
// while the session has another open pull request.
type PullRequestGitHubStore interface {
	ListForGitHubSync(ctx context.Context, repoID uuid.UUID, closedSince time.Time) ([]model.PullRequest, error)
	SetMerged(ctx context.Context, id uuid.UUID, landedCommit string, mergedAt time.Time, ev *model.PullRequestEvent) (bool, error)
	SetState(ctx context.Context, id uuid.UUID, from, to string, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error)
	RecordGitHubState(ctx context.Context, id uuid.UUID, u model.PullRequestGitHubUpdate) error
	Items(ctx context.Context, prID uuid.UUID) ([]model.PullRequestItem, error)
	SetGitHubOpened(ctx context.Context, id uuid.UUID, number int, url, head string, ev *model.PullRequestEvent) (bool, error)
	SetGitHubError(ctx context.Context, id uuid.UUID, key, detail string, head *string, nextAttempt *time.Time) error
	ClearGitHubError(ctx context.Context, id uuid.UUID) error
}

// PullRequestSends is how the sync gets a pull request's branch to GitHub
// (*RepoSendService).
type PullRequestSends interface {
	Relation(ctx context.Context, repo *model.SourceRepo, branch string) (relation, blocked string, err error)
	RequestForPullRequest(ctx context.Context, repo *model.SourceRepo, pr *model.PullRequest) (*model.RepoSend, error)
	LatestSend(ctx context.Context, repoID uuid.UUID, branch string) (*model.RepoSend, error)
}

// PullRequestSyncMirror reads the hosted copy for the sync (gitmirror.Reader).
type PullRequestSyncMirror interface {
	Exists(repoID uuid.UUID) bool
	BranchTips(ctx context.Context, repoID uuid.UUID, branch string) (local, upstream string, err error)
	MergeBase(ctx context.Context, repoID uuid.UUID, a, b string) (string, error)
}

// PullRequestGitHubDeps are the collaborators of PullRequestGitHubService.
// Items, Projects, ItemMover and ItemWorkflows move the linked items of a
// merge the sync records. A nil MirrorSync or Log does nothing.
type PullRequestGitHubDeps struct {
	PullRequests  PullRequestGitHubStore
	Sends         PullRequestSends
	Mirror        PullRequestSyncMirror
	MirrorSync    PullRequestMirrorSync
	Items         PullRequestItems
	Projects      PullRequestProjects
	ItemMover     PullRequestItemMover
	ItemWorkflows PullRequestItemWorkflows
	Log           ActivityRecorder
	Now           func() time.Time // nil: time.Now
}

// PullRequestGitHubService holds the rules of the worker's pull request sync:
// getting each open pull request's branch to GitHub, creating or adopting its
// GitHub pull request, storing why a step failed, and reading GitHub's state
// back. It runs as the system: it records no actor and never runs a
// transition's actions.
type PullRequestGitHubService struct {
	prs        PullRequestGitHubStore
	sends      PullRequestSends
	mirror     PullRequestSyncMirror
	mirrorSync PullRequestMirrorSync
	moves      *mergedItemMover // as systemMergeActor, without the actions
	log        ActivityRecorder
	now        func() time.Time
}

// NewPullRequestGitHubService creates a PullRequestGitHubService.
func NewPullRequestGitHubService(d PullRequestGitHubDeps) *PullRequestGitHubService {
	now := d.Now
	if now == nil {
		now = time.Now
	}
	return &PullRequestGitHubService{
		prs:        d.PullRequests,
		sends:      d.Sends,
		mirror:     d.Mirror,
		mirrorSync: d.MirrorSync,
		moves: &mergedItemMover{
			links: d.PullRequests, items: d.Items, projects: d.Projects,
			workflows: d.ItemWorkflows, mover: d.ItemMover, log: d.Log,
		},
		log: d.Log,
		now: now,
	}
}

// pullSyncMergeableLimit is how many pull requests one sync reads singly for
// their mergeability, least recently read first.
const pullSyncMergeableLimit = 10

// pullSyncCreateLimit is how many GitHub pull requests one sync creates:
// GitHub answers a burst of creates with a secondary rate limit, and a deploy
// meets every open pull request at once. Adoptions are not counted.
const pullSyncCreateLimit = 3

// pullSyncBackoff is the wait before a failure that time may cure is tried
// again, by attempt; every attempt past the last waits the last.
var pullSyncBackoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, time.Hour}

// Error keys the sync stores that are its own.
const (
	keyPullGitHubForbidden  = "pull_request_github_forbidden"
	keyPullGitHubRefused    = "pull_request_github_refused"
	keyPullBaseNotOnGitHub  = "pull_request_base_not_on_github"
	keyPullNothingToMerge   = "pull_request_nothing_to_merge"
	keyPullReopenBlocked    = "pull_request_reopen_blocked"
	pullSyncOpenLogName     = "pull_request.github_open"
	pullSyncNumberTakenText = "GitHub pull request #%d already belongs to another pull request here"
)

// pullSyncPersonCure are the error keys a person must cure: the step waits
// until the head moves or someone presses Try again. Every other key is tried
// again after a back-off.
var pullSyncPersonCure = map[string]bool{
	model.SendErrNoWriteAccess:        true,
	model.SendErrBranchProtected:      true,
	model.SendErrRefused:              true,
	model.SendErrNoCredential:         true,
	model.SendErrProviderUnsupported:  true,
	model.SendErrDiverged:             true,
	model.SourceRepoErrAuthFailed:     true,
	model.SourceRepoErrNotFound:       true,
	model.SourceRepoErrAppUnavailable: true,
	keyPullGitHubForbidden:            true,
	keyPullGitHubRefused:              true,
	keyPullBaseNotOnGitHub:            true,
	keyPullNothingToMerge:             true,
}

// pullSyncRun is one SyncRepository call: its repository, its GitHub session
// and the creates it has sent.
type pullSyncRun struct {
	repo    *model.SourceRepo
	gh      PullRequestGitHubSession
	creates int
}

// SyncRepository runs the open, update and mirror steps for repo and answers
// the change feed's new ETag. A step that fails toward GitHub stores its key
// on the pull request and is no error here; an error reading or writing
// Weaver's own data is returned, after the other pull requests had their
// steps. A cancelled ctx stops the run and stores nothing.
func (s *PullRequestGitHubService) SyncRepository(ctx context.Context, repo *model.SourceRepo, gh PullRequestGitHubSession, etag string) (string, error) {
	prs, err := s.prs.ListForGitHubSync(ctx, repo.ID, s.now().Add(-model.PullSyncClosedWindow))
	if err != nil {
		return etag, fmt.Errorf("listing the repository's pull requests to sync: %w", err)
	}
	var stepErrs []error
	if s.mirror.Exists(repo.ID) {
		run := &pullSyncRun{repo: repo, gh: gh}
		for i := range prs {
			pr := &prs[i]
			if pr.State != model.PullRequestOpen || pr.HeadCommit == nil {
				// Without a stored head the branch is not in the copy yet.
				continue
			}
			if pr.GitHubNumber == nil {
				err = s.open(ctx, run, pr)
			} else {
				err = s.update(ctx, run, pr)
			}
			if err != nil {
				if ctx.Err() != nil {
					return etag, err
				}
				stepErrs = append(stepErrs, fmt.Errorf("pull request %s: %w", pr.ID, err))
			}
		}
	}
	newETag, err := s.mirrorStep(ctx, repo, gh, prs, etag)
	if err != nil {
		stepErrs = append(stepErrs, err)
	}
	return newETag, errors.Join(stepErrs...)
}

// mirrorStep is spec 5's mirror step: one read of GitHub's change feed with
// etag, each changed row applied to the pull request that holds its number,
// then single reads of the open pull requests whose mergeability is stale. It
// answers the ETag to store: the feed's new one, else etag (the feed was not
// modified, or something failed, so the next run reads the same rows again).
// A spent session reads nothing; a cancelled ctx stops the step and stores
// nothing more.
func (s *PullRequestGitHubService) mirrorStep(ctx context.Context, repo *model.SourceRepo, gh PullRequestGitHubSession, prs []model.PullRequest, etag string) (string, error) {
	if gh.Spent() {
		return etag, nil
	}
	pulls, newETag, notModified, err := gh.ListUpdated(ctx, etag)
	if err != nil {
		return etag, fmt.Errorf("reading GitHub's changed pull requests: %w", err)
	}
	if notModified {
		pulls, newETag = nil, etag
	}
	byNumber := make(map[int]*model.PullRequest, len(prs))
	for i := range prs {
		if n := prs[i].GitHubNumber; n != nil {
			byNumber[*n] = &prs[i]
		}
	}
	var errs []error
	for _, pull := range pulls {
		pr := byNumber[pull.Number]
		if pr == nil {
			// Not a pull request of Weaver's, or one the sync no longer follows.
			continue
		}
		if err := ctx.Err(); err != nil {
			return etag, fmt.Errorf("applying GitHub's changed pull requests: %w", err)
		}
		if err := s.applyPull(ctx, prs, pr, pull); err != nil {
			if ctx.Err() != nil {
				return etag, err
			}
			errs = append(errs, fmt.Errorf("pull request %s: %w", pr.ID, err))
		}
	}
	if err := s.readMergeability(ctx, repo, gh, prs); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return etag, errors.Join(errs...)
	}
	return newETag, nil
}

// applyPull applies GitHub's state of pr's pull request, read as pull, when
// GitHub changed it after the state last applied: a merge, a close or a
// reopen made on GitHub, then GitHub's head and updated time. A merge GitHub
// reports without its merge commit is not recorded, and nothing of the row is
// stored, so the next run applies it again; no merge commit is ever guessed.
func (s *PullRequestGitHubService) applyPull(ctx context.Context, prs []model.PullRequest, pr *model.PullRequest, pull model.GitHubPull) error {
	if !pullChanged(pr, pull) {
		return nil
	}
	var err error
	switch {
	case pull.Merged:
		if pull.MergeCommitSHA == "" {
			log.Ctx(ctx).Warn().Str("pull_request_id", pr.ID.String()).Int("number", pull.Number).
				Msg("pull sync: GitHub reports the pull request merged without a merge commit; it is read again next run")
			return nil
		}
		err = s.recordGitHubMerge(ctx, pr, pull)
	case pull.State == "closed" && pr.State == model.PullRequestOpen:
		err = s.closedOnGitHub(ctx, pr)
	case pull.State == "open" && pr.State == model.PullRequestClosed:
		err = s.reopenedOnGitHub(ctx, prs, pr)
	}
	if err != nil {
		return err
	}
	return s.recordRead(ctx, pr, pull, nil)
}

// pullChanged reports whether GitHub changed pull after the state of pr last
// applied, or none was.
func pullChanged(pr *model.PullRequest, pull model.GitHubPull) bool {
	return pr.GitHubUpdatedAt == nil || pull.UpdatedAt.After(*pr.GitHubUpdatedAt)
}

// recordGitHubMerge records the merge GitHub reports on pull (section 8):
// GitHub's merge commit and merge time, via github, with no actor.
func (s *PullRequestGitHubService) recordGitHubMerge(ctx context.Context, pr *model.PullRequest, pull model.GitHubPull) error {
	head := pull.HeadSHA
	if head == "" && pr.GitHubHead != nil {
		head = *pr.GitHubHead
	}
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		EventType: model.PullRequestEventMerged,
		Metadata:  map[string]any{"commit": pull.MergeCommitSHA, "head": head, "base": pr.BaseBranch, "via": "github"},
	}
	var mergedAt time.Time
	if pull.MergedAt != nil {
		mergedAt = *pull.MergedAt
	}
	return s.recordMerge(ctx, pr, ev, pull.MergeCommitSHA, mergedAt)
}

// githubStateEvent is the event of a close or reopen made on GitHub: via
// github, with no actor.
func githubStateEvent(eventType string) *model.PullRequestEvent {
	return &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		EventType: eventType,
		Metadata:  map[string]any{"via": "github"},
	}
}

// closedOnGitHub closes the open pr, as GitHub's pull request was closed.
func (s *PullRequestGitHubService) closedOnGitHub(ctx context.Context, pr *model.PullRequest) error {
	moved, err := s.prs.SetState(ctx, pr.ID, model.PullRequestOpen, model.PullRequestClosed, nil,
		githubStateEvent(model.PullRequestEventClosed))
	if err != nil {
		return fmt.Errorf("closing the pull request closed on GitHub: %w", err)
	}
	if moved {
		at := s.now().UTC()
		pr.State, pr.ClosedAt, pr.ClosedBy = model.PullRequestClosed, &at, nil
	}
	return nil
}

// reopenedOnGitHub reopens the closed pr, as GitHub's pull request was
// reopened, unless its branch or its session has another open pull request:
// it then stays closed with pull_request_reopen_blocked stored. A reopen
// forgets an earlier block.
func (s *PullRequestGitHubService) reopenedOnGitHub(ctx context.Context, prs []model.PullRequest, pr *model.PullRequest) error {
	if otherOpenOnBranch(prs, pr) {
		return s.fail(ctx, pr, keyPullReopenBlocked, "")
	}
	moved, err := s.prs.SetState(ctx, pr.ID, model.PullRequestClosed, model.PullRequestOpen, nil,
		githubStateEvent(model.PullRequestEventReopened))
	switch {
	case errors.Is(err, model.ErrAlreadyExists):
		return s.fail(ctx, pr, keyPullReopenBlocked, "")
	case err != nil:
		return fmt.Errorf("reopening the pull request reopened on GitHub: %w", err)
	case !moved:
		return nil
	}
	pr.State, pr.ClosedAt, pr.ClosedBy = model.PullRequestOpen, nil, nil
	if pr.GitHubErrorKey != nil && *pr.GitHubErrorKey == keyPullReopenBlocked {
		return s.clear(ctx, pr)
	}
	return nil
}

// otherOpenOnBranch reports whether another of the repository's pull requests
// from pr's head branch is open. prs holds every open one.
func otherOpenOnBranch(prs []model.PullRequest, pr *model.PullRequest) bool {
	for i := range prs {
		o := &prs[i]
		if o.ID != pr.ID && o.State == model.PullRequestOpen && o.HeadBranch == pr.HeadBranch {
			return true
		}
	}
	return false
}

// mergeabilityRead is a single read's mergeability, checked against GitHub's
// base tip (base, "" when unknown).
type mergeabilityRead struct{ base string }

// recordRead stores what pull says of pr's GitHub pull request: its head, its
// updated time when newer than the one stored, and from a single read (read
// set) its mergeability. A new head on GitHub forgets the stored
// mergeability, which GitHub computed for the old head, so it stays stale
// until a single read takes it up, even past a run that stops first.
func (s *PullRequestGitHubService) recordRead(ctx context.Context, pr *model.PullRequest, pull model.GitHubPull, read *mergeabilityRead) error {
	var u model.PullRequestGitHubUpdate
	if pull.HeadSHA != "" {
		head := pull.HeadSHA
		u.Head = &head
	}
	if pullChanged(pr, pull) && !pull.UpdatedAt.IsZero() {
		at := pull.UpdatedAt.UTC()
		u.UpdatedAt = &at
	}
	switch {
	case read != nil:
		u.MergeableRead, u.Mergeable = true, pull.Mergeable
		if pull.MergeableState != "" {
			state := pull.MergeableState
			u.MergeableState = &state
		}
		if read.base != "" {
			base := read.base
			u.CheckedBase = &base
		}
	case u.Head != nil && !sameCommit(u.Head, pr.GitHubHead) &&
		(pr.GitHubMergeable != nil || pr.GitHubMergeableState != nil || pr.GitHubCheckedBase != nil):
		u.MergeableRead = true // all three NULL
	}
	if err := s.prs.RecordGitHubState(ctx, pr.ID, u); err != nil {
		return fmt.Errorf("storing GitHub's state of the pull request: %w", err)
	}
	if u.Head != nil {
		pr.GitHubHead = u.Head
	}
	if u.UpdatedAt != nil {
		pr.GitHubUpdatedAt = u.UpdatedAt
	}
	if u.MergeableRead {
		pr.GitHubMergeable, pr.GitHubMergeableState, pr.GitHubCheckedBase = u.Mergeable, u.MergeableState, u.CheckedBase
	}
	return nil
}

// readMergeability reads singly each open pull request on GitHub whose stored
// mergeability is stale: never read or null (GitHub was still computing it),
// read against another tip of GitHub's base, or forgotten for a new head. It
// reads at most pullSyncMergeableLimit, least recently read first, and none
// once the session is spent. A failed read is logged and skipped, to be read
// again next run; a read that finds the pull request merged or closed is
// applied as a feed row is.
func (s *PullRequestGitHubService) readMergeability(ctx context.Context, repo *model.SourceRepo, gh PullRequestGitHubSession, prs []model.PullRequest) error {
	baseTips := map[string]string{}
	var stale []*model.PullRequest
	var errs []error
	for i := range prs {
		pr := &prs[i]
		if pr.State != model.PullRequestOpen || pr.GitHubNumber == nil {
			continue
		}
		base, err := s.baseTip(ctx, repo, pr.BaseBranch, baseTips)
		if err != nil {
			errs = append(errs, fmt.Errorf("pull request %s: %w", pr.ID, err))
			continue
		}
		if pr.GitHubMergeable == nil || (base != "" && !sameCommit(pr.GitHubCheckedBase, &base)) {
			stale = append(stale, pr)
		}
	}
	sort.SliceStable(stale, func(i, j int) bool { return readEarlier(stale[i].GitHubSyncedAt, stale[j].GitHubSyncedAt) })
	for n, pr := range stale {
		if n >= pullSyncMergeableLimit || gh.Spent() {
			break
		}
		pull, err := gh.Get(ctx, *pr.GitHubNumber)
		if err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("reading a pull request on GitHub: %w", err)
			}
			log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).Int("number", *pr.GitHubNumber).
				Msg("pull sync: reading a pull request on GitHub failed; it is read again next run")
			continue
		}
		if pull.Merged || pull.State == "closed" {
			err = s.applyPull(ctx, prs, pr, pull)
		} else {
			err = s.recordRead(ctx, pr, pull, &mergeabilityRead{base: baseTips[pr.BaseBranch]})
		}
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			errs = append(errs, fmt.Errorf("pull request %s: %w", pr.ID, err))
		}
	}
	return errors.Join(errs...)
}

// baseTip answers GitHub's tip of branch as the copy holds it
// (refs/upstream/heads/<branch>), "" when there is no copy or no such branch;
// tips keeps each branch's answer for the run.
func (s *PullRequestGitHubService) baseTip(ctx context.Context, repo *model.SourceRepo, branch string, tips map[string]string) (string, error) {
	if tip, ok := tips[branch]; ok {
		return tip, nil
	}
	tip := ""
	if s.mirror.Exists(repo.ID) {
		_, upstream, err := s.mirror.BranchTips(ctx, repo.ID, branch)
		if err != nil {
			return "", fmt.Errorf("reading GitHub's tip of the base branch: %w", err)
		}
		tip = upstream
	}
	tips[branch] = tip
	return tip, nil
}

// readEarlier reports whether a read at a came before one at b; never read
// (nil) comes first.
func readEarlier(a, b *time.Time) bool {
	switch {
	case a == nil:
		return b != nil
	case b == nil:
		return false
	}
	return a.Before(*b)
}

// NoCredential stores send_no_credential on repo's open pull requests that
// have no GitHub number, as the reason they are not on GitHub. A pull request
// that already stores it at its head is left alone, so the row does not change
// every run; Try again clears it, and the next run stores it again while the
// repository still has no credential.
func (s *PullRequestGitHubService) NoCredential(ctx context.Context, repo *model.SourceRepo) error {
	prs, err := s.prs.ListForGitHubSync(ctx, repo.ID, s.now().Add(-model.PullSyncClosedWindow))
	if err != nil {
		return fmt.Errorf("listing the repository's pull requests: %w", err)
	}
	for i := range prs {
		pr := &prs[i]
		if pr.State != model.PullRequestOpen || pr.GitHubNumber != nil {
			continue
		}
		if err := s.fail(ctx, pr, model.SendErrNoCredential, ""); err != nil {
			return err
		}
	}
	return nil
}

// open is spec 5's open step for a pull request with no GitHub number: record
// it merged when its head is on GitHub's base already, else get the branch to
// GitHub, then find or create the GitHub pull request.
func (s *PullRequestGitHubService) open(ctx context.Context, run *pullSyncRun, pr *model.PullRequest) error {
	head := *pr.HeadCommit
	_, upstreamBase, err := s.mirror.BranchTips(ctx, run.repo.ID, pr.BaseBranch)
	if err != nil {
		return fmt.Errorf("reading the base branch's tips: %w", err)
	}
	// Step 0 sends nothing to GitHub, so it runs whatever failure is stored:
	// work that landed some other way is recorded even while a step waits for
	// a person. It needs a stored merge base: the heads follower stores one
	// only once the branch has had commits of its own that the base lacked, so
	// a branch that never left its base (an empty session branch at the base
	// tip) is no landed work. Such a pull request goes on through the steps,
	// and GitHub refuses its create with nothing to merge.
	if upstreamBase != "" && pr.MergeBase != nil {
		mergeBase, err := s.mirror.MergeBase(ctx, run.repo.ID, head, upstreamBase)
		if err != nil {
			return fmt.Errorf("comparing the head with GitHub's base: %w", err)
		}
		if mergeBase == head {
			return s.landedOnGitHub(ctx, pr, head)
		}
	}
	ready, err := s.sendStep(ctx, run, pr, true)
	if err != nil || !ready {
		return err
	}
	if upstreamBase == "" {
		return s.fail(ctx, pr, keyPullBaseNotOnGitHub, "")
	}
	return s.findOrCreate(ctx, run, pr)
}

// update is spec 5's update step for a pull request on GitHub: send a head
// its branch on GitHub lacks. A branch GitHub has none of is not sent: GitHub
// deletes a pull request's branch on a merge or close, which the mirror step
// has not read yet when this runs, and a push would only recreate it.
func (s *PullRequestGitHubService) update(ctx context.Context, run *pullSyncRun, pr *model.PullRequest) error {
	_, err := s.sendStep(ctx, run, pr, false)
	return err
}

// due reports whether pr's steps may run: no failure is stored, the head
// moved since it was stored, or it is one time may cure and its back-off has
// passed.
func (s *PullRequestGitHubService) due(pr *model.PullRequest) bool {
	if pr.GitHubErrorKey == nil {
		return true
	}
	if !sameCommit(pr.GitHubErrorHead, pr.HeadCommit) {
		return true
	}
	if pullSyncPersonCure[*pr.GitHubErrorKey] {
		return false
	}
	return pr.GitHubNextAttemptAt == nil || !s.now().Before(*pr.GitHubNextAttemptAt)
}

// sendStep reads how pr's head branch stands against GitHub's and acts on it:
// a send is requested when GitHub's branch is behind (or missing, when
// sendNew is set), a diverged branch is stored as a failure, and anything else
// that is not "same" waits for a later run. ready is true when GitHub has the
// head and the step may go on. The relation reads only the copy, so it is read
// before the failure gate: a send's failure, stored when GitHub has the head
// by now (a Send pressed by hand, a credential added), no longer applies and
// is cleared whatever its key.
func (s *PullRequestGitHubService) sendStep(ctx context.Context, run *pullSyncRun, pr *model.PullRequest, sendNew bool) (ready bool, err error) {
	relation, blocked, err := s.sends.Relation(ctx, run.repo, pr.HeadBranch)
	if err != nil {
		return false, s.skipRefused(ctx, pr, err, "comparing the head branch with GitHub's")
	}
	if relation == model.SendRelationSame && pr.GitHubErrorKey != nil && isSendKey(*pr.GitHubErrorKey) {
		if err := s.clear(ctx, pr); err != nil {
			return false, err
		}
	}
	if !s.due(pr) {
		return false, nil
	}
	if blocked == model.SendErrInProgress {
		// A send of the branch is under way; its outcome is read next run.
		return false, s.progressed(ctx, pr)
	}
	switch relation {
	case model.SendRelationSame:
		return true, nil
	case model.SendRelationBehind:
		// GitHub has newer commits; the next mirror sync moves Weaver's branch.
		return false, nil
	case model.SendRelationDiverged:
		return false, s.fail(ctx, pr, model.SendErrDiverged, "")
	case model.SendRelationAhead:
		return false, s.send(ctx, run, pr)
	case model.SendRelationNew:
		if sendNew {
			return false, s.send(ctx, run, pr)
		}
		return false, nil
	}
	// No relation: the branch is not in the copy, or the repository cannot be
	// compared. Only a repository that is not GitHub's needs a person.
	if blocked == model.SendErrProviderUnsupported {
		return false, s.fail(ctx, pr, blocked, "")
	}
	return false, nil
}

// send requests a send of pr's head branch at its head, unless the branch's
// latest send already failed at that commit: that failure is stored instead,
// so a refused push is not pushed again every run. A failure time may cure is
// sent again once its back-off has passed.
func (s *PullRequestGitHubService) send(ctx context.Context, run *pullSyncRun, pr *model.PullRequest) error {
	head := *pr.HeadCommit
	latest, err := s.sends.LatestSend(ctx, run.repo.ID, pr.HeadBranch)
	if err != nil {
		return fmt.Errorf("reading the head branch's latest send: %w", err)
	}
	if latest != nil && latest.State == model.RepoSendFailed && latest.Commit == head && latest.ErrorKey != nil &&
		!s.failedSendRead(pr, latest) {
		return s.fail(ctx, pr, *latest.ErrorKey, latest.Detail)
	}
	if _, err := s.sends.RequestForPullRequest(ctx, run.repo, pr); err != nil {
		key, _ := model.ErrorKey(err)
		switch key {
		case model.SendErrBranchMoved, model.SendErrNothingToSend, model.SendErrNotSynced, model.SendErrUpstreamMoved:
			// The branch moved since it was read; the next run reads it again.
			return nil
		case model.SendErrDiverged, model.SendErrNoCredential, model.SendErrProviderUnsupported:
			return s.fail(ctx, pr, key, "")
		}
		return s.skipRefused(ctx, pr, err, "requesting the head branch's send")
	}
	// A nil send means one of the branch is already under way: progress too.
	return s.progressed(ctx, pr)
}

// skipRefused is what a step does with an error of the send path: a keyed
// refusal (mirroring off, a branch name the copy refuses) is this pull
// request's alone, so it is logged with its key and the pull request skipped
// while the others sync; any other error is returned, wrapped with what.
func (s *PullRequestGitHubService) skipRefused(ctx context.Context, pr *model.PullRequest, err error, what string) error {
	if key, _ := model.ErrorKey(err); key != "" {
		log.Ctx(ctx).Warn().Str("pull_request_id", pr.ID.String()).Str("error_key", key).
			Msg("pull sync: " + what + " was refused; skipping the pull request")
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// failedSendRead reports whether the failed send is the one pr's stored error
// was read from: the same key at the same head, requested before the stored
// back-off ends. Only a send requested after that is a new attempt. A failure
// a person must cure never gets here with its key stored: due holds it back.
func (s *PullRequestGitHubService) failedSendRead(pr *model.PullRequest, send *model.RepoSend) bool {
	return pr.GitHubErrorKey != nil && *pr.GitHubErrorKey == *send.ErrorKey &&
		sameCommit(pr.GitHubErrorHead, pr.HeadCommit) &&
		pr.GitHubNextAttemptAt != nil && send.RequestedAt.Before(*pr.GitHubNextAttemptAt)
}

// progressed clears pr's stored failure now that a step went forward, so the
// page stops showing it. A failed send that time may cure, being sent again,
// stays until that send is read, so its back-off keeps counting.
func (s *PullRequestGitHubService) progressed(ctx context.Context, pr *model.PullRequest) error {
	if pr.GitHubErrorKey == nil {
		return nil
	}
	if key := *pr.GitHubErrorKey; isSendKey(key) && !pullSyncPersonCure[key] && sameCommit(pr.GitHubErrorHead, pr.HeadCommit) {
		return nil
	}
	return s.clear(ctx, pr)
}

// clear forgets pr's stored failure, in the store and in pr.
func (s *PullRequestGitHubService) clear(ctx context.Context, pr *model.PullRequest) error {
	if err := s.prs.ClearGitHubError(ctx, pr.ID); err != nil {
		return fmt.Errorf("clearing the pull request's GitHub error: %w", err)
	}
	pr.GitHubErrorKey, pr.GitHubErrorDetail, pr.GitHubErrorHead, pr.GitHubAttempts, pr.GitHubNextAttemptAt = nil, "", nil, 0, nil
	return nil
}

// fail stores key and detail on pr as the failure of its step at its stored
// head. A failure time may cure gets its next attempt from the back-off,
// counted from this head's first failure; one a person must cure gets none,
// and is not written again while the same key is stored at the same head.
func (s *PullRequestGitHubService) fail(ctx context.Context, pr *model.PullRequest, key, detail string) error {
	personCure := pullSyncPersonCure[key]
	if personCure && pr.GitHubErrorKey != nil && *pr.GitHubErrorKey == key && sameCommit(pr.GitHubErrorHead, pr.HeadCommit) {
		return nil
	}
	if pr.GitHubAttempts > 0 && !sameCommit(pr.GitHubErrorHead, pr.HeadCommit) {
		// The attempts counted were another head's: this head's back-off
		// starts again.
		if err := s.clear(ctx, pr); err != nil {
			return err
		}
	}
	var next *time.Time
	if !personCure {
		at := s.now().Add(pullSyncBackoffFor(pr.GitHubAttempts + 1))
		next = &at
	}
	if err := s.prs.SetGitHubError(ctx, pr.ID, key, detail, pr.HeadCommit, next); err != nil {
		return fmt.Errorf("storing the pull request's GitHub error: %w", err)
	}
	k := key
	pr.GitHubErrorKey, pr.GitHubErrorDetail, pr.GitHubErrorHead, pr.GitHubNextAttemptAt = &k, detail, pr.HeadCommit, next
	pr.GitHubAttempts++
	return nil
}

// pullSyncBackoffFor is the wait after the attempt-th failure in a row.
func pullSyncBackoffFor(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > len(pullSyncBackoff) {
		attempt = len(pullSyncBackoff)
	}
	return pullSyncBackoff[attempt-1]
}

// findOrCreate is step 3: adopt the open GitHub pull request of pr's branch
// into its base, else create one with pr's title and description, nothing
// added. Listing first makes a run after a crash between GitHub's answer and
// the store adopt what it created. Once the session is spent, or the run has
// sent its creates, it waits for the next run and stores nothing.
func (s *PullRequestGitHubService) findOrCreate(ctx context.Context, run *pullSyncRun, pr *model.PullRequest) error {
	if run.creates >= pullSyncCreateLimit || run.gh.Spent() {
		return nil
	}
	found, ok, err := s.findOpen(ctx, run, pr)
	if err != nil || ok {
		if err != nil {
			return s.githubFailed(ctx, pr, err)
		}
		return s.opened(ctx, pr, found, true)
	}
	if run.gh.Spent() {
		return nil
	}
	run.creates++
	created, err := run.gh.Create(ctx, pr.Title, pr.HeadBranch, pr.BaseBranch, pr.Description)
	if err == nil {
		return s.opened(ctx, pr, created, false)
	}
	switch vcsgithub.PullRefusal(err) {
	case "exists":
		// Created by an earlier run, or by hand, since the list.
		if run.gh.Spent() {
			return nil
		}
		found, ok, lerr := s.findOpen(ctx, run, pr)
		switch {
		case lerr != nil:
			return s.githubFailed(ctx, pr, lerr)
		case ok:
			return s.opened(ctx, pr, found, true)
		}
	case "no_commits":
		return s.openFailed(ctx, pr, keyPullNothingToMerge, "")
	}
	return s.githubFailed(ctx, pr, err)
}

// findOpen lists the open GitHub pull requests of pr's branch into its base
// and answers the first.
func (s *PullRequestGitHubService) findOpen(ctx context.Context, run *pullSyncRun, pr *model.PullRequest) (model.GitHubPull, bool, error) {
	pulls, err := run.gh.ListOpenByHead(ctx, pr.HeadBranch, pr.BaseBranch)
	if err != nil || len(pulls) == 0 {
		return model.GitHubPull{}, false, err
	}
	return pulls[0], true, nil
}

// opened stores the GitHub pull request on pr with a github_opened event and
// a server log entry. A number another pull request of the repository holds
// is not adopted: it is stored as a refusal.
func (s *PullRequestGitHubService) opened(ctx context.Context, pr *model.PullRequest, pull model.GitHubPull, adopted bool) error {
	head := pull.HeadSHA
	if head == "" {
		head = *pr.HeadCommit
	}
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		EventType: model.PullRequestEventGitHubOpened,
		Metadata:  map[string]any{"number": pull.Number, "adopted": adopted},
	}
	stored, err := s.prs.SetGitHubOpened(ctx, pr.ID, pull.Number, pull.URL, head, ev)
	if errors.Is(err, model.ErrAlreadyExists) {
		return s.openFailed(ctx, pr, keyPullGitHubRefused, fmt.Sprintf(pullSyncNumberTakenText, pull.Number))
	}
	if err != nil {
		return fmt.Errorf("storing the GitHub pull request: %w", err)
	}
	if stored {
		e := s.openEntry(pr)
		e.Metadata["number"], e.Metadata["adopted"] = pull.Number, adopted
		recordActivity(ctx, s.log, e)
	}
	return nil
}

// githubFailed stores the failure of a GitHub call of the open step. A call
// cut short by the run's own context is returned and stores nothing.
func (s *PullRequestGitHubService) githubFailed(ctx context.Context, pr *model.PullRequest, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("calling GitHub: %w", err)
	}
	key, detail := pullSyncGitHubFailure(err)
	if key == model.SourceRepoErrFetchFailed || key == model.SourceRepoErrRateLimited {
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).Str("error_key", key).
			Msg("pull sync: a GitHub call of the open step failed")
	}
	return s.openFailed(ctx, pr, key, detail)
}

// openFailed stores a failure of the find-or-create step and records it.
func (s *PullRequestGitHubService) openFailed(ctx context.Context, pr *model.PullRequest, key, detail string) error {
	if err := s.fail(ctx, pr, key, detail); err != nil {
		return err
	}
	recordActivity(ctx, s.log, withErrorKey(s.openEntry(pr), key))
	return nil
}

// openEntry starts the server log entry of the open step for pr.
func (s *PullRequestGitHubService) openEntry(pr *model.PullRequest) model.ServerLogEntry {
	e := actionEntry(pullSyncOpenLogName, model.ServerLogTriggerSchedule)
	if pr.ProjectID != uuid.Nil {
		projectID := pr.ProjectID
		e.ProjectID = &projectID
	}
	e.Metadata = map[string]any{"pull_request_id": pr.ID.String(), "repository_id": pr.RepositoryID.String()}
	return e
}

// pullSyncGitHubFailure is the key and detail stored for a failed GitHub call
// of the open step. GitHub's message, already cut and scrubbed by the client,
// is the detail where the key has one.
func pullSyncGitHubFailure(err error) (key, detail string) {
	switch {
	case errors.Is(err, vcs.ErrPullsForbidden):
		return keyPullGitHubForbidden, vcsgithub.PullMessage(err)
	case errors.Is(err, vcs.ErrPullRefused):
		return keyPullGitHubRefused, vcsgithub.PullMessage(err)
	case errors.Is(err, vcs.ErrNoToken):
		return model.SendErrNoCredential, ""
	case errors.Is(err, vcs.ErrInstallationGone), errors.Is(err, vcs.ErrInstallationSuspended), errors.Is(err, vcs.ErrAppAuth):
		return model.SourceRepoErrAppUnavailable, ""
	case errors.Is(err, vcs.ErrAuth):
		return model.SourceRepoErrAuthFailed, ""
	case errors.Is(err, vcs.ErrNotFound):
		return model.SourceRepoErrNotFound, ""
	case errors.Is(err, vcs.ErrRateLimited):
		return model.SourceRepoErrRateLimited, ""
	default:
		return model.SourceRepoErrFetchFailed, ""
	}
}

// landedOnGitHub records pr merged because its head is on GitHub's base
// already: the work landed some other way, and GitHub records its own pull
// requests the same. The head is the landed commit, the event has no actor,
// and a mirror sync is requested so Weaver's base follows.
func (s *PullRequestGitHubService) landedOnGitHub(ctx context.Context, pr *model.PullRequest, head string) error {
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		EventType: model.PullRequestEventMerged,
		Metadata:  map[string]any{"commit": head, "head": head, "base": pr.BaseBranch, "via": "github"},
	}
	return s.recordMerge(ctx, pr, ev, head, s.now())
}

// recordMerge records pr merged at landed with ev, at mergedAt (the zero time
// stamps now), and requests a mirror sync so Weaver's base follows. Only the
// run whose SetMerged recorded it moves the linked items: as the system,
// without the transition's actions, each move logged as the schedule's.
func (s *PullRequestGitHubService) recordMerge(ctx context.Context, pr *model.PullRequest, ev *model.PullRequestEvent, landed string, mergedAt time.Time) error {
	recorded, err := s.prs.SetMerged(ctx, pr.ID, landed, mergedAt, ev)
	if err != nil {
		return fmt.Errorf("recording the pull request merged: %w", err)
	}
	// Merged either way: false means another run or a press recorded it.
	pr.State, pr.ClosedAt, pr.ClosedBy = model.PullRequestMerged, nil, nil
	if recorded {
		s.moves.move(ctx, systemMergeActor(), pr, false, model.ServerLogTriggerSchedule)
	}
	s.requestMirrorSync(ctx, pr.RepositoryID)
	return nil
}

// requestMirrorSync asks the worker to fetch the repository's mirror. A
// failure is logged and fails nothing.
func (s *PullRequestGitHubService) requestMirrorSync(ctx context.Context, repoID uuid.UUID) {
	if s.mirrorSync == nil {
		return
	}
	if _, err := s.mirrorSync.RequestSync(ctx, repoID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("repository_id", repoID.String()).
			Msg("pull sync: requesting a mirror sync after recording a merge")
	}
}

// isSendKey reports whether key is a send's failure (a model.SendErr* key).
func isSendKey(key string) bool { return strings.HasPrefix(key, "send_") }

// sameCommit reports whether a and b are both nil or name the same commit.
func sameCommit(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
