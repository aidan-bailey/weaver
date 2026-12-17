package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const wrapUpSince = "2026-11-30T11:00:00Z" // loom's `since` before the wrap-up message

// wrapUpRow is a closing row at wrapping_up with loom reporting status and since.
func (e *asEnv) wrapUpRow(t *testing.T, status, since string) *model.LoomSession {
	t.Helper()
	row := e.closingRow(t, model.LoomCloseStepWrappingUp)
	e.setLoom(status, since)
	return row
}

func (e *asEnv) setLoom(status, since string) {
	e.loom.states[closeLoomID] = loom.SessionState{Status: status, Since: since}
}

// movedOn reports whether the wrap-up handed the close to pausing at some point.
func (e *asEnv) movedOn() bool {
	for _, step := range e.sessions.steps {
		if step == model.LoomCloseStepPausing {
			return true
		}
	}
	return false
}

func sentTexts(t *testing.T, e *asEnv) []string {
	t.Helper()
	var out []string
	for _, raw := range e.loom.sent {
		var body struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatalf("sent body %q: %v", raw, err)
		}
		out = append(out, body.Text)
	}
	return out
}

func TestAgentWrapUp_HappyPath(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row := e.sessions.rows[e.start(t).ID]
	if _, err := e.svc.Close(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{}); err != nil {
		t.Fatal(err)
	}
	if strVal(row.CloseStep) != "wrapping_up" {
		t.Fatalf("Close starts at %s, want wrapping_up", strVal(row.CloseStep))
	}
	e.loom.raw[closeLoomID] = `{"id":7001}`
	e.setLoom("Ready", wrapUpSince)

	e.advance(t)

	texts := sentTexts(t, e)
	if len(texts) != 1 {
		t.Fatalf("%d messages sent, want 1", len(texts))
	}
	for _, want := range []string{"PROJ-23", "Minors", e.milestones.milestone.ID.String()} {
		if !strings.Contains(texts[0], want) {
			t.Errorf("message lacks %q:\n%s", want, texts[0])
		}
	}
	wantCall := e.project.ID.String() + "|Minors|Small follow-ups deferred from agent sessions."
	if len(e.milestones.calls) != 1 || e.milestones.calls[0] != wantCall {
		t.Errorf("EnsureNamed calls %v, want [%s]", e.milestones.calls, wantCall)
	}
	if row.CloseWrapUpSentAt == nil || !row.CloseWrapUpSentAt.Equal(e.now) || strVal(row.CloseWrapUpSince) != wrapUpSince {
		t.Errorf("stored sent_at %v since %s", row.CloseWrapUpSentAt, strVal(row.CloseWrapUpSince))
	}
	if strVal(row.CloseStep) != "wrapping_up" || e.movedOn() {
		t.Fatalf("step %s after the send, want wrapping_up (steps %v)", strVal(row.CloseStep), e.sessions.steps)
	}

	// The turn ends: loom reports Ready with a since after the send.
	e.now = e.now.Add(10 * time.Second)
	e.loom.sessions = []loom.SessionState{{Status: "Ready", Since: "2026-11-30T12:00:05Z"}, {Status: "Paused"}}
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3

	e.advance(t)

	if len(e.loom.sent) != 1 {
		t.Errorf("%d messages sent, want still 1", len(e.loom.sent))
	}
	if row.EndedAt == nil || strVal(row.CloseStep) != "closed" || row.CloseError != nil {
		t.Errorf("row: ended %v step %s error %s", row.EndedAt, strVal(row.CloseStep), strVal(row.CloseError))
	}
}

func TestAgentWrapUp_BusyAtCloseWaitsThenSends(t *testing.T) {
	for _, status := range []string{"Running", "Loading"} {
		t.Run(status, func(t *testing.T) {
			e := newASEnv(t)
			row := e.wrapUpRow(t, status, wrapUpSince)
			e.advance(t)
			if len(e.loom.sent) != 0 || strVal(row.CloseStep) != "wrapping_up" || e.movedOn() {
				t.Fatalf("busy: sent %d step %s steps %v", len(e.loom.sent), strVal(row.CloseStep), e.sessions.steps)
			}
			e.setLoom("Ready", "2026-11-30T12:00:03Z")
			e.advance(t)
			if len(e.loom.sent) != 1 || strVal(row.CloseStep) != "wrapping_up" || e.movedOn() {
				t.Errorf("ready: sent %d step %s steps %v, want one send and no move", len(e.loom.sent), strVal(row.CloseStep), e.sessions.steps)
			}
			if row.CloseWrapUpSentAt == nil {
				t.Error("the send was not recorded")
			}
		})
	}
}

func TestAgentWrapUp_PromptingBeforeSendMovesOn(t *testing.T) {
	e := newASEnv(t)
	e.store.putErr = func(string) error { return errors.New("down") } // stop the close after pausing
	e.wrapUpRow(t, "Prompting", wrapUpSince)
	e.advance(t)
	if !e.movedOn() || len(e.loom.sent) != 0 {
		t.Errorf("steps %v sent %d, want moved on with nothing sent", e.sessions.steps, len(e.loom.sent))
	}
}

func TestAgentWrapUp_TooLateToSendMovesOn(t *testing.T) {
	t.Run("at the minimum window", func(t *testing.T) {
		e := newASEnv(t)
		e.store.putErr = func(string) error { return errors.New("down") }
		e.wrapUpRow(t, "Ready", wrapUpSince)
		e.now = e.now.Add(agentWrapUpTimeout - agentWrapUpMinWindow)
		e.advance(t)
		if !e.movedOn() || len(e.loom.sent) != 0 {
			t.Errorf("steps %v sent %d, want moved on with nothing sent", e.sessions.steps, len(e.loom.sent))
		}
	})
	t.Run("a second before it", func(t *testing.T) {
		e := newASEnv(t)
		row := e.wrapUpRow(t, "Ready", wrapUpSince)
		e.now = e.now.Add(agentWrapUpTimeout - agentWrapUpMinWindow - time.Second)
		e.advance(t)
		if len(e.loom.sent) != 1 || e.movedOn() || strVal(row.CloseStep) != "wrapping_up" {
			t.Errorf("sent %d step %s steps %v, want one send and no move", len(e.loom.sent), strVal(row.CloseStep), e.sessions.steps)
		}
	})
}

func TestAgentWrapUp_WaitsWhileTheTurnRuns(t *testing.T) {
	for _, status := range []string{"Running", "Prompting", "Loading"} {
		t.Run(status, func(t *testing.T) {
			e := newASEnv(t)
			row := e.wrapUpRow(t, "Ready", wrapUpSince)
			e.advance(t)
			errKey := "loom_unreachable"
			row.CloseError = &errKey // an earlier run's error is forgotten by a run that only waits
			e.setLoom(status, "2026-11-30T12:00:03Z")
			e.advance(t)
			if len(e.loom.sent) != 1 || strVal(row.CloseStep) != "wrapping_up" || row.CloseError != nil || e.movedOn() {
				t.Errorf("sent %d step %s error %s steps %v", len(e.loom.sent), strVal(row.CloseStep), strVal(row.CloseError), e.sessions.steps)
			}
		})
	}
}

func TestAgentWrapUp_NotFinishedSameSecondOrOld(t *testing.T) {
	e := newASEnv(t)
	e.now = time.Date(2026, 11, 30, 12, 0, 0, 700_000_000, time.UTC)
	row := e.wrapUpRow(t, "Ready", wrapUpSince)
	e.advance(t) // sends at 12:00:00.700
	if len(e.loom.sent) != 1 {
		t.Fatalf("%d messages sent, want 1", len(e.loom.sent))
	}

	for name, since := range map[string]string{
		"the send's own second":     "2026-11-30T12:00:00Z",
		"the pre-send since":        wrapUpSince,
		"a time before the send":    "2026-11-30T11:30:00Z",
		"a time that is not a time": "yesterday",
	} {
		e.setLoom("Ready", since)
		e.advance(t)
		if strVal(row.CloseStep) != "wrapping_up" || e.movedOn() {
			t.Errorf("%s: moved on (step %s)", name, strVal(row.CloseStep))
		}
	}
	if len(e.loom.sent) != 1 {
		t.Errorf("%d messages sent, want still 1", len(e.loom.sent))
	}

	e.setLoom("Ready", "2026-11-30T12:00:01Z")
	e.advance(t)
	if !e.movedOn() {
		t.Errorf("a since in the next second must finish the wrap-up (steps %v)", e.sessions.steps)
	}
}

func TestAgentWrapUp_BlankSinceNotFinished(t *testing.T) {
	e := newASEnv(t)
	row := e.wrapUpRow(t, "Ready", wrapUpSince)
	e.advance(t)
	e.setLoom("Ready", "")
	e.advance(t)
	if strVal(row.CloseStep) != "wrapping_up" || e.movedOn() || len(e.loom.sent) != 1 {
		t.Errorf("step %s steps %v sent %d", strVal(row.CloseStep), e.sessions.steps, len(e.loom.sent))
	}
}

func TestAgentWrapUp_PausedSkips(t *testing.T) {
	t.Run("before any send", func(t *testing.T) {
		e := newASEnv(t)
		e.store.putErr = func(string) error { return errors.New("down") } // stop the close after pausing
		e.wrapUpRow(t, "Paused", wrapUpSince)
		e.advance(t)
		if !e.movedOn() || len(e.loom.sent) != 0 {
			t.Errorf("steps %v sent %d", e.sessions.steps, len(e.loom.sent))
		}
	})
	t.Run("after a send", func(t *testing.T) {
		e := newASEnv(t)
		e.store.putErr = func(string) error { return errors.New("down") }
		e.wrapUpRow(t, "Ready", wrapUpSince)
		e.advance(t)
		if len(e.loom.sent) != 1 || e.movedOn() {
			t.Fatalf("sent %d steps %v", len(e.loom.sent), e.sessions.steps)
		}
		e.setLoom("Recoverable", wrapUpSince)
		e.advance(t)
		if !e.movedOn() || len(e.loom.sent) != 1 {
			t.Errorf("steps %v sent %d", e.sessions.steps, len(e.loom.sent))
		}
	})
	t.Run("an unknown status", func(t *testing.T) {
		e := newASEnv(t)
		e.wrapUpRow(t, "Archived", wrapUpSince)
		e.advance(t)
		if !e.movedOn() || len(e.loom.sent) != 0 {
			t.Errorf("steps %v sent %d", e.sessions.steps, len(e.loom.sent))
		}
	})
}

func TestAgentWrapUp_TimeoutMovesOn(t *testing.T) {
	t.Run("before any send", func(t *testing.T) {
		e := newASEnv(t)
		e.wrapUpRow(t, "Running", wrapUpSince)
		e.now = e.now.Add(agentWrapUpTimeout - time.Second)
		e.advance(t)
		if e.movedOn() {
			t.Fatal("moved on one second before the timeout")
		}
		e.now = e.now.Add(time.Second)
		e.setLoom("Ready", wrapUpSince)
		e.advance(t)
		if !e.movedOn() || len(e.loom.sent) != 0 {
			t.Errorf("at the timeout: steps %v sent %d", e.sessions.steps, len(e.loom.sent))
		}
	})
	t.Run("after a send", func(t *testing.T) {
		e := newASEnv(t)
		e.wrapUpRow(t, "Ready", wrapUpSince)
		e.advance(t)
		if len(e.loom.sent) != 1 || e.movedOn() {
			t.Fatalf("sent %d steps %v", len(e.loom.sent), e.sessions.steps)
		}
		e.now = e.now.Add(agentWrapUpTimeout)
		e.setLoom("Running", wrapUpSince)
		e.advance(t)
		if !e.movedOn() {
			t.Errorf("steps %v", e.sessions.steps)
		}
	})
}

func TestAgentWrapUp_SkipFlagMovesOn(t *testing.T) {
	e := newASEnv(t)
	row := e.wrapUpRow(t, "Ready", wrapUpSince)
	row.CloseSkipWrapUp = true
	e.advance(t)
	if !e.movedOn() || len(e.loom.sent) != 0 {
		t.Errorf("steps %v sent %d", e.sessions.steps, len(e.loom.sent))
	}
}

func TestAgentWrapUp_RetryNeverResends(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	row := e.sessions.rows[e.start(t).ID]
	sent := e.now
	failed, key := model.LoomCloseStepFailed, "loom_chats_unreadable"
	row.CloseWrapUpSentAt, row.CloseStep, row.CloseError = &sent, &failed, &key
	e.now = e.now.Add(time.Hour)
	if _, err := e.svc.Close(ctx, e.user(model.ProjectRoleMember), "PROJ", 23, AgentCloseOptions{}); err != nil {
		t.Fatal(err)
	}
	if row.CloseWrapUpSentAt == nil || !row.CloseWrapUpSentAt.Equal(sent) {
		t.Fatalf("Close must keep the earlier send, got %v", row.CloseWrapUpSentAt)
	}
	e.loom.raw[closeLoomID] = `{"id":7001}`
	// Ready, with a since from before the earlier send: the turn is not
	// finished, so only the earlier close's send can be why this moves on.
	e.setLoom("Ready", "2026-11-30T11:00:00Z")

	e.advance(t)

	if len(e.loom.sent) != 0 || !e.movedOn() {
		t.Errorf("sent %d steps %v, want no send and a move to pausing", len(e.loom.sent), e.sessions.steps)
	}
}

func TestAgentWrapUp_SendErrors(t *testing.T) {
	t.Run("rejected stays and tries again", func(t *testing.T) {
		e := newASEnv(t)
		row := e.wrapUpRow(t, "Ready", wrapUpSince)
		e.loom.sendErr = rejected(409)
		e.advance(t)
		if strVal(row.CloseStep) != "wrapping_up" || row.CloseWrapUpSentAt != nil || row.CloseError != nil || e.movedOn() {
			t.Errorf("step %s sent_at %v error %s", strVal(row.CloseStep), row.CloseWrapUpSentAt, strVal(row.CloseError))
		}
		e.loom.sendErr = nil
		e.advance(t)
		if row.CloseWrapUpSentAt == nil || len(e.loom.sent) != 2 {
			t.Errorf("the next run must send: sent %d, sent_at %v", len(e.loom.sent), row.CloseWrapUpSentAt)
		}
	})
	t.Run("gone ends the row", func(t *testing.T) {
		e := newASEnv(t)
		row := e.wrapUpRow(t, "Ready", wrapUpSince)
		e.loom.sendErr = loom.ErrNotFound
		e.advance(t)
		if row.EndedAt == nil || strVal(row.CloseStep) != "failed" || strVal(row.CloseError) != "agent_session_gone" || row.CloseWrapUpSentAt != nil {
			t.Errorf("ended %v step %s error %s", row.EndedAt, strVal(row.CloseStep), strVal(row.CloseError))
		}
	})
	t.Run("unreachable records the error", func(t *testing.T) {
		e := newASEnv(t)
		row := e.wrapUpRow(t, "Ready", wrapUpSince)
		e.loom.sendErr = loom.ErrUnreachable
		e.advance(t)
		if strVal(row.CloseStep) != "wrapping_up" || strVal(row.CloseError) != "loom_unreachable" || row.CloseWrapUpSentAt != nil {
			t.Errorf("step %s error %s sent_at %v", strVal(row.CloseStep), strVal(row.CloseError), row.CloseWrapUpSentAt)
		}
	})
}

func TestAgentWrapUp_SentStoreFailureStays(t *testing.T) {
	e := newASEnv(t)
	row := e.wrapUpRow(t, "Ready", wrapUpSince)
	e.sessions.setWrapUpSentErr = errors.New("db down")
	e.advance(t)
	e.advance(t)
	if len(e.loom.sent) != 2 || strVal(row.CloseStep) != "wrapping_up" || row.CloseWrapUpSentAt != nil || e.movedOn() {
		t.Fatalf("sent %d step %s sent_at %v: an unrecorded send must be retried", len(e.loom.sent), strVal(row.CloseStep), row.CloseWrapUpSentAt)
	}
	e.sessions.setWrapUpSentErr = nil
	e.advance(t)
	if len(e.loom.sent) != 3 || row.CloseWrapUpSentAt == nil {
		t.Errorf("sent %d sent_at %v", len(e.loom.sent), row.CloseWrapUpSentAt)
	}
}

func TestAgentWrapUp_MilestoneFailureStays(t *testing.T) {
	e := newASEnv(t)
	row := e.wrapUpRow(t, "Ready", wrapUpSince)
	e.milestones.err = errors.New("db down")
	e.advance(t)
	if len(e.loom.sent) != 0 || strVal(row.CloseStep) != "wrapping_up" || strVal(row.CloseError) != "close_wrap_up_failed" {
		t.Errorf("sent %d step %s error %s", len(e.loom.sent), strVal(row.CloseStep), strVal(row.CloseError))
	}
	e.milestones.err = nil
	e.advance(t)
	if len(e.loom.sent) != 1 || row.CloseError != nil {
		t.Errorf("after the lookup recovers: sent %d error %s", len(e.loom.sent), strVal(row.CloseError))
	}
}

// A work item or project that is gone cannot come back, so the close moves on.
func TestAgentWrapUp_GoneItemOrProjectMovesOn(t *testing.T) {
	cases := map[string]func(e *asEnv){
		"the work item is gone": func(e *asEnv) { e.item.ID = uuid.New() },
		"the project is gone":   func(e *asEnv) { e.item.ProjectID = uuid.New() },
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			e.wrapUpRow(t, "Ready", wrapUpSince)
			breakIt(e)
			e.advance(t)
			if len(e.loom.sent) != 0 || !e.movedOn() || len(e.milestones.calls) != 0 {
				t.Errorf("sent %d steps %v milestone calls %v", len(e.loom.sent), e.sessions.steps, e.milestones.calls)
			}
		})
	}
}

type wrapUpItemsFail struct{ err error }

func (f wrapUpItemsFail) GetByID(context.Context, uuid.UUID) (*model.WorkItem, error) {
	return nil, f.err
}

type wrapUpProjectsFail struct{ err error }

func (f wrapUpProjectsFail) GetByID(context.Context, uuid.UUID) (*model.Project, error) {
	return nil, f.err
}

// Any other lookup failure is transient: the step stays with the error shown.
func TestAgentWrapUp_LookupFailuresStay(t *testing.T) {
	down := errors.New("db down")
	cases := map[string]func(d *AgentSessionDeps){
		"the work item lookup fails": func(d *AgentSessionDeps) { d.WrapUpItems = wrapUpItemsFail{down} },
		"the project lookup fails":   func(d *AgentSessionDeps) { d.WrapUpProjects = wrapUpProjectsFail{down} },
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			d := e.deps(e.loom)
			breakIt(&d)
			svc := NewAgentSessionService(d)
			row := e.wrapUpRow(t, "Ready", wrapUpSince)
			if err := svc.AdvanceCloses(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(e.loom.sent) != 0 || strVal(row.CloseStep) != "wrapping_up" || strVal(row.CloseError) != "close_wrap_up_failed" || e.movedOn() {
				t.Errorf("sent %d step %s error %s steps %v", len(e.loom.sent), strVal(row.CloseStep), strVal(row.CloseError), e.sessions.steps)
			}
		})
	}
}

func TestAgentWrapUp_MissingDepsMovesOn(t *testing.T) {
	cases := map[string]func(d *AgentSessionDeps){
		"milestones": func(d *AgentSessionDeps) { d.Milestones = nil },
		"items":      func(d *AgentSessionDeps) { d.WrapUpItems = nil },
		"projects":   func(d *AgentSessionDeps) { d.WrapUpProjects = nil },
	}
	for name, drop := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			d := e.deps(e.loom)
			drop(&d)
			svc := NewAgentSessionService(d)
			e.wrapUpRow(t, "Ready", wrapUpSince)
			if err := svc.AdvanceCloses(context.Background()); err != nil {
				t.Fatal(err)
			}
			if !e.movedOn() || len(e.loom.sent) != 0 {
				t.Errorf("steps %v sent %d", e.sessions.steps, len(e.loom.sent))
			}
		})
	}
}

// A closing row with no step stored starts at pausing, not at the wrap-up.
func TestAgentWrapUp_RowWithoutAStepStartsAtPausing(t *testing.T) {
	e := newASEnv(t)
	e.store.putErr = func(string) error { return errors.New("down") }
	row := e.closingRow(t, model.LoomCloseStepPausing)
	row.CloseStep = nil
	e.advance(t)
	if len(e.loom.sent) != 0 || len(e.sessions.steps) == 0 || e.sessions.steps[0] != model.LoomCloseStepWaitingJobs {
		t.Errorf("sent %d steps %v, want the close to start at pausing", len(e.loom.sent), e.sessions.steps)
	}
}

func TestTurnEnded(t *testing.T) {
	sentAt := time.Date(2026, 11, 30, 12, 0, 0, 700_000_000, time.UTC)
	prev := "2026-11-30T11:00:00Z"
	cases := []struct {
		name string
		st   loom.SessionState
		prev *string
		want bool
	}{
		{"ready, a later second", loom.SessionState{Status: "Ready", Since: "2026-11-30T12:00:01Z"}, &prev, true},
		{"ready, a later second, nothing stored", loom.SessionState{Status: "Ready", Since: "2026-11-30T12:00:01Z"}, nil, true},
		{"ready, with fractional seconds", loom.SessionState{Status: "Ready", Since: "2026-11-30T12:00:01.250Z"}, &prev, true},
		{"ready, later in the send's second", loom.SessionState{Status: "Ready", Since: "2026-11-30T12:00:00.500Z"}, &prev, true},
		{"ready, in another zone", loom.SessionState{Status: "Ready", Since: "2026-11-30T14:00:01+02:00"}, &prev, true},
		{"ready, the send's second", loom.SessionState{Status: "Ready", Since: "2026-11-30T12:00:00Z"}, &prev, false},
		{"ready, before the send", loom.SessionState{Status: "Ready", Since: "2026-11-30T11:59:59Z"}, &prev, false},
		{"ready, equal to the stored since", loom.SessionState{Status: "Ready", Since: "2026-11-30T12:00:01Z"}, ptr("2026-11-30T12:00:01Z"), false},
		{"ready, blank since", loom.SessionState{Status: "Ready"}, &prev, false},
		{"ready, unparseable since", loom.SessionState{Status: "Ready", Since: "later"}, nil, false},
		{"running, a later second", loom.SessionState{Status: "Running", Since: "2026-11-30T12:00:01Z"}, &prev, false},
		{"paused, a later second", loom.SessionState{Status: "Paused", Since: "2026-11-30T12:00:01Z"}, &prev, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := turnEnded(c.st, sentAt, c.prev); got != c.want {
				t.Errorf("turnEnded = %v, want %v", got, c.want)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }
