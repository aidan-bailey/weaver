package service

import (
	"cmp"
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
// publishWaiting. Only two write a line, both holding the conv lock: deliverLocked,
// to a chat's process, and sendLocked, for a message that is sent again as a turn of
// its own (storeTurn). Each lets go of the view lock for a call to the runner. The
// locks are taken in the order conv lock, view lock, AssistantService.mu.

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
	// assistantAcceptTimeout bounds storing a waiting message, which goes on when
	// the send's own ctx has ended.
	assistantAcceptTimeout = 5 * time.Second
	// assistantLiveAsks is how often a delivery asks the runner what a process
	// does while events keep overtaking the answer.
	assistantLiveAsks = 3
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
	// errAssistantAnswerOutdated never leaves the service either.
	errAssistantAnswerOutdated = errors.New("the assistant runner's answers were older than its events")
)

// AssistantWaitingView is a waiting message as the panel shows it. State is
// held (in this list only, so it can be cancelled), handed (written to Claude
// Code, not yet read) or failed. A held message whose last write may have arrived
// reads handed: it can't be cancelled.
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
		state := m.State
		if state == model.AssistantWaitingHeld && m.LineID != nil {
			state = model.AssistantWaitingHanded
		}
		out[i] = AssistantWaitingView{ID: m.ID, Text: c.Text, Mode: m.Mode, State: state, Skill: c.Skill, Tags: c.Tags, Picks: c.Picks}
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

// checkSteer is nil when conv takes a message while a turn runs. It answers
// errAssistantSteerUnavailable when the runner is too old to know how or the turn
// is a run's, and the runner's error when that doesn't answer in
// assistantSteerTimeout. It asks the runner, so call it holding no view lock.
func (s *AssistantService) checkSteer(ctx context.Context, conv uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, assistantSteerTimeout)
	defer cancel()
	live, err := s.runner.Live(ctx)
	if err != nil {
		return runnerError("asking whether the assistant runner takes a message mid-turn", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.states[conv]; !live.Steer || st != nil && st.run != nil {
		return errAssistantSteerUnavailable
	}
	return nil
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
// flight, and else adds it to the waiting messages. A now message also stops the
// running turn, and is a turn of its own when that ended the process.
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
		w, claimed, err := s.addWaiting(ctx, c, turn, in, st)
		if errors.Is(err, errAssistantChatRestarted) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if claimed {
			if m := s.goNow(ctx, info, c, st, w.ID); m != nil {
				return &AssistantSendResult{Message: m}, nil
			}
			w = s.waitingAnswer(ctx, c.id, w)
		}
		return &AssistantSendResult{Waiting: w}, nil
	}
}

// sendIfIdle sends turn, or returns the chat's state when another send has
// claimed the chat first. A message left in doubt is followed before that is
// looked at, since its turn may be the one that runs: turn waits for it then.
func (s *AssistantService) sendIfIdle(ctx context.Context, info *model.AuthInfo, c *assistantConv, turn *renderedTurn) (*model.AssistantMessage, *assistantState, error) {
	lock := s.convLock(c.id)
	lock.Lock()
	defer lock.Unlock()
	if err := s.catchUp(ctx, c.id); err != nil {
		return nil, nil, err
	}
	if err := s.followDoubt(ctx, c.id, false); err != nil {
		return nil, nil, err
	}
	if st := s.busyState(c.id); st != nil {
		return nil, st, nil
	}
	m, err := s.sendLocked(ctx, info, c, turn, nil)
	return m, nil, err
}

// waitingAnswer is conv's waiting message w as it is now, for the answer to its
// send. One that has left the list was read, or cancelled, and reads handed.
func (s *AssistantService) waitingAnswer(ctx context.Context, conv uuid.UUID, w *AssistantWaitingView) *AssistantWaitingView {
	row, err := s.waitingRow(context.WithoutCancel(ctx), conv, w.ID)
	switch {
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("reading a waiting assistant message")
	case row == nil:
		w.State = model.AssistantWaitingHanded
	default:
		return &waitingViews([]model.AssistantWaitingMessage{*row})[0]
	}
	return w
}

// addWaiting adds turn to c's waiting messages, a now message first, and starts
// a delivery, unless claimed is true: then the caller must stop the turn for the
// message, with goNow. A turn that is a failed message sent again puts that one
// back, last, with its id and its line id. st is the state of the turn it waits
// for: with another in its place the chat has started over, and the answer is
// errAssistantChatRestarted. The turn may have ended since, which the delivery
// sees. The view it returns says handed for a message that goes at once, though
// the delivery may not have written it yet.
func (s *AssistantService) addWaiting(ctx context.Context, c *assistantConv, turn *renderedTurn, in AssistantSendInput, st *assistantState) (v *AssistantWaitingView, claimed bool, err error) {
	if err := s.checkSteer(ctx, c.id); err != nil {
		return nil, false, err
	}
	view := s.viewLock(c.id)
	view.Lock()
	defer view.Unlock()
	s.mu.Lock()
	restarted := s.states[c.id] != st
	s.mu.Unlock()
	if restarted {
		return nil, false, errAssistantChatRestarted
	}
	rows, err := s.listedWaiting(ctx, c.id)
	if err != nil {
		return nil, false, err
	}
	if turn.waiting != uuid.Nil {
		i := slices.IndexFunc(rows, func(m model.AssistantWaitingMessage) bool { return m.ID == turn.waiting })
		if i < 0 {
			return nil, false, errAssistantMessageNotWaiting
		}
		rows = slices.Delete(rows, i, i+1)
	}
	if len(rows) >= assistantMaxWaiting {
		return nil, false, errAssistantWaitingFull
	}
	m := model.AssistantWaitingMessage{ID: turn.waiting, ConversationID: c.id, UserID: c.user, Mode: in.Mode, State: model.AssistantWaitingHeld,
		Content: mustJSON(turn.content), Line: turn.line, Request: mustJSON(in)}
	first := in.Mode == model.AssistantModeNow
	// From here on the browser going away changes nothing: a message that is
	// stored is always announced and delivered.
	ctx = context.WithoutCancel(ctx)
	storeCtx, cancel := context.WithTimeout(ctx, assistantAcceptTimeout)
	defer cancel()
	stored := true
	if turn.waiting != uuid.Nil {
		stored, err = s.repo.RequeueWaiting(storeCtx, &m, first)
	} else {
		err = s.repo.AddWaiting(storeCtx, &m, first)
	}
	ctx, cancel = context.WithTimeout(ctx, assistantAcceptTimeout) // that one may have taken all its time
	defer cancel()
	if err != nil {
		// The message may be on the list all the same: then it goes by itself.
		s.publishWaiting(ctx, c.id)
		s.deliverLater(c.id)
		return nil, false, fmt.Errorf("storing a waiting assistant message: %w", err)
	}
	if !stored {
		return nil, false, errAssistantMessageNotWaiting
	}
	s.mu.Lock()
	if !st.turnInFlight {
		// The turn ended meanwhile: keep it for m, as its end would have, so no
		// tab reads the chat as idle before m goes.
		st.turnInFlight, st.procFree = true, true
	}
	claimed = first && st.claimNow(m.ID)
	s.mu.Unlock()
	s.publishWaiting(ctx, c.id)

	at := len(rows)
	if first {
		at = 0
	}
	rows = slices.Insert(rows, at, m)
	s.mu.Lock()
	if !st.interrupting() && nextWaiting(rows, st.procFree, len(st.pending) > 0, st.opening != nil) == at {
		m.State = model.AssistantWaitingHanded
	}
	s.mu.Unlock()
	if !claimed {
		s.startDeliver(c.id)
	}
	return &waitingViews([]model.AssistantWaitingMessage{m})[0], claimed, nil
}

// publishWaiting tells every tab of conv its whole list of waiting messages,
// and whether the chat is busy. A turn that was kept in flight for a waiting
// message ends here when none is left to go, whatever took it from the list. A
// failed read is tried again by a later delivery.
// Call it holding conv's view lock, after the change.
func (s *AssistantService) publishWaiting(ctx context.Context, conv uuid.UUID) {
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("listing waiting assistant messages")
		s.deliverLater(conv)
		return
	}
	for _, m := range rows {
		s.mu.Lock()
		sent := s.unlisted[m.ID].sent
		s.mu.Unlock()
		if sent {
			s.dropWaiting(ctx, conv, m.ID) // its delete failed before
		}
	}
	rows = s.withoutUnlisted(rows)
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
	// takenID is the id that message had on the list.
	takenID uuid.UUID
	// changed says the list has changed, and is to be published.
	changed bool
	// keeps says a message goes to the process the event frees, or may.
	keeps bool
	// next says another message may go now, or that recheck is set.
	next bool
	// recheck says a query failed, so the next delivery must ask the runner what
	// became of the messages: no later event may tell.
	recheck bool
}

// mayDeliver is whether stepWaiting, given ev and ends, can say next. handle asks
// before it applies ev, so keep it in step with stepWaiting's cases.
func mayDeliver(ev assistant.Event, ends bool) bool {
	switch ev.Type {
	case assistant.EventLine, assistant.EventApprovalResolved, assistant.EventTurnDone, assistant.EventIdle:
		return true
	}
	return ends
}

// stepWaiting applies ev to conv's waiting messages. opening says ev is about
// the line a plain send opened its turn with, and ends that it is the last one the
// turn in flight was waiting for (awaitLine), whatever its type. A process's exit is
// processGone's to follow. Call it holding conv's view lock and not s.mu.
func (s *AssistantService) stepWaiting(ctx context.Context, conv uuid.UUID, ev assistant.Event, opening, ends bool) waitingStep {
	var step waitingStep
	var err error
	freed := func() {
		rows, lerr := s.repo.ListWaiting(ctx, conv)
		step.keeps = lerr != nil || keepsTurn(rows)
		step.next = step.next || step.keeps
		err = cmp.Or(err, lerr)
	}
	switch ev.Type {
	case assistant.EventLine:
		step.next = ev.State == assistant.LineStarted || ev.State == assistant.LineCancelled
		line, perr := uuid.Parse(ev.LineID)
		if opening || perr != nil || s.lineUnlisted(line) {
			break
		}
		switch ev.State {
		case assistant.LineStarted:
			step.taken, step.takenID, err = s.repo.TakeWaiting(ctx, conv, line)
			step.changed = step.taken != nil
		case assistant.LineCancelled:
			step.changed, err = s.dropLine(ctx, conv, line)
		}
	case assistant.EventApprovalResolved:
		step.next = true
	case assistant.EventTurnDone, assistant.EventIdle:
		if ev.Type == assistant.EventTurnDone && ev.Busy {
			step.next = true
			break
		}
		freed()
	}
	if ends && ev.Type != assistant.EventIdle {
		freed()
		step.changed = true // ev doesn't say that the chat is free
	}
	if err != nil {
		step.next, step.recheck = true, true
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Str("event", string(ev.Type)).
			Msg("following the waiting assistant messages")
	}
	return step
}

// dropLine settles the message written as line, if conv has one, which Claude Code
// dropped unread, and reports whether it did. Call it holding conv's view lock.
func (s *AssistantService) dropLine(ctx context.Context, conv, line uuid.UUID) (bool, error) {
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		return false, fmt.Errorf("listing waiting assistant messages: %w", err)
	}
	rows = s.withoutUnlisted(rows)
	i := slices.IndexFunc(rows, func(m model.AssistantWaitingMessage) bool { return m.LineID != nil && *m.LineID == line })
	if i < 0 {
		return false, nil
	}
	if err := s.settleDropped(ctx, rows[i]); err != nil {
		return false, err
	}
	return true, nil
}

// settleDropped moves m, whose line Claude Code dropped unread: it is held again,
// in its place, when a now's interrupt dropped the line, and else fails. Its line
// id goes either way, since the process that dropped a line ignores its id from then
// on (one that resumes the session runs it). Nothing else takes a line id from a
// message. Call it holding the view lock.
func (s *AssistantService) settleDropped(ctx context.Context, m model.AssistantWaitingMessage) error {
	state := model.AssistantWaitingFailed
	s.mu.Lock()
	if st := s.states[m.ConversationID]; st != nil && m.State != state && *m.LineID == st.takingBack {
		state = model.AssistantWaitingHeld
	}
	s.mu.Unlock()
	if err := s.repo.SetWaitingState(ctx, m.ID, state, nil); err != nil {
		return fmt.Errorf("taking a dropped waiting assistant message back: %w", err)
	}
	return nil
}

// nowOf is the waiting message a now's interrupt of conv is out for, uuid.Nil for
// none: the now decides what becomes of it when its process ends.
func (s *AssistantService) nowOf(conv uuid.UUID) uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.states[conv]; st != nil {
		return st.nowID
	}
	return uuid.Nil
}

// settleWaiting decides what became of conv's written messages from lc, what the
// runner says of the chat now, for when the events that tell it can have been
// missed. lc is nil when the process is gone or is not followed: every message
// that was not read fails, but the one a now's interrupt is out for, and keeps its
// line id, by which a Retry asks whether it was. Otherwise a
// line the runner doesn't know has not arrived, and its message is held again,
// under the same line id: it may still arrive, and the runner writes one line
// once; a cancelled one is settled as its event does (settleDropped); one that was
// read is taken into the transcript, as its event does, once the state has
// handled every event the runner had at lc. Until then coming is true and the
// message stays, as one still queued does, for the events to bring.
//
// Call it holding the conv lock, so no write is under way, and not the view
// lock. An error is for the caller to try again (deliverLater).
func (s *AssistantService) settleWaiting(ctx context.Context, conv uuid.UUID, lc *assistant.LiveConversation) (coming bool, err error) {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	changed := false
	defer func() {
		if changed {
			s.publishWaiting(ctx, conv)
		}
	}()
	if lc == nil {
		if changed, err = s.repo.FailWaiting(ctx, conv, s.nowOf(conv)); err != nil {
			return false, fmt.Errorf("failing the waiting assistant messages: %w", err)
		}
		return false, nil
	}
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		return false, fmt.Errorf("listing waiting assistant messages: %w", err)
	}
	rows = s.withoutUnlisted(rows)
	s.mu.Lock()
	st := s.states[conv]
	handled := st != nil && st.lastSeq >= lc.LastSeq
	s.mu.Unlock()
	for _, m := range rows {
		if m.LineID == nil {
			continue
		}
		switch lineState(lc, m.LineID.String()) {
		case "":
			if !isHanded(m) {
				continue
			}
			err = s.repo.SetWaitingState(ctx, m.ID, model.AssistantWaitingHeld, m.LineID)
			changed = changed || err == nil
		case assistant.LineCancelled:
			err = s.settleDropped(ctx, m)
			changed = changed || err == nil
		case assistant.LineStarted, assistant.LineEnded:
			if !handled {
				coming = true
				continue
			}
			var taken *model.AssistantMessage
			if taken, _, err = s.repo.TakeWaiting(ctx, conv, *m.LineID); taken != nil {
				s.mu.Lock()
				st.readMessage(taken)
				s.mu.Unlock()
				s.publishUserMessage(conv, taken, m.ID)
				changed = true
			}
		}
		if err != nil {
			return coming, fmt.Errorf("settling a waiting assistant message: %w", err)
		}
	}
	return coming, nil
}

// lineState is what lc says of a line, "" when it doesn't list it.
func lineState(lc *assistant.LiveConversation, line string) string {
	for _, l := range lc.Lines {
		if l.ID == line {
			return l.State
		}
	}
	return ""
}

// readMessage makes m, a waiting message Claude Code has read, part of the busy
// stretch, whose judgement is told the last one. Call it holding
// AssistantService.mu.
func (st *assistantState) readMessage(m *model.AssistantMessage) {
	st.turnFrom, st.turnPrompt = attention.FromPerson, userContent(m.Content).prompt()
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
// it is asked before then, and has the next delivery ask the runner. Call it
// after any failure that can leave a message unmoved. A message left in doubt is
// followed first.
func (s *AssistantService) deliverLater(conv uuid.UUID) {
	s.mu.Lock()
	st := s.state(conv)
	armed := st.retryArmed
	st.retryArmed, st.recheck = true, true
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
		lock := s.convLock(conv)
		lock.Lock()
		defer lock.Unlock()
		if s.bg.Err() != nil {
			return
		}
		if err := s.followDoubt(s.bg, conv, true); err != nil {
			log.Ctx(s.bg).Warn().Err(err).Str("conversation_id", conv.String()).Msg("following a waiting assistant message in doubt")
		}
		s.deliverLocked(s.bg, conv)
	})
}

// deliver hands conv's next waiting message to Claude Code, if one may go now:
// at most one, since the next goes when this one's line has started. Start it
// after anything that may let a message go. It takes the conv lock.
func (s *AssistantService) deliver(ctx context.Context, conv uuid.UUID) {
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	s.deliverLocked(ctx, conv)
}

// deliverLocked is deliver for a caller that holds the conv lock.
func (s *AssistantService) deliverLocked(ctx context.Context, conv uuid.UUID) {
	if ctx.Err() != nil {
		return
	}
	if err := s.catchUp(ctx, conv); err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conv.String()).Msg("taking up an assistant conversation before a waiting message goes")
		s.deliverLater(conv)
		return
	}
	if !s.knowsProcess(ctx, conv) {
		return
	}
	m := s.handNext(ctx, conv)
	if m == nil {
		return
	}
	acc, err := s.runner.SendTurn(ctx, conv, assistant.TurnRequest{Text: m.Line, LineID: m.LineID.String(), Steer: true})
	if err != nil {
		s.writeFailed(ctx, conv, m, err)
		return
	}
	if acc.State != "" {
		s.settleKnown(ctx, conv, m, acc)
	}
	if err := s.repo.Touch(ctx, conv); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("touching assistant conversation")
	}
}

// settleKnown settles m, whose write the runner answered with a: it was given the
// line before, perhaps to an earlier process, and hasn't written it again. Call it
// holding the conv lock.
func (s *AssistantService) settleKnown(ctx context.Context, conv uuid.UUID, m *model.AssistantWaitingMessage, a assistant.TurnAccepted) {
	coming, err := s.settleWaiting(ctx, conv, &assistant.LiveConversation{ConversationID: conv, LastSeq: a.LastSeq,
		Lines: []assistant.LiveLine{{ID: m.LineID.String(), State: a.State}}})
	switch {
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("settling the waiting assistant messages")
		s.deliverLater(conv)
	case coming:
		s.deliverLater(conv) // the event may be one whose handling failed
	case lineIsOver(a.State):
		s.startDeliver(conv) // the next can go
	}
}

// knowsProcess makes sure of what conv's process does before a message is
// handed to it, and reports whether one may be. While a turn runs the events
// tell. The runner is asked when none does (a send may just have failed, with
// the runner busy all the same), when the turn is only kept for a waiting
// message, and after a failure, which can have left a message nothing else
// would move. A kept turn with no message left to go ends here. Call it holding
// the conv lock.
func (s *AssistantService) knowsProcess(ctx context.Context, conv uuid.UUID) bool {
	var running, kept, recheck bool
	s.mu.Lock()
	if st := s.states[conv]; st != nil {
		running, kept = st.turnInFlight && !st.procFree, st.turnInFlight && st.procFree
		// Cleared before the runner is asked: a failure from here on sets it again.
		recheck, st.recheck = st.recheck, false
	}
	s.mu.Unlock()
	if running && !recheck {
		return true
	}
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("listing waiting assistant messages")
		s.deliverLater(conv)
		return false
	}
	if !keepsTurn(rows) {
		if kept || recheck {
			s.republishWaiting(ctx, conv)
		}
		return false
	}
	lc, followed, err := s.askProcess(ctx, conv, running)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conv.String()).Msg("asking the runner before a waiting message goes")
		s.deliverLater(conv)
		return false
	}
	if lc == nil && followed {
		// Its last events are on their way and may still tell that a message
		// was read, however long they take. The consumer fails what they leave.
		if recheck {
			s.republishWaiting(ctx, conv)
		}
		return false
	}
	coming, err := s.settleWaiting(ctx, conv, lc)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("settling the waiting assistant messages")
	}
	if err != nil || coming && recheck { // the event may be one whose handling failed
		s.deliverLater(conv)
		return false
	}
	if recheck {
		s.republishWaiting(ctx, conv) // the failure can have been the last publish
	}
	return lc != nil
}

// askProcess is followedProcess of what the runner says now. Unless a turn is
// running, which the events follow, it notes whether the process is free. Events
// handled since the runner answered make the answer out of date, so it asks
// again, assistantLiveAsks times at most.
func (s *AssistantService) askProcess(ctx context.Context, conv uuid.UUID, running bool) (lc *assistant.LiveConversation, followed bool, err error) {
	for range assistantLiveAsks {
		live, err := s.runner.Live(ctx)
		if err != nil {
			return nil, false, fmt.Errorf("listing the runner's conversations: %w", err)
		}
		s.mu.Lock()
		st := s.states[conv]
		lc, followed := st.followedProcess(live, conv)
		if lc == nil {
			s.mu.Unlock()
			return nil, followed, nil
		}
		current := running || st.lastSeq <= lc.LastSeq
		if current && !running {
			st.procFree = !lc.TurnInFlight
		}
		s.mu.Unlock()
		if current {
			return lc, true, nil
		}
	}
	return nil, false, errAssistantAnswerOutdated
}

// followedProcess is conv's process in live, nil when it is gone or is not the
// one whose events the consumer reads: a message is written to no other. followed
// says that a consumer is attached, whatever epoch it reads. With no process it
// then decides whether a delivery may fail the messages: not while followed is
// true, since the last events, of an earlier epoch too, may still tell that one
// was read. The consumer fails the rest when it ends. Call it holding
// AssistantService.mu; st may be nil.
func (st *assistantState) followedProcess(live assistant.LiveList, conv uuid.UUID) (lc *assistant.LiveConversation, followed bool) {
	if st == nil || st.consumer == nil {
		return nil, false
	}
	if st.epoch != live.Epoch {
		return nil, true
	}
	return liveConversation(live, conv), true
}

// settleGone fails what a lost process left of conv's waiting messages, when
// processGone could not. A send does it before it starts a new process, which
// would be given a message the old one may have read. Call it holding the conv
// lock.
func (s *AssistantService) settleGone(ctx context.Context, conv uuid.UUID) error {
	s.mu.Lock()
	st := s.states[conv]
	unsettled := st != nil && st.consumer == nil && st.recheck
	if unsettled {
		st.recheck = false
	}
	s.mu.Unlock()
	if !unsettled {
		return nil
	}
	if _, err := s.settleWaiting(ctx, conv, nil); err != nil {
		s.deliverLater(conv)
		return err
	}
	return nil
}

// republishWaiting is publishWaiting for a caller without the view lock.
func (s *AssistantService) republishWaiting(ctx context.Context, conv uuid.UUID) {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	s.publishWaiting(ctx, conv)
}

// handNext marks conv's next waiting message as handed, under the line id it is
// to be written as, puts the turn in flight and returns the message; nil when
// none may go, or an interrupt is out, which delivers when it is over. To a free
// process it starts a busy stretch, as a send does. Call it holding the conv lock.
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
	next := -1
	s.mu.Lock()
	if st = s.states[conv]; st != nil && st.run == nil && !st.interrupting() {
		next = nextWaiting(rows, st.procFree, len(st.pending) > 0, st.opening != nil)
	}
	s.mu.Unlock()
	if next < 0 {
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

// writeFailed decides what becomes of m, whose write answered err: one the runner
// would refuse again fails, so the next can go, and any other is held and written
// again. Either way it keeps its line id: err never says that nothing read m, which
// may have been written before, to a process that read it and died, and a write
// with no answer may arrive yet. The process may have read or lost m meanwhile, and
// then its row is left alone. So the runner is asked whatever err is. Call it
// holding the conv lock.
func (s *AssistantService) writeFailed(ctx context.Context, conv uuid.UUID, m *model.AssistantWaitingMessage, err error) {
	if ctx.Err() != nil {
		return // the API stops: the row stays handed for the next start to sort out
	}
	log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conv.String()).Msg("handing a waiting message to the assistant runner")
	state := model.AssistantWaitingHeld // what the row becomes
	live, lerr := s.runner.Live(ctx)
	s.mu.Lock()
	lc, followed := s.states[conv].followedProcess(live, conv)
	s.mu.Unlock()
	switch {
	case lerr != nil:
	case lc == nil && followed:
		return // it may have been read before the exit: the consumer tells
	case lc == nil:
		if _, err := s.settleWaiting(ctx, conv, nil); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("settling the waiting assistant messages")
			s.deliverLater(conv)
		}
		return
	case lineState(lc, m.LineID.String()) != "":
		return // it arrived: its events follow
	case assistant.IsRefusal(err):
		state = model.AssistantWaitingFailed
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
		err = s.repo.SetWaitingState(ctx, m.ID, state, m.LineID)
	}
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("taking back a waiting assistant message")
		s.deliverLater(conv)
		return
	}
	s.publishWaiting(ctx, conv)
	if state == model.AssistantWaitingFailed {
		s.startDeliver(conv)
	} else {
		s.deliverLater(conv)
	}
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
