package service

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// assistantUnsendTimeout bounds taking an unsent message out of the
// transcript, which goes on when the send's own ctx has ended.
const assistantUnsendTimeout = 5 * time.Second

// AssistantRunningTool is a tool call that has started and not finished.
type AssistantRunningTool struct {
	ToolUseID string `json:"tool_use_id"`
	Tool      string `json:"tool"`
	Summary   string `json:"summary"`
}

// openingLine is the line a plain send opened its turn with. Its message is a
// transcript row from before SendTurn, and is announced to the tabs once: by
// send when SendTurn has succeeded, or by handle when the turn's first event
// comes sooner. announced is guarded by AssistantService.mu, and is set under
// the view lock that also covers the publishing.
type openingLine struct {
	line      uuid.UUID
	message   *model.AssistantMessage
	announced bool
	started   bool      // the runner has reported it read; guarded like announced
	waiting   uuid.UUID // the waiting message it was, else uuid.Nil
	// dropped says the runner has reported that the line, given to it before, was
	// dropped unread.
	dropped bool
}

// The assistantState methods below are called holding AssistantService.mu.

// clearTurn drops what the view shows of a turn under way, and its opening line.
func (st *assistantState) clearTurn() {
	st.partial.Reset()
	st.tools = nil
	st.pending = nil
	st.pendingChanged()
	st.opening = nil
}

// beginStretch starts a busy stretch on a free process and returns its turn
// generation. from and prompt are what a judgement of it is told.
func (st *assistantState) beginStretch(from, prompt string) int {
	st.turnGen++
	st.attnTurn, st.lastReply, st.turnErr, st.lastErr, st.lastStop = 0, "", false, false, false
	st.turnFrom, st.turnPrompt = from, prompt
	return st.turnGen
}

// endTurn ends one turn, which was stopped or not. The process may have more
// to do: freeProcess ends the busy stretch.
func (st *assistantState) endTurn(stopped bool) {
	st.clearTurn()
	st.lastStop, st.lastErr, st.turnErr = stopped, st.turnErr, false
}

// freeProcess marks the process free, which ends the busy stretch. It returns
// the run the stretch belonged to, and the judgement of its last reply (with
// conv and at left to fill in) unless its last turn was stopped or failed;
// either may be nil.
func (st *assistantState) freeProcess() (*assistantRunMark, *attentionJob) {
	var judge *attentionJob
	if st.attnTurn > 0 && !st.lastStop && !st.lastErr && !st.turnErr && st.lastReply != "" {
		judge = &attentionJob{turn: st.attnTurn, from: st.turnFrom, prompt: st.turnPrompt, reply: st.lastReply}
	}
	st.turnInFlight, st.procFree, st.attnTurn, st.unreadTo = false, true, 0, 0
	return st.endRun(), judge
}

// endRun detaches the run's mark and returns the run whose stretch this is, if
// it is one's.
func (st *assistantState) endRun() *assistantRunMark {
	if r := takeRun(st); r != nil && r.turnGen == st.turnGen {
		return r
	}
	return nil
}

// finishTool takes a finished tool off the running ones and returns the
// summary it started with.
func (st *assistantState) finishTool(toolUseID string) string {
	i := slices.IndexFunc(st.tools, func(r AssistantRunningTool) bool { return r.ToolUseID == toolUseID })
	if i < 0 {
		return ""
	}
	summary := st.tools[i].Summary
	st.tools = slices.Delete(st.tools, i, i+1)
	return summary
}

// openedBy follows the opening line through ev: it returns the line, to announce,
// when ev is the first event of its turn and nobody has announced it, and lets
// go of a line that has started or never will.
func (st *assistantState) openedBy(ev assistant.Event) *openingLine {
	o := st.opening
	if o == nil {
		return nil
	}
	switch ev.Type {
	case assistant.EventProcessExited, assistant.EventApprovalResolved:
		return nil // an earlier process's or turn's: no turn begins with one
	case assistant.EventLine:
		if ev.LineID != o.line.String() {
			return nil
		}
		if ev.State == assistant.LineStarted || ev.State == assistant.LineCancelled {
			o.started, o.dropped = ev.State == assistant.LineStarted, ev.State == assistant.LineCancelled
			st.opening = nil
		}
	}
	if o.announced {
		return nil
	}
	o.announced = true
	return o
}

// freeProcess is st.freeProcess for conv, whose state st is, with the judgement
// filled in and counted: the caller starts judgeTurn with it. Call it holding
// s.mu.
func (s *AssistantService) freeProcess(conv uuid.UUID, st *assistantState) (*assistantRunMark, *attentionJob) {
	ended, judge := st.freeProcess()
	if judge != nil {
		judge.conv, judge.at = conv, s.now().UTC()
		s.judging.Add(1)
	}
	return ended, judge
}

// publishUserMessage tells every tab of conv about a stored user message.
// waiting is the id it had as a waiting message, by which a tab takes it off its
// list; uuid.Nil for a plain send. Call it holding conv's view lock, so no event
// of the message's turn is published first.
func (s *AssistantService) publishUserMessage(conv uuid.UUID, m *model.AssistantMessage, waiting uuid.UUID) {
	ev := assistant.Event{Type: assistant.EventUserMessage, At: m.CreatedAt, Message: mustJSON(m)}
	if waiting != uuid.Nil {
		ev.WaitingID = waiting.String()
	}
	s.hub.publish(conv, ev)
}

// unsend undoes the claim of a send that failed: the turn gen of conv, run's
// mark on it, and the message o, which leaves the transcript unless its turn
// may have begun all the same: it is announced, and err, the runner's, is no
// answer. A refused one goes even when announced, since the runner never took its
// line: the event that announced it was an earlier turn's, one still running after
// its own send failed. A waiting message that was sent again stays only when its
// line was read, and is then off the list for good. Otherwise it is back on it, to
// be asked about when err is no answer (followDoubt). o is nil when the
// send failed before storing one, and err when the runner took nothing because it
// was not asked. Call it holding the conv lock.
func (s *AssistantService) unsend(ctx context.Context, conv uuid.UUID, st *assistantState, gen int, run *assistantRunMark, o *openingLine, err error) {
	view := s.viewLock(conv)
	view.Lock()
	defer view.Unlock()
	s.mu.Lock()
	st.turnInFlight, st.procFree, st.opening = false, true, nil
	if st.turnGen == gen {
		st.attnTurn = 0
	}
	if st.run == run {
		st.run = nil
	}
	inDoubt := err != nil && !assistant.Answered(err)
	begun := o != nil && (o.started || o.announced && o.waiting == uuid.Nil)
	remove := o != nil && !(inDoubt && begun)
	s.mu.Unlock()
	if o == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantUnsendTimeout)
	defer cancel()
	if o.waiting != uuid.Nil {
		if remove {
			s.relist(ctx, conv, o, inDoubt)
		} else {
			s.dropWaiting(ctx, conv, o.waiting)
		}
		defer s.publishWaiting(ctx, conv)
	}
	if !remove {
		return
	}
	s.deleteUnsent(ctx, conv, o)
}

// deleteUnsent takes the message of o out of conv's transcript.
func (s *AssistantService) deleteUnsent(ctx context.Context, conv uuid.UUID, o *openingLine) {
	if err := s.repo.DeleteMessage(ctx, conv, o.message.ID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("conversation_id", conv.String()).Str("message_id", o.message.ID.String()).
			Msg("deleting an assistant message whose send failed")
	}
}
