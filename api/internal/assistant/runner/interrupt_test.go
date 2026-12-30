package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

type interrupted struct {
	res assistant.InterruptResult
	err error
}

func (h *harness) startInterrupt(ctx context.Context, cancelQueued bool) chan interrupted {
	done := make(chan interrupted, 1)
	go func() {
		res, err := h.m.Interrupt(ctx, h.conv, cancelQueued)
		done <- interrupted{res, err}
	}()
	return done
}

// wantInterrupt interrupts and checks the answer.
func (h *harness) wantInterrupt(t *testing.T, cancelQueued bool, want assistant.InterruptResult) {
	t.Helper()
	checkInterrupt(t, <-h.startInterrupt(context.Background(), cancelQueued), want)
}

func checkInterrupt(t *testing.T, got interrupted, want assistant.InterruptResult) {
	t.Helper()
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.res.Interrupted != want.Interrupted || got.res.Killed != want.Killed || !slices.Equal(got.res.Cancelled, want.Cancelled) {
		t.Fatalf("interrupt answered %+v, want %+v", got.res, want)
	}
}

// waitTexts waits until the fake has read exactly these lines.
func (h *harness) waitTexts(t *testing.T, want ...string) {
	t.Helper()
	var got []string
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got = h.texts(t); slices.Equal(got, want) {
			return
		}
	}
	t.Fatalf("claude read %q, want %q", got, want)
}

// process is the conversation's running process.
func (h *harness) process() *process {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	return h.m.convs[h.conv].proc
}

// wantTail checks the last events' types, and that none is an error.
func wantTail(t *testing.T, evs []assistant.Event, want ...assistant.EventType) []assistant.Event {
	t.Helper()
	if n := count(evs, assistant.EventError); n != 0 {
		t.Fatalf("a stopped turn is not an error: %v", types(evs))
	}
	tail := evs[max(0, len(evs)-len(want)):]
	if !slices.Equal(types(tail), want) {
		t.Fatalf("events %v, want them to end %v", types(evs), want)
	}
	return tail
}

func TestInterrupt_DuringText(t *testing.T) {
	h := newHarness(t, nil)
	h.sendLine(t, lineOne, "stoptext", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTextDelta, 3)
	h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true})
	// Interrupt waited for the stopped result, so the next turn is taken.
	if !h.idleArmed() {
		t.Fatal("the idle timer is not armed on a free process")
	}
	tail := wantTail(t, r.waitFor(t, assistant.EventTurnDone, 1), assistant.EventTextDone, assistant.EventTurnDone)
	if !tail[0].Stopped || tail[0].Text != "one two three" {
		t.Fatalf("text_done %+v", tail[0])
	}
	if !tail[1].Stopped || tail[1].Busy {
		t.Fatalf("turn_done %+v", tail[1])
	}
	h.sendLine(t, lineTwo, "hello", false)
	evs := r.waitFor(t, assistant.EventTurnDone, 2)
	wantSteps(t, evs, "started "+lineOne, "turn_done stopped", "started "+lineTwo, "turn_done")
	if n := len(h.starts(t)); n != 1 {
		t.Fatalf("process starts %d, want 1", n)
	}
}

// With no text there is still a stopped text_done: the API stores the stop.
func TestInterrupt_DuringATool(t *testing.T) {
	h := newHarness(t, nil)
	h.sendLine(t, lineOne, "hold", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventToolStarted, 1)
	h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true})
	tail := wantTail(t, r.waitFor(t, assistant.EventTurnDone, 1), assistant.EventToolFinished, assistant.EventTextDone, assistant.EventTurnDone)
	if !tail[1].Stopped || tail[1].Text != "" || !tail[2].Stopped {
		t.Fatalf("text_done %+v, turn_done %+v", tail[1], tail[2])
	}
}

func TestInterrupt_WaitingLineRuns(t *testing.T) {
	h := newHarness(t, nil)
	h.sendLine(t, lineOne, "hold", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventToolStarted, 1)
	h.sendLine(t, lineTwo, "also", true)
	h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true})
	wantSteps(t, r.waitFor(t, assistant.EventTurnDone, 2), "started "+lineOne, "turn_done stopped busy", "started "+lineTwo, "turn_done")
}

// The dropped line is told once and holds up no later turn, also when only the
// interrupt's answer names it.
func TestInterrupt_CancelQueued(t *testing.T) {
	for _, text := range []string{"hold", "tacit hold"} {
		t.Run(text, func(t *testing.T) {
			h := newHarness(t, nil)
			h.sendLine(t, lineOne, text, false)
			r := h.record(t, 0)
			r.waitFor(t, assistant.EventToolStarted, 1)
			h.sendLine(t, lineTwo, "also", true)
			h.wantInterrupt(t, true, assistant.InterruptResult{Interrupted: true, Cancelled: []string{lineTwo}})
			h.sendLine(t, lineThree, "hello", false)
			wantSteps(t, r.waitFor(t, assistant.EventTurnDone, 2),
				"started "+lineOne, "cancelled "+lineTwo, "turn_done stopped", "started "+lineThree, "turn_done")
		})
	}
}

// The card is closed with a deny, which claude must not read before the
// interrupt: the fake would then end its turn as after an ordinary refusal.
func TestInterrupt_ApprovalClosedAfterTheStop(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true})
	tail := wantTail(t, r.waitFor(t, assistant.EventTurnDone, 1),
		assistant.EventToolFinished, assistant.EventApprovalResolved, assistant.EventTextDone, assistant.EventTurnDone)
	if tail[1].ApprovalID != req.ApprovalID || tail[1].Outcome != assistant.OutcomeCancelled || !tail[3].Stopped {
		t.Fatalf("resolved %+v, turn_done %+v", tail[1], tail[3])
	}
}

func TestInterrupt_Idle(t *testing.T) {
	h := newHarness(t, nil)
	h.wantInterrupt(t, true, assistant.InterruptResult{}) // no process
	h.sendLine(t, lineOne, "hello", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTurnDone, 1)
	h.wantInterrupt(t, true, assistant.InterruptResult{}) // a free one
	h.sendLine(t, lineTwo, "again", false)
	r.waitFor(t, assistant.EventTurnDone, 2)
	h.waitTexts(t, "hello", "again")
}

// An interrupt before the opening line has started would drop it: the fake then
// reports it cancelled, with no turn to stop.
func TestInterrupt_BeforeTheLineStarted(t *testing.T) {
	for _, cancelQueued := range []bool{false, true} {
		h := newHarness(t, nil)
		h.sendLine(t, lineOne, "late hold", false)
		r := h.record(t, 0)
		h.wantInterrupt(t, cancelQueued, assistant.InterruptResult{Interrupted: true})
		wantSteps(t, r.waitFor(t, assistant.EventTurnDone, 1), "started "+lineOne, "turn_done stopped")
		h.waitTexts(t, "late hold", interruptText(cancelQueued))
	}
}

// Whatever keeps the interrupt from being answered, the turn is stopped by a kill.
func TestInterrupt_Killed(t *testing.T) {
	cases := map[string]struct {
		text    string
		cfg     func(*Config)
		prepare func(t *testing.T, h *harness, r *recorder)
		// written is whether claude gets to read an interrupt.
		written bool
	}{
		// The fake has this long to read the interrupt and log it.
		"no answer":             {text: "mute hold", written: true, cfg: func(c *Config) { c.InterruptWait = 2 * time.Second }},
		"refused":               {text: "refuse hold", written: true},
		"the line never starts": {text: "stuck", cfg: func(c *Config) { c.StartWait = 50 * time.Millisecond }},
		"the write blocks": {
			text: "hold", cfg: func(c *Config) { c.InterruptWait = 50 * time.Millisecond },
			prepare: func(_ *testing.T, h *harness, _ *recorder) {
				h.m.mu.Lock()
				defer h.m.mu.Unlock()
				p := h.m.convs[h.conv].proc
				p.stdin = &blockedStdin{WriteCloser: p.stdin, closed: make(chan struct{})}
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, tc.cfg)
			h.sendLine(t, lineOne, tc.text, false)
			r := h.record(t, 0)
			h.waitTexts(t, tc.text)
			if strings.Contains(tc.text, "hold") {
				r.waitFor(t, assistant.EventToolStarted, 1)
			}
			if tc.prepare != nil {
				tc.prepare(t, h, r)
			}
			h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true, Killed: true})
			// The exit is reported before Interrupt returns.
			if live := h.m.Live(); len(live.Conversations) != 0 {
				t.Fatalf("live %+v", live)
			}
			tail := wantTail(t, r.waitFor(t, assistant.EventProcessExited, 1), assistant.EventTextDone, assistant.EventTurnDone, assistant.EventProcessExited)
			if !tail[0].Stopped || tail[0].Text != "" || !tail[1].Stopped || tail[1].Busy {
				t.Fatalf("text_done %+v, turn_done %+v", tail[0], tail[1])
			}
			want := []string{tc.text}
			if tc.written {
				want = append(want, interruptText(false))
			}
			h.waitTexts(t, want...)
			h.sendLine(t, lineTwo, "hello", false)
			r.waitFor(t, assistant.EventTurnDone, 2)
		})
	}
}

// A stopped turn has one stopped text: the kill adds none to the turn's own.
func TestInterrupt_KillAfterTheStoppedText(t *testing.T) {
	// The fake has this long to read the interrupt and give the text.
	h := newHarness(t, func(c *Config) { c.InterruptWait = 2 * time.Second })
	h.sendLine(t, lineOne, "halfway stoptext", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventTextDelta, 3)
	done := h.startInterrupt(context.Background(), false)
	h.waitTexts(t, "halfway stoptext", interruptText(false))
	checkInterrupt(t, <-done, assistant.InterruptResult{Interrupted: true, Killed: true})
	evs := r.waitFor(t, assistant.EventProcessExited, 1)
	tail := wantTail(t, evs, assistant.EventTextDone, assistant.EventTurnDone, assistant.EventProcessExited)
	if n := count(evs, assistant.EventTextDone); n != 1 || tail[0].Text != "one two three" {
		t.Fatalf("%d text_done, the last %+v", n, tail[0])
	}
}

// blockedStdin holds every write until it is closed, as a full pipe does.
type blockedStdin struct {
	io.WriteCloser
	closed chan struct{}
	once   sync.Once
}

func (b *blockedStdin) Write([]byte) (int, error) {
	<-b.closed
	return 0, errors.New("closed")
}

func (b *blockedStdin) Close() error {
	b.once.Do(func() { close(b.closed) })
	return b.WriteCloser.Close()
}

// A Send whose write never ends holds the interrupt up for StartWait at most.
func TestInterrupt_BehindABlockedSend(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.StartWait = 50 * time.Millisecond })
	h.sendLine(t, lineOne, "deaf hold", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventToolStarted, 1)
	sent := make(chan error, 1)
	go func() {
		_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{Text: strings.Repeat("x", 1<<20), LineID: lineTwo, Steer: true})
		sent <- err
	}()
	h.waitLines(t, assistant.LiveLine{ID: lineOne, State: assistant.LineStarted}, assistant.LiveLine{ID: lineTwo, State: assistant.LineQueued})
	h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true, Killed: true})
	if err := <-sent; err == nil {
		t.Fatal("the cut write was reported as accepted")
	}
	wantTail(t, r.waitFor(t, assistant.EventProcessExited, 1), assistant.EventTextDone, assistant.EventTurnDone, assistant.EventProcessExited)
}

func TestInterrupt_KillClosesTheApproval(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.InterruptWait = 50 * time.Millisecond })
	h.sendLine(t, lineOne, "mute write", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventApprovalRequested, 1)
	h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true, Killed: true})
	evs := r.waitFor(t, assistant.EventProcessExited, 1)
	tail := wantTail(t, evs, assistant.EventApprovalResolved, assistant.EventTextDone, assistant.EventTurnDone, assistant.EventProcessExited)
	if tail[0].Outcome != assistant.OutcomeCancelled || !tail[2].Stopped {
		t.Fatalf("resolved %+v, turn_done %+v", tail[0], tail[2])
	}
}

// The turn may end by itself just before claude reads the interrupt. Then no
// stopped result follows the answer, and nothing is left to kill for one.
func TestInterrupt_TurnEndedFirst(t *testing.T) {
	for text, want := range map[string]assistant.InterruptResult{
		"overtaken stoptext":        {Interrupted: true},
		"overtaken refuse stoptext": {},
	} {
		t.Run(text, func(t *testing.T) {
			h := newHarness(t, nil)
			h.sendLine(t, lineOne, text, false)
			r := h.record(t, 0)
			r.waitFor(t, assistant.EventTextDelta, 3)
			h.wantInterrupt(t, false, want)
			h.sendLine(t, lineTwo, "hello", false)
			wantSteps(t, r.waitFor(t, assistant.EventTurnDone, 2), "started "+lineOne, "turn_done", "started "+lineTwo, "turn_done")
			if n := len(h.starts(t)); n != 1 {
				t.Fatalf("process starts %d, want 1", n)
			}
		})
	}
}

// The process becomes free with no turn while the interrupt waits for a start.
func TestInterrupt_LineDroppedBeforeItStarted(t *testing.T) {
	h := newHarness(t, nil)
	h.sendLine(t, lineOne, "stuck", false)
	h.waitTexts(t, "stuck")
	ctx := newWatchedContext()
	done := h.startInterrupt(ctx, false)
	<-ctx.waits
	h.m.mu.Lock()
	c := h.m.convs[h.conv]
	h.m.handle(c, c.proc, Output{Line: &LineState{ID: lineOne, State: "completed"}})
	h.m.mu.Unlock()
	checkInterrupt(t, <-done, assistant.InterruptResult{})
	h.waitTexts(t, "stuck")
}

// heldStdin holds a write until begin is closed, and its return until end is.
type heldStdin struct {
	io.WriteCloser
	begin, end chan struct{}
}

func (s heldStdin) Write(b []byte) (int, error) {
	<-s.begin
	n, err := s.WriteCloser.Write(b)
	<-s.end
	return n, err
}

// While the interrupt waits for another write to end, the turn it was meant for
// may end and the next one start. That one is left alone.
func TestInterrupt_NextTurnStartedMeanwhile(t *testing.T) {
	// With "late" the first turn has not started yet when the interrupt comes.
	for _, text := range []string{"stoptext", "late stoptext"} {
		t.Run(text, func(t *testing.T) {
			h := newHarness(t, nil)
			h.sendLine(t, lineOne, text, false)
			r := h.record(t, 0)
			if text == "stoptext" {
				r.waitFor(t, assistant.EventTextDelta, 3)
			}
			begin, end := make(chan struct{}), make(chan struct{})
			h.m.mu.Lock()
			p := h.m.convs[h.conv].proc
			p.stdin = heldStdin{p.stdin, begin, end}
			h.m.mu.Unlock()
			sent := make(chan error, 1)
			go func() {
				_, err := h.m.Send(context.Background(), h.conv, assistant.TurnRequest{Text: "hold", LineID: lineTwo, Steer: true})
				sent <- err
			}()
			for !h.writing() {
				time.Sleep(time.Millisecond)
			}
			ctx := newWatchedContext()
			done := h.startInterrupt(ctx, false)
			<-ctx.waits
			r.waitFor(t, assistant.EventTextDelta, 3)
			close(begin)
			r.waitFor(t, assistant.EventToolStarted, 1)
			close(end)
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
			checkInterrupt(t, <-done, assistant.InterruptResult{})
			h.sendLine(t, lineThree, "go", true)
			wantSteps(t, r.waitFor(t, assistant.EventTurnDone, 2),
				"started "+lineOne, "turn_done busy", "started "+lineTwo, "started "+lineThree, "turn_done")
			h.waitTexts(t, text, "hold", "go")
		})
	}
}

// writing is whether a write to the conversation's process is out.
func (h *harness) writing() bool {
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	return h.m.convs[h.conv].proc.writing
}

// A dropped line is named by its lifecycle line and by the interrupt's answer.
// Whichever comes first is told, once, and frees the process.
func TestManager_LineDroppedByAnAnswer(t *testing.T) {
	line := Output{Line: &LineState{ID: lineOne, State: "cancelled"}}
	answer := Output{Control: &ControlAnswer{RequestID: "r1", OK: true, Cancelled: []string{lineOne}}}
	for name, outs := range map[string][]Output{"answer first": {answer, line}, "line first": {line, answer}} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, nil)
			h.sendLine(t, lineOne, "stuck", false)
			r := h.record(t, 0)
			h.m.mu.Lock()
			c := h.m.convs[h.conv]
			for i, out := range outs {
				h.m.handle(c, c.proc, out)
				if c.proc.busy() {
					t.Errorf("busy after output %d", i)
				}
			}
			h.m.mu.Unlock()
			if !h.idleArmed() {
				t.Fatal("the idle timer is not armed on a free process")
			}
			if err := h.m.Stop(context.Background(), h.conv); err != nil {
				t.Fatal(err)
			}
			wantSteps(t, r.waitFor(t, assistant.EventProcessExited, 1), "cancelled "+lineOne, "idle")
		})
	}
}

func TestInterrupt_TwoAtOnce(t *testing.T) {
	t.Run("answered", func(t *testing.T) {
		h := newHarness(t, nil)
		h.sendLine(t, lineOne, "hold", false)
		r := h.record(t, 0)
		r.waitFor(t, assistant.EventToolStarted, 1)
		a, b := h.startInterrupt(context.Background(), false), h.startInterrupt(context.Background(), false)
		one, two := <-a, <-b
		if one.err != nil || two.err != nil || one.res.Killed || two.res.Killed || (!one.res.Interrupted && !two.res.Interrupted) {
			t.Fatalf("%+v, %+v", one, two)
		}
		h.sendLine(t, lineTwo, "hello", false)
		wantSteps(t, r.waitFor(t, assistant.EventTurnDone, 2), "started "+lineOne, "turn_done stopped", "started "+lineTwo, "turn_done")
	})
	t.Run("killed", func(t *testing.T) {
		h := newHarness(t, func(c *Config) { c.InterruptWait = 200 * time.Millisecond })
		h.sendLine(t, lineOne, "mute hold", false)
		r := h.record(t, 0)
		r.waitFor(t, assistant.EventToolStarted, 1)
		a, b := h.startInterrupt(context.Background(), false), h.startInterrupt(context.Background(), false)
		for _, got := range []interrupted{<-a, <-b} {
			// One that came after the kill's exit found no process.
			if got.err != nil || got.res.Interrupted != got.res.Killed {
				t.Fatalf("%+v", got)
			}
		}
		evs := r.waitFor(t, assistant.EventProcessExited, 1)
		wantSteps(t, evs, "started "+lineOne, "turn_done stopped")
	})
}

// A process that goes for another reason while the interrupt waits was not
// killed by it.
func TestInterrupt_ProcessGoneMeanwhile(t *testing.T) {
	cases := map[string]func(t *testing.T, h *harness){
		"crashed": func(_ *testing.T, h *harness) { _ = h.process().cmd.Process.Kill() },
		"stopped": func(t *testing.T, h *harness) {
			if err := h.m.Stop(context.Background(), h.conv); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, end := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, nil)
			h.sendLine(t, lineOne, "mute hold", false)
			r := h.record(t, 0)
			done := h.startInterrupt(context.Background(), false)
			h.waitTexts(t, "mute hold", interruptText(false))
			end(t, h)
			checkInterrupt(t, <-done, assistant.InterruptResult{})
			evs := r.waitFor(t, assistant.EventProcessExited, 1)
			if e := lastOf(evs, assistant.EventError); e.Code != assistant.ErrCodeClaudeCrashed || lastOf(evs, assistant.EventTurnDone).Stopped {
				t.Fatalf("events %v, error %+v", types(evs), e)
			}
		})
	}
}

// An interrupt that can't be written means claude no longer reads: a crash, not
// a stop.
func TestInterrupt_WriteFails(t *testing.T) {
	h := newHarness(t, nil)
	h.sendLine(t, lineOne, "hold", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventToolStarted, 1)
	h.m.mu.Lock()
	p := h.m.convs[h.conv].proc
	p.stdin = brokenStdin{p.stdin, func() {}}
	h.m.mu.Unlock()
	h.wantInterrupt(t, false, assistant.InterruptResult{})
	evs := r.waitFor(t, assistant.EventProcessExited, 1)
	if e := lastOf(evs, assistant.EventError); e.Code != assistant.ErrCodeClaudeCrashed {
		t.Fatalf("events %v", types(evs))
	}
}

// A caller that gives up leaves the turn as it is.
func TestInterrupt_ContextEnds(t *testing.T) {
	h := newHarness(t, nil)
	h.sendLine(t, lineOne, "mute hold", false)
	r := h.record(t, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := h.startInterrupt(ctx, false)
	h.waitTexts(t, "mute hold", interruptText(false))
	cancel()
	if got := <-done; !errors.Is(got.err, context.Canceled) || got.res.Interrupted {
		t.Fatalf("%+v, want context.Canceled", got)
	}
	h.sendLine(t, lineTwo, "go", true)
	wantSteps(t, r.waitFor(t, assistant.EventTurnDone, 1), "started "+lineOne, "started "+lineTwo, "turn_done")
}

func TestInterrupt_KeepsApproveForChat(t *testing.T) {
	h := newHarness(t, nil)
	r, req := startWrite(t, h)
	if err := h.m.Answer(context.Background(), h.conv, req.ApprovalID, assistant.ApprovalAnswer{Allow: true, ForChat: true}); err != nil {
		t.Fatal(err)
	}
	r.waitFor(t, assistant.EventTurnDone, 1)
	h.send(t, "hold", "")
	r.waitFor(t, assistant.EventToolStarted, 2)
	h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true})
	h.send(t, "write again", "")
	evs := r.waitFor(t, assistant.EventTurnDone, 3)
	if n := count(evs, assistant.EventApprovalRequested); n != 1 {
		t.Fatalf("%d approval requests, want 1", n)
	}
	if fin := lastOf(evs, assistant.EventToolFinished); fin.IsError {
		t.Fatal("the write after the stop was denied")
	}
}

// A stopped turn's approval request may reach the runner after the stop. No
// turn waits for its answer, so it opens no card, "Approve for this chat" or not.
func TestInterrupt_LateApproval(t *testing.T) {
	h := newHarness(t, nil)
	h.sendLine(t, lineOne, "hold", false)
	r := h.record(t, 0)
	r.waitFor(t, assistant.EventToolStarted, 1)
	h.wantInterrupt(t, false, assistant.InterruptResult{Interrupted: true})
	for _, approveAll := range []bool{false, true} {
		h.m.mu.Lock()
		h.m.convs[h.conv].approveAll = approveAll
		h.m.mu.Unlock()
		// A request that asked would wait for an answer: the deadline ends it.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		allow, msg := h.m.RequestApproval(ctx, h.conv, "mcp__weaver__update_items", json.RawMessage(`{"updates":[{"items":["TF-1"],"status":"Done"}]}`))
		cancel()
		if allow || msg != turnOverMessage {
			t.Fatalf("approve all %t: answer (%v, %q), want a deny", approveAll, allow, msg)
		}
	}
	h.sendLine(t, lineTwo, "hello", false)
	if evs := r.waitFor(t, assistant.EventTurnDone, 2); count(evs, assistant.EventApprovalRequested) != 0 {
		t.Fatalf("a card was opened: %v", types(evs))
	}
}
