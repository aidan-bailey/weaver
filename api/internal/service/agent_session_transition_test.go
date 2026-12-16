package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	startPrompt = "Review the open PR."
	endPrompt   = "Summarise what you did."
)

// apply runs one transition action as a fresh assignee-mover.
func (e *asEnv) apply(t *testing.T, actionType, policy, prompt string) (*SessionDispatch, error, *model.AuthInfo) {
	t.Helper()
	mover := e.starter(model.ProjectRoleMember)
	d, err := e.svc.ApplyTransitionAction(context.Background(), mover, "PROJ", 23,
		model.TransitionAction{ActionType: actionType, SessionPolicy: policy}, prompt, testMove)
	return d, err, mover
}

// testMove is the move asEnv.apply and the other direct calls run actions for.
var testMove = ActionMove{
	WorkflowID: uuid.MustParse("5a0c3b52-6f4e-4c5a-9a53-0f3c1f2d7e11"),
	From:       "triage", To: "design", FromName: "Triage", ToName: "Design", ActionNumber: 2,
}

// seed puts the item's session in state and returns its stored row (nil for
// "none"). Afterwards the fakes' call records are zeroed for delta checks.
func (e *asEnv) seed(t *testing.T, state string) *model.LoomSession {
	t.Helper()
	var row *model.LoomSession
	switch state {
	case "none":
	case "ended":
		row = e.sessions.rows[e.start(t).ID]
		at := e.now
		row.EndedAt = &at
	case "closing":
		row = e.closingRow(t, model.LoomCloseStepWrappingUp)
	case "no-loom-id":
		row = &model.LoomSession{ID: uuid.New(), WorkItemID: e.item.ID, LoomWorkspace: "weaver",
			Status: model.LoomSessionStarting, CreatedAt: e.now}
		e.sessions.rows[row.ID] = row
	default: // a status loom reports
		row = e.sessions.rows[e.start(t).ID]
		e.setLoom(state, wrapUpSince)
	}
	return row
}

// winner stages another request's session row, inserted just before this
// request's insert, with loomID as its loom session.
func (e *asEnv) winner(loomID *int64) *model.LoomSession {
	w := &model.LoomSession{ID: uuid.New(), WorkItemID: e.item.ID, LoomWorkspace: "weaver",
		Status: model.LoomSessionStarting, LoomSessionID: loomID, CreatedAt: e.now}
	e.sessions.beforeCreate = func() { e.sessions.rows[w.ID] = w }
	return w
}

func loomID(n int64) *int64 { return &n }

type transitionCell struct {
	state   string
	outcome string // "" for an error
	key     string
	creates int
	reads   int
	sends   int
}

func policyCells(action, policy string) []transitionCell {
	// A start on a closing session queues; a prompt on one is refused.
	closing := transitionCell{"closing", "", "agent_session_closing", 0, 0, 0}
	// A start can wait for a session that cannot take a prompt yet; a prompt
	// fails on one.
	noLoomID := transitionCell{"no-loom-id", "", "agent_session_starting", 0, 0, 0}
	loading := transitionCell{"Loading", "", "agent_session_starting", 0, 1, 0}
	paused := transitionCell{"Paused", "", "agent_session_paused", 0, 1, 0}
	recoverable := transitionCell{"Recoverable", "", "agent_session_paused", 0, 1, 0}
	if action == model.TransitionActionStartSession {
		closing = transitionCell{"closing", DispatchQueued, "", 0, 0, 0}
		noLoomID = transitionCell{"no-loom-id", DispatchQueued, "", 0, 0, 0}
		loading = transitionCell{"Loading", DispatchQueued, "", 0, 1, 0}
		paused = transitionCell{"Paused", DispatchQueued, "", 0, 1, 0}
		recoverable = transitionCell{"Recoverable", DispatchQueued, "", 0, 1, 0}
	}
	reuseOrNew := []transitionCell{
		{"none", DispatchStarted, "", 1, 0, 0}, {"ended", DispatchStarted, "", 1, 0, 0},
		{"Ready", DispatchPrompted, "", 0, 1, 1}, {"Running", DispatchPrompted, "", 0, 1, 1}, {"Prompting", DispatchPrompted, "", 0, 1, 1},
		closing, noLoomID, loading, paused, recoverable,
	}
	switch {
	case action == model.TransitionActionEndSession:
		cells := []transitionCell{
			{"none", DispatchNoop, "", 0, 0, 0}, {"ended", DispatchNoop, "", 0, 0, 0}, {"closing", DispatchNoop, "", 0, 0, 0},
			{"no-loom-id", DispatchCloseRequested, "", 0, 0, 0},
		}
		for _, s := range []string{"Ready", "Running", "Prompting", "Loading", "Paused", "Recoverable"} {
			cells = append(cells, transitionCell{s, DispatchCloseRequested, "", 0, 0, 0})
		}
		return cells
	case policy == model.SessionPolicyNew:
		cells := []transitionCell{
			{"none", DispatchStarted, "", 1, 0, 0}, {"ended", DispatchStarted, "", 1, 0, 0},
			closing,
		}
		for _, s := range []string{"Ready", "Running", "Prompting", "no-loom-id", "Loading", "Paused", "Recoverable"} {
			cells = append(cells, transitionCell{s, "", "transition_action_session_active", 0, 0, 0})
		}
		return cells
	case policy == model.SessionPolicyReuse:
		cells := []transitionCell{
			{"none", "", "transition_action_no_session", 0, 0, 0}, {"ended", "", "transition_action_no_session", 0, 0, 0},
		}
		return append(cells, reuseOrNew[2:]...)
	}
	return reuseOrNew
}

func TestApplyTransitionAction_PolicyTable(t *testing.T) {
	combos := []struct{ action, policy string }{
		{model.TransitionActionStartSession, model.SessionPolicyReuseOrNew},
		{model.TransitionActionStartSession, model.SessionPolicyNew},
		{model.TransitionActionPromptSession, model.SessionPolicyReuse},
		{model.TransitionActionPromptSession, model.SessionPolicyReuseOrNew},
		{model.TransitionActionEndSession, model.SessionPolicyEnd},
	}
	for _, c := range combos {
		prompt := startPrompt
		if c.action == model.TransitionActionEndSession {
			prompt = endPrompt
		}
		for _, cell := range policyCells(c.action, c.policy) {
			t.Run(c.action+"/"+c.policy+"/"+cell.state, func(t *testing.T) {
				e := newASEnv(t)
				seeded := e.seed(t, cell.state)
				rows := len(e.sessions.rows)
				created, reads, sent := len(e.loom.created), e.loom.sessionCalls, len(e.loom.sent)
				closes := e.sessions.requestCloseCalls

				d, err, mover := e.apply(t, c.action, c.policy, prompt)

				if got := len(e.loom.created) - created; got != cell.creates {
					t.Errorf("loom creates = %d, want %d", got, cell.creates)
				}
				if got := e.loom.sessionCalls - reads; got != cell.reads {
					t.Errorf("loom session reads = %d, want %d", got, cell.reads)
				}
				if got := len(e.loom.sent) - sent; got != cell.sends {
					t.Errorf("loom sends = %d, want %d", got, cell.sends)
				}

				if cell.outcome == "" {
					if err == nil {
						t.Fatalf("want error %s, got dispatch %+v", cell.key, d)
					}
					if asKey(err) != cell.key || !errors.Is(err, model.ErrConflict) {
						t.Fatalf("err = %v (key %q), want a conflict with key %s", err, asKey(err), cell.key)
					}
					if len(e.sessions.rows) != rows {
						t.Errorf("rows = %d, want %d", len(e.sessions.rows), rows)
					}
					if seeded != nil && cell.state != "ended" && seeded.EndedAt != nil {
						t.Error("the seeded session was ended")
					}
					if e.sessions.requestCloseCalls != closes {
						t.Error("an error requested a close")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if d.Outcome != cell.outcome {
					t.Fatalf("outcome = %q, want %q", d.Outcome, cell.outcome)
				}
				switch cell.outcome {
				case DispatchStarted:
					if seeded != nil && d.RowID == seeded.ID {
						t.Error("started reports the seeded row")
					}
					if _, ok := e.sessions.rows[d.RowID]; !ok {
						t.Error("started row is not stored")
					}
					if d.SentAt == nil || !d.SentAt.Equal(e.now) {
						t.Errorf("SentAt = %v, want %v", d.SentAt, e.now)
					}
					if p := e.loom.created[len(e.loom.created)-1].Prompt; !strings.Contains(p, "## Task\n\n"+startPrompt) {
						t.Errorf("created prompt lacks the task:\n%s", p)
					}
					if a := e.loom.created[len(e.loom.created)-1].Account; a != "" {
						t.Errorf("a workflow start must leave the account to the workspace default, sent %q", a)
					}
				case DispatchPrompted:
					if d.RowID != seeded.ID {
						t.Error("prompted reports another row")
					}
					if d.SentAt == nil || !d.SentAt.Equal(e.now) {
						t.Errorf("SentAt = %v, want %v", d.SentAt, e.now)
					}
					if d.SinceBefore != wrapUpSince || d.StatusBefore != cell.state {
						t.Errorf("since/status before = %q/%q", d.SinceBefore, d.StatusBefore)
					}
					if got := e.loom.sent[len(e.loom.sent)-1]; got != `{"text":"`+startPrompt+`"}` {
						t.Errorf("sent %s", got)
					}
					if got := e.sessions.rows[seeded.ID].Status; got != cell.state {
						t.Errorf("stored status = %q, want %q", got, cell.state)
					}
				case DispatchCloseRequested:
					if d.RowID != seeded.ID {
						t.Error("close_requested reports another row")
					}
					r := e.sessions.rows[seeded.ID]
					if r.CloseRequestedAt == nil || !r.CloseRequestedAt.Equal(e.now) || r.CloseRequestedBy == nil || *r.CloseRequestedBy != mover.UserID {
						t.Errorf("close request %v by %v", r.CloseRequestedAt, r.CloseRequestedBy)
					}
					if r.ClosePrompt == nil || *r.ClosePrompt != endPrompt {
						t.Errorf("ClosePrompt = %v", r.ClosePrompt)
					}
					if !d.FinalPrompt {
						t.Error("FinalPrompt = false")
					}
				case DispatchQueued:
					if d.RowID != seeded.ID {
						t.Error("queued reports another row")
					}
					if q := e.queue.rows[e.item.ID]; q == nil || q.AfterSessionID == nil || *q.AfterSessionID != seeded.ID {
						t.Errorf("queued row %+v", q)
					}
					wantFor := model.AgentQueuedStartWaitClosed
					if cell.state != "closing" {
						wantFor = model.AgentQueuedStartWaitReady
					}
					if d.QueuedFor != wantFor || e.queue.rows[e.item.ID].WaitFor != wantFor {
						t.Errorf("QueuedFor = %q, WaitFor = %q, want %q", d.QueuedFor, e.queue.rows[e.item.ID].WaitFor, wantFor)
					}
				case DispatchNoop:
					want := uuid.Nil
					if cell.state == "closing" {
						want = seeded.ID
					}
					if d.RowID != want {
						t.Errorf("noop RowID = %v, want %v", d.RowID, want)
					}
					if e.sessions.requestCloseCalls != closes {
						t.Error("a noop requested a close")
					}
				}
				if cell.outcome != DispatchStarted && len(e.sessions.rows) != rows {
					t.Errorf("rows = %d, want %d", len(e.sessions.rows), rows)
				}
			})
		}
	}
}

func TestApplyTransitionAction_StartRaceThenPrompt(t *testing.T) {
	t.Run("the winner is prompted", func(t *testing.T) {
		e := newASEnv(t)
		w := e.winner(loomID(closeLoomID))
		e.setLoom("Ready", wrapUpSince)
		d, err, _ := e.apply(t, model.TransitionActionStartSession, model.SessionPolicyReuseOrNew, startPrompt)
		if err != nil {
			t.Fatal(err)
		}
		if d.Outcome != DispatchPrompted || d.RowID != w.ID {
			t.Fatalf("dispatch %+v, want prompted on the winner", d)
		}
		if e.sessions.createCalls != 1 || len(e.loom.sent) != 1 || len(e.loom.created) != 0 {
			t.Errorf("create attempts %d, sends %d, loom creates %d", e.sessions.createCalls, len(e.loom.sent), len(e.loom.created))
		}
	})
	t.Run("a winner without a loom id is still starting", func(t *testing.T) {
		e := newASEnv(t)
		e.winner(nil)
		_, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuseOrNew, startPrompt)
		if asKey(err) != "agent_session_starting" {
			t.Fatalf("err = %v", err)
		}
		if e.sessions.createCalls != 1 || len(e.loom.sent) != 0 || len(e.queue.rows) != 0 {
			t.Errorf("create attempts %d, sends %d, queued %d", e.sessions.createCalls, len(e.loom.sent), len(e.queue.rows))
		}
	})
	t.Run("a start waits for a winner without a loom id", func(t *testing.T) {
		e := newASEnv(t)
		w := e.winner(nil)
		d, err, _ := e.apply(t, model.TransitionActionStartSession, model.SessionPolicyReuseOrNew, startPrompt)
		if err != nil || d.Outcome != DispatchQueued || d.QueuedFor != "ready" || d.RowID != w.ID {
			t.Fatalf("dispatch %+v, err %v, want queued for ready on the winner", d, err)
		}
		if e.sessions.createCalls != 1 || len(e.loom.sent) != 0 {
			t.Errorf("create attempts %d, sends %d", e.sessions.createCalls, len(e.loom.sent))
		}
	})
	t.Run("a winner deleted before the re-read is still starting", func(t *testing.T) {
		e := newASEnv(t)
		e.sessions.beforeCreate = func() { e.sessions.createErr = model.ErrConflict }
		_, err, _ := e.apply(t, model.TransitionActionStartSession, model.SessionPolicyReuseOrNew, startPrompt)
		e.sessions.createErr = nil // the conflict was for that one call
		if asKey(err) != "agent_session_starting" {
			t.Fatalf("err = %v", err)
		}
		if e.sessions.createCalls != 1 {
			t.Errorf("create attempts = %d", e.sessions.createCalls)
		}
	})
}

func TestApplyTransitionAction_NewLostRace(t *testing.T) {
	e := newASEnv(t)
	e.winner(loomID(closeLoomID))
	_, err, _ := e.apply(t, model.TransitionActionStartSession, model.SessionPolicyNew, startPrompt)
	if asKey(err) != "transition_action_session_active" || !errors.Is(err, model.ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	if e.sessions.createCalls != 1 || e.loom.sessionCalls != 0 || len(e.loom.created) != 0 {
		t.Errorf("create attempts %d, loom reads %d, loom creates %d", e.sessions.createCalls, e.loom.sessionCalls, len(e.loom.created))
	}
}

func TestApplyTransitionAction_RaceThenGoneNoSecondStart(t *testing.T) {
	e := newASEnv(t)
	w := e.winner(loomID(closeLoomID))
	e.loom.sessionErr[closeLoomID] = loom.ErrNotFound
	_, err, _ := e.apply(t, model.TransitionActionStartSession, model.SessionPolicyReuseOrNew, startPrompt)
	if asKey(err) != "agent_session_gone" {
		t.Fatalf("err = %v", err)
	}
	if e.sessions.createCalls != 1 || len(e.loom.created) != 0 {
		t.Errorf("create attempts %d, loom creates %d", e.sessions.createCalls, len(e.loom.created))
	}
	if w.EndedAt == nil {
		t.Error("the gone winner was not ended")
	}
}

func TestApplyTransitionAction_GoneStartsOnce(t *testing.T) {
	cases := map[string]func(e *asEnv){
		"session read 404": func(e *asEnv) { e.loom.sessionErr[closeLoomID] = loom.ErrNotFound },
		"send 404":         func(e *asEnv) { e.loom.sendErr = loom.ErrNotFound },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			old := e.seed(t, "Ready")
			setup(e)
			creates, loomCreates := e.sessions.createCalls, len(e.loom.created)
			d, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuseOrNew, startPrompt)
			if err != nil {
				t.Fatal(err)
			}
			if d.Outcome != DispatchStarted || d.RowID == old.ID {
				t.Fatalf("dispatch %+v, want started on a new row", d)
			}
			if old.EndedAt == nil {
				t.Error("the old row was not ended")
			}
			if e.sessions.createCalls-creates != 1 || len(e.loom.created)-loomCreates != 1 {
				t.Errorf("create attempts %d, loom creates %d", e.sessions.createCalls-creates, len(e.loom.created)-loomCreates)
			}
		})
	}
}

func TestApplyTransitionAction_GoneThenRaceNoSecondFallback(t *testing.T) {
	e := newASEnv(t)
	old := e.seed(t, "Ready")
	e.loom.sessionErr[closeLoomID] = loom.ErrNotFound
	creates := e.sessions.createCalls
	e.winner(loomID(7002))
	_, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuseOrNew, startPrompt)
	if asKey(err) != "agent_session_active" {
		t.Fatalf("err = %v", err)
	}
	if e.sessions.createCalls-creates != 1 || len(e.loom.sent) != 0 {
		t.Errorf("create attempts %d, sends %d", e.sessions.createCalls-creates, len(e.loom.sent))
	}
	if old.EndedAt == nil {
		t.Error("the old row was not ended")
	}
}

func TestApplyTransitionAction_ReuseGone(t *testing.T) {
	cases := map[string]func(e *asEnv){
		"session read 404": func(e *asEnv) { e.loom.sessionErr[closeLoomID] = loom.ErrNotFound },
		"send 404":         func(e *asEnv) { e.loom.sendErr = loom.ErrNotFound },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			old := e.seed(t, "Ready")
			setup(e)
			creates := len(e.loom.created)
			_, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuse, startPrompt)
			if asKey(err) != "agent_session_gone" {
				t.Fatalf("err = %v", err)
			}
			if old.EndedAt == nil {
				t.Error("the old row was not ended")
			}
			if len(e.loom.created) != creates {
				t.Error("a start was attempted")
			}
		})
	}
}

func TestApplyTransitionAction_LoomErrors(t *testing.T) {
	t.Run("loom rejects the send", func(t *testing.T) {
		e := newASEnv(t)
		row := e.seed(t, "Ready")
		e.loom.sendErr = rejected(409)
		_, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuse, startPrompt)
		if asKey(err) != "loom_rejected" || !errors.Is(err, model.ErrConflict) {
			t.Fatalf("err = %v", err)
		}
		if row.EndedAt != nil {
			t.Error("the row was ended")
		}
	})
	t.Run("loom is unreachable", func(t *testing.T) {
		e := newASEnv(t)
		row := e.seed(t, "Ready")
		e.loom.sessionErr[closeLoomID] = loom.ErrUnreachable
		_, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuse, startPrompt)
		if asKey(err) != "loom_unreachable" {
			t.Fatalf("err = %v", err)
		}
		if row.EndedAt != nil {
			t.Error("the row was ended")
		}
	})
}

func TestApplyTransitionAction_TwoQuickStartsOneSession(t *testing.T) {
	e := newASEnv(t)
	d, err, _ := e.apply(t, model.TransitionActionStartSession, model.SessionPolicyReuseOrNew, startPrompt)
	if err != nil || d.Outcome != DispatchStarted {
		t.Fatalf("first: %+v, %v", d, err)
	}
	e.setLoom("Loading", "")
	d, err, _ = e.apply(t, model.TransitionActionStartSession, model.SessionPolicyReuseOrNew, startPrompt)
	if err != nil || d.Outcome != DispatchQueued || d.QueuedFor != "ready" {
		t.Fatalf("second: %+v, %v, want the start queued for the session to be ready", d, err)
	}
	active := 0
	for _, r := range e.sessions.rows {
		if r.EndedAt == nil {
			active++
		}
	}
	if active != 1 {
		t.Errorf("active rows = %d, want 1", active)
	}
}

func TestApplyTransitionAction_EndRowEndedMeanwhile(t *testing.T) {
	e := newASEnv(t)
	row := e.seed(t, "Ready")
	e.sessions.requestCloseErr = model.ErrNotFound
	d, err, _ := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt)
	if err != nil {
		t.Fatal(err)
	}
	if d.Outcome != DispatchNoop || d.RowID != row.ID {
		t.Errorf("dispatch %+v, want a noop on the row", d)
	}
}

func TestApplyTransitionAction_EndBlankPromptNoFinalPrompt(t *testing.T) {
	e := newASEnv(t)
	e.seed(t, "Ready")
	d, err, _ := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, "   ")
	if err != nil {
		t.Fatal(err)
	}
	if d.Outcome != DispatchCloseRequested || d.FinalPrompt {
		t.Errorf("dispatch %+v, want close_requested without a final prompt", d)
	}
	if n := len(e.sessions.requestClosePrompts); n == 0 || e.sessions.requestClosePrompts[n-1] != nil {
		t.Errorf("RequestClose prompts = %v, want a nil last", e.sessions.requestClosePrompts)
	}
}

func TestApplyTransitionAction_Validation(t *testing.T) {
	// untouched fails when the call reached loom or the store.
	untouched := func(t *testing.T, e *asEnv, rows int) {
		t.Helper()
		if e.loom.sessionCalls != 0 || len(e.loom.created) != 0 || len(e.loom.sent) != 0 || len(e.loom.calls) != 0 {
			t.Error("loom was called")
		}
		if len(e.sessions.rows) != rows || e.sessions.requestCloseCalls != 0 {
			t.Error("the store was written")
		}
	}
	run := func(t *testing.T, svcFor func(e *asEnv) *AgentSessionService, action model.TransitionAction, prompt string) (*asEnv, error) {
		e := newASEnv(t)
		rows := len(e.sessions.rows)
		_, err := svcFor(e).ApplyTransitionAction(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23, action, prompt, testMove)
		untouched(t, e, rows)
		return e, err
	}
	same := func(e *asEnv) *AgentSessionService { return e.svc }

	t.Run("not configured", func(t *testing.T) {
		_, err := run(t, func(e *asEnv) *AgentSessionService { return NewAgentSessionService(e.deps(nil)) },
			model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew}, startPrompt)
		if asKey(err) != "loom_not_configured" {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a run_agent action never starts a session", func(t *testing.T) {
		skill := "triage"
		_, err := run(t, same, model.TransitionAction{
			ActionType: model.TransitionActionRunAgent, SessionPolicy: model.SessionPolicyItemChat, SkillName: &skill,
		}, startPrompt)
		k, params := model.ErrorKey(err)
		if k != "transition_action_invalid_type" || !errors.Is(err, model.ErrValidation) ||
			params["type"] != model.TransitionActionRunAgent {
			t.Fatalf("err = %v, key %q, params %v", err, k, params)
		}
	})

	for _, p := range []struct{ action, policy string }{
		{model.TransitionActionEndSession, model.SessionPolicyReuse},
		{model.TransitionActionStartSession, model.SessionPolicyReuse},
		{model.TransitionActionPromptSession, model.SessionPolicyNew},
		{model.TransitionActionPromptSession, model.SessionPolicyEnd},
		{"bogus", model.SessionPolicyNew},
	} {
		t.Run("mismatch "+p.action+"+"+p.policy, func(t *testing.T) {
			_, err := run(t, same, model.TransitionAction{ActionType: p.action, SessionPolicy: p.policy}, startPrompt)
			k, params := model.ErrorKey(err)
			if k != "transition_action_policy_mismatch" || !errors.Is(err, model.ErrValidation) ||
				params["type"] != p.action || params["policy"] != p.policy {
				t.Fatalf("err = %v, key %q, params %v", err, k, params)
			}
		})
	}

	for _, p := range []struct{ action, policy string }{
		{model.TransitionActionStartSession, model.SessionPolicyNew},
		{model.TransitionActionPromptSession, model.SessionPolicyReuse},
	} {
		for _, blank := range []string{"", " \n\t"} {
			t.Run(fmt.Sprintf("blank prompt %s %q", p.action, blank), func(t *testing.T) {
				_, err := run(t, same, model.TransitionAction{ActionType: p.action, SessionPolicy: p.policy}, blank)
				k, params := model.ErrorKey(err)
				if k != "transition_action_prompt_required" || !errors.Is(err, model.ErrValidation) || params["type"] != p.action {
					t.Fatalf("err = %v, key %q, params %v", err, k, params)
				}
			})
		}
	}

	t.Run("a prompt at the cap is accepted", func(t *testing.T) {
		e := newASEnv(t)
		e.seed(t, "Ready")
		d, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuse, strings.Repeat("€", 16384))
		if err != nil {
			t.Fatal(err)
		}
		if d.Outcome != DispatchPrompted {
			t.Errorf("outcome = %q, want prompted", d.Outcome)
		}
	})

	actions := []model.TransitionAction{
		{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyReuseOrNew},
		{ActionType: model.TransitionActionPromptSession, SessionPolicy: model.SessionPolicyReuseOrNew},
		{ActionType: model.TransitionActionEndSession, SessionPolicy: model.SessionPolicyEnd},
	}
	for _, a := range actions {
		t.Run("too long "+a.ActionType, func(t *testing.T) {
			_, err := run(t, same, a, strings.Repeat("€", 16385))
			k, params := model.ErrorKey(err)
			if k != "agent_transition_prompt_too_long" || params["max"] != "49152" {
				t.Fatalf("err = %v, key %q, params %v", err, k, params)
			}
		})
	}

	for _, a := range actions {
		for _, who := range []struct {
			name string
			role string
			want error
		}{{"viewer", model.ProjectRoleViewer, model.ErrForbidden}, {"non-member", "", model.ErrNotFound}} {
			t.Run(who.name+" "+a.ActionType, func(t *testing.T) {
				e := newASEnv(t)
				e.seed(t, "Ready")
				rows, sent := len(e.sessions.rows), len(e.loom.sent)
				_, err := e.svc.ApplyTransitionAction(context.Background(), e.user(who.role), "PROJ", 23, a, startPrompt, testMove)
				if !errors.Is(err, who.want) {
					t.Fatalf("err = %v, want %v", err, who.want)
				}
				if len(e.sessions.rows) != rows || len(e.loom.sent) != sent || e.sessions.requestCloseCalls != 0 || e.loom.sessionCalls != 0 {
					t.Error("a refused mover changed something")
				}
			})
		}
	}
}

func TestApplyTransitionAction_StoreErrors(t *testing.T) {
	t.Run("the session lookup fails", func(t *testing.T) {
		e := newASEnv(t)
		e.seed(t, "Ready")
		reads, sent, created := e.loom.sessionCalls, len(e.loom.sent), len(e.loom.created)
		e.sessions.latestErr = errors.New("db down")
		_, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuseOrNew, startPrompt)
		if err == nil || errors.Is(err, model.ErrNotFound) || !strings.Contains(err.Error(), "db down") {
			t.Fatalf("err = %v, want the wrapped lookup error", err)
		}
		if e.loom.sessionCalls != reads || len(e.loom.sent) != sent || len(e.loom.created) != created {
			t.Error("loom was called")
		}
	})
	t.Run("the close request fails", func(t *testing.T) {
		e := newASEnv(t)
		e.seed(t, "Ready")
		e.sessions.requestCloseErr = errors.New("db down")
		d, err, _ := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt)
		if err == nil || !strings.Contains(err.Error(), "db down") {
			t.Fatalf("dispatch %+v, err = %v, want the wrapped close error", d, err)
		}
		if d != nil {
			t.Errorf("dispatch %+v, want none on an error", d)
		}
	})
}

// A close an end_session action requests with a final prompt runs through the
// close machine: the prompt goes out as its own turn, then the wrap-up.
func TestApplyTransitionAction_EndThenCloseSendsFinalPrompt(t *testing.T) {
	e := newASEnv(t)
	t0 := e.now
	row := e.seed(t, "Ready")
	d, err, _ := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt)
	if err != nil {
		t.Fatal(err)
	}
	if d.Outcome != DispatchCloseRequested || !d.FinalPrompt {
		t.Fatalf("dispatch %+v, want close_requested with a final prompt", d)
	}

	e.advance(t)
	if texts := sentTexts(t, e); len(texts) != 1 || texts[0] != endPrompt {
		t.Fatalf("sent %q, want only the final prompt", texts)
	}
	if row.ClosePromptSentAt == nil || !row.ClosePromptSentAt.Equal(t0) {
		t.Errorf("close_prompt_sent_at = %v", row.ClosePromptSentAt)
	}
	if e.sessions.wrapUpSentCalls != 0 {
		t.Errorf("wrap-up sent %d times before the final turn ended", e.sessions.wrapUpSentCalls)
	}

	e.now = t0.Add(10 * time.Second)
	e.setLoom("Ready", "2026-11-30T12:00:05Z")
	e.advance(t)
	if texts := sentTexts(t, e); len(texts) != 2 || !strings.Contains(texts[1], "Minors") {
		t.Fatalf("sent %q, want the wrap-up second", texts)
	}
}

func TestApplyTransitionAction_PostOutputNote(t *testing.T) {
	const (
		note      = "(Reply here in the session. Weaver posts your reply on PROJ-23 as a comment, so don't post it yourself with add_comments. Ask any question with the AskUserQuestion tool, not in a plain reply.)"
		startLine = "Weaver posts your reply on PROJ-23 as a comment, so don't post it yourself."
	)
	for _, post := range []bool{true, false} {
		name := "flag off"
		if post {
			name = "flag on"
		}
		run := func(t *testing.T, e *asEnv, actionType, policy, prompt string) {
			t.Helper()
			_, err := e.svc.ApplyTransitionAction(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23,
				model.TransitionAction{ActionType: actionType, SessionPolicy: policy, PostOutputAsComment: post}, prompt, testMove)
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Run(name+"/prompt", func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, "Ready")
			run(t, e, model.TransitionActionPromptSession, model.SessionPolicyReuse, startPrompt)
			texts := sentTexts(t, e)
			if len(texts) != 1 {
				t.Fatalf("sent %q", texts)
			}
			if post && texts[0] != startPrompt+"\n\n"+note {
				t.Errorf("sent %q, want the prompt then the note", texts[0])
			}
			if !post && texts[0] != startPrompt {
				t.Errorf("sent %q, want the bare prompt", texts[0])
			}
		})
		t.Run(name+"/end with a prompt", func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, "Ready")
			run(t, e, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt)
			got := e.sessions.requestClosePrompts[len(e.sessions.requestClosePrompts)-1]
			if got == nil {
				t.Fatal("no final prompt")
			}
			if post && *got != endPrompt+"\n\n"+note {
				t.Errorf("final prompt %q, want the prompt then the note", *got)
			}
			if !post && *got != endPrompt {
				t.Errorf("final prompt %q, want the bare prompt", *got)
			}
		})
		t.Run(name+"/end with a blank prompt", func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, "Ready")
			run(t, e, model.TransitionActionEndSession, model.SessionPolicyEnd, "  ")
			if got := e.sessions.requestClosePrompts[len(e.sessions.requestClosePrompts)-1]; got != nil {
				t.Errorf("final prompt %q, want nil", *got)
			}
		})
		t.Run(name+"/start", func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, "none")
			run(t, e, model.TransitionActionStartSession, model.SessionPolicyNew, startPrompt)
			if len(e.loom.created) != 1 {
				t.Fatalf("created %d sessions", len(e.loom.created))
			}
			p := e.loom.created[0].Prompt
			if !strings.Contains(p, startPrompt) {
				t.Errorf("prompt lacks the task:\n%s", p)
			}
			if got := strings.Contains(p, startLine); got != post {
				t.Errorf("reply line present = %v, want %v:\n%s", got, post, p)
			}
			if strings.Contains(p, "so don't post it yourself with add_comments") {
				t.Errorf("a start's prompt carries the trailing note:\n%s", p)
			}
		})
	}
}

func TestApplyTransitionAction_HomeRepoSwitch(t *testing.T) {
	cases := []struct {
		name      string
		links     int
		homeSet   bool
		allowHome bool
		wantKey   string
	}{
		{"no links, switch on, home set", 0, true, true, ""},
		{"two links, switch on, home set", 2, true, true, ""},
		{"no links, switch off", 0, true, false, "agent_repo_not_linked"},
		{"two links, switch off", 2, true, false, "agent_multiple_repos"},
		{"no links, switch on, no home", 0, false, true, "agent_repo_not_linked"},
		{"two links, switch on, no home", 2, false, true, "agent_multiple_repos"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newASEnv(t)
			e.linkRepos(c.links)
			home := e.homeRepo(true)
			if c.homeSet {
				e.home.repo = home
			}
			_, err := e.svc.ApplyTransitionAction(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23,
				model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew, AllowHomeRepo: c.allowHome}, startPrompt, testMove)
			if c.wantKey != "" {
				if asKey(err) != c.wantKey {
					t.Fatalf("err %v, want key %s", err, c.wantKey)
				}
				if len(e.loom.created) != 0 || len(e.sessions.rows) != 0 {
					t.Fatalf("a refused start wrote rows %d creates %d", len(e.sessions.rows), len(e.loom.created))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(e.loom.created) != 1 || e.loom.created[0].Workspace != "home-ws" {
				t.Fatalf("loom creates %+v", e.loom.created)
			}
		})
	}
}

// A start_session action with the continue-branch switch sends loom the
// item's earlier branch; with it off, loom cuts a new one.
func TestApplyTransitionAction_ContinueBranch(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint(on), func(t *testing.T) {
			e := newASEnv(t)
			e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			_, err := e.svc.ApplyTransitionAction(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23,
				model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew,
					ContinueBranch: on}, startPrompt, testMove)
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if on {
				want = "agent/1"
			}
			if len(e.loom.created) != 1 || e.loom.created[0].Branch != want {
				t.Fatalf("loom creates %+v, want one on branch %q", e.loom.created, want)
			}
		})
	}
}

// A start on a closing session is queued behind it, with every start input
// taken from the action and the move.
func TestApplyTransitionAction_StartOnClosingQueues(t *testing.T) {
	e := newASEnv(t)
	closing := e.seed(t, "closing")
	created := len(e.loom.created)
	mover := e.starter(model.ProjectRoleMember)
	actionID := uuid.New()
	action := model.TransitionAction{ID: actionID, ActionType: model.TransitionActionStartSession,
		SessionPolicy: model.SessionPolicyNew, PostOutputAsComment: true, Position: 3}

	d, err := e.svc.ApplyTransitionAction(context.Background(), mover, "PROJ", 23, action, "  "+startPrompt+"  ", testMove)
	if err != nil {
		t.Fatal(err)
	}
	if d.Outcome != DispatchQueued || d.RowID != closing.ID {
		t.Fatalf("dispatch %+v, want queued on the closing row", d)
	}
	if n := len(e.loom.created) - created; n != 0 {
		t.Errorf("loom creates = %d, want 0", n)
	}
	q := e.queue.rows[e.item.ID]
	if q == nil {
		t.Fatal("nothing queued")
	}
	if q.ID == uuid.Nil || q.ID.Version() != 7 {
		t.Errorf("ID = %v, want a UUIDv7", q.ID)
	}
	if q.Prompt != startPrompt || !q.PostOutput || q.AfterSessionID == nil || *q.AfterSessionID != closing.ID || q.RequestedBy != mover.UserID ||
		q.WorkItemID != e.item.ID || q.State != model.AgentQueuedStartQueued {
		t.Errorf("queued start %+v", q)
	}
	if q.ActionID == nil || *q.ActionID != actionID || q.ActionType != model.TransitionActionStartSession || q.ActionPosition != 3 {
		t.Errorf("action fields %+v", q)
	}
	if q.WorkflowID == nil || *q.WorkflowID != testMove.WorkflowID || q.FromStatus != "triage" || q.ToStatus != "design" ||
		q.FromName != "Triage" || q.ToName != "Design" || q.ActionNumber != 2 {
		t.Errorf("move fields %+v", q)
	}
}

func TestApplyTransitionAction_EndCancelsQueuedStart(t *testing.T) {
	for _, state := range []string{model.AgentQueuedStartQueued, model.AgentQueuedStartFailed} {
		t.Run(state, func(t *testing.T) {
			e := newASEnv(t)
			closing := e.seed(t, "closing")
			e.queue.rows[e.item.ID] = &model.AgentQueuedStart{ID: uuid.New(), WorkItemID: e.item.ID, AfterSessionID: &closing.ID, State: state}

			d, err, _ := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt)
			if err != nil || d.Outcome != DispatchNoop {
				t.Fatalf("dispatch %+v, err %v", d, err)
			}
			_, held := e.queue.rows[e.item.ID]
			if want := state == model.AgentQueuedStartFailed; held != want {
				t.Errorf("row held = %v, want %v", held, want)
			}
		})
	}
}

func TestApplyTransitionAction_QueueRefusedWhileStarting(t *testing.T) {
	e := newASEnv(t)
	closing := e.seed(t, "closing")
	e.queue.rows[e.item.ID] = &model.AgentQueuedStart{ID: uuid.New(), WorkItemID: e.item.ID, AfterSessionID: &closing.ID,
		State: model.AgentQueuedStartStarting}

	_, err, _ := e.apply(t, model.TransitionActionStartSession, model.SessionPolicyNew, startPrompt)
	if asKey(err) != "agent_session_starting" || !errors.Is(err, model.ErrConflict) {
		t.Fatalf("err = %v (key %q), want a conflict with key agent_session_starting", err, asKey(err))
	}
	if e.queue.rows[e.item.ID].State != model.AgentQueuedStartStarting {
		t.Error("the starting row was replaced")
	}
}

func TestApplyTransitionAction_QueueStoreError(t *testing.T) {
	e := newASEnv(t)
	e.seed(t, "closing")
	e.queue.upsertErr = errors.New("db down")
	_, err, _ := e.apply(t, model.TransitionActionStartSession, model.SessionPolicyNew, startPrompt)
	if err == nil || !strings.Contains(err.Error(), "db down") || asKey(err) != "" {
		t.Fatalf("err = %v, want the wrapped store error without a key", err)
	}
}

// Moving back and forth while the first close runs keeps one queued start: each
// end cancels the one before it.
func TestApplyTransitionAction_RepeatedMoveOneQueuedStart(t *testing.T) {
	e := newASEnv(t)
	e.seed(t, "Ready")
	steps := []struct {
		actionType, policy, want string
	}{
		{model.TransitionActionEndSession, model.SessionPolicyEnd, DispatchCloseRequested},
		{model.TransitionActionStartSession, model.SessionPolicyNew, DispatchQueued},
		{model.TransitionActionEndSession, model.SessionPolicyEnd, DispatchNoop},
		{model.TransitionActionStartSession, model.SessionPolicyNew, DispatchQueued},
	}
	var ids []uuid.UUID
	for i, st := range steps {
		d, err, _ := e.apply(t, st.actionType, st.policy, startPrompt)
		if err != nil || d.Outcome != st.want {
			t.Fatalf("step %d: %+v, %v, want %s", i, d, err, st.want)
		}
		if q := e.queue.rows[e.item.ID]; q != nil {
			ids = append(ids, q.ID)
		} else {
			ids = append(ids, uuid.Nil)
		}
	}
	if len(e.queue.rows) != 1 {
		t.Fatalf("queued starts = %d, want 1", len(e.queue.rows))
	}
	if ids[1] == uuid.Nil || ids[2] != uuid.Nil || ids[3] == uuid.Nil || ids[1] == ids[3] {
		t.Errorf("queued IDs by step = %v, want the second start's row to replace the first's, cancelled between", ids)
	}
}

func TestApplyTransitionAction_NoQueueRepoKeepsClosingError(t *testing.T) {
	e := newASEnv(t)
	deps := e.deps(e.loom)
	deps.QueuedStarts = nil
	e.svc = NewAgentSessionService(deps)
	e.seed(t, "closing")

	for _, policy := range []string{model.SessionPolicyNew, model.SessionPolicyReuseOrNew} {
		_, err, _ := e.apply(t, model.TransitionActionStartSession, policy, startPrompt)
		if asKey(err) != "agent_session_closing" {
			t.Fatalf("%s: err = %v", policy, err)
		}
	}
	if d, err, _ := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt); err != nil || d.Outcome != DispatchNoop {
		t.Fatalf("end on a closing session: %+v, %v", d, err)
	}
}

// A start queued behind a closing session keeps the action's home-repository
// switch, for the worker's start to pass on.
func TestApplyTransitionAction_QueuedStartKeepsHomeSwitch(t *testing.T) {
	for _, allowHome := range []bool{true, false} {
		t.Run(fmt.Sprint(allowHome), func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, "closing")
			_, err := e.svc.ApplyTransitionAction(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23,
				model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew,
					AllowHomeRepo: allowHome}, startPrompt, testMove)
			if err != nil {
				t.Fatal(err)
			}
			q := e.queue.rows[e.item.ID]
			if q == nil || q.AllowHomeRepo != allowHome {
				t.Fatalf("queued start %+v, want AllowHomeRepo %v", q, allowHome)
			}
		})
	}
}

// A start queued behind a closing session keeps the action's continue-branch
// switch, for the worker's start to pass on.
func TestApplyTransitionAction_QueuedStartKeepsContinueBranch(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint(on), func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, "closing")
			_, err := e.svc.ApplyTransitionAction(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23,
				model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew,
					ContinueBranch: on}, startPrompt, testMove)
			if err != nil {
				t.Fatal(err)
			}
			q := e.queue.rows[e.item.ID]
			if q == nil || q.ContinueBranch != on {
				t.Fatalf("queued start %+v, want ContinueBranch %v", q, on)
			}
		})
	}
}

// startAction applies a start_session action with the given policy and prompt
// as an assignee-mover.
func (e *asEnv) startAction(t *testing.T, policy, prompt string) (*SessionDispatch, error) {
	t.Helper()
	d, err := e.svc.ApplyTransitionAction(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23,
		model.TransitionAction{ID: uuid.New(), ActionType: model.TransitionActionStartSession, SessionPolicy: policy,
			PostOutputAsComment: true, Position: 1}, prompt, testMove)
	return d, err
}

func wantRetryingUntil(t *testing.T, err error, until time.Time) {
	t.Helper()
	key, params := model.ErrorKey(err)
	if key != "queued_start_retrying" || !errors.Is(err, model.ErrUnavailable) || params["until"] != until.UTC().Format(time.RFC3339) {
		t.Fatalf("err = %v (key %q, params %v), want queued_start_retrying until %s", err, key, params, until)
	}
}

func TestQueuedStartDelay(t *testing.T) {
	want := []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 5 * time.Minute, 5 * time.Minute}
	for i, w := range want {
		if got := queuedStartDelay(queuedStartBackoff, i+1); got != w {
			t.Errorf("attempts %d: delay %s, want %s", i+1, got, w)
		}
	}
	if got := queuedStartDelay(queuedStartBackoff, 0); got != 15*time.Second {
		t.Errorf("attempts 0: delay %s, want the first step", got)
	}
}

func TestApplyTransitionAction_StartNeverConnectedIsQueued(t *testing.T) {
	e := newASEnv(t)
	e.loom.createErr = loom.ErrNotSent

	_, err := e.startAction(t, model.SessionPolicyNew, "  "+startPrompt+"  ")
	wantRetryingUntil(t, err, e.now.Add(time.Hour))

	q := e.queue.rows[e.item.ID]
	if q == nil {
		t.Fatal("nothing queued")
	}
	if q.AfterSessionID != nil || q.Attempts != 1 || q.NextAttemptAt == nil || !q.NextAttemptAt.Equal(e.now.Add(15*time.Second)) ||
		q.RetryUntil == nil || !q.RetryUntil.Equal(e.now.Add(time.Hour)) || q.RetryError == nil || *q.RetryError != "loom_unreachable" {
		t.Errorf("retry fields %+v", q)
	}
	if q.WaitFor != model.AgentQueuedStartWaitClosed || q.State != model.AgentQueuedStartQueued {
		t.Errorf("WaitFor %q, State %q", q.WaitFor, q.State)
	}
	if q.Prompt != startPrompt || !q.PostOutput || q.RequestedBy != *e.item.AssigneeID ||
		q.WorkflowID == nil || *q.WorkflowID != testMove.WorkflowID || q.FromStatus != "triage" || q.ToStatus != "design" ||
		q.FromName != "Triage" || q.ToName != "Design" || q.ActionNumber != 2 || q.ActionPosition != 1 || q.ActionType != model.TransitionActionStartSession {
		t.Errorf("move fields %+v", q)
	}
	if len(e.sessions.rows) != 0 {
		t.Errorf("session rows = %d, want the attempt undone", len(e.sessions.rows))
	}
}

func TestApplyTransitionAction_StartUnclearIsQueuedWithItsRow(t *testing.T) {
	e := newASEnv(t)
	e.loom.createErr = loom.ErrUnreachable

	_, err := e.startAction(t, model.SessionPolicyReuseOrNew, startPrompt)
	wantRetryingUntil(t, err, e.now.Add(time.Hour))

	q := e.queue.rows[e.item.ID]
	if q == nil || q.Attempts != 1 || q.RetryError == nil || *q.RetryError != "loom_unreachable" {
		t.Fatalf("queued start %+v", q)
	}
	if len(e.sessions.rows) != 1 {
		t.Fatalf("session rows = %d, want the kept row", len(e.sessions.rows))
	}
	for _, r := range e.sessions.rows {
		if r.QueuedStartID == nil || *r.QueuedStartID != q.ID || r.LoomSessionID != nil || r.EndedAt != nil {
			t.Errorf("kept row %+v, want marked with %v and no loom ID", r, q.ID)
		}
	}
}

// The action's deadline is often what cut the create: the queued start is still
// written, on a context that deadline does not reach.
func TestApplyTransitionAction_StartCutByTheDeadlineIsStillQueued(t *testing.T) {
	e := newASEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.loom.onCreate = cancel
	e.loom.createErr = loom.ErrUnreachable

	_, err := e.svc.ApplyTransitionAction(ctx, e.starter(model.ProjectRoleMember), "PROJ", 23,
		model.TransitionAction{ID: uuid.New(), ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew},
		startPrompt, testMove)
	wantRetryingUntil(t, err, e.now.Add(time.Hour))

	if ctx.Err() == nil {
		t.Fatal("the action's context was not cut")
	}
	q := e.queue.rows[e.item.ID]
	if q == nil {
		t.Fatal("nothing queued")
	}
	if len(e.queue.upsertCtxErrs) != 1 || e.queue.upsertCtxErrs[0] != nil {
		t.Errorf("the write's context errors = %v, want one live context", e.queue.upsertCtxErrs)
	}
	if len(e.sessions.rows) != 1 {
		t.Fatalf("session rows = %d, want the kept row", len(e.sessions.rows))
	}
	for _, r := range e.sessions.rows {
		if r.QueuedStartID == nil || *r.QueuedStartID != q.ID {
			t.Errorf("kept row %+v, want marked with %v", r, q.ID)
		}
	}
}

func TestApplyTransitionAction_StartRefusedIsNotQueued(t *testing.T) {
	e := newASEnv(t)
	e.loom.createErr = rejected(409)
	_, err := e.startAction(t, model.SessionPolicyNew, startPrompt)
	if asKey(err) != "loom_rejected" {
		t.Fatalf("err = %v", err)
	}
	if len(e.queue.rows) != 0 {
		t.Errorf("queued %+v", e.queue.rows)
	}
}

func TestApplyTransitionAction_QueueWriteFailsReportsThePlainFailure(t *testing.T) {
	for name, createErr := range map[string]error{"never connected": loom.ErrNotSent, "unclear": loom.ErrUnreachable} {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			e.loom.createErr = createErr
			e.queue.upsertErr = errors.New("db down")
			_, err := e.startAction(t, model.SessionPolicyNew, startPrompt)
			if asKey(err) != "loom_unreachable" {
				t.Fatalf("err = %v (key %q), want loom_unreachable", err, asKey(err))
			}
			if len(e.queue.rows) != 0 {
				t.Errorf("queued %+v", e.queue.rows)
			}
		})
	}
}

func TestApplyTransitionAction_StartRetryRefusedWhileStarting(t *testing.T) {
	e := newASEnv(t)
	e.loom.createErr = loom.ErrNotSent
	e.queue.rows[e.item.ID] = &model.AgentQueuedStart{ID: uuid.New(), WorkItemID: e.item.ID, State: model.AgentQueuedStartStarting}
	_, err := e.startAction(t, model.SessionPolicyNew, startPrompt)
	if asKey(err) != "agent_session_starting" {
		t.Fatalf("err = %v", err)
	}
}

func TestApplyTransitionAction_PromptSessionIsNeverQueued(t *testing.T) {
	for name, createErr := range map[string]error{"never connected": loom.ErrNotSent, "unclear": loom.ErrUnreachable} {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			e.loom.createErr = createErr
			_, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuseOrNew, startPrompt)
			if asKey(err) != "loom_unreachable" {
				t.Fatalf("err = %v (key %q), want loom_unreachable", err, asKey(err))
			}
			if len(e.queue.rows) != 0 {
				t.Errorf("queued %+v", e.queue.rows)
			}
			for _, r := range e.sessions.rows {
				if r.QueuedStartID != nil {
					t.Errorf("row %+v is marked", r)
				}
			}
		})
	}
}

func TestApplyTransitionAction_ReuseOrNewOnNotReadyQueues(t *testing.T) {
	for _, state := range []string{"no-loom-id", "Loading", "Paused", "Recoverable"} {
		t.Run(state, func(t *testing.T) {
			e := newASEnv(t)
			row := e.seed(t, state)
			created, sent := len(e.loom.created), len(e.loom.sent)

			d, err := e.startAction(t, model.SessionPolicyReuseOrNew, startPrompt)
			if err != nil {
				t.Fatal(err)
			}
			if d.Outcome != DispatchQueued || d.QueuedFor != "ready" || d.RowID != row.ID {
				t.Fatalf("dispatch %+v, want queued for ready on the row", d)
			}
			q := e.queue.rows[e.item.ID]
			if q == nil || q.WaitFor != model.AgentQueuedStartWaitReady || q.AfterSessionID == nil || *q.AfterSessionID != row.ID ||
				q.RetryUntil == nil || !q.RetryUntil.Equal(e.now.Add(time.Hour)) || q.Attempts != 0 || q.NextAttemptAt != nil || q.RetryError != nil {
				t.Fatalf("queued start %+v", q)
			}
			if q.Prompt != startPrompt || !q.PostOutput {
				t.Errorf("prompt %q, post-output %v", q.Prompt, q.PostOutput)
			}
			if len(e.loom.created) != created || len(e.loom.sent) != sent {
				t.Error("something was sent to loom")
			}
		})
	}
}

func TestApplyTransitionAction_ReuseOrNewLoomDownQueues(t *testing.T) {
	cases := map[string]func(e *asEnv){
		"status read unreachable": func(e *asEnv) { e.loom.sessionErr[closeLoomID] = loom.ErrUnreachable },
		"send never connected":    func(e *asEnv) { e.loom.sendErr = loom.ErrNotSent },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.seed(t, "Ready")
			setup(e)

			_, err := e.startAction(t, model.SessionPolicyReuseOrNew, startPrompt)
			wantRetryingUntil(t, err, e.now.Add(time.Hour))

			q := e.queue.rows[e.item.ID]
			if q == nil || q.WaitFor != model.AgentQueuedStartWaitReady || q.AfterSessionID == nil || *q.AfterSessionID != row.ID ||
				q.Attempts != 1 || q.NextAttemptAt == nil || !q.NextAttemptAt.Equal(e.now.Add(15*time.Second)) ||
				q.RetryError == nil || *q.RetryError != "loom_unreachable" || q.RetryUntil == nil || !q.RetryUntil.Equal(e.now.Add(time.Hour)) {
				t.Fatalf("queued start %+v", q)
			}
		})
	}
}

func TestApplyTransitionAction_ReuseOrNewUnclearSendFails(t *testing.T) {
	e := newASEnv(t)
	e.seed(t, "Ready")
	e.loom.sendErr = loom.ErrUnreachable
	_, err := e.startAction(t, model.SessionPolicyReuseOrNew, startPrompt)
	if asKey(err) != "loom_unreachable" {
		t.Fatalf("err = %v (key %q)", err, asKey(err))
	}
	if len(e.queue.rows) != 0 {
		t.Errorf("queued %+v", e.queue.rows)
	}
}

func TestApplyTransitionAction_ReuseOrNewNotReadyQueueWriteFails(t *testing.T) {
	// The move reports the plain failure the policy gave before queues existed.
	for state, key := range map[string]string{"Paused": "agent_session_paused", "Recoverable": "agent_session_paused",
		"Loading": "agent_session_starting", "no-loom-id": "agent_session_starting"} {
		t.Run(state, func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, state)
			e.queue.upsertErr = errors.New("db down")
			_, err := e.startAction(t, model.SessionPolicyReuseOrNew, startPrompt)
			if asKey(err) != key || !errors.Is(err, model.ErrConflict) {
				t.Fatalf("err = %v (key %q), want a conflict with key %s", err, asKey(err), key)
			}
		})
	}
	t.Run("a start under way", func(t *testing.T) {
		e := newASEnv(t)
		e.seed(t, "Paused")
		e.queue.rows[e.item.ID] = &model.AgentQueuedStart{ID: uuid.New(), WorkItemID: e.item.ID, State: model.AgentQueuedStartStarting}
		_, err := e.startAction(t, model.SessionPolicyReuseOrNew, startPrompt)
		if asKey(err) != "agent_session_starting" {
			t.Fatalf("err = %v (key %q)", err, asKey(err))
		}
	})
	t.Run("loom down", func(t *testing.T) {
		e := newASEnv(t)
		e.seed(t, "Ready")
		e.loom.sendErr = loom.ErrNotSent
		e.queue.upsertErr = errors.New("db down")
		_, err := e.startAction(t, model.SessionPolicyReuseOrNew, startPrompt)
		if asKey(err) != "loom_unreachable" {
			t.Fatalf("err = %v (key %q), want the plain loom_unreachable", err, asKey(err))
		}
	})
}

func TestApplyTransitionAction_NewOnPausedStillFails(t *testing.T) {
	for _, state := range []string{"Paused", "no-loom-id"} {
		t.Run(state, func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, state)
			_, err := e.startAction(t, model.SessionPolicyNew, startPrompt)
			if asKey(err) != "transition_action_session_active" {
				t.Fatalf("err = %v (key %q)", err, asKey(err))
			}
			if len(e.queue.rows) != 0 {
				t.Errorf("queued %+v", e.queue.rows)
			}
		})
	}
}

func TestApplyTransitionAction_EndOnStartingRecordsTheClose(t *testing.T) {
	e := newASEnv(t)
	row := e.seed(t, "no-loom-id")

	d, err, _ := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt)
	if err != nil || d.Outcome != DispatchCloseRequested || d.RowID != row.ID {
		t.Fatalf("end: %+v, %v", d, err)
	}
	if e.sessions.rows[row.ID].CloseRequestedAt == nil {
		t.Fatal("the close was not recorded on the row")
	}

	d, err = e.startAction(t, model.SessionPolicyNew, startPrompt)
	if err != nil || d.Outcome != DispatchQueued || d.QueuedFor != "closed" || d.RowID != row.ID {
		t.Fatalf("start: %+v, %v", d, err)
	}
	if q := e.queue.rows[e.item.ID]; q == nil || q.WaitFor != model.AgentQueuedStartWaitClosed || q.AfterSessionID == nil || *q.AfterSessionID != row.ID {
		t.Errorf("queued start %+v", q)
	}
}

func TestPromptQueued(t *testing.T) {
	cases := []struct {
		name        string
		status      string
		sessionErr  error
		resumeErr   error
		sendErr     error
		wantOutcome string // "" means (nil, nil)
		wantErrKey  string
		wantNotSent bool
		wantSent    int
		wantResumed int
		wantEnded   bool
	}{
		{name: "gone ends the row", sessionErr: loom.ErrNotFound, wantErrKey: "agent_session_gone", wantEnded: true},
		{name: "status unreachable", sessionErr: loom.ErrUnreachable, wantErrKey: "loom_unreachable", wantNotSent: true},
		{name: "status never connected", sessionErr: loom.ErrNotSent, wantErrKey: "loom_unreachable", wantNotSent: true},
		{name: "loading waits", status: "Loading"},
		{name: "recoverable waits", status: "Recoverable"},
		{name: "paused resumes", status: "Paused", wantResumed: 1},
		{name: "paused refused resume waits", status: "Paused", resumeErr: rejected(409), wantResumed: 1},
		{name: "paused unfinished resume waits", status: "Paused", resumeErr: loom.ErrNotFinished, wantResumed: 1},
		{name: "paused unreachable resume", status: "Paused", resumeErr: loom.ErrUnreachable, wantErrKey: "loom_unreachable", wantNotSent: true, wantResumed: 1},
		{name: "paused unauthorized resume", status: "Paused", resumeErr: loom.ErrUnauthorized, wantErrKey: "loom_unauthorized", wantResumed: 1},
		{name: "ready sends", status: "Ready", wantOutcome: DispatchPrompted, wantSent: 1},
		{name: "running sends", status: "Running", wantOutcome: DispatchPrompted, wantSent: 1},
		{name: "send refused waits", status: "Ready", sendErr: rejected(409), wantSent: 1},
		{name: "send bad request is relayed", status: "Ready", sendErr: rejected(400), wantErrKey: "loom_rejected", wantSent: 1},
		{name: "send never connected", status: "Ready", sendErr: loom.ErrNotSent, wantErrKey: "loom_unreachable", wantNotSent: true, wantSent: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.seed(t, "Ready")
			if tc.status != "" {
				e.setLoom(tc.status, wrapUpSince)
			}
			if tc.sessionErr != nil {
				e.loom.sessionErr[closeLoomID] = tc.sessionErr
			}
			e.loom.resumeErr, e.loom.sendErr = tc.resumeErr, tc.sendErr

			d, err := e.svc.PromptQueued(context.Background(), row, "the move's prompt", uuid.New())

			if k := asKey(err); k != tc.wantErrKey {
				t.Fatalf("error key %q (%v), want %q", k, err, tc.wantErrKey)
			}
			if tc.wantErrKey == "" && err != nil {
				t.Fatalf("err = %v", err)
			}
			if isPromptNotSent(err) != tc.wantNotSent {
				t.Errorf("isPromptNotSent = %v, want %v (%v)", isPromptNotSent(err), tc.wantNotSent, err)
			}
			switch {
			case tc.wantOutcome == "" && d != nil:
				t.Errorf("dispatch %+v, want nil", d)
			case tc.wantOutcome != "" && (d == nil || d.Outcome != tc.wantOutcome || d.RowID != row.ID):
				t.Errorf("dispatch %+v, want %s on the row", d, tc.wantOutcome)
			}
			if len(e.loom.sent) != tc.wantSent {
				t.Errorf("sent %d prompts, want %d", len(e.loom.sent), tc.wantSent)
			}
			if len(e.loom.resumed) != tc.wantResumed {
				t.Errorf("resumed %v, want %d resumes", e.loom.resumed, tc.wantResumed)
			}
			if (row.EndedAt != nil) != tc.wantEnded {
				t.Errorf("row ended = %v, want %v", row.EndedAt != nil, tc.wantEnded)
			}
		})
	}
}

func TestPromptQueued_SendsThePromptAsGiven(t *testing.T) {
	e := newASEnv(t)
	row := e.seed(t, "Ready")
	d, err := e.svc.PromptQueued(context.Background(), row, "  the move's prompt\n", uuid.New())
	if err != nil || d == nil {
		t.Fatalf("%+v, %v", d, err)
	}
	if got := sentTexts(t, e); len(got) != 1 || got[0] != "  the move's prompt\n" {
		t.Errorf("sent %q", got)
	}
	if d.StatusBefore != "Ready" || d.SentAt == nil {
		t.Errorf("dispatch %+v lacks the status and time before the send", d)
	}
}

func TestPromptQueued_UnclearSendIsNotRetryable(t *testing.T) {
	e := newASEnv(t)
	row := e.seed(t, "Ready")
	e.loom.sendErr = loom.ErrUnreachable
	d, err := e.svc.PromptQueued(context.Background(), row, "p", uuid.New())
	if d != nil || asKey(err) != "loom_unreachable" || isPromptNotSent(err) {
		t.Fatalf("%+v, %v: want loom_unreachable that is not a not-sent", d, err)
	}
	if row.EndedAt != nil {
		t.Error("the row was ended")
	}
}

func TestPromptRow_ClassifiesNotSent(t *testing.T) {
	cases := []struct {
		name        string
		sessionErr  error
		sendErr     error
		wantNotSent bool
	}{
		{name: "status read unreachable", sessionErr: loom.ErrUnreachable, wantNotSent: true},
		{name: "status read never connected", sessionErr: loom.ErrNotSent, wantNotSent: true},
		{name: "status read unauthorized", sessionErr: loom.ErrUnauthorized},
		{name: "send never connected", sendErr: loom.ErrNotSent, wantNotSent: true},
		{name: "send unclear", sendErr: loom.ErrUnreachable},
		{name: "send rejected", sendErr: rejected(409)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.seed(t, "Ready")
			if tc.sessionErr != nil {
				e.loom.sessionErr[closeLoomID] = tc.sessionErr
			}
			e.loom.sendErr = tc.sendErr
			_, err := e.svc.promptRow(context.Background(), e.starter(model.ProjectRoleMember), row, "p")
			if err == nil {
				t.Fatal("no error")
			}
			if isPromptNotSent(err) != tc.wantNotSent {
				t.Errorf("isPromptNotSent = %v, want %v (%v)", isPromptNotSent(err), tc.wantNotSent, err)
			}
		})
	}
}

// --- server log entries ---

func TestAgentSession_TransitionPromptRecordsTheSendNotItsText(t *testing.T) {
	e := newASEnv(t)
	row := e.seed(t, "Ready")
	act := e.logged()
	if d, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuse, startPrompt); err != nil || d.Outcome != DispatchPrompted {
		t.Fatalf("%+v, %v", d, err)
	}
	en := act.only(t, "session.prompt")
	wantSessionEntry(t, en, "session.prompt", model.ServerLogTriggerTransition, model.ServerLogOutcomeOK, "", e.item.ID, &row.ID)
	// The mover (user B) prompted a session user A started: the entry names B.
	if en.ActorType != model.ServerLogActorUser || en.UserID == nil || *en.UserID == *row.StartedBy {
		t.Fatalf("actor = %s %v, want the mover, not the starter %v", en.ActorType, en.UserID, *row.StartedBy)
	}
	assertEntryHasNoText(t, en, startPrompt)

	e.loom.sendErr = &loom.RejectedError{Status: 400, Message: "SECRET loom text"}
	_, err, mover := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuse, startPrompt)
	if asKey(err) != "loom_rejected" {
		t.Fatalf("err = %v", err)
	}
	got := act.named("session.prompt")
	if len(got) != 2 {
		t.Fatalf("%d entries, want 2", len(got))
	}
	wantSessionEntry(t, got[1], "session.prompt", model.ServerLogTriggerTransition, model.ServerLogOutcomeError, "loom_rejected", e.item.ID, &row.ID)
	if got[1].ActorType != model.ServerLogActorUser || got[1].UserID == nil || *got[1].UserID != mover.UserID {
		t.Fatalf("actor = %s %v, want the mover %v", got[1].ActorType, got[1].UserID, mover.UserID)
	}
	assertEntryHasNoText(t, got[1], "SECRET loom text")
}

// A session that cannot take the prompt yet is sent nothing, so records no prompt.
func TestAgentSession_NotReadyTransitionPromptRecordsNothing(t *testing.T) {
	for _, status := range []string{"Loading", "Paused"} {
		t.Run(status, func(t *testing.T) {
			e := newASEnv(t)
			e.seed(t, status)
			act := e.logged()
			_, err, _ := e.apply(t, model.TransitionActionPromptSession, model.SessionPolicyReuse, startPrompt)
			if err == nil {
				t.Fatal("the prompt was taken")
			}
			if got := act.named("session.prompt"); len(got) != 0 {
				t.Fatalf("entries = %+v, want none", got)
			}
		})
	}
}

func TestAgentSession_NotReadyQueuedPromptRecordsNothing(t *testing.T) {
	cases := []struct {
		name    string
		status  string
		sendErr error
		resume  error
	}{
		{name: "loading", status: "Loading"},
		{name: "recoverable", status: "Recoverable"},
		{name: "paused resumes", status: "Paused"},
		{name: "paused refused resume", status: "Paused", resume: rejected(409)},
		{name: "send refused for now", status: "Ready", sendErr: rejected(409)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.seed(t, "Ready")
			e.setLoom(tc.status, wrapUpSince)
			e.loom.sendErr, e.loom.resumeErr = tc.sendErr, tc.resume
			act := e.logged()
			d, err := e.svc.PromptQueued(context.Background(), row, "p", uuid.New())
			if d != nil || err != nil {
				t.Fatalf("%+v, %v, want (nil, nil)", d, err)
			}
			if got := act.all(); len(got) != 0 {
				t.Fatalf("entries = %+v, want none", got)
			}
		})
	}
}

func TestAgentSession_QueuedPromptRecordsTheSend(t *testing.T) {
	e := newASEnv(t)
	row := e.seed(t, "Ready")
	act := e.logged()
	requester := uuid.New() // not the session's starter
	if d, err := e.svc.PromptQueued(context.Background(), row, "SECRET prompt", requester); err != nil || d == nil {
		t.Fatalf("%+v, %v", d, err)
	}
	en := act.only(t, "session.prompt")
	wantSessionEntry(t, en, "session.prompt", model.ServerLogTriggerQueuedStart, model.ServerLogOutcomeOK, "", e.item.ID, &row.ID)
	wantSystemActor(t, en, &requester)
	assertEntryHasNoText(t, en, "SECRET prompt")

	e.loom.sendErr = loom.ErrNotSent
	if _, err := e.svc.PromptQueued(context.Background(), row, "SECRET prompt", requester); asKey(err) != "loom_unreachable" {
		t.Fatalf("err = %v", err)
	}
	got := act.named("session.prompt")
	if len(got) != 2 {
		t.Fatalf("%d entries, want 2", len(got))
	}
	wantSessionEntry(t, got[1], "session.prompt", model.ServerLogTriggerQueuedStart, model.ServerLogOutcomeError, "loom_unreachable", e.item.ID, &row.ID)
	wantSystemActor(t, got[1], &requester)
}

func TestAgentSession_RecordsTransitionCloseRequest(t *testing.T) {
	e := newASEnv(t)
	row := e.seed(t, "Ready")
	act := e.logged()
	d, err, mover := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt)
	if err != nil || d.Outcome != DispatchCloseRequested {
		t.Fatalf("%+v, %v", d, err)
	}
	en := act.only(t, "session.close_requested")
	wantSessionEntry(t, en, "session.close_requested", model.ServerLogTriggerTransition, model.ServerLogOutcomeOK, "", e.item.ID, &row.ID)
	if en.ActorType != model.ServerLogActorUser || en.UserID == nil || *en.UserID != mover.UserID {
		t.Fatalf("actor = %s %v, want the mover", en.ActorType, en.UserID)
	}
	assertEntryHasNoText(t, en, endPrompt)

	// A close already requested, and an item with no session, request nothing.
	if _, err, _ := e.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt); err != nil {
		t.Fatal(err)
	}
	if n := len(act.named("session.close_requested")); n != 1 {
		t.Fatalf("%d entries after a repeat, want 1", n)
	}
	none := newASEnv(t)
	noneLog := none.logged()
	if _, err, _ := none.apply(t, model.TransitionActionEndSession, model.SessionPolicyEnd, endPrompt); err != nil {
		t.Fatal(err)
	}
	if got := noneLog.all(); len(got) != 0 {
		t.Fatalf("entries = %+v, want none", got)
	}
}

// transitionAgentEnv is an asEnv whose session service resolves the given
// session agents, as main wires it.
func transitionAgentEnv(t *testing.T, agents ...model.AssistantAgent) *asEnv {
	t.Helper()
	e := newASEnv(t)
	d := e.deps(e.loom)
	d.Agents = NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(agents...)}).In(assistant.PlaceSession)
	e.svc = NewAgentSessionService(d)
	return e
}

// startWithAgent applies a start_session action naming agentID.
func (e *asEnv) startWithAgent(t *testing.T, policy string, agentID *uuid.UUID) (*SessionDispatch, error) {
	t.Helper()
	return e.svc.ApplyTransitionAction(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23,
		model.TransitionAction{ID: uuid.New(), ActionType: model.TransitionActionStartSession, SessionPolicy: policy,
			AgentID: agentID, Position: 1}, startPrompt, testMove)
}

// A start_session action that names a session agent starts the session as it:
// loom's create carries the agent's settings and the first prompt its role next
// to the action's own prompt, and the row names the agent.
func TestStartForTransition_RunsAsTheActionsAgent(t *testing.T) {
	agent := qsSessionAgent("implementer")
	agent.Name = "Implementer"
	e := transitionAgentEnv(t, agent)

	d, err := e.startWithAgent(t, model.SessionPolicyNew, &agent.ID)
	if err != nil || d.Outcome != DispatchStarted {
		t.Fatalf("dispatch %+v, err %v", d, err)
	}
	if len(e.loom.created) != 1 {
		t.Fatalf("loom creates = %d, want 1", len(e.loom.created))
	}
	req := e.loom.created[0]
	if req.Model != "opus" || req.Effort != "high" || req.Account != "work" || req.PermissionMode != "auto" ||
		req.MCPServers["weaver"].Env["WEAVER_TOOLSET"] != assistant.ToolSetAgent {
		t.Errorf("create = %+v, want the agent's settings", req)
	}
	role, task := strings.Index(req.Prompt, "## Your role: Implementer"), strings.Index(req.Prompt, "## Task")
	if role < 0 || task < role || !strings.Contains(req.Prompt, "Build it.") || !strings.Contains(req.Prompt[task:], startPrompt) {
		t.Errorf("the first prompt lacks the role section or the action's task:\n%.800s", req.Prompt)
	}
	row := e.sessions.rows[d.RowID]
	if row == nil || row.AgentID == nil || *row.AgentID != agent.ID {
		t.Fatalf("the session row = %+v, want AgentID %s", row, agent.ID)
	}
}

// An action whose agent was deleted after the save fails its start, with the
// agent's id as the key's parameter, before loom is called or a row written.
func TestStartForTransition_AgentGoneFailsTheStart(t *testing.T) {
	e := transitionAgentEnv(t) // no session agent at all
	gone := uuid.New()

	_, err := e.startWithAgent(t, model.SessionPolicyNew, &gone)
	if _, params := model.ErrorKey(err); asKey(err) != "agent_session_agent_unknown" || params["agent"] != gone.String() {
		t.Fatalf("err = %v, want agent_session_agent_unknown naming %s", err, gone)
	}
	if len(e.loom.created) != 0 || len(e.sessions.rows) != 0 || len(e.queue.rows) != 0 {
		t.Errorf("a failed start left loom creates %d, rows %d, queued starts %d", len(e.loom.created), len(e.sessions.rows), len(e.queue.rows))
	}
}

// A start queued behind a closing session keeps the action's agent, for the
// worker's start to run as.
func TestStartForTransition_QueuedStartKeepsTheAgent(t *testing.T) {
	agent := qsSessionAgent("implementer")
	for name, want := range map[string]*uuid.UUID{"an agent": &agent.ID, "no agent": nil} {
		t.Run(name, func(t *testing.T) {
			e := transitionAgentEnv(t, agent)
			e.seed(t, "closing")
			d, err := e.startWithAgent(t, model.SessionPolicyNew, want)
			if err != nil || d.Outcome != DispatchQueued {
				t.Fatalf("dispatch %+v, err %v", d, err)
			}
			q := e.queue.rows[e.item.ID]
			if q == nil || (q.AgentID == nil) != (want == nil) || (want != nil && *q.AgentID != *want) {
				t.Fatalf("queued start %+v, want AgentID %v", q, want)
			}
		})
	}
}

// A start that cannot connect is queued with the action's agent too.
func TestStartForTransition_RetryQueuedStartKeepsTheAgent(t *testing.T) {
	agent := qsSessionAgent("implementer")
	e := transitionAgentEnv(t, agent)
	e.loom.createErr = loom.ErrNotSent
	_, err := e.startWithAgent(t, model.SessionPolicyNew, &agent.ID)
	wantRetryingUntil(t, err, e.now.Add(time.Hour))
	if q := e.queue.rows[e.item.ID]; q == nil || q.AgentID == nil || *q.AgentID != agent.ID {
		t.Fatalf("queued start %+v, want AgentID %s", q, agent.ID)
	}
}

// With reuse_or_new on a live session that runs as no agent, the action's
// agent changes nothing: the session is prompted as it is, and is not started
// again or given the agent.
func TestApplyTransitionAction_ReuseKeepsTheSessionsAgent(t *testing.T) {
	agent := qsSessionAgent("implementer")
	e := transitionAgentEnv(t, agent)
	row := e.seed(t, "Ready")
	created, sent := len(e.loom.created), len(e.loom.sent)

	d, err := e.startWithAgent(t, model.SessionPolicyReuseOrNew, &agent.ID)
	if err != nil || d.Outcome != DispatchPrompted || d.RowID != row.ID {
		t.Fatalf("dispatch %+v, err %v, want the live session prompted", d, err)
	}
	if len(e.loom.created) != created || len(e.loom.sent) != sent+1 {
		t.Errorf("loom creates %d -> %d, sends %d -> %d; want a send only", created, len(e.loom.created), sent, len(e.loom.sent))
	}
	if row.AgentID != nil {
		t.Errorf("the session's AgentID = %v, want nil", row.AgentID)
	}
}
