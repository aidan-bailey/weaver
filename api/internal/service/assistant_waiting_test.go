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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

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

// Whatever a write answers, the line may have been read by then or arrive yet: its
// message is written again under the same id, or not at all.
func TestAssistant_FailedWrite(t *testing.T) {
	lost := assistant.ErrRunnerUnreachable
	for _, tc := range []struct {
		name  string
		err   error
		live  func(e *asvEnv, conv uuid.UUID, line string) // what the runner says of the line afterwards
		state string
		again bool // a timer writes it again
	}{
		{"the runner has the line", lost, func(e *asvEnv, conv uuid.UUID, line string) {
			e.runner.lines[conv] = []assistant.LiveLine{{ID: line, State: assistant.LineQueued}}
		}, awtHanded, false},
		{"the runner has not got it yet", lost, func(*asvEnv, uuid.UUID, string) {}, awtHeld, true},
		{"the runner cannot say", lost, func(e *asvEnv, _ uuid.UUID, _ string) { e.runner.liveErr = lost }, awtHeld, true},
		{"the runner answered that it is busy", assistant.ErrTurnInFlight, func(*asvEnv, uuid.UUID, string) {}, awtHeld, true},
		{"the runner answered, then cannot say", assistant.ErrNoConversation, func(e *asvEnv, _ uuid.UUID, _ string) { e.runner.liveErr = lost }, awtHeld, true},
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
			e.waitRows(t, conv, "then this "+tc.state, "later held")
			if got := e.lineOf(conv, 0); got != written[len(written)-1] {
				t.Fatalf("line %q after writes as %q", got, written)
			}
			if lines := len(slices.Compact(slices.Clone(written))); lines != 1 {
				t.Fatalf("written under %d line ids", lines)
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
			if turns[1].Text != "then this" || !slices.Contains(written, turns[1].LineID) {
				t.Fatalf("written again as %q, before as %q", turns[1].LineID, written)
			}
			e.waitRows(t, conv, "then this handed", "later held")
		})
	}
}

// The runner has no process for the line, or one that it has killed and still
// lists. Nothing is written to either, and the exit fails the message.
func TestAssistant_NoProcessToWriteTo(t *testing.T) {
	for _, listed := range []bool{false, true} {
		t.Run(fmt.Sprintf("still listed %v", listed), func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			e.runner.setLive(conv, listed)
			e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrNoConversation })
			e.wait(t, conv, awtStep, "then this")
			e.svc.delivering.Wait()
			want, retries := "then this handed", 0
			if listed {
				want, retries = "then this held", 1
			}
			if got := e.rows(conv); !slices.Equal(got, []string{want}) || timers.count() != retries || e.lineOf(conv, 0) == "" {
				t.Fatalf("rows %q as line %q, %d timers", got, e.lineOf(conv, 0), timers.count())
			}
			e.crash(conv, 2)
			e.waitRows(t, conv, "then this failed")
			e.waitFree(t, conv)
			for n := range retries {
				timers.fire(t, n+1)
			}
			if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) || timers.count() != retries {
				t.Fatalf("rows %q, %d timers after the exit", got, timers.count())
			}
			if n := len(e.runner.turnsCopy()); n != 1 || e.crashes(t) != 1 {
				t.Fatalf("%d turns, %d crash errors", n, e.crashes(t))
			}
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
// the message fails and is not written again.
func TestAssistant_FailedWriteAfterTheExit(t *testing.T) {
	for name, answer := range map[string]error{"unreachable": assistant.ErrRunnerUnreachable, "no conversation": assistant.ErrNoConversation} {
		for _, live := range []string{"gone", "unknown"} {
			t.Run(name+", "+live, func(t *testing.T) {
				e := newAsvEnv(t)
				timers := &apTimers{}
				e.svc.afterFunc = timers.after
				conv := e.admin.UserID
				e.midTurn(t, conv)
				e.setOnSend(func(assistant.TurnRequest) error {
					e.runner.setLive(conv, false)
					e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone}, assistant.Event{Seq: 3, Type: assistant.EventProcessExited})
					e.waitPublished(t, conv, 3)
					if live == "unknown" {
						e.runner.mu.Lock()
						e.runner.liveErr = assistant.ErrRunnerUnreachable
						e.runner.mu.Unlock()
					}
					return answer
				})
				e.wait(t, conv, awtStep, "then this")
				e.waitRows(t, conv, "then this failed")
				e.waitFree(t, conv)
				e.runner.mu.Lock()
				e.runner.liveErr = nil
				e.runner.mu.Unlock()
				for n := range timers.count() {
					timers.fire(t, n+1)
				}
				if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) || e.lineOf(conv, 0) == "" {
					t.Fatalf("rows %q, line %q", got, e.lineOf(conv, 0))
				}
				if n := len(e.runner.turnsCopy()); n != 1 {
					t.Fatalf("%d turns", n)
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

// Nothing runs and the runner has no process whose events are read: no line can
// follow, so the message fails instead of waiting for ever, once the consumer has
// ended. A process of another epoch is not the chat's, so nothing is written to it.
func TestAssistant_WaitingWithNoProcessFails(t *testing.T) {
	for _, tc := range []struct {
		name              string
		restarted, listed bool
	}{{name: "gone"}, {name: "the runner restarted", restarted: true}, {name: "the runner restarted and lists one", restarted: true, listed: true}} {
		t.Run(tc.name, func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.firstTurn(t, conv)
			e.setOnSend(func(assistant.TurnRequest) error {
				e.wait(t, conv, awtStep, "then this")
				if tc.restarted {
					e.startOver(conv)
				}
				e.runner.setLive(conv, tc.listed)
				return assistant.ErrRunnerUnreachable
			})
			if _, err := e.svc.Send(context.Background(), e.admin, conv, "lost", nil); err == nil {
				t.Fatal("the send succeeded")
			}
			e.setOnSend(nil)
			e.svc.delivering.Wait()
			if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) {
				t.Fatalf("rows %q", got)
			}
			if tc.restarted {
				e.lose(conv, true)
			} else {
				e.emit(assistant.Event{Seq: 2, Type: assistant.EventProcessExited})
			}
			e.waitRows(t, conv, "then this failed")
			if n := len(e.runner.turnsCopy()); n != 1 || timers.count() != 0 {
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
	_ = e.repo.ClearWaiting(context.Background(), conv)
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
	// late makes a method that fails make its change all the same: the answer is
	// lost.
	late bool
	// hangs makes a method fail because its context ends, and with it every
	// later one on that context.
	hangs bool
	ended time.Time // the deadline of that context
	// failed counts the failures there were.
	failed int
	// onSession, when set, runs inside every SetSession, which the consumer calls
	// while it handles a session event.
	onSession func()
	// onCall, when set, runs before every query that these methods make, outside mu.
	onCall func()
}

func (r *waitingFailRepo) called() {
	if r.onCall != nil {
		r.onCall()
	}
}

func (e *asvEnv) failingRepo() *waitingFailRepo {
	r := &waitingFailRepo{asvRepo: e.repo, fail: map[string]int{}}
	e.svc.repo = r
	return r
}

// err is the error method fails with, if it does, and whether it makes its change
// first.
func (r *waitingFailRepo) err(ctx context.Context, method string) (late bool, err error) {
	r.called()
	r.mu.Lock()
	defer r.mu.Unlock()
	deadline, _ := ctx.Deadline()
	if !deadline.IsZero() && !deadline.After(r.ended) {
		return false, context.DeadlineExceeded
	}
	if r.fail[method] == 0 {
		return false, nil
	}
	r.fail[method]--
	r.failed++
	if r.hangs {
		r.ended = deadline
		return r.late, context.DeadlineExceeded
	}
	return r.late, errors.New("database down")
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
	if _, err := r.err(ctx, "list"); err != nil {
		return nil, err
	}
	return r.asvRepo.ListWaiting(ctx, conv)
}

// GetConversation fails as "conversation". It is no step to stop at (called): a read
// leaves nothing that the call after it doesn't find.
func (r *waitingFailRepo) GetConversation(ctx context.Context, id uuid.UUID) (*model.AssistantConversation, error) {
	r.mu.Lock()
	fails := r.fail["conversation"] > 0
	if fails {
		r.fail["conversation"]--
	}
	r.mu.Unlock()
	if fails {
		return nil, errors.New("database down")
	}
	return r.asvRepo.GetConversation(ctx, id)
}

func (r *waitingFailRepo) SetWaitingState(ctx context.Context, id uuid.UUID, state string, line *uuid.UUID) error {
	late, err := r.err(ctx, "set")
	if err == nil || late {
		_ = r.asvRepo.SetWaitingState(ctx, id, state, line)
	}
	return err
}

func (r *waitingFailRepo) AddWaiting(ctx context.Context, m *model.AssistantWaitingMessage, first bool) error {
	late, err := r.err(ctx, "add")
	if err == nil || late {
		_ = r.asvRepo.AddWaiting(ctx, m, first)
	}
	return err
}

func (r *waitingFailRepo) RequeueWaiting(ctx context.Context, m *model.AssistantWaitingMessage, first bool) (bool, error) {
	late, err := r.err(ctx, "requeue")
	if err != nil {
		if late {
			_, _ = r.asvRepo.RequeueWaiting(ctx, m, first)
		}
		return false, err
	}
	return r.asvRepo.RequeueWaiting(ctx, m, first)
}

func (r *waitingFailRepo) TakeWaiting(ctx context.Context, conv, line uuid.UUID) (*model.AssistantMessage, uuid.UUID, error) {
	if _, err := r.err(ctx, "take"); err != nil {
		return nil, uuid.Nil, err
	}
	return r.asvRepo.TakeWaiting(ctx, conv, line)
}

func (r *waitingFailRepo) DeleteWaiting(ctx context.Context, conv, id uuid.UUID) error {
	if _, err := r.err(ctx, "delete"); err != nil {
		return err
	}
	return r.asvRepo.DeleteWaiting(ctx, conv, id)
}

func (r *waitingFailRepo) FailWaiting(ctx context.Context, conv, except uuid.UUID) (bool, error) {
	if _, err := r.err(ctx, "fail"); err != nil {
		return false, err
	}
	return r.asvRepo.FailWaiting(ctx, conv, except)
}

func (r *waitingFailRepo) FailWaitingElsewhere(ctx context.Context, keep []uuid.UUID) error {
	if _, err := r.err(ctx, "elsewhere"); err != nil {
		return err
	}
	return r.asvRepo.FailWaitingElsewhere(ctx, keep)
}

func (r *waitingFailRepo) ClearWaiting(ctx context.Context, conv uuid.UUID) error {
	if _, err := r.err(ctx, "clear"); err != nil {
		return err
	}
	return r.asvRepo.ClearWaiting(ctx, conv)
}

func (r *waitingFailRepo) ListSentWaiting(ctx context.Context) ([]uuid.UUID, error) {
	if _, err := r.err(ctx, "sent"); err != nil {
		return nil, err
	}
	return r.asvRepo.ListSentWaiting(ctx)
}

func (r *waitingFailRepo) DeleteSentWaiting(ctx context.Context, conv uuid.UUID) error {
	if _, err := r.err(ctx, "unsent"); err != nil {
		return err
	}
	return r.asvRepo.DeleteSentWaiting(ctx, conv)
}

func (r *waitingFailRepo) ResetConversation(ctx context.Context, conv uuid.UUID) error {
	if _, err := r.err(ctx, "reset"); err != nil {
		return err
	}
	return r.asvRepo.ResetConversation(ctx, conv)
}

func (r *waitingFailRepo) AppendMessage(ctx context.Context, m *model.AssistantMessage) error {
	r.called()
	return r.asvRepo.AppendMessage(ctx, m)
}

func (r *waitingFailRepo) DeleteMessage(ctx context.Context, conv, id uuid.UUID) error {
	r.called()
	return r.asvRepo.DeleteMessage(ctx, conv, id)
}

func (r *waitingFailRepo) SetProgress(ctx context.Context, conv uuid.UUID, epoch string, seq int64) error {
	r.called()
	return r.asvRepo.SetProgress(ctx, conv, epoch, seq)
}

func (r *waitingFailRepo) SetSession(ctx context.Context, conv uuid.UUID, session string) error {
	r.mu.Lock()
	onSession := r.onSession
	r.mu.Unlock()
	if onSession != nil {
		onSession()
	}
	return r.asvRepo.SetSession(ctx, conv, session)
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
	// What freed the chat publishes it before it lets go of the view lock.
	view := e.svc.viewLock(conv)
	view.RLock()
	evs := e.published(conv)
	view.RUnlock()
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
	check := func(t *testing.T, e *asvEnv, repo *waitingFailRepo, timers *apTimers, conv uuid.UUID, turns int) {
		t.Helper()
		eventually(t, "the failure", func() bool {
			repo.mu.Lock()
			defer repo.mu.Unlock()
			return repo.fail["fail"] == 0 && repo.fail["list"] == 0
		})
		eventually(t, "the timer", func() bool { return timers.count() == 1 })
		timers.fire(t, 1)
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
			e, repo, timers, conv := handedEnv(t)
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
			check(t, e, repo, timers, conv, 2)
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
			check(t, e, repo, timers, conv, 1)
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

// The process's last events are handled while a message is written, so nothing is
// left to tell of it, and failing it fails.
func TestAssistant_FailWaitingFailsAfterTheWrite(t *testing.T) {
	e := newAsvEnv(t)
	repo, timers := e.failingRepo(), &apTimers{}
	e.svc.afterFunc = timers.after
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.setOnSend(func(assistant.TurnRequest) error {
		e.runner.setLive(conv, false)
		e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone}, assistant.Event{Seq: 3, Type: assistant.EventProcessExited})
		eventually(t, "the consumer's end", func() bool {
			e.svc.mu.Lock()
			defer e.svc.mu.Unlock()
			return e.svc.states[conv].consumer == nil
		})
		repo.set("fail", 1)
		return assistant.ErrNoConversation
	})
	e.wait(t, conv, awtStep, "then this")
	eventually(t, "the timer", func() bool { return timers.count() == 1 })
	repo.used(t)
	e.waitRows(t, conv, "then this failed")
	e.waitFree(t, conv)
	timers.fire(t, 1)
	if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) || timers.count() != 1 || len(e.runner.turnsCopy()) != 1 {
		t.Fatalf("rows %q, %d timers, %d turns", got, timers.count(), len(e.runner.turnsCopy()))
	}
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
			if got := e.lineOf(conv, 0); (got != "") != (tc.listed != assistant.LineCancelled) {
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

// startOver restarts the runner, which conv's event stream doesn't show yet.
func (e *asvEnv) startOver(conv uuid.UUID) {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	e.runner.live[conv], e.runner.epoch = false, "e2"
}

// onLive has f run, holding the runner's mutex, before each answer of Live. The
// consumer asks after each read that broke, and reads is how many it began.
func (e *asvEnv) onLive(f func(reads int)) {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	e.runner.onLive = func() {
		e.runner.mu.Lock()
		defer e.runner.mu.Unlock()
		f(len(e.runner.afters))
	}
}

// streamWith is a stream that has evs and stays open.
func streamWith(evs ...assistant.Event) chan assistant.Event {
	ch := make(chan assistant.Event, 64)
	for _, ev := range evs {
		ch <- ev
	}
	return ch
}

// lose breaks conv's event stream for good: the runner started over, or says
// that it knows no such conversation.
func (e *asvEnv) lose(conv uuid.UUID, restarted bool) {
	ch := e.streamOf(conv)
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	e.runner.live[conv] = false
	e.runner.streamErr = assistant.ErrNoConversation
	if restarted {
		e.runner.epoch, e.runner.streamErr = "e2", assistant.ErrRunnerUnreachable
	}
	close(ch)
}

// newStream has the next read of the runner's events find evs.
func (e *asvEnv) newStream(evs ...assistant.Event) {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	e.runner.stream, e.runner.streamErr = streamWith(evs...), nil
}

// crashes counts the crash errors of the transcript.
func (e *asvEnv) crashes(t *testing.T) int {
	t.Helper()
	n := 0
	for _, m := range e.repo.messages() {
		if m.Role == model.AssistantRoleError && content(t, m)["code"] == assistant.ErrCodeClaudeCrashed {
			n++
		}
	}
	return n
}

// keptEnv is a chat whose turn is only kept for "then this", which its free
// process was handed as the returned line. It has no events left to come.
func keptEnv(t *testing.T) (e *asvEnv, repo *waitingFailRepo, timers *apTimers, conv uuid.UUID, line string) {
	t.Helper()
	e, timers = newAsvEnv(t), &apTimers{}
	repo = e.failingRepo()
	e.svc.afterFunc = timers.after
	conv = e.admin.UserID
	e.midTurn(t, conv)
	e.wait(t, conv, awtAfter, "then this")
	e.svc.delivering.Wait() // so that only the turn's end starts one
	e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
	line = e.waitTurns(t, 2)[1].LineID
	e.svc.delivering.Wait()
	return e, repo, timers, conv, line
}

// The process reads the message it was handed and dies while its events lag,
// and more messages are accepted meanwhile, the first with the runner out of
// reach. However long the events take, no delivery fails the message: a Retry
// would send it twice. The consumer's end does, when the process is lost.
func TestAssistant_ProcessGoneBeforeItsEvents(t *testing.T) {
	for _, end := range []string{"the events come", "the runner restarted", "the runner knows nothing"} {
		t.Run(end, func(t *testing.T) {
			e, _, timers, conv, line := keptEnv(t)
			e.runner.setLive(conv, false)
			e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrNoConversation })
			asks := 0
			e.runner.mu.Lock()
			e.runner.onLive = func() {
				e.runner.mu.Lock()
				defer e.runner.mu.Unlock()
				if asks++; asks == 2 { // the first is the accept's own
					e.runner.liveErr = assistant.ErrRunnerUnreachable
				} else {
					e.runner.liveErr = nil
				}
			}
			e.runner.mu.Unlock()
			left := []string{"then this handed"}
			for _, text := range []string{"more", "still more"} {
				e.wait(t, conv, awtStep, text)
				e.svc.delivering.Wait()
				left = append(left, text+" held")
			}
			if timers.count() != 1 {
				t.Fatalf("%d timers, want the one of the runner out of reach", timers.count())
			}
			timers.fire(t, 1)
			e.svc.deliver(context.Background(), conv)
			if got := e.rows(conv); !slices.Equal(got, left) || timers.count() != 1 || !e.turnState(t, conv).inFlight {
				t.Fatalf("rows %q, %d timers, state %+v", got, timers.count(), e.turnState(t, conv))
			}
			texts, rows := "first", []string{"then this failed", "more failed", "still more failed"}
			if end == "the events come" {
				e.emit(started(3, line), assistant.Event{Seq: 4, Type: assistant.EventError, Code: assistant.ErrCodeClaudeCrashed},
					assistant.Event{Seq: 5, Type: assistant.EventTurnDone}, assistant.Event{Seq: 6, Type: assistant.EventProcessExited})
				texts, rows = "first, then this", rows[1:]
			} else {
				e.lose(conv, end == "the runner restarted")
			}
			e.waitRows(t, conv, rows...)
			e.waitFree(t, conv)
			if got := e.texts(t); got != texts || e.everFailed(t, conv, "then this") == (len(rows) == 2) {
				t.Fatalf("transcript %q, ever failed %v", got, e.everFailed(t, conv, "then this"))
			}
			if n := len(e.runner.turnsCopy()); n != 2 || e.crashes(t) != 1 {
				t.Fatalf("%d turns, %d crash errors", n, e.crashes(t))
			}
		})
	}
}

// The answer to the write is lost and the process gone: the message may have
// been read, which only the consumer can tell.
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
			e.waitRows(t, conv, "then this handed")
			e.svc.delivering.Wait()
			if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) || timers.count() != 0 {
				t.Fatalf("rows %q, %d timers", got, timers.count())
			}
			if !come {
				e.lose(conv, true)
				e.waitRows(t, conv, "then this failed")
				e.waitFree(t, conv)
				return
			}
			e.emit(started(2, e.lineOf(conv, 0)), assistant.Event{Seq: 3, Type: assistant.EventTurnDone},
				assistant.Event{Seq: 4, Type: assistant.EventProcessExited})
			e.waitRows(t, conv)
			e.waitFree(t, conv)
			if got := e.texts(t); got != "first, then this" || e.everFailed(t, conv, "then this") {
				t.Fatalf("transcript %q, ever failed %v", got, e.everFailed(t, conv, "then this"))
			}
		})
	}
}

// A write gets no answer, and arrives once the runner has said that it does not
// list the line: to the failed write, or, when taking the message back failed, to
// the retry that settles it. The message is written once more under the same line,
// which the runner writes only once.
func TestAssistant_WriteArrivesLate(t *testing.T) {
	for _, settles := range []bool{false, true} {
		t.Run(fmt.Sprintf("the retry settles it %v", settles), func(t *testing.T) {
			e := newAsvEnv(t)
			repo, timers := e.failingRepo(), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			e.svc.delivering.Wait()      // else the one its start began may write the message again
			state, arrives := awtHeld, 1 // after which of the runner's answers
			if settles {
				state, arrives = awtHanded, 2
			}
			var written []string
			answers := 0 // since the first write
			e.setOnSend(func(req assistant.TurnRequest) error {
				e.runner.mu.Lock()
				defer e.runner.mu.Unlock()
				if written = append(written, req.LineID); len(written) > 1 {
					return nil
				}
				if settles {
					repo.set("set", 1)
				}
				e.runner.afterLive = func() {
					e.runner.mu.Lock()
					defer e.runner.mu.Unlock()
					if answers++; answers == arrives {
						e.runner.give(conv, req.LineID, assistant.LineQueued)
					}
				}
				return assistant.ErrRunnerUnreachable
			})
			e.wait(t, conv, awtStep, "then this")
			e.svc.delivering.Wait()
			repo.used(t)
			if got := e.rows(conv); !slices.Equal(got, []string{"then this " + state}) || timers.count() != 1 {
				t.Fatalf("rows %q, %d timers", got, timers.count())
			}
			timers.fire(t, 1)
			e.waitRows(t, conv, "then this handed")
			e.runner.mu.Lock()
			lines := len(e.runner.lines[conv])
			e.runner.mu.Unlock()
			if len(written) != 2 || written[0] != written[1] || lines != 2 || e.lineOf(conv, 0) != written[0] {
				t.Fatalf("written as %q, now %q; the process was given %d lines, want the opening one and this", written, e.lineOf(conv, 0), lines)
			}
			e.emit(started(2, written[0]), assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
			e.waitRows(t, conv)
			e.waitFree(t, conv)
			if got := e.texts(t); got != "first, then this" || e.everFailed(t, conv, "then this") || timers.count() != 1 {
				t.Fatalf("transcript %q, ever failed %v, %d timers", got, e.everFailed(t, conv, "then this"), timers.count())
			}
		})
	}
}

// The runner starts over while the consumer is held up on an event, and a
// delivery comes before it reads on. What it has yet to handle may tell that the
// message was read, so the delivery leaves the message to it.
func TestAssistant_RunnerRestartsBeforeTheEventsAreHandled(t *testing.T) {
	for _, read := range []bool{true, false} {
		t.Run(fmt.Sprintf("read %v", read), func(t *testing.T) {
			e, repo, timers, conv, line := keptEnv(t)
			held, release := make(chan struct{}), make(chan struct{})
			repo.mu.Lock()
			repo.onSession = func() { close(held); <-release }
			repo.mu.Unlock()
			e.emit(assistant.Event{Seq: 3, Type: assistant.EventSession, SessionID: "s1"})
			<-held
			e.startOver(conv)
			asked := make(chan struct{})
			e.runner.mu.Lock()
			e.runner.afterLive = sync.OnceFunc(func() { close(asked) })
			e.runner.mu.Unlock()
			e.svc.startDeliver(conv)
			<-asked
			close(release)
			e.svc.delivering.Wait()
			if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) || timers.count() != 0 {
				t.Fatalf("rows %q, %d timers", got, timers.count())
			}
			texts, rows := "first", []string{"then this failed"}
			if read {
				e.emit(started(4, line))
				texts, rows = "first, then this", nil
				e.waitRows(t, conv)
				e.svc.delivering.Wait()
			}
			e.lose(conv, true)
			e.waitRows(t, conv, rows...)
			e.waitFree(t, conv)
			if got := e.texts(t); got != texts || e.everFailed(t, conv, "then this") == read {
				t.Fatalf("transcript %q, ever failed %v", got, e.everFailed(t, conv, "then this"))
			}
			if n := len(e.runner.turnsCopy()); n != 2 || e.crashes(t) != 1 {
				t.Fatalf("%d turns, %d crash errors", n, e.crashes(t))
			}
		})
	}
}

// The answer to a write is lost with the runner out of reach, the process reads
// the message and dies, and the message is written again, under the same line,
// before the events come: by the timer or by the accept of another message. The
// runner's "no such conversation" says nothing about the first write.
func TestAssistant_ProcessGoneBeforeTheSecondWrite(t *testing.T) {
	for _, by := range []string{"timer", "accept"} {
		for _, end := range []string{"the events come", "a crash is declared", "the runner restarted"} {
			t.Run(by+", "+end, func(t *testing.T) {
				e, timers := newAsvEnv(t), &apTimers{}
				e.svc.afterFunc = timers.after
				conv := e.admin.UserID
				e.midTurn(t, conv)
				var written []string // the lines of "then this"
				answer := func(liveErr, err error) {
					e.setOnSend(func(req assistant.TurnRequest) error {
						e.runner.mu.Lock()
						defer e.runner.mu.Unlock()
						if req.Text == "then this" {
							written = append(written, req.LineID)
						}
						e.runner.liveErr = liveErr
						return err
					})
				}
				answer(assistant.ErrRunnerUnreachable, assistant.ErrRunnerUnreachable)
				e.wait(t, conv, awtStep, "then this")
				e.svc.delivering.Wait()
				line := e.lineOf(conv, 0)
				if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) || !slices.Equal(written, []string{line}) || timers.count() != 1 {
					t.Fatalf("rows %q, line %q, written %q, %d timers", got, line, written, timers.count())
				}

				// It has read the line; its events are still the runner's.
				e.runner.setLive(conv, false)
				if end == "the runner restarted" {
					e.startOver(conv)
				}
				e.runner.mu.Lock()
				e.runner.liveErr = nil
				e.runner.mu.Unlock()
				answer(nil, assistant.ErrNoConversation)
				e.wait(t, conv, awtStep, "more")
				e.svc.delivering.Wait()
				if len(written) != 1 {
					t.Fatalf("written %q by the delivery that asked the runner", written)
				}
				others := []string{"more"}
				if by == "timer" {
					timers.fire(t, 1)
				} else {
					e.wait(t, conv, awtStep, "still more")
					e.svc.delivering.Wait()
					others = append(others, "still more")
				}

				failed := []string{"then this failed"}
				left := []string{"then this handed"}
				for _, text := range others {
					failed, left = append(failed, text+" failed"), append(left, text+" held")
				}
				texts := "first"
				if got := e.rows(conv); !slices.Equal(got, left) || !slices.Equal(written, []string{line, line}) || timers.count() != 1 {
					t.Fatalf("rows %q, line %q, written %q, %d timers", got, line, written, timers.count())
				}
				switch end {
				case "the events come":
					e.emit(started(2, line), assistant.Event{Seq: 3, Type: assistant.EventError, Code: assistant.ErrCodeClaudeCrashed},
						assistant.Event{Seq: 4, Type: assistant.EventTurnDone}, assistant.Event{Seq: 5, Type: assistant.EventProcessExited})
					texts, failed = "first, then this", failed[1:]
				default:
					e.lose(conv, end == "the runner restarted")
				}
				e.waitRows(t, conv, failed...)
				e.waitFree(t, conv)
				if got := e.texts(t); got != texts || e.everFailed(t, conv, "then this") != (texts == "first") {
					t.Fatalf("transcript %q, ever failed %v", got, e.everFailed(t, conv, "then this"))
				}
				if n := len(e.runner.turnsCopy()); n != 1 || len(written) != 2 || e.crashes(t) != 1 {
					t.Fatalf("%d turns, written %q, %d crash errors", n, written, e.crashes(t))
				}
			})
		}
	}
}

// A plain send right after a crash starts a new process, which must not be
// given the message the lost one had.
func TestAssistant_PlainSendAfterACrash(t *testing.T) {
	e, _, timers, conv, _ := keptEnv(t)
	e.lose(conv, true)
	eventually(t, "the chat idle", func() bool { return !e.turnState(t, conv).inFlight })
	if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) {
		t.Fatalf("the chat reads idle with rows %q", got)
	}
	e.newStream()
	m := e.send(t, conv, "again")
	e.emit(started(1, m.ID.String()), assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
	e.waitFree(t, conv)
	e.svc.deliver(context.Background(), conv)
	turns := e.waitTurns(t, 3)
	if turns[2].Text != "again" || timers.count() != 0 || e.crashes(t) != 1 {
		t.Fatalf("turns %+v, %d timers, %d crash errors", turns, timers.count(), e.crashes(t))
	}
}

// The stream breaks and the process ends before it is read again: the runner
// still has the last events, so nothing crashed.
func TestAssistant_StreamBreaksBeforeTheExit(t *testing.T) {
	for _, more := range []bool{false, true} {
		t.Run(fmt.Sprintf("the next read breaks too %v", more), func(t *testing.T) {
			e, _, _, conv, line := keptEnv(t)
			rest := []assistant.Event{started(3, line), {Seq: 4, Type: assistant.EventTextDone, Text: "the reply"},
				{Seq: 5, Type: assistant.EventTurnDone}, {Seq: 6, Type: assistant.EventProcessExited}}
			e.runner.setLive(conv, false)
			old := e.streamOf(conv)
			if more {
				e.runner.mu.Lock()
				e.runner.streamErr = assistant.ErrRunnerUnreachable
				e.runner.mu.Unlock()
				e.onLive(func(reads int) {
					if reads == 4 {
						e.runner.stream, e.runner.streamErr = streamWith(rest...), nil
					}
				})
				close(old)
			} else {
				e.newStream(rest...)
				close(old)
			}
			e.waitRows(t, conv)
			e.waitFree(t, conv)
			if got := e.texts(t); got != "first, then this" || e.everFailed(t, conv, "then this") || e.crashes(t) != 0 {
				t.Fatalf("transcript %q, ever failed %v, %d crash errors", got, e.everFailed(t, conv, "then this"), e.crashes(t))
			}
			msgs := e.repo.messages()
			if last := msgs[len(msgs)-1]; content(t, last)["text"] != "the reply" {
				t.Fatalf("the transcript ends in %s", last.Content)
			}
		})
	}
}

// The process is gone and its next event can't be read, however often: after
// five reads in a row that brought nothing it counts as a crash. An event starts
// the count again, and a read counts only when the runner then says, in the same
// epoch, that the process is gone. A new process starts it again too.
func TestAssistant_LastEventsCannotBeRead(t *testing.T) {
	bad := errors.New("decoding runner event")
	unanswered := 0
	for _, tc := range []struct {
		name   string
		onLive func(e *asvEnv, conv uuid.UUID, reads int)
		reads  int // the one that broke, then those for the last events
	}{
		{"nothing comes", func(*asvEnv, uuid.UUID, int) {}, 1 + 5},
		{"one event comes", func(e *asvEnv, _ uuid.UUID, reads int) {
			if reads == 4 {
				e.runner.stream = streamWith(assistant.Event{Seq: 3, Type: assistant.EventTextDelta, Text: "so"})
				close(e.runner.stream)
			}
		}, 5 + 5},
		{"the runner is out of reach after the third", func(e *asvEnv, _ uuid.UUID, reads int) {
			e.runner.liveErr = nil
			if reads == 3 && unanswered < 4 {
				unanswered++
				e.runner.liveErr = assistant.ErrRunnerUnreachable
			}
		}, 1 + 5},
		{"another process ran meanwhile", func(e *asvEnv, conv uuid.UUID, reads int) {
			e.runner.live[conv] = reads == 4
		}, 5 + 5},
		{"a send starts another process at the fifth", func(e *asvEnv, conv uuid.UUID, reads int) {
			if reads == 6 {
				e.svc.mu.Lock()
				e.svc.states[conv].restart = true
				e.svc.mu.Unlock()
			}
		}, 7 + 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _, conv, _ := keptEnv(t)
			e.runner.setLive(conv, false)
			e.runner.mu.Lock()
			e.runner.streamErr = bad
			e.runner.mu.Unlock()
			e.onLive(func(reads int) { tc.onLive(e, conv, reads) })
			close(e.streamOf(conv))
			e.waitRows(t, conv, "then this failed")
			e.waitFree(t, conv)
			e.runner.mu.Lock()
			reads := len(e.runner.afters)
			e.runner.mu.Unlock()
			if reads != tc.reads || e.crashes(t) != 1 {
				t.Fatalf("%d reads, want %d; %d crash errors", reads, tc.reads, e.crashes(t))
			}
		})
	}
}

// holdLive holds the next answer of Live from when asked closes until release
// is closed, and then has it fail when fails is set. Other calls are answered.
func (e *asvEnv) holdLive(fails bool) (asked, release chan struct{}) {
	asked, release = make(chan struct{}), make(chan struct{})
	set := func(err error) {
		e.runner.mu.Lock()
		defer e.runner.mu.Unlock()
		e.runner.liveErr = err
	}
	var held atomic.Bool
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	e.runner.onLive = func() {
		if !held.CompareAndSwap(false, true) {
			return
		}
		close(asked)
		<-release
		if fails {
			e.runner.mu.Lock()
			e.runner.afterLive = sync.OnceFunc(func() { set(nil) })
			e.runner.mu.Unlock()
			set(assistant.ErrRunnerUnreachable)
		}
	}
	return asked, release
}

// The runner starts over while the consumer of an idle chat can't reach it, and a
// plain send whose answer is lost starts a process of the chat there. That
// process's stream would stay open and bring the consumer nothing, so it is never
// opened: the consumer ends, and with it a message that waited for the send.
func TestAssistant_NoStreamOfAnotherEpoch(t *testing.T) {
	for _, late := range []bool{false, true} { // whether the message is stored once the send has failed
		t.Run(fmt.Sprintf("stored after the send %v", late), func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.firstTurn(t, conv)
			asked, release := e.holdLive(true)
			old := e.streamOf(conv)
			e.runner.mu.Lock()
			e.runner.streamErr = assistant.ErrRunnerUnreachable
			e.runner.mu.Unlock()
			close(old)
			<-asked // the consumer asks, and will hear that nobody answers

			e.startOver(conv)
			e.newStream()
			accepted, accept := make(chan struct{}), make(chan struct{})
			e.setOnSend(func(assistant.TurnRequest) error {
				if late {
					var stores chan struct{}
					stores, accept = e.holdLive(false)
					go func() {
						defer close(accepted)
						e.wait(t, conv, awtStep, "then this")
					}()
					<-stores
				} else {
					e.wait(t, conv, awtStep, "then this")
					close(accepted)
				}
				e.runner.setLive(conv, true)
				return assistant.ErrRunnerUnreachable
			})
			if _, err := e.svc.Send(context.Background(), e.admin, conv, "lost", nil); err == nil {
				t.Fatal("the send succeeded")
			}
			if late {
				close(accept)
			}
			<-accepted
			e.svc.delivering.Wait()
			if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) || e.turnState(t, conv).inFlight != late {
				t.Fatalf("rows %q, state %+v", got, e.turnState(t, conv))
			}
			close(release)

			e.waitRows(t, conv, "then this failed")
			e.waitFree(t, conv)
			crashes := 0
			if late {
				crashes = 1 // the turn was in flight for it
			}
			e.runner.mu.Lock()
			reads := len(e.runner.afters)
			e.runner.mu.Unlock()
			if n := len(e.runner.turnsCopy()); n != 1 || reads != 1 || timers.count() != 0 || e.crashes(t) != crashes {
				t.Fatalf("%d turns, %d reads, %d timers, %d crash errors", n, reads, timers.count(), e.crashes(t))
			}
		})
	}
}

// The runner still lists the process after the break, and starts over, with a new
// process of the chat, before the consumer's pause is over: an answer from before
// the pause opens no stream. Nor does a send that had asked the consumer to read
// on, since its process went with the epoch.
func TestAssistant_RunnerStartsOverDuringThePause(t *testing.T) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("a send's process follows %v", restart), func(t *testing.T) {
			e := newAsvEnv(t)
			conv := e.admin.UserID
			e.firstTurn(t, conv)
			old := e.streamOf(conv)
			e.svc.mu.Lock()
			e.svc.states[conv].restart = restart
			e.svc.mu.Unlock()
			e.runner.mu.Lock()
			e.runner.streamErr = assistant.ErrRunnerUnreachable
			e.runner.afterLive = sync.OnceFunc(func() {
				e.startOver(conv)
				e.runner.setLive(conv, true)
				e.newStream()
			})
			e.runner.mu.Unlock()
			close(old)
			eventually(t, "the consumer's end", func() bool {
				e.svc.mu.Lock()
				defer e.svc.mu.Unlock()
				return e.svc.states[conv].consumer == nil
			})
			e.runner.mu.Lock()
			defer e.runner.mu.Unlock()
			if reads := len(e.runner.afters); reads != 1 {
				t.Fatalf("%d reads, the last of another epoch", reads)
			}
		})
	}
}

// The runner is out of reach for several pauses and comes back as it was: what
// it reported meanwhile is read then, and nothing fails.
func TestAssistant_RunnerComesBack(t *testing.T) {
	for _, gone := range []bool{false, true} {
		t.Run(fmt.Sprintf("the process ended meanwhile %v", gone), func(t *testing.T) {
			e, _, timers, conv, line := keptEnv(t)
			missed := []assistant.Event{started(3, line), {Seq: 4, Type: assistant.EventTextDone, Text: "the reply"}, {Seq: 5, Type: assistant.EventTurnDone}}
			if gone {
				missed = append(missed, assistant.Event{Seq: 6, Type: assistant.EventProcessExited})
			}
			e.runner.mu.Lock()
			e.runner.streamErr = assistant.ErrRunnerUnreachable
			e.runner.live[conv] = !gone
			e.runner.mu.Unlock()
			asks, readsMeanwhile := 0, 0
			e.onLive(func(reads int) {
				e.runner.liveErr = assistant.ErrRunnerUnreachable
				if asks++; asks == 5 {
					readsMeanwhile = reads
					e.runner.stream, e.runner.streamErr = streamWith(missed...), nil
				}
				if asks >= 5 {
					e.runner.liveErr = nil
				}
			})
			close(e.streamOf(conv))
			e.waitRows(t, conv)
			e.waitPublished(t, conv, missed[len(missed)-1].Seq)
			e.waitFree(t, conv)
			if got := e.texts(t); got != "first, then this" || e.everFailed(t, conv, "then this") || e.crashes(t) != 0 || timers.count() != 0 {
				t.Fatalf("transcript %q, ever failed %v, %d crash errors, %d timers", got, e.everFailed(t, conv, "then this"), e.crashes(t), timers.count())
			}
			msgs := e.repo.messages()
			if last := msgs[len(msgs)-1]; content(t, last)["text"] != "the reply" {
				t.Fatalf("the transcript ends in %s", last.Content)
			}
			e.runner.mu.Lock()
			defer e.runner.mu.Unlock()
			if readsMeanwhile != 1 || e.runner.afters[len(e.runner.afters)-1] != 2 {
				t.Fatalf("%d reads by the time the runner answered, then from %v", readsMeanwhile, e.runner.afters)
			}
		})
	}
}

// A runner that ends the stream each time without the exit has lost it.
func TestAssistant_StreamEndsWithNothing(t *testing.T) {
	e, _, _, conv, _ := keptEnv(t)
	e.runner.setLive(conv, false)
	close(e.streamOf(conv))
	e.waitRows(t, conv, "then this failed")
	e.waitFree(t, conv)
	if n := e.crashes(t); n != 1 {
		t.Fatalf("%d crash errors", n)
	}
}

// Failing the messages of an ended process fails, and a plain send comes before
// the retry: it settles them first, or a new process would be given a message
// the old one may have read.
func TestAssistant_PlainSendBeforeTheRetry(t *testing.T) {
	for _, crashed := range []bool{true, false} {
		for _, again := range []bool{false, true} { // whether the send's own try fails
			t.Run(fmt.Sprintf("crashed %v, again %v", crashed, again), func(t *testing.T) {
				e, repo, timers, conv, _ := keptEnv(t)
				repo.set("fail", 1)
				if crashed {
					e.lose(conv, true)
				} else {
					e.runner.setLive(conv, false)
					e.emit(assistant.Event{Seq: 3, Type: assistant.EventProcessExited})
				}
				eventually(t, "the timer", func() bool { return timers.count() == 1 })
				e.waitFree(t, conv)
				if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) {
					t.Fatalf("rows %q", got)
				}
				e.newStream()
				turns := 3
				if again {
					turns = 2
					repo.set("fail", 1)
					if _, err := e.svc.Send(context.Background(), e.admin, conv, "again", nil); err == nil {
						t.Fatal("a send went out with a message unsettled")
					}
					if got := e.texts(t); got != "first" || e.turnState(t, conv).inFlight {
						t.Fatalf("transcript %q, state %+v", got, e.turnState(t, conv))
					}
				} else {
					e.send(t, conv, "again")
					if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) {
						t.Fatalf("rows %q after the send", got)
					}
				}
				timers.fire(t, 1)
				e.waitRows(t, conv, "then this failed")
				repo.used(t)
				if got := e.runner.turnsCopy(); len(got) != turns || got[len(got)-1].Text == "then this" && turns == 3 {
					t.Fatalf("turns %+v", got)
				}
			})
		}
	}
}

// downWaitingRepo fails every read of the waiting messages.
type downWaitingRepo struct{ AssistantRepo }

func (downWaitingRepo) ListWaiting(context.Context, uuid.UUID) ([]model.AssistantWaitingMessage, error) {
	return nil, errors.New("database down")
}

func (downWaitingRepo) TakeWaiting(context.Context, uuid.UUID, uuid.UUID) (*model.AssistantMessage, uuid.UUID, error) {
	return nil, uuid.Nil, errors.New("database down")
}

// handle counts an event in delivering by mayDeliver, before it has applied it,
// so mayDeliver must say yes wherever stepWaiting can then ask for a delivery.
func TestAssistant_MayDeliverCoversStepWaiting(t *testing.T) {
	// Every event type of the assistant package, and whether an event of it can
	// ask for a delivery when the turn does not end with it.
	types := map[assistant.EventType]bool{
		assistant.EventSession:           false,
		assistant.EventTextDelta:         false,
		assistant.EventTextDone:          false,
		assistant.EventToolStarted:       false,
		assistant.EventToolFinished:      false,
		assistant.EventApprovalRequested: false,
		assistant.EventApprovalResolved:  true,
		assistant.EventTurnDone:          true,
		assistant.EventError:             false,
		assistant.EventProcessExited:     false,
		assistant.EventLine:              true,
		assistant.EventIdle:              true,
		assistant.EventUserMessage:       false,
		assistant.EventWaiting:           false,
	}

	// One service finds a message waiting, the other can't read the list.
	e := newAsvEnv(t)
	conv := uuid.New()
	held := &model.AssistantWaitingMessage{ID: uuid.New(), ConversationID: conv, Mode: awtAfter, State: awtHeld}
	if err := e.repo.AddWaiting(context.Background(), held, false); err != nil {
		t.Fatal(err)
	}
	down := e.newService(t, downWaitingRepo{e.repo}, e.runner, zerolog.Nop())
	services := []struct {
		name string
		svc  *AssistantService
	}{{"a message waits", e.svc}, {"the list can't be read", down}}

	line := uuid.NewString()
	for typ, asks := range types {
		asked := false // without the turn's end
		for _, s := range services {
			for _, state := range []string{"", assistant.LineQueued, assistant.LineStarted, assistant.LineCancelled, assistant.LineEnded} {
				for _, flags := range [][3]bool{ // busy, opening, ends
					{false, false, false}, {false, false, true}, {false, true, false}, {false, true, true},
					{true, false, false}, {true, false, true}, {true, true, false}, {true, true, true},
				} {
					busy, opening, ends := flags[0], flags[1], flags[2]
					ev := assistant.Event{Type: typ, LineID: line, State: state, Busy: busy}
					if !s.svc.stepWaiting(context.Background(), conv, ev, opening, ends).next {
						continue
					}
					asked = asked || !ends
					if !mayDeliver(ev, ends) {
						t.Errorf("%s: %s (state %q, busy %v, opening %v, ends %v) asks for a delivery that mayDeliver does not foresee",
							s.name, typ, state, busy, opening, ends)
					}
				}
			}
		}
		if asked != asks {
			t.Errorf("%s: asks for a delivery without the turn's end = %v, want %v", typ, asked, asks)
		}
	}
}
