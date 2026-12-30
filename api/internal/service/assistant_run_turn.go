package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// AssistantRunTurn is the one turn an assistant run sends: the run, the move
// that queued it, its mover and the text (the skill's slash command and any
// extra text).
type AssistantRunTurn struct {
	RunID                      uuid.UUID
	ActionID                   *uuid.UUID
	User                       *model.AuthInfo
	Text                       string
	From, To, FromName, ToName string
	// Rule is the unattended rule (assistant.Unattended*) every approval of
	// the run is judged by.
	Rule string
	// SkillName names the skill the text invokes; nil sends the text as typed,
	// never parsed for a skill. Only whether it is nil matters here: the skill
	// itself is parsed from Text.
	SkillName *string
}

// AssistantRunHooks hears about a run's turn (*AssistantRunService). The
// service calls each hook on its own goroutine, holding none of its locks.
type AssistantRunHooks interface {
	// RunTurnEnded reports that the run's turn ended; errCode is the first
	// error code the turn reported, claude_crashed when its process was lost,
	// and "" when it finished cleanly.
	RunTurnEnded(ctx context.Context, runID, conv uuid.UUID, errCode string)
	// RunCallRefused reports a tool call the run asked for and was refused.
	RunCallRefused(ctx context.Context, runID uuid.UUID, r model.AssistantRunRefusal)
}

// assistantRunMark marks a conversation's state as belonging to a run for
// one turn (turnGen). errCode is the first error code that turn reported.
// Guarded by AssistantService.mu while it is on a state.
type assistantRunMark struct {
	id      uuid.UUID
	turnGen int
	errCode string
	ref     model.AssistantRunRef // stored on the run's user message
	rule    string                // the unattended rule its approvals are judged by
	item    assistant.RunItem     // the item a run's approvals are judged against
	// plain: the text is sent as typed, never parsed for a skill. A reattached
	// mark never sets it, because send never runs for a reattached turn.
	plain bool
}

// SetRunHooks sets what hears about runs' turns. Call it before any run starts.
func (s *AssistantService) SetRunHooks(h AssistantRunHooks) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runHooks = h
}

// runTurnEnded tells the run hooks that r's turn of conv ended, with fallback
// as the code when the turn reported no error. Call it holding no lock: the
// hook runs on its own goroutine, since it stops the process, whose exit
// event the calling consumer must still read.
func (s *AssistantService) runTurnEnded(conv uuid.UUID, r *assistantRunMark, fallback string) {
	if r == nil {
		return
	}
	s.mu.Lock()
	h := s.runHooks
	s.mu.Unlock()
	if h == nil {
		return
	}
	code := r.errCode
	if code == "" {
		code = fallback
	}
	s.hooking.Add(1)
	go func() {
		defer s.hooking.Done()
		h.RunTurnEnded(s.bg, r.id, conv, code)
	}()
}

// runCallRefused tells the run hooks that run's turn asked for a call the
// unattended rule refused. Call it holding no lock; the hook runs on its own
// goroutine.
func (s *AssistantService) runCallRefused(runID uuid.UUID, r model.AssistantRunRefusal) {
	s.mu.Lock()
	h := s.runHooks
	s.mu.Unlock()
	if h == nil {
		return
	}
	s.hooking.Add(1)
	go func() {
		defer s.hooking.Done()
		h.RunCallRefused(s.bg, runID, r)
	}()
}

// assistantRunChatStopped is the code a run's turn ends with when its chat
// stops under it, so no event of the turn will be read: New chat, Close
// (including a deleted agent's chats), an idle stop, StopAll (the assistant
// switched off, its credential or Context7 setting changed) and
// StopAgentChats (an agent's tool set changed) all drop the chat's state; and
// a newer turn (a send, or a reattach after a restart) replaces the run's
// stale mark.
const assistantRunChatStopped = "chat_stopped"

// takeRun detaches st's run mark, if any. Call it holding s.mu.
func takeRun(st *assistantState) *assistantRunMark {
	if st == nil {
		return nil
	}
	r := st.run
	st.run = nil
	return r
}

// runChatStopped ends the run r of conv, whose state was dropped, with
// chat_stopped whatever its turn reported. The hook runs on its own goroutine,
// so the dropping caller's conv, view or cap lock never reaches it.
func (s *AssistantService) runChatStopped(conv uuid.UUID, r *assistantRunMark) {
	if r == nil {
		return
	}
	r.errCode = assistantRunChatStopped
	s.runTurnEnded(conv, r, "")
}

// EnsureRunChat returns the ID of the user's conversation with the agent on
// the work item, creating it, or reopening it so it shows in the user's tabs.
// The agent must be live: a missing or deleted one answers
// assistant_agent_unknown.
func (s *AssistantService) EnsureRunChat(ctx context.Context, user, workItemID, agentID uuid.UUID) (uuid.UUID, error) {
	agent, err := s.agentByID(ctx, agentID)
	if err != nil {
		return uuid.Nil, err
	}
	row, err := s.repo.EnsureItemConversation(ctx, user, workItemID, agent.ID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("ensuring the run's assistant item conversation: %w", err)
	}
	if err := s.closeIfAgentDeleted(ctx, row); err != nil {
		return uuid.Nil, err
	}
	return row.ID, nil
}

// StartRun sends t's text as one turn of conv, t.User's conversation on an
// item, on a fresh process, marked as the run's. It answers Send's keyed
// errors: assistant_turn_in_flight when the chat is busy,
// assistant_too_many_chats, assistant_runner_unreachable,
// assistant_skill_unknown and so on.
func (s *AssistantService) StartRun(ctx context.Context, conv uuid.UUID, t AssistantRunTurn) error {
	if err := s.gate(ctx, t.User); err != nil {
		return err
	}
	text, err := assistantTurnText(t.Text, false)
	if err != nil {
		return err
	}
	c, err := s.resolve(ctx, t.User, conv, false)
	if err != nil {
		return err
	}
	if c.item == nil {
		return errAssistantConversationNotFound // a run only ever runs in an item chat
	}
	run := &assistantRunMark{id: t.RunID, ref: model.AssistantRunRef{ID: t.RunID, ActionID: t.ActionID,
		From: t.From, To: t.To, FromName: t.FromName, ToName: t.ToName},
		rule: t.Rule, plain: t.SkillName == nil,
		item: assistant.RunItem{Namespace: c.item.Namespace, ProjectKey: c.item.ProjectKey, Number: c.item.Number}}
	turn, err := s.renderTurn(ctx, t.User, c, text, nil, nil, nil, run.plain)
	if err != nil {
		return err
	}
	if _, err := s.send(ctx, t.User, c, turn, run); err != nil {
		return err
	}
	return nil
}

// retireForRun makes a run's turn start a fresh process: it stops conv's live
// process, if any, and revokes the key the conversation holds. Call it holding
// conv's lock.
func (s *AssistantService) retireForRun(ctx context.Context, conv uuid.UUID, keyID *uuid.UUID) error {
	live, err := s.runner.Live(ctx)
	if err != nil {
		return runnerError("listing live conversations", err)
	}
	if isLive(live, conv) {
		if err := s.runner.Stop(ctx, conv); err != nil && !errors.Is(err, assistant.ErrNoConversation) {
			return runnerError("stopping assistant for a run", err)
		}
	}
	s.revoke(ctx, conv, keyID)
	return nil
}

// StopRun stops conv's process, even mid-turn. Its consumer then reads the
// exit and revokes the key. A stop mid-turn makes the runner end the turn with
// claude_crashed, so a run marked on the chat ends with that code through
// RunTurnEnded, unless its turn reported an error first; the timeout path
// (endOverdue) ends the run's row first, so that hook then leaves it.
func (s *AssistantService) StopRun(ctx context.Context, conv uuid.UUID) error {
	if s.runner == nil {
		return nil
	}
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	if err := s.runner.Stop(ctx, conv); err != nil && !errors.Is(err, assistant.ErrNoConversation) {
		return runnerError("stopping a run's assistant", err)
	}
	return nil
}

// StopIdleChat stops conv's process and revokes its key unless the chat is
// busy (a turn in flight, an approval pending, or a send under way), and
// reports whether it did.
func (s *AssistantService) StopIdleChat(ctx context.Context, conv uuid.UUID) bool {
	if s.runner == nil {
		return false
	}
	return s.stopIdle(ctx, conv)
}

// RunInFlight reports whether the runner lists conv in its current epoch, the
// one the conversation's progress is recorded in, with a turn in flight: a
// run's turn a restarted API can still follow.
func (s *AssistantService) RunInFlight(ctx context.Context, conv uuid.UUID) (bool, error) {
	if s.runner == nil {
		return false, nil
	}
	live, err := s.runner.Live(ctx)
	if err != nil {
		return false, fmt.Errorf("listing live assistant conversations: %w", err)
	}
	row, err := s.repo.GetConversation(ctx, conv)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("loading assistant conversation: %w", err)
	}
	if row.RunnerEpoch == nil || *row.RunnerEpoch != live.Epoch {
		return false, nil
	}
	for _, lc := range live.Conversations {
		if lc.ConversationID == conv {
			return lc.TurnInFlight, nil
		}
	}
	return false, nil
}

// HoldForRuns has catchUp refuse a chat whose process has a turn in flight, until
// RunsSettled: only the run service knows whether that turn is a run's, which no
// person's message may steer and whose approvals the unattended rule answers.
func (s *AssistantService) HoldForRuns() { s.setRunsUnsettled(true) }

// RunsSettled says that every run whose turn outlived a restart is marked
// (ReattachRun).
func (s *AssistantService) RunsSettled() { s.setRunsUnsettled(false) }

func (s *AssistantService) setRunsUnsettled(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runsUnsettled = on
}

// ReattachRun marks conv's current turn as runID's, for a run whose turn
// outlived an API restart. Call it before ResumeConsumers, which keeps the
// state's turn generation. rule is the unattended rule the run's approvals are
// judged by. Only the own_item rule reads the chat's item, and judges the run's
// approvals against it: when the item cannot be read the mark keeps no item,
// which the rule answers by refusing every write. Another run's mark already
// there is stale: that run ends with chat_stopped.
func (s *AssistantService) ReattachRun(ctx context.Context, conv, runID uuid.UUID, rule string) {
	var item assistant.RunItem
	if rule == assistant.UnattendedOwnItem {
		if ref, err := s.repo.GetItemRef(ctx, conv); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("run", runID.String()).Str("conversation", conv.String()).
				Msg("assistant runs: loading a reattached run's item; its writes are refused")
		} else {
			item = assistant.RunItem{Namespace: ref.Namespace, ProjectKey: ref.ProjectKey, Number: ref.Number}
		}
	}
	s.mu.Lock()
	st := s.state(conv)
	if st.run != nil && st.run.id == runID {
		st.run.turnGen = st.turnGen
		st.run.rule = rule
		st.run.item = item
		s.mu.Unlock()
		return
	}
	stale := takeRun(st)
	st.run = &assistantRunMark{id: runID, turnGen: st.turnGen, rule: rule, item: item}
	s.mu.Unlock()
	s.runChatStopped(conv, stale)
}
