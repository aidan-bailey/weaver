package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/attention"
	"github.com/aidan-bailey/weaver/internal/model"
)

// What became of a line that was perhaps given to the runner.
//
// Claude Code ignores a line id it has finished, so a message may be written
// twice under one id and never under two. A waiting message therefore keeps the
// id it was written under until the runner says that the line was dropped unread
// (assistant.LineCancelled), and before it is sent again, or after a send that
// got no answer, the runner is asked about that line: it remembers a chat's lines
// across its processes, for as long as it runs itself.

// lineIsOver is whether a line in this state is past reading.
func lineIsOver(state string) bool {
	return state == assistant.LineEnded || state == assistant.LineCancelled
}

// follow points st at the runner's events after a, its answer about a line that
// it has: the events of that line, or, when st has read further already, the ones
// after those. row is the conversation. newEpoch says the chat is new to the
// runner's epoch: then nothing from before the line counts, so a runner's
// buffered events of a chat that started over never reach the transcript.
// renumbered says events to come have numbers that the tabs have seen, in another
// epoch or on a crash's events: the caller must reset the hub, so they load again.
// Call it holding AssistantService.mu and the view lock.
func (st *assistantState) follow(row *model.AssistantConversation, a assistant.LineAnswer) (newEpoch, renumbered bool) {
	recorded := row.RunnerEpoch != nil && *row.RunnerEpoch == a.Epoch
	current := st.epoch == a.Epoch
	newEpoch = !recorded && !current
	from := a.After
	if current {
		from = max(from, st.lastSeq)
	}
	if recorded {
		from = max(from, row.LastSeq)
	}
	if newEpoch || st.consumer == nil {
		st.lastSeq = from
	}
	if current {
		st.olderExits = max(st.olderExits, a.After)
	} else {
		st.olderExits, st.unreadTo = a.After, 0
	}
	st.epoch = a.Epoch
	renumbered = newEpoch || st.toldSeq > st.lastSeq
	st.toldSeq = 0
	return newEpoch, renumbered
}

// awaitLine has the turn in flight last until the events the runner had at a have
// been handled, even if the line is over: the end of its turn, read later, would
// end the turn of a message that was sent meanwhile. It reports whether nothing
// is left to wait for, since the line is over and its events are handled. Call it
// after follow, holding AssistantService.mu.
func (st *assistantState) awaitLine(a assistant.LineAnswer) (done bool) {
	st.unreadTo = 0
	if a.LastSeq > st.lastSeq {
		if st.turnInFlight {
			st.unreadTo, st.unreadOver = a.LastSeq, lineIsOver(a.State)
		}
		return false
	}
	return lineIsOver(a.State)
}

// followLine asks the runner about the line of row, a failed message of conv
// with a line id, and returns the line's state. A line that was given is
// followed from here on as if its send had been answered: the message goes to the
// transcript if it was read, and is handed while the line is queued. When events
// that are still to be handled will tell that it was read, coming is true and the
// message stays for them to take. One that was dropped unread loses its line id.
// A line the runner was never given, state "", changes nothing, and nor does an
// error, which is one a send may answer with. Call it holding the conv lock.
func (s *AssistantService) followLine(ctx context.Context, conv uuid.UUID, row *model.AssistantWaitingMessage) (state string, coming bool, err error) {
	line := *row.LineID
	a, err := s.runner.Line(ctx, conv, line)
	switch {
	case err != nil:
		return "", false, runnerError("asking about an assistant line", err)
	case a.State == "":
		return "", false, nil
	case a.State == assistant.LineCancelled:
		return a.State, false, s.dropUnread(ctx, conv, line)
	}
	c, err := s.repo.GetConversation(ctx, conv)
	if err != nil {
		return "", false, fmt.Errorf("loading assistant conversation: %w", err)
	}
	f, err := s.adoptLine(ctx, c, row.ID, line, a)
	if err != nil {
		return "", false, err
	}
	if f.newEpoch {
		s.recordEpoch(ctx, conv, a)
	}
	if f.gen != 0 {
		s.startJudgedTurn(ctx, c, f.st, f.gen)
	}
	if f.reads {
		s.startConsumer(conv, f.newEpoch)
	}
	return a.State, f.coming, nil
}

// followed is what adoptLine leaves to be done without the view lock.
type followed struct {
	st       *assistantState
	newEpoch bool
	gen      int  // the generation of the stretch the line runs in, if it began one
	reads    bool // there are events to read, and nobody attached who does
	coming   bool // one of them takes the message
}

// adoptLine is followLine's change to the list and the state, for a line that is
// queued, started or ended.
func (s *AssistantService) adoptLine(ctx context.Context, c *model.AssistantConversation, id, line uuid.UUID, a assistant.LineAnswer) (followed, error) {
	view := s.viewLock(c.ID)
	view.Lock()
	defer view.Unlock()
	row, err := s.waitingRow(ctx, c.ID, id)
	if err != nil {
		return followed{}, err
	}
	if row == nil || row.LineID == nil || *row.LineID != line {
		return followed{}, nil // an event has settled it
	}
	s.mu.Lock()
	st := s.state(c.ID)
	attached := st.consumer != nil && st.epoch == a.Epoch
	// A turn whose process or runner is gone, which processGone is about to end.
	ending := st.turnInFlight && !attached
	coming := attached && a.State != assistant.LineQueued && st.lastSeq < a.LastSeq
	s.mu.Unlock()
	if ending {
		return followed{}, errAssistantUnreachable
	}
	var taken *model.AssistantMessage
	switch {
	case a.State == assistant.LineQueued:
		err = s.repo.SetWaitingState(ctx, id, model.AssistantWaitingHanded, &line)
	case !coming:
		taken, _, err = s.repo.TakeWaiting(ctx, c.ID, line)
	}
	if err != nil {
		s.deliverLater(c.ID) // the change may have been made, with only its answer lost
		return followed{}, fmt.Errorf("following a waiting assistant message: %w", err)
	}

	f := followed{st: st, coming: coming}
	s.mu.Lock()
	st.user = c.UserID
	var renumbered bool
	f.newEpoch, renumbered = st.follow(c, a)
	// Decided here, with the exits of older processes known: a consumer that is
	// attached now ends only with the line's process, and none may follow it then,
	// since the runner keeps the stream of a chat with no process open.
	f.reads = f.newEpoch || st.consumer == nil
	if !st.turnInFlight {
		if f.newEpoch {
			st.clearTurn()
		}
		st.turnInFlight, st.procFree = true, a.State == assistant.LineQueued
		f.gen = st.beginStretch(attention.FromPerson, userContent(row.Content).prompt())
		if st.awaitLine(a) {
			st.freeProcess()
			f.gen, f.reads = 0, false
		}
	}
	s.mu.Unlock()
	if renumbered {
		s.hub.reset(c.ID)
	}
	if taken != nil {
		s.publishUserMessage(c.ID, taken, id)
	}
	s.publishWaiting(ctx, c.ID)
	return f, nil
}

// recordEpoch stores that conv is read on a's epoch from a's line on.
func (s *AssistantService) recordEpoch(ctx context.Context, conv uuid.UUID, a assistant.LineAnswer) {
	if err := s.repo.SetProgress(ctx, conv, a.Epoch, a.After); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("recording assistant progress")
	}
}

// dropUnread settles conv's message that was written as line, which the runner
// says was dropped unread.
func (s *AssistantService) dropUnread(ctx context.Context, conv, line uuid.UUID) error {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	changed, err := s.dropLine(ctx, conv, line)
	if changed {
		s.publishWaiting(ctx, conv)
	}
	return err
}

// followDoubt follows the message whose last send got no answer (assistantState.doubt),
// if there is one, and lets go of it once it is settled. When it can't be yet, it
// is asked about again after the retry pause: for as long as there is no answer
// or its events are still to be handled, and once more when the runner doesn't
// know the line, whose request may be on its way. Only the timer's asks count for
// that. Call it holding the conv lock.
func (s *AssistantService) followDoubt(ctx context.Context, conv uuid.UUID, byTimer bool) error {
	s.mu.Lock()
	id := uuid.Nil
	if st := s.states[conv]; st != nil {
		id = st.doubt
	}
	s.mu.Unlock()
	if id == uuid.Nil {
		return nil
	}
	row, err := s.waitingRow(ctx, conv, id)
	state, coming := assistant.LineCancelled, false // as good as, with no line left to ask about
	if err == nil && row != nil && row.State == model.AssistantWaitingFailed && row.LineID != nil {
		state, coming, err = s.followLine(ctx, conv, row)
	}
	if err != nil {
		s.deliverLater(conv)
		return err
	}
	again := coming // the event can be one whose handling fails
	s.mu.Lock()
	switch st := s.state(conv); {
	case coming, state == "" && !byTimer:
	case state == "" && !st.doubtAsked:
		st.doubtAsked, again = true, true
	default:
		st.doubt = uuid.Nil
	}
	s.mu.Unlock()
	if again {
		s.deliverLater(conv)
	}
	return nil
}
