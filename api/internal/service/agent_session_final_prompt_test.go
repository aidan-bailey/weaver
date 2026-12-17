package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const finalPromptText = "Summarise the review."

// finalPromptRow is a wrapUpRow whose close carries a final prompt.
func (e *asEnv) finalPromptRow(t *testing.T, status, since, prompt string) *model.LoomSession {
	t.Helper()
	row := e.wrapUpRow(t, status, since)
	row.ClosePrompt = &prompt
	return row
}

func TestFinalPrompt_SentAtReadyThenWrapUpAfterItsTurn(t *testing.T) {
	e := newASEnv(t)
	t0 := e.now
	row := e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)

	e.advance(t)
	if texts := sentTexts(t, e); len(texts) != 1 || texts[0] != finalPromptText {
		t.Fatalf("sent %q, want only the final prompt", texts)
	}
	if row.ClosePromptSentAt == nil || !row.ClosePromptSentAt.Equal(t0) || strVal(row.ClosePromptSince) != wrapUpSince {
		t.Errorf("stored sent_at %v since %s", row.ClosePromptSentAt, strVal(row.ClosePromptSince))
	}
	if e.sessions.wrapUpSentCalls != 0 || strVal(row.CloseStep) != "wrapping_up" || e.movedOn() {
		t.Fatalf("wrap-up calls %d step %s steps %v after the final prompt", e.sessions.wrapUpSentCalls, strVal(row.CloseStep), e.sessions.steps)
	}

	e.now = t0.Add(10 * time.Second)
	e.setLoom("Ready", "2026-11-30T12:00:05Z")
	e.advance(t)
	texts := sentTexts(t, e)
	if len(texts) != 2 || !strings.Contains(texts[1], "Minors") {
		t.Fatalf("sent %q, want the wrap-up second", texts)
	}
	if strVal(row.CloseWrapUpSince) != "2026-11-30T12:00:05Z" || e.movedOn() {
		t.Errorf("wrap-up since %s, steps %v", strVal(row.CloseWrapUpSince), e.sessions.steps)
	}

	e.now = t0.Add(20 * time.Second)
	e.loom.sessions = []loom.SessionState{{Status: "Ready", Since: "2026-11-30T12:00:15Z"}, {Status: "Paused"}}
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3
	e.advance(t)
	if row.EndedAt == nil || strVal(row.CloseStep) != "closed" || len(sentTexts(t, e)) != 2 {
		t.Errorf("ended %v step %s sent %d", row.EndedAt, strVal(row.CloseStep), len(e.loom.sent))
	}
}

func TestFinalPrompt_BusyWaits(t *testing.T) {
	for _, status := range []string{"Running", "Loading"} {
		t.Run(status, func(t *testing.T) {
			e := newASEnv(t)
			e.finalPromptRow(t, status, wrapUpSince, finalPromptText)
			e.advance(t)
			if len(e.loom.sent) != 0 || e.movedOn() {
				t.Fatalf("busy: sent %d steps %v", len(e.loom.sent), e.sessions.steps)
			}
			e.setLoom("Ready", "2026-11-30T12:00:03Z")
			e.advance(t)
			if texts := sentTexts(t, e); len(texts) != 1 || texts[0] != finalPromptText {
				t.Errorf("ready: sent %q", texts)
			}
		})
	}
}

func TestFinalPrompt_DroppedBeforeSend(t *testing.T) {
	for _, status := range []string{"Prompting", "Paused", "Recoverable", "Weird"} {
		t.Run(status, func(t *testing.T) {
			e := newASEnv(t)
			e.store.putErr = func(string) error { return errors.New("down") }
			row := e.finalPromptRow(t, status, wrapUpSince, finalPromptText)
			e.advance(t)
			if !e.movedOn() || len(e.loom.sent) != 0 || row.ClosePromptSentAt != nil {
				t.Errorf("steps %v sent %d sent_at %v", e.sessions.steps, len(e.loom.sent), row.ClosePromptSentAt)
			}
		})
	}
}

func TestFinalPrompt_FirstWindow(t *testing.T) {
	t.Run("at the minimum window", func(t *testing.T) {
		e := newASEnv(t)
		e.store.putErr = func(string) error { return errors.New("down") }
		e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
		e.now = e.now.Add(agentWrapUpTimeout - agentWrapUpMinWindow)
		e.advance(t)
		if !e.movedOn() || len(e.loom.sent) != 0 {
			t.Errorf("steps %v sent %d, want moved on with nothing sent", e.sessions.steps, len(e.loom.sent))
		}
	})
	t.Run("a second before it", func(t *testing.T) {
		e := newASEnv(t)
		e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
		e.now = e.now.Add(agentWrapUpTimeout - agentWrapUpMinWindow - time.Second)
		e.advance(t)
		if len(e.loom.sent) != 1 || e.movedOn() {
			t.Errorf("sent %d steps %v, want one send and no move", len(e.loom.sent), e.sessions.steps)
		}
	})
}

func TestFinalPrompt_WaitsForItsTurn(t *testing.T) {
	e := newASEnv(t)
	row := e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
	e.advance(t)
	if len(e.loom.sent) != 1 {
		t.Fatalf("sent %d, want the final prompt", len(e.loom.sent))
	}
	for _, c := range []struct{ name, status, since string }{
		{"running", "Running", "2026-11-30T12:00:03Z"},
		{"ready, the stored since", "Ready", strVal(row.ClosePromptSince)},
		{"ready, before the send", "Ready", "2026-11-30T11:59:00Z"},
	} {
		e.setLoom(c.status, c.since)
		e.advance(t)
		if e.movedOn() || e.sessions.wrapUpSentCalls != 0 || len(e.loom.sent) != 1 {
			t.Errorf("%s: steps %v wrap-up calls %d sent %d, want to wait", c.name, e.sessions.steps, e.sessions.wrapUpSentCalls, len(e.loom.sent))
		}
	}
	e.store.putErr = func(string) error { return errors.New("down") }
	e.setLoom("Paused", "")
	e.advance(t)
	if !e.movedOn() || len(e.loom.sent) != 1 {
		t.Errorf("paused: steps %v sent %d", e.sessions.steps, len(e.loom.sent))
	}
}

func TestFinalPrompt_DoubledBudget(t *testing.T) {
	// sentAt is when the final prompt goes out; the turn ends at endAt.
	sendThen := func(t *testing.T, e *asEnv, sentAt time.Duration) time.Time {
		t.Helper()
		t0 := e.now
		e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
		e.now = t0.Add(sentAt)
		e.advance(t)
		if len(e.loom.sent) != 1 {
			t.Fatalf("sent %d, want the final prompt", len(e.loom.sent))
		}
		return t0
	}
	t.Run("slow final turn", func(t *testing.T) {
		e := newASEnv(t)
		t0 := sendThen(t, e, 7*time.Minute)
		e.now = t0.Add(15 * time.Minute)
		e.setLoom("Ready", "2026-11-30T12:15:00Z")
		e.advance(t)
		if len(e.loom.sent) != 2 || e.movedOn() {
			t.Errorf("sent %d steps %v, want the wrap-up sent", len(e.loom.sent), e.sessions.steps)
		}
	})
	t.Run("finished too late", func(t *testing.T) {
		e := newASEnv(t)
		e.store.putErr = func(string) error { return errors.New("down") }
		t0 := sendThen(t, e, 7*time.Minute)
		e.now = t0.Add(2*agentWrapUpTimeout - agentWrapUpMinWindow)
		e.setLoom("Ready", "2026-11-30T12:18:00Z")
		e.advance(t)
		if len(e.loom.sent) != 1 || !e.movedOn() {
			t.Errorf("sent %d steps %v, want moved on", len(e.loom.sent), e.sessions.steps)
		}
	})
	t.Run("turn still running", func(t *testing.T) {
		e := newASEnv(t)
		e.store.putErr = func(string) error { return errors.New("down") }
		t0 := sendThen(t, e, 7*time.Minute)
		e.now = t0.Add(2 * agentWrapUpTimeout)
		e.setLoom("Running", "2026-11-30T12:07:00Z")
		e.advance(t)
		if len(e.loom.sent) != 1 || !e.movedOn() {
			t.Errorf("sent %d steps %v, want timed out", len(e.loom.sent), e.sessions.steps)
		}
	})
}

func TestFinalPrompt_RejectedWaits(t *testing.T) {
	e := newASEnv(t)
	row := e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
	e.loom.sendErr = rejected(409)
	e.advance(t)
	if e.movedOn() || row.ClosePromptSentAt != nil || e.sessions.closePromptSentCalls != 0 {
		t.Errorf("steps %v sent_at %v record calls %d", e.sessions.steps, row.ClosePromptSentAt, e.sessions.closePromptSentCalls)
	}
	e.loom.sendErr = nil
	e.advance(t)
	if row.ClosePromptSentAt == nil || len(e.loom.sent) != 2 {
		t.Errorf("the next run must send: sent %d sent_at %v", len(e.loom.sent), row.ClosePromptSentAt)
	}
}

func TestFinalPrompt_SendErrorStays(t *testing.T) {
	e := newASEnv(t)
	row := e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
	e.loom.sendErr = loom.ErrUnreachable
	e.advance(t)
	if strVal(row.CloseStep) != "wrapping_up" || row.ClosePromptSentAt != nil || e.movedOn() || e.sessions.closePromptSentCalls != 0 {
		t.Errorf("step %s sent_at %v steps %v record calls %d", strVal(row.CloseStep), row.ClosePromptSentAt, e.sessions.steps, e.sessions.closePromptSentCalls)
	}
	if strVal(row.CloseError) != "loom_unreachable" {
		t.Errorf("close error = %s, want loom_unreachable", strVal(row.CloseError))
	}
}

func TestFinalPrompt_RecordFailureStays(t *testing.T) {
	e := newASEnv(t)
	row := e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
	e.sessions.setClosePromptSentErr = errors.New("db down")
	e.advance(t)
	if len(e.loom.sent) != 1 || strVal(row.CloseStep) != "wrapping_up" || e.movedOn() || e.sessions.wrapUpSentCalls != 0 {
		t.Fatalf("sent %d step %s steps %v", len(e.loom.sent), strVal(row.CloseStep), e.sessions.steps)
	}
	e.advance(t)
	if len(e.loom.sent) != 2 {
		t.Errorf("sent %d, want the prompt sent again (2)", len(e.loom.sent))
	}
}

func TestFinalPrompt_SkipWrapUpSkipsIt(t *testing.T) {
	e := newASEnv(t)
	e.store.putErr = func(string) error { return errors.New("down") }
	row := e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
	row.CloseSkipWrapUp = true
	e.advance(t)
	if !e.movedOn() || len(e.loom.sent) != 0 {
		t.Errorf("steps %v sent %d", e.sessions.steps, len(e.loom.sent))
	}
}

func TestFinalPrompt_SentWithoutWrapUpConfig(t *testing.T) {
	e := newASEnv(t)
	e.store.putErr = func(string) error { return errors.New("down") }
	e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
	d := e.deps(e.loom)
	d.Milestones = nil
	e.svc = NewAgentSessionService(d)

	e.advance(t)
	if texts := sentTexts(t, e); len(texts) != 1 || texts[0] != finalPromptText || e.movedOn() {
		t.Fatalf("sent %q steps %v, want the final prompt only", texts, e.sessions.steps)
	}
	e.now = e.now.Add(10 * time.Second)
	e.setLoom("Ready", "2026-11-30T12:00:05Z")
	e.advance(t)
	if !e.movedOn() || len(e.loom.sent) != 1 {
		t.Errorf("steps %v sent %d, want moved on with 1 text", e.sessions.steps, len(e.loom.sent))
	}
}

func TestFinalPrompt_PersonRetryNeverSendsStoredPrompt(t *testing.T) {
	for _, sent := range []bool{false, true} {
		name := "unsent"
		if sent {
			name = "sent"
		}
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
			if sent {
				at := e.now
				row.ClosePromptSentAt, row.ClosePromptSince = &at, ptr(wrapUpSince)
			}
			failed := model.LoomCloseStepFailed
			row.CloseRequestedAt, row.CloseStep = nil, &failed
			if _, err := e.svc.Close(context.Background(), e.user(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{}); err != nil {
				t.Fatal(err)
			}
			if row.ClosePrompt != nil {
				t.Fatalf("ClosePrompt %q after a person's close, want nil", *row.ClosePrompt)
			}
			e.loom.raw[closeLoomID] = `{"id":7001}`
			e.setLoom("Ready", wrapUpSince)
			e.advance(t)
			texts := sentTexts(t, e)
			if len(texts) != 1 || !strings.Contains(texts[0], "Minors") {
				t.Errorf("sent %q, want only the wrap-up", texts)
			}
			if sent && row.ClosePromptSentAt == nil {
				t.Error("the earlier final-prompt send was cleared")
			}
		})
	}
}

func TestFinalPrompt_NewPromptOnOldSendIsSent(t *testing.T) {
	e := newASEnv(t)
	row := e.sessions.rows[e.start(t).ID]
	old := e.now.Add(-time.Hour)
	failed, key := model.LoomCloseStepFailed, "loom_chats_unreadable"
	row.CloseStep, row.CloseError = &failed, &key
	row.ClosePromptSentAt, row.ClosePromptSince = &old, ptr(wrapUpSince)
	e.loom.states[closeLoomID] = loom.SessionState{Status: "Ready", Since: wrapUpSince}
	e.loom.raw[closeLoomID] = `{"id":7001}`

	p := "A new prompt."
	if err := e.sessions.RequestClose(context.Background(), row.ID, e.user(model.ProjectRoleMember).UserID, e.now, &p, false); err != nil {
		t.Fatal(err)
	}
	if row.ClosePromptSentAt != nil || row.ClosePromptSince != nil {
		t.Fatalf("sent fields not cleared: %v %v", row.ClosePromptSentAt, row.ClosePromptSince)
	}
	e.advance(t)
	if texts := sentTexts(t, e); len(texts) != 1 || texts[0] != p {
		t.Errorf("sent %q, want the new prompt", texts)
	}
}

func TestFinalPrompt_AfterEarlierWrapUpNoSecond(t *testing.T) {
	e := newASEnv(t)
	t0 := e.now
	e.store.putErr = func(string) error { return errors.New("down") }
	row := e.finalPromptRow(t, "Ready", wrapUpSince, finalPromptText)
	earlier := t0.Add(-time.Hour)
	row.CloseWrapUpSentAt = &earlier

	e.advance(t)
	if texts := sentTexts(t, e); len(texts) != 1 || texts[0] != finalPromptText || e.movedOn() {
		t.Fatalf("sent %q steps %v, want the final prompt", texts, e.sessions.steps)
	}
	e.now = t0.Add(10 * time.Second)
	e.setLoom("Ready", "2026-11-30T12:00:05Z")
	e.advance(t)
	if !e.movedOn() || len(e.loom.sent) != 1 || e.sessions.wrapUpSentCalls != 0 {
		t.Errorf("steps %v sent %d wrap-up calls %d, want moved on with 1 text", e.sessions.steps, len(e.loom.sent), e.sessions.wrapUpSentCalls)
	}
}

func TestFinalPrompt_BlankSinceWaits(t *testing.T) {
	e := newASEnv(t)
	row := e.finalPromptRow(t, "Ready", "", finalPromptText)
	e.advance(t)
	if len(e.loom.sent) != 1 || row.ClosePromptSince != nil {
		t.Fatalf("sent %d since %v, want one send with no since", len(e.loom.sent), row.ClosePromptSince)
	}
	e.setLoom("Ready", "")
	e.advance(t)
	if len(e.loom.sent) != 1 || e.movedOn() {
		t.Fatalf("blank since: sent %d steps %v, want to wait", len(e.loom.sent), e.sessions.steps)
	}
	e.setLoom("Ready", "2026-11-30T12:00:05Z")
	e.advance(t)
	if texts := sentTexts(t, e); len(texts) != 2 || !strings.Contains(texts[1], "Minors") {
		t.Errorf("sent %q, want the wrap-up second", texts)
	}
}
