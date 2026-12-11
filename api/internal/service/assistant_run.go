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

// Defaults of an AssistantRunService whose deps leave them zero.
const (
	assistantRunDefaultConcurrency = 2
	assistantRunDefaultTimeout     = 30 * time.Minute
	assistantRunDefaultInterval    = 10 * time.Second

	// assistantRunQueuedBatch is how many queued runs one pass looks at.
	assistantRunQueuedBatch = 50
)

// Keys a run ends with, as translation keys. The run's turn ending adds
// assistant_run_interrupted and assistant_run_turn_failed (param code), which
// the turn-end hooks use.
const (
	assistantRunTimedOut    = "assistant_run_timed_out"
	assistantRunStartFailed = "assistant_run_start_failed"
	assistantRunItemDeleted = "assistant_run_item_deleted"
	assistantRunItemMoved   = "assistant_run_item_moved"
	assistantRunSuperseded  = "assistant_run_superseded"
)

// AssistantRunStore is the run queue (*repository.AssistantRunRepository).
// Its End methods act only on a row still in that state, and report whether
// they changed it.
type AssistantRunStore interface {
	Enqueue(ctx context.Context, run *model.AssistantRun) (bool, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.AssistantRun, error)
	ListQueued(ctx context.Context, limit int) ([]model.AssistantRun, error)
	ListRunning(ctx context.Context) ([]model.AssistantRun, error)
	MarkRunning(ctx context.Context, id, conversationID uuid.UUID, at time.Time) (bool, error)
	Requeue(ctx context.Context, id uuid.UUID) error
	EndQueued(ctx context.Context, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error)
	EndRunning(ctx context.Context, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error)
	AddRefusal(ctx context.Context, id uuid.UUID, refusal model.AssistantRunRefusal) error
}

// AssistantRunChats is the chat side of a run (*AssistantService).
type AssistantRunChats interface {
	Available(ctx context.Context) bool
	EnsureRunChat(ctx context.Context, user, workItemID uuid.UUID) (uuid.UUID, error)
	StartRun(ctx context.Context, conv uuid.UUID, t AssistantRunTurn) error
	StopRun(ctx context.Context, conv uuid.UUID) error
	StopIdleChat(ctx context.Context, conv uuid.UUID) bool
	RunInFlight(ctx context.Context, conv uuid.UUID) (bool, error)
	ReattachRun(conv, runID uuid.UUID)
}

// AssistantRunItemRefs resolves a work item to its namespace and project
// (*repository.AssistantRepository).
type AssistantRunItemRefs interface {
	GetItemRefByWorkItem(ctx context.Context, workItemID uuid.UUID) (*model.AssistantItemRef, error)
}

var (
	_ AssistantRunChats = (*AssistantService)(nil)

	errTransitionActionNeedsAdmin = model.NewKeyedError(model.ErrForbidden, "transition_action_needs_admin",
		"only a system admin's move can run an assistant skill", nil)
)

// AssistantRunDeps are the collaborators of an AssistantRunService. Zero
// Concurrency, Timeout, Interval and Now default to 2, 30 minutes, 10 seconds
// and time.Now.
type AssistantRunDeps struct {
	Runs     AssistantRunStore
	Chats    AssistantRunChats
	Skills   AssistantSkills
	ItemRefs AssistantRunItemRefs
	Items    AgentWrapUpItems
	Users    AssistantUsers
	Comments OutputCommentPoster
	Events   TriggerEvents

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
	skills   AssistantSkills
	itemRefs AssistantRunItemRefs
	items    AgentWrapUpItems
	users    AssistantUsers
	comments OutputCommentPoster
	events   TriggerEvents

	concurrency int
	timeout     time.Duration
	interval    time.Duration
	now         func() time.Time

	wake chan struct{} // 1-buffered: a wake-up while one is pending is dropped

	// noteHook, when set, hears every noteFailure call. It stands in for the
	// note until the failure notes are written.
	noteHook func(run *model.AssistantRun, key string, params map[string]string, started bool)
}

// NewAssistantRunService builds the service from d.
func NewAssistantRunService(d AssistantRunDeps) *AssistantRunService {
	s := &AssistantRunService{
		runs: d.Runs, chats: d.Chats, skills: d.Skills, itemRefs: d.ItemRefs,
		items: d.Items, users: d.Users, comments: d.Comments, events: d.Events,
		concurrency: d.Concurrency, timeout: d.Timeout, interval: d.Interval, now: d.Now,
		wake: make(chan struct{}, 1),
	}
	if s.concurrency <= 0 {
		s.concurrency = assistantRunDefaultConcurrency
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
	return s
}

// AssistantRunEnqueue is one run_assistant_skill action of a move: the action
// (and its 1-based place in the transition), the item, the statuses the item
// moved between and the text after the skill's slash command.
type AssistantRunEnqueue struct {
	Action                     model.TransitionAction
	ActionNumber               int
	Item                       *model.WorkItem
	From, To, FromName, ToName string
	Extra                      string
}

// Wake asks the dispatcher for a pass now. It never blocks.
func (s *AssistantRunService) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Enqueue queues one run of the action's skill on the item, as the mover info.
// The outcome is "queued", or "already_queued" when a queued run for the same
// item and action exists. It refuses what a later pass would only fail on:
// an unavailable assistant, a mover who is not a system admin, a skill that
// does not resolve on the item, and a message over the assistant's limit.
func (s *AssistantRunService) Enqueue(ctx context.Context, info *model.AuthInfo, in AssistantRunEnqueue) (string, uuid.UUID, error) {
	if !s.chats.Available(ctx) {
		return "", uuid.Nil, errAssistantUnavailable
	}
	if info == nil || info.GlobalRole != model.RoleAdmin {
		return "", uuid.Nil, errTransitionActionNeedsAdmin
	}
	if in.Action.SkillName == nil || *in.Action.SkillName == "" {
		return "", uuid.Nil, model.NewKeyedError(model.ErrValidation, "transition_action_skill_required",
			"an assistant skill action needs a skill", nil)
	}
	name := *in.Action.SkillName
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
	msg := "/" + name
	if in.Extra != "" {
		msg += " " + in.Extra
	}
	if len(msg) > assistantMaxText {
		return "", uuid.Nil, model.NewKeyedError(model.ErrValidation, "transition_action_prompt_too_large",
			"the skill's message is longer than 16 KiB", map[string]string{"max": "16384"})
	}
	id, err := uuid.NewV7()
	if err != nil {
		return "", uuid.Nil, fmt.Errorf("generating the run's ID: %w", err)
	}
	actionID := in.Action.ID
	run := &model.AssistantRun{
		ID: id, ActionID: &actionID, ActionNumber: in.ActionNumber,
		WorkItemID: in.Item.ID, UserID: info.UserID,
		FromStatus: in.From, ToStatus: in.To, FromName: in.FromName, ToName: in.ToName,
		SkillName: name, Message: msg,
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

// runChatKey names a user's chat on an item: a run waits while another run
// holds it.
type runChatKey struct{ item, user uuid.UUID }

// Pass is one dispatcher pass: it ends the runs past their timeout, then
// starts queued runs, oldest first, while fewer than Concurrency run.
func (s *AssistantRunService) Pass(ctx context.Context) {
	running, err := s.runs.ListRunning(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("assistant runs: listing the running runs")
		return
	}
	running = s.endOverdue(ctx, running)
	if len(running) >= s.concurrency {
		return
	}
	queued, err := s.runs.ListQueued(ctx, assistantRunQueuedBatch)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("assistant runs: listing the queued runs")
		return
	}
	busy := make(map[runChatKey]bool, len(running))
	for _, r := range running {
		busy[runChatKey{r.WorkItemID, r.UserID}] = true
	}
	count := len(running)
	for i := range queued {
		if count >= s.concurrency || ctx.Err() != nil {
			return
		}
		r := &queued[i]
		key := runChatKey{r.WorkItemID, r.UserID}
		if busy[key] {
			continue // waits for that run's turn to end
		}
		if s.startQueued(ctx, r) {
			busy[key] = true
			count++
		}
	}
}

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
		s.noteFailure(ctx, r, assistantRunTimedOut, nil, true)
		if r.ConversationID != nil {
			if err := s.chats.StopRun(ctx, *r.ConversationID); err != nil {
				log.Ctx(ctx).Warn().Err(err).Str("run", r.ID.String()).Msg("assistant runs: stopping an overdue run")
			}
		}
	}
	return kept
}

// startQueued tries to start the queued run r, and reports whether its turn
// started and so counts toward the cap.
func (s *AssistantRunService) startQueued(ctx context.Context, r *model.AssistantRun) bool {
	now := s.now()
	user, err := s.users.GetByID(ctx, r.UserID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: loading the mover")
		return false
	}
	if user == nil || !user.IsActive || user.GlobalRole != model.RoleAdmin {
		s.endQueued(ctx, r, model.AssistantRunFailed, "transition_action_needs_admin", nil, true)
		return false
	}
	item, err := s.items.GetByID(ctx, r.WorkItemID)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: loading the run's item")
		return false
	}
	if item == nil || item.DeletedAt != nil {
		s.endQueued(ctx, r, model.AssistantRunCancelled, assistantRunItemDeleted, nil, false)
		return false
	}
	if item.Status != r.ToStatus {
		s.endQueued(ctx, r, model.AssistantRunCancelled, assistantRunItemMoved, nil, false)
		return false
	}
	if !s.chats.Available(ctx) {
		s.endQueued(ctx, r, model.AssistantRunFailed, errAssistantUnavailable.Key, nil, true)
		return false
	}
	ref, err := s.itemRefs.GetItemRefByWorkItem(ctx, r.WorkItemID)
	if errors.Is(err, model.ErrNotFound) {
		s.endQueued(ctx, r, model.AssistantRunCancelled, assistantRunItemDeleted, nil, false)
		return false
	}
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: loading the run's item ref")
		return false
	}
	info := &model.AuthInfo{UserID: user.ID, Email: user.Email, GlobalRole: user.GlobalRole}
	if _, err := s.skills.Find(ctx, info, ref.Namespace, ref.ProjectKey, false, r.SkillName); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			s.endQueued(ctx, r, model.AssistantRunFailed, "assistant_skill_unknown", map[string]string{"name": "/" + r.SkillName}, true)
		} else {
			log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: finding the run's skill")
		}
		return false
	}
	conv, err := s.chats.EnsureRunChat(ctx, user.ID, r.WorkItemID)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: opening the run's chat")
		return false
	}
	// Mark the run running before sending, so a second pass cannot send it too.
	if ok, err := s.runs.MarkRunning(ctx, r.ID, conv, now); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: marking a run running")
		return false
	} else if !ok {
		return false
	}
	err = s.chats.StartRun(ctx, conv, AssistantRunTurn{
		RunID: r.ID, ActionID: r.ActionID, User: info, Text: r.Message,
		From: r.FromStatus, To: r.ToStatus, FromName: r.FromName, ToName: r.ToName,
	})
	if err == nil {
		return true
	}
	if runRetryable(err) {
		s.requeue(ctx, r)
		return false
	}
	key, params := model.ErrorKey(err)
	if key == "" {
		key = assistantRunStartFailed
	}
	log.Ctx(ctx).Warn().Err(err).Str("run", r.ID.String()).Msg("assistant runs: starting a run's turn")
	s.endRunning(ctx, r, model.AssistantRunFailed, key, params, false)
	return false
}

// requeue returns the run whose chat could not take its turn to the queue. A
// newer move that queued the same action meanwhile does the same work, so the
// run is cancelled instead.
func (s *AssistantRunService) requeue(ctx context.Context, r *model.AssistantRun) {
	err := s.runs.Requeue(ctx, r.ID)
	switch {
	case err == nil:
	case errors.Is(err, model.ErrConflict):
		s.endRunning(ctx, r, model.AssistantRunCancelled, assistantRunSuperseded, nil, false)
	default:
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: requeuing a run")
	}
}

// endQueued ends the run that never started, and notes the failure when note.
func (s *AssistantRunService) endQueued(ctx context.Context, r *model.AssistantRun, state, reason string, params map[string]string, note bool) {
	changed, err := s.runs.EndQueued(ctx, r.ID, state, reason, params, s.now())
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("run", r.ID.String()).Msg("assistant runs: ending a queued run")
		return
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
	if changed && state == model.AssistantRunFailed {
		s.noteFailure(ctx, r, reason, params, started)
	}
}

// noteFailure tells the run's item that run r failed with the reason key and
// params; started says whether its turn had started. It only records the call
// until the failure notes exist.
func (s *AssistantRunService) noteFailure(_ context.Context, r *model.AssistantRun, key string, params map[string]string, started bool) {
	if s.noteHook != nil {
		s.noteHook(r, key, params, started)
	}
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
