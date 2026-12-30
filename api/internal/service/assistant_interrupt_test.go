package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// The orders in which an interrupt's answer, the events and a person's other
// actions can come. What each route does when nothing races is the handler tests'.

// --- harness ---

func (e *asvEnv) setOnInterrupt(f func(cancelQueued bool) (assistant.InterruptResult, error)) {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	e.runner.onInterrupt = f
}

// interruptsCopy is the cancelQueued of each interrupt so far.
func (e *asvEnv) interruptsCopy() []bool {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	return slices.Clone(e.runner.interrupts)
}

// interrupted stops conv's turn at the runner, as its default answer does.
func (e *asvEnv) interrupted(conv uuid.UUID, cancelQueued bool) assistant.InterruptResult {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	return stopTurn(e.runner.lines[conv], cancelQueued)
}

func cancelled(seq int64, line string) assistant.Event {
	return assistant.Event{Seq: seq, Type: assistant.EventLine, LineID: line, State: assistant.LineCancelled}
}

// kill is a process the runner killed for an interrupt: it lets go of it and
// reports, in one step, evs and then the end, as the next three events.
func (e *asvEnv) kill(conv uuid.UUID, seq int64, evs ...assistant.Event) assistant.InterruptResult {
	e.runner.mu.Lock()
	for _, ev := range evs {
		followLines(e.runner.lines[conv], ev)
	}
	e.runner.live[conv] = false
	e.runner.mu.Unlock()
	n := seq + int64(len(evs))
	for _, ev := range append(evs, assistant.Event{Seq: n, Type: assistant.EventTextDone, Stopped: true},
		assistant.Event{Seq: n + 1, Type: assistant.EventTurnDone, Stopped: true}, assistant.Event{Seq: n + 2, Type: assistant.EventProcessExited}) {
		e.streamOf(conv) <- ev
	}
	return assistant.InterruptResult{Interrupted: true, Killed: true}
}

// waitID is the id of conv's waiting message i.
func (e *asvEnv) waitID(conv uuid.UUID, i int) uuid.UUID {
	e.repo.mu.Lock()
	defer e.repo.mu.Unlock()
	return e.repo.waitingOf(conv)[i].ID
}

// sent is how often the runner took text.
func (e *asvEnv) sent(text string) int {
	n := 0
	for _, turn := range e.runner.turnsCopy() {
		if strings.HasSuffix(turn.Text, text) {
			n++
		}
	}
	return n
}

// shown is the text and state of each waiting message in conv's view.
func (e *asvEnv) shown(t *testing.T, conv uuid.UUID) []string {
	t.Helper()
	v, err := e.svc.Conversation(context.Background(), e.admin, conv, nil, 50)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, w := range v.Waiting {
		out = append(out, w.Text+" "+w.State)
	}
	return out
}

// failedEnv is an idle chat with a live process whose predecessor ended before it
// read "then this".
func failedEnv(t *testing.T) (e *asvEnv, repo *waitingFailRepo, timers *apTimers, conv, failed uuid.UUID) {
	t.Helper()
	e, repo, timers, conv = handedEnv(t)
	e.crash(conv, 2)
	e.waitRows(t, conv, "then this failed")
	e.waitFree(t, conv)
	m := e.send(t, conv, "meanwhile")
	e.emit(started(5, m.ID.String()), assistant.Event{Seq: 6, Type: assistant.EventTurnDone})
	e.waitPublished(t, conv, 6)
	e.waitFree(t, conv)
	return e, repo, timers, conv, e.waitID(conv, 0)
}

// --- what an interrupt drops ---

// The line a now drops is held again and written under a new id, whatever tells
// of it, and whatever fails while it is told.
func TestAssistant_NowTakesTheLineBack(t *testing.T) {
	for _, tc := range []struct {
		name  string
		fails string // the repository method that fails once, as the first teller is heard
		lost  bool   // the interrupt's answer is lost, so only the event or the runner's list tells
		event bool   // the event is told
	}{
		{name: "the answer"},
		{name: "the event, the answer lost", lost: true, event: true},
		{name: "the answer, the list unread", fails: "list"},
		{name: "the answer, the row not set", fails: "set"},
		{name: "the event, the row not set", fails: "set", lost: true, event: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, repo, timers, conv := handedEnv(t)
			dropped := e.lineOf(conv, 0)
			e.setOnInterrupt(func(cancelQueued bool) (assistant.InterruptResult, error) {
				res := e.interrupted(conv, cancelQueued)
				if tc.lost {
					return assistant.InterruptResult{}, assistant.ErrRunnerUnreachable
				}
				if tc.fails != "" {
					repo.set(tc.fails, 1)
				}
				return res, nil
			})
			e.wait(t, conv, awtNow, "at once")
			if tc.event {
				if got := e.rows(conv); !slices.Equal(got, []string{"at once held", "then this handed"}) {
					t.Fatalf("rows %q before the event", got)
				}
				if tc.fails != "" {
					repo.set(tc.fails, 1)
				}
				e.emit(cancelled(2, dropped))
			}
			for n := range timers.count() {
				timers.fire(t, n+1)
			}
			line := e.waitTurns(t, 3)[2].LineID
			repo.used(t)
			e.waitRows(t, conv, "at once handed", "then this held")
			e.emit(started(3, line))
			turns := e.waitTurns(t, 4)
			if turns[2].Text != "at once" || turns[3].Text != "then this" || turns[3].LineID == dropped {
				t.Fatalf("turns %+v", turns[2:])
			}
			if e.everFailed(t, conv, "then this") {
				t.Fatal("published as failed")
			}
		})
	}
}

// A message whose write got no answer: no tab may offer to cancel it, and once a
// now has dropped its line it goes under a new one.
func TestAssistant_NowDropsAWriteInDoubt(t *testing.T) {
	e, timers := newAsvEnv(t), &apTimers{}
	e.svc.afterFunc = timers.after // never fired
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrRunnerUnreachable })
	e.wait(t, conv, awtStep, "then this")
	e.svc.delivering.Wait()
	e.setOnSend(nil)
	line := e.lineOf(conv, 0)
	if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) || line == "" {
		t.Fatalf("rows %q as %q", got, line)
	}
	if got := e.shown(t, conv); !slices.Equal(got, []string{"then this handed"}) || !strings.Contains(string(e.lastWaiting(t, conv).Waiting), awtHanded) {
		t.Fatalf("shown %q, published %s", got, e.lastWaiting(t, conv).Waiting)
	}
	if err := e.svc.CancelWaiting(context.Background(), e.admin, conv, e.waitID(conv, 0)); errKey(err) != "assistant_message_not_held" {
		t.Fatalf("cancel: %v", err)
	}
	// It arrives after all, and the interrupt drops it.
	e.runner.mu.Lock()
	e.runner.lines[conv] = append(e.runner.lines[conv], assistant.LiveLine{ID: line, State: assistant.LineQueued})
	e.runner.mu.Unlock()
	e.wait(t, conv, awtNow, "at once")
	e.waitRows(t, conv, "at once handed", "then this held")
	if got := e.lineOf(conv, 1); got != "" {
		t.Fatalf("it kept the dropped line %q", got)
	}
}

// An approval's end is told after the interrupt's answer: the now goes then.
func TestAssistant_NowWhileAnApprovalWaits(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.emit(assistant.Event{Seq: 2, Type: assistant.EventApprovalRequested, ApprovalID: "a1", Tool: "update_items"})
	e.waitPublished(t, conv, 2)
	if w := e.wait(t, conv, awtNow, "at once"); w.State != awtHeld {
		t.Fatalf("answered %+v", w)
	}
	e.emit(assistant.Event{Seq: 3, Type: assistant.EventApprovalResolved, ApprovalID: "a1", Outcome: assistant.OutcomeCancelled})
	e.waitTurns(t, 2)
	if got := e.interruptsCopy(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("interrupts %v", got)
	}
}

// --- when the turn ends first ---

// The turn ends between the click and the interrupt: nothing is stopped, and no
// other delivery hands a message over in between.
func TestAssistant_TurnEndsBeforeTheInterrupt(t *testing.T) {
	for _, now := range []bool{false, true} {
		t.Run(fmt.Sprintf("a now %v", now), func(t *testing.T) {
			e := newAsvEnv(t)
			conv := e.admin.UserID
			e.midTurn(t, conv)
			e.wait(t, conv, awtAfter, "later")
			e.svc.delivering.Wait()
			lock := e.svc.convLock(conv)
			lock.Lock()
			done := make(chan bool)
			go func() {
				defer close(done)
				if now {
					e.wait(t, conv, awtNow, "at once")
				} else if ok, err := e.svc.Interrupt(context.Background(), e.admin, conv); ok || err != nil {
					t.Errorf("interrupted %v, %v", ok, err)
				}
			}()
			eventually(t, "the click", func() bool {
				e.svc.mu.Lock()
				defer e.svc.mu.Unlock()
				return e.svc.states[conv].interrupting()
			})
			e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
			e.waitPublished(t, conv, 2)
			e.svc.deliverLocked(context.Background(), conv) // as a delivery that was first to the lock
			if n := len(e.runner.turnsCopy()); n != 1 {
				t.Fatalf("%d turns while the interrupt was to come", n)
			}
			lock.Unlock()
			<-done
			want := "later"
			if now {
				want = "at once"
			}
			if got := e.waitTurns(t, 2)[1]; got.Text != want {
				t.Fatalf("turn %+v", got)
			}
			// The runner answers a Stop of a free process with false, but a now
			// must ask for none: it would drop what waits.
			if n := len(e.interruptsCopy()); now && n != 0 {
				t.Fatalf("%d interrupts of a turn that was over", n)
			}
		})
	}
}

// A Stop that waits for the lock while its turn ends and another begins stops
// neither.
func TestAssistant_StopIsOfItsOwnTurn(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	lock := e.svc.convLock(conv)
	lock.Lock()
	done := make(chan bool)
	go func() {
		ok, _ := e.svc.Interrupt(context.Background(), e.admin, conv)
		done <- ok
	}()
	eventually(t, "the click", func() bool {
		e.svc.mu.Lock()
		defer e.svc.mu.Unlock()
		return e.svc.states[conv].stopping
	})
	e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
	e.waitPublished(t, conv, 2)
	c := &assistantConv{id: conv, user: conv}
	if _, err := e.svc.sendLocked(context.Background(), e.admin, c, &renderedTurn{content: assistantUserContent{Text: "second"}, line: "second"}, nil); err != nil {
		t.Fatal(err)
	}
	lock.Unlock()
	if <-done || len(e.interruptsCopy()) != 0 {
		t.Fatalf("interrupts %v", e.interruptsCopy())
	}
}

// A now that comes while a Stop is out follows it, and is written once.
func TestAssistant_NowDuringAStop(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	done := make(chan struct{})
	e.setOnInterrupt(func(cancelQueued bool) (assistant.InterruptResult, error) {
		if !cancelQueued {
			go func() {
				defer close(done)
				e.wait(t, conv, awtNow, "at once")
			}()
			e.waitRows(t, conv, "at once held")
		}
		return e.interrupted(conv, cancelQueued), nil
	})
	if ok, err := e.svc.Interrupt(context.Background(), e.admin, conv); !ok || err != nil {
		t.Fatalf("interrupted %v, %v", ok, err)
	}
	<-done
	e.waitRows(t, conv, "at once handed")
	e.svc.delivering.Wait()
	if n := e.sent("at once"); n != 1 {
		t.Fatalf("written %d times", n)
	}
}

// The browser goes away as its now is stored: the turn is stopped all the same.
func TestAssistant_BrowserLeavesDuringANow(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	e.svc.repo = leavingRepo{e.repo, leave}
	e.midTurn(t, conv)
	if _, err := e.svc.SendMessage(ctx, e.admin, conv, AssistantSendInput{Text: "at once", Mode: awtNow}); err != nil {
		t.Fatal(err)
	}
	e.waitRows(t, conv, "at once handed")
	if ctx.Err() == nil || !slices.Equal(e.interruptsCopy(), []bool{true}) {
		t.Fatalf("interrupts %v", e.interruptsCopy())
	}
}

// The person cancels a now while its interrupt is out: it is never written.
func TestAssistant_CancelANowThatIsOut(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.wait(t, conv, awtAfter, "later")
	e.setOnInterrupt(func(cancelQueued bool) (assistant.InterruptResult, error) {
		if err := e.svc.CancelWaiting(context.Background(), e.admin, conv, e.waitID(conv, 0)); err != nil {
			t.Errorf("cancel: %v", err)
		}
		return e.interrupted(conv, cancelQueued), nil
	})
	e.wait(t, conv, awtNow, "at once")
	e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone, Stopped: true})
	e.waitTurns(t, 2)
	if e.sent("at once") != 0 || !slices.Equal(e.rows(conv), []string{"later handed"}) {
		t.Fatalf("rows %q, turns %+v", e.rows(conv), e.runner.turnsCopy())
	}
}

// The message goes before the interrupt for it does: the turn runs on.
func TestAssistant_CancelANowBeforeItsInterrupt(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.wait(t, conv, awtAfter, "later")
	e.svc.delivering.Wait()
	id := e.waitID(conv, 0)
	lock := e.svc.convLock(conv)
	lock.Lock()
	done := make(chan error)
	go func() { done <- e.svc.SendWaitingNow(context.Background(), e.admin, conv, id) }()
	eventually(t, "the click", func() bool { return e.svc.nowOf(conv) == id })
	err := e.svc.CancelWaiting(context.Background(), e.admin, conv, id)
	lock.Unlock()
	if nerr := <-done; err != nil || nerr != nil {
		t.Fatalf("cancel %v, now %v", err, nerr)
	}
	if n := len(e.interruptsCopy()); n != 0 || !e.turnState(t, conv).inFlight || e.svc.nowOf(conv) != uuid.Nil {
		t.Fatalf("%d interrupts", n)
	}
}

// --- a now that ends the process ---

// "then this" was handed over, and Send now on it ends the process. Whether it
// is sent again depends on what is known of its line.
func TestAssistant_SendNowKillsTheProcess(t *testing.T) {
	const again, read, failed = "sent again", "read", "failed"
	for _, tc := range []struct {
		name string
		want string
		run  func(e *asvEnv, repo *waitingFailRepo, conv uuid.UUID, line string) // what the runner does
	}{
		{"unread", again, func(e *asvEnv, _ *waitingFailRepo, conv uuid.UUID, _ string) { e.kill(conv, 2) }},
		{"unread, failing the others fails", again, func(e *asvEnv, repo *waitingFailRepo, conv uuid.UUID, _ string) {
			repo.set("fail", 1)
			e.kill(conv, 2)
		}},
		{"read just before", read, func(e *asvEnv, _ *waitingFailRepo, conv uuid.UUID, line string) {
			e.kill(conv, 2, started(2, line))
		}},
		{"read just before, and storing that fails", failed, func(e *asvEnv, repo *waitingFailRepo, conv uuid.UUID, line string) {
			repo.set("take", 1)
			e.kill(conv, 2, started(2, line))
		}},
		{"the runner lost it, so nobody can tell", failed, func(e *asvEnv, _ *waitingFailRepo, conv uuid.UUID, _ string) {
			e.lose(conv, true)
		}},
		{"the runner doesn't answer what became of the line", failed, func(e *asvEnv, _ *waitingFailRepo, conv uuid.UUID, _ string) {
			e.runner.mu.Lock()
			e.runner.lineErr = assistant.ErrRunnerUnreachable
			e.runner.mu.Unlock()
			e.kill(conv, 2)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, repo, _, conv := handedEnv(t)
			line, id := e.lineOf(conv, 0), e.waitID(conv, 0)
			e.wait(t, conv, awtAfter, "later")
			e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) {
				tc.run(e, repo, conv, line)
				return assistant.InterruptResult{Interrupted: true, Killed: true}, nil
			})
			if err := e.svc.SendWaitingNow(context.Background(), e.admin, conv, id); err != nil {
				t.Fatal(err)
			}
			e.svc.delivering.Wait()
			repo.used(t)
			rows, texts, sent := []string{"later failed"}, "first, then this", 1
			switch tc.want {
			case again:
				sent = 2
				if turn := e.waitTurns(t, 3)[2]; turn.LineID != line || turn.Steer {
					t.Fatalf("turn %+v", turn)
				}
			case failed:
				rows, texts = []string{"then this failed", "later failed"}, "first"
				if got := e.lineOf(conv, 0); got != line {
					t.Fatalf("line %q, want %q for a Retry to ask about", got, line)
				}
			}
			if got := e.rows(conv); !slices.Equal(got, rows) || e.texts(t) != texts || e.sent("then this") != sent {
				t.Fatalf("rows %q, transcript %q, written %d times", got, e.texts(t), e.sent("then this"))
			}
			if busy := e.turnState(t, conv).inFlight; busy != (tc.want == again) {
				t.Fatalf("busy %v", busy)
			}
			if tc.want != failed && e.everFailed(t, conv, "then this") {
				t.Fatal("published as failed")
			}
		})
	}
}

// The person cancels the now message while its send, after the kill, makes room for
// a new process: every tab is told that the chat is free.
func TestAssistant_CancelANowAfterAKill(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	var killed, cancelled atomic.Bool
	e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) {
		defer killed.Store(true)
		return e.kill(conv, 2), nil
	})
	e.runner.mu.Lock()
	e.runner.onLive = func() {
		e.svc.mu.Lock()
		st := e.svc.states[conv]
		sending := st.turnInFlight && !st.procFree
		e.svc.mu.Unlock()
		if !killed.Load() || !sending || !cancelled.CompareAndSwap(false, true) {
			return
		}
		if err := e.svc.CancelWaiting(context.Background(), e.admin, conv, e.waitID(conv, 0)); err != nil {
			t.Errorf("cancelling: %v", err)
		}
	}
	e.runner.mu.Unlock()
	if _, err := e.svc.SendMessage(context.Background(), e.admin, conv, AssistantSendInput{Text: "at once", Mode: awtNow}); err != nil {
		t.Fatal(err)
	}
	e.svc.delivering.Wait()
	if !cancelled.Load() || e.sent("at once") != 0 || len(e.rows(conv)) != 0 {
		t.Fatalf("cancelled %v, written %d times, rows %q", cancelled.Load(), e.sent("at once"), e.rows(conv))
	}
	if e.turnState(t, conv).inFlight || e.lastWaiting(t, conv).Busy {
		t.Fatalf("busy %v, and the tabs were last told %v", e.turnState(t, conv).inFlight, e.lastWaiting(t, conv).Busy)
	}
}

// A now message that was never written is sent even when the runner lost the
// events, since nothing can have read it.
func TestAssistant_UnwrittenNowSurvivesALostRunner(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) {
		e.lose(conv, true)
		return assistant.InterruptResult{Interrupted: true, Killed: true}, nil
	})
	e.setOnSend(func(assistant.TurnRequest) error {
		// As stored for a restart of the API: failed, so nothing sends it again.
		if got := e.rows(conv); !slices.Equal(got, []string{"at once failed"}) {
			t.Errorf("rows %q while it is sent", got)
		}
		e.newStream()
		return nil
	})
	res, err := e.svc.SendMessage(context.Background(), e.admin, conv, AssistantSendInput{Text: "at once", Mode: awtNow})
	if err != nil || res.Message == nil {
		t.Fatalf("got %+v, %v", res, err)
	}
	if e.texts(t) != "first, at once" || len(e.rows(conv)) != 0 || !e.turnState(t, conv).inFlight {
		t.Fatalf("transcript %q, rows %q", e.texts(t), e.rows(conv))
	}
}

// A write that got no answer may be read yet, so a kill doesn't have the message
// written again, though no event says it was read.
func TestAssistant_KillLeavesAWriteInDoubt(t *testing.T) {
	e, timers := newAsvEnv(t), &apTimers{}
	e.svc.afterFunc = timers.after // never fired
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrRunnerUnreachable })
	e.wait(t, conv, awtStep, "then this")
	e.svc.delivering.Wait()
	e.setOnSend(nil)
	n := len(e.runner.turnsCopy())
	e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) { return e.kill(conv, 2), nil })
	if err := e.svc.SendWaitingNow(context.Background(), e.admin, conv, e.waitID(conv, 0)); err != nil {
		t.Fatal(err)
	}
	e.svc.delivering.Wait()
	if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) || len(e.runner.turnsCopy()) != n {
		t.Fatalf("rows %q, turns %+v", got, e.runner.turnsCopy())
	}
}

// The chat's process is stopped for good (its agent's tool set changed) while a
// now waits for the killed one: the now starts no chat over, and its message is
// failed, not lost.
func TestAssistant_ChatStoppedDuringAKill(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.svc.exitWait = time.Second // the end is not told, so the stop comes first
	stopped := make(chan error, 1)
	e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) {
		go func() { stopped <- e.svc.stopKeyed(context.Background(), conv) }() // it waits for the conv lock
		return assistant.InterruptResult{Interrupted: true, Killed: true}, nil
	})
	e.wait(t, conv, awtNow, "at once")
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	e.waitRows(t, conv, "at once failed")
	if e.sent("at once") != 0 {
		t.Fatalf("turns %+v", e.runner.turnsCopy())
	}
}

// The end of the killed process is told too late: the message is not sent, and
// fails when it is told. One that was read by then is a transcript row.
func TestAssistant_KillIsToldTooLate(t *testing.T) {
	for _, wasRead := range []bool{false, true} {
		t.Run(fmt.Sprintf("read %v", wasRead), func(t *testing.T) {
			e, _, _, conv := handedEnv(t)
			e.svc.exitWait = 20 * time.Millisecond
			line, id := e.lineOf(conv, 0), e.waitID(conv, 0)
			e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) {
				e.runner.setLive(conv, false)
				return assistant.InterruptResult{Interrupted: true, Killed: true}, nil
			})
			e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrNoConversation })
			if err := e.svc.SendWaitingNow(context.Background(), e.admin, conv, id); err != nil {
				t.Fatal(err)
			}
			e.svc.delivering.Wait()
			if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) || !e.turnState(t, conv).inFlight {
				t.Fatalf("rows %q before the end is told", got)
			}
			rows, texts := []string{"then this failed"}, "first"
			if wasRead {
				rows, texts = []string{}, "first, then this"
				e.kill(conv, 2, started(2, line))
			} else {
				e.kill(conv, 2)
			}
			e.waitRows(t, conv, rows...)
			e.waitFree(t, conv)
			if e.texts(t) != texts || e.sent("then this") != 1 || e.everFailed(t, conv, "then this") == wasRead {
				t.Fatalf("transcript %q, written %d times", e.texts(t), e.sent("then this"))
			}
		})
	}
}

// New chat while a now waits for the killed process: nothing goes to the new one.
func TestAssistant_NewChatDuringAKill(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.svc.exitWait = 200 * time.Millisecond
	fresh := make(chan error, 1)
	e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) {
		go func() { fresh <- e.svc.NewChat(context.Background(), e.admin, conv) }()
		return assistant.InterruptResult{Interrupted: true, Killed: true}, nil
	})
	if w := e.wait(t, conv, awtNow, "at once"); w == nil {
		t.Fatal("no answer")
	}
	if err := <-fresh; err != nil {
		t.Fatal(err)
	}
	if e.sent("at once") != 0 || e.texts(t) != "" {
		t.Fatalf("transcript %q, turns %+v", e.texts(t), e.runner.turnsCopy())
	}
}

// The skill a message invokes is gone when it is rendered again: the message
// fails, and the log names no word of it.
func TestAssistant_NowAfterAKillCannotRender(t *testing.T) {
	var out logBuffer
	e := newAsvEnvLogging(t, zerolog.New(&out))
	conv := e.admin.UserID
	e.skills.add(model.AssistantSkillScopeUser, "secretplan", "body")
	e.midTurn(t, conv)
	e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) {
		e.skills.mu.Lock()
		delete(e.skills.skills, "secretplan")
		e.skills.mu.Unlock()
		return e.kill(conv, 2), nil
	})
	ctx := zerolog.New(&out).WithContext(context.Background())
	res, err := e.svc.SendMessage(ctx, e.admin, conv, AssistantSendInput{Text: "/me:secretplan words", Mode: awtNow})
	if err != nil || res.Waiting == nil || res.Waiting.State != awtFailed {
		t.Fatalf("got %+v, %v", res, err)
	}
	e.waitFree(t, conv)
	if got := out.String(); !strings.Contains(got, "after a kill") || strings.Contains(got, "secretplan") || strings.Contains(got, "words") {
		t.Fatalf("log = %s", got)
	}
}

// --- a send that got no answer ---

// A process that a send with no answer may have started runs with the key that
// send minted, so the key stays, recorded for the next send or the sweep to
// revoke. A refused send's goes at once.
func TestAssistant_KeyOfASendInDoubt(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		kept bool
	}{
		{"no answer", assistant.ErrRunnerUnreachable, true},
		{"refused", assistant.ErrAPIKeyMissing, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newAsvEnv(t)
			conv := e.admin.UserID
			e.setOnSend(func(assistant.TurnRequest) error { return tc.err })
			if _, err := e.svc.Send(context.Background(), e.admin, conv, "first", nil); err == nil {
				t.Fatal("sent")
			}
			key := e.keys.minted[0]
			row, err := e.repo.GetConversation(context.Background(), conv)
			if err != nil {
				t.Fatal(err)
			}
			if stored := row.APIKeyID != nil && *row.APIKeyID == key; stored != tc.kept || e.keys.wasRevoked(key) == tc.kept {
				t.Fatalf("recorded %v, revoked %v", stored, e.keys.wasRevoked(key))
			}
			// Nothing runs with it: the next send, which needs a key, revokes it.
			e.setOnSend(nil)
			e.send(t, conv, "second")
			if minted, revoked := e.keys.counts(); minted != 2 || revoked != 1 || !e.keys.wasRevoked(key) {
				t.Fatalf("minted %d, revoked %d", minted, revoked)
			}
		})
	}
}

// --- a waiting message sent as a turn of its own ---

// The runner's answer to a Retry is lost. The message is failed again, and if its
// line turns out to have been read, by an event before or after, it is in the
// transcript, once, and off the list.
func TestAssistant_RetryLosesItsAnswer(t *testing.T) {
	for _, when := range []string{"never read", "read after", "read before"} {
		t.Run(when, func(t *testing.T) {
			e, _, _, conv, failed := failedEnv(t)
			var line string
			e.setOnSend(func(req assistant.TurnRequest) error {
				line = req.LineID
				if got := e.shown(t, conv); len(got) != 0 {
					t.Errorf("shown %q beside the stored message", got)
				}
				if when == "read before" {
					e.emit(started(7, line))
					e.waitPublished(t, conv, 7)
				}
				return assistant.ErrRunnerUnreachable
			})
			if _, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed); errKey(err) != "assistant_runner_unreachable" {
				t.Fatalf("got %v", err)
			}
			rows, texts := []string{"then this failed"}, "first, meanwhile"
			if when == "read before" {
				rows, texts = []string{}, texts+", then this"
			}
			if got := e.shown(t, conv); !slices.Equal(got, rows) || !slices.Equal(e.rows(conv), rows) || e.texts(t) != texts {
				t.Fatalf("shown %q, transcript %q", got, e.texts(t))
			}
			if when != "read after" {
				return
			}
			e.emit(started(7, line))
			e.waitRows(t, conv)
			if e.texts(t) != texts+", then this" || !e.turnState(t, conv).inFlight {
				t.Fatalf("transcript %q", e.texts(t))
			}
			if _, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed); errKey(err) != "assistant_message_not_waiting" {
				t.Fatalf("a second retry: %v", err)
			}
		})
	}
}

// A second click on Retry answers at once, however long the first takes: were it
// to wait, it would write the message again after a first whose answer is lost.
func TestAssistant_SecondRetryDoesNotWait(t *testing.T) {
	e, _, _, conv, failed := failedEnv(t)
	var writes atomic.Int32
	e.setOnSend(func(assistant.TurnRequest) error {
		writes.Add(1)
		return assistant.ErrRunnerUnreachable
	})
	lock := e.svc.convLock(conv)
	lock.Lock()
	first, second := make(chan error, 1), make(chan error, 1)
	retry := func(done chan<- error) {
		_, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed)
		done <- err
	}
	go retry(first)
	eventually(t, "the first click", func() bool {
		e.svc.mu.Lock()
		defer e.svc.mu.Unlock()
		return e.svc.retrying[failed]
	})
	go retry(second)
	select {
	case err := <-second:
		if errKey(err) != "assistant_message_not_waiting" {
			t.Errorf("the second: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the second click waits for the first")
	}
	lock.Unlock()
	if err := <-first; errKey(err) != "assistant_runner_unreachable" {
		t.Fatalf("the first: %v", err)
	}
	if n := writes.Load(); n != 1 {
		t.Fatalf("written %d times", n)
	}
}

// The runner refuses a Retry's line as an earlier turn's event announces it: the
// runner has not got it, so it is on the list again and nowhere else.
func TestAssistant_RefusedRetryIsNotLost(t *testing.T) {
	e, _, _, conv, failed := failedEnv(t)
	e.setOnSend(func(assistant.TurnRequest) error {
		e.emit(assistant.Event{Seq: 7, Type: assistant.EventTextDelta, Text: "an earlier turn's"})
		e.waitPublished(t, conv, 7)
		return assistant.ErrAPIKeyMissing
	})
	if _, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed); errKey(err) != "assistant_api_key_missing" {
		t.Fatalf("got %v", err)
	}
	if got := e.shown(t, conv); !slices.Equal(got, []string{"then this failed"}) || e.texts(t) != "first, meanwhile" {
		t.Fatalf("shown %q, transcript %q", got, e.texts(t))
	}
}

// Deleting the failed row of a message that was sent again fails: no tab sees it,
// no Retry finds it, and the retry deletes it. (In a busy chat there is nothing to
// delete.)
func TestAssistant_RetriedRowIsDeletedLater(t *testing.T) {
	e, repo, timers, conv, failed := failedEnv(t)
	repo.set("delete", -1) // every one: publishing the list tries again at once
	if _, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed); err != nil {
		t.Fatal(err)
	}
	e.svc.delivering.Wait()
	if got := e.shown(t, conv); len(got) != 0 || !slices.Equal(e.rows(conv), []string{"then this failed"}) {
		t.Fatalf("shown %q, rows %q", got, e.rows(conv))
	}
	if _, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed); errKey(err) != "assistant_message_not_waiting" {
		t.Fatalf("a second retry: %v", err)
	}
	repo.set("delete", 0)
	timers.fire(t, timers.count())
	e.waitRows(t, conv)
}

// Another tab dismisses the message while a Retry is on its way to the chat.
func TestAssistant_DismissedDuringARetry(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(fmt.Sprintf("a busy chat %v", busy), func(t *testing.T) {
			e, _, _, conv, failed := failedEnv(t)
			texts := "first, meanwhile"
			if busy {
				m := e.send(t, conv, "busy")
				e.emit(started(7, m.ID.String()))
				e.waitPublished(t, conv, 7)
				texts += ", busy"
			}
			turns, asked := len(e.runner.turnsCopy()), 0
			e.runner.mu.Lock()
			e.runner.onLive = func() {
				if asked++; asked == 2 { // the first is before the retry reads the message
					if err := e.svc.CancelWaiting(context.Background(), e.admin, conv, failed); err != nil {
						t.Errorf("dismissing: %v", err)
					}
				}
			}
			e.runner.mu.Unlock()
			if _, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed); errKey(err) != "assistant_message_not_waiting" {
				t.Fatalf("got %v", err)
			}
			if got := e.rows(conv); len(got) != 0 {
				t.Fatalf("rows %q", got)
			}
			if n := len(e.runner.turnsCopy()); n != turns || e.texts(t) != texts || e.turnState(t, conv).inFlight != busy {
				t.Fatalf("%d turns, want %d; transcript %q", n, turns, e.texts(t))
			}
			if told := e.lastWaiting(t, conv).Busy; told != busy {
				t.Fatalf("the tabs were last told busy %v", told)
			}
		})
	}
}
