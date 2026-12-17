package service

// The tests in this file cover the approval timer: an approval an item chat's
// agent asks for that is still pending PushWaitDelay later tells AssistantPush
// once per stretch of pending approvals. The env's AfterFunc records each timer
// and never fires by itself; a test fires one by number.

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// apTimers is an AfterFunc: it records each (d, f) and runs none of them.
type apTimers struct {
	mu sync.Mutex
	ds []time.Duration
	fs []func()
}

func (a *apTimers) after(d time.Duration, f func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ds = append(a.ds, d)
	a.fs = append(a.fs, f)
}

func (a *apTimers) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.fs)
}

func (a *apTimers) duration(n int) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ds[n-1]
}

// fire runs the n-th timer's function (1-based) as the clock would, once per call.
func (a *apTimers) fire(t *testing.T, n int) {
	t.Helper()
	a.mu.Lock()
	if n > len(a.fs) {
		a.mu.Unlock()
		t.Fatalf("fire(%d) with %d timers", n, len(a.fs))
	}
	f := a.fs[n-1]
	a.mu.Unlock()
	f()
}

// apPush is an AssistantPush: it records the conversations it was told about.
type apPush struct {
	mu    sync.Mutex
	convs []uuid.UUID
}

func (p *apPush) ApprovalWaiting(_ context.Context, conv uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.convs = append(p.convs, conv)
}

func (p *apPush) told() []uuid.UUID {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]uuid.UUID(nil), p.convs...)
}

// apChat is an item chat with a turn in flight, whose runner events a test feeds one by one.
type apChat struct {
	t      *testing.T
	e      *asvEnv
	conv   uuid.UUID
	seq    int64
	timers *apTimers
	push   *apPush
}

// newApChat sends a turn on a new item chat of a service that has the recording
// timers and push; the first event's number is 1.
func newApChat(t *testing.T) *apChat {
	t.Helper()
	e := newAsvEnv(t)
	c := &apChat{t: t, e: e, timers: &apTimers{}, push: &apPush{}}
	e.svc.push, e.svc.afterFunc = c.push, c.timers.after
	c.conv = e.itemConv(t, e.admin.UserID, 1)
	c.send()
	return c
}

func (c *apChat) send() {
	c.t.Helper()
	if _, err := c.e.svc.Send(context.Background(), c.e.admin, c.conv, "hi", nil); err != nil {
		c.t.Fatalf("Send: %v", err)
	}
}

func (c *apChat) feed(ev assistant.Event) {
	c.seq++
	ev.Seq = c.seq
	c.e.streamOf(c.conv) <- ev
}

// request feeds an approval request and waits until the chat holds it.
func (c *apChat) request(id string) {
	c.t.Helper()
	c.feed(assistant.Event{Type: assistant.EventApprovalRequested, ApprovalID: id, Tool: "update_items", Summary: "s"})
	eventually(c.t, "approval "+id+" pending", func() bool { return c.holds(id) })
}

func (c *apChat) resolve(id string) {
	c.t.Helper()
	c.feed(assistant.Event{Type: assistant.EventApprovalResolved, ApprovalID: id, Outcome: assistant.OutcomeAllowed})
	eventually(c.t, "approval "+id+" resolved", func() bool { return !c.holds(id) })
}

func (c *apChat) holds(id string) bool {
	c.e.svc.mu.Lock()
	defer c.e.svc.mu.Unlock()
	st := c.e.svc.states[c.conv]
	if st == nil {
		return false
	}
	for _, ev := range st.pending {
		if ev.ApprovalID == id {
			return true
		}
	}
	return false
}

// waitTimers waits for n timers, which a request arms after its state is stored.
func (c *apChat) waitTimers(n int) {
	c.t.Helper()
	eventually(c.t, "timers armed", func() bool { return c.timers.count() == n })
}

// notified reads the state's mark.
func (c *apChat) notified() bool {
	c.e.svc.mu.Lock()
	defer c.e.svc.mu.Unlock()
	st := c.e.svc.states[c.conv]
	return st != nil && st.approvalNotified
}

func (c *apChat) wantTold(n int) {
	c.t.Helper()
	got := c.push.told()
	if len(got) != n {
		c.t.Fatalf("AssistantPush was told %d times, want %d: %v", len(got), n, got)
	}
	for _, conv := range got {
		if conv != c.conv {
			c.t.Fatalf("told about %s, want the chat %s", conv, c.conv)
		}
	}
}

func TestAssistantPush_PendingAMinuteNotifiesOnce(t *testing.T) {
	c := newApChat(t)
	c.request("a1")
	c.waitTimers(1)
	if d := c.timers.duration(1); d != time.Minute {
		t.Fatalf("the timer was armed for %s, want a minute", d)
	}
	c.wantTold(0) // nothing before the minute is up

	c.timers.fire(t, 1)
	c.wantTold(1)
	c.timers.fire(t, 1)
	c.wantTold(1)
}

func TestAssistantPush_AnsweredInsideTheMinute(t *testing.T) {
	c := newApChat(t)
	c.request("a1")
	c.waitTimers(1)
	c.resolve("a1")

	c.timers.fire(t, 1)
	c.wantTold(0)
}

func TestAssistantPush_SecondApprovalOfAStretch(t *testing.T) {
	t.Run("the first answered, the second still waits", func(t *testing.T) {
		c := newApChat(t)
		c.request("a1")
		c.request("a2")
		c.waitTimers(2)
		c.resolve("a1")

		c.timers.fire(t, 1)
		c.wantTold(0) // a1 was answered; a2 is still inside its minute
		c.timers.fire(t, 2)
		c.wantTold(1)
	})
	t.Run("one buzz for the stretch", func(t *testing.T) {
		c := newApChat(t)
		c.request("a1")
		c.waitTimers(1)
		c.timers.fire(t, 1)
		c.wantTold(1)

		c.request("a2") // the stretch has not ended: a1 is still pending
		c.waitTimers(2)
		c.timers.fire(t, 2)
		c.wantTold(1)
	})
}

func TestAssistantPush_ANewStretchNotifiesAgain(t *testing.T) {
	crash := func(c *apChat) {
		// The runner restarts: the stream breaks and the chat is gone from a new epoch.
		c.e.runner.mu.Lock()
		c.e.runner.epoch = "e2"
		c.e.runner.live = map[uuid.UUID]bool{}
		c.e.runner.streamErr = assistant.ErrRunnerUnreachable
		ch := c.e.runner.streams[c.conv]
		c.e.runner.mu.Unlock()
		close(ch)
		eventually(c.t, "the crash ended the turn", func() bool {
			c.e.svc.mu.Lock()
			defer c.e.svc.mu.Unlock()
			st := c.e.svc.states[c.conv]
			return st != nil && !st.turnInFlight
		})
		// A later Send reads from a new stream.
		c.e.runner.mu.Lock()
		c.e.runner.streams[c.conv] = make(chan assistant.Event, 64)
		c.e.runner.streamErr = nil
		c.e.runner.mu.Unlock()
	}
	tests := []struct {
		name string
		// ends empties the pending list the way the case names, and sends again when the case needs it.
		ends func(c *apChat)
	}{
		{"the approval is resolved", func(c *apChat) { c.resolve("a1") }},
		{"the turn is done", func(c *apChat) {
			c.feed(assistant.Event{Type: assistant.EventTurnDone})
			eventually(c.t, "the turn ended", func() bool { return !c.holds("a1") })
		}},
		{"the process crashed mid-turn", func(c *apChat) {
			crash(c)
			c.send()
			c.seq = 0 // the new stream's events start again
		}},
		{"a new Send", func(c *apChat) {
			// A turn that is not in flight but left an approval pending (which only a
			// state resumed after a restart can hold): the Send that starts the next
			// turn clears the list.
			c.e.svc.mu.Lock()
			c.e.svc.states[c.conv].turnInFlight = false
			c.e.svc.mu.Unlock()
			c.send()
			if c.holds("a1") {
				c.t.Fatal("the new Send left the approval pending")
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newApChat(t)
			c.request("a1")
			c.waitTimers(1)
			c.timers.fire(t, 1)
			c.wantTold(1)
			if !c.notified() {
				t.Fatal("the stretch was not marked as notified")
			}

			tt.ends(c)
			if c.notified() {
				t.Fatal("the stretch ended and the mark stayed")
			}

			c.request("b1")
			c.waitTimers(2)
			c.timers.fire(t, 2)
			c.wantTold(2)
		})
	}
}

func TestAssistantPush_AutoApprovalArmsNoTimer(t *testing.T) {
	e := newRunEnv(t)
	timers, push := &apTimers{}, &apPush{}
	e.svc.push, e.svc.afterFunc = push, timers.after
	if err := e.svc.StartRun(context.Background(), e.conv, e.turn); err != nil {
		t.Fatal(err)
	}
	e.feed(assistant.Event{Seq: 1, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "update_items", Summary: "s"})
	eventually(t, "the unattended rule answered", func() bool { return len(e.runner.answersCopy()) == 1 })
	// Events are handled in order: once the next one is, the first has been through its timer decision.
	e.feed(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
	e.waitTurnDone(t)
	if n := timers.count(); n != 0 {
		t.Fatalf("an unattended run's approval armed %d timers", n)
	}
	if told := push.told(); len(told) != 0 {
		t.Fatalf("told %v", told)
	}
}

func TestAssistantPush_NilPushArmsNoTimer(t *testing.T) {
	c := newApChat(t)
	c.e.svc.mu.Lock()
	c.e.svc.push = nil // set before the first event: the service was built without Push
	c.e.svc.mu.Unlock()
	c.request("a1")
	c.resolve("a1") // handled after the request: its timer decision is made
	if n := c.timers.count(); n != 0 {
		t.Fatalf("a service without Push armed %d timers", n)
	}
}

func TestAssistantPush_FiredAfterTheChatIsForgotten(t *testing.T) {
	for _, tt := range []struct {
		name string
		drop func(c *apChat)
	}{
		{"dropped", func(c *apChat) { c.e.svc.dropState(c.conv) }},
		{"forgotten", func(c *apChat) { c.e.svc.forget(c.conv) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newApChat(t)
			c.request("a1")
			c.waitTimers(1)
			tt.drop(c)
			c.timers.fire(t, 1) // must not panic
			c.wantTold(0)
		})
	}
}
