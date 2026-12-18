package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

// PullRequestMerge is Merge's answer: the pull request and the moves of its
// linked items. Land is always nil: it stays so the response keeps its land
// key, which loom's land filled before merges went through GitHub. ItemMoves
// is what this call did with the linked items whose workflow names a merged
// status; it is empty when nothing moved, and always empty for a call that did
// not record the merge.
type PullRequestMerge struct {
	Detail    *PullRequestDetail
	Land      json.RawMessage
	ItemMoves []PullRequestItemMove
}

// PullRequestItemMove is what the merge did with one linked item whose
// workflow names a merged status.
type PullRequestItemMove struct {
	DisplayID string
	Status    string // the merged status aimed at (its name); "" when the item could not be read far enough to know
	// StatusName is Status's display name in the item's workflow, "" when the
	// workflow does not list it or Status is "".
	StatusName string
	Moved      bool
	Reason     string                  // "" when moved; "no_transition", a keyed error's key, or "failed"
	Warnings   []model.WorkItemWarning // the move's action warnings
}

const (
	itemMoveNoTransition = "no_transition"
	itemMoveFailed       = "failed"
)

// pullRequestNotOnGitHubPending is the reason of pull_request_not_on_github
// while the worker has not created the GitHub pull request and has stored no
// failure.
const pullRequestNotOnGitHubPending = "pending"

func pullRequestClosed() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_closed",
		"this pull request is closed; reopen it to merge", nil)
}

func pullRequestHeadMoved() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_head_moved",
		"the pull request's head moved since the page loaded", nil)
}

func pullRequestMergeRequiresSignIn() error {
	return model.NewKeyedError(model.ErrForbidden, "pull_request_merge_requires_sign_in",
		"merging a pull request needs a signed-in person; an API key cannot merge", nil)
}

func pullRequestNotOnGitHub(reason string) error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_not_on_github",
		"the pull request is not on GitHub yet", map[string]string{"reason": reason})
}

func pullRequestBaseAhead() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_base_ahead",
		"Weaver's base branch has commits GitHub's lacks; send the base branch first", nil)
}

// mergeCommitTitle is the title of the merge commit GitHub makes:
// "[KEY-N] Merge branch '<branch>'", where KEY-N is the session item's
// display ID, else the first linked item's, and the prefix is left out when
// no item has one. The branch is kept verbatim, quotes included.
func mergeCommitTitle(items []model.PullRequestItem, branch string) string {
	id := ""
	for _, it := range items {
		if it.SessionItem && it.DisplayID != "" {
			id = it.DisplayID
			break
		}
	}
	if id == "" {
		for _, it := range items {
			if it.DisplayID != "" {
				id = it.DisplayID
				break
			}
		}
	}
	title := "Merge branch '" + branch + "'"
	if id == "" {
		return title
	}
	return "[" + id + "] " + title
}

// Merge merges an open pull request's GitHub pull request at head, the commit
// the caller reviewed, and records the merge. Only a signed-in owner, admin
// or member (or a system administrator) may merge: an API key of any kind is
// refused first, so an agent cannot merge its own pull request. Merging a
// merged pull request answers it unchanged.
//
// Before GitHub is asked, Weaver's own checks: the stored head must be head,
// the pull request must be on GitHub, and Weaver's base branch must not hold
// commits GitHub's lacks (it could not follow the merge). Then GitHub's pull
// request is read: one merged there already is recorded as this call's (a
// repeat press after a lost answer), and one closed there or at another head
// is refused. Every GitHub refusal, and an outcome nobody knows, requests a
// pull sync so the page's picture of GitHub is fresh.
//
// The call whose record took then moves each linked item to its workflow's
// merged status, as the merging user, running the transition's actions. A
// move that cannot be made never fails the merge: its outcome is an entry of
// ItemMoves. Then a mirror sync is requested, so Weaver's base follows GitHub's.
func (s *PullRequestService) Merge(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, head string) (*PullRequestMerge, error) {
	if info != nil && info.KeyType != "" {
		return nil, pullRequestMergeRequiresSignIn()
	}
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, err
	}
	switch pr.State {
	case model.PullRequestMerged:
		d, err := s.detail(ctx, pr, true)
		if err != nil {
			return nil, err
		}
		return &PullRequestMerge{Detail: d}, nil
	case model.PullRequestClosed:
		return nil, pullRequestClosed()
	}
	if pr.HeadCommit == nil {
		return nil, pullRequestNotInMirror()
	}
	if head != *pr.HeadCommit {
		return nil, pullRequestHeadMoved()
	}
	if !s.GitHubEnabled() || s.branches == nil {
		return nil, errSendMirrorUnavailable()
	}
	repo, err := s.repos.GetByID(ctx, pr.RepositoryID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, pullRequestNoRepository()
		}
		return nil, fmt.Errorf("loading the pull request's repository: %w", err)
	}
	if pr.GitHubNumber == nil {
		switch {
		case pr.GitHubErrorKey != nil && *pr.GitHubErrorKey != "":
			return nil, pullRequestNotOnGitHub(*pr.GitHubErrorKey)
		case repo.Provider != model.SourceRepoProviderGitHub:
			return nil, pullRequestNotOnGitHub(model.SendErrProviderUnsupported)
		default:
			return nil, pullRequestNotOnGitHub(pullRequestNotOnGitHubPending)
		}
	}
	relation, _, err := s.branches.Relation(ctx, repo, pr.BaseBranch)
	if err != nil {
		return nil, fmt.Errorf("comparing the base branch with GitHub's: %w", err)
	}
	switch relation {
	case model.SendRelationAhead, model.SendRelationDiverged, model.SendRelationNew:
		return nil, pullRequestBaseAhead()
	}

	merged, err := s.mergeOnGitHub(ctx, repo, pr, head)
	if err != nil {
		return nil, err
	}
	// GitHub has merged. From here the record must not depend on the request:
	// a client that disconnected while GitHub merged cancelled ctx, and a merge
	// that stays unrecorded leaves the work on GitHub's base under an open pull
	// request until the worker reads it.
	ctx = context.WithoutCancel(ctx)
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		ActorID:   &info.UserID,
		EventType: model.PullRequestEventMerged,
		Metadata:  map[string]any{"commit": merged.commit, "head": merged.head, "base": pr.BaseBranch, "via": "weaver"},
	}
	// false means a concurrent press (or the worker) recorded the merge first:
	// the answer below reads the row, and the items are not this call's to move.
	recorded, err := s.prs.SetMerged(ctx, pr.ID, merged.commit, merged.at, ev)
	if err != nil {
		return nil, fmt.Errorf("recording pull request merge: %w", err)
	}
	var moves []PullRequestItemMove
	if recorded && s.itemMover != nil && s.itemWorkflows != nil {
		moves = s.moveMergedItems(ctx, info, pr)
	}
	s.requestMirrorSync(ctx, pr.RepositoryID)
	d, err := s.get(ctx, repoID, number, true)
	if err != nil {
		if !recorded {
			return nil, err
		}
		// The merge and its moves happened, so the caller is not told the merge
		// failed: it gets the pull request this call holds, marked merged at
		// GitHub's time, else the time of this call (SetMerged stamps its own
		// now(), which is as close as this can get), and the moves it made.
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).Int("item_moves", len(moves)).
			Msg("merge: could not re-read the pull request after recording the merge")
		row := *pr
		at := merged.at
		if at.IsZero() {
			at = time.Now().UTC()
		}
		row.State, row.LandedCommit, row.MergedAt = model.PullRequestMerged, &merged.commit, &at
		d = &PullRequestDetail{PullRequest: row, MayWrite: true}
	}
	return &PullRequestMerge{Detail: d, ItemMoves: moves}, nil
}

// githubMerge is a merge GitHub made: its merge commit, the head it merged,
// and when (the zero time when GitHub did not say, which records now).
type githubMerge struct {
	commit, head string
	at           time.Time
}

const (
	// keyGitHubUnconfirmed is the 503 for a read of GitHub that got no answer.
	keyGitHubUnconfirmed = "pull_request_github_unconfirmed"
	// keyMergeUnconfirmed is the 503 for a merge whose outcome nobody knows.
	keyMergeUnconfirmed = "pull_request_merge_unconfirmed"
)

// mergeOnGitHub reads pr's GitHub pull request and merges it at head, or
// finds it merged there already. Every failure is the keyed error Merge
// answers, with a pull sync requested.
func (s *PullRequestService) mergeOnGitHub(ctx context.Context, repo *model.SourceRepo, pr *model.PullRequest, head string) (githubMerge, error) {
	number := *pr.GitHubNumber
	pull, err := s.github.Get(ctx, repo, number)
	if err != nil {
		return githubMerge{}, s.githubRefused(ctx, pr, err, keyGitHubUnconfirmed)
	}
	switch {
	case pull.Merged:
		// GitHub merged it already: an earlier press whose answer was lost, or
		// a merge made on GitHub. This press records it.
		return s.mergedOnGitHub(ctx, pr, pull, head)
	case pull.State == "closed":
		s.requestPullSync(ctx, pr.RepositoryID)
		return githubMerge{}, pullRequestClosed()
	case pull.HeadSHA != head:
		s.requestPullSync(ctx, pr.RepositoryID)
		return githubMerge{}, pullRequestHeadMoved()
	}
	items, err := s.prs.Items(ctx, pr.ID)
	if err != nil {
		return githubMerge{}, fmt.Errorf("loading pull request items: %w", err)
	}
	// Once the merge is sent, a client that disconnects must not cut it short:
	// the outcome would be unknown, and the worker would record a merge made
	// in this press without its transition actions. The client's own timeout
	// bounds the call.
	ctx = context.WithoutCancel(ctx)
	sha, err := s.github.Merge(ctx, repo, number, head, mergeCommitTitle(items, pr.HeadBranch))
	switch {
	case err == nil && sha != "":
		return githubMerge{commit: sha, head: head}, nil
	case err == nil:
		// A 200 without a merge commit: GitHub's pull request says which.
		if again, gerr := s.github.Get(ctx, repo, number); gerr == nil && again.Merged {
			return s.mergedOnGitHub(ctx, pr, again, head)
		}
		err = errors.New("github answered the merge without a merge commit")
	case errors.Is(err, vcs.ErrPullNotMergeable), errors.Is(err, vcs.ErrPullHeadMoved):
		// Another press may have merged it between the read and this merge,
		// and GitHub then refuses this one. A merged pull request is that
		// press's merge, which this one records unless the other did first.
		if again, gerr := s.github.Get(ctx, repo, number); gerr == nil && again.Merged {
			return s.mergedOnGitHub(ctx, pr, again, head)
		}
	}
	return githubMerge{}, s.githubRefused(ctx, pr, err, keyMergeUnconfirmed)
}

// mergedOnGitHub is the merge GitHub reports on pull. One without a merge
// commit is not recorded: the merge is unconfirmed until the worker reads it,
// rather than recorded at a commit GitHub did not make.
func (s *PullRequestService) mergedOnGitHub(ctx context.Context, pr *model.PullRequest, pull model.GitHubPull, head string) (githubMerge, error) {
	if pull.MergeCommitSHA == "" {
		return githubMerge{}, s.githubRefused(ctx, pr,
			errors.New("github reports the pull request merged without a merge commit"), keyMergeUnconfirmed)
	}
	m := githubMerge{commit: pull.MergeCommitSHA, head: pull.HeadSHA}
	if m.head == "" {
		m.head = head
	}
	if pull.MergedAt != nil {
		m.at = *pull.MergedAt
	}
	return m, nil
}

// githubRefused is the keyed error for a failed GitHub call of Merge, after
// requesting a pull sync. An outcome nobody knows is logged with its cause.
func (s *PullRequestService) githubRefused(ctx context.Context, pr *model.PullRequest, err error, unconfirmedKey string) error {
	return s.githubCallFailed(ctx, pr, err, githubCallError(err, unconfirmedKey), unconfirmedKey, "merge: GitHub did not answer")
}

// githubCallFailed is what every failed GitHub call of a pull request does:
// request a pull sync, so the page's picture of GitHub is fresh, log err when
// keyed is the unconfirmed 503 (whose message leaves the cause out), and
// answer keyed.
func (s *PullRequestService) githubCallFailed(ctx context.Context, pr *model.PullRequest, err, keyed error, unconfirmedKey, logMsg string) error {
	s.requestPullSync(ctx, pr.RepositoryID)
	if key, _ := model.ErrorKey(keyed); key == unconfirmedKey {
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).Str("error_key", key).Msg(logMsg)
	}
	return keyed
}

// requestPullSync asks the worker to read the repository's pull requests from
// GitHub at once. Without a PullSync it does nothing; a failure is logged and
// never fails the caller.
func (s *PullRequestService) requestPullSync(ctx context.Context, repoID uuid.UUID) {
	if s.pullSync == nil {
		return
	}
	if _, err := s.pullSync.RequestSync(context.WithoutCancel(ctx), []uuid.UUID{repoID}, 0); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("repository_id", repoID.String()).
			Msg("requesting a pull request sync")
	}
}

// requestMirrorSync asks the worker to fetch the repository's mirror, so
// Weaver's base follows a merge made on GitHub. A failure is logged and never
// fails the caller.
func (s *PullRequestService) requestMirrorSync(ctx context.Context, repoID uuid.UUID) {
	if s.mirrorSync == nil {
		return
	}
	if _, err := s.mirrorSync.RequestSync(ctx, repoID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("repository_id", repoID.String()).
			Msg("requesting a mirror sync after a pull request merge")
	}
}

// moveMergedItems moves each linked item to its workflow's merged status, as
// info, running the transition's actions. It never returns an error: each
// item's outcome is an entry. An item that is gone, has no workflow, whose
// workflow has no merged status, or that is already there has no entry.
func (s *PullRequestService) moveMergedItems(ctx context.Context, info *model.AuthInfo, pr *model.PullRequest) []PullRequestItemMove {
	links, err := s.prs.Items(ctx, pr.ID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).
			Msg("merge: could not list the pull request's items to move")
		return nil
	}
	var moves []PullRequestItemMove
	for _, link := range links {
		if m, ok := s.moveMergedItem(ctx, info, pr, link); ok {
			moves = append(moves, m)
		}
	}
	return moves
}

// moveMergedItem moves one linked item. It answers false when the item needs
// no move and no entry.
func (s *PullRequestService) moveMergedItem(ctx context.Context, info *model.AuthInfo, pr *model.PullRequest, link model.PullRequestItem) (PullRequestItemMove, bool) {
	// Status stays "" until the item's workflow names the target: an item that
	// can't be read has no workflow to ask.
	move := PullRequestItemMove{DisplayID: link.DisplayID}
	item, err := s.items.GetByID(ctx, link.WorkItemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return move, false
		}
		return s.itemMoveFailed(ctx, info, pr, link, nil, move, err), true
	}
	project, err := s.projects.GetByID(ctx, item.ProjectID)
	if err != nil {
		return s.itemMoveFailed(ctx, info, pr, link, item, move, err), true
	}
	wf, err := s.itemWorkflows.For(ctx, project, item.Type)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return move, false
		}
		return s.itemMoveFailed(ctx, info, pr, link, item, move, err), true
	}
	if wf.MergedStatus == nil || *wf.MergedStatus == "" || item.Status == *wf.MergedStatus {
		return move, false
	}
	merged := *wf.MergedStatus
	move.Status, move.StatusName = merged, statusDisplayName(wf, merged)
	_, warnings, err := s.itemMover.UpdateWithWarnings(ctx, info, project.Key, item.ItemNumber,
		UpdateWorkItemInput{Status: &merged, RunTransitionActions: true})
	if err != nil {
		return s.itemMoveFailed(ctx, info, pr, link, item, move, err), true
	}
	move.Moved, move.Warnings = true, warnings
	s.recordItemMove(ctx, info, pr, link, item, move, "")
	return move, true
}

// statusDisplayName is the display name of the status called name in wf: its
// name when it has no display name, and "" when wf lacks the status.
func statusDisplayName(wf *model.Workflow, name string) string {
	for _, st := range wf.Statuses {
		if st.Name == name {
			if st.DisplayName != "" {
				return st.DisplayName
			}
			return st.Name
		}
	}
	return ""
}

// itemMoveFailed finishes move as a failure of err: its reason, a log line, and
// the server log entry.
func (s *PullRequestService) itemMoveFailed(ctx context.Context, info *model.AuthInfo, pr *model.PullRequest, link model.PullRequestItem, item *model.WorkItem, move PullRequestItemMove, err error) PullRequestItemMove {
	key, _ := model.ErrorKey(err)
	switch {
	case errors.Is(err, model.ErrInvalidTransition):
		move.Reason = itemMoveNoTransition
	case key != "":
		move.Reason = key
	default:
		move.Reason = itemMoveFailed
	}
	log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).
		Str("work_item_id", link.WorkItemID.String()).Str("reason", move.Reason).
		Msg("merge: could not move a linked item")
	s.recordItemMove(ctx, info, pr, link, item, move, move.Reason)
	return move
}

// recordItemMove files one server log entry for an item's move: errorKey ""
// for a move that was made. item is nil when the item could not be read, and
// the entry then takes its project from the pull request.
func (s *PullRequestService) recordItemMove(ctx context.Context, info *model.AuthInfo, pr *model.PullRequest, link model.PullRequestItem, item *model.WorkItem, move PullRequestItemMove, errorKey string) {
	e := actorFromInfo(actionEntry("pull_request.item_move", model.ServerLogTriggerRequest), info)
	e.Metadata = map[string]any{"pull_request_id": pr.ID.String()}
	if move.Status != "" {
		e.Metadata["to"] = move.Status
	}
	id := link.WorkItemID
	e.WorkItemID = &id
	projectID := pr.ProjectID
	if item != nil {
		projectID = item.ProjectID
	}
	if projectID != uuid.Nil {
		e.ProjectID = &projectID
	}
	if errorKey != "" {
		e = withErrorKey(e, errorKey)
	}
	recordActivity(ctx, s.log, e)
}

// RetryGitHub is a writer's Try again: it forgets the pull request's stored
// GitHub error, so the worker's next run tries the failed step at once, and
// asks for that run. For an open pull request it also requests a send of its
// head branch: the sync reads the branch's latest failed send as the failure
// until a newer send exists, so without one a push refused before someone
// granted write access would never be tried again. It changes nothing else, so
// it is harmless when no error is stored or the pull request is merged. It
// answers the pull request as it stands after the clear.
func (s *PullRequestService) RetryGitHub(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) (*PullRequestDetail, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, err
	}
	// The clear and the request stand even if the client goes away.
	ctx = context.WithoutCancel(ctx)
	if err := s.prs.ClearGitHubError(ctx, pr.ID); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("clearing the pull request's GitHub error: %w", err)
	}
	s.requestOwnSend(ctx, pr)
	s.requestPullSync(ctx, pr.RepositoryID)
	return s.get(ctx, repoID, number, true)
}

// requestOwnSend requests a send of an open pull request's head branch at its
// stored head, for Try again. It never fails the caller: a refusal (nothing to
// send, a diverged or moved branch, no credential, mirroring off) is the
// sync's to store, and any other failure is logged.
func (s *PullRequestService) requestOwnSend(ctx context.Context, pr *model.PullRequest) {
	if pr.State != model.PullRequestOpen || pr.HeadCommit == nil || !s.GitHubEnabled() || s.branches == nil {
		return
	}
	repo, err := s.repos.GetByID(ctx, pr.RepositoryID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).
			Msg("try again: loading the repository to send the branch")
		return
	}
	if _, err := s.branches.RequestForPullRequest(ctx, repo, pr); err != nil {
		if key, _ := model.ErrorKey(err); key != "" {
			log.Ctx(ctx).Debug().Str("pull_request_id", pr.ID.String()).Str("error_key", key).
				Msg("try again: the branch's send was refused")
			return
		}
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).
			Msg("try again: requesting the branch's send")
	}
}
