package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	awtStep  = model.AssistantModeNextStep
	awtNow   = model.AssistantModeNow
	awtAfter = model.AssistantModeWhenFinished

	awtHeld   = model.AssistantWaitingHeld
	awtHanded = model.AssistantWaitingHanded
	awtFailed = model.AssistantWaitingFailed
)

func TestNextWaiting(t *testing.T) {
	row := func(mode, state string) model.AssistantWaitingMessage {
		return model.AssistantWaitingMessage{Mode: mode, State: state}
	}
	// A held row whose last write may have arrived.
	doubt := func(mode string) model.AssistantWaitingMessage {
		m := row(mode, awtHeld)
		line := uuid.New()
		m.LineID = &line
		return m
	}
	step, now, after := row(awtStep, awtHeld), row(awtNow, awtHeld), row(awtAfter, awtHeld)
	for _, tc := range []struct {
		name                           string
		rows                           []model.AssistantWaitingMessage
		free, approvalWaits, unstarted bool
		want                           int
	}{
		{name: "nothing waits", want: -1},
		{name: "a next step mid-turn", rows: []model.AssistantWaitingMessage{step}, want: 0},
		{name: "a next step overtakes an earlier when-finished", rows: []model.AssistantWaitingMessage{after, step}, want: 1},
		{name: "a when-finished waits for the process", rows: []model.AssistantWaitingMessage{after, after}, want: -1},
		{name: "two when-finished go in order", rows: []model.AssistantWaitingMessage{after, after}, free: true, want: 0},
		{name: "list order once free", rows: []model.AssistantWaitingMessage{after, step}, free: true, want: 0},
		{name: "now is first in the list", rows: []model.AssistantWaitingMessage{now, step}, want: 0},
		{name: "none while one is handed", rows: []model.AssistantWaitingMessage{now, row(awtStep, awtHanded)}, free: true, want: -1},
		{name: "a next step waits for the approval", rows: []model.AssistantWaitingMessage{step}, approvalWaits: true, want: -1},
		{name: "now waits for the approval", rows: []model.AssistantWaitingMessage{now}, approvalWaits: true, want: -1},
		{name: "nothing before the opening line", rows: []model.AssistantWaitingMessage{now, step, after}, free: true, unstarted: true, want: -1},
		{name: "failed rows are skipped", rows: []model.AssistantWaitingMessage{row(awtStep, awtFailed), step}, want: 1},
		{name: "only failed rows", rows: []model.AssistantWaitingMessage{row(awtStep, awtFailed)}, free: true, want: -1},
		{name: "a write in doubt goes again before a now", rows: []model.AssistantWaitingMessage{now, doubt(awtStep)}, want: 1},
		{name: "nothing passes a write in doubt that must wait", rows: []model.AssistantWaitingMessage{step, doubt(awtAfter)}, want: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextWaiting(tc.rows, tc.free, tc.approvalWaits, tc.unstarted); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

// --- harness ---

// wait sends text with a mode and returns the waiting message it became.
func (e *asvEnv) wait(t *testing.T, conv uuid.UUID, mode, text string) *AssistantWaitingView {
	t.Helper()
	res, err := e.svc.SendMessage(context.Background(), e.admin, conv, AssistantSendInput{Text: text, Mode: mode})
	if err != nil {
		t.Fatal(err)
	}
	if res.Waiting == nil {
		t.Fatalf("%q did not wait: %+v", text, res.Message)
	}
	return res.Waiting
}

// rows is conv's waiting messages as "text state", in order.
func (e *asvEnv) rows(conv uuid.UUID) []string {
	e.repo.mu.Lock()
	defer e.repo.mu.Unlock()
	out := []string{}
	for _, m := range e.repo.waitingOf(conv) {
		out = append(out, waitingViews([]model.AssistantWaitingMessage{m})[0].Text+" "+m.State)
	}
	return out
}

func (e *asvEnv) waitRows(t *testing.T, conv uuid.UUID, want ...string) {
	t.Helper()
	eventually(t, fmt.Sprintf("rows %q", want), func() bool { return slices.Equal(e.rows(conv), append([]string{}, want...)) })
}

// lineOf is the line id conv's waiting message i carries, "" for none.
func (e *asvEnv) lineOf(conv uuid.UUID, i int) string {
	e.repo.mu.Lock()
	defer e.repo.mu.Unlock()
	if m := e.repo.waitingOf(conv)[i]; m.LineID != nil {
		return m.LineID.String()
	}
	return ""
}

// waitTurns waits until the runner took n turns and returns them.
func (e *asvEnv) waitTurns(t *testing.T, n int) []assistant.TurnRequest {
	t.Helper()
	eventually(t, fmt.Sprintf("%d turns", n), func() bool { return len(e.runner.turnsCopy()) >= n })
	turns := e.runner.turnsCopy()
	if len(turns) != n {
		t.Fatalf("%d turns, want %d: %+v", len(turns), n, turns)
	}
	return turns
}

func (e *asvEnv) setOnSend(f func(assistant.TurnRequest) error) {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	e.runner.onSend = f
}

func started(seq int64, line string) assistant.Event {
	return assistant.Event{Seq: seq, Type: assistant.EventLine, LineID: line, State: assistant.LineStarted}
}

// midTurn begins a turn of conv, whose opening line has started as event 1.
func (e *asvEnv) midTurn(t *testing.T, conv uuid.UUID) {
	t.Helper()
	m := e.send(t, conv, "first")
	e.streamOf(conv) <- started(1, m.ID.String())
	e.waitPublished(t, conv, 1)
}

// crash ends conv's process mid-turn: the runner lets go of it and reports, in
// one step, the events seq to seq+2.
func (e *asvEnv) crash(conv uuid.UUID, seq int64) {
	e.runner.setLive(conv, false)
	for _, ev := range []assistant.Event{{Seq: seq, Type: assistant.EventError, Code: assistant.ErrCodeClaudeCrashed},
		{Seq: seq + 1, Type: assistant.EventTurnDone}, {Seq: seq + 2, Type: assistant.EventProcessExited}} {
		e.streamOf(conv) <- ev
	}
}

// lastWaiting is the last waiting event published for conv.
func (e *asvEnv) lastWaiting(t *testing.T, conv uuid.UUID) assistant.Event {
	t.Helper()
	evs := e.published(conv)
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type == assistant.EventWaiting {
			return evs[i]
		}
	}
	t.Fatal("no waiting event")
	return assistant.Event{}
}

// --- races ---

// The turn ends after the send has seen it run and before its message is in
// the list: nothing else would start the delivery.
func TestAssistant_WaitingAcceptedAsTheTurnEnds(t *testing.T) {
	for _, mode := range []string{awtStep, awtNow, awtAfter} {
		t.Run(mode, func(t *testing.T) {
			e := newAsvEnv(t)
			conv := e.admin.UserID
			e.midTurn(t, conv)
			ended := false
			e.runner.onLive = func() {
				if !ended {
					ended = true
					e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
					e.waitPublished(t, conv, 2)
				}
			}
			e.wait(t, conv, mode, "then this")
			turns := e.waitTurns(t, 2)
			e.waitRows(t, conv, "then this handed")
			if !turns[1].Steer || turns[1].LineID != e.lineOf(conv, 0) {
				t.Fatalf("turn %+v", turns[1])
			}
			for _, ev := range e.published(conv) {
				if ev.Type == assistant.EventWaiting && !ev.Busy {
					t.Fatalf("the list went out while the chat read idle: %s", ev.Waiting)
				}
			}
		})
	}
}

// New chat runs while a send asks the runner: its message must not wait in the
// new chat for a turn that is gone.
func TestAssistant_NewChatWhileAWaitingMessageIsAccepted(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	reset := false
	e.runner.onLive = func() {
		if !reset {
			reset = true
			if err := e.svc.NewChat(context.Background(), e.admin, conv); err != nil {
				t.Error(err)
			}
		}
	}
	res, err := e.svc.SendMessage(context.Background(), e.admin, conv, AssistantSendInput{Text: "then this", Mode: awtStep})
	if err != nil || res.Message == nil {
		t.Fatalf("got %+v, %v; want a turn of the new chat", res, err)
	}
	if msgs := e.repo.messages(); len(msgs) != 1 || len(e.rows(conv)) != 0 {
		t.Fatalf("transcript %+v, waiting %q", msgs, e.rows(conv))
	}
}

// Two sends with a mode find the chat idle: one begins the turn, the other waits.
func TestAssistant_TwoModesAtOnce(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	var second *AssistantSendResult
	var err error
	e.setOnSend(func(assistant.TurnRequest) error {
		second, err = e.svc.SendMessage(context.Background(), e.admin, conv, AssistantSendInput{Text: "two", Mode: awtStep})
		return nil
	})
	first, ferr := e.svc.SendMessage(context.Background(), e.admin, conv, AssistantSendInput{Text: "one", Mode: awtStep})
	e.setOnSend(nil)
	if ferr != nil || first.Message == nil || err != nil || second.Waiting == nil || second.Waiting.State != awtHeld {
		t.Fatalf("first %+v %v, second %+v %v", first, ferr, second, err)
	}
	// The opening line has not started, so nothing may be written behind it.
	e.svc.deliver(context.Background(), conv)
	if n := len(e.runner.turnsCopy()); n != 1 {
		t.Fatalf("%d turns before the opening line started", n)
	}
	e.emit(started(1, first.Message.ID.String()))
	e.waitTurns(t, 2)
}

// The exit of the process before this one is read during a send: the message
// that waits for the new turn is not that process's.
func TestAssistant_AnEarlierExitFailsNothing(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.firstTurn(t, conv)
	e.setOnSend(func(assistant.TurnRequest) error {
		e.wait(t, conv, awtStep, "then this")
		e.emit(assistant.Event{Seq: 2, Type: assistant.EventProcessExited})
		e.waitPublished(t, conv, 2)
		return nil
	})
	e.send(t, conv, "second")
	if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) {
		t.Fatalf("rows %q", got)
	}
}

// A process exit in the middle of a turn frees it first (turn_done), then
// fails what waits, and the turn does not stay in flight for a failed message.
func TestAssistant_ExitReleasesTheTurn(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.wait(t, conv, awtStep, "one")
	e.waitTurns(t, 2)
	e.wait(t, conv, awtAfter, "two")
	e.crash(conv, 2)
	e.waitRows(t, conv, "one failed", "two failed")
	eventually(t, "the turn over", func() bool { return !e.turnState(t, conv).inFlight })
	if ev := e.lastWaiting(t, conv); ev.Busy || strings.Count(string(ev.Waiting), awtFailed) != 2 {
		t.Fatalf("published %+v %s", ev, ev.Waiting)
	}
	if n := len(e.runner.turnsCopy()); n != 2 {
		t.Fatalf("%d turns", n)
	}
}

// --- the write ---

func TestAssistant_FailedWrite(t *testing.T) {
	lost := assistant.ErrRunnerUnreachable
	for _, tc := range []struct {
		name  string
		err   error
		live  func(e *asvEnv, conv uuid.UUID, line string) // what the runner says of the line afterwards
		state string
		keeps bool // the row keeps its line id
		again bool // a timer writes it again
	}{
		{"no such process", assistant.ErrNoConversation, func(*asvEnv, uuid.UUID, string) {}, awtFailed, false, false},
		{"the runner has the line", lost, func(e *asvEnv, conv uuid.UUID, line string) {
			e.runner.lines[conv] = []assistant.LiveLine{{ID: line, State: assistant.LineQueued}}
		}, awtHanded, true, false},
		{"the runner never got it", lost, func(*asvEnv, uuid.UUID, string) {}, awtHeld, false, true},
		{"the runner cannot say", lost, func(e *asvEnv, _ uuid.UUID, _ string) { e.runner.liveErr = lost }, awtHeld, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newAsvEnv(t)
			timers := &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			var written []string // every try's line; each accept starts one
			e.setOnSend(func(req assistant.TurnRequest) error {
				e.runner.mu.Lock()
				defer e.runner.mu.Unlock()
				written = append(written, req.LineID)
				tc.live(e, conv, req.LineID)
				return tc.err
			})
			lock := e.svc.convLock(conv)
			lock.Lock() // both are in the list before the first is written
			e.wait(t, conv, awtStep, "then this")
			e.wait(t, conv, awtAfter, "later")
			lock.Unlock()
			e.svc.delivering.Wait()
			later := "later held"
			if tc.state == awtFailed {
				later = "later failed" // the process is gone for every message
			}
			e.waitRows(t, conv, "then this "+tc.state, later)
			if got := e.lineOf(conv, 0); (tc.keeps && got != written[len(written)-1]) || (!tc.keeps && got != "") {
				t.Fatalf("line %q after writes as %q", got, written)
			}
			if lines := len(slices.Compact(slices.Clone(written))); tc.keeps && lines != 1 {
				t.Fatalf("a write in doubt was made under %d line ids", lines)
			}
			if !tc.again {
				if n := timers.count(); n != 0 {
					t.Fatalf("%d timers", n)
				}
				return
			}
			if timers.count() != 1 || timers.duration(1) != 5*time.Second {
				t.Fatalf("%d timers, the first after %v", timers.count(), timers.duration(1))
			}
			e.setOnSend(nil)
			e.runner.mu.Lock()
			e.runner.liveErr = nil
			e.runner.mu.Unlock()
			timers.fire(t, 1)
			turns := e.waitTurns(t, 2)
			if turns[1].Text != "then this" || slices.Contains(written, turns[1].LineID) != tc.keeps {
				t.Fatalf("written again as %q, before as %q", turns[1].LineID, written)
			}
			e.waitRows(t, conv, "then this handed", "later held")
		})
	}
}

// However many deliveries fail, one timer runs.
func TestAssistant_OneRetryTimer(t *testing.T) {
	e := newAsvEnv(t)
	timers := &apTimers{}
	e.svc.afterFunc = timers.after
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrRunnerUnreachable })
	e.wait(t, conv, awtStep, "then this")
	for range 3 {
		e.svc.deliver(context.Background(), conv)
	}
	e.svc.delivering.Wait()
	if n := timers.count(); n != 1 {
		t.Fatalf("%d timers", n)
	}
	timers.fire(t, 1)
	if n := timers.count(); n != 2 {
		t.Fatalf("%d timers after the first fired and the write failed again", n)
	}
}

// The process ends while the write is out; whatever the write then answers,
// the message has failed and is not written again.
func TestAssistant_FailedWriteAfterTheExit(t *testing.T) {
	for name, answer := range map[string]error{"unreachable": assistant.ErrRunnerUnreachable, "no conversation": assistant.ErrNoConversation} {
		for _, live := range []string{"gone", "unknown", "still listed"} {
			t.Run(name+", "+live, func(t *testing.T) {
				e := newAsvEnv(t)
				timers := &apTimers{}
				e.svc.afterFunc = timers.after
				conv := e.admin.UserID
				e.midTurn(t, conv)
				e.setOnSend(func(assistant.TurnRequest) error {
					e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone}, assistant.Event{Seq: 3, Type: assistant.EventProcessExited})
					e.waitRows(t, conv, "then this failed")
					e.runner.mu.Lock()
					defer e.runner.mu.Unlock()
					switch live {
					case "gone":
						delete(e.runner.live, conv)
					case "unknown":
						e.runner.liveErr = assistant.ErrRunnerUnreachable
					}
					return answer
				})
				e.wait(t, conv, awtStep, "then this")
				e.waitRows(t, conv, "then this failed")
				e.svc.delivering.Wait()
				if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) || e.lineOf(conv, 0) != "" {
					t.Fatalf("rows %q, line %q", got, e.lineOf(conv, 0))
				}
				if n := len(e.runner.turnsCopy()); n != 1 || timers.count() != 0 {
					t.Fatalf("%d turns, %d timers", n, timers.count())
				}
			})
		}
	}
}

// The line starts before the write's answer is lost: the message is read, and
// the failed write touches nothing.
func TestAssistant_FailedWriteAfterTheStart(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.setOnSend(func(req assistant.TurnRequest) error {
		e.emit(started(2, req.LineID))
		e.waitPublished(t, conv, 2)
		return assistant.ErrRunnerUnreachable
	})
	e.wait(t, conv, awtStep, "then this")
	e.waitRows(t, conv)
	e.svc.delivering.Wait()
	if msgs := e.repo.messages(); len(msgs) != 2 || content(t, msgs[1])["text"] != "then this" {
		t.Fatalf("transcript %+v", msgs)
	}
	if got := e.rows(conv); len(got) != 0 {
		t.Fatalf("rows %q", got)
	}
}

// With no interrupt of ours a dropped line has been lost: the person decides.
func TestAssistant_CancelledLineOfAnother(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.wait(t, conv, awtStep, "then this")
	e.waitTurns(t, 2)
	e.emit(assistant.Event{Seq: 2, Type: assistant.EventLine, LineID: uuid.NewString(), State: assistant.LineCancelled})
	e.waitPublished(t, conv, 2)
	if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) {
		t.Fatalf("a line no message has changed %q", got)
	}
	e.emit(assistant.Event{Seq: 3, Type: assistant.EventLine, LineID: e.lineOf(conv, 0), State: assistant.LineCancelled})
	e.waitRows(t, conv, "then this failed")
	if e.lineOf(conv, 0) != "" {
		t.Fatal("a failed message keeps no line id")
	}
	e.waitPublished(t, conv, 3)
	if ev := e.lastWaiting(t, conv); !strings.Contains(string(ev.Waiting), awtFailed) || !ev.Busy {
		t.Fatalf("published %+v %s", ev, ev.Waiting)
	}
}

// --- a process the API lost track of ---

// The runner refuses a send since an earlier turn still runs, so the state's
// "nothing runs" is wrong: a when-finished message accepted during that send
// waits for the real end.
func TestAssistant_WhenFinishedAfterARefusedSend(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.firstTurn(t, conv)
	e.setOnSend(func(assistant.TurnRequest) error {
		e.wait(t, conv, awtAfter, "then this")
		e.runner.mu.Lock()
		defer e.runner.mu.Unlock()
		e.runner.inFlight[conv], e.runner.lastSeq[conv] = true, 1
		return assistant.ErrTurnInFlight
	})
	if _, err := e.svc.Send(context.Background(), e.admin, conv, "refused", nil); errKey(err) != "assistant_turn_in_flight" {
		t.Fatalf("got %v", err)
	}
	e.setOnSend(nil)
	e.svc.deliver(context.Background(), conv)
	if n := len(e.runner.turnsCopy()); n != 1 {
		t.Fatalf("%d turns: a when-finished message was written mid-turn", n)
	}
	e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
	if turns := e.waitTurns(t, 2); turns[1].Text != "then this" {
		t.Fatalf("turns %+v", turns)
	}
}

// Nothing runs and the runner has no process: no line can follow, so the
// message fails instead of waiting for ever. While the process's events are
// followed that is on the retry; a runner that started over sends none.
func TestAssistant_WaitingWithNoProcessFails(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		t.Run(fmt.Sprintf("the runner restarted %v", restarted), func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.firstTurn(t, conv)
			e.setOnSend(func(assistant.TurnRequest) error {
				e.wait(t, conv, awtStep, "then this")
				e.runner.setLive(conv, false)
				if restarted {
					e.runner.mu.Lock()
					e.runner.epoch = "restarted"
					e.runner.mu.Unlock()
				}
				return assistant.ErrRunnerUnreachable
			})
			if _, err := e.svc.Send(context.Background(), e.admin, conv, "lost", nil); err == nil {
				t.Fatal("the send succeeded")
			}
			e.setOnSend(nil)
			e.svc.delivering.Wait()
			if !restarted {
				if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) {
					t.Fatalf("rows %q", got)
				}
				timers.fire(t, 1)
			}
			e.waitRows(t, conv, "then this failed")
			if n := len(e.runner.turnsCopy()); n != 1 || restarted && timers.count() != 0 {
				t.Fatalf("%d turns, %d timers", n, timers.count())
			}
		})
	}
}

// The runner cannot be asked: the message stays, and is tried again.
func TestAssistant_WaitingWhileTheRunnerCannotSay(t *testing.T) {
	e := newAsvEnv(t)
	timers := &apTimers{}
	e.svc.afterFunc = timers.after
	conv := e.admin.UserID
	e.firstTurn(t, conv)
	e.setOnSend(func(assistant.TurnRequest) error {
		e.wait(t, conv, awtStep, "then this")
		e.runner.mu.Lock()
		defer e.runner.mu.Unlock()
		e.runner.liveErr = assistant.ErrRunnerUnreachable
		return assistant.ErrRunnerUnreachable
	})
	_, _ = e.svc.Send(context.Background(), e.admin, conv, "lost", nil)
	e.setOnSend(nil)
	eventually(t, "the timer", func() bool { return timers.count() == 1 })
	if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) {
		t.Fatalf("rows %q", got)
	}
	e.runner.mu.Lock()
	e.runner.liveErr = nil
	e.runner.mu.Unlock()
	timers.fire(t, 1)
	e.waitTurns(t, 2)
}

// --- the busy stretch ---

// A message read mid-turn belongs to the stretch, which is judged once, on its
// last reply, with that message as its prompt.
func TestAssistant_MidTurnMessageIsTheStretchsPrompt(t *testing.T) {
	e := newAsvEnv(t)
	j := e.withJudge()
	conv := e.itemConv(t, e.admin.UserID, 1)
	e.midTurn(t, conv)
	e.wait(t, conv, awtStep, "and this")
	line := e.waitTurns(t, 2)[1].LineID
	for _, ev := range []assistant.Event{
		{Seq: 2, Type: assistant.EventTextDone, Text: "Looking."},
		{Seq: 3, Type: assistant.EventTurnDone}, // free: the runner did not have the line yet
		started(4, line),
		{Seq: 5, Type: assistant.EventTextDone, Text: "Which one?"},
		{Seq: 6, Type: assistant.EventTurnDone},
	} {
		e.streamOf(conv) <- ev
	}
	e.waitPublished(t, conv, 6)
	e.svc.judging.Wait()
	if turns := j.turnsCopy(); len(turns) != 1 || turns[0].Reply != "Which one?" || turns[0].Prompt != "and this" {
		t.Fatalf("judged %+v", turns)
	}
}

// A when-finished message starts a stretch of its own: the reply before it is
// answered by it and not judged, and nothing of the first stretch carries over.
func TestAssistant_HeldMessageStartsItsOwnStretch(t *testing.T) {
	e := newAsvEnv(t)
	j := e.withJudge()
	conv := e.itemConv(t, e.admin.UserID, 1)
	e.midTurn(t, conv)
	e.wait(t, conv, awtAfter, "then this")
	gen := func() int {
		e.svc.mu.Lock()
		defer e.svc.mu.Unlock()
		return e.svc.states[conv].turnGen
	}
	first := gen()
	e.streamOf(conv) <- assistant.Event{Seq: 2, Type: assistant.EventTextDone, Text: "Done."}
	e.streamOf(conv) <- assistant.Event{Seq: 3, Type: assistant.EventError, Code: assistant.ErrCodeTurnFailed}
	e.streamOf(conv) <- assistant.Event{Seq: 4, Type: assistant.EventIdle} // leaves the turn's error set
	line := e.waitTurns(t, 2)[1].LineID
	if got := gen(); got != first+1 {
		t.Fatalf("turn generation %d, want %d", got, first+1)
	}
	if n := len(e.repo.attnClearsCopy()); n != 2 {
		t.Fatalf("the verdict was cleared %d times, want once a stretch", n)
	}
	for _, ev := range []assistant.Event{started(5, line), {Seq: 6, Type: assistant.EventTextDone, Text: "Which one?"},
		{Seq: 7, Type: assistant.EventTurnDone}} {
		e.streamOf(conv) <- ev
	}
	e.waitPublished(t, conv, 7)
	e.svc.judging.Wait()
	if turns := j.turnsCopy(); len(turns) != 1 || turns[0].Reply != "Which one?" || turns[0].Prompt != "then this" {
		t.Fatalf("judged %+v", turns)
	}
	if got := e.turnState(t, conv); got != (assistantTurnState{procFree: true}) {
		t.Fatalf("after the last turn %+v", got)
	}
}

// The turn is kept in flight for a message that then goes from the list: the
// flag is cleared, every tab hears of it, and the reply is judged after all.
func TestAssistant_TurnKeptForNothing(t *testing.T) {
	e := newAsvEnv(t)
	j := e.withJudge()
	conv := e.itemConv(t, e.admin.UserID, 1)
	e.midTurn(t, conv)
	e.wait(t, conv, awtAfter, "then this")
	lock := e.svc.convLock(conv)
	lock.Lock() // holds the delivery back
	e.streamOf(conv) <- assistant.Event{Seq: 2, Type: assistant.EventTextDone, Text: "Which one?"}
	e.streamOf(conv) <- assistant.Event{Seq: 3, Type: assistant.EventTurnDone}
	e.waitPublished(t, conv, 3)
	if got := e.turnState(t, conv); got != (assistantTurnState{inFlight: true, procFree: true}) {
		t.Fatalf("while a message waits %+v", got)
	}
	if evs := e.published(conv); !evs[len(evs)-1].Busy {
		t.Fatalf("turn_done %+v is not busy", evs[len(evs)-1])
	}
	e.repo.dropWaiting(conv)
	lock.Unlock()
	eventually(t, "the turn over", func() bool { return !e.turnState(t, conv).inFlight })
	e.svc.delivering.Wait()
	if ev := e.lastWaiting(t, conv); ev.Busy || string(ev.Waiting) != "[]" {
		t.Fatalf("published %+v %s", ev, ev.Waiting)
	}
	e.svc.judging.Wait()
	if turns := j.turnsCopy(); len(turns) != 1 || turns[0].Reply != "Which one?" || turns[0].Prompt != "first" {
		t.Fatalf("judged %+v", turns)
	}
}

// A run's turn hands nothing over, and a message that waits for the process
// does not keep the run itself from ending.
func TestRunTurn_WaitingMessageGoesAfterTheRun(t *testing.T) {
	e := newRunEnv(t)
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	opening := e.runner.turnsCopy()[0].LineID
	if err := e.repo.AddWaiting(context.Background(), &model.AssistantWaitingMessage{ConversationID: e.conv, UserID: e.admin.UserID,
		Mode: awtStep, State: awtHeld, Content: []byte(`{"text":"then this"}`), Line: "then this", Request: []byte(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	e.feed(started(1, opening))
	e.handled(t, 2)
	e.svc.deliver(context.Background(), e.conv)
	if n := len(e.runner.turnsCopy()); n != 1 {
		t.Fatalf("%d turns during the run", n)
	}
	e.feed(assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
	e.handled(t, 4)
	e.hooksDone()
	if got := e.hooks.endedCopy(); len(got) != 1 {
		t.Fatalf("the run ended %d times", len(got))
	}
	if turns := e.waitTurns(t, 2); turns[1].Text != "then this" {
		t.Fatalf("turns %+v", turns)
	}
}

// --- a database that fails ---

// waitingFailRepo fails the next fail[method] calls of a waiting method, all of
// them while it is negative.
type waitingFailRepo struct {
	*asvRepo
	fail map[string]int
	// late makes a failing "set" store its change all the same: the answer is lost.
	late bool
}

func (e *asvEnv) failingRepo() *waitingFailRepo {
	r := &waitingFailRepo{asvRepo: e.repo, fail: map[string]int{}}
	e.svc.repo = r
	return r
}

func (r *waitingFailRepo) err(method string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fail[method] == 0 {
		return nil
	}
	r.fail[method]--
	return errors.New("database down")
}

func (r *waitingFailRepo) set(method string, times int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail[method] = times
}

// used checks that every failure asked for has happened.
func (r *waitingFailRepo) used(t *testing.T) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for method, n := range r.fail {
		if n != 0 {
			t.Fatalf("%q did not fail, so this tests nothing", method)
		}
	}
}

func (r *waitingFailRepo) ListWaiting(ctx context.Context, conv uuid.UUID) ([]model.AssistantWaitingMessage, error) {
	if err := r.err("list"); err != nil {
		return nil, err
	}
	return r.asvRepo.ListWaiting(ctx, conv)
}

func (r *waitingFailRepo) SetWaitingState(ctx context.Context, id uuid.UUID, state string, line *uuid.UUID) error {
	if err := r.err("set"); err != nil {
		if r.late {
			_ = r.asvRepo.SetWaitingState(ctx, id, state, line)
		}
		return err
	}
	return r.asvRepo.SetWaitingState(ctx, id, state, line)
}

func (r *waitingFailRepo) TakeWaiting(ctx context.Context, conv, line uuid.UUID) (*model.AssistantMessage, uuid.UUID, error) {
	if err := r.err("take"); err != nil {
		return nil, uuid.Nil, err
	}
	return r.asvRepo.TakeWaiting(ctx, conv, line)
}

func (r *waitingFailRepo) FailWaiting(ctx context.Context, conv, except uuid.UUID) (bool, error) {
	if err := r.err("fail"); err != nil {
		return false, err
	}
	return r.asvRepo.FailWaiting(ctx, conv, except)
}

// A read or write of the list that fails is tried again: the message still goes.
func TestAssistant_DatabaseDownIsTriedAgain(t *testing.T) {
	for _, method := range []string{"list", "set"} {
		t.Run(method, func(t *testing.T) {
			e := newAsvEnv(t)
			repo := e.failingRepo()
			timers := &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			e.wait(t, conv, awtAfter, "then this")
			repo.set(method, -1)
			e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
			eventually(t, "the timer", func() bool { return timers.count() == 1 })
			if n := len(e.runner.turnsCopy()); n != 1 {
				t.Fatalf("%d turns: a line was written that no row carries", n)
			}
			repo.set(method, 0)
			timers.fire(t, 1)
			e.waitTurns(t, 2)
			e.waitRows(t, conv, "then this handed")
		})
	}
}

// texts are the user messages of the transcript.
func (e *asvEnv) texts(t *testing.T) string {
	t.Helper()
	var out []string
	for _, m := range e.repo.messages() {
		if m.Role == model.AssistantRoleUser {
			out = append(out, fmt.Sprint(content(t, m)["text"]))
		}
	}
	return strings.Join(out, ", ")
}

// waitFree waits until conv reads idle, and checks that the last event that
// tells the tabs whether it is busy says so too.
func (e *asvEnv) waitFree(t *testing.T, conv uuid.UUID) {
	t.Helper()
	eventually(t, "the chat idle", func() bool { return !e.turnState(t, conv).inFlight })
	e.svc.delivering.Wait()
	evs := e.published(conv)
	for i := len(evs) - 1; i >= 0; i-- {
		switch ev := evs[i]; ev.Type {
		case assistant.EventWaiting, assistant.EventTurnDone, assistant.EventIdle:
			if ev.Busy {
				t.Fatalf("the tabs were last told busy: %+v %s", ev, ev.Waiting)
			}
			return
		}
	}
	t.Fatal("the tabs were told nothing")
}

// handedEnv is a chat mid-turn with "then this" handed over, on a repository
// that can fail and timers a test fires.
func handedEnv(t *testing.T) (e *asvEnv, repo *waitingFailRepo, timers *apTimers, conv uuid.UUID) {
	t.Helper()
	e, timers = newAsvEnv(t), &apTimers{}
	repo = e.failingRepo()
	e.svc.afterFunc = timers.after
	conv = e.admin.UserID
	e.midTurn(t, conv)
	e.wait(t, conv, awtStep, "then this")
	e.waitTurns(t, 2)
	e.svc.delivering.Wait()
	return e, repo, timers, conv
}

// The process exits, and failing its messages, or reading the list to publish
// that, fails.
func TestAssistant_FailWaitingFailsOnTheExit(t *testing.T) {
	check := func(t *testing.T, e *asvEnv, repo *waitingFailRepo, conv uuid.UUID, turns int) {
		t.Helper()
		e.waitRows(t, conv, "then this failed")
		e.waitFree(t, conv)
		repo.used(t)
		if ev := e.lastWaiting(t, conv); !strings.Contains(string(ev.Waiting), awtFailed) {
			t.Fatalf("the tabs were last told %s", ev.Waiting)
		}
		if n := len(e.runner.turnsCopy()); n != turns {
			t.Fatalf("%d turns, want %d", n, turns)
		}
	}
	for _, method := range []string{"fail", "list"} {
		// A crash with the message handed over, before the turn's end has begun
		// its delivery.
		t.Run(method+", crashed", func(t *testing.T) {
			e, repo, _, conv := handedEnv(t)
			lock := e.svc.convLock(conv)
			lock.Lock()
			e.runner.setLive(conv, false)
			e.emit(assistant.Event{Seq: 2, Type: assistant.EventError, Code: assistant.ErrCodeClaudeCrashed},
				assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
			e.waitPublished(t, conv, 3)
			repo.set(method, 1)
			e.emit(assistant.Event{Seq: 4, Type: assistant.EventProcessExited})
			e.waitPublished(t, conv, 4)
			lock.Unlock()
			check(t, e, repo, conv, 2)
		})
		// An idle process ends while the message, which could not be written,
		// waits for the next try.
		t.Run(method+", idle", func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			repo := e.failingRepo()
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			e.wait(t, conv, awtAfter, "then this")
			e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrRunnerUnreachable })
			e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
			eventually(t, "the timer", func() bool { return timers.count() == 1 })
			e.svc.delivering.Wait()
			repo.set(method, 1)
			e.runner.setLive(conv, false)
			e.emit(assistant.Event{Seq: 3, Type: assistant.EventProcessExited})
			e.waitPublished(t, conv, 3)
			if method == "list" {
				timers.fire(t, 1)
			}
			check(t, e, repo, conv, 1)
		})
	}
}

// The list cannot be read to publish it once a message is taken: the tabs are
// told a little later, whether or not another message waits.
func TestAssistant_PublishingFailsMidTurn(t *testing.T) {
	for _, more := range []bool{false, true} {
		t.Run(fmt.Sprintf("another waits %v", more), func(t *testing.T) {
			e, repo, timers, conv := handedEnv(t)
			if more {
				e.wait(t, conv, awtAfter, "later")
			}
			e.svc.delivering.Wait()
			repo.set("list", 1)
			e.emit(started(2, e.lineOf(conv, 0)))
			eventually(t, "the timer", func() bool { return timers.count() == 1 })
			timers.fire(t, 1)
			repo.used(t)
			ev := e.lastWaiting(t, conv)
			if got := string(ev.Waiting); strings.Contains(got, "then this") || strings.Contains(got, "later") != more || !ev.Busy {
				t.Fatalf("the tabs were last told %+v %s", ev, got)
			}
		})
	}
}

// A message taken late is still what its stretch's judgement is told.
func TestAssistant_TakenLateIsTheStretchsPrompt(t *testing.T) {
	e := newAsvEnv(t)
	repo, j := e.failingRepo(), e.withJudge()
	conv := e.itemConv(t, e.admin.UserID, 1)
	e.midTurn(t, conv)
	e.wait(t, conv, awtStep, "and this")
	line := e.waitTurns(t, 2)[1].LineID
	repo.set("take", 1)
	e.streamOf(conv) <- started(2, line)
	e.waitRows(t, conv)
	repo.used(t)
	e.streamOf(conv) <- assistant.Event{Seq: 3, Type: assistant.EventTextDone, Text: "Which one?"}
	e.streamOf(conv) <- assistant.Event{Seq: 4, Type: assistant.EventTurnDone}
	e.waitPublished(t, conv, 4)
	e.svc.judging.Wait()
	if turns := j.turnsCopy(); len(turns) != 1 || turns[0].Prompt != "and this" {
		t.Fatalf("judged %+v", turns)
	}
}

// The runner says that it has no process, and failing the messages fails.
func TestAssistant_FailWaitingFailsAfterTheWrite(t *testing.T) {
	e := newAsvEnv(t)
	repo, timers := e.failingRepo(), &apTimers{}
	e.svc.afterFunc = timers.after
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.setOnSend(func(assistant.TurnRequest) error {
		repo.set("fail", 1)
		e.runner.setLive(conv, false)
		return assistant.ErrNoConversation
	})
	e.wait(t, conv, awtStep, "then this")
	eventually(t, "the timer", func() bool { return timers.count() == 1 })
	timers.fire(t, 1)
	e.waitRows(t, conv, "then this failed")
	repo.used(t)
	e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
	e.waitPublished(t, conv, 2)
	e.waitFree(t, conv)
}

// A message that was read must not read as failed, or a Retry sends it twice.
func TestAssistant_TakeWaitingFailsOnTheStart(t *testing.T) {
	for _, ended := range []bool{false, true} { // whether the turn is over before the take is tried again
		t.Run(fmt.Sprintf("ended %v", ended), func(t *testing.T) {
			e, repo, timers, conv := handedEnv(t)
			line := e.lineOf(conv, 0)
			e.repo.mu.Lock()
			waiting := e.repo.waitingOf(conv)[0].ID.String()
			e.repo.mu.Unlock()
			lock := e.svc.convLock(conv)
			lock.Lock()
			repo.set("take", 1)
			e.emit(started(2, line))
			e.waitPublished(t, conv, 2)
			if ended {
				e.emit(assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
				e.waitPublished(t, conv, 3)
			}
			lock.Unlock()
			e.waitRows(t, conv)
			repo.used(t)
			if !ended {
				if !e.turnState(t, conv).inFlight {
					t.Fatal("the chat reads idle in the message's turn")
				}
				e.emit(assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
				e.waitPublished(t, conv, 3)
			}
			e.waitFree(t, conv)
			if got := e.texts(t); got != "first, then this" {
				t.Fatalf("transcript %q", got)
			}
			announced := 0
			for _, ev := range e.published(conv) {
				if ev.Type == assistant.EventUserMessage && strings.Contains(string(ev.Message), "then this") {
					announced++
					if ev.WaitingID != waiting {
						t.Fatalf("announced as the waiting message %q, want %q", ev.WaitingID, waiting)
					}
				}
			}
			if announced != 1 || len(e.runner.turnsCopy()) != 2 || timers.count() != 0 {
				t.Fatalf("announced %d times, %d turns, %d timers", announced, len(e.runner.turnsCopy()), timers.count())
			}
		})
	}
}

// The runner's answer is behind the events when the take is tried again: later
// events are no proof, so the next try takes the message.
func TestAssistant_TakeWaitsForTheEventsTheRunnerTellsOf(t *testing.T) {
	e, repo, timers, conv := handedEnv(t)
	repo.set("take", 1)
	e.runner.mu.Lock()
	e.runner.lastSeq[conv] = 9 // events the consumer has not read yet
	e.runner.mu.Unlock()
	e.emit(started(2, e.lineOf(conv, 0)))
	eventually(t, "the timer", func() bool { return timers.count() == 1 })
	if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) {
		t.Fatalf("rows %q", got)
	}
	e.emit(assistant.Event{Seq: 9, Type: assistant.EventTextDelta, Text: "x"})
	e.waitPublished(t, conv, 9)
	timers.fire(t, 1)
	if got := e.texts(t); got != "first, then this" || len(e.rows(conv)) != 0 {
		t.Fatalf("transcript %q, rows %q", got, e.rows(conv))
	}
}

// Taking a failed write back fails: the message is not stuck as handed.
func TestAssistant_TakingBackFails(t *testing.T) {
	for _, method := range []string{"list", "set"} {
		t.Run(method, func(t *testing.T) {
			e := newAsvEnv(t)
			repo, timers := e.failingRepo(), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			e.setOnSend(func(assistant.TurnRequest) error {
				repo.set(method, 1)
				return assistant.ErrRunnerUnreachable
			})
			e.wait(t, conv, awtStep, "then this")
			eventually(t, "the timer", func() bool { return timers.count() == 1 })
			e.setOnSend(nil)
			repo.used(t)
			timers.fire(t, 1)
			line := e.waitTurns(t, 2)[1].LineID
			e.waitRows(t, conv, "then this handed")
			e.emit(started(2, line), assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
			e.waitPublished(t, conv, 3)
			e.waitFree(t, conv)
			if got := e.texts(t); got != "first, then this" {
				t.Fatalf("transcript %q", got)
			}
		})
	}
}

// Marking a message as handed answers an error; whether or not it was stored,
// the message is written once.
func TestAssistant_MarkingHandedFails(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("stored %v", late), func(t *testing.T) {
			e := newAsvEnv(t)
			repo, timers := e.failingRepo(), &apTimers{}
			repo.late = late
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			repo.set("set", 1)
			e.wait(t, conv, awtStep, "then this")
			eventually(t, "the timer", func() bool { return timers.count() == 1 })
			timers.fire(t, 1)
			e.waitTurns(t, 2)
			e.waitRows(t, conv, "then this handed")
			repo.used(t)
		})
	}
}

// The list cannot be read as the turn ends: the chat stays busy until it can,
// so no plain send slips in ahead of a message that may be on its way.
func TestAssistant_ListFailsAsTheTurnEnds(t *testing.T) {
	for _, waits := range []bool{true, false} {
		t.Run(fmt.Sprintf("a message waits %v", waits), func(t *testing.T) {
			e := newAsvEnv(t)
			repo, j := e.failingRepo(), e.withJudge()
			conv := e.itemConv(t, e.admin.UserID, 1)
			e.midTurn(t, conv)
			if waits {
				e.wait(t, conv, awtAfter, "then this")
			}
			e.svc.delivering.Wait()
			repo.set("list", 1)
			e.streamOf(conv) <- assistant.Event{Seq: 2, Type: assistant.EventTextDone, Text: "Which one?"}
			e.streamOf(conv) <- assistant.Event{Seq: 3, Type: assistant.EventTurnDone}
			e.waitPublished(t, conv, 3)
			repo.used(t)
			for _, ev := range e.published(conv) {
				if ev.Seq == 3 && !ev.Busy {
					t.Fatal("the chat read idle before the list was known")
				}
			}
			if waits {
				line := e.waitTurns(t, 2)[1].LineID
				e.streamOf(conv) <- started(4, line)
				e.streamOf(conv) <- assistant.Event{Seq: 5, Type: assistant.EventTurnDone}
				e.waitPublished(t, conv, 5)
			}
			e.waitFree(t, conv)
			e.svc.judging.Wait()
			if turns := j.turnsCopy(); !waits && len(turns) != 1 {
				t.Fatalf("judged %+v", turns)
			}
		})
	}
}

func TestAssistant_FailingACancelledLineFails(t *testing.T) {
	e, repo, _, conv := handedEnv(t)
	repo.set("set", 1)
	e.emit(assistant.Event{Seq: 2, Type: assistant.EventLine, LineID: e.lineOf(conv, 0), State: assistant.LineCancelled})
	e.waitRows(t, conv, "then this failed")
	repo.used(t)
	e.emit(assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
	e.waitPublished(t, conv, 3)
	e.waitFree(t, conv)
	if n := len(e.runner.turnsCopy()); n != 2 {
		t.Fatalf("%d turns", n)
	}
}

// What becomes of a handed message by what the runner's list says of its line.
func TestAssistant_SettleWaiting(t *testing.T) {
	const read = "read"
	for _, tc := range []struct {
		name   string
		listed string // the line's state, "" when it isn't listed
		gone   bool   // the chat isn't listed
		behind bool   // the runner has events the state has not handled
		want   string
	}{
		{name: "no process", gone: true, want: awtFailed},
		{name: "not listed", want: awtHeld},
		{name: "cancelled", listed: assistant.LineCancelled, want: awtFailed},
		{name: "queued", listed: assistant.LineQueued, want: awtHanded},
		{name: "started", listed: assistant.LineStarted, want: read},
		{name: "ended", listed: assistant.LineEnded, want: read},
		{name: "started, its event on the way", listed: assistant.LineStarted, behind: true, want: awtHanded},
		{name: "ended, its event on the way", listed: assistant.LineEnded, behind: true, want: awtHanded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _, conv := handedEnv(t)
			lc := &assistant.LiveConversation{ConversationID: conv, LastSeq: 1}
			if tc.behind {
				lc.LastSeq = 2
			}
			if tc.listed != "" {
				lc.Lines = []assistant.LiveLine{{ID: e.lineOf(conv, 0), State: tc.listed}}
			}
			if tc.gone {
				lc = nil
			}
			if coming, err := e.svc.settleWaiting(context.Background(), conv, lc); err != nil || coming != tc.behind {
				t.Fatalf("coming %v, %v", coming, err)
			}
			rows, texts := e.rows(conv), e.texts(t)
			if tc.want == read {
				if len(rows) != 0 || texts != "first, then this" {
					t.Fatalf("rows %q, transcript %q", rows, texts)
				}
				return
			}
			if !slices.Equal(rows, []string{"then this " + tc.want}) || texts != "first" {
				t.Fatalf("rows %q, transcript %q", rows, texts)
			}
			if got := e.lineOf(conv, 0); (got != "") != (tc.want == awtHanded) {
				t.Fatalf("line %q", got)
			}
		})
	}
}

// A line that waits at the runner in a normal turn is no reason to ask it.
func TestAssistant_NormalTurnAsksNothing(t *testing.T) {
	e, _, _, conv := handedEnv(t)
	calls := func() int {
		e.runner.mu.Lock()
		defer e.runner.mu.Unlock()
		return e.runner.liveCalls
	}
	before := calls()
	e.svc.deliver(context.Background(), conv)
	if n := calls() - before; n != 0 {
		t.Fatalf("the runner was asked %d times", n)
	}
}

// An event handled after the runner made its answer says nothing of whether the
// process is free: the refused send's guess must not stand in for the answer.
func TestAssistant_AnswerOlderThanTheEvents(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.firstTurn(t, conv)
	late := false
	e.setOnSend(func(req assistant.TurnRequest) error {
		if req.Steer {
			return nil // "then this" itself, which must not go yet
		}
		e.wait(t, conv, awtAfter, "then this")
		e.runner.mu.Lock()
		defer e.runner.mu.Unlock()
		e.runner.inFlight[conv] = true
		e.runner.afterLive = func() {
			if !late {
				late = true
				e.emit(assistant.Event{Seq: 2, Type: assistant.EventTextDelta, Text: "the earlier turn's"})
				e.waitPublished(t, conv, 2)
			}
		}
		return assistant.ErrTurnInFlight
	})
	_, _ = e.svc.Send(context.Background(), e.admin, conv, "refused", nil)
	e.svc.delivering.Wait()
	if n := len(e.runner.turnsCopy()); n != 1 || !late {
		t.Fatalf("%d turns: a when-finished message was written mid-turn", n)
	}
	e.setOnSend(nil)
	e.emit(assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
	e.waitTurns(t, 2)
}

// leavingRepo has the browser go away while the message is stored.
type leavingRepo struct {
	*asvRepo
	leave context.CancelFunc
}

func (r leavingRepo) AddWaiting(ctx context.Context, m *model.AssistantWaitingMessage, first bool) error {
	r.leave()
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, bounded := ctx.Deadline(); !bounded {
		return errors.New("nothing bounds the insert")
	}
	return r.asvRepo.AddWaiting(ctx, m, first)
}

func TestAssistant_BrowserLeavesDuringTheAccept(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.svc.repo = leavingRepo{e.repo, cancel}
	e.midTurn(t, conv)
	if _, err := e.svc.SendMessage(ctx, e.admin, conv, AssistantSendInput{Text: "then this", Mode: awtStep}); err != nil {
		t.Fatal(err)
	}
	e.waitTurns(t, 2)
	e.waitRows(t, conv, "then this handed")
}

// The runner's refusal of a line would be the same for ever: the message fails
// and the next one goes. What can pass is tried again.
func TestAssistant_RefusedLineFails(t *testing.T) {
	for status, want := range map[int][]string{
		http.StatusBadRequest:         {"bad failed", "good handed"},
		http.StatusServiceUnavailable: {"bad held", "good held"},
	} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
			defer srv.Close()
			_, answer := assistant.NewClient(srv.URL, "t").SendTurn(context.Background(), uuid.New(), assistant.TurnRequest{})
			e := newAsvEnv(t)
			timers := &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			m := e.send(t, conv, "first")
			e.setOnSend(func(req assistant.TurnRequest) error {
				if req.Text == "bad" {
					return answer
				}
				return nil
			})
			// Both wait for the first line, whose start begins one delivery.
			e.wait(t, conv, awtStep, "bad")
			e.wait(t, conv, awtStep, "good")
			e.svc.delivering.Wait()
			e.emit(started(1, m.ID.String()))
			if status == http.StatusServiceUnavailable {
				eventually(t, "the timer", func() bool { return timers.count() == 1 })
			}
			e.waitRows(t, conv, want...)
			e.svc.delivering.Wait()
			if n := timers.count(); (n == 0) != (status == http.StatusBadRequest) {
				t.Fatalf("%d timers", n)
			}
		})
	}
}

// everFailed is whether any list published for conv had text as failed.
func (e *asvEnv) everFailed(t *testing.T, conv uuid.UUID, text string) bool {
	t.Helper()
	for _, ev := range e.published(conv) {
		if ev.Type != assistant.EventWaiting {
			continue
		}
		var views []AssistantWaitingView
		if err := json.Unmarshal(ev.Waiting, &views); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(views, func(v AssistantWaitingView) bool { return v.Text == text && v.State == awtFailed }) {
			return true
		}
	}
	return false
}

// The process reads the message it was handed and dies while its events lag,
// and more messages are accepted meanwhile. The runner lists no process then,
// which must not fail a message whose start is still to be told: a Retry would
// send it twice. When the events never come, the retry fails it.
func TestAssistant_ProcessGoneBeforeItsEvents(t *testing.T) {
	for _, come := range []bool{true, false} {
		t.Run(fmt.Sprintf("events come %v", come), func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			e.wait(t, conv, awtAfter, "then this")
			e.svc.delivering.Wait() // so that only the turn's end starts one
			e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
			line := e.waitTurns(t, 2)[1].LineID
			e.svc.delivering.Wait()

			e.runner.setLive(conv, false)
			e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrNoConversation })
			// The second is accepted while the first one's retry is still to come.
			for _, text := range []string{"more", "still more"} {
				e.wait(t, conv, awtStep, text)
				e.svc.delivering.Wait()
			}
			if got := e.rows(conv); !slices.Equal(got, []string{"then this handed", "more held", "still more held"}) || timers.count() != 1 {
				t.Fatalf("rows %q, %d timers", got, timers.count())
			}
			want := []string{"more failed", "still more failed"}
			if come {
				e.emit(started(3, line), assistant.Event{Seq: 4, Type: assistant.EventError, Code: assistant.ErrCodeClaudeCrashed},
					assistant.Event{Seq: 5, Type: assistant.EventTurnDone}, assistant.Event{Seq: 6, Type: assistant.EventProcessExited})
			} else {
				timers.fire(t, 1)
				want = append([]string{"then this failed"}, want...)
			}
			e.waitRows(t, conv, want...)
			e.waitFree(t, conv)
			texts := "first"
			if come {
				texts = "first, then this"
			}
			if got := e.texts(t); got != texts || e.everFailed(t, conv, "then this") == come || len(e.runner.turnsCopy()) != 2 {
				t.Fatalf("transcript %q, ever failed %v, %d turns", got, e.everFailed(t, conv, "then this"), len(e.runner.turnsCopy()))
			}
		})
	}
}

// The same, with the answer to the write lost: the message was read all the same.
func TestAssistant_ProcessGoneAfterALostAnswer(t *testing.T) {
	for _, come := range []bool{true, false} {
		t.Run(fmt.Sprintf("events come %v", come), func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			e.setOnSend(func(assistant.TurnRequest) error {
				e.runner.setLive(conv, false)
				return assistant.ErrRunnerUnreachable
			})
			e.wait(t, conv, awtStep, "then this")
			eventually(t, "the timer", func() bool { return timers.count() == 1 })
			e.svc.delivering.Wait()
			if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) {
				t.Fatalf("rows %q", got)
			}
			end := []assistant.Event{{Seq: 3, Type: assistant.EventTurnDone}, {Seq: 4, Type: assistant.EventProcessExited}}
			if come {
				e.emit(append([]assistant.Event{started(2, e.lineOf(conv, 0))}, end...)...)
				e.waitRows(t, conv)
				e.waitFree(t, conv)
				if got := e.texts(t); got != "first, then this" || e.everFailed(t, conv, "then this") {
					t.Fatalf("transcript %q, ever failed %v", got, e.everFailed(t, conv, "then this"))
				}
				return
			}
			timers.fire(t, 1)
			e.waitRows(t, conv, "then this failed")
			e.emit(end...) // the turn's own end is no waiting message's to tell
			e.waitFree(t, conv)
		})
	}
}
