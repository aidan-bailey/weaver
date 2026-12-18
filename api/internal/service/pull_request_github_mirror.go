package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// pullSyncMergeableLimit is how many pull requests one sync reads singly for
// their mergeability, least recently read first.
const pullSyncMergeableLimit = 10

// mirrorStep is spec 5's mirror step: one read of GitHub's change feed with
// etag, each changed row applied to the pull request that holds its number,
// then single reads of the open pull requests whose mergeability is stale. It
// answers the ETag to store: the feed's new one, else etag (the feed was not
// modified, a row was left for a later run, or something failed), so the next
// run reads the same rows again.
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
	deferred := false
	for _, pull := range pulls {
		pr := byNumber[pull.Number]
		if pr == nil {
			// Not a pull request of Weaver's, or one the sync no longer follows.
			continue
		}
		if err := ctx.Err(); err != nil {
			return etag, fmt.Errorf("applying GitHub's changed pull requests: %w", err)
		}
		later, err := s.applyPull(ctx, prs, pr, pull)
		if err != nil {
			if ctx.Err() != nil {
				return etag, err
			}
			errs = append(errs, fmt.Errorf("pull request %s: %w", pr.ID, err))
		}
		deferred = deferred || later
	}
	if err := s.readMergeability(ctx, repo, gh, prs); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return etag, errors.Join(errs...)
	}
	if deferred {
		return etag, nil
	}
	return newETag, nil
}

// applyPull applies GitHub's state of pr's pull request, read as pull, when
// GitHub changed it after the state last applied: a merge, a close or a
// reopen made on GitHub, then GitHub's head and updated time. A pull request
// open on both sides forgets a stored reopen block: it was reopened in Weaver
// since. A merge GitHub reports without its merge commit is not recorded and
// nothing of the row is stored: deferred is true, so the caller keeps the
// feed's old ETag and the next run applies the row again; no merge commit is
// ever guessed.
func (s *PullRequestGitHubService) applyPull(ctx context.Context, prs []model.PullRequest, pr *model.PullRequest, pull model.GitHubPull) (deferred bool, err error) {
	if !pullChanged(pr, pull) {
		return false, nil
	}
	switch {
	case pull.Merged:
		if pull.MergeCommitSHA == "" {
			log.Ctx(ctx).Warn().Str("pull_request_id", pr.ID.String()).Int("number", pull.Number).
				Msg("pull sync: GitHub reports the pull request merged without a merge commit; it is read again next run")
			return true, nil
		}
		err = s.recordGitHubMerge(ctx, pr, pull)
	case pull.State == "closed" && pr.State == model.PullRequestOpen:
		err = s.closedOnGitHub(ctx, pr)
	case pull.State == "open" && pr.State == model.PullRequestClosed:
		err = s.reopenedOnGitHub(ctx, prs, pr)
	case pull.State == "open" && pr.State == model.PullRequestOpen &&
		pr.GitHubErrorKey != nil && *pr.GitHubErrorKey == keyPullReopenBlocked:
		err = s.clear(ctx, pr)
	}
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("applying GitHub's state of the pull request: %w", err)
	}
	return false, s.recordRead(ctx, pr, pull, nil)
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
		recordActivity(ctx, s.log, s.mirrorEntry(pr, model.PullRequestEventClosed))
	}
	return nil
}

// reopenedOnGitHub reopens the closed pr, as GitHub's pull request was
// reopened, unless its branch or its session has another open pull request:
// it then stays closed with pull_request_reopen_blocked stored. A reopen
// forgets an earlier block. Each outcome is logged.
func (s *PullRequestGitHubService) reopenedOnGitHub(ctx context.Context, prs []model.PullRequest, pr *model.PullRequest) error {
	if otherOpenOnBranch(prs, pr) {
		return s.reopenBlocked(ctx, pr)
	}
	moved, err := s.prs.SetState(ctx, pr.ID, model.PullRequestClosed, model.PullRequestOpen, nil,
		githubStateEvent(model.PullRequestEventReopened))
	switch {
	case errors.Is(err, model.ErrAlreadyExists):
		return s.reopenBlocked(ctx, pr)
	case err != nil:
		return fmt.Errorf("reopening the pull request reopened on GitHub: %w", err)
	case !moved:
		return nil
	}
	pr.State, pr.ClosedAt, pr.ClosedBy = model.PullRequestOpen, nil, nil
	recordActivity(ctx, s.log, s.mirrorEntry(pr, model.PullRequestEventReopened))
	if pr.GitHubErrorKey != nil && *pr.GitHubErrorKey == keyPullReopenBlocked {
		return s.clear(ctx, pr)
	}
	return nil
}

// reopenBlocked stores pull_request_reopen_blocked on the closed pr, whose
// reopen on GitHub Weaver cannot follow, and logs it.
func (s *PullRequestGitHubService) reopenBlocked(ctx context.Context, pr *model.PullRequest) error {
	if err := s.fail(ctx, pr, keyPullReopenBlocked, ""); err != nil {
		return err
	}
	recordActivity(ctx, s.log, withErrorKey(s.mirrorEntry(pr, model.PullRequestEventReopened), keyPullReopenBlocked))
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
			_, err = s.applyPull(ctx, prs, pr, pull)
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
