package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// What a person does about a running turn and the messages that wait for it:
// Stop, send now, cancel and retry.
//
// An interrupt holds the conv lock, so no line is written while it is out. From
// the moment it is asked for until it is over, no other delivery hands a message
// over (assistantState.interrupting): whoever asked starts one afterwards.

const (
	// assistantActionTimeout bounds a send, an interrupt, a now or a retry with all
	// that follows from it, which go on when the browser has gone.
	assistantActionTimeout = 100 * time.Second
	// assistantExitWait is how long a now waits for the events of a process that
	// was killed for it.
	assistantExitWait = 5 * time.Second
)

var (
	errAssistantMessageNotHeld = model.NewKeyedError(model.ErrConflict, "assistant_message_not_held",
		"the assistant already has that message", nil)
	errAssistantMessageNotWaiting = model.NewKeyedError(model.ErrConflict, "assistant_message_not_waiting",
		"that message is no longer waiting", nil)
)

// detachAction is ctx without its cancellation, for at most assistantActionTimeout
// and never past ctx's own deadline: a send inside a Retry or a now gets the time
// that is left of it, so the answer still beats the server's write timeout.
func detachAction(ctx context.Context) (context.Context, context.CancelFunc) {
	end := time.Now().Add(assistantActionTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(end) {
		end = d
	}
	return context.WithDeadline(context.WithoutCancel(ctx), end)
}

// interrupting is whether an interrupt is out or about to be: a Stop's, or a
// now's until its message can go. Call it holding AssistantService.mu.
func (st *assistantState) interrupting() bool { return st.stopping || st.nowID != uuid.Nil }

// steerable is the caller's conversation conv, if a turn of it may be steered
// (checkSteer).
func (s *AssistantService) steerable(ctx context.Context, info *model.AuthInfo, conv uuid.UUID) (*assistantConv, error) {
	if err := s.gate(ctx, info); err != nil {
		return nil, err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return nil, err
	}
	if err := s.checkSteer(ctx, c.id); err != nil {
		return nil, err
	}
	return c, nil
}

// Interrupt stops conv's running turn and reports whether it did, or whether an
// interrupt that is already out will. The chat and its process stay, and what
// waits goes in next.
func (s *AssistantService) Interrupt(ctx context.Context, info *model.AuthInfo, conv uuid.UUID) (bool, error) {
	if err := s.gate(ctx, info); err != nil {
		return false, err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	st := s.states[c.id]
	switch {
	case st != nil && st.run != nil:
		s.mu.Unlock()
		return false, errAssistantSteerUnavailable
	case st == nil || !st.turnInFlight:
		s.mu.Unlock()
		return false, nil
	case st.interrupting():
		s.mu.Unlock()
		return true, nil
	}
	st.stopping = true
	gen := st.turnGen
	s.mu.Unlock()

	ctx, cancel := detachAction(ctx)
	defer cancel()
	defer s.startDeliver(c.id)
	lock := s.convLock(c.id)
	lock.Lock()
	defer lock.Unlock()
	s.mu.Lock()
	// The turn may have ended while this waited, and one that a send began since
	// is not the one to stop.
	running := s.states[c.id] == st && st.turnInFlight && st.turnGen == gen
	s.mu.Unlock()
	var res assistant.InterruptResult
	if running {
		res, err = s.runner.Interrupt(ctx, c.id, false)
	}
	s.mu.Lock()
	st.stopping = false
	s.mu.Unlock()
	switch {
	case errors.Is(err, assistant.ErrSteerUnsupported):
		return false, errAssistantSteerUnavailable
	case err != nil:
		return false, runnerError("interrupting the assistant", err)
	}
	return res.Interrupted, nil
}

// CancelWaiting takes the message id off conv's list, if Claude Code can't have
// it: it is held and was not written, or it has failed.
func (s *AssistantService) CancelWaiting(ctx context.Context, info *model.AuthInfo, conv, id uuid.UUID) error {
	if err := s.gate(ctx, info); err != nil {
		return err
	}
	c, err := s.resolve(ctx, info, conv, false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantAcceptTimeout)
	defer cancel()
	view := s.viewLock(c.id)
	view.Lock()
	defer view.Unlock()
	if s.isUnlisted(id) {
		return errAssistantMessageNotHeld // a send has it
	}
	ok, err := s.repo.CancelWaiting(ctx, c.id, id)
	if err != nil {
		return fmt.Errorf("cancelling a waiting assistant message: %w", err)
	}
	if !ok {
		return errAssistantMessageNotHeld
	}
	s.publishWaiting(ctx, c.id)
	s.startDeliver(c.id)
	return nil
}

// SendWaitingNow puts conv's waiting message id first and stops the running turn
// for it. One that is a now message already only goes first: its interrupt was
// made, and a second would stop the message's own turn.
func (s *AssistantService) SendWaitingNow(ctx context.Context, info *model.AuthInfo, conv, id uuid.UUID) error {
	c, err := s.steerable(ctx, info, conv)
	if err != nil {
		return err
	}
	st, err := s.promote(ctx, c.id, id)
	if err != nil {
		return err
	}
	if st == nil {
		s.startDeliver(c.id)
		return nil
	}
	s.goNow(ctx, info, c, st, id)
	return nil
}

// promote is SendWaitingNow's change to the list. It returns the chat's state
// when the interrupt is the caller's to make, with goNow, and else nil.
func (s *AssistantService) promote(ctx context.Context, conv, id uuid.UUID) (*assistantState, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantAcceptTimeout)
	defer cancel()
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	row, err := s.waitingRow(ctx, conv, id)
	if err != nil {
		return nil, err
	}
	if row == nil || row.State == model.AssistantWaitingFailed {
		return nil, errAssistantMessageNotWaiting
	}
	ok, err := s.repo.PromoteWaiting(ctx, conv, id)
	if err != nil {
		return nil, fmt.Errorf("promoting a waiting assistant message: %w", err)
	}
	if !ok {
		return nil, errAssistantMessageNotWaiting
	}
	s.mu.Lock()
	st := s.states[conv]
	if st == nil || row.Mode == model.AssistantModeNow || !st.claimNow(id) {
		st = nil
	}
	s.mu.Unlock()
	s.publishWaiting(ctx, conv)
	return st, nil
}

// RetryWaiting sends conv's failed message id again, as the caller and as a next
// step: as a turn of its own when none runs, and then its row goes once it is on
// its way; else the row itself waits again. One that was written before is asked
// about first: if the runner has the line, nothing is sent and the message is no
// longer waiting, whatever the list said. One retry of a message runs at a time.
func (s *AssistantService) RetryWaiting(ctx context.Context, info *model.AuthInfo, conv, id uuid.UUID) (*AssistantSendResult, error) {
	c, err := s.steerable(ctx, info, conv)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	taken := s.retrying[id]
	if !taken {
		s.retrying[id] = true
	}
	s.mu.Unlock()
	if taken {
		return nil, errAssistantMessageNotWaiting
	}
	defer func() {
		s.mu.Lock()
		delete(s.retrying, id)
		s.mu.Unlock()
	}()
	ctx, cancel := detachAction(ctx)
	defer cancel()
	row, err := s.waitingRow(ctx, c.id, id)
	if err != nil {
		return nil, err
	}
	if row == nil || row.State != model.AssistantWaitingFailed {
		return nil, errAssistantMessageNotWaiting
	}
	if row.LineID != nil {
		if err := s.checkUnwritten(ctx, c.id, id); err != nil {
			return nil, err
		}
	}
	turn, in, err := s.renderAgain(ctx, info, c, row)
	if err != nil {
		return nil, err
	}
	in.Mode = model.AssistantModeNextStep
	res, err := s.sendOrWait(ctx, info, c, turn, in)
	if err != nil {
		// Dismissed meanwhile, the list told then said that the chat is busy.
		s.republishWaiting(ctx, c.id)
		return nil, err
	}
	return res, nil
}

// checkUnwritten follows the line of conv's failed message id, and answers
// errAssistantMessageNotWaiting when the runner was given it, or the message has
// changed meanwhile. The message keeps the line id if the runner doesn't know it,
// for the line may yet arrive, or have been read before the runner restarted.
func (s *AssistantService) checkUnwritten(ctx context.Context, conv, id uuid.UUID) error {
	lock := s.convLock(conv)
	lock.Lock()
	defer lock.Unlock()
	if err := s.catchUp(ctx, conv); err != nil {
		return err
	}
	row, err := s.waitingRow(ctx, conv, id)
	if err != nil {
		return err
	}
	if row == nil || row.State != model.AssistantWaitingFailed {
		return errAssistantMessageNotWaiting
	}
	if row.LineID == nil {
		return nil
	}
	state, _, err := s.followLine(ctx, conv, row)
	if err != nil {
		return err
	}
	if state != "" && state != assistant.LineCancelled {
		return errAssistantMessageNotWaiting
	}
	return nil
}

// renderAgain renders the waiting message row from what was sent, as the caller.
func (s *AssistantService) renderAgain(ctx context.Context, info *model.AuthInfo, c *assistantConv, row *model.AssistantWaitingMessage) (*renderedTurn, AssistantSendInput, error) {
	var in AssistantSendInput
	if err := json.Unmarshal(row.Request, &in); err != nil {
		return nil, in, fmt.Errorf("decoding a waiting assistant message: %w", err)
	}
	text, err := assistantTurnText(in.Text, len(in.Picks) > 0)
	if err != nil {
		return nil, in, err
	}
	turn, err := s.renderInput(ctx, info, c, text, in)
	if err != nil {
		return nil, in, err
	}
	turn.waiting = row.ID
	return turn, in, nil
}

// waitingRow is conv's waiting message id, nil when it is not on the list.
func (s *AssistantService) waitingRow(ctx context.Context, conv, id uuid.UUID) (*model.AssistantWaitingMessage, error) {
	rows, err := s.listedWaiting(ctx, conv)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(rows, func(m model.AssistantWaitingMessage) bool { return m.ID == id })
	if i < 0 {
		return nil, nil
	}
	return &rows[i], nil
}

// --- now ---

// claimNow makes the caller the one to interrupt the turn, for the waiting
// message id, and reports whether it is. With another now's interrupt out it is
// not: that one's delivery takes whatever is first on the list. Call it holding
// the view lock, in the step that put id first, and AssistantService.mu; goNow
// must follow.
func (st *assistantState) claimNow(id uuid.UUID) bool {
	if st.nowID != uuid.Nil {
		return false
	}
	st.nowID = id
	return true
}

// goNow stops conv's turn for the waiting message id, claimed on st by claimNow,
// and hands over the message that is first then. When the runner had to kill the
// process, the message goes as a turn of its own on a new one, since this caller's
// credentials are at hand, and is returned as stored; otherwise goNow returns nil.
// A failure is logged, and the message waits as a next step does.
func (s *AssistantService) goNow(ctx context.Context, info *model.AuthInfo, c *assistantConv, st *assistantState, id uuid.UUID) *model.AssistantMessage {
	ctx, cancel := detachAction(ctx)
	defer cancel()
	lock := s.convLock(c.id)
	lock.Lock()
	if exit := s.interruptFor(ctx, c.id, st, id); exit != nil {
		lock.Unlock() // processGone needs it
		return s.sendAfterKill(ctx, info, c, st, id, exit)
	}
	defer lock.Unlock()
	s.endNow(st)
	s.deliverLocked(s.bg, c.id)
	return nil
}

// endNow lets other deliveries go on. Start one after it.
func (s *AssistantService) endNow(st *assistantState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st.nowID = uuid.Nil
}

// interruptFor interrupts conv's turn for the waiting message id, unless none
// runs or the message no longer waits: then what runs may be its own turn. With
// the process killed it returns where processGone will report its end. Call it
// holding the conv lock.
func (s *AssistantService) interruptFor(ctx context.Context, conv uuid.UUID, st *assistantState, id uuid.UUID) <-chan struct{} {
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("listing waiting assistant messages")
		s.deliverLater(conv)
		return nil
	}
	waits, written := false, uuid.Nil
	for _, m := range rows {
		if m.State == model.AssistantWaitingFailed {
			continue
		}
		waits = waits || m.ID == id
		if m.LineID != nil {
			written = *m.LineID // the only one: none is written while another is unread
		}
	}
	exit := make(chan struct{}, 1)
	s.mu.Lock()
	running := s.states[conv] == st && st.run == nil && st.turnInFlight && !st.procFree
	if waits && running {
		st.takingBack, st.exited = written, exit
	}
	s.mu.Unlock()
	if !waits || !running {
		return nil
	}
	res, err := s.runner.Interrupt(ctx, conv, true)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("conversation_id", conv.String()).Msg("interrupting the assistant for a waiting message")
		return nil
	}
	s.takeBack(ctx, conv, res.Cancelled)
	if res.Killed {
		return exit
	}
	return nil
}

// takeBack holds the messages again whose lines an interrupt dropped. The events
// that tell of the same lines may come before or after, and whichever is second
// finds no message with that line.
func (s *AssistantService) takeBack(ctx context.Context, conv uuid.UUID, lines []string) {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	changed := false
	for _, l := range lines {
		line, err := uuid.Parse(l)
		if err != nil {
			continue
		}
		moved, err := s.dropLine(ctx, conv, line)
		if err != nil {
			log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("taking back a waiting assistant message")
			s.deliverLater(conv)
		}
		changed = changed || moved
	}
	if changed {
		s.publishWaiting(ctx, conv)
	}
}

// sendAfterKill sends the waiting message id as a turn of its own, once the
// process that was killed for it is gone, which exit reports. One whose line may
// have been read fails (unread), as it does when the send fails. It returns the
// stored message, nil when there is none. Call it with id claimed on st and
// without the conv lock.
func (s *AssistantService) sendAfterKill(ctx context.Context, info *model.AuthInfo, c *assistantConv, st *assistantState, id uuid.UUID, exit <-chan struct{}) *model.AssistantMessage {
	defer s.startDeliver(c.id) // for a message that came meanwhile
	over := false
	late := time.NewTimer(s.exitWait)
	defer late.Stop()
	select {
	case <-exit:
		over = true
	case <-late.C:
	case <-ctx.Done():
	}
	lock := s.convLock(c.id)
	lock.Lock()
	defer lock.Unlock()
	defer s.endNow(st)
	if !over {
		select {
		case <-exit:
		default:
			// The end is still to be told, and it fails the message, which is
			// spared no more.
			return nil
		}
	}
	s.mu.Lock()
	restarted := s.states[c.id] != st
	s.mu.Unlock()
	if restarted {
		return nil // New chat or a close: the message went with the chat
	}
	row, err := s.waitingRow(ctx, c.id, id)
	if err == nil && (row == nil || row.State == model.AssistantWaitingFailed) {
		return nil // it was read before the kill, or cancelled
	}
	var m *model.AssistantMessage
	if err == nil && row.LineID != nil {
		err = s.unread(ctx, st, row)
	}
	if err == nil {
		var turn *renderedTurn
		if turn, _, err = s.renderAgain(ctx, info, c, row); err == nil {
			m, err = s.sendLocked(ctx, info, c, turn, nil)
		}
	}
	if errors.Is(err, errAssistantMessageNotWaiting) {
		// The runner had it already, and the list says what became of it. Or it was
		// cancelled meanwhile, and the list told then said that the chat is busy.
		s.republishWaiting(ctx, c.id)
		return nil
	}
	if err != nil {
		l := log.Ctx(ctx).Warn().Str("conversation_id", c.id.String())
		if key, _ := model.ErrorKey(err); key != "" {
			l = l.Str("error_key", key) // its text may name a skill or a tag of the message
		} else {
			l = l.Err(err)
		}
		l.Msg("sending a waiting assistant message after a kill")
		s.failWaitingRow(ctx, c.id, id)
		return nil
	}
	return m
}

// unread makes sure that row, a message with a line id, was not read, now that
// st's process is gone, or answers an error. One whose line was dropped loses the
// id. The runner forgets a line it accepted when the process ends with it unread,
// so if it hasn't started over since, not knowing a handed one says as much, and
// that one goes again under its id. A write that got no answer may still arrive,
// and is left to a Retry. Call it holding the conv lock.
func (s *AssistantService) unread(ctx context.Context, st *assistantState, row *model.AssistantWaitingMessage) error {
	a, err := s.runner.Line(ctx, row.ConversationID, *row.LineID)
	if err != nil {
		return runnerError("asking about an assistant line", err)
	}
	s.mu.Lock()
	current := st.epoch == a.Epoch
	s.mu.Unlock()
	switch {
	case a.State == assistant.LineCancelled:
		return s.dropUnread(ctx, row.ConversationID, *row.LineID)
	case a.State == "" && current && isHanded(*row):
		return nil
	}
	return errors.New("the message may have been read")
}

// failWaitingRow fails conv's message id if it still waits, and tells every tab.
// It keeps its line id, by which a Retry asks whether it was read.
func (s *AssistantService) failWaitingRow(ctx context.Context, conv, id uuid.UUID) {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	row, err := s.waitingRow(ctx, conv, id)
	if err == nil && row != nil && row.State != model.AssistantWaitingFailed {
		err = s.repo.SetWaitingState(ctx, id, model.AssistantWaitingFailed, row.LineID)
	}
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("failing a waiting assistant message")
		s.deliverLater(conv)
	}
	s.publishWaiting(ctx, conv)
}

// --- a waiting message that a send stores as its own turn ---

// A Retry in an idle chat and a now after a kill store their message before the
// runner is asked, which can take seconds, and only then delete the waiting one.
// Until then that row is failed, for a restart of the API to leave it so, and
// unlisted: in no view and no list, so that a tab that loads sees the message once.
// It has the line id the message is sent under, for a send that fails or gets no
// answer. While it is unlisted, nothing that goes by line ids may touch it: its
// message is in the transcript already.

// unlistedMessage is a waiting message that a send has.
type unlistedMessage struct {
	conv uuid.UUID
	line uuid.UUID // the line it is sent as
	sent bool      // only the row's delete is left
}

// forgetUnlisted lets go of conv's unlisted messages, whose rows went with the chat.
// Call it holding AssistantService.mu.
func (s *AssistantService) forgetUnlisted(conv uuid.UUID) {
	maps.DeleteFunc(s.unlisted, func(_ uuid.UUID, u unlistedMessage) bool { return u.conv == conv })
}

// lineUnlisted is whether line is an unlisted message's.
func (s *AssistantService) lineUnlisted(line uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.unlisted {
		if u.line == line {
			return true
		}
	}
	return false
}

// isUnlisted is whether a send has the waiting message id.
func (s *AssistantService) isUnlisted(id uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.unlisted[id]
	return ok
}

// listedWaiting is conv's waiting messages as a tab may see them.
func (s *AssistantService) listedWaiting(ctx context.Context, conv uuid.UUID) ([]model.AssistantWaitingMessage, error) {
	rows, err := s.repo.ListWaiting(ctx, conv)
	if err != nil {
		return nil, fmt.Errorf("listing waiting assistant messages: %w", err)
	}
	return s.withoutUnlisted(rows), nil
}

func (s *AssistantService) withoutUnlisted(rows []model.AssistantWaitingMessage) []model.AssistantWaitingMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(rows, func(m model.AssistantWaitingMessage) bool {
		_, ok := s.unlisted[m.ID]
		return ok
	})
}

// storeTurn stores m, a turn's message, and returns the line to send it as.
// waiting is the message it was on conv's list, uuid.Nil for none: that one is
// unlisted, and the line is st's opening one, from the same moment, so that no event
// of the line finds the row. It keeps the line id it has, and one that left the list
// meanwhile is errAssistantMessageNotWaiting. Call it holding the conv lock.
func (s *AssistantService) storeTurn(ctx context.Context, st *assistantState, m *model.AssistantMessage, waiting uuid.UUID) (*openingLine, error) {
	if waiting == uuid.Nil {
		if err := s.repo.AppendMessage(ctx, m); err != nil {
			return nil, fmt.Errorf("storing assistant message: %w", err)
		}
		return &openingLine{line: m.ID, message: m}, nil
	}
	view := s.viewLock(m.ConversationID)
	view.Lock()
	defer view.Unlock()
	row, err := s.waitingRow(ctx, m.ConversationID, waiting)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, errAssistantMessageNotWaiting
	}
	line := row.LineID
	if line == nil {
		id := uuid.New()
		line = &id
	}
	if row.State != model.AssistantWaitingFailed || row.LineID == nil {
		if err := s.repo.SetWaitingState(ctx, waiting, model.AssistantWaitingFailed, line); err != nil {
			return nil, fmt.Errorf("failing a waiting assistant message: %w", err)
		}
	}
	if err := s.repo.AppendMessage(ctx, m); err != nil {
		return nil, fmt.Errorf("storing assistant message: %w", err)
	}
	o := &openingLine{line: *line, message: m, waiting: waiting}
	s.mu.Lock()
	s.unlisted[waiting] = unlistedMessage{conv: m.ConversationID, line: *line}
	st.opening = o
	s.mu.Unlock()
	return o, nil
}

// dropWaiting deletes conv's message id, which is stored elsewhere now. When that
// fails the message stays unlisted, and publishWaiting tries again. Call it
// holding the view lock, and publish the list after it.
func (s *AssistantService) dropWaiting(ctx context.Context, conv, id uuid.UUID) {
	err := s.repo.DeleteWaiting(ctx, conv, id)
	s.mu.Lock()
	if err == nil {
		delete(s.unlisted, id)
	} else {
		s.unlisted[id] = unlistedMessage{conv: conv, line: s.unlisted[id].line, sent: true}
	}
	s.mu.Unlock()
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("deleting a waiting assistant message that was sent")
		s.deliverLater(conv)
	}
}

// handOpening puts conv's message that was sent as o back on the list as handed, or
// where a dropped one goes, and takes it out of the transcript. When that fails it
// is followed after the retry pause. Call it holding the view lock, and publish the
// list after it.
func (s *AssistantService) handOpening(ctx context.Context, conv uuid.UUID, o *openingLine) {
	var err error
	if !o.dropped {
		if err = s.repo.SetWaitingState(ctx, o.waiting, model.AssistantWaitingHanded, &o.line); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("handing over a waiting assistant message")
		}
	}
	s.relist(ctx, conv, o, err != nil)
	s.deleteUnsent(ctx, conv, o)
}

// relist puts conv's message that was sent as o back on the list after that
// failed. With inDoubt the runner did not answer, so the line may have been
// written all the same: the message is followed after the retry pause. Nothing
// writes a failed message by itself. Call it holding the view lock, and publish the
// list after it.
func (s *AssistantService) relist(ctx context.Context, conv uuid.UUID, o *openingLine, inDoubt bool) {
	s.mu.Lock()
	delete(s.unlisted, o.waiting)
	if inDoubt {
		st := s.state(conv)
		st.doubt, st.doubtAsked = o.waiting, false
	}
	s.mu.Unlock()
	if inDoubt {
		s.deliverLater(conv)
	}
	if o.dropped {
		row := model.AssistantWaitingMessage{ID: o.waiting, ConversationID: conv, State: model.AssistantWaitingFailed, LineID: &o.line}
		if err := s.settleDropped(ctx, row); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Msg("taking the line from a waiting assistant message")
		}
	}
}
