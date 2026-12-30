package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// Defaults of an AssistantRunService whose deps leave them zero.
const (
	assistantRunDefaultConcurrency = 2
	assistantRunDefaultTimeout     = 30 * time.Minute
	assistantRunDefaultInterval    = 10 * time.Second

	// assistantRunQueuedBatch is how many queued runs one pass looks at.
	assistantRunQueuedBatch = 50
)

// Keys a run ends with, as translation keys. assistant_run_turn_failed carries
// the turn's error code as the param code.
const (
	assistantRunTimedOut      = "assistant_run_timed_out"
	assistantRunStartFailed   = "assistant_run_start_failed"
	assistantRunItemDeleted   = "assistant_run_item_deleted"
	assistantRunActionDeleted = "assistant_run_action_deleted"
	assistantRunItemMoved     = "assistant_run_item_moved"
	assistantRunSuperseded    = "assistant_run_superseded"
	assistantRunInterrupted   = "assistant_run_interrupted"
	assistantRunTurnFailed    = "assistant_run_turn_failed"
)

// AssistantRunStore is the run queue (*repository.AssistantRunRepository).
// Its End methods act only on a row still in that state, and report whether
// they changed it.
type AssistantRunStore interface {
	Enqueue(ctx context.Context, run *model.AssistantRun) (bool, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.AssistantRun, error)
	ListQueued(ctx context.Context, limit int) ([]model.AssistantRun, error)
	ListRunning(ctx context.Context) ([]model.AssistantRun, error)
	MarkRunning(ctx context.Context, id, conversationID uuid.UUID, rule string, at time.Time) (bool, error)
	Requeue(ctx context.Context, id uuid.UUID) error
	EndQueued(ctx context.Context, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error)
	EndRunning(ctx context.Context, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error)
	AddRefusal(ctx context.Context, id uuid.UUID, refusal model.AssistantRunRefusal) error
}

// AssistantRunChats is the chat side of a run (*AssistantService).
type AssistantRunChats interface {
	Available(ctx context.Context) bool
	EnsureRunChat(ctx context.Context, user, workItemID, agentID uuid.UUID) (uuid.UUID, error)
	StartRun(ctx context.Context, conv uuid.UUID, t AssistantRunTurn) error
	StopRun(ctx context.Context, conv uuid.UUID) error
	StopIdleChat(ctx context.Context, conv uuid.UUID) bool
	RunInFlight(ctx context.Context, conv uuid.UUID) (bool, error)
	ReattachRun(ctx context.Context, conv, runID uuid.UUID, rule string)
	// HoldForRuns has the chats leave a turn alone that was in flight when the API
	// started, since it may be a run's, until RunsSettled.
	HoldForRuns()
	RunsSettled()
}

// AssistantRunAgents resolves a run's agent by its row id
// (*AssistantAgentService). A missing or deleted agent answers
// assistant_agent_unknown.
type AssistantRunAgents interface {
	ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error)
}

// AssistantRunItemRefs resolves a work item to its namespace and project
// (*repository.AssistantRepository).
type AssistantRunItemRefs interface {
	GetItemRefByWorkItem(ctx context.Context, workItemID uuid.UUID) (*model.AssistantItemRef, error)
}

var (
	_ AssistantRunChats  = (*AssistantService)(nil)
	_ AssistantRunAgents = (*AssistantAgentService)(nil)
	_ AssistantRunHooks  = (*AssistantRunService)(nil)

	errTransitionActionNeedsAdmin = model.NewKeyedError(model.ErrForbidden, "transition_action_needs_admin",
		"only a system admin's move can run an assistant agent", nil)
)

// AssistantRunDeps are the collaborators of an AssistantRunService. Zero
// Concurrency, Timeout, Interval and Now default to 2, 30 minutes, 10 seconds
// and time.Now. Concurrency is the run limit's default
// (ASSISTANT_RUN_CONCURRENCY): each pass reads assistant_run_concurrency from
// Settings, which overrides it when set; nil Settings leaves it in force.
type AssistantRunDeps struct {
	Runs     AssistantRunStore
	Chats    AssistantRunChats
	Agents   AssistantRunAgents
	Skills   AssistantSkills
	ItemRefs AssistantRunItemRefs
	Items    AgentWrapUpItems
	Users    AssistantUsers
	Comments OutputCommentPoster
	Events   TriggerEvents
	Settings AssistantSettings
	Log      ActivityRecorder // optional: gets one server log entry per run event

	Concurrency int
	Timeout     time.Duration
	Interval    time.Duration
	Now         func() time.Time
}

// AssistantRunService queues the assistant runs a move asks for and starts
// them, a few at a time, each as the mover in the mover's chat on the item.
type AssistantRunService struct {
	runs     AssistantRunStore
	chats    AssistantRunChats
	agents   AssistantRunAgents
	skills   AssistantSkills
	itemRefs AssistantRunItemRefs
	items    AgentWrapUpItems
	users    AssistantUsers
	comments OutputCommentPoster
	events   TriggerEvents
	settings AssistantSettings
	log      ActivityRecorder

	concurrency int // the run limit's default
	timeout     time.Duration
	interval    time.Duration
	now         func() time.Time

	wake chan struct{} // 1-buffered: a wake-up while one is pending is dropped
}

// NewAssistantRunService builds the service from d. Its chats leave alone what may
// be a run's turn until Recover is done, so build it before the API serves requests.
func NewAssistantRunService(d AssistantRunDeps) *AssistantRunService {
	s := &AssistantRunService{
		runs: d.Runs, chats: d.Chats, agents: d.Agents, skills: d.Skills, itemRefs: d.ItemRefs,
		items: d.Items, users: d.Users, comments: d.Comments, events: d.Events, settings: d.Settings, log: d.Log,
		concurrency: runConcurrencyDefault(d.Concurrency), timeout: d.Timeout, interval: d.Interval, now: d.Now,
		wake: make(chan struct{}, 1),
	}
	if s.timeout <= 0 {
		s.timeout = assistantRunDefaultTimeout
	}
	if s.interval <= 0 {
		s.interval = assistantRunDefaultInterval
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.chats != nil {
		s.chats.HoldForRuns()
	}
	return s
}

// AssistantRunEnqueue is one run_agent action of a move: the action (and its
// 1-based place in the transition), the item, the statuses the item moved
// between and its rendered prompt: the text after the skill's slash command,
// or the whole message when the action names no skill.
type AssistantRunEnqueue struct {
	Action                     model.TransitionAction
	ActionNumber               int
	Item                       *model.WorkItem
	From, To, FromName, ToName string
	Extra                      string
}

// runSkillName is the skill a run names, "" for a run of a prompt alone.
func runSkillName(r *model.AssistantRun) string {
	if r.SkillName == nil {
		return ""
	}
	return *r.SkillName
}

// Wake asks the dispatcher for a pass now. It never blocks.
func (s *AssistantRunService) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Enqueue queues one run of the action's agent on the item, as the mover info:
// the action's skill with the rendered prompt after it, or the prompt alone
// when the action names no skill. The outcome is "queued", or "already_queued"
// when a queued run for the same item and action exists. It refuses what a
// later pass would only fail on: an unavailable assistant, a mover who is not a
// system admin, an agent that is gone, turned off or names a tool set the
// assistant container lacks, a skill that does not
// resolve on the item, a prompt that came out empty with no skill, and a
// message over the assistant's limit.
func (s *AssistantRunService) Enqueue(ctx context.Context, info *model.AuthInfo, in AssistantRunEnqueue) (string, uuid.UUID, error) {
	if !s.chats.Available(ctx) {
		return "", uuid.Nil, errAssistantUnavailable
	}
	if info == nil || info.GlobalRole != model.RoleAdmin {
		return "", uuid.Nil, errTransitionActionNeedsAdmin
	}
	agent, err := s.enqueueAgent(ctx, in.Action)
	if err != nil {
		return "", uuid.Nil, err
	}
	var skill *string
	var msg string
	if in.Action.SkillName != nil && *in.Action.SkillName != "" {
		name := *in.Action.SkillName
		skill = &name
		ref, err := s.itemRefs.GetItemRefByWorkItem(ctx, in.Item.ID)
		if err != nil {
			return "", uuid.Nil, fmt.Errorf("loading the run's item: %w", err)
		}
		if _, err := s.skills.Find(ctx, info, ref.Namespace, ref.ProjectKey, false, name); err != nil {
			if errors.Is(err, model.ErrNotFound) {
				return "", uuid.Nil, errAssistantSkillUnknown("/" + name)
			}
			return "", uuid.Nil, fmt.Errorf("finding the run's skill: %w", err)
		}
		msg = "/" + name
		if in.Extra != "" {
			msg += " " + in.Extra
		}
	} else {
		msg = strings.TrimSpace(in.Extra)
		if msg == "" {
			return "", uuid.Nil, model.NewKeyedError(model.ErrValidation, "transition_action_prompt_empty",
				"the action's prompt came out empty for this item, and it names no skill", nil)
		}
	}
	if len(msg) > assistantMaxText {
		return "", uuid.Nil, model.NewKeyedError(model.ErrValidation, "transition_action_prompt_too_large",
			"the run's message is longer than 16 KiB", map[string]string{"max": "16384"})
	}
	id, err := uuid.NewV7()
	if err != nil {
		return "", uuid.Nil, fmt.Errorf("generating the run's ID: %w", err)
	}
	actionID := in.Action.ID
	run := &model.AssistantRun{
		ID: id, ActionID: &actionID, ActionNumber: in.ActionNumber,
		WorkItemID: in.Item.ID, UserID: info.UserID,
		AgentID: agent.ID, AgentName: agent.Name,
		FromStatus: in.From, ToStatus: in.To, FromName: in.FromName, ToName: in.ToName,
		SkillName: skill, Message: msg,
	}
	inserted, err := s.runs.Enqueue(ctx, run)
	if err != nil {
		return "", uuid.Nil, fmt.Errorf("queuing the assistant run: %w", err)
	}
	if !inserted {
		return model.AssistantRunOutcomeAlreadyQueued, uuid.Nil, nil
	}
	s.Wake()
	return model.AssistantRunOutcomeQueued, id, nil
}

// The error keys of a run_agent action whose agent can't run it: the refusals
// below carry them at a move or a save, with the agent's key as the agent
// param. A queued run that fails its start check ends with the same key, and
// its agent param is the name copied onto the run, the only name certain once
// the agent may be gone.
const (
	transitionActionAgentUnknown       = "transition_action_agent_unknown"
	transitionActionAgentNotUnattended = "transition_action_agent_not_unattended"
	transitionActionAgentPlace         = "transition_action_agent_place"
)

// errTransitionActionAgentUnknown is the refusal of a move or a save for an
// action whose agent is gone; key is the action's agent key, "" when it names
// none, and the agent param carries it.
func errTransitionActionAgentUnknown(key string) error {
	return model.NewKeyedError(model.ErrValidation, transitionActionAgentUnknown,
		fmt.Sprintf("there is no assistant agent %q", key), map[string]string{"agent": key})
}

// errTransitionActionAgentNotUnattended is the refusal of a move or a save for
// an agent whose unattended rule is off; key is the agent's key, and the agent
// param carries it.
func errTransitionActionAgentNotUnattended(key string) error {
	return model.NewKeyedError(model.ErrValidation, transitionActionAgentNotUnattended,
		fmt.Sprintf("the agent %q can't run from a move: its unattended rule is off", key), map[string]string{"agent": key})
}

// errTransitionActionAgentPlace is the refusal for an agent of the wrong place
// for an action type: agentKey is the agent's, actionType the action's and
// place the place that type needs (chat for run_agent, session for
// start_session).
func errTransitionActionAgentPlace(agentKey, actionType, place string) error {
	return model.NewKeyedError(model.ErrValidation, transitionActionAgentPlace,
		fmt.Sprintf("a %s action needs a %s agent, and %q is not one", actionType, place, agentKey),
		map[string]string{"agent": agentKey, "type": actionType, "place": place})
}

// isAgentGone reports whether err says the agent is missing or deleted, as
// opposed to a failure to look it up. An agent whose tool set the container
// lacks exists, so it is not gone: isToolSetUnknown names that case.
func isAgentGone(err error) bool {
	k, _ := model.ErrorKey(err)
	return k == errAssistantAgentUnknown.Key
}

// isToolSetUnknown reports whether err says the agent names a tool set the
// assistant container does not know; a run or action for it ends with that
// error's key, not the one that says the agent is gone.
func isToolSetUnknown(err error) bool {
	k, _ := model.ErrorKey(err)
	return k == errAssistantToolSetUnknown.Key
}

// enqueueAgent resolves the agent the action names, by the row id the action
// stores, and refuses one that is gone or may not run unattended.
func (s *AssistantRunService) enqueueAgent(ctx context.Context, a model.TransitionAction) (*ResolvedAgent, error) {
	key := ""
	if a.Agent != nil {
		key = *a.Agent
	}
	if a.AgentID == nil {
		return nil, errTransitionActionAgentUnknown(key)
	}
	agent, err := s.agents.ResolveByID(ctx, *a.AgentID)
	if err != nil {
		if isAgentGone(err) {
			return nil, errTransitionActionAgentUnknown(key)
		}
		if isToolSetUnknown(err) {
			return nil, errAssistantToolSetUnknown
		}
		return nil, fmt.Errorf("resolving the run's agent: %w", err)
	}
	if agent.Rule == assistant.UnattendedOff {
		return nil, errTransitionActionAgentNotUnattended(agent.Key)
	}
	return agent, nil
}

// Run passes every Interval, and whenever Enqueue wakes it, until ctx ends.
func (s *AssistantRunService) Run(ctx context.Context) {
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		s.Pass(ctx)
	}
}

// runChatKey names a user's chat with an agent on an item: a run waits while
// another run holds it.
type runChatKey struct{ item, user, agent uuid.UUID }

// Pass is one dispatcher pass: it ends the runs past their timeout, then
// starts queued runs, oldest first, while fewer than the run limit run. It
// reads the limit (assistant_run_concurrency) on each pass, so a change needs
// no restart; a lowered limit stops nothing, and starts no run until the
// running ones are under it.
func (s *AssistantRunService) Pass(ctx context.Context) {
	running, err := s.runs.ListRunning(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("assistant runs: listing the running runs")
		return
	}
	running = s.endOverdue(ctx, running)
	limit := s.runLimit(ctx)
	if len(running) >= limit {
		return
	}
	queued, err := s.runs.ListQueued(ctx, assistantRunQueuedBatch)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("assistant runs: listing the queued runs")
		return
	}
	busy := make(map[runChatKey]bool, len(running))
	for _, r := range running {
		busy[runChatKey{r.WorkItemID, r.UserID, r.AgentID}] = true
	}
	count := len(running)
	for i := range queued {
		if count >= limit || ctx.Err() != nil {
			return
		}
		r := &queued[i]
		key := runChatKey{r.WorkItemID, r.UserID, r.AgentID}
		if busy[key] {
			continue // waits for that run's turn to end
		}
		switch s.startQueued(ctx, r) {
		case runStarted:
			busy[key] = true
			count++
		case runnerUnreachable:
			return // every later start would fail the same way
		}
	}
}

// startOutcome is what startQueued did with a queued run.
type startOutcome int

const (
	// runNotStarted: the run ended, stayed queued or went back to the queue.
	runNotStarted startOutcome = iota
	// runStarted: its turn started, and it counts toward the cap.
	runStarted
	// runnerUnreachable: the runner could not be reached, and the run went
	// back to the queue.
	runnerUnreachable
)

// endOverdue ends each run that started more than the timeout ago, and
// returns the runs still running. It ends the row first: stopping the process
// mid-turn makes the runner end that turn, whose hook then finds the run no
// longer running and leaves it.
func (s *AssistantRunService) endOverdue(ctx context.Context, running []model.AssistantRun) []model.AssistantRun {
	now := s.now()
	kept := running[:0:0]
	for i := range running {
		r := &running[i]
		if r.StartedAt == nil || now.Sub(*r.StartedAt) <= s.timeout {
			kept = append(kept, *r)
			continue
		}
		changed, err := s.runs.EndRunning(ctx, r.ID, model.AssistantRunFailed, assistantRunTimedOut, nil, now)
		if err != nil {
			log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: ending an overdue run")
			kept = append(kept, *r)
			continue
		}
		if !changed {
			continue // the turn ended meanwhile
		}
		s.recordRunEnded(ctx, r, r.ConversationID, model.AssistantRunFailed, assistantRunTimedOut, nil)
		s.noteFailure(ctx, r, assistantRunTimedOut, nil, true)
		if r.ConversationID != nil {
			if err := s.chats.StopRun(ctx, *r.ConversationID); err != nil {
				log.Ctx(ctx).Warn().Err(err).Str("run", r.ID.String()).Msg("assistant runs: stopping an overdue run")
			}
		}
	}
	return kept
}

// startQueued tries to start the queued run r, and reports what came of it.
func (s *AssistantRunService) startQueued(ctx context.Context, r *model.AssistantRun) startOutcome {
	now := s.now()
	user, err := s.users.GetByID(ctx, r.UserID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: loading the mover")
		return runNotStarted
	}
	if user == nil || !user.IsActive || user.GlobalRole != model.RoleAdmin {
		s.endQueued(ctx, r, model.AssistantRunFailed, "transition_action_needs_admin", nil, true)
		return runNotStarted
	}
	// Only Enqueue builds a run, always with its action, and action_id goes
	// NULL when the action is deleted.
	if r.ActionID == nil {
		s.endQueued(ctx, r, model.AssistantRunCancelled, assistantRunActionDeleted, nil, false)
		return runNotStarted
	}
	item, err := s.items.GetByID(ctx, r.WorkItemID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: loading the run's item")
		return runNotStarted
	}
	if item == nil || item.DeletedAt != nil {
		s.endQueued(ctx, r, model.AssistantRunCancelled, assistantRunItemDeleted, nil, false)
		return runNotStarted
	}
	if item.Status != r.ToStatus {
		s.endQueued(ctx, r, model.AssistantRunCancelled, assistantRunItemMoved, nil, false)
		return runNotStarted
	}
	// The agent may have been turned off or deleted since the move queued the
	// run; its rule as it is now is the one the run starts with. A refusal here
	// names the agent by the name copied onto the run, the only name certain
	// once the agent may be gone (a move's refusal names its key).
	agent, err := s.agents.ResolveByID(ctx, r.AgentID)
	switch {
	case err == nil && agent.Rule == assistant.UnattendedOff:
		s.endQueued(ctx, r, model.AssistantRunFailed, transitionActionAgentNotUnattended, map[string]string{"agent": r.AgentName}, true)
		return runNotStarted
	case err != nil && isAgentGone(err):
		s.endQueued(ctx, r, model.AssistantRunFailed, transitionActionAgentUnknown, map[string]string{"agent": r.AgentName}, true)
		return runNotStarted
	case err != nil && isToolSetUnknown(err):
		s.endQueued(ctx, r, model.AssistantRunFailed, errAssistantToolSetUnknown.Key, nil, true)
		return runNotStarted
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: resolving the run's agent")
		return runNotStarted
	}
	if !s.chats.Available(ctx) {
		s.endQueued(ctx, r, model.AssistantRunFailed, errAssistantUnavailable.Key, nil, true)
		return runNotStarted
	}
	ref, err := s.itemRefs.GetItemRefByWorkItem(ctx, r.WorkItemID)
	if errors.Is(err, model.ErrNotFound) {
		s.endQueued(ctx, r, model.AssistantRunCancelled, assistantRunItemDeleted, nil, false)
		return runNotStarted
	}
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: loading the run's item ref")
		return runNotStarted
	}
	info := &model.AuthInfo{UserID: user.ID, Email: user.Email, GlobalRole: user.GlobalRole, Kind: user.Kind}
	if r.SkillName != nil {
		if _, err := s.skills.Find(ctx, info, ref.Namespace, ref.ProjectKey, false, *r.SkillName); err != nil {
			if errors.Is(err, model.ErrNotFound) {
				s.endQueued(ctx, r, model.AssistantRunFailed, "assistant_skill_unknown", map[string]string{"name": "/" + *r.SkillName}, true)
			} else {
				log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: finding the run's skill")
			}
			return runNotStarted
		}
	}
	conv, err := s.chats.EnsureRunChat(ctx, user.ID, r.WorkItemID, r.AgentID)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: opening the run's chat")
		return runNotStarted
	}
	// Mark the run running before sending, so a second pass cannot send it too.
	if ok, err := s.runs.MarkRunning(ctx, r.ID, conv, agent.Rule, now); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: marking a run running")
		return runNotStarted
	} else if !ok {
		return runNotStarted
	}
	err = s.chats.StartRun(ctx, conv, AssistantRunTurn{
		RunID: r.ID, ActionID: r.ActionID, User: info, Text: r.Message,
		From: r.FromStatus, To: r.ToStatus, FromName: r.FromName, ToName: r.ToName,
		Rule: agent.Rule, SkillName: r.SkillName,
	})
	if err == nil {
		e := s.runEntry("assistant_run.started", r)
		e.ConversationID = &conv
		recordActivity(ctx, s.log, e)
		return runStarted
	}
	if runRetryable(err) {
		s.requeue(ctx, r)
		if key, _ := model.ErrorKey(err); key == errAssistantUnreachable.Key {
			return runnerUnreachable
		}
		return runNotStarted
	}
	key, params := model.ErrorKey(err)
	if key == "" {
		key = assistantRunStartFailed
	}
	log.Ctx(ctx).Warn().Err(err).Str("run", r.ID.String()).Msg("assistant runs: starting a run's turn")
	s.endRunning(ctx, r, model.AssistantRunFailed, key, params, false)
	return runNotStarted
}

// requeue returns the run whose chat could not take its turn to the queue. A
// newer move that queued the same action meanwhile does the same work, so the
// run is cancelled instead.
func (s *AssistantRunService) requeue(ctx context.Context, r *model.AssistantRun) {
	err := s.runs.Requeue(ctx, r.ID)
	switch {
	case err == nil:
		recordActivity(ctx, s.log, s.runEntry("assistant_run.requeued", r))
	case errors.Is(err, model.ErrConflict):
		s.endRunning(ctx, r, model.AssistantRunCancelled, assistantRunSuperseded, nil, false)
	default:
		// Left running, the run would hold a slot with no turn behind it until
		// the timeout.
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: requeuing a run")
		s.endRunning(ctx, r, model.AssistantRunFailed, assistantRunStartFailed, nil, false)
	}
}

// endQueued ends the run that never started, and notes the failure when note.
func (s *AssistantRunService) endQueued(ctx context.Context, r *model.AssistantRun, state, reason string, params map[string]string, note bool) {
	changed, err := s.runs.EndQueued(ctx, r.ID, state, reason, params, s.now())
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: ending a queued run")
		return
	}
	if changed {
		s.recordRunEnded(ctx, r, r.ConversationID, state, reason, params)
	}
	if changed && note {
		s.noteFailure(ctx, r, reason, params, false)
	}
}

// endRunning ends the run whose turn did not start, and notes the failure
// when the state is failed.
func (s *AssistantRunService) endRunning(ctx context.Context, r *model.AssistantRun, state, reason string, params map[string]string, started bool) {
	changed, err := s.runs.EndRunning(ctx, r.ID, state, reason, params, s.now())
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: ending a running run")
		return
	}
	if changed {
		s.recordRunEnded(ctx, r, r.ConversationID, state, reason, params)
	}
	if changed && state == model.AssistantRunFailed {
		s.noteFailure(ctx, r, reason, params, started)
	}
}

// RunTurnEnded ends the run whose turn ended: done for errCode "", failed with
// the code otherwise. Whether or not this call ends the row, the chat is
// stopped when idle, so a run that ended before its turn did (a failed start
// after the send, the timeout) does not leave its process holding one of the
// mover's chats. Only when this call ends the row does it note a failure and
// wake the dispatcher to start what waited.
func (s *AssistantRunService) RunTurnEnded(ctx context.Context, runID, conv uuid.UUID, errCode string) {
	state, reason, params := model.AssistantRunDone, "", map[string]string(nil)
	if errCode != "" {
		state, reason, params = model.AssistantRunFailed, assistantRunTurnFailed, map[string]string{"code": errCode}
	}
	changed, err := s.runs.EndRunning(ctx, runID, state, reason, params, s.now())
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", runID.String()).Msg("assistant runs: ending a run whose turn ended")
		return
	}
	s.chats.StopIdleChat(ctx, conv) // false: the mover is using the chat; leave it
	if !changed {
		return
	}
	if state == model.AssistantRunFailed {
		run, err := s.runs.GetByID(ctx, runID)
		if err != nil {
			log.Ctx(ctx).Error().Err(err).Str("run", runID.String()).Msg("assistant runs: loading a failed run to note it")
			s.recordTurnEnded(ctx, nil, runID, conv, state, reason, params)
		} else {
			s.recordTurnEnded(ctx, run, runID, conv, state, reason, params)
			s.noteFailure(ctx, run, reason, params, true)
		}
	} else {
		s.recordTurnEnded(ctx, s.runForLog(ctx, runID), runID, conv, state, reason, params)
	}
	s.Wake()
}

// RunCallRefused records a call the run asked for and was refused, whether or
// not the run has ended since.
func (s *AssistantRunService) RunCallRefused(ctx context.Context, runID uuid.UUID, r model.AssistantRunRefusal) {
	if err := s.runs.AddRefusal(ctx, runID, r); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", runID.String()).Msg("assistant runs: recording a refused call")
	}
	if s.log == nil {
		return
	}
	// The call was refused whether or not the refusal was stored. The entry
	// holds the tool's name and the refusal's reason, never the call's input.
	var e model.ServerLogEntry
	if run := s.runForLog(ctx, runID); run != nil {
		e = s.runEntry("assistant_run.call_refused", run)
	} else {
		e = actionEntry("assistant_run.call_refused", model.ServerLogTriggerTransition)
		e.Metadata = map[string]any{"run_id": runID.String()}
	}
	e.Outcome, e.ErrorKey = model.ServerLogOutcomeError, r.Reason
	e.Metadata["tool"] = r.Tool
	recordActivity(ctx, s.log, e)
}

// Recover settles the runs a restart found running: a run whose turn the
// runner still has in flight is reattached to it, and any other ends as
// interrupted. Call it once at startup, before the dispatcher runs and before
// the chats' consumers resume. The chats are open to requests once it returns,
// also after an error: a database fault must not close them all.
func (s *AssistantRunService) Recover(ctx context.Context) error {
	defer s.chats.RunsSettled()
	running, err := s.runs.ListRunning(ctx)
	if err != nil {
		return fmt.Errorf("listing the running assistant runs: %w", err)
	}
	for i := range running {
		r := &running[i]
		if !s.turnInFlight(ctx, r) {
			s.endRunning(ctx, r, model.AssistantRunFailed, assistantRunInterrupted, nil, true)
			continue
		}
		s.chats.ReattachRun(ctx, *r.ConversationID, r.ID, r.UnattendedRule)
	}
	return nil
}

// turnInFlight says whether run r's turn is still in flight in its chat. A
// run with no chat has none, and a runner that cannot say counts as none.
func (s *AssistantRunService) turnInFlight(ctx context.Context, r *model.AssistantRun) bool {
	if r.ConversationID == nil {
		return false
	}
	live, err := s.chats.RunInFlight(ctx, *r.ConversationID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("run", r.ID.String()).Msg("assistant runs: checking a run's turn after a restart")
		return false
	}
	return live
}

// noteFailure tells the run's item that run r failed with the reason key and
// params: an internal comment and a transition_action_failed event, both as
// the mover. started says whether the run's turn had started, and so whether
// the chat shows anything. A failure to post or record is logged, never retried.
func (s *AssistantRunService) noteFailure(ctx context.Context, r *model.AssistantRun, key string, params map[string]string, started bool) {
	logger := log.Ctx(ctx).With().Str("run", r.ID.String()).Logger()
	info := &model.AuthInfo{UserID: r.UserID}
	user, err := s.users.GetByID(ctx, r.UserID)
	if err != nil {
		logger.Error().Err(err).Msg("assistant runs: loading the mover to note a failure")
	} else {
		info = &model.AuthInfo{UserID: user.ID, Email: user.Email, GlobalRole: user.GlobalRole, Kind: user.Kind}
		s.postFailureComment(ctx, info, r, key, params, started)
	}
	s.recordFailureEvent(ctx, info, r, key, params)
}

func (s *AssistantRunService) postFailureComment(ctx context.Context, info *model.AuthInfo, r *model.AssistantRun, key string, params map[string]string, started bool) {
	logger := log.Ctx(ctx).With().Str("run", r.ID.String()).Logger()
	ref, err := s.itemRefs.GetItemRefByWorkItem(ctx, r.WorkItemID)
	if err != nil {
		logger.Error().Err(err).Msg("assistant runs: loading the item to note a failure")
		return
	}
	var body string
	if r.SkillName != nil {
		body = fmt.Sprintf("**`/%[1]s` failed.** Moving this item from %[2]s to %[3]s ran `/%[1]s` in the mover's %[4]s chat on this item, and it failed: %[5]s.",
			*r.SkillName, r.FromName, r.ToName, r.AgentName, s.failureSentence(r, key, params))
	} else {
		body = fmt.Sprintf("**The %[1]s run failed.** Moving this item from %[2]s to %[3]s started a run in the mover's %[1]s chat on this item, and it failed: %[4]s.",
			r.AgentName, r.FromName, r.ToName, s.failureSentence(r, key, params))
	}
	switch {
	case !started:
	case key == assistantRunTurnFailed && params["code"] == assistantRunChatStopped:
		// New chat wipes the transcript, and chat_stopped does not say
		// whether that is how the chat stopped.
		body += " Unless the chat was reset with New chat, it shows how far the run got."
	default:
		body += " The chat shows how far it got."
	}
	_, err = s.comments.CreateComment(ctx, info, ref.ProjectKey, ref.Number, CreateCommentInput{
		ID:         uuid.Must(uuid.NewV7()),
		Body:       body,
		Visibility: model.VisibilityInternal,
	})
	if err != nil {
		logger.Error().Err(err).Msg("assistant runs: posting the failure comment")
	}
}

// failureSentence words why the run failed: the reason key, and for a failed
// turn the code it reported.
func (s *AssistantRunService) failureSentence(r *model.AssistantRun, key string, params map[string]string) string {
	if key == assistantRunTurnFailed {
		code := params["code"]
		switch code {
		case "usage_limit":
			return "the assistant's Claude account reached its usage limit"
		case "not_signed_in":
			return "the assistant's Claude account is signed out"
		case "claude_crashed":
			return "the assistant's process stopped unexpectedly"
		case "mcp_unavailable":
			return "the assistant could not reach Weaver's tools"
		case assistantRunChatStopped:
			return "the chat was stopped while it ran (it was closed or reset, stopped while idle, stopped because the assistant was switched off or its settings changed, or a new turn took the chat over)"
		}
		return fmt.Sprintf("the assistant reported an error (%s)", code)
	}
	switch key {
	case "transition_action_needs_admin":
		return "only a system admin's move can run the assistant, and the mover no longer is one"
	case errAssistantUnavailable.Key:
		return "the AI assistant is not available"
	case "assistant_skill_unknown":
		return fmt.Sprintf("the skill /%s no longer exists for this item", runSkillName(r))
	case transitionActionAgentUnknown:
		return fmt.Sprintf("the agent %s no longer exists", r.AgentName)
	case errAssistantToolSetUnknown.Key:
		return fmt.Sprintf("the assistant runner does not know the tool set of the agent %s", r.AgentName)
	case transitionActionAgentNotUnattended:
		return fmt.Sprintf("the agent %s can no longer run from a move (its unattended rule is off)", r.AgentName)
	case assistantRunTimedOut:
		return "it was still running after " + durationWords(s.timeout) + " and was stopped"
	case assistantRunInterrupted:
		return "Weaver restarted while it was running"
	}
	return "it could not be started"
}

func (s *AssistantRunService) recordFailureEvent(ctx context.Context, info *model.AuthInfo, r *model.AssistantRun, key string, params map[string]string) {
	extra := map[string]interface{}{"reason": key, "run_id": r.ID.String()}
	if len(params) > 0 {
		extra["reason_params"] = params
	}
	// No recorder: the run's end is written to the server log where it ends,
	// not here.
	createTransitionActionEvent(ctx, s.events, nil, info, transitionActionFailedEvent, transitionActionEvent{
		ItemID: r.WorkItemID, From: r.FromStatus, To: r.ToStatus, FromName: r.FromName, ToName: r.ToName,
		ActionID: r.ActionID, ActionType: model.TransitionActionRunAgent, ActionNumber: r.ActionNumber,
	}, extra)
	s.recordFailureEntry(ctx, info, r, key)
}

// recordFailureEntry records the failed run_agent action in the
// server log, as createTransitionActionEvent does for the other action types.
// It takes no params: an error's params can hold its text, which an entry never carries.
func (s *AssistantRunService) recordFailureEntry(ctx context.Context, info *model.AuthInfo, r *model.AssistantRun, key string) {
	e := actorFromInfo(actionEntry("transition."+model.TransitionActionRunAgent, runTrigger(key)), info)
	itemID := r.WorkItemID
	e.WorkItemID = &itemID
	e.Outcome, e.ErrorKey = model.ServerLogOutcomeError, key
	e.Metadata = map[string]any{
		"from": r.FromStatus, "to": r.ToStatus, "action_number": r.ActionNumber,
		"run_id": r.ID.String(),
	}
	recordActivity(ctx, s.log, e)
}

// runEntry starts an entry about run r: its item, its mover and its ids. The
// mover is the user the run acts for, not the actor: the server does the work.
func (s *AssistantRunService) runEntry(name string, r *model.AssistantRun) model.ServerLogEntry {
	e := actionEntry(name, model.ServerLogTriggerTransition)
	itemID, userID := r.WorkItemID, r.UserID
	e.WorkItemID, e.UserID = &itemID, &userID
	e.Metadata = map[string]any{"run_id": r.ID.String(), "agent_id": r.AgentID.String()}
	if r.SkillName != nil {
		e.Metadata["skill"] = *r.SkillName
	}
	return e
}

// runForLog loads run id so an entry can name its item, mover and skill. It
// returns nil when there is no log or the load fails (logged): an entry then
// carries what the caller has in hand, and the caller does nothing differently.
func (s *AssistantRunService) runForLog(ctx context.Context, id uuid.UUID) *model.AssistantRun {
	if s.log == nil {
		return nil
	}
	run, err := s.runs.GetByID(ctx, id)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("run", id.String()).Msg("assistant runs: loading a run for its log entry")
		return nil
	}
	return run
}

// runResult is the result a finished run's entry carries: timeout and
// interrupted by their reason, otherwise the run's end state.
func runResult(state, reason string) string {
	switch reason {
	case assistantRunTimedOut:
		return "timeout"
	case assistantRunInterrupted:
		return "interrupted"
	}
	return state
}

// runTrigger is what set off the end of a run that ended for reason: the API's
// start for a run it found interrupted, otherwise the move that queued it.
func runTrigger(reason string) string {
	if reason == assistantRunInterrupted {
		return model.ServerLogTriggerStartup
	}
	return model.ServerLogTriggerTransition
}

// finishedEntry fills in what every assistant_run.finished entry carries after
// its run's identity: the outcome, the result and, for a failed turn, its code.
func finishedEntry(e model.ServerLogEntry, state, reason string, params map[string]string) model.ServerLogEntry {
	if reason == "" && state == model.AssistantRunDone {
		e.Outcome = model.ServerLogOutcomeOK
	} else {
		e.Outcome, e.ErrorKey = model.ServerLogOutcomeError, reason
	}
	if code := params["code"]; reason == assistantRunTurnFailed && code != "" {
		e.Metadata["code"] = code
	}
	e.Metadata["result"] = runResult(state, reason)
	e.Trigger = runTrigger(reason)
	return e
}

// recordRunEnded records the end of run r that this service ended, in conv.
func (s *AssistantRunService) recordRunEnded(ctx context.Context, r *model.AssistantRun, conv *uuid.UUID, state, reason string, params map[string]string) {
	if s.log == nil {
		return
	}
	e := finishedEntry(s.runEntry("assistant_run.finished", r), state, reason, params)
	e.ConversationID = conv
	recordActivity(ctx, s.log, e)
}

// recordTurnEnded records the end of a run whose turn ended. run is nil when it
// was not loaded, and then the entry has the run and chat IDs only.
func (s *AssistantRunService) recordTurnEnded(ctx context.Context, run *model.AssistantRun, runID, conv uuid.UUID, state, reason string, params map[string]string) {
	if s.log == nil {
		return
	}
	var e model.ServerLogEntry
	if run != nil {
		e = s.runEntry("assistant_run.finished", run)
	} else {
		e = actionEntry("assistant_run.finished", model.ServerLogTriggerTransition)
		e.Metadata = map[string]any{"run_id": runID.String()}
	}
	e = finishedEntry(e, state, reason, params)
	e.ConversationID = &conv
	recordActivity(ctx, s.log, e)
}

// runRetryable reports whether a StartRun error means the chat or the runner
// cannot take the turn yet, so the run goes back to the queue.
func runRetryable(err error) bool {
	key, _ := model.ErrorKey(err)
	switch key {
	case "assistant_turn_in_flight", "assistant_too_many_chats", "assistant_runner_unreachable":
		return true
	}
	return false
}
