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
	// Fail marks a queued or starting row failed with key and its params, and
	// reports whether it did: false when the row is gone, replaced or already
	// failed.
	Fail(ctx context.Context, id uuid.UUID, key string, params map[string]string, at time.Time) (bool, error)
	// Retry puts a row back to queued after a transient failure: one more
	// attempt, due at next, error key stored, give-up time set to until unless
	// already set. A failed row is skipped.
	Retry(ctx context.Context, id uuid.UUID, key string, next, until, at time.Time) error
	// Release puts a starting row back to queued, nothing else changed.
	Release(ctx context.Context, id uuid.UUID, at time.Time) error
	// ReleaseRead puts a starting row back to queued after a read that reached
	// the session, blanking the last try's transient reason: "" when one was
	// set, so a later transient failure is not taken for the first.
	ReleaseRead(ctx context.Context, id uuid.UUID, at time.Time) error
	// Delete removes the row and reports whether it did: false when it is gone
	// or replaced.
	Delete(ctx context.Context, id uuid.UUID) (bool, error)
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

// QueuedStarter starts an agent session, confirms a start loom gave no clear
// answer to, and prompts a session that was not ready (*AgentSessionService).
type QueuedStarter interface {
	Start(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput) (*model.LoomSession, error)
	ConfirmStart(ctx context.Context, row *model.LoomSession, create *ConfirmCreate) (adopted bool, err error)
	DiscardUnconfirmed(ctx context.Context, row *model.LoomSession)
	PromptQueued(ctx context.Context, row *model.LoomSession, prompt string, by uuid.UUID) (*SessionDispatch, error)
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
	Log      ActivityRecorder // optional: gets one server log entry per start that ends
	Now      func() time.Time // defaults to time.Now
	// Backoff is the wait after each failed try (queuedStartDelay's steps), and
	// RetryLimit how long after its first transient failure a start gives up;
	// they default to queuedStartBackoff and queuedStartRetryLimit.
	Backoff    []time.Duration
	RetryLimit time.Duration
}

// QueuedStartService starts the agent sessions that a status move queued. It
// waits for the item's session to close, or to be ready for a prompt; retries
// a start loom could not take, with backoff; confirms a start whose create had
// no clear answer; gives up at the start's limit; settles tries that died; and
// sweeps unwanted kept session rows.
type QueuedStartService struct {
	d QueuedStartDeps
}

// NewQueuedStartService builds the service, defaulting Now to time.Now and the
// backoff and limit to queuedStartBackoff and queuedStartRetryLimit.
func NewQueuedStartService(d QueuedStartDeps) *QueuedStartService {
	if d.Now == nil {
		d.Now = time.Now
	}
	if len(d.Backoff) == 0 {
		d.Backoff = queuedStartBackoff
	}
	if d.RetryLimit == 0 {
		d.RetryLimit = queuedStartRetryLimit
	}
	return &QueuedStartService{d: d}
}

// Advance is the worker's loom.queued_starts task. It looks at every due
// queued start: it starts the session of one whose old session has ended (or
// that waits on none), confirms with loom a start an earlier try left unclear,
// and leaves one whose old session is still closing for the next run. A try
// that fails transiently is retried with a backoff until the start's give-up
// time. A start waiting for its session to be ready prompts it once it can
// take the prompt. After the due rows it sweeps the kept session rows nothing
// wants. It returns an error only when listing the due rows fails; a row's
// failure is recorded on the row and logged, and the next row goes on. It
// stops before the next row once queuedStartBudget has passed or ctx is done:
// a shutdown must not claim a row it will then fail, and a shutdown that comes
// just after a claim puts the row back to queued.
func (s *QueuedStartService) Advance(ctx context.Context) error {
	now := s.d.Now().UTC()
	deadline := now.Add(queuedStartBudget)
	rows, err := s.d.Queue.ListDue(ctx, now, now.Add(-agentStaleStart), queuedStartBatch)
	if err != nil {
		return fmt.Errorf("listing the queued agent session starts: %w", err)
	}
	stopped := func() bool { return ctx.Err() != nil || !s.d.Now().Before(deadline) }
	for i := range rows {
		if stopped() {
			return nil
		}
		s.advanceOne(ctx, &rows[i])
	}
	s.sweepUnwanted(ctx, stopped)
	return nil
}

func (s *QueuedStartService) advanceOne(ctx context.Context, q *model.AgentQueuedStart) {
	logger := log.Ctx(ctx).With().Str("queued_start", q.ID.String()).Str("work_item", q.WorkItemID.String()).Logger()
	ctx = logger.WithContext(ctx)

	if q.State == model.AgentQueuedStartStarting {
		s.resolveStale(ctx, q)
		return
	}

	own, ok := s.ownRow(ctx, q)
	if !ok {
		return
	}
	if own != nil && own.LoomSessionID != nil {
		// Someone adopted or finished the start: it worked, even past its
		// give-up time. A session that exists is never reported as failed.
		s.finish(ctx, q, own.ID, own.CreatedAt)
		return
	}
	if q.RetryUntil != nil && !s.d.Now().UTC().Before(*q.RetryUntil) {
		s.giveUp(ctx, q, own)
		return
	}
	var target *model.LoomSession // a ready row's open session, which gets the prompt
	if q.WaitFor == model.AgentQueuedStartWaitReady {
		var wait bool
		if target, wait = s.readyTarget(ctx, q); wait {
			return
		}
	} else if q.AfterSessionID != nil {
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
	}

	latest, err := s.d.Sessions.LatestForItem(ctx, q.WorkItemID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		logger.Error().Err(err).Msg("queued agent start: loading the item's latest session")
		return
	}
	if err == nil && supersededBy(q, own, latest) {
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
		// The failed event is this end's entry, so the drop records none.
		if s.deleteRow(ctx, q) {
			s.recordFailed(ctx, q, moverInfo(q), queuedStartItemMoved, nil)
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

	// The session may take a minute to start, and the shutdown that cuts it
	// short must not leave the row starting with no record of why: from the
	// claim on, nothing is cut short.
	base := context.WithoutCancel(ctx)
	claimed, err := s.d.Queue.Claim(base, q.ID, s.d.Now().UTC())
	if err != nil {
		logger.Error().Err(err).Msg("queued agent start: claiming")
		return
	}
	if !claimed {
		return
	}
	if ctx.Err() != nil {
		// Shut down since the checks: a start begun now would fail on the
		// cancelled context and be recorded as failed for good.
		s.release(base, q)
		return
	}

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
	info := &model.AuthInfo{UserID: user.ID, Email: user.Email, GlobalRole: user.GlobalRole, Kind: user.Kind}
	queuedID := q.ID
	in := StartAgentInput{
		TransitionPrompt: q.Prompt,
		PostOutput:       q.PostOutput,
		AllowHomeRepo:    q.AllowHomeRepo,
		ContinueBranch:   q.ContinueBranch,
		QueuedStartID:    &queuedID,
		AgentID:          q.AgentID,
	}

	if target != nil && own == nil {
		s.promptReady(base, q, target, project.Key, item.ItemNumber)
		return
	}

	if own != nil {
		// An earlier try left the start unclear: ask loom whether it has the
		// session. A closing or ended row is looked up, never created again.
		create := lookupOnly(q.ContinueBranch)
		if !own.Closing() && own.EndedAt == nil {
			create = &ConfirmCreate{Info: info, ProjectKey: project.Key, ItemNumber: item.ItemNumber, In: in}
		}
		adopted, err := s.d.Starter.ConfirmStart(ctx, own, create)
		if err == nil && adopted {
			s.finish(base, q, own.ID, own.CreatedAt)
			return
		}
		s.tryFailed(base, q, own, err)
		return
	}

	sentAt := s.d.Now().UTC()
	row, err := s.d.Starter.Start(ctx, info, project.Key, item.ItemNumber, in)
	if err != nil {
		s.tryFailed(base, q, nil, err)
		return
	}
	s.finish(base, q, row.ID, sentAt)
}

// readyTarget is the session a start waiting for it to be ready prompts: the
// row's open session. wait is true when this run does nothing more: the
// session is closing (the start waits for the close) or has no loom ID yet. A
// session that is gone or has ended returns nil and no wait: the start goes on
// as a start of a new session.
func (s *QueuedStartService) readyTarget(ctx context.Context, q *model.AgentQueuedStart) (target *model.LoomSession, wait bool) {
	if q.AfterSessionID == nil {
		return nil, false
	}
	row, err := s.d.Sessions.GetForItem(ctx, *q.AfterSessionID, q.WorkItemID)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return nil, false
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Msg("queued agent start: loading the session it waits for")
		return nil, true
	case row.EndedAt != nil:
		return nil, false
	case row.Closing(), row.LoomSessionID == nil:
		return nil, true
	}
	return row, false
}

// promptReady is one try at prompting target, the open session q waited for,
// with q's prompt (and, for a post-output action, the note the move would have
// added). A prompt that was sent finishes the start. One that cannot be taken
// yet puts the row back with the last try's transient reason blanked: loom
// answered, so a give-up says what the session was doing instead. One whose
// session loom no longer has (the next run starts a new one) puts the row back
// unchanged. One that provably delivered nothing is retried with a backoff.
// Any other failure fails the start, the prompt never sent again: it may have
// been delivered.
func (s *QueuedStartService) promptReady(ctx context.Context, q *model.AgentQueuedStart, target *model.LoomSession, projectKey string, itemNumber int) {
	sent := q.Prompt
	if q.PostOutput {
		sent += postOutputNote(fmt.Sprintf("%s-%d", projectKey, itemNumber))
	}
	d, err := s.d.Starter.PromptQueued(ctx, target, sent, q.RequestedBy)
	key, params := model.ErrorKey(err)
	switch {
	case err == nil && d != nil:
		s.complete(ctx, q, d)
	case err == nil:
		if err := s.d.Queue.ReleaseRead(ctx, q.ID, s.d.Now().UTC()); err != nil {
			log.Ctx(ctx).Error().Err(err).Msg("queued agent start: putting the row back to queued after a read")
		}
	case key == "agent_session_gone":
		s.release(ctx, q)
	case isPromptNotSent(err):
		if key == "" {
			key = "loom_unreachable"
		}
		log.Ctx(ctx).Warn().Err(err).Msg("queued agent start: the prompt was not sent; retrying")
		s.retry(ctx, q, key)
	default:
		if key == "" {
			log.Ctx(ctx).Error().Err(err).Msg("queued agent start: prompting the session")
			key = reasonTransitionDispatchError
		}
		s.fail(ctx, q, key, params)
	}
}

// ownRow is the session row q's start marked, or nil when it has none. ok is
// false when it could not be read; the row is then left for the next run.
func (s *QueuedStartService) ownRow(ctx context.Context, q *model.AgentQueuedStart) (own *model.LoomSession, ok bool) {
	own, err := s.d.Sessions.GetByQueuedStart(ctx, q.ID)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return nil, true
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Msg("queued agent start: loading the session it marked")
		return nil, false
	}
	return own, true
}

// supersededBy reports whether latest, the item's latest session, is newer
// than q: another session than the one q waits on, or for a q that waits on
// none, one created after q. q's own marked row never supersedes it.
func supersededBy(q *model.AgentQueuedStart, own, latest *model.LoomSession) bool {
	if own != nil && latest.ID == own.ID {
		return false
	}
	if q.AfterSessionID == nil {
		return latest.CreatedAt.After(q.CreatedAt)
	}
	return latest.ID != *q.AfterSessionID
}

// giveUp ends q at its give-up time. A start with an own row loom never
// confirmed asks loom once more, a lookup that never creates: retry caps the
// last try at the give-up time, so without it a session loom made late would
// lose its keys unasked. A session found is adopted and the start finishes.
// Otherwise (nothing found, a failed lookup, a loom too old to look up) q fails
// with its last transient reason (for a start waiting for its session to be
// ready and never failed transiently, the session's state), then its own row
// is discarded, never waiting past the limit. A session found that the row
// failed to record also fails q, but keeps the row: it holds a live session's
// keys, and the unconfirmed sweep looks it up again. This narrows the window
// and does not close it: a session loom creates after this lookup still loses
// its keys. The order matters: a crash between the fail and the discard leaves
// a row nothing wants, which the unconfirmed sweep handles.
func (s *QueuedStartService) giveUp(ctx context.Context, q *model.AgentQueuedStart, own *model.LoomSession) {
	discard := false
	if own != nil && own.LoomSessionID == nil {
		adopted, err := s.d.Starter.ConfirmStart(ctx, own, lookupOnly(q.ContinueBranch))
		if err == nil && adopted {
			s.finish(ctx, q, own.ID, own.CreatedAt)
			return
		}
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("queued agent start: the last lookup before giving up failed")
		}
		discard = !isStartUnconfirmed(err)
	}
	key := "loom_unreachable"
	switch {
	case q.RetryError != nil && *q.RetryError != "":
		key = *q.RetryError
	case q.WaitFor == model.AgentQueuedStartWaitReady:
		key = s.notReadyReason(ctx, q)
	}
	if s.fail(ctx, q, key, nil) && discard {
		s.d.Starter.DiscardUnconfirmed(ctx, own)
	}
}

// notReadyReason is why a start waiting for its session to be ready could not
// prompt it: agent_session_paused for a session stored Paused or Recoverable,
// else agent_session_starting.
func (s *QueuedStartService) notReadyReason(ctx context.Context, q *model.AgentQueuedStart) string {
	if q.AfterSessionID != nil {
		row, err := s.d.Sessions.GetForItem(ctx, *q.AfterSessionID, q.WorkItemID)
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			log.Ctx(ctx).Error().Err(err).Msg("queued agent start: loading the session it waits for")
		}
		if err == nil && atRest(row.Status) {
			return "agent_session_paused"
		}
	}
	return "agent_session_starting"
}

// tryFailed settles a try that did not start the session (err nil: loom has
// none, and nothing was created). own is the start's marked row, or nil when
// the try was a Start. A create that never connected or got no clear answer,
// a failed lookup, loom unreachable and any unkeyed failure while confirming
// are failed tries, retried; a create loom refused (401 included), and an
// unkeyed failure of a fresh Start, fail the start.
func (s *QueuedStartService) tryFailed(ctx context.Context, q *model.AgentQueuedStart, own *model.LoomSession, err error) {
	logger := log.Ctx(ctx)
	if errors.Is(err, errLookupUnsupported) {
		// Loom is too old to confirm the start: it fails, and the unconfirmed
		// row goes.
		if s.fail(ctx, q, "loom_unreachable", nil) && own != nil {
			s.d.Starter.DiscardUnconfirmed(ctx, own)
		}
		return
	}
	key, params := model.ErrorKey(err)
	switch {
	case err == nil, errors.Is(err, errLookupFailed), isStartNotSent(err), isStartUnconfirmed(err), key == "loom_unreachable",
		key == "" && own != nil:
		// An unkeyed failure while confirming (a store error in the lookup's
		// checks or the create again) may leave loom holding the session: it is
		// a failed try too, and own is kept.
		if key == "" {
			key = "loom_unreachable"
		}
		if err != nil {
			logger.Warn().Err(err).Msg("queued agent start: a try failed; retrying")
		}
		s.retry(ctx, q, key)
	case key == "agent_session_active":
		// A session already runs (a hand Start won the race): the start is
		// superseded, which is no failure to report.
		s.drop(ctx, q)
	case key == "":
		logger.Error().Err(err).Msg("queued agent start: starting the session")
		s.fail(ctx, q, reasonTransitionDispatchError, nil)
	default:
		// A refused create or a failed check fails the start. Loom refusing a
		// create again (loom_rejected) also discards the unconfirmed row; any
		// other failure leaves it to the unconfirmed sweep.
		if s.fail(ctx, q, key, params) && key == "loom_rejected" && own != nil {
			s.d.Starter.DiscardUnconfirmed(ctx, own)
		}
	}
}

// retry puts q back to wait after a try that failed with key: the next try
// after the backoff, never past the give-up time, which is set one RetryLimit
// from now at the first failure and never moved. The first transient failure
// records the retrying event, unless the move already did.
func (s *QueuedStartService) retry(ctx context.Context, q *model.AgentQueuedStart, key string) {
	now := s.d.Now().UTC()
	until := now.Add(s.d.RetryLimit)
	if q.RetryUntil != nil {
		until = q.RetryUntil.UTC()
	}
	next := now.Add(queuedStartDelay(s.d.Backoff, q.Attempts+1))
	if next.After(until) {
		next = until
	}
	if err := s.d.Queue.Retry(ctx, q.ID, key, next, until, now); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("reason", key).Msg("queued agent start: putting the row back to retry")
		return
	}
	if q.RetryError == nil {
		s.recordFailed(ctx, q, moverInfo(q), reasonQueuedStartRetrying,
			map[string]string{"until": until.Format(time.RFC3339)})
	}
}

// finish ends a start that worked, with session row rowID: it deletes q, then
// records the run (for its output comment) and the started event, the prompt
// sent at sentAt. A delete that fails records nothing: the row stays and a
// later run finds the marked row's loom ID and finishes it then.
func (s *QueuedStartService) finish(ctx context.Context, q *model.AgentQueuedStart, rowID uuid.UUID, sentAt time.Time) {
	s.complete(ctx, q, &SessionDispatch{RowID: rowID, Outcome: DispatchStarted, SentAt: &sentAt})
}

// complete ends a start whose action worked as d says (a started session, or a
// prompted one): the delete first, then the run and the event, as finish does.
// It records them even when the delete found no row (a start that finishes
// without a claim, in advanceOne or giveUp, may have been cancelled or
// replaced meanwhile): the session exists, or got the prompt, so what the
// action did is recorded.
func (s *QueuedStartService) complete(ctx context.Context, q *model.AgentQueuedStart, d *SessionDispatch) {
	logger := log.Ctx(ctx)
	if _, err := s.d.Queue.Delete(ctx, q.ID); err != nil {
		logger.Error().Err(err).Msg("queued agent start: deleting the started row")
		return
	}
	if q.PostOutput {
		action := model.TransitionAction{
			ActionType: q.ActionType, Position: q.ActionPosition, PostOutputAsComment: true,
		}
		if q.ActionID != nil {
			action.ID = *q.ActionID
		}
		if err := s.d.Recorder.RecordRun(ctx, TransitionRunInput{
			Action:      action,
			WorkItemID:  q.WorkItemID,
			WorkflowID:  derefUUID(q.WorkflowID),
			Dispatch:    d,
			FromStatus:  q.FromStatus,
			ToStatus:    q.ToStatus,
			TriggeredBy: q.RequestedBy,
		}); err != nil {
			logger.Error().Err(err).Msg("queued agent start: recording the run for its output comment")
		}
	}
	createTransitionActionEvent(ctx, s.d.Events, s.d.Log, moverInfo(q), transitionActionRunEvent, s.eventFor(q), map[string]interface{}{
		"outcome":    d.Outcome,
		"session_id": d.RowID.String(),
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
	s.recordFailed(ctx, q, moverInfo(q), queuedStartCloseFailed, nil)
}

// resolveStale settles a starting row nobody finished: the worker that claimed
// it died or lost its database. By what the dead try left: a marked row with a
// loom ID means the start worked, and it is finished; one without is put back
// to be confirmed. With no marked row, a start waiting for its session to be
// ready whose session is open with a loom ID may have had its prompt
// delivered, so it fails and is never sent again; any other is put back to be
// tried again.
func (s *QueuedStartService) resolveStale(ctx context.Context, q *model.AgentQueuedStart) {
	own, ok := s.ownRow(ctx, q)
	if !ok {
		return
	}
	switch {
	case own != nil && own.LoomSessionID != nil:
		s.finish(ctx, q, own.ID, own.CreatedAt)
		return
	case own == nil && q.WaitFor == model.AgentQueuedStartWaitReady && q.AfterSessionID != nil:
		row, err := s.d.Sessions.GetForItem(ctx, *q.AfterSessionID, q.WorkItemID)
		if err != nil && !errors.Is(err, model.ErrNotFound) {
			log.Ctx(ctx).Error().Err(err).Msg("queued agent start: loading the session it waits for")
			return
		}
		if err == nil && row.EndedAt == nil && row.LoomSessionID != nil {
			s.fail(ctx, q, queuedStartInterrupted, nil)
			return
		}
	}
	s.release(ctx, q)
}

// release puts a starting row back to queued, as it was.
func (s *QueuedStartService) release(ctx context.Context, q *model.AgentQueuedStart) {
	if err := s.d.Queue.Release(ctx, q.ID, s.d.Now().UTC()); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("queued agent start: putting the row back to queued")
	}
}

// sweepUnwanted looks at each marked session row with no loom ID that no
// queued start drives: its queued start was cancelled, dropped, replaced or
// failed, or a worker died between failing the start and discarding the row.
// Such a row is looked up and adopted if loom has its session (never created
// again, never killed); one an hour old, or on a loom too old to look up, is
// discarded. A row whose queued start names it and has not failed is skipped:
// advanceOne drives it, and this pass may have just confirmed it. A row
// younger than agentStaleStart is skipped whole: its create may still be under
// way, with no queued start yet. A row at the hour is looked up once more
// before its discard, as giveUp does; one whose session is found but not
// recorded is kept for the next pass. A failed lookup is logged, and nothing
// is recorded on the item. A dropped or failed start leaves its row alone, for
// this pass to look up and discard. It stops when stopped says so.
func (s *QueuedStartService) sweepUnwanted(ctx context.Context, stopped func() bool) {
	if stopped() {
		return
	}
	rows, err := s.d.Sessions.ListUnconfirmed(ctx, queuedStartBatch)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("queued agent start: listing the unconfirmed sessions")
		return
	}
	for i := range rows {
		if stopped() {
			return
		}
		s.sweepOne(ctx, &rows[i])
	}
}

func (s *QueuedStartService) sweepOne(ctx context.Context, row *model.LoomSession) {
	logger := log.Ctx(ctx).With().Str("loom_session_row", row.ID.String()).Str("work_item", row.WorkItemID.String()).Logger()
	ctx = logger.WithContext(ctx)

	// A row young enough may belong to a create still under way (the move
	// writes the row, calls loom, and queues the start only if that fails): it
	// is not yet a to-be-confirmed session, and is left alone.
	if s.d.Now().UTC().Sub(row.CreatedAt) < agentStaleStart {
		return
	}
	q, err := s.d.Queue.GetForItem(ctx, row.WorkItemID)
	// lookup only looks up. It says whether the start continued the item's
	// branch only while the row's own start is still there (failed), so an
	// adopted session takes the branch's pull request; with the start gone or
	// replaced that is unknown, and nil moves nothing.
	var lookup *ConfirmCreate
	switch {
	case err == nil:
		own := row.QueuedStartID != nil && q.ID == *row.QueuedStartID
		if own && q.State != model.AgentQueuedStartFailed {
			return
		}
		if own {
			lookup = lookupOnly(q.ContinueBranch)
		}
	case !errors.Is(err, model.ErrNotFound):
		logger.Error().Err(err).Msg("queued agent start: loading the queued start of an unconfirmed session")
		return
	}

	atLimit := !s.d.Now().UTC().Before(row.CreatedAt.Add(s.d.RetryLimit))
	adopted, err := s.d.Starter.ConfirmStart(ctx, row, lookup)
	switch {
	case err == nil && adopted:
		return
	case errors.Is(err, errLookupUnsupported):
		// Loom can never confirm it: discard now.
	case isStartUnconfirmed(err):
		// Loom has the session but the row did not record it: the row keeps
		// the live session's keys, and the next sweep looks it up again.
		logger.Warn().Err(err).Msg("queued agent start: recording an unwanted session loom has")
		return
	case err != nil:
		logger.Warn().Err(err).Msg("queued agent start: looking an unwanted session up")
		if !atLimit {
			return
		}
	case !atLimit:
		return
	}
	s.d.Starter.DiscardUnconfirmed(ctx, row)
}

// drop ends q as superseded or moot, deleting the row and recording
// queued_start.dropped, and reports whether it deleted it. Every end of a
// queued start is one server log entry: a start that completes or fails is
// recorded by complete and recordFailed (giving up and going stale end through
// fail or finish), so only a drop with no event of its own records here.
func (s *QueuedStartService) drop(ctx context.Context, q *model.AgentQueuedStart) bool {
	if !s.deleteRow(ctx, q) {
		return false
	}
	e := actionEntry("queued_start.dropped", model.ServerLogTriggerQueuedStart)
	e.WorkItemID, e.UserID = uuidRef(q.WorkItemID), uuidRef(q.RequestedBy)
	recordActivity(ctx, s.d.Log, e)
	return true
}

// deleteRow deletes the row and reports whether it did. A row that is gone
// was cancelled or replaced since the worker listed it (the API's CancelQueued
// or a new move's Upsert), so this start ends nothing and records nothing.
func (s *QueuedStartService) deleteRow(ctx context.Context, q *model.AgentQueuedStart) bool {
	deleted, err := s.d.Queue.Delete(ctx, q.ID)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("queued agent start: deleting the row")
		return false
	}
	return deleted
}

// fail marks the row failed with key and its params, and records the failed
// event, as the mover, and reports whether it marked it. The event follows
// only a Fail that marked the row: one that errored is retried by a later run,
// which records it then, and one that matched nothing found the row
// cancelled, replaced or already failed, which this start does not end.
func (s *QueuedStartService) fail(ctx context.Context, q *model.AgentQueuedStart, key string, params map[string]string) bool {
	failed, err := s.d.Queue.Fail(ctx, q.ID, key, params, s.d.Now().UTC())
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("reason", key).Msg("queued agent start: marking the row failed")
		return false
	}
	if !failed {
		return false
	}
	s.recordFailed(ctx, q, moverInfo(q), key, params)
	return true
}

// moverInfo is the person who moved the item, as its events' actor.
func moverInfo(q *model.AgentQueuedStart) *model.AuthInfo {
	return &model.AuthInfo{UserID: q.RequestedBy}
}

func (s *QueuedStartService) recordFailed(ctx context.Context, q *model.AgentQueuedStart, info *model.AuthInfo, key string, params map[string]string) {
	extra := map[string]interface{}{"reason": key}
	if len(params) > 0 {
		extra["reason_params"] = params
	}
	createTransitionActionEvent(ctx, s.d.Events, s.d.Log, info, transitionActionFailedEvent, s.eventFor(q), extra)
}

// eventFor is the move and action the row's events are about.
func (s *QueuedStartService) eventFor(q *model.AgentQueuedStart) transitionActionEvent {
	return transitionActionEvent{
		ItemID: q.WorkItemID,
		From:   q.FromStatus, To: q.ToStatus,
		FromName: q.FromName, ToName: q.ToName,
		ActionID: q.ActionID, ActionType: q.ActionType, ActionNumber: q.ActionNumber,
		Trigger: model.ServerLogTriggerQueuedStart,
	}
}

func derefUUID(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}
