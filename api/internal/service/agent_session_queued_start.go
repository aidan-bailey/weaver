package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AgentQueuedStartRepository stores the agent session starts waiting for an
// item's closing session to close (*repository.AgentQueuedStartRepository).
// At most one row exists per work item.
type AgentQueuedStartRepository interface {
	// Upsert queues q, replacing the item's queued or failed row. It returns
	// model.ErrConflict and changes nothing when the item's row is starting.
	Upsert(ctx context.Context, q *model.AgentQueuedStart) error
	// CancelQueued deletes the item's row only when it is queued.
	CancelQueued(ctx context.Context, workItemID uuid.UUID) error
	GetForItem(ctx context.Context, workItemID uuid.UUID) (*model.AgentQueuedStart, error)
	// ListDue returns the queued rows whose next attempt is due at now (none
	// set means due) and the starting rows last touched before staleBefore,
	// oldest first.
	ListDue(ctx context.Context, now, staleBefore time.Time, limit int) ([]model.AgentQueuedStart, error)
	Claim(ctx context.Context, id uuid.UUID, at time.Time) (bool, error)
	Fail(ctx context.Context, id uuid.UUID, key string, at time.Time) error
	// Retry puts a row back to queued after a transient failure: one more
	// attempt, due at next, error key stored, give-up time set to until unless
	// already set. A failed row is skipped.
	Retry(ctx context.Context, id uuid.UUID, key string, next, until, at time.Time) error
	// Release puts a starting row back to queued, nothing else changed.
	Release(ctx context.Context, id uuid.UUID, at time.Time) error
	Delete(ctx context.Context, id uuid.UUID) error
}

// The error keys a queued start fails with, as the Activity tab shows them.
const (
	queuedStartCloseFailed   = "queued_start_close_failed"
	queuedStartItemMoved     = "queued_start_item_moved"
	queuedStartInterrupted   = "queued_start_interrupted"
	queuedStartMoverInactive = "queued_start_mover_inactive"
)

// queuedStartBackoff is how long a queued start waits after its first, second,
// ... failed try; past the end the last step repeats. The worker task runs
// every 15 s, so these are lower bounds.
var queuedStartBackoff = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

// queuedStartRetryLimit is how long a queued start keeps trying: from its first
// transient failure (for a start that waits for a session to be ready, from
// the move). The give-up time is fixed once and never moves.
const queuedStartRetryLimit = time.Hour

// queuedStartDelay is the wait after the attempts-th failed try (1-based):
// steps[attempts-1], or the last step past the end.
func queuedStartDelay(steps []time.Duration, attempts int) time.Duration {
	i := min(max(attempts, 1), len(steps)) - 1
	return steps[i]
}

// queuedStartBatch is how many due rows one Advance looks at.
const queuedStartBatch = 50

// queuedStartBudget is how long one loom.queued_starts run spends on due rows,
// measured from the start of Advance. With loom slow, each start waits out its
// 60 s create timeout, so without a budget a run takes minutes per due row.
// Rows not reached stay as they are for the next run.
const queuedStartBudget = 2 * time.Minute

// QueuedStarter starts an agent session (*AgentSessionService).
type QueuedStarter interface {
	Start(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput) (*model.LoomSession, error)
}

// QueuedStartSessions reads an item's agent sessions (*repository.LoomSessionRepository).
type QueuedStartSessions interface {
	LatestForItem(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error)
	GetForItem(ctx context.Context, id, workItemID uuid.UUID) (*model.LoomSession, error)
	// GetByQueuedStart returns the newest session the queued start created,
	// ended or not; model.ErrNotFound when none.
	GetByQueuedStart(ctx context.Context, queuedStartID uuid.UUID) (*model.LoomSession, error)
	// ListUnconfirmed returns marked sessions with no loom ID that have not
	// ended, oldest first.
	ListUnconfirmed(ctx context.Context, limit int) ([]model.LoomSession, error)
}

// QueuedStartItems loads the work item a queued start is for (*repository.WorkItemRepository).
type QueuedStartItems interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.WorkItem, error)
}

// QueuedStartProjects loads that item's project (*repository.ProjectRepository).
type QueuedStartProjects interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error)
}

// QueuedStartUsers loads the person who moved the item (*repository.UserRepository).
type QueuedStartUsers interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.User, error)
}

// QueuedStartDeps are the collaborators of a QueuedStartService.
type QueuedStartDeps struct {
	Queue    AgentQueuedStartRepository
	Sessions QueuedStartSessions
	Starter  QueuedStarter
	Items    QueuedStartItems
	Projects QueuedStartProjects
	Users    QueuedStartUsers
	Recorder TriggerRecorder // gets the run of an action that posts its output as a comment
	Events   TriggerEvents
	Now      func() time.Time // defaults to time.Now
}

// QueuedStartService starts the agent sessions that a status move queued
// behind the item's closing session.
type QueuedStartService struct {
	d QueuedStartDeps
}

// NewQueuedStartService builds the service, defaulting Now to time.Now.
func NewQueuedStartService(d QueuedStartDeps) *QueuedStartService {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &QueuedStartService{d: d}
}

// Advance is the worker's loom.queued_starts task. It looks at every due
// queued start: it starts the session of one whose old session has ended, and
// leaves one whose old session is still closing for the next run. It returns an
// error only when listing the due rows fails; a row's failure is recorded on
// the row and logged, and the next row goes on. A start is never retried: the
// first attempt may have reached loom. It stops before the next row once
// queuedStartBudget has passed or ctx is done: a shutdown must not claim a row
// it will then fail.
func (s *QueuedStartService) Advance(ctx context.Context) error {
	now := s.d.Now().UTC()
	deadline := now.Add(queuedStartBudget)
	rows, err := s.d.Queue.ListDue(ctx, now, now.Add(-agentStaleStart), queuedStartBatch)
	if err != nil {
		return fmt.Errorf("listing the queued agent session starts: %w", err)
	}
	for i := range rows {
		if ctx.Err() != nil || !s.d.Now().Before(deadline) {
			return nil
		}
		s.advanceOne(ctx, &rows[i])
	}
	return nil
}

func (s *QueuedStartService) advanceOne(ctx context.Context, q *model.AgentQueuedStart) {
	logger := log.Ctx(ctx).With().Str("queued_start", q.ID.String()).Str("work_item", q.WorkItemID.String()).Logger()
	ctx = logger.WithContext(ctx)

	if q.State == model.AgentQueuedStartStarting {
		s.resolveStale(ctx, q)
		return
	}

	if q.AfterSessionID == nil {
		// Its anchor session row was deleted (a row nothing yet queues without
		// one): the start has nothing to wait for or to supersede.
		s.drop(ctx, q)
		return
	}
	old, err := s.d.Sessions.GetForItem(ctx, *q.AfterSessionID, q.WorkItemID)
	if err != nil {
		logger.Error().Err(err).Msg("queued agent start: loading the session it waits for")
		return
	}
	if old.Closing() {
		return
	}
	if old.EndedAt == nil {
		// The close failed and the session is active again. FailClose fails the
		// queued start in the same transaction, so this is a backstop.
		s.fail(ctx, q, queuedStartCloseFailed, nil)
		return
	}

	latest, err := s.d.Sessions.LatestForItem(ctx, q.WorkItemID)
	if err != nil {
		logger.Error().Err(err).Msg("queued agent start: loading the item's latest session")
		return
	}
	if latest.ID != *q.AfterSessionID {
		// Another session started after the old one: it supersedes this start.
		s.drop(ctx, q)
		return
	}

	item, err := s.d.Items.GetByID(ctx, q.WorkItemID)
	if errors.Is(err, model.ErrNotFound) {
		s.drop(ctx, q)
		return
	}
	if err != nil {
		logger.Error().Err(err).Msg("queued agent start: loading the work item")
		return
	}
	if item.Status != q.ToStatus {
		if s.drop(ctx, q) {
			s.recordFailed(ctx, q, &model.AuthInfo{UserID: q.RequestedBy}, queuedStartItemMoved, nil)
		}
		return
	}
	project, err := s.d.Projects.GetByID(ctx, item.ProjectID)
	if errors.Is(err, model.ErrNotFound) {
		s.drop(ctx, q)
		return
	}
	if err != nil {
		logger.Error().Err(err).Msg("queued agent start: loading the project")
		return
	}

	claimed, err := s.d.Queue.Claim(ctx, q.ID, s.d.Now().UTC())
	if err != nil {
		logger.Error().Err(err).Msg("queued agent start: claiming")
		return
	}
	if !claimed {
		return
	}

	// The session may take a minute to start, and the shutdown that cuts it
	// short must not leave the row starting with no record of why.
	base := context.WithoutCancel(ctx)
	user, err := s.d.Users.GetByID(base, q.RequestedBy)
	switch {
	case errors.Is(err, model.ErrNotFound) || (err == nil && !user.IsActive):
		s.fail(base, q, queuedStartMoverInactive, nil)
		return
	case err != nil:
		logger.Error().Err(err).Msg("queued agent start: loading the mover")
		s.fail(base, q, reasonTransitionDispatchError, nil)
		return
	}
	info := &model.AuthInfo{UserID: user.ID, Email: user.Email, GlobalRole: user.GlobalRole}

	sentAt := s.d.Now().UTC()
	row, err := s.d.Starter.Start(ctx, info, project.Key, item.ItemNumber, StartAgentInput{
		TransitionPrompt:  q.Prompt,
		PostOutput:        q.PostOutput,
		AllowHomeRepo:     q.AllowHomeRepo,
		SkipStartProgress: true,
	})
	if err != nil {
		key, params := model.ErrorKey(err)
		if key == "" {
			logger.Error().Err(err).Msg("queued agent start: starting the session")
			key = reasonTransitionDispatchError
		}
		if key == "agent_session_active" {
			// A session already runs (a hand Start won the race): the start is
			// superseded, which is no failure to report.
			s.drop(base, q)
			return
		}
		s.fail(base, q, key, params)
		return
	}

	// A delete that fails leaves the row starting; the stale rule finds the
	// session this start created and deletes it then.
	if err := s.d.Queue.Delete(base, q.ID); err != nil {
		logger.Error().Err(err).Msg("queued agent start: deleting the started row")
	}
	if q.PostOutput {
		action := model.TransitionAction{
			ActionType: q.ActionType, Position: q.ActionPosition, PostOutputAsComment: true,
		}
		if q.ActionID != nil {
			action.ID = *q.ActionID
		}
		if err := s.d.Recorder.RecordRun(base, TransitionRunInput{
			Action:      action,
			WorkItemID:  q.WorkItemID,
			WorkflowID:  derefUUID(q.WorkflowID),
			Dispatch:    &SessionDispatch{RowID: row.ID, Outcome: DispatchStarted, SentAt: &sentAt},
			FromStatus:  q.FromStatus,
			ToStatus:    q.ToStatus,
			TriggeredBy: q.RequestedBy,
		}); err != nil {
			logger.Error().Err(err).Msg("queued agent start: recording the run for its output comment")
		}
	}
	createTransitionActionEvent(base, s.d.Events, info, transitionActionRunEvent, s.eventFor(q), map[string]interface{}{
		"outcome":    DispatchStarted,
		"session_id": row.ID.String(),
	})
}

// CloseFailed records the failed event of the start waiting on row, whose close
// failed for good. FailClose has already failed that start with
// queued_start_close_failed, in the statement that cleared the close, so the
// row is failed and nothing else reports it: Advance skips failed rows. It
// records nothing when the item's row is not that failure of row's close.
func (s *QueuedStartService) CloseFailed(ctx context.Context, row *model.LoomSession) {
	q, err := s.d.Queue.GetForItem(ctx, row.WorkItemID)
	if err != nil {
		if !errors.Is(err, model.ErrNotFound) {
			log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).
				Msg("queued agent start: loading the start waiting on a failed close")
		}
		return
	}
	if q.AfterSessionID == nil || *q.AfterSessionID != row.ID || q.State != model.AgentQueuedStartFailed || q.Error == nil || *q.Error != queuedStartCloseFailed {
		return
	}
	s.recordFailed(ctx, q, &model.AuthInfo{UserID: q.RequestedBy}, queuedStartCloseFailed, nil)
}

// resolveStale settles a starting row nobody finished: the worker that claimed
// it died or lost its database. When the item's open session was started by the
// mover after the claim, the start worked and the row goes. Otherwise it fails,
// never retried, because the attempt may have reached loom.
func (s *QueuedStartService) resolveStale(ctx context.Context, q *model.AgentQueuedStart) {
	latest, err := s.d.Sessions.LatestForItem(ctx, q.WorkItemID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Msg("queued agent start: loading the item's latest session")
		return
	}
	if err == nil && latest.EndedAt == nil && latest.StartedBy != nil && *latest.StartedBy == q.RequestedBy &&
		latest.CreatedAt.After(q.UpdatedAt) {
		s.drop(ctx, q)
		return
	}
	s.fail(ctx, q, queuedStartInterrupted, nil)
}

// drop deletes the row and reports whether it did.
func (s *QueuedStartService) drop(ctx context.Context, q *model.AgentQueuedStart) bool {
	if err := s.d.Queue.Delete(ctx, q.ID); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("queued agent start: deleting the row")
		return false
	}
	return true
}

// fail marks the row failed with key and records the failed event, as the
// mover. The event follows a Fail call that did not error, so a retry of a row
// that could not be marked does not repeat it. Fail also returns nil when no
// row matched; with one worker that cannot happen, so the event is not
// guarded against it.
func (s *QueuedStartService) fail(ctx context.Context, q *model.AgentQueuedStart, key string, params map[string]string) {
	if err := s.d.Queue.Fail(ctx, q.ID, key, s.d.Now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("reason", key).Msg("queued agent start: marking the row failed")
		return
	}
	s.recordFailed(ctx, q, &model.AuthInfo{UserID: q.RequestedBy}, key, params)
}

func (s *QueuedStartService) recordFailed(ctx context.Context, q *model.AgentQueuedStart, info *model.AuthInfo, key string, params map[string]string) {
	extra := map[string]interface{}{"reason": key}
	if len(params) > 0 {
		extra["reason_params"] = params
	}
	createTransitionActionEvent(ctx, s.d.Events, info, transitionActionFailedEvent, s.eventFor(q), extra)
}

// eventFor is the move and action the row's events are about.
func (s *QueuedStartService) eventFor(q *model.AgentQueuedStart) transitionActionEvent {
	return transitionActionEvent{
		ItemID: q.WorkItemID,
		From:   q.FromStatus, To: q.ToStatus,
		FromName: q.FromName, ToName: q.ToName,
		ActionID: q.ActionID, ActionType: q.ActionType, ActionNumber: q.ActionNumber,
	}
}

func derefUUID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}
