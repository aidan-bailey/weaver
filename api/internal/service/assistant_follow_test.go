package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// Tests of a waiting message whose line may have reached the runner although its
// send got no answer: the runner is asked about the line, and the message is
// never written under another id while it may have been read.

// --- harness ---

// lostEnv is an idle chat whose process has exited with "then this" unread, as
// events 2 to 4. No consumer is attached, and the runner's next event is 5.
func lostEnv(t *testing.T) (e *asvEnv, repo *waitingFailRepo, timers *apTimers, conv, failed uuid.UUID) {
	t.Helper()
	e, repo, timers, conv = handedEnv(t)
	e.crash(conv, 2)
	e.waitRows(t, conv, "then this failed")
	e.waitFree(t, conv)
	eventually(t, "the consumer's end", func() bool { return !e.attached(conv) })
	e.runner.mu.Lock()
	e.runner.after = 4
	e.runner.mu.Unlock()
	return e, repo, timers, conv, e.waitID(conv, 0)
}

func (e *asvEnv) attached(conv uuid.UUID) bool {
	e.svc.mu.Lock()
	defer e.svc.mu.Unlock()
	st := e.svc.states[conv]
	return st != nil && st.consumer != nil
}

// at has the runner say that a line of conv it was given is in state, after
// lastSeq events, with its process live or not.
func (e *asvEnv) at(conv uuid.UUID, line, state string, lastSeq int64, live bool) {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	for i := range e.runner.lines[conv] {
		if l := &e.runner.lines[conv][i]; l.ID == line {
			l.State = state
		}
	}
	e.runner.lastSeq[conv] = lastSeq
	e.runner.live[conv] = live
}

// loseAnswer has the runner take the next line, as queued, and its answer be
// lost. It returns where the line's id will be.
func (e *asvEnv) loseAnswer(conv uuid.UUID) *string {
	line := new(string)
	e.setOnSend(func(req assistant.TurnRequest) error {
		*line = req.LineID
		e.runner.mu.Lock()
		e.runner.give(conv, req.LineID, assistant.LineQueued)
		e.runner.mu.Unlock()
		return assistant.ErrRunnerUnreachable
	})
	return line
}

// retry retries conv's message id and returns the error key.
func (e *asvEnv) retry(conv, id uuid.UUID) string {
	_, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, id)
	return errKey(err)
}

// log is the transcript's user and assistant texts, in order.
func (e *asvEnv) log(t *testing.T) string {
	t.Helper()
	out := ""
	for _, m := range e.repo.messages() {
		switch m.Role {
		case model.AssistantRoleUser:
			out += fmt.Sprintf("> %v\n", content(t, m)["text"])
		case model.AssistantRoleAssistant:
			out += fmt.Sprintf("< %v\n", content(t, m)["text"])
		}
	}
	return out
}

func (e *asvEnv) waitLog(t *testing.T, want string) {
	t.Helper()
	eventually(t, fmt.Sprintf("the transcript %q", want), func() bool { return e.log(t) == want })
}

// turnOf is the events of a line's whole turn from seq on.
func turnOf(seq int64, line, reply string) []assistant.Event {
	return []assistant.Event{started(seq, line), {Seq: seq + 1, Type: assistant.EventTextDone, Text: reply},
		{Seq: seq + 2, Type: assistant.EventTurnDone}}
}

// fireLast runs the last timer that was started.
func (a *apTimers) fireLast(t *testing.T) {
	t.Helper()
	if a.count() == 0 {
		t.Fatal("no timer was started")
	}
	a.fire(t, a.count())
}

// lines are the line ids text was written under, as far as the runner took it.
func (e *asvEnv) linesOf(text string) []string {
	var out []string
	for _, r := range e.runner.turnsCopy() {
		if r.Text == text {
			out = append(out, r.LineID)
		}
	}
	return out
}

const (
	notWaiting  = "assistant_message_not_waiting"
	unreachable = "assistant_runner_unreachable"
)

// --- a Retry whose answer is lost ---

// The runner took a Retry's line and its answer was lost, with nobody reading the
// runner's events. Without another click the message gets into the transcript,
// once and ahead of its reply, wherever its turn is when the runner is asked, on
// the chat's epoch or another.
func TestAssistant_LostRetryIsFollowed(t *testing.T) {
	for _, epoch := range []string{"e1", "e2"} {
		for _, state := range []string{assistant.LineQueued, assistant.LineStarted, assistant.LineEnded} {
			for _, click := range []bool{false, true} { // Retry again, before the timer
				t.Run(fmt.Sprintf("%s %s, a click %v", epoch, state, click), func(t *testing.T) {
					e, _, timers, conv, failed := lostEnv(t)
					e.newStream()
					e.runner.mu.Lock()
					e.runner.epoch = epoch
					if epoch != "e1" {
						e.runner.after = 0
					}
					first := e.runner.after + 1
					e.runner.mu.Unlock()
					line := e.loseAnswer(conv)
					if got := e.retry(conv, failed); got != unreachable {
						t.Fatalf("got %q", got)
					}
					if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) {
						t.Fatalf("rows %q", got)
					}
					e.setOnSend(func(req assistant.TurnRequest) error {
						t.Errorf("written again as %s", req.LineID)
						return nil
					})
					evs := turnOf(first, *line, "done")
					read := map[string]int{assistant.LineQueued: 0, assistant.LineStarted: 1, assistant.LineEnded: 3}[state]
					e.at(conv, *line, state, first-1+int64(read), true)
					e.newStream(evs[:read]...)
					if click {
						if got := e.retry(conv, failed); got != notWaiting {
							t.Fatalf("got %q", got)
						}
					} else {
						timers.fireLast(t)
					}
					if state == assistant.LineQueued {
						if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) {
							t.Fatalf("rows %q", got)
						}
					} else if got := e.rows(conv); len(got) != 0 {
						t.Fatalf("rows %q", got)
					}
					if state != assistant.LineEnded && !e.turnState(t, conv).inFlight {
						t.Fatal("the chat reads idle")
					}
					e.emit(evs[read:]...)
					e.waitLog(t, "> first\n> then this\n< done\n")
					e.waitFree(t, conv)
					e.waitRows(t, conv)
					if click {
						timers.fireLast(t)
						e.waitFree(t, conv)
					}
				})
			}
		}
	}
}

// The answer is lost and the line never arrived: a Retry writes it under the same
// id, in an idle chat as in a busy one, so a request that is still on its way is
// no second message.
func TestAssistant_RetryKeepsTheLineID(t *testing.T) {
	for _, busy := range []bool{false, true} {
		t.Run(fmt.Sprintf("a busy chat %v", busy), func(t *testing.T) {
			e, _, _, conv, failed := lostEnv(t)
			e.newStream()
			var line string
			e.setOnSend(func(req assistant.TurnRequest) error { line = req.LineID; return assistant.ErrRunnerUnreachable })
			if got := e.retry(conv, failed); got != unreachable {
				t.Fatalf("got %q", got)
			}
			if got := e.lineOf(conv, 0); got != line {
				t.Fatalf("the row has line %q, want %q", got, line)
			}
			e.setOnSend(nil)
			if busy {
				m := e.send(t, conv, "busy")
				e.emit(started(5, m.ID.String()))
				e.waitPublished(t, conv, 5)
			}
			if got := e.retry(conv, failed); got != "" {
				t.Fatalf("got %q", got)
			}
			eventually(t, "the message written", func() bool { return len(e.linesOf("then this")) == 2 })
			if got := e.linesOf("then this")[1]; got != line {
				t.Fatalf("written as %s, want %s", got, line)
			}
			if busy && e.waitID(conv, 0) != failed {
				t.Fatal("the message has another id")
			}
		})
	}
}

// A Retry in a busy chat can't put its message back, or is not told that it did.
// Either way there is one row, with its id and its line id, and every tab is told
// what it is now: one that failed still is retried under that line, and one that
// went back goes by itself.
func TestAssistant_RetryInABusyChatCannotBeStored(t *testing.T) {
	for _, tc := range []struct {
		name        string
		hangs, late bool
	}{
		{name: "the query fails"},
		{name: "its time runs out", hangs: true},
		{name: "its answer is lost", late: true},
		{name: "its time runs out and its answer is lost", hangs: true, late: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, repo, timers, conv, failed := lostEnv(t)
			e.newStream()
			e.setOnSend(func(assistant.TurnRequest) error { return assistant.ErrRunnerUnreachable })
			e.retry(conv, failed)
			line := e.lineOf(conv, 0)
			e.setOnSend(nil)
			m := e.send(t, conv, "busy")
			e.emit(started(5, m.ID.String()))
			e.waitPublished(t, conv, 5)

			repo.mu.Lock()
			repo.fail["requeue"], repo.hangs, repo.late = 1, tc.hangs, tc.late
			repo.mu.Unlock()
			published := len(e.published(conv))
			if _, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed); err == nil {
				t.Fatal("answered as stored")
			}
			repo.used(t)
			want := "then this failed"
			if tc.late {
				want = "then this held"
			}
			if got := e.rows(conv); !slices.Equal(got, []string{want}) || e.waitID(conv, 0) != failed || e.lineOf(conv, 0) != line {
				t.Fatalf("rows %q, the first %s as %q, want %q, %s as %q", got, e.waitID(conv, 0), e.lineOf(conv, 0), want, failed, line)
			}
			if evs := e.published(conv); len(evs) == published || evs[len(evs)-1].Type != assistant.EventWaiting {
				t.Fatal("no tab is told of the list")
			}

			timers.fireLast(t)
			if !tc.late {
				if got := e.rows(conv); !slices.Equal(got, []string{want}) {
					t.Fatalf("rows %q after the timer", got)
				}
				if got := e.retry(conv, failed); got != "" {
					t.Fatalf("got %q", got)
				}
			}
			e.waitRows(t, conv, "then this handed")
			eventually(t, "the message written", func() bool { return len(e.linesOf("then this")) == 2 })
			if got := e.linesOf("then this")[1]; got != line {
				t.Fatalf("written as %s, want %s", got, line)
			}
			e.emit(started(6, line))
			e.waitRows(t, conv)
			if n := strings.Count(e.log(t), "> then this\n"); n != 1 {
				t.Fatalf("%d times in the transcript", n)
			}
		})
	}
}

// A plain send comes before the lost Retry has been followed: it follows it
// first, so the messages are in the order they were read. With no answer to
// that it isn't sent.
func TestAssistant_PlainSendAfterALostRetry(t *testing.T) {
	e, _, timers, conv, failed := lostEnv(t)
	e.newStream()
	line := e.loseAnswer(conv)
	e.retry(conv, failed)
	e.setOnSend(nil)
	e.runner.mu.Lock()
	e.runner.lineErr = assistant.ErrRunnerUnreachable
	e.runner.mu.Unlock()
	if _, err := e.svc.Send(context.Background(), e.admin, conv, "next", nil); errKey(err) != unreachable {
		t.Fatalf("got %v", err)
	}
	if e.log(t) != "> first\n" || e.turnState(t, conv).inFlight {
		t.Fatalf("transcript %q", e.log(t))
	}
	for range 3 { // asked again for as long as nobody answers
		n := timers.count()
		timers.fireLast(t)
		if timers.count() != n+1 {
			t.Fatal("not asked again")
		}
	}
	e.runner.mu.Lock()
	e.runner.lineErr = nil
	e.runner.mu.Unlock()
	e.at(conv, *line, assistant.LineEnded, 7, true)
	// The turn is over, and its events are unread: the send doesn't fit in yet.
	if _, err := e.svc.Send(context.Background(), e.admin, conv, "next", nil); errKey(err) != "assistant_turn_in_flight" {
		t.Fatalf("got %v", err)
	}
	e.emit(turnOf(5, *line, "done")...)
	e.waitLog(t, "> first\n> then this\n< done\n")
	e.waitFree(t, conv)
	e.send(t, conv, "next")
	e.waitLog(t, "> first\n> then this\n< done\n> next\n")
}

// The line isn't known: the request may still be on its way, so the runner is
// asked once more, and then left alone.
func TestAssistant_LostRetryIsAskedAboutTwice(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("arrives late %v", late), func(t *testing.T) {
			e, _, timers, conv, failed := lostEnv(t)
			e.newStream()
			var line string
			e.setOnSend(func(req assistant.TurnRequest) error { line = req.LineID; return assistant.ErrRunnerUnreachable })
			e.retry(conv, failed)
			calls := func() int {
				e.runner.mu.Lock()
				defer e.runner.mu.Unlock()
				return e.runner.lineCalls
			}
			before, n := calls(), timers.count()
			timers.fireLast(t)
			if calls() != before+1 || timers.count() != n+1 {
				t.Fatalf("%d questions, %d timers", calls()-before, timers.count()-n)
			}
			if late {
				e.runner.mu.Lock()
				e.runner.give(conv, line, assistant.LineQueued)
				e.runner.mu.Unlock()
			}
			timers.fireLast(t)
			if calls() != before+2 || timers.count() != n+1 {
				t.Fatalf("%d questions, %d timers", calls()-before, timers.count()-n)
			}
			want := "then this failed"
			if late {
				want = "then this handed"
			}
			if got := e.rows(conv); !slices.Equal(got, []string{want}) || e.turnState(t, conv).inFlight != late {
				t.Fatalf("rows %q", got)
			}
		})
	}
}

// A now's own send, after the kill, gets no answer: it is followed like a Retry's.
func TestAssistant_LostNowAfterAKillIsFollowed(t *testing.T) {
	e, _, timers, conv := handedEnv(t)
	id := e.waitID(conv, 0)
	e.setOnInterrupt(func(bool) (assistant.InterruptResult, error) {
		res := e.kill(conv, 2)
		e.runner.mu.Lock()
		e.runner.after = 4
		e.runner.mu.Unlock()
		return res, nil
	})
	line := e.loseAnswer(conv)
	if err := e.svc.SendWaitingNow(context.Background(), e.admin, conv, id); err != nil {
		t.Fatal(err)
	}
	e.waitRows(t, conv, "then this failed")
	e.setOnSend(nil)
	e.at(conv, *line, assistant.LineEnded, 7, true)
	e.newStream(turnOf(5, *line, "done")...)
	timers.fireLast(t)
	e.waitLog(t, "> first\n< \n> then this\n< done\n")
	e.waitFree(t, conv)
	if n := e.sent("then this"); n != 1 { // the write the kill dropped
		t.Fatalf("written %d times", n)
	}
}

// Following a queued line hands its message over, but the answer to that query is
// lost. Nothing is in doubt any more, so only the delivery that is tried again
// follows the line.
func TestAssistant_FollowingAQueuedLineLosesItsQuery(t *testing.T) {
	e, repo, timers, conv, failed := failedEnv(t)
	var line string
	e.setOnSend(func(req assistant.TurnRequest) error { line = req.LineID; return assistant.ErrRunnerUnreachable })
	e.retry(conv, failed)
	timers.fireLast(t)
	timers.fireLast(t) // asked about twice: the doubt is let go of
	e.runner.mu.Lock()
	e.runner.give(conv, line, assistant.LineQueued)
	e.runner.mu.Unlock()
	repo.mu.Lock()
	repo.late, repo.fail["set"] = true, 1
	repo.mu.Unlock()
	n := timers.count()
	if _, err := e.svc.RetryWaiting(context.Background(), e.admin, conv, failed); err == nil || errKey(err) != "" {
		t.Fatalf("got %v, want the query's error", err)
	}
	repo.used(t)
	if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) {
		t.Fatalf("rows %q", got)
	}
	if timers.count() != n+1 {
		t.Fatal("no delivery is to come, and nothing else follows the message")
	}
	timers.fireLast(t)
	e.svc.delivering.Wait()
	e.emit(turnOf(7, line, "done")...)
	e.waitLog(t, "> first\n> meanwhile\n> then this\n< done\n")
	e.waitRows(t, conv)
	e.waitFree(t, conv)
}

// --- the orders O1 to O9 of the plan's review ---

// O1. The process reads the line and ends before anyone asks: the chat remembers
// the line although no process is listed.
func TestAssistant_LineReadByAProcessThatIsGone(t *testing.T) {
	e, _, timers, conv, failed := lostEnv(t)
	line := e.loseAnswer(conv)
	e.retry(conv, failed)
	e.setOnSend(nil)
	e.at(conv, *line, assistant.LineEnded, 8, false)
	e.newStream(append(turnOf(5, *line, "done"), assistant.Event{Seq: 8, Type: assistant.EventProcessExited})...)
	timers.fireLast(t)
	timers.fireLast(t)
	if got := e.retry(conv, failed); got != notWaiting {
		t.Fatalf("got %q", got)
	}
	e.waitLog(t, "> first\n> then this\n< done\n")
	e.waitFree(t, conv)
	eventually(t, "the consumer's end", func() bool { return !e.attached(conv) })
}

// O2 and O3. The consumer hasn't got to the line's events when a Retry is
// pressed, and the process that read it is gone, with another in its place or
// not: nothing is written, and the events bring the message.
func TestAssistant_LineReadAheadOfTheConsumer(t *testing.T) {
	for _, next := range []bool{false, true} {
		t.Run(fmt.Sprintf("another process %v", next), func(t *testing.T) {
			e, _, _, conv, failed := failedEnv(t)
			line := e.loseAnswer(conv)
			e.retry(conv, failed)
			e.setOnSend(nil)
			last := int64(10)
			e.at(conv, *line, assistant.LineEnded, last, false)
			if next {
				e.runner.mu.Lock()
				e.runner.give(conv, uuid.NewString(), assistant.LineEnded)
				e.runner.lastSeq[conv] = last
				e.runner.mu.Unlock()
			}
			if got := e.retry(conv, failed); got != notWaiting {
				t.Fatalf("got %q", got)
			}
			if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) || !e.turnState(t, conv).inFlight {
				t.Fatalf("rows %q", got)
			}
			e.emit(append(turnOf(7, *line, "done"), assistant.Event{Seq: 10, Type: assistant.EventProcessExited})...)
			e.waitRows(t, conv)
			e.waitLog(t, "> first\n> meanwhile\n> then this\n< done\n")
			e.waitFree(t, conv)
			if n := e.sent("then this"); n != 1 { // to the process that crashed
				t.Fatalf("written %d times", n)
			}
		})
	}
}

// O4. The exit of the process before is still unread, or still to be read, when
// the line of the next one is followed: it is not that one's end.
func TestAssistant_OlderExitEndsNoConsumer(t *testing.T) {
	for _, attached := range []bool{false, true} {
		t.Run(fmt.Sprintf("a consumer attached %v", attached), func(t *testing.T) {
			e, _, timers, conv, failed := failedEnv(t)
			e.runner.setLive(conv, false)
			if !attached {
				if err := e.svc.stopKeyed(context.Background(), conv); err != nil {
					t.Fatal(err)
				}
				e.newStream()
			}
			e.runner.mu.Lock()
			e.runner.after = 7 // the exit
			e.runner.mu.Unlock()
			line := e.loseAnswer(conv)
			if got := e.retry(conv, failed); got != unreachable {
				t.Fatalf("got %q", got)
			}
			key := e.keys.minted[len(e.keys.minted)-1]
			e.setOnSend(nil)
			e.at(conv, *line, assistant.LineStarted, 8, true)
			timers.fireLast(t)
			evs := turnOf(8, *line, "done")
			e.emit(assistant.Event{Seq: 7, Type: assistant.EventProcessExited}, evs[0], evs[1])
			e.waitLog(t, "> first\n> meanwhile\n> then this\n< done\n")
			if !e.turnState(t, conv).inFlight || e.keys.wasRevoked(key) {
				t.Fatal("the older process's exit ended this one's turn")
			}
			// This one's own exit does end it.
			e.runner.setLive(conv, false)
			e.emit(evs[2], assistant.Event{Seq: 11, Type: assistant.EventProcessExited})
			e.waitFree(t, conv)
			eventually(t, "the key revoked", func() bool { return e.keys.wasRevoked(key) })
			if e.attached(conv) {
				t.Fatal("still attached")
			}
		})
	}
}

// clearRepo runs onClear inside ClearAttention, which followLine calls between its
// change to the state and the start of a consumer.
type clearRepo struct {
	*asvRepo
	onClear func()
}

func (r clearRepo) ClearAttention(ctx context.Context, id uuid.UUID) (int64, error) {
	r.onClear()
	return r.asvRepo.ClearAttention(ctx, id)
}

// The consumer reads the exit just after a Retry has followed a line of that
// process: no other consumer starts on a process that is gone, whose stream would
// stay open, and its key is revoked.
func TestAssistant_ExitJustAfterTheLineIsFollowed(t *testing.T) {
	e := newAsvEnv(t)
	e.withJudge()
	conv := e.itemConv(t, e.admin.UserID, 5)
	e.midTurn(t, conv)
	e.streamOf(conv) <- assistant.Event{Seq: 2, Type: assistant.EventTurnDone}
	e.waitFree(t, conv)
	key := e.keys.minted[len(e.keys.minted)-1]
	line := uuid.New()
	e.runner.mu.Lock()
	e.runner.after = 2
	e.runner.give(conv, line.String(), assistant.LineEnded)
	e.runner.lastSeq[conv], e.runner.live[conv] = 6, false
	e.runner.mu.Unlock()
	row := &model.AssistantWaitingMessage{ConversationID: conv, UserID: e.admin.UserID, Mode: awtStep, State: awtFailed,
		Content: []byte(`{"text":"then this"}`), Request: []byte(`{"text":"then this"}`)}
	_ = e.repo.AddWaiting(context.Background(), row, false)
	_ = e.repo.SetWaitingState(context.Background(), row.ID, awtFailed, &line)
	followed := false
	e.svc.repo = clearRepo{e.repo, func() {
		followed = true
		for _, ev := range append(turnOf(3, line.String(), "done"), assistant.Event{Seq: 6, Type: assistant.EventProcessExited}) {
			e.streamOf(conv) <- ev
		}
		eventually(t, "the consumer's end", func() bool { return !e.attached(conv) })
	}}
	if got := e.retry(conv, row.ID); got != notWaiting || !followed {
		t.Fatalf("got %q, followed %v", got, followed)
	}
	if e.attached(conv) {
		t.Fatal("a consumer follows a process that is gone")
	}
	eventually(t, "the key revoked", func() bool { return e.keys.wasRevoked(key) })
	e.waitLog(t, "> first\n> then this\n< done\n")
	e.waitRows(t, conv)
	e.waitFree(t, conv)
}

// A send mints a key for a process that runs already, since a slow request started
// it after the chat's key was revoked. No older process's exit is to come, so the next
// exit is that one's own.
func TestAssistant_KeyForARunningProcess(t *testing.T) {
	e, _, _, conv, _ := failedEnv(t)
	_ = e.svc.revokeStored(context.Background(), conv)
	e.runner.mu.Lock()
	e.runner.after = 6
	e.runner.mu.Unlock()
	m := e.send(t, conv, "next")
	key := e.keys.minted[len(e.keys.minted)-1]
	e.runner.setLive(conv, false)
	e.emit(append(turnOf(7, m.ID.String(), "done"), assistant.Event{Seq: 10, Type: assistant.EventProcessExited})...)
	eventually(t, "the consumer's end", func() bool { return !e.attached(conv) })
	eventually(t, "the key revoked", func() bool { return e.keys.wasRevoked(key) })
	e.waitFree(t, conv)
}

// O5. A chat that started over has no recorded epoch and an earlier chat's events
// in the runner's buffer: reading starts at the line.
func TestAssistant_FollowedWithNoRecordedEpoch(t *testing.T) {
	e, timers := newAsvEnv(t), &apTimers{}
	e.svc.afterFunc = timers.after
	conv, ctx := e.admin.UserID, context.Background()
	e.midTurn(t, conv)
	if err := e.svc.NewChat(ctx, e.admin, conv); err != nil {
		t.Fatal(err)
	}
	e.setOnSend(func(assistant.TurnRequest) error {
		e.runner.setLive(conv, true) // it can steer
		e.wait(t, conv, awtStep, "second")
		e.runner.setLive(conv, false)
		return assistant.ErrAPIKeyMissing
	})
	if _, err := e.svc.Send(ctx, e.admin, conv, "opens", nil); err == nil {
		t.Fatal("sent")
	}
	e.waitRows(t, conv, "second failed")
	if row, err := e.repo.GetConversation(ctx, conv); err != nil || row.RunnerEpoch != nil {
		t.Fatalf("the epoch is recorded, so this tests nothing: %+v, %v", row, err)
	}
	e.runner.mu.Lock()
	e.runner.after = 20
	e.runner.mu.Unlock()
	line := e.loseAnswer(conv)
	e.retry(conv, e.waitID(conv, 0))
	e.setOnSend(nil)
	e.at(conv, *line, assistant.LineEnded, 23, true)
	e.newStream(append([]assistant.Event{{Seq: 19, Type: assistant.EventTextDone, Text: "the old chat's"}}, turnOf(21, *line, "done")...)...)
	timers.fireLast(t)
	e.waitLog(t, "> second\n< done\n")
	e.waitFree(t, conv)
	if got := e.runner.lastAfter(); got != 20 {
		t.Fatalf("read from %d", got)
	}
}

// O7. The runner restarts, so nobody knows a line that Claude Code has read. The
// line goes again under its own id, which Claude Code ignores: the message is in
// the transcript without a reply, and the chat is free.
func TestAssistant_IgnoredLine(t *testing.T) {
	e, _, _, conv, failed := lostEnv(t)
	line := e.loseAnswer(conv)
	e.retry(conv, failed)
	e.setOnSend(nil)
	e.runner.mu.Lock()
	e.runner.epoch, e.runner.after = "e2", 0
	e.runner.live = map[uuid.UUID]bool{}
	e.runner.mu.Unlock()
	e.newStream(started(1, *line), assistant.Event{Seq: 2, Type: assistant.EventIdle})
	if got := e.retry(conv, failed); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := e.linesOf("then this"); len(got) != 2 || got[1] != *line {
		t.Fatalf("written as %q, want %q again", got, *line)
	}
	e.waitFree(t, conv)
	if e.log(t) != "> first\n> then this\n" || len(e.rows(conv)) != 0 {
		t.Fatalf("transcript %q, rows %q", e.log(t), e.rows(conv))
	}
}

// O8. Something that says nothing about a line takes the id from no message.
func TestAssistant_FailingKeepsTheLineID(t *testing.T) {
	t.Run("the process ends", func(t *testing.T) {
		e, _, _, conv := handedEnv(t)
		line := e.lineOf(conv, 0)
		e.crash(conv, 2)
		e.waitRows(t, conv, "then this failed")
		if got := e.lineOf(conv, 0); got != line {
			t.Fatalf("line %q, want %q", got, line)
		}
		// This process didn't read it, but one of an earlier runner may have, so a
		// Retry writes the same line.
		e.newStream()
		if got := e.retry(conv, e.waitID(conv, 0)); got != "" {
			t.Fatalf("got %q", got)
		}
		if got := e.linesOf("then this"); len(got) != 2 || got[1] != line {
			t.Fatalf("written as %q, want %q again", got, line)
		}
	})
	for name, tc := range map[string]struct {
		err   error
		state string
	}{
		"refused":         {refusal(t), awtFailed},
		"no conversation": {assistant.ErrNoConversation, awtHeld},
	} {
		t.Run(name, func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			var line string
			e.setOnSend(func(req assistant.TurnRequest) error { line = req.LineID; return tc.err })
			e.wait(t, conv, awtStep, "then this")
			e.svc.delivering.Wait()
			e.waitRows(t, conv, "then this "+tc.state)
			if got := e.lineOf(conv, 0); got != line {
				t.Fatalf("line %q, want %q", got, line)
			}
		})
	}
}

// O9. The line arrives late, after the runner said it doesn't know it, so the
// send that follows is answered by what has become of it. No event may be left to
// end the turn.
func TestAssistant_RetryOfALineThatIsOver(t *testing.T) {
	for _, state := range []string{assistant.LineEnded, assistant.LineCancelled} {
		t.Run(state, func(t *testing.T) {
			e, _, _, conv, failed := failedEnv(t)
			var line string
			e.setOnSend(func(req assistant.TurnRequest) error { line = req.LineID; return assistant.ErrRunnerUnreachable })
			e.retry(conv, failed)
			e.setOnSend(func(req assistant.TurnRequest) error { // too late for the question
				e.runner.mu.Lock()
				e.runner.give(conv, req.LineID, state)
				e.runner.mu.Unlock()
				return nil
			})
			got := e.retry(conv, failed)
			e.waitFree(t, conv)
			if state == assistant.LineEnded {
				if got != "" || e.log(t) != "> first\n> meanwhile\n> then this\n" || len(e.rows(conv)) != 0 {
					t.Fatalf("got %q, transcript %q, rows %q", got, e.log(t), e.rows(conv))
				}
				return
			}
			// Certainly unread: failed again, and the next Retry writes a new line.
			if got != notWaiting || e.log(t) != "> first\n> meanwhile\n" || !slices.Equal(e.rows(conv), []string{"then this failed"}) {
				t.Fatalf("got %q, transcript %q, rows %q", got, e.log(t), e.rows(conv))
			}
			e.setOnSend(nil)
			if got := e.retry(conv, failed); got != "" {
				t.Fatalf("got %q", got)
			}
			if lines := e.linesOf("then this"); lines[len(lines)-1] == line {
				t.Fatal("written under an id Claude Code ignores")
			}
		})
	}
}

// The line arrives late, as in O9, and waits behind a turn that nobody followed.
// Nothing has read it and a now may still drop it, so its message is on the list
// until it is read.
func TestAssistant_RetryOfALineThatIsQueued(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setFails bool
		tells    func(seq int64, line string) assistant.Event
		log      string
		rows     []string
	}{
		{name: "read", tells: started, log: "> then this\n"},
		{name: "read, handing it fails", setFails: true, tells: started, log: "> then this\n"},
		{name: "dropped", tells: cancelled, rows: []string{"then this failed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, repo, timers, conv, failed := failedEnv(t)
			var line string
			e.setOnSend(func(req assistant.TurnRequest) error { line = req.LineID; return assistant.ErrRunnerUnreachable })
			e.retry(conv, failed)
			e.setOnSend(func(req assistant.TurnRequest) error {
				e.runner.mu.Lock()
				e.runner.give(conv, req.LineID, assistant.LineQueued)
				e.runner.mu.Unlock()
				if tc.setFails {
					repo.set("set", 1)
				}
				return nil
			})
			if got := e.retry(conv, failed); got != notWaiting {
				t.Fatalf("got %q", got)
			}
			repo.used(t)
			if tc.setFails {
				timers.fireLast(t)
			}
			if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) || e.log(t) != "> first\n> meanwhile\n" {
				t.Fatalf("rows %q, transcript %q", got, e.log(t))
			}
			if !e.turnState(t, conv).inFlight {
				t.Fatal("the chat reads idle")
			}
			e.emit(tc.tells(7, line))
			e.waitPublished(t, conv, 7)
			e.waitRows(t, conv, tc.rows...)
			if got := e.log(t); got != "> first\n> meanwhile\n"+tc.log {
				t.Fatalf("transcript %q", got)
			}
			if len(tc.rows) > 0 && e.lineOf(conv, 0) != "" {
				t.Fatal("it kept a line that was dropped")
			}
		})
	}
}

// A message whose write got no answer is written again, and the runner answers
// that an earlier process has had that line: the message goes where the line did,
// and the chat waits for no event of it.
func TestAssistant_DeliveryOfAKnownLine(t *testing.T) {
	for _, state := range []string{assistant.LineEnded, assistant.LineCancelled} {
		t.Run(state, func(t *testing.T) {
			e, timers := newAsvEnv(t), &apTimers{}
			e.svc.afterFunc = timers.after
			conv := e.admin.UserID
			e.midTurn(t, conv)
			var line string
			e.setOnSend(func(req assistant.TurnRequest) error { line = req.LineID; return assistant.ErrRunnerUnreachable })
			e.wait(t, conv, awtStep, "then this")
			e.svc.delivering.Wait()
			e.waitRows(t, conv, "then this held")
			e.setOnSend(func(assistant.TurnRequest) error {
				e.runner.mu.Lock()
				defer e.runner.mu.Unlock()
				e.runner.past[conv] = []assistant.LiveLine{{ID: line, State: state}}
				e.runner.given[line] = asvGiven{epoch: "e1"}
				return nil
			})
			timers.fireLast(t)
			e.svc.delivering.Wait()
			rows, texts := []string{}, "first, then this"
			if state == assistant.LineCancelled {
				rows, texts = []string{"then this failed"}, "first"
			}
			if got := e.rows(conv); !slices.Equal(got, rows) || e.texts(t) != texts {
				t.Fatalf("rows %q, transcript %q", got, e.texts(t))
			}
			e.emit(assistant.Event{Seq: 2, Type: assistant.EventTurnDone})
			e.waitFree(t, conv)
		})
	}
}

// --- a line that is over while its events are unread ---

// The chat is busy until the events the runner had are read, whichever is the
// last: the turn's own end may have been handled before anyone asked.
func TestAssistant_BusyUntilTheEventsAreRead(t *testing.T) {
	e, repo, timers, conv, failed := failedEnv(t)
	line := e.loseAnswer(conv)
	e.retry(conv, failed)
	e.setOnSend(nil)
	repo.set("take", 1)
	evs := turnOf(7, *line, "done")
	e.emit(evs...)
	e.waitPublished(t, conv, 9)
	e.svc.delivering.Wait()
	repo.used(t)
	e.at(conv, *line, assistant.LineEnded, 10, true)
	timers.fireLast(t)
	if !e.turnState(t, conv).inFlight {
		t.Fatal("free with an event unread")
	}
	e.emit(assistant.Event{Seq: 10, Type: assistant.EventSession, SessionID: "s"})
	e.waitFree(t, conv)
	timers.fireLast(t)
	e.waitRows(t, conv)
	if got := e.texts(t); got != "first, meanwhile, then this" {
		t.Fatalf("transcript %q", got)
	}
}

// The events can't be read: the consumer's own end frees the chat.
func TestAssistant_UnreadEventsAreLost(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		t.Run(fmt.Sprintf("the runner restarted %v", restarted), func(t *testing.T) {
			e, _, timers, conv, failed := lostEnv(t)
			e.newStream()
			line := e.loseAnswer(conv)
			e.retry(conv, failed)
			e.setOnSend(nil)
			e.at(conv, *line, assistant.LineEnded, 8, false)
			timers.fireLast(t)
			if !e.turnState(t, conv).inFlight {
				t.Fatal("free with events unread")
			}
			e.lose(conv, restarted)
			e.waitFree(t, conv)
			if got := e.texts(t); got != "first, then this" {
				t.Fatalf("transcript %q", got)
			}
		})
	}
}

// --- a row whose delete failed ---

// The row of a message that was stored as its own turn is still in the table,
// with its line id. Nothing that goes by line ids takes it into the transcript
// beside that message.
func TestAssistant_UnlistedRowIsNotTaken(t *testing.T) {
	for _, by := range []string{"the runner's list", "an event"} {
		t.Run(by, func(t *testing.T) {
			e, repo, _, conv, failed := failedEnv(t)
			repo.set("delete", -1)
			if got := e.retry(conv, failed); got != "" {
				t.Fatalf("got %q", got)
			}
			line := e.lineOf(conv, 0)
			if by == "an event" {
				// A turn before it ends first, which lets go of the opening line.
				e.emit(assistant.Event{Seq: 7, Type: assistant.EventTurnDone, Busy: true}, started(8, line))
				e.waitPublished(t, conv, 8)
			} else {
				lc := &assistant.LiveConversation{ConversationID: conv, LastSeq: 6, Lines: []assistant.LiveLine{{ID: line, State: assistant.LineEnded}}}
				if _, err := e.svc.settleWaiting(context.Background(), conv, lc); err != nil {
					t.Fatal(err)
				}
			}
			if got := e.texts(t); got != "first, meanwhile, then this" {
				t.Fatalf("transcript %q", got)
			}
		})
	}
}

// refusal is a runner's refusal that no sentinel stands for.
func refusal(t *testing.T) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadRequest) }))
	defer srv.Close()
	_, err := assistant.NewClient(srv.URL, "").SendTurn(context.Background(), uuid.New(), assistant.TurnRequest{})
	if !assistant.IsRefusal(err) || !assistant.Answered(err) {
		t.Fatalf("%v is no refusal", err)
	}
	return err
}
