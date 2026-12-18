package service

import (
	"context"
	"errors"
	"fmt"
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
	// Close closes a pull request this run created, even once the session is
	// spent.
	Close(ctx context.Context, number int) error
	Spent() bool // the budget is used up or the credential's reserve is reached: send nothing more
}

// PullRequestGitHubStore is what the sync reads and writes of pull requests
// (*repository.PullRequestRepository). SetGitHubOpened answers an error
// wrapping model.ErrAlreadyExists for a number another pull request of the
// repository holds, and model.ErrPullRequestNotOpen for a pull request no
// longer open; SetState answers model.ErrAlreadyExists for a reopen while the
// session has another open pull request.
type PullRequestGitHubStore interface {
	ListForGitHubSync(ctx context.Context, repoID uuid.UUID, closedSince time.Time) ([]model.PullRequest, error)
	GetByNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.PullRequest, error)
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
	pullSyncMirrorLogName   = "pull_request.github_mirror"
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

// CredentialFailed stores key, the reason repo has no credential to send
// with (send_no_credential for none, or a failure a person must cure such as
// repo_app_unavailable or repo_auth_failed), on its open pull requests that
// have no GitHub number, as the reason they are not on GitHub. A pull request
// that already stores it at its head is left alone, so the row does not change
// every run; Try again clears it, and the next run stores it again while the
// credential still fails.
func (s *PullRequestGitHubService) CredentialFailed(ctx context.Context, repo *model.SourceRepo, key string) error {
	prs, err := s.prs.ListForGitHubSync(ctx, repo.ID, s.now().Add(-model.PullSyncClosedWindow))
	if err != nil {
		return fmt.Errorf("listing the repository's pull requests: %w", err)
	}
	for i := range prs {
		pr := &prs[i]
		if pr.State != model.PullRequestOpen || pr.GitHubNumber != nil {
			continue
		}
		if err := s.fail(ctx, pr, key, ""); err != nil {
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
		return s.opened(ctx, run, pr, found, true)
	}
	if run.gh.Spent() {
		return nil
	}
	if still, err := s.stillToOpen(ctx, pr); err != nil || !still {
		return err
	}
	run.creates++
	created, err := run.gh.Create(ctx, pr.Title, pr.HeadBranch, pr.BaseBranch, pr.Description)
	if err == nil {
		return s.opened(ctx, run, pr, created, false)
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
			return s.opened(ctx, run, pr, found, true)
		}
	case "no_commits":
		return s.openFailed(ctx, pr, keyPullNothingToMerge, "")
	}
	return s.githubFailed(ctx, pr, err)
}

// stillToOpen reads pr again just before a create, and reports whether it is
// still open with no GitHub number: a person may have closed it since the run
// listed it, and a closed pull request is never created on GitHub.
func (s *PullRequestGitHubService) stillToOpen(ctx context.Context, pr *model.PullRequest) (bool, error) {
	now, err := s.prs.GetByNumber(ctx, pr.RepositoryID, pr.Number)
	if err != nil {
		return false, fmt.Errorf("reading the pull request before the create: %w", err)
	}
	return now.State == model.PullRequestOpen && now.GitHubNumber == nil, nil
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
// is not adopted: it is stored as a refusal. A pull request closed in Weaver
// while the run worked stores nothing; one the run created is closed on
// GitHub again (see closeCreated).
func (s *PullRequestGitHubService) opened(ctx context.Context, run *pullSyncRun, pr *model.PullRequest, pull model.GitHubPull, adopted bool) error {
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
	if errors.Is(err, model.ErrPullRequestNotOpen) {
		if !adopted {
			s.closeCreated(ctx, run, pull.Number)
		}
		return nil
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

// closeCreated closes the GitHub pull request number, which this run created
// for a pull request closed in Weaver during the create, so that the person's
// Close holds on GitHub too. It is best effort: a failure is logged and the
// run goes on, leaving an open GitHub pull request no Weaver pull request
// holds (an accepted gap). An adopted pull request is never closed: the run
// did not make it.
func (s *PullRequestGitHubService) closeCreated(ctx context.Context, run *pullSyncRun, number int) {
	if err := run.gh.Close(ctx, number); err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("repository_id", run.repo.ID.String()).Str("repository_url", run.repo.URL).
			Int("github_number", number).
			Msg("pull sync: closing a GitHub pull request created for a pull request closed meanwhile failed")
	}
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
	return pullSyncEntry(pullSyncOpenLogName, pr)
}

// mirrorEntry starts the server log entry of a change applied from GitHub to
// pr: change is the event it recorded (merged, closed or reopened).
func (s *PullRequestGitHubService) mirrorEntry(pr *model.PullRequest, change string) model.ServerLogEntry {
	e := pullSyncEntry(pullSyncMirrorLogName, pr)
	e.Metadata["change"] = change
	if pr.GitHubNumber != nil {
		e.Metadata["number"] = *pr.GitHubNumber
	}
	return e
}

// pullSyncEntry starts a server log entry of the sync named name for pr, with
// its ids.
func pullSyncEntry(name string, pr *model.PullRequest) model.ServerLogEntry {
	e := actionEntry(name, model.ServerLogTriggerSchedule)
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

// pullSyncFollowUpTimeout bounds what follows a merge the sync recorded (its
// log entry, its item moves, the mirror sync request) once the run's own
// context no longer does.
const pullSyncFollowUpTimeout = 30 * time.Second

// recordMerge records pr merged at landed with ev, at mergedAt (the zero time
// stamps now), and requests a mirror sync so Weaver's base follows. Only the
// run whose SetMerged recorded it logs the merge and moves the linked items:
// as the system, without the transition's actions, each move logged as the
// schedule's. No later run records the merge again, so those follow-ups run
// even when the run's context ends after SetMerged; the run then answers the
// context's error and does nothing more.
func (s *PullRequestGitHubService) recordMerge(ctx context.Context, pr *model.PullRequest, ev *model.PullRequestEvent, landed string, mergedAt time.Time) error {
	recorded, err := s.prs.SetMerged(ctx, pr.ID, landed, mergedAt, ev)
	if err != nil {
		return fmt.Errorf("recording the pull request merged: %w", err)
	}
	// Merged either way: false means another run or a press recorded it.
	pr.State, pr.ClosedAt, pr.ClosedBy = model.PullRequestMerged, nil, nil
	after := ctx
	if recorded {
		var cancel context.CancelFunc
		after, cancel = context.WithTimeout(context.WithoutCancel(ctx), pullSyncFollowUpTimeout)
		defer cancel()
		recordActivity(after, s.log, s.mirrorEntry(pr, model.PullRequestEventMerged))
		s.moves.move(after, systemMergeActor(), pr, false, model.ServerLogTriggerSchedule)
	}
	s.requestMirrorSync(after, pr.RepositoryID)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("the run ended after recording the merge: %w", err)
	}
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
