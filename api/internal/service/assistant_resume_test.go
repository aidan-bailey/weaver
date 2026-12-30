package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// What becomes of a chat's waiting messages when the API restarts, its process is
// lost, a setting stops it, or it starts over.

// --- harness ---

// restart stops the API and starts another on the same repository and runner, whose
// events the new one reads from streams of its own. It has not resumed yet.
func (e *asvEnv) restart(t *testing.T) (*waitingFailRepo, *apTimers) {
	t.Helper()
	e.svc.close()
	e.svc.delivering.Wait()
	e.runner.mu.Lock()
	e.runner.stream = make(chan assistant.Event, 64)
	for id := range e.runner.streams {
		e.runner.streams[id] = make(chan assistant.Event, 64)
	}
	e.runner.onSend, e.runner.onLive = nil, nil
	e.runner.mu.Unlock()
	timers := &apTimers{}
	e.svc = e.newService(t, e.repo, e.runner, zerolog.Nop())
	repo := e.failingRepo()
	e.svc.afterFunc = timers.after
	return repo, timers
}

func (e *asvEnv) resume(t *testing.T) {
	t.Helper()
	if err := e.svc.ResumeConsumers(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// waitSettled waits until conv is taken up, with no missed event and no delivery left.
// delivering can't be waited on while events are read: they start deliveries.
func (e *asvEnv) waitSettled(t *testing.T, conv uuid.UUID) {
	t.Helper()
	eventually(t, "the chat taken up", func() bool {
		lock := e.svc.convLock(conv)
		lock.Lock()
		defer lock.Unlock()
		e.svc.mu.Lock()
		defer e.svc.mu.Unlock()
		st := e.svc.states[conv]
		return st == nil || !st.recheck && st.unreadTo == 0
	})
}

// forgetLine has the runner know nothing of line.
func (e *asvEnv) forgetLine(conv uuid.UUID, line string) {
	e.runner.mu.Lock()
	defer e.runner.mu.Unlock()
	e.runner.lines[conv] = slices.DeleteFunc(e.runner.lines[conv], func(l assistant.LiveLine) bool { return l.ID == line })
	delete(e.runner.given, line)
}

func (e *asvEnv) setRow(conv uuid.UUID, i int, state string) {
	id, line := e.waitID(conv, i), uuid.MustParse(e.lineOf(conv, i))
	_ = e.repo.SetWaitingState(context.Background(), id, state, &line)
}

// --- the API restarts ---

func TestAssistant_ResumeWaiting(t *testing.T) {
	const both = "> first\n< one\n> then this\n< two\n"
	replies := func(line string) []assistant.Event {
		return append([]assistant.Event{{Seq: 2, Type: assistant.EventTextDone, Text: "one"}, {Seq: 3, Type: assistant.EventTurnDone, Busy: true}},
			turnOf(4, line, "two")...)
	}
	for _, tc := range []struct {
		name string
		// away is what happens while there is no API, and what the runner replays of it.
		away func(e *asvEnv, conv uuid.UUID, line, first string) []assistant.Event
		// want are the rows once the chat is taken up, and line whether they keep the line id.
		rows []string
		line bool
		// written is how often the message has been written then.
		written int
		then    func(t *testing.T, e *asvEnv, conv uuid.UUID, line string)
	}{
		{"still queued", func(*asvEnv, uuid.UUID, string, string) []assistant.Event { return nil },
			[]string{"then this handed"}, true, 1, func(t *testing.T, e *asvEnv, conv uuid.UUID, line string) {
				e.emit(replies(line)...)
				e.waitLog(t, both)
				e.waitFree(t, conv)
			}},
		{"read and finished", func(e *asvEnv, conv uuid.UUID, line, first string) []assistant.Event {
			e.at(conv, first, assistant.LineEnded, 1, true)
			e.at(conv, line, assistant.LineEnded, 6, true)
			return replies(line)
		}, nil, false, 1, func(t *testing.T, e *asvEnv, conv uuid.UUID, _ string) {
			e.waitLog(t, both)
			e.waitFree(t, conv)
		}},
		{"failed, read and finished", func(e *asvEnv, conv uuid.UUID, line, first string) []assistant.Event {
			e.setRow(conv, 0, awtFailed)
			e.at(conv, first, assistant.LineEnded, 1, true)
			e.at(conv, line, assistant.LineEnded, 6, true)
			return replies(line)
		}, nil, false, 1, func(t *testing.T, e *asvEnv, conv uuid.UUID, _ string) {
			e.waitLog(t, both)
			e.waitFree(t, conv)
		}},
		{"failed, and queued", func(e *asvEnv, conv uuid.UUID, _, _ string) []assistant.Event {
			e.setRow(conv, 0, awtFailed)
			return nil
		}, []string{"then this handed"}, true, 1, func(t *testing.T, e *asvEnv, conv uuid.UUID, line string) {
			e.emit(replies(line)...)
			e.waitLog(t, both)
		}},
		{"dropped", func(e *asvEnv, conv uuid.UUID, line, _ string) []assistant.Event {
			e.at(conv, line, assistant.LineCancelled, 2, true)
			return []assistant.Event{cancelled(2, line)}
		}, []string{"then this failed"}, false, 1, nil},
		{"never arrived", func(e *asvEnv, conv uuid.UUID, line, _ string) []assistant.Event {
			e.forgetLine(conv, line)
			return nil
		}, []string{"then this handed"}, true, 2, func(t *testing.T, e *asvEnv, conv uuid.UUID, line string) {
			e.emit(replies(line)...)
			e.waitLog(t, both)
			if got := e.linesOf("then this"); len(got) != 2 || got[0] != got[1] {
				t.Fatalf("written as %q", got)
			}
		}},
		{"the process ended, and had read it", func(e *asvEnv, conv uuid.UUID, line, first string) []assistant.Event {
			e.at(conv, first, assistant.LineEnded, 1, true)
			e.at(conv, line, assistant.LineEnded, 7, false)
			return append(replies(line), assistant.Event{Seq: 7, Type: assistant.EventProcessExited})
		}, []string{"then this failed"}, true, 1, func(t *testing.T, e *asvEnv, conv uuid.UUID, line string) {
			e.runner.mu.Lock()
			e.runner.given[line] = asvGiven{"e1", 3} // it was given after the first turn, so only its own events are read
			e.runner.stream = streamWith(append(turnOf(4, line, "two"), assistant.Event{Seq: 7, Type: assistant.EventProcessExited})...)
			e.runner.mu.Unlock()
			if key := e.retry(conv, e.waitID(conv, 0)); key != notWaiting {
				t.Fatalf("Retry answers %q", key)
			}
			e.waitLog(t, "> first\n> then this\n< two\n")
			if n := e.sent("then this"); n != 1 {
				t.Fatalf("written %d times", n)
			}
		}},
		{"the runner started over", func(e *asvEnv, conv uuid.UUID, _, _ string) []assistant.Event {
			e.startOver(conv)
			return nil
		}, []string{"then this failed"}, true, 1, func(t *testing.T, e *asvEnv, conv uuid.UUID, line string) {
			if key := e.retry(conv, e.waitID(conv, 0)); key != "" {
				t.Fatalf("Retry answers %q", key)
			}
			if got := e.linesOf("then this"); len(got) != 2 || got[1] != line {
				t.Fatalf("written as %q, want %q again", got, line)
			}
			e.waitRows(t, conv)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _, conv := handedEnv(t)
			line, first := e.lineOf(conv, 0), e.repo.messages()[0].ID.String()
			_, _ = e.restart(t)
			e.at(conv, first, assistant.LineStarted, 1, true)
			replay := append([]assistant.Event{started(1, first)}, tc.away(e, conv, line, first)...)
			e.emit(replay...)
			e.resume(t)
			e.waitRows(t, conv, tc.rows...)
			e.waitSettled(t, conv)
			if len(tc.rows) > 0 {
				if got := e.lineOf(conv, 0); (got == line) != tc.line || !tc.line && got != "" {
					t.Fatalf("line id %q, was %q", got, line)
				}
			}
			if n := e.sent("then this"); n != tc.written {
				t.Fatalf("written %d times", n)
			}
			if tc.then != nil {
				tc.then(t, e, conv, line)
			}
			if slices.Contains(tc.rows, "then this failed") != e.everFailed(t, conv, "then this") && tc.name != "the runner started over" && tc.name != "the process ended, and had read it" {
				t.Fatal("the tabs were told otherwise")
			}
		})
	}
}

// A message that was only held goes to the process that has become free meanwhile.
func TestAssistant_ResumeDeliversAHeldMessage(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	first := e.repo.messages()[0].ID.String()
	e.wait(t, conv, awtAfter, "later")
	e.restart(t)
	e.at(conv, first, assistant.LineEnded, 3, true)
	e.emit(turnOf(1, first, "one")...)
	e.resume(t)
	if got := e.waitTurns(t, 2)[1]; got.Text != "later" || !got.Steer {
		t.Fatalf("turn %+v", got)
	}
	e.waitRows(t, conv, "later handed")
	e.emit(turnOf(4, e.lineOf(conv, 0), "two")...)
	e.waitLog(t, "> first\n< one\n> later\n< two\n")
	e.waitFree(t, conv)
}

// The exit of the process before the one that runs is among the events the runner
// replays: it does not end the reading.
func TestAssistant_ResumePastAnOlderExit(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	line := e.send(t, conv, "first").ID.String()
	e.restart(t)
	e.at(conv, line, assistant.LineStarted, 2, true)
	e.emit(assistant.Event{Seq: 1, Type: assistant.EventProcessExited}, started(2, line))
	e.resume(t)
	e.waitPublished(t, conv, 2)
	e.emit(assistant.Event{Seq: 3, Type: assistant.EventTextDone, Text: "one"}, assistant.Event{Seq: 4, Type: assistant.EventTurnDone})
	e.waitLog(t, "> first\n< one\n")
	e.waitFree(t, conv)
	if !e.attached(conv) || e.crashes(t) != 0 {
		t.Fatal("the events are no longer read")
	}
}

// Nothing goes behind a plain send's line that the process has not read yet.
func TestAssistant_ResumeKeepsTheOpeningLine(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	line := e.send(t, conv, "first").ID.String()
	e.restart(t)
	e.resume(t)
	if got := e.turnState(t, conv); !got.inFlight || !got.opening {
		t.Fatalf("resumed as %+v", got)
	}
	e.wait(t, conv, awtStep, "then this")
	e.svc.delivering.Wait()
	if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) {
		t.Fatalf("rows %q", got)
	}
	e.emit(started(1, line))
	e.waitRows(t, conv, "then this handed")
	if e.texts(t) != "first" {
		t.Fatalf("transcript %q", e.texts(t))
	}
}

// The API stops after a Retry has stored its message and before its row is deleted.
func TestAssistant_RestartDuringARetry(t *testing.T) {
	for _, state := range []string{"", assistant.LineQueued, assistant.LineStarted} {
		for _, first := range []string{"resume", "retry", "send"} {
			t.Run(fmt.Sprintf("listed %q, then a %s", state, first), func(t *testing.T) {
				e, _, _, conv, failed := lostEnv(t)
				hang, sent := make(chan struct{}), make(chan struct{})
				line := ""
				e.setOnSend(func(req assistant.TurnRequest) error {
					line = req.LineID
					close(sent)
					<-hang
					return assistant.ErrRunnerUnreachable
				})
				old, done := e.svc, make(chan struct{})
				go func() {
					defer close(done)
					_, _ = old.RetryWaiting(context.Background(), e.admin, conv, failed)
				}()
				<-sent
				if e.texts(t) != "first, then this" || len(e.rows(conv)) != 1 {
					t.Fatalf("transcript %q, rows %q: the API stops too early", e.texts(t), e.rows(conv))
				}
				_, _ = e.restart(t)
				if state != "" {
					e.runner.mu.Lock()
					e.runner.give(conv, line, assistant.LineQueued)
					e.runner.mu.Unlock()
				}
				if state == assistant.LineStarted {
					e.at(conv, line, state, 5, true)
					e.emit(started(5, line))
				}
				want := "first, then this"
				switch first {
				case "retry":
					if key := e.retry(conv, failed); key != notWaiting {
						t.Errorf("Retry answers %q", key)
					}
				case "send":
					_, err := e.svc.Send(context.Background(), e.admin, conv, "meanwhile", nil)
					if state != "" && errKey(err) != "assistant_turn_in_flight" || state == "" && err != nil {
						t.Errorf("the send answers %v", err)
					}
					if err == nil {
						want += ", meanwhile"
					}
				}
				e.resume(t)
				if state != "" {
					if state == assistant.LineQueued {
						e.emit(started(5, line))
					}
					e.emit(assistant.Event{Seq: 6, Type: assistant.EventTextDone, Text: "two"}, assistant.Event{Seq: 7, Type: assistant.EventTurnDone})
					e.waitFree(t, conv)
				}
				if e.texts(t) != want || len(e.rows(conv)) != 0 {
					t.Fatalf("transcript %q, rows %q", e.texts(t), e.rows(conv))
				}
				t.Cleanup(func() { close(hang); <-done })
			})
		}
	}
}

// A runner that can't be reached is asked until it answers.
func TestAssistant_ResumeUntilReachable(t *testing.T) {
	e, _, _, conv := handedEnv(t)
	e.restart(t)
	e.svc.resumeWait = time.Millisecond
	asks := 0
	e.runner.onLive = func() {
		e.runner.mu.Lock()
		defer e.runner.mu.Unlock()
		asks++
		e.runner.liveErr = assistant.ErrRunnerUnreachable
		if asks > 3 {
			e.runner.liveErr, e.runner.epoch, e.runner.live = nil, "e2", map[uuid.UUID]bool{}
		}
	}
	e.svc.ResumeUntilReachable(context.Background())
	if got := e.rows(conv); !slices.Equal(got, []string{"then this failed"}) || asks != 4 {
		t.Fatalf("rows %q after %d asks", got, asks)
	}

	e.runner.onLive = nil
	e.runner.liveErr = assistant.ErrRunnerUnreachable
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.svc.resumeWait = time.Hour
	e.svc.ResumeUntilReachable(ctx) // returns
}

// Both containers restart, the API first. Every message fails once the runner
// answers, and its tabs hear so; a chat that a send has started a process for
// meanwhile keeps what it has.
func TestAssistant_ResumeWaitsForTheRunner(t *testing.T) {
	e, _, _, conv := handedEnv(t)
	e.wait(t, conv, awtAfter, "later")
	busy := e.itemConv(t, e.admin.UserID, 1)
	line := e.send(t, busy, "in the other").ID.String()
	e.streamOf(busy) <- started(1, line)
	e.waitPublished(t, busy, 1)
	e.wait(t, busy, awtStep, "waits there")
	e.svc.delivering.Wait()
	e.restart(t)
	e.runner.mu.Lock()
	e.runner.liveErr = assistant.ErrRunnerUnreachable
	e.runner.mu.Unlock()
	_, live, cancel, err := e.svc.Subscribe(context.Background(), e.admin, conv, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	for range 2 {
		if err := e.svc.ResumeConsumers(context.Background()); !errors.Is(err, assistant.ErrRunnerUnreachable) {
			t.Fatalf("got %v", err)
		}
	}
	if got := e.rows(conv); !slices.Equal(got, []string{"then this handed", "later held"}) {
		t.Fatalf("rows %q while the runner can't say", got)
	}
	e.runner.mu.Lock()
	e.runner.liveErr, e.runner.epoch, e.runner.live = nil, "e2", map[uuid.UUID]bool{}
	e.runner.mu.Unlock()
	e.send(t, busy, "again")
	// The message of before is not read again by the new process.
	if got := e.rows(busy); !slices.Equal(got, []string{"waits there failed"}) {
		t.Fatalf("rows %q after a send", got)
	}
	e.streamOf(busy) <- started(1, e.lastTurn().LineID)
	e.waitPublished(t, busy, 1)
	e.wait(t, busy, awtStep, "waits here")
	e.svc.delivering.Wait()
	key := e.repo.conv(busy).APIKeyID

	e.resume(t)
	if got := e.rows(conv); !slices.Equal(got, []string{"then this failed", "later failed"}) {
		t.Fatalf("rows %q", got)
	}
	select {
	case ev := <-live:
		if ev.Type != assistant.EventWaiting || ev.Busy || strings.Count(string(ev.Waiting), awtFailed) != 2 {
			t.Fatalf("told %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the open tab was told nothing")
	}
	if got := e.rows(busy); !slices.Equal(got, []string{"waits there failed", "waits here handed"}) {
		t.Fatalf("rows %q of the chat in use", got)
	}
	if got := e.turnState(t, busy); !got.inFlight || !e.attached(busy) || key == nil || e.keys.wasRevoked(*key) {
		t.Fatalf("the chat in use: %+v, key %v", got, key)
	}
}

func (e *asvEnv) lastTurn() assistant.TurnRequest {
	turns := e.runner.turnsCopy()
	return turns[len(turns)-1]
}

// Something reaches a chat before the resume does. It takes the chat up itself.
func TestAssistant_BeforeTheResume(t *testing.T) {
	t.Run("a send does not skip the reply that was missed", func(t *testing.T) {
		e := newAsvEnv(t)
		conv := e.admin.UserID
		line := e.send(t, conv, "first").ID.String()
		e.restart(t)
		e.at(conv, line, assistant.LineEnded, 3, true)
		e.runner.after = 3
		if _, err := e.svc.Send(context.Background(), e.admin, conv, "second", nil); errKey(err) != "assistant_turn_in_flight" {
			t.Fatalf("got %v", err)
		}
		e.emit(turnOf(1, line, "one")...)
		e.waitFree(t, conv)
		e.send(t, conv, "second")
		e.waitLog(t, "> first\n< one\n> second\n")
		e.resume(t)
	})
	t.Run("a send with a mode waits", func(t *testing.T) {
		e := newAsvEnv(t)
		conv := e.admin.UserID
		line := e.send(t, conv, "first").ID.String()
		e.restart(t)
		e.at(conv, line, assistant.LineStarted, 1, true)
		e.emit(started(1, line))
		e.wait(t, conv, awtStep, "then this")
		e.waitRows(t, conv, "then this handed")
	})
	t.Run("a Dismiss fails no other message", func(t *testing.T) {
		e, _, _, conv := handedEnv(t)
		e.wait(t, conv, awtAfter, "later")
		e.wait(t, conv, awtAfter, "not this")
		first := e.repo.messages()[0].ID.String()
		e.restart(t)
		e.at(conv, first, assistant.LineStarted, 1, true)
		e.emit(started(1, first))
		if err := e.svc.CancelWaiting(context.Background(), e.admin, conv, e.waitID(conv, 2)); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the chat followed", func() bool { return e.attached(conv) })
		e.waitSettled(t, conv)
		e.resume(t)
		if got := e.rows(conv); !slices.Equal(got, []string{"then this handed", "later held"}) || e.everFailed(t, conv, "later") {
			t.Fatalf("rows %q", got)
		}
	})
}

// The cap needs room before the resume, and takes no chat whose reply was missed.
func TestAssistant_CapSparesAChatWithAMissedReply(t *testing.T) {
	e, ls := newLimitEnv(t)
	ls.set(model.SettingAssistantMaxChats, "1")
	conv, other := e.itemConv(t, e.admin.UserID, 1), e.itemConv(t, e.admin.UserID, 2)
	line := e.send(t, conv, "first").ID.String()
	e.restart(t)
	e.svc.settings = ls
	e.at(conv, line, assistant.LineEnded, 3, true)
	if _, err := e.svc.Send(context.Background(), e.admin, other, "hello", nil); errKey(err) != "assistant_too_many_chats" {
		t.Errorf("got %v", err)
	}
	if got := e.runner.stoppedCopy(); len(got) != 0 {
		t.Fatalf("stopped %v", got)
	}
	for _, ev := range turnOf(1, line, "one") {
		e.streamOf(conv) <- ev
	}
	e.waitFree(t, conv)
	if got := e.log(t); !strings.Contains(got, "< one\n") {
		t.Fatalf("transcript %q", got)
	}
	e.send(t, other, "hello") // now it is idle
	if got := e.runner.stoppedCopy(); !slices.Equal(got, []uuid.UUID{conv}) {
		t.Fatalf("stopped %v", got)
	}
}

// A message that was held when the API stopped goes before one that is sent now.
func TestAssistant_SendGoesBehindAnOlderMessage(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.playTurn(t, conv, "first", assistant.Event{Seq: 1, Type: assistant.EventTurnDone})
	e.at(conv, e.repo.messages()[0].ID.String(), assistant.LineEnded, 1, true)
	eventually(t, "the turn recorded", func() bool { return e.repo.conv(conv).LastSeq == 1 })
	_ = e.repo.AddWaiting(context.Background(), &model.AssistantWaitingMessage{ConversationID: conv, UserID: conv, Mode: awtAfter, State: awtHeld,
		Content: []byte(`{"text":"older"}`), Line: "older", Request: []byte(`{"text":"older"}`)}, false)
	e.restart(t)
	res, err := e.svc.SendMessage(context.Background(), e.admin, conv, AssistantSendInput{Text: "newer", Mode: awtStep})
	if err != nil || res.Waiting == nil {
		t.Fatalf("got %+v, %v", res, err)
	}
	if got := e.waitTurns(t, 2)[1]; got.Text != "older" {
		t.Fatalf("turn %+v goes first", got)
	}
	e.waitRows(t, conv, "older handed", "newer held")
}

// The API died when a turn had ended and the next one's line was written, which its
// process has yet to read. The end that is read now is not that one's.
func TestAssistant_MissedTurnEndBeforeAQueuedLine(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	m := &model.AssistantMessage{ConversationID: conv, UserID: conv, Role: model.AssistantRoleUser, Content: []byte(`{"text":"second"}`)}
	_ = e.repo.AppendMessage(context.Background(), m)
	e.restart(t)
	e.at(conv, e.repo.messages()[0].ID.String(), assistant.LineEnded, 3, true)
	e.runner.mu.Lock()
	e.runner.give(conv, m.ID.String(), assistant.LineQueued)
	e.runner.mu.Unlock()
	e.resume(t)
	e.emit(assistant.Event{Seq: 1, Type: assistant.EventLine, LineID: e.repo.messages()[0].ID.String(), State: assistant.LineStarted},
		assistant.Event{Seq: 2, Type: assistant.EventTextDone, Text: "one"}, assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
	e.waitPublished(t, conv, 3)
	if got := e.turnState(t, conv); !got.inFlight || got.procFree || !got.opening {
		t.Fatalf("after the older turn's end %+v", got)
	}
	if evs := e.published(conv); !evs[len(evs)-1].Busy {
		t.Fatalf("the tabs were told %+v", evs[len(evs)-1])
	}
	e.wait(t, conv, awtStep, "then this")
	e.svc.delivering.Wait()
	if got := e.rows(conv); !slices.Equal(got, []string{"then this held"}) {
		t.Fatalf("rows %q behind an unread line", got)
	}
	e.emit(started(4, m.ID.String()))
	e.waitRows(t, conv, "then this handed")
	e.emit(assistant.Event{Seq: 5, Type: assistant.EventTextDone, Text: "two"}, assistant.Event{Seq: 6, Type: assistant.EventTurnDone, Busy: true})
	e.emit(turnOf(7, e.lineOf(conv, 0), "three")...)
	e.waitFree(t, conv)
}

// What fails while a chat is taken up is tried again.
func TestAssistant_ResumeFails(t *testing.T) {
	for _, method := range []string{"sent", "unsent", "list", "elsewhere"} {
		t.Run(method, func(t *testing.T) {
			e, _, _, conv := handedEnv(t)
			first := e.repo.messages()[0].ID.String()
			other := e.itemConv(t, e.admin.UserID, 1)
			_ = e.repo.AddWaiting(context.Background(), &model.AssistantWaitingMessage{ConversationID: other, State: awtHeld, Content: []byte(`{"text":"stray"}`)}, false)
			sent := &model.AssistantWaitingMessage{ConversationID: other, State: awtFailed, Content: []byte(`{"text":"sent"}`)}
			_ = e.repo.AddWaiting(context.Background(), sent, false)
			_ = e.repo.AppendMessage(context.Background(), &model.AssistantMessage{ConversationID: other, Role: model.AssistantRoleUser,
				Content: mustJSON(assistantUserContent{Text: "sent", WaitingID: &sent.ID})})
			repo, _ := e.restart(t)
			e.at(conv, first, assistant.LineStarted, 1, true)
			e.emit(started(1, first))
			repo.set(method, 1)
			if err := e.svc.ResumeConsumers(context.Background()); err == nil {
				t.Fatal("no error")
			}
			if key := e.repo.conv(conv).APIKeyID; key == nil {
				t.Fatal("the chat's key is gone")
			}
			repo.used(t)
			e.resume(t)
			e.waitRows(t, conv, "then this handed")
			e.waitRows(t, other, "stray failed")
			if !e.attached(conv) {
				t.Fatal("nobody reads the chat's events")
			}
		})
	}
}

// The chat is taken up, but a message of it can't be settled: the next delivery does.
func TestAssistant_ResumeSettlesLater(t *testing.T) {
	e, _, _, conv := handedEnv(t)
	line, first := e.lineOf(conv, 0), e.repo.messages()[0].ID.String()
	repo, _ := e.restart(t)
	e.at(conv, first, assistant.LineStarted, 1, true)
	e.emit(started(1, first))
	e.forgetLine(conv, line)
	repo.set("set", 1)
	e.resume(t)
	eventually(t, "it is written again", func() bool { return e.sent("then this") == 2 })
	repo.used(t)
	e.waitRows(t, conv, "then this handed")
	if got := e.linesOf("then this"); got[0] != got[1] {
		t.Fatalf("written as %q", got)
	}
}

// A send starts a process while the resume is about to retire the chat it found idle.
func TestAssistant_ResumeSparesAChatThatIsSentTo(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.send(t, conv, "first")
	repo, _ := e.restart(t)
	e.runner.setLive(conv, false)
	calls := 0
	repo.onCall = func() {
		if calls++; calls == 2 { // the rest of the messages fail: which chats are in use is settled
			e.send(t, conv, "second")
		}
	}
	e.resume(t)
	if key := e.repo.conv(conv).APIKeyID; key == nil || e.keys.wasRevoked(*key) || len(e.runner.stoppedCopy()) != 0 || !e.attached(conv) {
		t.Fatalf("key %v, stopped %v", key, e.runner.stoppedCopy())
	}
}

// --- a lost process ---

// The runner loses the process mid-turn. A tab that is open hears of the crash; one
// that loads later has it from the transcript, and not again from the stream. The
// next turn is read from its own first event, also where the runner numbers it as
// the crash was numbered here.
func TestAssistant_CrashFailsWaiting(t *testing.T) {
	for _, tc := range []struct {
		name      string
		restarted bool
		after     int64
	}{{"the runner restarted", true, 0}, {"the chat is unknown", false, 1}, {"the chat is unknown, and has gone on", false, 9}} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _, conv := handedEnv(t)
			e.wait(t, conv, awtAfter, "later")
			_, live, cancel, err := e.svc.Subscribe(context.Background(), e.admin, conv, 1)
			if err != nil {
				t.Fatal(err)
			}
			defer cancel()
			e.lose(conv, tc.restarted)
			e.waitRows(t, conv, "then this failed", "later failed")
			e.waitFree(t, conv)
			var got []assistant.EventType
			for len(got) == 0 || got[len(got)-1] != assistant.EventWaiting || !slices.Contains(got, assistant.EventTurnDone) {
				select {
				case ev := <-live:
					got = append(got, ev.Type)
				case <-time.After(3 * time.Second):
					t.Fatalf("the open tab got %v", got)
				}
			}
			if !slices.Contains(got, assistant.EventError) {
				t.Fatalf("the open tab got %v", got)
			}
			v, err := e.svc.Conversation(context.Background(), e.admin, conv, nil, 50)
			if err != nil || v.LastSeq != 3 || e.crashes(t) != 1 {
				t.Fatalf("last_seq %d, %d crashes, %v", v.LastSeq, e.crashes(t), err)
			}
			again, _, stop, _ := e.svc.Subscribe(context.Background(), e.admin, conv, v.LastSeq)
			stop()
			if types := eventTypes(again); slices.Contains(types, assistant.EventError) || slices.Contains(types, assistant.EventTurnDone) {
				t.Fatalf("a tab that loads later gets %v", types)
			}

			e.newStream()
			e.runner.mu.Lock()
			e.runner.after = tc.after
			e.runner.mu.Unlock()
			line := e.send(t, conv, "again").ID.String()
			// The next turn's events have the crash's numbers, so an open tab would take
			// them for ones it has: its stream ends, and it loads again.
			ended := false
			for drained := false; !drained; {
				select {
				case _, ok := <-live:
					ended, drained = !ok, !ok
				default:
					drained = true
				}
			}
			if ended != (tc.after < 3) {
				t.Fatalf("the open tab's stream ended: %v", ended)
			}
			eventually(t, "the next turn read", func() bool { return e.runner.lastAfter() == tc.after })
			if v, _ := e.svc.Conversation(context.Background(), e.admin, conv, nil, 50); v.LastSeq != tc.after {
				t.Fatalf("last_seq %d with the next turn from %d", v.LastSeq, tc.after)
			}
			e.emit(turnOf(tc.after+1, line, "two")...)
			e.waitLog(t, "> first\n> again\n< two\n")
			e.waitFree(t, conv)
		})
	}
}

// --- a changed setting ---

func TestAssistant_SettingChangeFailsWaiting(t *testing.T) {
	e, _, _, conv := handedEnv(t)
	e.wait(t, conv, awtAfter, "later")
	line := e.lineOf(conv, 0)
	if err := e.svc.StopAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := e.rows(conv); !slices.Equal(got, []string{"then this failed", "later failed"}) || e.lineOf(conv, 0) != line {
		t.Fatalf("rows %q as line %q, was %q", got, e.lineOf(conv, 0), line)
	}
	if ev := e.lastWaiting(t, conv); ev.Busy || strings.Count(string(ev.Waiting), awtFailed) != 2 {
		t.Fatalf("published %+v %s", ev, ev.Waiting)
	}
	e.send(t, conv, "again")
	if n := e.sent("then this"); n != 1 {
		t.Fatalf("written %d times", n)
	}
}

// Failing the messages fails with it: a later try does it.
func TestAssistant_SettingChangeWithTheDatabaseDown(t *testing.T) {
	e, repo, timers, conv := handedEnv(t)
	repo.set("fail", 1)
	if err := e.svc.StopAll(context.Background()); err == nil {
		t.Fatal("no error")
	}
	repo.used(t)
	if got := e.rows(conv); !slices.Equal(got, []string{"then this handed"}) {
		t.Fatalf("rows %q", got)
	}
	timers.fireLast(t)
	e.waitRows(t, conv, "then this failed")
}

// The chat's row can't be read, so its key is still good: that is said.
func TestAssistant_SettingChangeLeavesAKey(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.send(t, conv, "first")
	repo := e.failingRepo()
	repo.set("conversation", 1)
	if err := e.svc.StopAll(context.Background()); err == nil {
		t.Fatal("no error, and the key is valid")
	}
	repo.used(t)
	if err := e.svc.StopAll(context.Background()); err != nil || e.repo.conv(conv).APIKeyID != nil {
		t.Fatalf("the next one: %v", err)
	}
}

// A setting changes while a send is out: the send ends first, and the chat it leaves
// is stopped whole. The other chats do not wait for it.
func TestAssistant_SettingChangeDuringASend(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	other := e.itemConv(t, e.admin.UserID, 1)
	e.send(t, other, "in the other")
	k := uuid.New()
	_, _ = e.repo.EnsureGeneral(context.Background(), conv)
	_ = e.repo.SetAPIKey(context.Background(), conv, &k)
	e.runner.setLive(conv, true)
	stopped := make(chan error, 1)
	e.setOnSend(func(assistant.TurnRequest) error {
		go func() { // the busy one first, as StopAll may have them
			stopped <- e.svc.stopEach(context.Background(), []model.AssistantConversation{{ID: conv}, {ID: other}})
		}()
		eventually(t, "the other chat stopped", func() bool { return slices.Contains(e.runner.stoppedCopy(), other) })
		return nil
	})
	e.send(t, conv, "first")
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	e.setOnSend(nil)
	if e.attached(conv) || !slices.Contains(e.runner.stoppedCopy(), conv) {
		t.Fatal("the chat is still followed, or was not stopped")
	}
	if c := e.repo.conv(conv); c.RunnerEpoch == nil || *c.RunnerEpoch != "e1" || c.APIKeyID != nil {
		t.Fatalf("epoch %v, key %v", c.RunnerEpoch, c.APIKeyID)
	}
	e.send(t, conv, "second")
	if got := e.turnState(t, conv); !got.inFlight || !e.attached(conv) {
		t.Fatalf("after the next send %+v", got)
	}
}

// --- New chat and close ---

// An add, a Dismiss, a Send now and a Retry come while the process of the chat is
// being stopped. None of them reaches the chat that comes after it.
func TestAssistant_ChatEndsUnderItsWaitingMessages(t *testing.T) {
	for name, end := range map[string]func(e *asvEnv, conv uuid.UUID) error{
		"New chat": func(e *asvEnv, conv uuid.UUID) error { return e.svc.NewChat(context.Background(), e.admin, conv) },
		"close": func(e *asvEnv, conv uuid.UUID) error {
			return e.svc.CloseConversation(context.Background(), e.admin, conv)
		},
	} {
		for _, action := range []string{"retry", "now", "dismiss", "nothing"} {
			t.Run(name+", "+action, func(t *testing.T) {
				e := newAsvEnv(t)
				conv := e.itemConv(t, e.admin.UserID, 1)
				line := e.send(t, conv, "first").ID.String()
				e.streamOf(conv) <- started(1, line)
				e.waitPublished(t, conv, 1)
				e.wait(t, conv, awtStep, "handed")
				e.svc.delivering.Wait()
				e.wait(t, conv, awtAfter, "held")
				e.wait(t, conv, awtAfter, "failed")
				failed := e.waitID(conv, 2)
				_ = e.repo.SetWaitingState(context.Background(), failed, awtFailed, nil)
				turns := len(e.runner.turnsCopy())
				done := make(chan struct{})
				e.runner.onStop = func(uuid.UUID) {
					go func() {
						defer close(done)
						ctx := context.Background()
						switch action {
						case "retry":
							_, _ = e.svc.RetryWaiting(ctx, e.admin, conv, failed)
						case "now":
							_ = e.svc.SendWaitingNow(ctx, e.admin, conv, e.waitID(conv, 1))
						case "dismiss":
							_ = e.svc.CancelWaiting(ctx, e.admin, conv, failed)
						}
					}()
					time.Sleep(10 * time.Millisecond)
				}
				if err := end(e, conv); err != nil {
					t.Fatal(err)
				}
				<-done
				e.svc.delivering.Wait()
				if got := e.rows(conv); len(got) != 0 || len(e.runner.turnsCopy()) != turns {
					t.Fatalf("rows %q, turns %+v", got, e.runner.turnsCopy())
				}
				if c := e.repo.conv(conv); name == "close" && c.ClosedAt == nil {
					t.Fatal("the chat is open again")
				}
				e.svc.mu.Lock()
				defer e.svc.mu.Unlock()
				if len(e.svc.retrying)+len(e.svc.unlisted) != 0 {
					t.Fatalf("still held: %v %v", e.svc.retrying, e.svc.unlisted)
				}
			})
		}
	}
}

// A message sent while New chat is under way is the new chat's first.
func TestAssistant_AddDuringNewChat(t *testing.T) {
	e, _, _, conv := handedEnv(t)
	sent := make(chan error, 1)
	e.runner.onStop = func(uuid.UUID) {
		go func() {
			res, err := e.svc.SendMessage(context.Background(), e.admin, conv, AssistantSendInput{Text: "the first", Mode: awtStep})
			if err == nil && res.Message == nil {
				err = errors.New("it waits")
			}
			sent <- err
		}()
		time.Sleep(10 * time.Millisecond)
	}
	e.runner.after = 1
	if err := e.svc.NewChat(context.Background(), e.admin, conv); err != nil {
		t.Fatal(err)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if e.texts(t) != "the first" || len(e.rows(conv)) != 0 {
		t.Fatalf("transcript %q, rows %q", e.texts(t), e.rows(conv))
	}
}

// An event that was on its way when New chat came is not the new chat's, though that
// one is followed as well by then.
func TestAssistant_NewChatHearsNoOlderEvent(t *testing.T) {
	e := newAsvEnv(t)
	conv := e.admin.UserID
	e.midTurn(t, conv)
	e.svc.mu.Lock()
	gen := e.svc.states[conv].gen
	e.svc.mu.Unlock()
	if err := e.svc.NewChat(context.Background(), e.admin, conv); err != nil {
		t.Fatal(err)
	}
	e.send(t, conv, "the first")
	e.svc.handle(context.Background(), conv, gen, "e1", assistant.Event{Seq: 2, Type: assistant.EventTextDone, Text: "old"})
	e.svc.handle(context.Background(), conv, gen, "e1", assistant.Event{Seq: 3, Type: assistant.EventTurnDone})
	e.waitLog(t, "> the first\n")
	if !e.turnState(t, conv).inFlight {
		t.Fatal("the older chat's event ended the turn")
	}
}

// A row that was sent, and whose delete failed, goes with its chat, and so does its id.
func TestAssistant_NewChatForgetsAnUnlistedRow(t *testing.T) {
	e, repo, _, conv, failed := lostEnv(t)
	repo.set("delete", -1)
	if key := e.retry(conv, failed); key != "" {
		t.Fatalf("Retry answers %q", key)
	}
	if err := e.svc.NewChat(context.Background(), e.admin, conv); err != nil {
		t.Fatal(err)
	}
	if len(e.rows(conv)) != 0 || len(e.svc.unlisted) != 0 {
		t.Fatalf("rows %q, unlisted %v", e.rows(conv), e.svc.unlisted)
	}
}

// The runner can't be reached to stop the process: the chat goes on as it was, and is
// followed again once the runner answers.
func TestAssistant_NewChatFails(t *testing.T) {
	e, _, timers, conv := handedEnv(t)
	line, first := e.lineOf(conv, 0), e.repo.messages()[0].ID.String()
	e.runner.mu.Lock()
	e.runner.stopErr = assistant.ErrRunnerUnreachable
	e.runner.mu.Unlock()
	if err := e.svc.NewChat(context.Background(), e.admin, conv); errKey(err) != unreachable {
		t.Fatalf("got %v", err)
	}
	if e.texts(t) != "first" || !slices.Equal(e.rows(conv), []string{"then this handed"}) {
		t.Fatalf("transcript %q, rows %q", e.texts(t), e.rows(conv))
	}
	e.at(conv, first, assistant.LineStarted, 1, true)
	e.newStream(started(1, first), assistant.Event{Seq: 2, Type: assistant.EventTextDone, Text: "one"}, assistant.Event{Seq: 3, Type: assistant.EventTurnDone, Busy: true})
	timers.fireLast(t)
	e.emit(turnOf(4, line, "two")...)
	e.waitLog(t, "> first\n< one\n> then this\n< two\n")
	e.waitFree(t, conv)
}

// --- requests before the runs are settled ---

// unsettledRun is an API that has just started, with a run's turn still in flight in
// e.conv and one failed message there, and the run service that has yet to recover.
func unsettledRun(t *testing.T, line *uuid.UUID) (*runEnv, *runStoreMock, *AssistantRunService, *apTimers) {
	t.Helper()
	e := newRunEnv(t)
	timers := &apTimers{}
	e.svc.afterFunc = timers.after
	ctx := context.Background()
	k := uuid.New()
	_ = e.repo.SetAPIKey(ctx, e.conv, &k)
	_ = e.repo.SetProgress(ctx, e.conv, "e1", 7)
	e.runner.mu.Lock()
	e.runner.live[e.conv], e.runner.inFlight[e.conv], e.runner.lastSeq[e.conv] = true, true, 7
	e.runner.mu.Unlock()
	m := &model.AssistantWaitingMessage{ConversationID: e.conv, UserID: e.admin.UserID, Mode: awtStep, State: awtFailed, LineID: line,
		Content: []byte(`{"text":"again"}`), Line: "again", Request: []byte(`{"text":"again"}`)}
	if err := e.repo.AddWaiting(ctx, m, false); err != nil {
		t.Fatal(err)
	}
	conv := e.conv
	store := &runStoreMock{running: []model.AssistantRun{{ID: e.turn.RunID, ConversationID: &conv, State: model.AssistantRunRunning,
		UnattendedRule: assistant.UnattendedReadOnly}}}
	return e, store, NewAssistantRunService(AssistantRunDeps{Runs: store, Chats: e.svc}), timers
}

// A person's request comes before the API has found out that the turn is a run's.
// It steers nothing, and the run goes on under its rule.
func TestAssistant_RunIsLeftAloneUntilSettled(t *testing.T) {
	line := uuid.New()
	send := func(mode string) func(e *runEnv) error {
		return func(e *runEnv) error {
			_, err := e.svc.SendMessage(context.Background(), e.admin, e.conv, AssistantSendInput{Text: "meanwhile", Mode: mode})
			return err
		}
	}
	retry := func(e *runEnv) error {
		_, err := e.svc.RetryWaiting(context.Background(), e.admin, e.conv, e.waitID(e.conv, 0))
		return err
	}
	for name, tc := range map[string]struct {
		line *uuid.UUID
		do   func(e *runEnv) error
		want string
	}{
		"a send as a next step":         {nil, send(awtStep), "assistant_turn_in_flight"},
		"a send now":                    {nil, send(awtNow), "assistant_turn_in_flight"},
		"a plain send":                  {nil, send(""), "assistant_turn_in_flight"},
		"a Retry":                       {nil, retry, "assistant_turn_in_flight"},
		"a Retry of one written before": {&line, retry, "assistant_turn_in_flight"},
		"a delivery":                    {nil, func(e *runEnv) error { e.svc.deliver(context.Background(), e.conv); return nil }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, runs, timers := unsettledRun(t, tc.line)
			if err := tc.do(e); errKey(err) != tc.want {
				t.Errorf("answered %v", err)
			}
			if e.attached(e.conv) {
				t.Error("the run's turn is followed as a person's")
			}
			if err := runs.Recover(context.Background()); err != nil {
				t.Fatal(err)
			}
			e.feed(assistant.Event{Seq: 8, Type: assistant.EventApprovalRequested, ApprovalID: "ap-1", Tool: "update_items",
				Summary: "s", Input: []byte(`{"updates":[{"items":["A-1"],"priority":"high"}]}`)})
			if tc.want == "" {
				timers.fireLast(t) // the delivery that was put off takes the chat up as well
			}
			e.resume(t)
			eventually(t, "the approval answered by the rule", func() bool { return len(e.runner.answersCopy()) == 1 })
			if a := e.runner.answersCopy()[0].answer; a.Allow {
				t.Errorf("answered %+v, not by the read-only rule", a)
			}
			if err := send(awtStep)(e); errKey(err) != "assistant_steer_unavailable" {
				t.Errorf("a send during the settled run answers %v", err)
			}
			if turns := e.runner.turnsCopy(); len(turns) != 0 || !slices.Equal(e.rows(e.conv), []string{"again failed"}) {
				t.Errorf("written %+v, rows %q", turns, e.rows(e.conv))
			}
		})
	}
}

// Runs that can't be read keep no chat closed.
func TestAssistant_FailedRecoverOpensTheChats(t *testing.T) {
	e, store, runs, _ := unsettledRun(t, nil)
	store.listErr = errors.New("database down")
	if err := runs.Recover(context.Background()); err == nil {
		t.Fatal("no error")
	}
	res, err := e.svc.SendMessage(context.Background(), e.admin, e.conv, AssistantSendInput{Text: "meanwhile", Mode: awtStep})
	if err != nil || res.Waiting == nil {
		t.Fatalf("got %+v, %v", res, err)
	}
}

// A chat whose process has nothing to do is no run's, and is not held back.
func TestAssistant_FreeChatIsOpenBeforeTheRunsAreSettled(t *testing.T) {
	e, _, _, _ := unsettledRun(t, nil)
	e.runner.mu.Lock()
	e.runner.inFlight[e.conv] = false
	e.runner.mu.Unlock()
	if res, err := e.svc.SendMessage(context.Background(), e.admin, e.conv, AssistantSendInput{Text: "hello", Mode: awtStep}); err != nil || res.Message == nil {
		t.Fatalf("got %+v, %v", res, err)
	}
}
