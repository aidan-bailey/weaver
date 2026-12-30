package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/attention"
	"github.com/aidan-bailey/weaver/internal/model"
)

// Taking up the chats that an earlier API process left.
//
// This process knows nothing of such a chat until it has asked the runner, and
// what it would decide before then is wrong: a send would skip the events that were
// missed, a delivery would fail the messages of a process that runs. So whatever
// decides about a chat takes it up first (catchUp), the start of the API or a
// request that comes sooner.

const (
	// assistantResumeWait is the first pause before ResumeUntilReachable tries
	// again; each one doubles, up to assistantMaxResumeWait.
	assistantResumeWait    = 2 * time.Second
	assistantMaxResumeWait = 30 * time.Second
)

// ResumeUntilReachable runs ResumeConsumers until it works or ctx ends: the
// runner may start after the API.
func (s *AssistantService) ResumeUntilReachable(ctx context.Context) {
	for wait := s.resumeWait; ; wait = min(2*wait, assistantMaxResumeWait) {
		err := s.ResumeConsumers(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		log.Ctx(ctx).Warn().Err(err).Msg("resuming AI assistant conversations; trying again")
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// ResumeConsumers takes up each conversation whose process the runner still has
// from this conversation's epoch, fails the waiting messages of the others and
// revokes their stored keys. One that this process has begun to use is left as it
// is. Call it at API startup, and again after an error: a conversation that could
// not be taken up keeps its messages and its key until then.
func (s *AssistantService) ResumeConsumers(ctx context.Context) error {
	if !s.Configured() {
		return nil
	}
	if err := s.clearSent(ctx); err != nil {
		return err
	}
	live, err := s.runner.Live(ctx)
	if err != nil {
		return fmt.Errorf("listing live assistant conversations: %w", err)
	}
	var errs []error
	keep := map[uuid.UUID]bool{}
	for _, lc := range live.Conversations {
		if err := s.resume(ctx, lc.ConversationID); err != nil {
			errs = append(errs, fmt.Errorf("resuming assistant conversation %s: %w", lc.ConversationID, err))
			keep[lc.ConversationID] = true
		}
	}
	s.mu.Lock()
	for id, st := range s.states {
		if st.inUse() {
			keep[id] = true
		}
	}
	s.mu.Unlock()
	if err := s.repo.FailWaitingElsewhere(ctx, slices.Collect(maps.Keys(keep))); err != nil {
		errs = append(errs, fmt.Errorf("failing the waiting assistant messages elsewhere: %w", err))
	}
	for _, id := range s.hub.subscribed() {
		if !keep[id] {
			s.republishWaiting(ctx, id) // a tab may have loaded before they failed
		}
	}
	rows, err := s.repo.ListWithKeys(ctx)
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("listing assistant keys: %w", err))...)
	}
	for _, c := range rows {
		if !keep[c.ID] {
			s.retireLeft(ctx, c.ID, isLive(live, c.ID))
		}
	}
	return errors.Join(errs...)
}

// inUse is whether this process has taken the conversation up or sent to it. Call
// it holding AssistantService.mu; st may be nil.
func (st *assistantState) inUse() bool {
	return st != nil && (st.epoch != "" || st.turnGen > 0)
}

// clearSent deletes, once in this process's life, the waiting messages that an
// earlier one had stored in the transcript and not yet taken off the list: they
// would be shown twice, and could be sent again.
func (s *AssistantService) clearSent(ctx context.Context) error {
	if s.sentIsCleared() {
		return nil
	}
	convs, err := s.repo.ListSentWaiting(ctx)
	if err != nil {
		return fmt.Errorf("listing sent waiting assistant messages: %w", err)
	}
	for _, conv := range convs {
		if err := s.clearSentOf(ctx, conv); err != nil {
			return err
		}
	}
	s.mu.Lock()
	s.sentCleared = true
	s.mu.Unlock()
	return nil
}

func (s *AssistantService) sentIsCleared() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sentCleared
}

// clearSentOf is clearSent for one conversation. A send of this process has such a
// message too while it is under way, and it holds the conv lock.
func (s *AssistantService) clearSentOf(ctx context.Context, conv uuid.UUID) error {
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	return s.deleteSent(ctx, conv)
}

func (s *AssistantService) deleteSent(ctx context.Context, conv uuid.UUID) error {
	if err := s.repo.DeleteSentWaiting(ctx, conv); err != nil {
		return fmt.Errorf("deleting sent waiting assistant messages: %w", err)
	}
	return nil
}

// resume is catchUp for a caller without the conv lock.
func (s *AssistantService) resume(ctx context.Context, conv uuid.UUID) error {
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	return s.catchUp(ctx, conv)
}

// retireLeft revokes the key of a conversation that was not taken up, unless a
// send has begun to use it since, and stops the process it has if live: this API
// cannot follow it.
func (s *AssistantService) retireLeft(ctx context.Context, conv uuid.UUID, live bool) {
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	s.mu.Lock()
	used := s.states[conv].inUse()
	s.mu.Unlock()
	if used {
		return
	}
	if live {
		_ = s.runner.Stop(ctx, conv)
	}
	_ = s.revokeStored(ctx, conv) // it logs, and the worker's sweep tries again
}

// catchUp takes conv up if this process has not yet: it follows the process the
// runner has of it, or, with none, fails the messages that wait for one. On an
// error nothing is known of the chat, and nothing may be decided about it. Until the
// runs are settled (HoldForRuns), a turn in flight is errAssistantTurnInFlight, as it
// is to a send that the runner refuses. Call it holding the conv lock.
func (s *AssistantService) catchUp(ctx context.Context, conv uuid.UUID) error {
	s.mu.Lock()
	st := s.states[conv]
	known := st != nil && st.epoch != ""
	s.mu.Unlock()
	if known {
		return nil
	}
	c, err := s.repo.GetConversation(ctx, conv)
	if errors.Is(err, model.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("loading assistant conversation: %w", err)
	}
	if !s.sentIsCleared() {
		if err := s.deleteSent(ctx, conv); err != nil {
			return err
		}
	}
	if c.RunnerEpoch != nil && s.runner != nil {
		live, err := s.runner.Live(ctx)
		if err != nil {
			return runnerError("listing live conversations", err)
		}
		lc := liveConversation(live, conv)
		s.mu.Lock()
		unsettled := s.runsUnsettled
		s.mu.Unlock()
		if unsettled && lc != nil && lc.TurnInFlight {
			return errAssistantTurnInFlight
		}
		if lc != nil && live.Epoch == *c.RunnerEpoch {
			return s.attach(ctx, c, live.Epoch, lc)
		}
	}
	_, err = s.settleWaiting(ctx, conv, nil)
	return err
}

// attach follows c's process, lc on epoch, from the last event that was recorded.
func (s *AssistantService) attach(ctx context.Context, c *model.AssistantConversation, epoch string, lc *assistant.LiveConversation) error {
	if err := s.adoptProcess(ctx, c, epoch, lc); err != nil {
		return err
	}
	// What is still to be read decides about the rest, and the delivery asks again.
	if _, err := s.settleWaiting(ctx, c.ID, lc); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", c.ID.String()).Msg("settling the waiting assistant messages")
	}
	s.startConsumer(c.ID, false)
	s.startDeliver(c.ID)
	return nil
}

// adoptProcess is attach's change to the list and the state.
func (s *AssistantService) adoptProcess(ctx context.Context, c *model.AssistantConversation, epoch string, lc *assistant.LiveConversation) error {
	view := s.viewLock(c.ID)
	view.Lock()
	defer view.Unlock()
	rows, err := s.repo.ListWaiting(ctx, c.ID)
	if err != nil {
		return fmt.Errorf("listing waiting assistant messages: %w", err)
	}
	var opening *openingLine
	for _, l := range lc.Lines {
		line, err := uuid.Parse(l.ID)
		if err != nil || l.State == assistant.LineCancelled {
			continue
		}
		i := slices.IndexFunc(rows, func(m model.AssistantWaitingMessage) bool { return m.LineID != nil && *m.LineID == line })
		switch {
		case i < 0 && l.State == assistant.LineQueued:
			opening = &openingLine{line: line, announced: true} // a message of the transcript
		case i >= 0 && !isHanded(rows[i]):
			// The process has it, whatever the last API could tell. One that was
			// read stays until its event, or the delivery, takes it.
			if err := s.repo.SetWaitingState(ctx, rows[i].ID, model.AssistantWaitingHanded, &line); err != nil {
				return fmt.Errorf("handing over a waiting assistant message: %w", err)
			}
			rows[i].State = model.AssistantWaitingHanded
		}
	}
	s.mu.Lock()
	st := s.state(c.ID)
	st.user, st.epoch, st.lastSeq = c.UserID, epoch, c.LastSeq
	st.opening, st.recheck = opening, true
	// The process runs, so an exit among the events so far was an earlier one's.
	st.olderExits = lc.LastSeq
	// A free process is kept for the messages that wait: none sent now passes them.
	st.turnInFlight, st.procFree = lc.TurnInFlight || keepsTurn(rows), !lc.TurnInFlight
	if lc.LastSeq > c.LastSeq {
		// The end of a turn among the missed events must not end one sent meanwhile.
		st.turnInFlight, st.procFree = true, false
		st.unreadTo, st.unreadOver = lc.LastSeq, !lc.TurnInFlight
	}
	// The turn in flight is judged against the row's attention turn, with
	// its prompt and sender unknown: they were in the old process's memory.
	if lc.TurnInFlight && s.judge != nil && c.WorkItemID != nil && !c.Temporary {
		st.attnTurn, st.turnFrom, st.turnPrompt = c.AttentionTurn, attention.FromUnknown, ""
	}
	s.mu.Unlock()
	s.publishWaiting(ctx, c.ID) // for a tab that loaded before the chat was known
	return nil
}
