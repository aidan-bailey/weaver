package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/attention"
	"github.com/aidan-bailey/weaver/internal/model"
)

// The waiting messages: what a person sent to a chat while a turn ran, held
// here until Claude Code can read it. The list is a table
// (assistant_waiting_messages). Claude Code is given at most one line it has
// not started; when that line starts, its message becomes a transcript row.
//
// Every change to a chat's list is made under its view lock and ends in
// publishWaiting. Only deliver writes a line, holding the conv lock, and it lets
// go of the view lock for each call to the runner. The locks are taken in the
// order conv lock, view lock, AssistantService.mu.

const (
	// assistantMaxWaiting is how many waiting messages a chat holds, failed ones
	// included.
	assistantMaxWaiting = 20
	// assistantSteerTimeout bounds asking the runner whether it can steer, which
	// every load of a chat does.
	assistantSteerTimeout = 2 * time.Second
	// assistantDeliverRetry is when a delivery that could not be made is tried
	// again.
	assistantDeliverRetry = 5 * time.Second
)

var (
	errAssistantSendModeInvalid = model.NewKeyedError(model.ErrValidation, "assistant_send_mode_invalid",
		"mode must be next_step, now or when_finished", nil)
	errAssistantSteerUnavailable = model.NewKeyedError(model.ErrConflict, "assistant_steer_unavailable",
		"the assistant can't take a message while it works on this", nil)
	errAssistantWaitingFull = model.NewKeyedError(model.ErrConflict, "assistant_waiting_full",
		fmt.Sprintf("this chat already has %d waiting messages", assistantMaxWaiting),
		map[string]string{"max": fmt.Sprint(assistantMaxWaiting)})

	// errAssistantChatRestarted says the turn a message was to wait for went
	// with its chat's state (New chat, a close). It never leaves the service.
	errAssistantChatRestarted = errors.New("the assistant chat started over")
)

// AssistantWaitingView is a waiting message as the panel shows it. State is
// held (in this list only), handed (written to Claude Code, not yet read) or
// failed.
type AssistantWaitingView struct {
	ID    uuid.UUID                   `json:"id"`
	Text  string                      `json:"text"`
	Mode  string                      `json:"mode"`
	State string                      `json:"state"`
	Skill *model.AssistantSkillRef    `json:"skill,omitempty"`
	Tags  []model.AssistantStoredTag  `json:"tags,omitempty"`
	Picks []model.AssistantStoredPick `json:"picks,omitempty"`
}

// userContent decodes a stored user message's content, which this service
// wrote; what doesn't decode is empty.
func userContent(raw json.RawMessage) assistantUserContent {
	var c assistantUserContent
	_ = json.Unmarshal(raw, &c)
	return c
}

func waitingViews(rows []model.AssistantWaitingMessage) []AssistantWaitingView {
	out := make([]AssistantWaitingView, len(rows))
	for i, m := range rows {
		c := userContent(m.Content)
		out[i] = AssistantWaitingView{ID: m.ID, Text: c.Text, Mode: m.Mode, State: m.State, Skill: c.Skill, Tags: c.Tags, Picks: c.Picks}
	}
	return out
}

func isHanded(m model.AssistantWaitingMessage) bool { return m.State == model.AssistantWaitingHanded }

// nextWaiting picks the row that may go now, or -1: none while one is handed or
// an opening line has not started; else the first held row that is now or
// next_step with no approval waiting, or when_finished with the process free. A
// held row that kept its line id may have been written: it goes before all
// others, by its own mode's rule, so no second line is written behind it.
//
// An approval that a stopped turn asked for can arrive after the stop. It holds
// next steps back like any other, until it is answered or times out.
func nextWaiting(rows []model.AssistantWaitingMessage, free, approvalWaits, unstarted bool) int {
	if unstarted || slices.ContainsFunc(rows, isHanded) {
		return -1
	}
	may := func(m model.AssistantWaitingMessage) bool {
		if m.State != model.AssistantWaitingHeld {
			return false
		}
		if m.Mode == model.AssistantModeWhenFinished {
			return free
		}
		return !approvalWaits
	}
	doubt := slices.IndexFunc(rows, func(m model.AssistantWaitingMessage) bool {
		return m.State == model.AssistantWaitingHeld && m.LineID != nil
	})
	if doubt < 0 {
		return slices.IndexFunc(rows, may)
	}
	if may(rows[doubt]) {
		return doubt
	}
	return -1
}

// keepsTurn is whether a message is on its way to a free process, or goes there
// next: the turn then stays in flight, so the chat never reads idle in between.
func keepsTurn(rows []model.AssistantWaitingMessage) bool {
	return slices.ContainsFunc(rows, isHanded) || nextWaiting(rows, true, false, false) >= 0
}

// canSteer is whether conv takes a message while a turn runs: the runner knows
// how, and the turn is no run's. It asks the runner, so call it holding no view
// lock; a runner that doesn't answer in assistantSteerTimeout cannot.
func (s *AssistantService) canSteer(ctx context.Context, conv uuid.UUID) bool {
	ctx, cancel := context.WithTimeout(ctx, assistantSteerTimeout)
	defer cancel()
	live, err := s.runner.Live(ctx)
	if err != nil || !live.Steer {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.states[conv]
	return st == nil || st.run == nil
}

// busyState is conv's state while a turn is in flight, else nil.
func (s *AssistantService) busyState(conv uuid.UUID) *assistantState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.states[conv]; st != nil && st.turnInFlight {
		return st
	}
	return nil
}

// sendOrWait sends turn, sent with a mode, as a turn of its own when none is in
// flight, and else adds it to the waiting messages.
func (s *AssistantService) sendOrWait(ctx context.Context, info *model.AuthInfo, c *assistantConv, turn *renderedTurn, in AssistantSendInput) (*AssistantSendResult, error) {
	for {
		// Looked at without the conv lock first: a message that waits must not
		// wait for that too.
		st := s.busyState(c.id)
		if st == nil {
			var m *model.AssistantMessage
			var err error
			if m, st, err = s.sendIfIdle(ctx, info, c, turn); err != nil {
				return nil, err
			}
			if st == nil {
				return &AssistantSendResult{Message: m}, nil
			}
		}
		w, err := s.addWaiting(ctx, c, turn, in, st)
		if errors.Is(err, errAssistantChatRestarted) {
			continue
		}
		if err != nil {
			return nil, err
		}
		return &AssistantSendResult{Waiting: w}, nil
	}
}

// sendIfIdle sends turn, or returns the chat's state when another send has
// claimed the chat first.
func (s *AssistantService) sendIfIdle(ctx context.Context, info *model.AuthInfo, c *assistantConv, turn *renderedTurn) (*model.AssistantMessage, *assistantState, error) {
	lock := s.convLock(c.id)
	lock.Lock()
	defer lock.Unlock()
	if st := s.busyState(c.id); st != nil {
		return nil, st, nil
	}
	m, err := s.sendLocked(ctx, info, c, turn, nil)
	return m, nil, err
}

// addWaiting adds turn to c's waiting messages, a now message first, and starts
// a delivery. st is the state of the turn it waits for: with another in its
// place the chat has started over, and the answer is errAssistantChatRestarted.
// The turn may have ended since, which the delivery sees. The view it returns
// says handed for a message that goes at once, though the delivery may not have
// written it yet.
func (s *AssistantService) addWaiting(ctx context.Context, c *assistantConv, turn *renderedTurn, in AssistantSendInput, st *assistantState) (*AssistantWaitingView, error) {
	if !s.canSteer(ctx, c.id) {
		return nil, errAssistantSteerUnavailable
	}
	view := s.viewLock(c.id)
	view.Lock()
	defer view.Unlock()
	s.mu.Lock()
	restarted := s.states[c.id] != st
	s.mu.Unlock()
	if restarted {
		return nil, errAssistantChatRestarted
	}
	rows, err := s.repo.ListWaiting(ctx, c.id)
	if err != nil {
		return nil, fmt.Errorf("listing waiting assistant messages: %w", err)
	}
	if len(rows) >= assistantMaxWaiting {
		return nil, errAssistantWaitingFull
	}
	m := model.AssistantWaitingMessage{ConversationID: c.id, UserID: c.user, Mode: in.Mode, State: model.AssistantWaitingHeld,
		Content: mustJSON(turn.content), Line: turn.line, Request: mustJSON(in)}
	first := in.Mode == model.AssistantModeNow
	if err := s.repo.AddWaiting(ctx, &m, first); err != nil {
		return nil, fmt.Errorf("adding a waiting assistant message: %w", err)
	}
	// Accepted: the browser going away changes nothing from here on.
	s.publishWaiting(context.WithoutCancel(ctx), c.id)

	at := len(rows)
	if first {
		at = 0
	}
	rows = slices.Insert(rows, at, m)
	s.mu.Lock()
	if nextWaiting(rows, st.procFree, len(st.pending) > 0, st.opening != nil) == at {
		m.State = model.AssistantWaitingHanded
	}
	s.mu.Unlock()
	s.startDeliver(c.id)
	v := waitingViews([]model.AssistantWaitingMessage{m})[0]
	return &v, nil
}

// publishWaiting tells every tab of conv its whole list of waiting messages,
// and whether the chat is busy. A turn that was kept in flight for a waiting
// message ends here when none is left to go, whatever took it from the list.
// Call it holding conv's view lock, after the change.
func (s *AssistantService) publishWaiting(ctx context.Context, conv uuid.UUID) {
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("listing waiting assistant messages")
		return
	}
	busy := false
	var judge *attentionJob
	s.mu.Lock()
	if st := s.states[conv]; st != nil {
		if st.keptFor(rows) {
			// No run to end: its end was told when the turn was kept.
			_, judge = s.freeProcess(conv, st)
		}
		busy = st.turnInFlight
	}
	s.mu.Unlock()
	if judge != nil {
		go s.judgeTurn(s.bg, *judge)
	}
	s.hub.publish(conv, assistant.Event{Type: assistant.EventWaiting, At: s.now().UTC(), Waiting: mustJSON(waitingViews(rows)), Busy: busy})
}

// keptFor is whether the turn is in flight only for a waiting message that is
// no longer in rows. Call it holding AssistantService.mu.
func (st *assistantState) keptFor(rows []model.AssistantWaitingMessage) bool {
	return st.turnInFlight && st.procFree && !keepsTurn(rows)
}

// waitingStep is what a runner event means for the waiting messages.
type waitingStep struct {
	// taken is the transcript row of the message whose line the event started.
	taken *model.AssistantMessage
	// changed says the list has changed, and is to be published.
	changed bool
	// keeps says a message goes to the process the event frees.
	keeps bool
	// next says another message may go now.
	next bool
}

// stepWaiting applies ev to conv's waiting messages. opening says ev is about
// the line a plain send opened its turn with, and procFree is the state's
// before ev. Call it holding conv's view lock and not s.mu.
func (s *AssistantService) stepWaiting(ctx context.Context, conv uuid.UUID, ev assistant.Event, opening, procFree bool) waitingStep {
	var step waitingStep
	var err error
	switch ev.Type {
	case assistant.EventLine:
		step.next = ev.State == assistant.LineStarted || ev.State == assistant.LineCancelled
		line, perr := uuid.Parse(ev.LineID)
		if opening || perr != nil {
			break
		}
		switch ev.State {
		case assistant.LineStarted:
			step.taken, err = s.repo.TakeWaiting(ctx, conv, line)
			step.changed = step.taken != nil
		case assistant.LineCancelled:
			step.changed, err = s.failLine(ctx, conv, line)
		}
	case assistant.EventApprovalResolved:
		step.next = true
	case assistant.EventTurnDone, assistant.EventIdle:
		if ev.Type == assistant.EventTurnDone && ev.Busy {
			step.next = true
			break
		}
		var rows []model.AssistantWaitingMessage
		rows, err = s.repo.ListWaiting(ctx, conv)
		step.keeps = keepsTurn(rows)
		step.next = step.keeps || err != nil // deliver tries a failed read again
	case assistant.EventProcessExited:
		// A process ends its turn before it exits. One that exits while the
		// state has a turn running is the process before this turn's, and what
		// waits is not for it.
		if procFree {
			step.changed, err = s.repo.FailWaiting(ctx, conv, uuid.Nil)
		}
	}
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Str("event", string(ev.Type)).
			Msg("following the waiting assistant messages")
	}
	return step
}

// failLine fails the message written as line, if conv has one, and reports
// whether it did. Call it holding conv's view lock.
func (s *AssistantService) failLine(ctx context.Context, conv, line uuid.UUID) (bool, error) {
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		return false, fmt.Errorf("listing waiting assistant messages: %w", err)
	}
	i := slices.IndexFunc(rows, func(m model.AssistantWaitingMessage) bool { return m.LineID != nil && *m.LineID == line })
	if i < 0 {
		return false, nil
	}
	if err := s.repo.SetWaitingState(ctx, rows[i].ID, model.AssistantWaitingFailed, nil); err != nil {
		return false, fmt.Errorf("failing a waiting assistant message: %w", err)
	}
	return true, nil
}

// failWaiting fails every message of conv that has not been read, for a process
// that is gone. Call it holding the conv lock and not the view lock.
func (s *AssistantService) failWaiting(ctx context.Context, conv uuid.UUID) {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	failed, err := s.repo.FailWaiting(ctx, conv, uuid.Nil)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("failing the waiting assistant messages")
		s.deliverLater(conv)
		return
	}
	if failed {
		s.publishWaiting(ctx, conv)
	}
}

// startDeliver runs deliver in the background.
func (s *AssistantService) startDeliver(conv uuid.UUID) {
	s.delivering.Add(1)
	go func() {
		defer s.delivering.Done()
		s.deliver(s.bg, conv)
	}()
}

// deliverLater runs deliver again in assistantDeliverRetry, once however often
// it is asked before then.
func (s *AssistantService) deliverLater(conv uuid.UUID) {
	s.mu.Lock()
	st := s.state(conv)
	armed := st.retryArmed
	st.retryArmed = true
	s.mu.Unlock()
	if armed {
		return
	}
	s.afterFunc(assistantDeliverRetry, func() {
		s.mu.Lock()
		if st := s.states[conv]; st != nil {
			st.retryArmed = false
		}
		s.mu.Unlock()
		s.deliver(s.bg, conv)
	})
}

// deliver hands conv's next waiting message to Claude Code, if one may go now:
// at most one, since the next goes when this one's line has started. Start it
// after anything that may let a message go. It takes the conv lock.
func (s *AssistantService) deliver(ctx context.Context, conv uuid.UUID) {
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	if ctx.Err() != nil || !s.knowsProcess(ctx, conv) {
		return
	}
	m := s.handNext(ctx, conv)
	if m == nil {
		return
	}
	_, err := s.runner.SendTurn(ctx, conv, assistant.TurnRequest{Text: m.Line, LineID: m.LineID.String(), Steer: true})
	if err != nil {
		s.writeFailed(ctx, conv, m, err)
		return
	}
	if err := s.repo.Touch(ctx, conv); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("touching assistant conversation")
	}
}

// knowsProcess makes sure of what conv's process does before a message is
// handed to it, and reports whether one may be. With a turn in flight the
// events tell. With none a send may just have failed, and the runner may be
// busy all the same, so the runner is asked; a chat whose process is gone, or
// is not followed, fails its messages. Call it holding the conv lock.
func (s *AssistantService) knowsProcess(ctx context.Context, conv uuid.UUID) bool {
	if s.busyState(conv) != nil {
		return true
	}
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("listing waiting assistant messages")
		s.deliverLater(conv)
		return false
	}
	if !slices.ContainsFunc(rows, func(m model.AssistantWaitingMessage) bool { return m.State != model.AssistantWaitingFailed }) {
		return false
	}
	live, err := s.runner.Live(ctx)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conv.String()).Msg("asking the runner before a waiting message goes")
		s.deliverLater(conv)
		return false
	}
	lc := liveConversation(live, conv)
	s.mu.Lock()
	st := s.states[conv]
	followed := lc != nil && st != nil && st.consumer != nil && st.epoch == live.Epoch
	// Events handled since the runner answered know better than the answer.
	if followed && st.lastSeq <= lc.LastSeq {
		st.procFree = !lc.TurnInFlight
	}
	s.mu.Unlock()
	if !followed {
		s.failWaiting(ctx, conv)
	}
	return followed
}

// handNext marks conv's next waiting message as handed, under the line id it is
// to be written as, puts the turn in flight and returns the message; nil when
// none may go. To a free process it starts a busy stretch, as a send does. Call
// it holding the conv lock.
func (s *AssistantService) handNext(ctx context.Context, conv uuid.UUID) *model.AssistantWaitingMessage {
	m, st, gen := s.markHanded(ctx, conv)
	if m == nil || gen == 0 {
		return m
	}
	row, err := s.repo.GetConversation(ctx, conv)
	if err != nil {
		// Only the judgement needs it: the stretch goes unjudged.
		log.Ctx(ctx).Error().Err(err).Msg("loading assistant conversation")
		return m
	}
	s.startJudgedTurn(ctx, row, st, gen)
	return m
}

// markHanded is handNext's change to the list and the state, under the view
// lock. gen is the generation of the stretch it started, 0 for none.
func (s *AssistantService) markHanded(ctx context.Context, conv uuid.UUID) (m *model.AssistantWaitingMessage, st *assistantState, gen int) {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("listing waiting assistant messages")
		s.deliverLater(conv)
		return nil, nil, 0
	}
	next, kept := -1, false
	s.mu.Lock()
	if st = s.states[conv]; st != nil && st.run == nil {
		next = nextWaiting(rows, st.procFree, len(st.pending) > 0, st.opening != nil)
		kept = st.keptFor(rows)
	}
	s.mu.Unlock()
	if next < 0 {
		if kept {
			s.publishWaiting(ctx, conv)
		}
		return nil, nil, 0
	}
	m = &rows[next]
	if m.LineID == nil { // else its last write may have arrived: the same line again is no second one
		line := uuid.New()
		m.LineID = &line
	}
	if err := s.repo.SetWaitingState(ctx, m.ID, model.AssistantWaitingHanded, m.LineID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("handing over a waiting assistant message")
		s.deliverLater(conv)
		return nil, nil, 0
	}
	s.mu.Lock()
	st.turnInFlight = true
	if st.procFree {
		gen = st.beginStretch(attention.FromPerson, userContent(m.Content).prompt())
	}
	s.mu.Unlock()
	s.publishWaiting(ctx, conv)
	return m, st, gen
}

// writeFailed decides what becomes of m, whose write answered err: on doubt it
// is never written a second time under another line id. The process may have
// read or lost m meanwhile, and then its row is left alone. Call it holding the
// conv lock.
func (s *AssistantService) writeFailed(ctx context.Context, conv uuid.UUID, m *model.AssistantWaitingMessage, err error) {
	if ctx.Err() != nil {
		return // the API stops: the row stays handed for the next start to sort out
	}
	log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conv.String()).Msg("handing a waiting message to the assistant runner")
	if errors.Is(err, assistant.ErrNoConversation) {
		s.failWaiting(ctx, conv)
		return
	}
	var keep *uuid.UUID // the line id the row keeps
	live, lerr := s.runner.Live(ctx)
	if lerr != nil {
		keep = m.LineID
	} else {
		lc := liveConversation(live, conv)
		if lc == nil {
			s.failWaiting(ctx, conv)
			return
		}
		if slices.ContainsFunc(lc.Lines, func(l assistant.LiveLine) bool { return l.ID == m.LineID.String() }) {
			return // it arrived: its events follow
		}
	}
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err == nil {
		if !slices.ContainsFunc(rows, func(r model.AssistantWaitingMessage) bool {
			return r.ID == m.ID && isHanded(r) && r.LineID != nil && *r.LineID == *m.LineID
		}) {
			return
		}
		err = s.repo.SetWaitingState(ctx, m.ID, model.AssistantWaitingHeld, keep)
	}
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("taking back a waiting assistant message")
		return
	}
	s.publishWaiting(ctx, conv)
	s.deliverLater(conv)
}

// liveConversation is conv's entry in l, nil when it has no process.
func liveConversation(l assistant.LiveList, conv uuid.UUID) *assistant.LiveConversation {
	for i := range l.Conversations {
		if l.Conversations[i].ConversationID == conv {
			return &l.Conversations[i]
		}
	}
	return nil
}
