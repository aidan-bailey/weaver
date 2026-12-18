package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// pullRequestLinks lists a pull request's linked items
// (*repository.PullRequestRepository).
type pullRequestLinks interface {
	Items(ctx context.Context, prID uuid.UUID) ([]model.PullRequestItem, error)
}

// mergedItemProjects reads a linked item's project (repository.ProjectRepository).
type mergedItemProjects interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error)
}

// mergedItemMover moves a merged pull request's linked items to their
// workflows' merged status; PullRequestService and PullRequestGitHubService
// each hold one. With no mover or no workflows it moves nothing. log is
// optional: it gets one server log entry per item moved or not moved.
type mergedItemMover struct {
	links     pullRequestLinks
	items     PullRequestItems
	projects  mergedItemProjects
	workflows PullRequestItemWorkflows
	mover     PullRequestItemMover
	log       ActivityRecorder
}

// systemMergeActor is who a merge read from GitHub moves items as: a system
// key, which the item's Activity shows as the system's. It is a new value at
// each call.
func systemMergeActor() *model.AuthInfo {
	return &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyName: "github-pull-requests"}
}

// move moves each item linked to pr to its workflow's merged status, as info,
// running the transition's actions only when runActions is set (a person's
// press in Weaver; never the worker), and logs each move under trigger. It
// never returns an error: each item's outcome is an entry. An item that is
// gone, has no workflow, whose workflow has no merged status, or that is
// already there has no entry.
func (m *mergedItemMover) move(ctx context.Context, info *model.AuthInfo, pr *model.PullRequest, runActions bool, trigger string) []PullRequestItemMove {
	if m == nil || m.mover == nil || m.workflows == nil || m.links == nil || m.items == nil || m.projects == nil {
		return nil
	}
	links, err := m.links.Items(ctx, pr.ID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", pr.ID.String()).
			Msg("merge: could not list the pull request's items to move")
		return nil
	}
	run := itemMoveRun{info: info, pr: pr, runActions: runActions, trigger: trigger}
	var moves []PullRequestItemMove
	for _, link := range links {
		if mv, ok := m.moveOne(ctx, run, link); ok {
			moves = append(moves, mv)
		}
	}
	return moves
}

// itemMoveRun is one move call: who moves, the pull request, whether the
// transition's actions run, and the log trigger.
type itemMoveRun struct {
	info       *model.AuthInfo
	pr         *model.PullRequest
	runActions bool
	trigger    string
}

// moveOne moves one linked item. It answers false when the item needs no move
// and no entry.
func (m *mergedItemMover) moveOne(ctx context.Context, run itemMoveRun, link model.PullRequestItem) (PullRequestItemMove, bool) {
	// Status stays "" until the item's workflow names the target: an item that
	// can't be read has no workflow to ask.
	move := PullRequestItemMove{DisplayID: link.DisplayID}
	item, err := m.items.GetByID(ctx, link.WorkItemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return move, false
		}
		return m.failed(ctx, run, link, nil, move, err), true
	}
	project, err := m.projects.GetByID(ctx, item.ProjectID)
	if err != nil {
		return m.failed(ctx, run, link, item, move, err), true
	}
	wf, err := m.workflows.For(ctx, project, item.Type)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return move, false
		}
		return m.failed(ctx, run, link, item, move, err), true
	}
	if wf.MergedStatus == nil || *wf.MergedStatus == "" || item.Status == *wf.MergedStatus {
		return move, false
	}
	merged := *wf.MergedStatus
	move.Status, move.StatusName = merged, statusDisplayName(wf, merged)
	_, warnings, err := m.mover.UpdateWithWarnings(ctx, run.info, project.Key, item.ItemNumber,
		UpdateWorkItemInput{Status: &merged, RunTransitionActions: run.runActions})
	if err != nil {
		return m.failed(ctx, run, link, item, move, err), true
	}
	move.Moved, move.Warnings = true, warnings
	m.record(ctx, run, link, item, move, "")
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

// failed finishes move as a failure of err: its reason, a log line, and the
// server log entry.
func (m *mergedItemMover) failed(ctx context.Context, run itemMoveRun, link model.PullRequestItem, item *model.WorkItem, move PullRequestItemMove, err error) PullRequestItemMove {
	key, _ := model.ErrorKey(err)
	switch {
	case errors.Is(err, model.ErrInvalidTransition):
		move.Reason = itemMoveNoTransition
	case key != "":
		move.Reason = key
	default:
		move.Reason = itemMoveFailed
	}
	log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", run.pr.ID.String()).
		Str("work_item_id", link.WorkItemID.String()).Str("reason", move.Reason).
		Msg("merge: could not move a linked item")
	m.record(ctx, run, link, item, move, move.Reason)
	return move
}

// record files one server log entry for an item's move: errorKey "" for a
// move that was made. item is nil when the item could not be read, and the
// entry then takes its project from the pull request.
func (m *mergedItemMover) record(ctx context.Context, run itemMoveRun, link model.PullRequestItem, item *model.WorkItem, move PullRequestItemMove, errorKey string) {
	e := actorFromInfo(actionEntry("pull_request.item_move", run.trigger), run.info)
	e.Metadata = map[string]any{"pull_request_id": run.pr.ID.String()}
	if move.Status != "" {
		e.Metadata["to"] = move.Status
	}
	id := link.WorkItemID
	e.WorkItemID = &id
	projectID := run.pr.ProjectID
	if item != nil {
		projectID = item.ProjectID
	}
	if projectID != uuid.Nil {
		e.ProjectID = &projectID
	}
	if errorKey != "" {
		e = withErrorKey(e, errorKey)
	}
	recordActivity(ctx, m.log, e)
}
