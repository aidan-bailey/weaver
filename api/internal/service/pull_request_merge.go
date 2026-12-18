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
)

// PullRequestMerge is Merge's answer: the pull request, and loom's answer to
// the land, unchanged. Land is nil when the pull request was already merged.
// ItemMoves is what this call did with the linked items whose workflow names a
// merged status; it is empty when nothing moved, and always empty for a call
// that did not record the merge.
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

func pullRequestClosed() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_closed",
		"this pull request is closed; reopen it to merge", nil)
}

func pullRequestHeadMoved() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_head_moved",
		"the pull request's head moved since the page loaded", nil)
}

func pullRequestSessionEnded() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_session_ended",
		"the session has ended, and Merge needs a live session", nil)
}

// Merge lands an open pull request's own session through loom and records the
// merge. head is the commit the caller reviewed; it must be the stored head,
// and loom lands exactly it. Merging a merged pull request answers it
// unchanged, landing nothing. Owners, admins and members may merge.
//
// The land is loom's, so a loom error passes through and records nothing. When
// a concurrent Merge recorded the merge first, the answer is the current row
// with loom's answer for this call.
//
// The call that records the merge then moves each linked item to its
// workflow's merged status, as the merging user, running the transition's
// actions. A move that cannot be made never fails the merge: its outcome is an
// entry of ItemMoves.
func (s *PullRequestService) Merge(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, head string) (*PullRequestMerge, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, err
	}
	switch pr.State {
	case model.PullRequestMerged:
		d, err := s.detail(ctx, pr)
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
	if pr.SessionID == nil {
		return nil, pullRequestSessionEnded()
	}
	row, err := s.sessions.GetByID(ctx, *pr.SessionID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, pullRequestSessionEnded()
		}
		return nil, fmt.Errorf("loading pull request session: %w", err)
	}
	if row.EndedAt != nil || row.LoomSessionID == nil {
		return nil, pullRequestSessionEnded()
	}
	if s.lander == nil {
		return nil, errLoomNotConfigured()
	}
	raw, err := s.lander.LandSession(ctx, row, head)
	if err != nil {
		return nil, err
	}
	// Loom has landed the work. From here the record must not depend on the
	// request: a client that disconnected while the land ran cancelled ctx, and
	// a merge that stays unrecorded leaves the work on main under an open pull request.
	ctx = context.WithoutCancel(ctx)
	var landed struct {
		Base    string `json:"base"`
		Already bool   `json:"already"`
	}
	_ = json.Unmarshal(raw, &landed) // an answer without them records zero values
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		ActorID:   &info.UserID,
		EventType: model.PullRequestEventMerged,
		Metadata:  map[string]any{"commit": head, "base": landed.Base, "already": landed.Already},
	}
	// false means a concurrent Merge or a close got there first: the answer
	// below reads whatever the row now is, and the items are not this call's to
	// move.
	recorded, err := s.prs.SetMerged(ctx, pr.ID, head, time.Time{}, ev)
	if err != nil {
		return nil, fmt.Errorf("recording pull request merge: %w", err)
	}
	var moves []PullRequestItemMove
	if recorded && s.itemMover != nil && s.itemWorkflows != nil {
		moves = s.moveMergedItems(ctx, info, pr)
	}
	d, err := s.get(ctx, repoID, number)
	if err != nil {
		if !recorded {
			return nil, err
		}
		// The merge and its moves happened, so the caller is not told the merge
		// failed: it gets the pull request this call holds, marked merged at the time of this call
		// (SetMerged stamps its own now(), which is as close as this can get),
		// and the moves it made.
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).Int("item_moves", len(moves)).
			Msg("merge: could not re-read the pull request after recording the merge")
		merged := *pr
		now := time.Now().UTC()
		merged.State, merged.LandedCommit, merged.MergedAt = model.PullRequestMerged, &head, &now
		d = &PullRequestDetail{PullRequest: merged}
	}
	return &PullRequestMerge{Detail: d, Land: raw, ItemMoves: moves}, nil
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
