package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// defaultTransitionActionTimeout is how long one action may run when
	// ActionTimeout is unset: above loom's 60 s create timeout, so loom's
	// client gives up first and the start can be undone cleanly.
	defaultTransitionActionTimeout = 70 * time.Second
	// transitionTriggerBudget bounds all the actions of one move.
	transitionTriggerBudget = 100 * time.Second
	// transitionTriggerStartFloor is the budget an action that can start a
	// session needs left: loom's 60 s create timeout plus a margin.
	transitionTriggerStartFloor = 65 * time.Second

	// The reasons the engine gives itself; any other reason is a keyed error's key.
	reasonTransitionNotAssignee   = "transition_action_not_assignee"
	reasonTransitionTimeout       = "transition_action_timeout"
	reasonTransitionDispatchError = "transition_action_dispatch_failed"
	reasonTransitionLookupError   = "transition_action_lookup_failed"
	reasonAssistantUnavailable    = "assistant_unavailable"

	transitionActionRunEvent    = "transition_action_run"
	transitionActionFailedEvent = "transition_action_failed"
)

// TriggerActions lists the enabled actions of a transition
// (*TransitionActionService).
type TriggerActions interface {
	ActionsFor(ctx context.Context, workflowID uuid.UUID, from, to string) ([]model.TransitionAction, error)
}

// TriggerRenderer renders an action's prompt (*TransitionPromptService).
type TriggerRenderer interface {
	RenderTransitionPrompt(ctx context.Context, info *model.AuthInfo, item *model.WorkItem,
		action model.TransitionAction, from, to string) (string, error)
}

// TriggerSessions applies an action to the item's agent session
// (*AgentSessionService).
type TriggerSessions interface {
	ApplyTransitionAction(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int,
		action model.TransitionAction, prompt string, move ActionMove) (*SessionDispatch, error)
}

// TriggerRecorder records a dispatch whose reply is to be posted
// (*TransitionOutputService).
type TriggerRecorder interface {
	RecordRun(ctx context.Context, in TransitionRunInput) error
}

// TriggerAssistantRuns queues a run_agent action's run
// (*AssistantRunService).
type TriggerAssistantRuns interface {
	Enqueue(ctx context.Context, info *model.AuthInfo, in AssistantRunEnqueue) (string, uuid.UUID, error)
}

// TriggerEvents writes item events (WorkItemEventRepository).
type TriggerEvents interface {
	Create(ctx context.Context, event *model.WorkItemEvent) error
}

// TriggerStatuses lists a workflow's statuses, to name the ones a move
// crossed (WorkflowRepository).
type TriggerStatuses interface {
	ListStatuses(ctx context.Context, workflowID uuid.UUID) ([]model.WorkflowStatus, error)
}

var (
	_ TriggerActions       = (*TransitionActionService)(nil)
	_ TriggerRenderer      = (*TransitionPromptService)(nil)
	_ TriggerSessions      = (*AgentSessionService)(nil)
	_ TriggerRecorder      = (*TransitionOutputService)(nil)
	_ TriggerAssistantRuns = (*AssistantRunService)(nil)
	_ TriggerEvents        = WorkItemEventRepository(nil)
	_ TriggerStatuses      = WorkflowRepository(nil)
	_ TransitionTrigger    = (*TransitionTriggerService)(nil)
)

// TransitionTriggerDeps are the collaborators of a TransitionTriggerService.
type TransitionTriggerDeps struct {
	Actions        TriggerActions
	Renderer       TriggerRenderer
	Sessions       TriggerSessions
	Recorder       TriggerRecorder
	Events         TriggerEvents
	Statuses       TriggerStatuses
	Log            ActivityRecorder // optional: gets one server log entry per action outcome
	AgentUserEmail string           // LOOM_AGENT_USER; "" when loom is off
	ActionTimeout  time.Duration    // 0 means defaultTransitionActionTimeout
	Now            func() time.Time
}

// TransitionTriggerService runs the agentic actions of a transition after a
// person's status change.
type TransitionTriggerService struct {
	actions        TriggerActions
	renderer       TriggerRenderer
	sessions       TriggerSessions
	recorder       TriggerRecorder
	events         TriggerEvents
	statuses       TriggerStatuses
	log            ActivityRecorder
	runs           TriggerAssistantRuns // nil until SetAssistantRuns
	agentUserEmail string
	timeout        time.Duration
	now            func() time.Time
}

// NewTransitionTriggerService builds the service, defaulting Now to time.Now
// and an ActionTimeout of zero or less to defaultTransitionActionTimeout, and
// capping the timeout at transitionTriggerBudget.
func NewTransitionTriggerService(d TransitionTriggerDeps) *TransitionTriggerService {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.ActionTimeout <= 0 {
		d.ActionTimeout = defaultTransitionActionTimeout
	}
	d.ActionTimeout = min(d.ActionTimeout, transitionTriggerBudget)
	return &TransitionTriggerService{
		actions:        d.Actions,
		renderer:       d.Renderer,
		sessions:       d.Sessions,
		recorder:       d.Recorder,
		events:         d.Events,
		statuses:       d.Statuses,
		log:            d.Log,
		agentUserEmail: d.AgentUserEmail,
		timeout:        d.ActionTimeout,
		now:            d.Now,
	}
}

// SetAssistantRuns sets the queue a run_agent action enqueues on.
// Without it such an action fails with the reason assistant_unavailable. Call
// it before the service takes requests.
func (s *TransitionTriggerService) SetAssistantRuns(r TriggerAssistantRuns) { s.runs = r }

// triggerRun is the state of one Run: the move, the detached context and the
// status names, which load the first time a warning or event needs them.
type triggerRun struct {
	s     *TransitionTriggerService
	ctx   context.Context
	info  *model.AuthInfo
	move  TransitionMove
	names map[string]string
	named bool
}

// Run executes the actions bound to move's transition, in order, and returns
// at most one warning: for the first action that fails, after which the
// rest do not run. A mover who is not a signed-in person, a transition with
// no actions and a run where every action succeeds all return nil.
//
// The work is detached from ctx's cancellation: the move is saved, so a
// browser that leaves does not abandon its actions. Every deadline is the
// engine's own, and transitionTriggerBudget bounds the whole.
func (s *TransitionTriggerService) Run(ctx context.Context, info *model.AuthInfo, move TransitionMove) []model.WorkItemWarning {
	if info == nil || info.KeyType != "" ||
		(s.agentUserEmail != "" && strings.EqualFold(info.Email, s.agentUserEmail)) {
		return nil
	}
	base := context.WithoutCancel(ctx)
	start := s.now()
	r := &triggerRun{s: s, ctx: base, info: info, move: move}

	actions, err := s.actions.ActionsFor(base, move.WorkflowID, move.From, move.To)
	if err != nil {
		log.Ctx(base).Error().Err(err).Str("from", move.From).Str("to", move.To).
			Msg("transition trigger: looking up the transition's actions")
		return []model.WorkItemWarning{r.warning(reasonTransitionLookupError, nil, nil)}
	}
	if len(actions) == 0 {
		return nil
	}

	if move.Item.AssigneeID == nil || *move.Item.AssigneeID != info.UserID {
		return r.fail(actions, 0, reasonTransitionNotAssignee, nil)
	}

	for i, a := range actions {
		remaining := transitionTriggerBudget - s.now().Sub(start)
		if remaining <= 0 || (canStartSession(a) && remaining < transitionTriggerStartFloor) {
			return r.fail(actions, i, reasonTransitionTimeout, nil)
		}
		if a.ActionType == model.TransitionActionRunAgent {
			if rs := r.enqueueRun(actions, i, remaining); rs != nil {
				return rs
			}
			continue
		}
		actx, cancel := context.WithTimeout(base, min(s.timeout, remaining))
		var d *SessionDispatch
		prompt, err := s.renderer.RenderTransitionPrompt(actx, info, move.Item, a, move.From, move.To)
		if err == nil {
			d, err = s.sessions.ApplyTransitionAction(actx, info, move.Project.Key, move.Item.ItemNumber, a, prompt, ActionMove{
				WorkflowID:   move.WorkflowID,
				From:         move.From,
				To:           move.To,
				FromName:     r.displayName(move.From),
				ToName:       r.displayName(move.To),
				ActionNumber: i + 1,
			})
		}
		timedOut := errors.Is(err, context.DeadlineExceeded) || actx.Err() == context.DeadlineExceeded
		cancel()
		if err != nil {
			reason, params := reasonFor(base, a.ID, err, timedOut)
			return r.fail(actions, i, reason, params)
		}

		if rerr := s.recorder.RecordRun(base, TransitionRunInput{
			Action:      a,
			WorkItemID:  move.Item.ID,
			WorkflowID:  move.WorkflowID,
			Dispatch:    d,
			FromStatus:  move.From,
			ToStatus:    move.To,
			TriggeredBy: info.UserID,
		}); rerr != nil {
			log.Ctx(base).Error().Err(rerr).Str("action", a.ID.String()).
				Msg("transition trigger: recording the run for its output comment")
		}
		r.recordRun(a, i+1, d)
	}
	return nil
}

// enqueueRun queues the run of actions[i], a run_agent action, and records its
// run event, within remaining, what is left of the move's budget. It returns
// the move's warning when the action fails, else nil. The run itself happens
// later, in the dispatcher, so no session dispatch is recorded for output
// collection.
func (r *triggerRun) enqueueRun(actions []model.TransitionAction, i int, remaining time.Duration) []model.WorkItemWarning {
	s, a := r.s, actions[i]
	if s.runs == nil {
		return r.fail(actions, i, reasonAssistantUnavailable, nil)
	}
	actx, cancel := context.WithTimeout(r.ctx, min(s.timeout, remaining))
	defer cancel()
	// The type has no context fields, so the renderer returns only the
	// rendered prompt (empty for a nil one): the text after the skill's slash
	// command, or the whole message when the action names no skill.
	extra, err := s.renderer.RenderTransitionPrompt(actx, r.info, r.move.Item, a, r.move.From, r.move.To)
	var outcome string
	var runID uuid.UUID
	if err == nil {
		outcome, runID, err = s.runs.Enqueue(actx, r.info, AssistantRunEnqueue{
			Action:       a,
			ActionNumber: i + 1,
			Item:         r.move.Item,
			From:         r.move.From,
			To:           r.move.To,
			FromName:     r.displayName(r.move.From),
			ToName:       r.displayName(r.move.To),
			Extra:        extra,
		})
	}
	timedOut := errors.Is(err, context.DeadlineExceeded) || actx.Err() == context.DeadlineExceeded
	if err != nil {
		reason, params := reasonFor(r.ctx, a.ID, err, timedOut)
		return r.fail(actions, i, reason, params)
	}
	meta := map[string]interface{}{"outcome": outcome}
	if runID != uuid.Nil {
		meta["run_id"] = runID.String()
	}
	r.record(transitionActionRunEvent, a, i+1, meta)
	return nil
}

// canStartSession reports whether the action may call loom's slow create.
func canStartSession(a model.TransitionAction) bool {
	return a.ActionType == model.TransitionActionStartSession ||
		(a.ActionType == model.TransitionActionPromptSession && a.SessionPolicy == model.SessionPolicyReuseOrNew)
}

// reasonFor maps a failed action's error to the reason a warning carries. A
// queued start that keeps trying comes first: the action's own deadline may
// have cut the create it was queued for, and that is not a timeout. The timeout
// check follows: a deadline inside a start comes back wrapped and unkeyed.
func reasonFor(ctx context.Context, actionID uuid.UUID, err error, timedOut bool) (string, map[string]string) {
	if key, params := model.ErrorKey(err); key == reasonQueuedStartRetrying {
		return key, params
	}
	if timedOut {
		log.Ctx(ctx).Warn().Err(err).Str("action", actionID.String()).Msg("transition trigger: an action timed out")
		return reasonTransitionTimeout, nil
	}
	if key, params := model.ErrorKey(err); key != "" {
		return key, params
	}
	log.Ctx(ctx).Error().Err(err).Str("action", actionID.String()).Msg("transition trigger: an action failed")
	return reasonTransitionDispatchError, nil
}

// displayName is the status's display name, or the name itself when the
// workflow no longer lists it or the list could not be loaded.
func (r *triggerRun) displayName(name string) string {
	if !r.named {
		r.named = true
		statuses, err := r.s.statuses.ListStatuses(r.ctx, r.move.WorkflowID)
		if err != nil {
			log.Ctx(r.ctx).Warn().Err(err).Msg("transition trigger: loading status names; using the raw names")
		}
		r.names = make(map[string]string, len(statuses))
		for _, st := range statuses {
			r.names[st.Name] = st.DisplayName
		}
	}
	if dn := r.names[name]; dn != "" {
		return dn
	}
	return name
}

// warning builds the move's warning. ap is nil for a lookup failure, which has
// no action params.
func (r *triggerRun) warning(reason string, reasonParams map[string]string, ap *actionPosition) model.WorkItemWarning {
	params := map[string]string{
		"from":      r.move.From,
		"to":        r.move.To,
		"from_name": r.displayName(r.move.From),
		"to_name":   r.displayName(r.move.To),
		"reason":    reason,
	}
	if ap != nil {
		params["action_id"] = ap.action.ID.String()
		params["action_type"] = ap.action.ActionType
		params["action_number"] = strconv.Itoa(ap.number)
		params["action_count"] = strconv.Itoa(ap.count)
	}
	return model.WorkItemWarning{
		Code:         model.WarningTransitionActionFailed,
		Params:       params,
		ReasonParams: reasonParams,
	}
}

type actionPosition struct {
	action model.TransitionAction
	number int // 1-based index in the actions ActionsFor returned
	count  int
}

// fail records the failed event for actions[i] and returns the one warning.
func (r *triggerRun) fail(actions []model.TransitionAction, i int, reason string, reasonParams map[string]string) []model.WorkItemWarning {
	ap := &actionPosition{action: actions[i], number: i + 1, count: len(actions)}
	meta := map[string]interface{}{"reason": reason}
	if len(reasonParams) > 0 {
		meta["reason_params"] = reasonParams
	}
	r.record(transitionActionFailedEvent, ap.action, ap.number, meta)
	return []model.WorkItemWarning{r.warning(reason, reasonParams, ap)}
}

// recordRun records the run event of a dispatched action.
func (r *triggerRun) recordRun(a model.TransitionAction, number int, d *SessionDispatch) {
	extra := map[string]interface{}{}
	if d != nil {
		extra["outcome"] = d.Outcome
		if d.RowID != uuid.Nil {
			extra["session_id"] = d.RowID.String()
		}
		if d.QueuedFor != "" {
			extra["waiting_for"] = d.QueuedFor
		}
	}
	r.record(transitionActionRunEvent, a, number, extra)
}

// record writes an internal item event with the mover as actor. A failure is
// logged: the move and its actions stand without the event.
func (r *triggerRun) record(eventType string, a model.TransitionAction, number int, extra map[string]interface{}) {
	ev := transitionActionEvent{
		ItemID: r.move.Item.ID,
		From:   r.move.From, To: r.move.To,
		FromName: r.displayName(r.move.From), ToName: r.displayName(r.move.To),
		ActionID: &a.ID, ActionType: a.ActionType, ActionNumber: number,
	}
	createTransitionActionEvent(r.ctx, r.s.events, r.s.log, r.info, eventType, ev, extra)
}

// transitionActionEvent is the move and action a transition_action_run or
// transition_action_failed item event is about. The trigger and the queued
// start task both write these, so the Activity tab reads one shape.
type transitionActionEvent struct {
	ItemID           uuid.UUID
	From, To         string
	FromName, ToName string
	ActionID         *uuid.UUID // nil once the action was deleted: the event carries no action_id
	ActionType       string
	ActionNumber     int // 1-based place in the move's actions
	// Trigger is what ran the action, as a model.ServerLogTrigger… value; empty
	// means model.ServerLogTriggerTransition.
	Trigger string
}

// createTransitionActionEvent writes an internal item event of eventType with
// info as actor, carrying ev's metadata and then extra's, and records the
// action's outcome in the server log through rec (which may be nil), whether or
// not the write succeeds. A write failure is logged: whatever the event reports
// stands without it.
func createTransitionActionEvent(ctx context.Context, events TriggerEvents, rec ActivityRecorder, info *model.AuthInfo,
	eventType string, ev transitionActionEvent, extra map[string]interface{}) {
	recordActivity(ctx, rec, transitionActionEntry(info, eventType, ev, extra))
	actorID, actorType, md := eventActorFromAuthInfo(info)
	meta := map[string]interface{}{
		"from":          ev.From,
		"to":            ev.To,
		"from_name":     ev.FromName,
		"to_name":       ev.ToName,
		"action_type":   ev.ActionType,
		"action_number": ev.ActionNumber,
	}
	if ev.ActionID != nil {
		meta["action_id"] = ev.ActionID.String()
	}
	for k, v := range md {
		meta[k] = v
	}
	for k, v := range extra {
		meta[k] = v
	}
	event := &model.WorkItemEvent{
		ID:         uuid.Must(uuid.NewV7()),
		WorkItemID: ev.ItemID,
		ActorID:    actorID,
		ActorType:  actorType,
		EventType:  eventType,
		Metadata:   meta,
		Visibility: model.VisibilityInternal,
	}
	if err := events.Create(ctx, event); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("event", eventType).Msg("transition trigger: recording the item event")
	}
}

// transitionActionEntry is the server log entry of one transition action
// outcome, built from what createTransitionActionEvent already holds. It keeps
// identifiers, names from fixed sets and error keys only: no prompt, no
// rendered text, no error message and never extra's reason_params, which can
// hold an error's text (loom's rejection message).
func transitionActionEntry(info *model.AuthInfo, eventType string, ev transitionActionEvent, extra map[string]interface{}) model.ServerLogEntry {
	trigger := ev.Trigger
	if trigger == "" {
		trigger = model.ServerLogTriggerTransition
	}
	itemID := ev.ItemID
	e := actorFromInfo(actionEntry("transition."+ev.ActionType, trigger), info)
	e.WorkItemID = &itemID
	if eventType == transitionActionFailedEvent {
		e.Outcome = model.ServerLogOutcomeError
	}
	md := map[string]any{"from": ev.From, "to": ev.To, "action_number": ev.ActionNumber}
	for _, k := range []string{"outcome", "run_id", "waiting_for"} {
		if v, ok := extra[k].(string); ok && v != "" {
			md[k] = v
		}
	}
	if reason, ok := extra["reason"].(string); ok {
		e.ErrorKey = reason
	}
	if raw, ok := extra["session_id"].(string); ok {
		if id, err := uuid.Parse(raw); err == nil {
			e.SessionID = &id
		}
	}
	e.Metadata = md
	return e
}
