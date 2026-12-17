package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// What ApplyTransitionAction did, as SessionDispatch.Outcome.
const (
	DispatchStarted        = "started"
	DispatchPrompted       = "prompted"
	DispatchCloseRequested = "close_requested"
	DispatchNoop           = "noop"
	// DispatchQueued: the item's session is closing, so the start waits for
	// it to close (RowID is the closing row).
	DispatchQueued = "queued"
)

// reasonQueuedStartRetrying is the keyed reason of a move whose start Weaver
// keeps trying: the move's first failure, with the give-up time as a parameter.
const reasonQueuedStartRetrying = "queued_start_retrying"

// SessionDispatch is what one transition action did to the item's agent
// session, with what output collection needs to find the agent's reply.
type SessionDispatch struct {
	RowID        uuid.UUID  // the loom_sessions row; uuid.Nil for a noop on an item with no active session
	Outcome      string     // one of the Dispatch* constants
	SentAt       *time.Time // started: taken just before Start, so before loom's create (a lower bound); prompted: just before the send; else nil
	SinceBefore  string     // prompted: loom's `since` read just before the send; else ""
	StatusBefore string     // prompted: loom's status read just before the send; else ""
	// FinalPrompt: close_requested only; the close carries a final prompt the
	// worker will send. ADEVT-122 finds the reply in the row's
	// close_prompt_sent_at and close_prompt_since, which the worker writes once
	// it sends the prompt. A row that moved past wrapping_up, or ended, with
	// close_prompt_sent_at still NULL means the worker dropped the prompt.
	FinalPrompt bool
	// QueuedFor: queued only; what the start waits for, a model.AgentQueuedStartWait*
	// constant. The trigger records it on the run event as waiting_for.
	QueuedFor string
}

// ActionMove is the move a transition action runs for: what a queued start
// stores to start the session later and to record its events as the trigger does.
type ActionMove struct {
	WorkflowID       uuid.UUID
	From, To         string
	FromName, ToName string // display names, as the trigger's events carry them
	ActionNumber     int    // 1-based place in the move's actions
}

func errAgentSessionStarting() error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_starting", "this agent session is still starting", nil)
}

func errAgentSessionPaused() error {
	return model.NewKeyedError(model.ErrConflict, "agent_session_paused", "this agent session is paused", nil)
}

// errQueuedStartRetrying is the failure of a move whose start is queued to be
// tried again until the give-up time.
func errQueuedStartRetrying(until time.Time) error {
	return model.NewKeyedError(model.ErrUnavailable, reasonQueuedStartRetrying,
		"loom could not be reached; the start will be retried",
		map[string]string{"until": until.UTC().Format(time.RFC3339)})
}

func errTransitionNoSession() error {
	return model.NewKeyedError(model.ErrConflict, "transition_action_no_session", "this work item has no active agent session to prompt", nil)
}

func errTransitionSessionActive() error {
	return model.NewKeyedError(model.ErrConflict, "transition_action_session_active", "this work item already has an active agent session", nil)
}

func errTransitionPolicyMismatch(actionType, policy string) error {
	return model.NewKeyedError(model.ErrValidation, "transition_action_policy_mismatch",
		fmt.Sprintf("a %s action cannot use the %s session policy", actionType, policy),
		map[string]string{"type": actionType, "policy": policy})
}

func errTransitionPromptRequired(actionType string) error {
	return model.NewKeyedError(model.ErrValidation, "transition_action_prompt_required",
		fmt.Sprintf("a %s action needs a prompt", actionType), map[string]string{"type": actionType})
}

func hasErrorKey(err error, key string) bool {
	k, _ := model.ErrorKey(err)
	return err != nil && k == key
}

// ApplyTransitionAction applies one workflow transition action's session
// policy to the item's agent session: it starts the session with prompt as
// its task, prompts the active one, or requests its close with prompt as the
// final prompt. info is the mover, whom the trigger engine has already
// checked is the assignee. prompt is trimmed; only an end_session may leave it
// blank. A start leaves the item's status alone. Each call makes at most one
// start attempt and one fallback step, so two quick moves cannot loop.
//
// A start finding the item's session closing is queued, not refused, when the
// service has a queue: the worker starts it once the close ends, and an
// end_session action cancels a start still queued. move is what the queued
// start stores.
//
// A start_session action is also queued, when the service has a queue, rather
// than failed when it can be retried: its create never connected or got no
// clear answer (the start keeps its row, marked with the queued start's ID),
// or, with reuse_or_new, the session cannot take a prompt yet (starting,
// paused, recoverable) or the status read or send never connected. A prompt
// send with no clear answer is never queued: it may have been delivered.
func (s *AgentSessionService) ApplyTransitionAction(ctx context.Context, info *model.AuthInfo,
	projectKey string, itemNumber int, action model.TransitionAction, prompt string, move ActionMove) (*SessionDispatch, error) {
	// A run_agent action runs in the agent's chat, through the trigger's run
	// queue; a path that skips that branch must not start a loom session for it.
	if action.ActionType == model.TransitionActionRunAgent {
		return nil, model.NewKeyedError(model.ErrValidation, "transition_action_invalid_type",
			fmt.Sprintf("a %s action does not run in an agent session", action.ActionType),
			map[string]string{"type": action.ActionType})
	}
	if !s.Enabled() {
		return nil, errLoomNotConfigured()
	}
	if !slices.Contains(allowedSessionPolicies[action.ActionType], action.SessionPolicy) {
		return nil, errTransitionPolicyMismatch(action.ActionType, action.SessionPolicy)
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" && action.ActionType != model.TransitionActionEndSession {
		return nil, errTransitionPromptRequired(action.ActionType)
	}
	if len(prompt) > agentMaxTransitionPrompt {
		return nil, errAgentTransitionPromptTooLong()
	}
	// The note goes on after the length check: the cap is on what the
	// workflow author wrote.
	sent := prompt
	if action.PostOutputAsComment && prompt != "" {
		sent = prompt + postOutputNote(fmt.Sprintf("%s-%d", projectKey, itemNumber))
	}
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentWriteRoles)
	if err != nil {
		return nil, err
	}
	row, err := s.activeRow(ctx, item.ID)
	if err != nil {
		return nil, err
	}

	// Only a start_session action queues what can be retried: a prompt_session
	// that falls through to a start behaves as a hand start does.
	queueing := action.ActionType == model.TransitionActionStartSession && s.queuedStarts != nil
	start := func() (*SessionDispatch, error) {
		var queuedID *uuid.UUID
		if queueing {
			id := uuid.Must(uuid.NewV7())
			queuedID = &id
		}
		d, err := s.startForTransition(ctx, info, projectKey, itemNumber, prompt, action, queuedID)
		if queuedID != nil && (isStartNotSent(err) || isStartUnconfirmed(err)) {
			q := newQueuedStart(info, item.ID, action, prompt, move)
			q.ID = *queuedID
			return nil, s.queueRetry(ctx, q, err)
		}
		return d, err
	}
	// promptOrQueue prompts the row; for a queueing action, a row that cannot
	// take the prompt yet, or a prompt that never connected, queues instead.
	promptOrQueue := func(row *model.LoomSession) (*SessionDispatch, error) {
		d, err := s.promptRow(ctx, info, row, sent)
		if err == nil || !queueing {
			return d, err
		}
		return s.queueNotReady(ctx, info, item.ID, row, action, prompt, move, err)
	}
	switch {
	case action.ActionType == model.TransitionActionEndSession:
		if s.queuedStarts != nil {
			if err := s.queuedStarts.CancelQueued(ctx, item.ID); err != nil {
				return nil, fmt.Errorf("cancelling the queued start: %w", err)
			}
		}
		return s.requestTransitionClose(ctx, info, row, sent)

	case action.ActionType == model.TransitionActionStartSession && row != nil && row.Closing() && s.queuedStarts != nil:
		return s.queueStart(ctx, info, item.ID, row.ID, action, prompt, move)

	case action.SessionPolicy == model.SessionPolicyNew:
		switch {
		case row == nil:
			d, err := start()
			if hasErrorKey(err, "agent_session_active") {
				return nil, errTransitionSessionActive()
			}
			return d, err
		case row.Closing():
			return nil, errAgentSessionClosing()
		default:
			return nil, errTransitionSessionActive()
		}

	case action.SessionPolicy == model.SessionPolicyReuse:
		if row == nil {
			return nil, errTransitionNoSession()
		}
		return s.promptRow(ctx, info, row, sent)

	default: // reuse_or_new
		if row == nil {
			d, err := start()
			if !hasErrorKey(err, "agent_session_active") {
				return d, err
			}
			// Another request started the session first: prompt it, once.
			winner, rerr := s.activeRow(ctx, item.ID)
			if rerr != nil {
				return nil, rerr
			}
			if winner == nil {
				return nil, errAgentSessionStarting()
			}
			return promptOrQueue(winner)
		}
		d, err := promptOrQueue(row)
		if hasErrorKey(err, "agent_session_gone") {
			return start()
		}
		return d, err
	}
}

// newQueuedStart is a queued start for action's move, with a new ID and no
// wait set. Its task is the trimmed prompt, without the post-output note: the
// worker's start adds the note to its template.
func newQueuedStart(info *model.AuthInfo, itemID uuid.UUID, action model.TransitionAction, prompt string, move ActionMove) *model.AgentQueuedStart {
	return &model.AgentQueuedStart{
		ID:             uuid.Must(uuid.NewV7()),
		WorkItemID:     itemID,
		Prompt:         prompt,
		PostOutput:     action.PostOutputAsComment,
		AllowHomeRepo:  action.AllowHomeRepo,
		ContinueBranch: action.ContinueBranch,
		AgentID:        action.AgentID,
		ActionID:       nilIfZero(action.ID),
		ActionType:     action.ActionType,
		ActionPosition: action.Position,
		ActionNumber:   move.ActionNumber,
		WorkflowID:     nilIfZero(move.WorkflowID),
		FromStatus:     move.From,
		ToStatus:       move.To,
		FromName:       move.FromName,
		ToName:         move.ToName,
		RequestedBy:    info.UserID,
	}
}

// upsertQueuedStart writes q, replacing the item's queued or failed start. An
// item whose start is already under way (starting) is refused with
// agent_session_starting.
func (s *AgentSessionService) upsertQueuedStart(ctx context.Context, q *model.AgentQueuedStart) error {
	if err := s.queuedStarts.Upsert(ctx, q); err != nil {
		if errors.Is(err, model.ErrConflict) {
			return errAgentSessionStarting()
		}
		return fmt.Errorf("queuing the start: %w", err)
	}
	return nil
}

// queueStart queues the start of a new session behind the closing row,
// replacing the item's queued or failed start.
func (s *AgentSessionService) queueStart(ctx context.Context, info *model.AuthInfo, itemID, closingID uuid.UUID,
	action model.TransitionAction, prompt string, move ActionMove) (*SessionDispatch, error) {
	q := newQueuedStart(info, itemID, action, prompt, move)
	q.AfterSessionID = &closingID
	q.WaitFor = model.AgentQueuedStartWaitClosed
	if err := s.upsertQueuedStart(ctx, q); err != nil {
		return nil, err
	}
	return &SessionDispatch{RowID: closingID, Outcome: DispatchQueued, QueuedFor: model.AgentQueuedStartWaitClosed}, nil
}

// queueRetry writes q as a start to try again after a failed first try, whose
// error is cause, and returns the move's failure: errQueuedStartRetrying with
// the give-up time. The write runs on a context the action's deadline does not
// cut, as a create cut by that deadline is the usual cause. When it fails the
// move reports cause itself: nothing is retried.
func (s *AgentSessionService) queueRetry(ctx context.Context, q *model.AgentQueuedStart, cause error) error {
	now := s.now().UTC()
	until := now.Add(queuedStartRetryLimit)
	next := now.Add(queuedStartDelay(queuedStartBackoff, 1))
	key, _ := model.ErrorKey(cause)
	q.Attempts, q.NextAttemptAt, q.RetryUntil, q.RetryError = 1, &next, &until, &key
	if err := s.upsertOrPlainFailure(ctx, q, cause); err != nil {
		return err
	}
	return errQueuedStartRetrying(until)
}

// upsertOrPlainFailure writes q on a context the action's deadline does not
// cut. When the write fails it is logged and plain, the failure the move would
// report without the queue, is returned instead; an item whose queued start is
// under way (starting) is refused with agent_session_starting. It returns nil
// when q is written.
func (s *AgentSessionService) upsertOrPlainFailure(ctx context.Context, q *model.AgentQueuedStart, plain error) error {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentCleanupTimeout)
	defer cancel()
	err := s.upsertQueuedStart(wctx, q)
	switch {
	case err == nil:
		return nil
	case hasErrorKey(err, "agent_session_starting"):
		return err
	}
	log.Ctx(ctx).Error().Err(err).Str("work_item_id", q.WorkItemID.String()).
		Msg("queuing a start; the move reports the plain failure")
	return plain
}

// queueNotReady turns promptRow's err for a reuse_or_new start_session into a
// queued start waiting for the row to be ready, when it can be: the row is
// starting or paused (the start is queued, not failed), or the prompt never
// reached loom (the move reports errQueuedStartRetrying). Any other err comes
// back as it is.
func (s *AgentSessionService) queueNotReady(ctx context.Context, info *model.AuthInfo, itemID uuid.UUID, row *model.LoomSession,
	action model.TransitionAction, prompt string, move ActionMove, err error) (*SessionDispatch, error) {
	now := s.now().UTC()
	until := now.Add(queuedStartRetryLimit)
	q := newQueuedStart(info, itemID, action, prompt, move)
	q.AfterSessionID, q.WaitFor, q.RetryUntil = &row.ID, model.AgentQueuedStartWaitReady, &until
	switch {
	case hasErrorKey(err, "agent_session_starting"), hasErrorKey(err, "agent_session_paused"):
		if uerr := s.upsertOrPlainFailure(ctx, q, err); uerr != nil {
			return nil, uerr
		}
		return &SessionDispatch{RowID: row.ID, Outcome: DispatchQueued, QueuedFor: model.AgentQueuedStartWaitReady}, nil
	case isPromptNotSent(err):
		return nil, s.queueRetry(ctx, q, err)
	}
	return nil, err
}

// activeRow is the item's active session row, or nil when it has none.
func (s *AgentSessionService) activeRow(ctx context.Context, itemID uuid.UUID) (*model.LoomSession, error) {
	row, err := s.sessions.LatestForItem(ctx, itemID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("loading the item's agent session: %w", err)
	}
	if row.EndedAt != nil {
		return nil, nil
	}
	return row, nil
}

// postOutputNote is what a prompt or final prompt ends with when Weaver posts
// the agent's reply as a comment. A start's prompt gets the same message in
// its template instead.
func postOutputNote(displayID string) string {
	return "\n\n(Reply here in the session. Weaver posts your reply on " + displayID +
		" as a comment, so don't post it yourself with add_comments. Ask any question with the AskUserQuestion tool, not in a plain reply.)"
}

// startForTransition starts the item's session with prompt as its task, as
// action says. With its PostOutputAsComment the session's prompt tells the
// agent that Weaver posts the reply. With its AllowHomeRepo an item linked to
// no repository or several runs in the project's home repository. With its
// ContinueBranch the session continues the item's earlier branch. With its
// AgentID the session runs as that session agent. A non-nil
// queuedStartID marks the start for a queued start to retry (see
// StartAgentInput.QueuedStartID).
func (s *AgentSessionService) startForTransition(ctx context.Context, info *model.AuthInfo,
	projectKey string, itemNumber int, prompt string, action model.TransitionAction, queuedStartID *uuid.UUID) (*SessionDispatch, error) {
	sentAt := s.now().UTC()
	in := StartAgentInput{TransitionPrompt: prompt, PostOutput: action.PostOutputAsComment, AllowHomeRepo: action.AllowHomeRepo,
		ContinueBranch: action.ContinueBranch, AgentID: action.AgentID, QueuedStartID: queuedStartID}
	row, err := s.start(ctx, info, projectKey, itemNumber, in, startTrigger(in, true))
	if err != nil {
		return nil, err
	}
	return &SessionDispatch{RowID: row.ID, Outcome: DispatchStarted, SentAt: &sentAt}, nil
}

// errPromptNotSent marks a failed prompt that provably delivered nothing and
// whose cause is transient: loom could not be reached to read the session, or
// the send never connected. It is joined to the keyed loom error, so
// model.ErrorKey still answers loom_unreachable. A send loom gave no clear
// answer to is not one: the prompt may have been delivered.
var errPromptNotSent = errors.New("the prompt was not delivered")

func isPromptNotSent(err error) bool { return errors.Is(err, errPromptNotSent) }

// promptNotSent is err as the keyed loom error, marked errPromptNotSent.
func promptNotSent(err error) error {
	return fmt.Errorf("%w: %w", errPromptNotSent, loomError(err))
}

// readPromptState reads the row's session from loom and stores the state on
// the row. A session loom no longer has is ended and reported as
// agent_session_gone; a read that fails with ErrUnreachable is an
// errPromptNotSent error, since nothing was sent yet.
func (s *AgentSessionService) readPromptState(ctx context.Context, row *model.LoomSession) (loom.SessionState, error) {
	if row.Closing() {
		return loom.SessionState{}, errAgentSessionClosing()
	}
	if row.LoomSessionID == nil {
		return loom.SessionState{}, errAgentSessionStarting()
	}
	_, st, err := s.loom.Session(ctx, *row.LoomSessionID)
	if err != nil {
		switch {
		case errors.Is(err, loom.ErrNotFound):
			if eerr := s.endGone(ctx, row); eerr != nil {
				return loom.SessionState{}, eerr
			}
			return loom.SessionState{}, errAgentSessionGone()
		case errors.Is(err, loom.ErrUnreachable):
			return loom.SessionState{}, promptNotSent(err)
		}
		return loom.SessionState{}, loomError(err)
	}
	s.applyState(ctx, row, st)
	return st, nil
}

// promptRow sends prompt to the active session row once loom reports it able
// to take a message. It makes no start attempt: a session loom no longer has
// is ended and reported as agent_session_gone. A failure that provably sent
// nothing (see errPromptNotSent) is marked so.
func (s *AgentSessionService) promptRow(ctx context.Context, info *model.AuthInfo, row *model.LoomSession, prompt string) (*SessionDispatch, error) {
	st, err := s.readPromptState(ctx, row)
	if err != nil {
		return nil, err
	}
	switch {
	case st.Status == loomStatusLoading:
		return nil, errAgentSessionStarting()
	case atRest(st.Status):
		return nil, errAgentSessionPaused()
	}
	d, err := s.sendPrompt(ctx, row, prompt, st)
	if err != nil {
		err = s.promptSendError(ctx, row, err)
		s.recordPromptByMover(ctx, info, row, err)
		return nil, err
	}
	s.recordPromptByMover(ctx, info, row, nil)
	return d, nil
}

// recordPromptByMover records a transition's prompt to row's session, by the
// mover (info), whoever started the session.
func (s *AgentSessionService) recordPromptByMover(ctx context.Context, info *model.AuthInfo, row *model.LoomSession, err error) {
	s.record(ctx, withOutcome(actorFromInfo(sessionEntry("session.prompt", model.ServerLogTriggerTransition, row, nil), info), err))
}

// sendPrompt sends prompt to the row's session, whose state st was just read.
// A failure is returned as it came, for promptSendError.
func (s *AgentSessionService) sendPrompt(ctx context.Context, row *model.LoomSession, prompt string,
	st loom.SessionState) (*SessionDispatch, error) {
	body, err := json.Marshal(map[string]string{"text": prompt})
	if err != nil {
		return nil, fmt.Errorf("encoding the prompt: %w", err)
	}
	sentAt := s.now().UTC()
	if err := s.loom.Send(ctx, *row.LoomSessionID, body); err != nil {
		return nil, err
	}
	return &SessionDispatch{RowID: row.ID, Outcome: DispatchPrompted, SentAt: &sentAt,
		SinceBefore: st.Since, StatusBefore: st.Status}, nil
}

// promptSendError is a failed send as the service's error: an errPromptNotSent
// error when the send never connected, else what relayError makes of it.
func (s *AgentSessionService) promptSendError(ctx context.Context, row *model.LoomSession, err error) error {
	if errors.Is(err, loom.ErrNotSent) {
		return promptNotSent(err)
	}
	return s.relayError(ctx, row, err)
}

// PromptQueued is one try at delivering a move's prompt to a session that was
// paused or still starting when the move happened. row is open, not closing,
// with a loom ID. It returns (nil, nil) when the session cannot take the
// prompt yet: still loading, recoverable, paused (which it resumes), or loom
// refused with a 409. A session loom no longer has is ended
// (agent_session_gone). It sends at most once per call and never repeats a
// send that may have reached loom: only an errPromptNotSent error is safe to
// try again. prompt is sent as given. by is the person whose move queued the
// prompt (the nil UUID for none), named in the server log entry of the send.
func (s *AgentSessionService) PromptQueued(ctx context.Context, row *model.LoomSession, prompt string, by uuid.UUID) (*SessionDispatch, error) {
	st, err := s.readPromptState(ctx, row)
	if err != nil {
		return nil, err
	}
	switch st.Status {
	case loomStatusLoading, loomStatusRecoverable:
		return nil, nil
	case loomStatusPaused:
		return nil, s.resumeForPrompt(ctx, row)
	}
	d, err := s.sendPrompt(ctx, row, prompt, st)
	if err != nil {
		var rej *loom.RejectedError
		if errors.As(err, &rej) && rej.Status == http.StatusConflict {
			return nil, nil // loom cannot take a message now: nothing was sent, nothing is recorded
		}
		err = s.promptSendError(ctx, row, err)
		s.recordRow(ctx, "session.prompt", model.ServerLogTriggerQueuedStart, row, userRef(by), err)
		return nil, err
	}
	s.recordRow(ctx, "session.prompt", model.ServerLogTriggerQueuedStart, row, userRef(by), nil)
	return d, nil
}

// resumeForPrompt resumes the paused session so a later try can send. Loom
// refusing, or not finishing in time, is not yet; a resume that failed with
// ErrUnreachable is an errPromptNotSent error, since no prompt was sent.
func (s *AgentSessionService) resumeForPrompt(ctx context.Context, row *model.LoomSession) error {
	err := s.loom.Resume(ctx, *row.LoomSessionID)
	var rej *loom.RejectedError
	switch {
	case err == nil, errors.Is(err, loom.ErrNotFinished), errors.As(err, &rej):
		return nil
	case errors.Is(err, loom.ErrUnreachable):
		return promptNotSent(err)
	}
	return s.relayError(ctx, row, err)
}

// requestTransitionClose records a close request on the active row, with
// prompt as its final prompt when it is not blank. Like Close, it makes no
// loom call: the close machine does the rest. A row with no loom ID yet takes
// the request too: the machine skips a closing row until it has one, so the
// close begins once the session does, and a start queued behind it waits.
func (s *AgentSessionService) requestTransitionClose(ctx context.Context, info *model.AuthInfo,
	row *model.LoomSession, prompt string) (*SessionDispatch, error) {
	switch {
	case row == nil:
		return &SessionDispatch{Outcome: DispatchNoop}, nil
	case row.Closing():
		return &SessionDispatch{RowID: row.ID, Outcome: DispatchNoop}, nil
	}
	final := nilIfBlank(prompt)
	if err := s.sessions.RequestClose(ctx, row.ID, info.UserID, s.now().UTC(), final, false); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return &SessionDispatch{RowID: row.ID, Outcome: DispatchNoop}, nil
		}
		return nil, fmt.Errorf("requesting the close: %w", err)
	}
	s.record(ctx, actorFromInfo(sessionEntry("session.close_requested", model.ServerLogTriggerTransition, row, nil), info))
	return &SessionDispatch{RowID: row.ID, Outcome: DispatchCloseRequested, FinalPrompt: final != nil}, nil
}
