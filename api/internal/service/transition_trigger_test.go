package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// --- fakes ---

type fakeTriggerActions struct {
	list  []model.TransitionAction
	err   error
	calls int
}

func (f *fakeTriggerActions) ActionsFor(_ context.Context, _ uuid.UUID, _, _ string) ([]model.TransitionAction, error) {
	f.calls++
	return f.list, f.err
}

type fakeTriggerRenderer struct {
	errs  map[uuid.UUID]error
	out   map[uuid.UUID]string
	calls []uuid.UUID
}

func (f *fakeTriggerRenderer) RenderTransitionPrompt(_ context.Context, _ *model.AuthInfo, _ *model.WorkItem,
	action model.TransitionAction, _, _ string) (string, error) {
	f.calls = append(f.calls, action.ID)
	if err := f.errs[action.ID]; err != nil {
		return "", err
	}
	if out, ok := f.out[action.ID]; ok {
		return out, nil
	}
	return "rendered " + action.ID.String(), nil
}

type triggerCall struct {
	ActionID uuid.UUID
	Prompt   string
	Move     ActionMove
	Deadline time.Time
	Canceled bool // the context was already canceled when called
}

type fakeTriggerSessions struct {
	fn    func(ctx context.Context, action model.TransitionAction, prompt string) (*SessionDispatch, error)
	calls []triggerCall
}

func (f *fakeTriggerSessions) ApplyTransitionAction(ctx context.Context, _ *model.AuthInfo, _ string, _ int,
	action model.TransitionAction, prompt string, move ActionMove) (*SessionDispatch, error) {
	dl, _ := ctx.Deadline()
	f.calls = append(f.calls, triggerCall{ActionID: action.ID, Prompt: prompt, Move: move, Deadline: dl, Canceled: ctx.Err() != nil})
	if f.fn != nil {
		return f.fn(ctx, action, prompt)
	}
	return &SessionDispatch{RowID: uuid.New(), Outcome: DispatchPrompted}, nil
}

func (f *fakeTriggerSessions) ids() []uuid.UUID {
	var out []uuid.UUID
	for _, c := range f.calls {
		out = append(out, c.ActionID)
	}
	return out
}

type fakeTriggerRecorder struct {
	inputs []TransitionRunInput
	err    error
}

func (f *fakeTriggerRecorder) RecordRun(_ context.Context, in TransitionRunInput) error {
	f.inputs = append(f.inputs, in)
	return f.err
}

type fakeTriggerStatuses struct {
	err   error
	names map[string]string
	calls int
}

func (f *fakeTriggerStatuses) ListStatuses(_ context.Context, workflowID uuid.UUID) ([]model.WorkflowStatus, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	var out []model.WorkflowStatus
	for name, display := range f.names {
		out = append(out, model.WorkflowStatus{WorkflowID: workflowID, Name: name, DisplayName: display})
	}
	return out, nil
}

// failingTriggerEvents fails every Create.
type failingTriggerEvents struct{ calls int }

func (f *failingTriggerEvents) Create(context.Context, *model.WorkItemEvent) error {
	f.calls++
	return errors.New("events down")
}

// --- harness ---

type triggerTest struct {
	svc      *TransitionTriggerService
	deps     TransitionTriggerDeps
	actions  *fakeTriggerActions
	renderer *fakeTriggerRenderer
	sessions *fakeTriggerSessions
	recorder *fakeTriggerRecorder
	statuses *fakeTriggerStatuses
	events   *mockWorkItemEventRepo
	clock    *time.Time
	info     *model.AuthInfo
	move     TransitionMove
	userID   uuid.UUID
}

func newTriggerTest() *triggerTest {
	u := uuid.New()
	clock := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	tt := &triggerTest{
		actions:  &fakeTriggerActions{},
		renderer: &fakeTriggerRenderer{},
		sessions: &fakeTriggerSessions{},
		recorder: &fakeTriggerRecorder{},
		statuses: &fakeTriggerStatuses{names: map[string]string{"open": "Open", "in_progress": "In Progress", "review": "Review"}},
		events:   newMockWorkItemEventRepo(),
		clock:    &clock,
		userID:   u,
		info:     &model.AuthInfo{UserID: u, Email: "mover@test"},
	}
	item := &model.WorkItem{ID: uuid.New(), ProjectID: uuid.New(), ItemNumber: 7, AssigneeID: &u}
	tt.move = TransitionMove{
		Project:    &model.Project{ID: item.ProjectID, Key: "PROJ"},
		Item:       item,
		WorkflowID: uuid.New(),
		From:       "open",
		To:         "in_progress",
	}
	tt.deps = TransitionTriggerDeps{
		Actions:        tt.actions,
		Renderer:       tt.renderer,
		Sessions:       tt.sessions,
		Recorder:       tt.recorder,
		Events:         tt.events,
		Statuses:       tt.statuses,
		AgentUserEmail: "loom-agent@e2e.test",
		Now:            func() time.Time { return *tt.clock },
	}
	tt.svc = NewTransitionTriggerService(tt.deps)
	return tt
}

// rebuild applies f to the deps and builds the service again.
func (tt *triggerTest) rebuild(f func(d *TransitionTriggerDeps)) {
	f(&tt.deps)
	tt.svc = NewTransitionTriggerService(tt.deps)
}

func (tt *triggerTest) run(ctx context.Context) []model.WorkItemWarning {
	return tt.svc.Run(ctx, tt.info, tt.move)
}

func (tt *triggerTest) itemEvents() []model.WorkItemEvent {
	return tt.events.events[tt.move.Item.ID]
}

// advance moves the test clock forward.
func (tt *triggerTest) advance(d time.Duration) { *tt.clock = tt.clock.Add(d) }

func trigAction(actionType, policy string) model.TransitionAction {
	return model.TransitionAction{ID: uuid.New(), ActionType: actionType, SessionPolicy: policy, Enabled: true}
}

func trigPrompt(policy string) model.TransitionAction {
	return trigAction(model.TransitionActionPromptSession, policy)
}

func (tt *triggerTest) setActions(list ...model.TransitionAction) {
	for i := range list {
		list[i].Position = i
	}
	tt.actions.list = list
}

func wantReason(t *testing.T, ws []model.WorkItemWarning, reason string) model.WorkItemWarning {
	t.Helper()
	if len(ws) != 1 {
		t.Fatalf("warnings = %d, want 1: %+v", len(ws), ws)
	}
	if ws[0].Code != model.WarningTransitionActionFailed {
		t.Fatalf("code = %q", ws[0].Code)
	}
	if ws[0].Params["reason"] != reason {
		t.Fatalf("reason = %q, want %q", ws[0].Params["reason"], reason)
	}
	return ws[0]
}

// --- tests ---

func TestTransitionTrigger_NoActions(t *testing.T) {
	tt := newTriggerTest()
	if ws := tt.run(context.Background()); ws != nil {
		t.Fatalf("warnings = %+v, want nil", ws)
	}
	if tt.actions.calls != 1 {
		t.Fatalf("ActionsFor calls = %d, want 1", tt.actions.calls)
	}
	if len(tt.renderer.calls)+len(tt.sessions.calls)+len(tt.recorder.inputs)+tt.statuses.calls+len(tt.itemEvents()) != 0 {
		t.Fatal("an unconfigured transition made calls besides ActionsFor")
	}
}

func TestTransitionTrigger_ExcludedMovers(t *testing.T) {
	tests := []struct {
		name string
		info func(tt *triggerTest) *model.AuthInfo
	}{
		{"nil info", func(*triggerTest) *model.AuthInfo { return nil }},
		{"user API key assignee", func(tt *triggerTest) *model.AuthInfo {
			return &model.AuthInfo{KeyType: model.KeyTypeUser, UserID: tt.userID}
		}},
		{"system key whose creator is assignee", func(tt *triggerTest) *model.AuthInfo {
			return &model.AuthInfo{KeyType: model.KeyTypeSystem, UserID: tt.userID}
		}},
		{"agent bot", func(tt *triggerTest) *model.AuthInfo {
			return &model.AuthInfo{UserID: tt.userID, Email: "loom-agent@e2e.test"}
		}},
		{"agent bot other case", func(tt *triggerTest) *model.AuthInfo {
			return &model.AuthInfo{UserID: tt.userID, Email: "Loom-Agent@E2E.test"}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTriggerTest()
			tt.setActions(trigPrompt(model.SessionPolicyReuse))
			if ws := tt.svc.Run(context.Background(), tc.info(tt), tt.move); ws != nil {
				t.Fatalf("warnings = %+v, want nil", ws)
			}
			if tt.actions.calls != 0 {
				t.Fatalf("ActionsFor calls = %d, want 0", tt.actions.calls)
			}
		})
	}
}

func TestTransitionTrigger_BotCheckNeedsAConfiguredEmail(t *testing.T) {
	tt := newTriggerTest()
	tt.rebuild(func(d *TransitionTriggerDeps) { d.AgentUserEmail = "" })
	tt.info.Email = ""
	tt.setActions(trigPrompt(model.SessionPolicyReuse))
	if ws := tt.run(context.Background()); ws != nil {
		t.Fatalf("warnings = %+v, want nil", ws)
	}
	if len(tt.sessions.calls) != 1 {
		t.Fatalf("dispatches = %d, want 1: an empty email must not match an unset bot", len(tt.sessions.calls))
	}
}

func TestTransitionTrigger_NotAssignee(t *testing.T) {
	for name, assignee := range map[string]*uuid.UUID{"someone else": func() *uuid.UUID { o := uuid.New(); return &o }(), "nobody": nil} {
		t.Run(name, func(t *testing.T) {
			tt := newTriggerTest()
			tt.move.Item.AssigneeID = assignee
			tt.setActions(trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse))

			w := wantReason(t, tt.run(context.Background()), "transition_action_not_assignee")
			if w.Params["action_number"] != "1" || w.Params["action_count"] != "2" {
				t.Fatalf("params = %+v", w.Params)
			}
			if w.Params["action_id"] != tt.actions.list[0].ID.String() {
				t.Fatalf("action_id = %q, want the first action", w.Params["action_id"])
			}
			if len(tt.renderer.calls) != 0 || len(tt.sessions.calls) != 0 {
				t.Fatal("an action ran for a mover who is not the assignee")
			}
			evs := tt.itemEvents()
			if len(evs) != 1 || evs[0].EventType != "transition_action_failed" {
				t.Fatalf("events = %+v", evs)
			}
			if evs[0].Metadata["reason"] != "transition_action_not_assignee" {
				t.Fatalf("metadata = %+v", evs[0].Metadata)
			}
		})
	}
}

func TestTransitionTrigger_RunsInOrder(t *testing.T) {
	tt := newTriggerTest()
	a1, a2, a3 := trigPrompt(model.SessionPolicyReuse), trigAction(model.TransitionActionEndSession, model.SessionPolicyEnd), trigPrompt(model.SessionPolicyReuseOrNew)
	a1.Position, a2.Position, a3.Position = 0, 2, 5
	tt.actions.list = []model.TransitionAction{a1, a2, a3}
	outcomes := map[uuid.UUID]string{a1.ID: DispatchPrompted, a2.ID: DispatchCloseRequested, a3.ID: DispatchStarted}
	rows := map[uuid.UUID]uuid.UUID{a1.ID: uuid.New(), a2.ID: uuid.New(), a3.ID: uuid.Nil}
	tt.sessions.fn = func(_ context.Context, a model.TransitionAction, _ string) (*SessionDispatch, error) {
		return &SessionDispatch{RowID: rows[a.ID], Outcome: outcomes[a.ID]}, nil
	}

	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	if len(tt.sessions.calls) != 3 {
		t.Fatalf("dispatches = %d", len(tt.sessions.calls))
	}
	for i, a := range []model.TransitionAction{a1, a2, a3} {
		if tt.sessions.calls[i].ActionID != a.ID || tt.sessions.calls[i].Prompt != "rendered "+a.ID.String() {
			t.Fatalf("dispatch %d = %+v", i, tt.sessions.calls[i])
		}
	}

	evs := tt.itemEvents()
	if len(evs) != 3 {
		t.Fatalf("events = %d, want 3", len(evs))
	}
	for i, a := range []model.TransitionAction{a1, a2, a3} {
		ev := evs[i]
		if ev.EventType != "transition_action_run" || ev.Visibility != model.VisibilityInternal || ev.ActorType != model.ActorTypeUser {
			t.Fatalf("event %d = %+v", i, ev)
		}
		if ev.ActorID == nil || *ev.ActorID != tt.userID || ev.ID == uuid.Nil || ev.WorkItemID != tt.move.Item.ID {
			t.Fatalf("event %d actor/ids = %+v", i, ev)
		}
		md := ev.Metadata
		if md["action_number"] != i+1 || md["outcome"] != outcomes[a.ID] || md["action_id"] != a.ID.String() ||
			md["action_type"] != a.ActionType || md["from"] != "open" || md["to"] != "in_progress" ||
			md["from_name"] != "Open" || md["to_name"] != "In Progress" {
			t.Fatalf("event %d metadata = %+v", i, md)
		}
		if rows[a.ID] == uuid.Nil {
			if _, has := md["session_id"]; has {
				t.Fatalf("event %d has a session_id for a nil row: %+v", i, md)
			}
		} else if md["session_id"] != rows[a.ID].String() {
			t.Fatalf("event %d session_id = %v", i, md["session_id"])
		}
	}

	if len(tt.recorder.inputs) != 3 {
		t.Fatalf("RecordRun calls = %d, want 3", len(tt.recorder.inputs))
	}
	for i, a := range []model.TransitionAction{a1, a2, a3} {
		in := tt.recorder.inputs[i]
		if in.Action.ID != a.ID || in.FromStatus != "open" || in.ToStatus != "in_progress" ||
			in.WorkflowID != tt.move.WorkflowID || in.WorkItemID != tt.move.Item.ID || in.TriggeredBy != tt.userID ||
			in.Dispatch == nil || in.Dispatch.Outcome != outcomes[a.ID] {
			t.Fatalf("RecordRun %d = %+v", i, in)
		}
	}
}

func TestTransitionTrigger_StopsOnFirstFailure(t *testing.T) {
	tt := newTriggerTest()
	tt.setActions(trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse))
	second := tt.actions.list[1].ID
	tt.sessions.fn = func(_ context.Context, a model.TransitionAction, _ string) (*SessionDispatch, error) {
		if a.ID == second {
			return nil, errTransitionNoSession()
		}
		return &SessionDispatch{RowID: uuid.New(), Outcome: DispatchPrompted}, nil
	}

	w := wantReason(t, tt.run(context.Background()), "transition_action_no_session")
	if w.Params["action_number"] != "2" || w.Params["action_count"] != "3" ||
		w.Params["from_name"] != "Open" || w.Params["to_name"] != "In Progress" ||
		w.Params["from"] != "open" || w.Params["to"] != "in_progress" ||
		w.Params["action_id"] != second.String() || w.Params["action_type"] != model.TransitionActionPromptSession {
		t.Fatalf("params = %+v", w.Params)
	}
	if len(tt.renderer.calls) != 2 || len(tt.sessions.calls) != 2 {
		t.Fatalf("action 3 ran: renders=%d dispatches=%d", len(tt.renderer.calls), len(tt.sessions.calls))
	}
	evs := tt.itemEvents()
	if len(evs) != 2 || evs[0].EventType != "transition_action_run" || evs[1].EventType != "transition_action_failed" {
		t.Fatalf("events = %+v", evs)
	}
	if evs[1].Metadata["reason"] != "transition_action_no_session" || evs[1].Metadata["action_number"] != 2 {
		t.Fatalf("failed event metadata = %+v", evs[1].Metadata)
	}
	if len(tt.recorder.inputs) != 1 {
		t.Fatalf("RecordRun calls = %d, want only the success", len(tt.recorder.inputs))
	}
}

func TestTransitionTrigger_KeyedReasons(t *testing.T) {
	tests := []struct {
		name string
		key  string // the literal reason the web's locale keys depend on
		err  error
	}{
		{"transition_action_session_active", "transition_action_session_active", errTransitionSessionActive()},
		{"transition_action_no_session", "transition_action_no_session", errTransitionNoSession()},
		{"agent_session_starting", "agent_session_starting", errAgentSessionStarting()},
		{"agent_session_paused", "agent_session_paused", errAgentSessionPaused()},
		{"agent_session_closing", "agent_session_closing", errAgentSessionClosing()},
		{"agent_transition_prompt_too_long", "agent_transition_prompt_too_long", errAgentTransitionPromptTooLong()},
		{"agent_multiple_repos", "agent_multiple_repos", errAgentMultipleRepos(2)},
		{"agent_repo_not_linked", "agent_repo_not_linked", errAgentRepoNotLinked()},
		{"agent_repo_no_workspace", "agent_repo_no_workspace", errAgentRepoNoWorkspace()},
		{"loom_not_configured", "loom_not_configured", errLoomNotConfigured()},
		{"agent_not_assignee", "agent_not_assignee", errAgentNotAssignee()},
		{"keyed with params, wrapped", "agent_transition_prompt_too_long", fmt.Errorf("starting: %w",
			model.NewKeyedError(model.ErrValidation, "agent_transition_prompt_too_long", "too long", map[string]string{"max": "49152"}))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTriggerTest()
			tt.setActions(trigPrompt(model.SessionPolicyReuse))
			tt.sessions.fn = func(context.Context, model.TransitionAction, string) (*SessionDispatch, error) {
				return nil, tc.err
			}
			_, params := model.ErrorKey(tc.err)
			w := wantReason(t, tt.run(context.Background()), tc.key)
			if !reflect.DeepEqual(w.ReasonParams, params) {
				t.Fatalf("ReasonParams = %+v, want %+v", w.ReasonParams, params)
			}
			if len(params) == 0 && w.ReasonParams != nil {
				t.Fatalf("ReasonParams = %+v, want nil", w.ReasonParams)
			}
			// The Activity timeline formats the event with the same params.
			evs := tt.itemEvents()
			if len(evs) != 1 || evs[0].EventType != "transition_action_failed" {
				t.Fatalf("events = %+v", evs)
			}
			got, present := evs[0].Metadata["reason_params"]
			if len(params) == 0 {
				if present {
					t.Fatalf("event reason_params = %+v, want the key omitted", got)
				}
			} else if !reflect.DeepEqual(got, params) {
				t.Fatalf("event reason_params = %+v, want %+v", got, params)
			}
		})
	}
	// The with-params case is not vacuous.
	_, params := model.ErrorKey(errAgentTransitionPromptTooLong())
	if params["max"] != "49152" {
		t.Fatalf("max = %q", params["max"])
	}
}

func TestTransitionTrigger_UnkeyedError(t *testing.T) {
	tt := newTriggerTest()
	tt.setActions(trigPrompt(model.SessionPolicyReuse))
	tt.sessions.fn = func(context.Context, model.TransitionAction, string) (*SessionDispatch, error) {
		return nil, fmt.Errorf("loading repos: %w", errors.New("db down"))
	}
	w := wantReason(t, tt.run(context.Background()), "transition_action_dispatch_failed")
	if w.ReasonParams != nil {
		t.Fatalf("ReasonParams = %+v, want nil", w.ReasonParams)
	}
}

func TestTransitionTrigger_Timeout(t *testing.T) {
	tt := newTriggerTest()
	tt.rebuild(func(d *TransitionTriggerDeps) { d.ActionTimeout = 20 * time.Millisecond })
	tt.setActions(trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse))
	tt.sessions.fn = func(ctx context.Context, _ model.TransitionAction, _ string) (*SessionDispatch, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("minting key: %w", ctx.Err())
	}
	w := wantReason(t, tt.run(context.Background()), "transition_action_timeout")
	if w.Params["action_number"] != "1" || len(tt.sessions.calls) != 1 {
		t.Fatalf("params = %+v, dispatches = %d", w.Params, len(tt.sessions.calls))
	}
}

func TestTransitionTrigger_TimeoutWithUnwrappedError(t *testing.T) {
	// A dependency that swallows the deadline into an unkeyed error of its own
	// is still a timeout: the action's context expired.
	tt := newTriggerTest()
	tt.rebuild(func(d *TransitionTriggerDeps) { d.ActionTimeout = 20 * time.Millisecond })
	tt.setActions(trigPrompt(model.SessionPolicyReuse))
	tt.sessions.fn = func(ctx context.Context, _ model.TransitionAction, _ string) (*SessionDispatch, error) {
		<-ctx.Done()
		return nil, errors.New("loom create failed")
	}
	wantReason(t, tt.run(context.Background()), "transition_action_timeout")
}

func TestTransitionTrigger_BudgetExhausted(t *testing.T) {
	tt := newTriggerTest()
	tt.setActions(trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse))
	tt.sessions.fn = func(context.Context, model.TransitionAction, string) (*SessionDispatch, error) {
		tt.advance(101 * time.Second)
		return &SessionDispatch{RowID: uuid.New(), Outcome: DispatchPrompted}, nil
	}
	w := wantReason(t, tt.run(context.Background()), "transition_action_timeout")
	if w.Params["action_number"] != "2" || len(tt.sessions.calls) != 1 || len(tt.renderer.calls) != 1 {
		t.Fatalf("params = %+v, dispatches = %d, renders = %d", w.Params, len(tt.sessions.calls), len(tt.renderer.calls))
	}
}

func TestTransitionTrigger_StartFloor(t *testing.T) {
	slow := func(tt *triggerTest, first model.TransitionAction) {
		tt.sessions.fn = func(_ context.Context, a model.TransitionAction, _ string) (*SessionDispatch, error) {
			if a.ID == first.ID {
				tt.advance(40 * time.Second)
			}
			return &SessionDispatch{RowID: uuid.New(), Outcome: DispatchPrompted}, nil
		}
	}

	t.Run("a session start is refused below the floor", func(t *testing.T) {
		tt := newTriggerTest()
		first := trigPrompt(model.SessionPolicyReuse)
		tt.setActions(first, trigAction(model.TransitionActionStartSession, model.SessionPolicyNew))
		slow(tt, first)
		w := wantReason(t, tt.run(context.Background()), "transition_action_timeout")
		if w.Params["action_number"] != "2" || len(tt.sessions.calls) != 1 || len(tt.renderer.calls) != 1 {
			t.Fatalf("params = %+v, dispatches = %d", w.Params, len(tt.sessions.calls))
		}
	})

	t.Run("a reuse_or_new prompt is refused below the floor", func(t *testing.T) {
		tt := newTriggerTest()
		first := trigPrompt(model.SessionPolicyReuse)
		tt.setActions(first, trigPrompt(model.SessionPolicyReuseOrNew))
		slow(tt, first)
		wantReason(t, tt.run(context.Background()), "transition_action_timeout")
		if len(tt.sessions.calls) != 1 {
			t.Fatalf("dispatches = %d, want 1", len(tt.sessions.calls))
		}
	})

	t.Run("a reuse prompt takes what remains", func(t *testing.T) {
		tt := newTriggerTest()
		first := trigPrompt(model.SessionPolicyReuse)
		second := trigPrompt(model.SessionPolicyReuse)
		tt.setActions(first, second)
		slow(tt, first)
		if ws := tt.run(context.Background()); len(ws) != 0 {
			t.Fatalf("warnings = %+v", ws)
		}
		if len(tt.sessions.calls) != 2 {
			t.Fatalf("dispatches = %d, want 2", len(tt.sessions.calls))
		}
		left := time.Until(tt.sessions.calls[1].Deadline)
		if left < 59*time.Second || left > 61*time.Second {
			t.Fatalf("deadline is %v away, want about 60s", left)
		}
	})
}

func TestTransitionTrigger_DefaultAndCappedTimeout(t *testing.T) {
	deadline := func(timeout time.Duration) time.Duration {
		tt := newTriggerTest()
		tt.rebuild(func(d *TransitionTriggerDeps) { d.ActionTimeout = timeout })
		tt.setActions(trigPrompt(model.SessionPolicyReuse))
		if ws := tt.run(context.Background()); len(ws) != 0 {
			t.Fatalf("warnings = %+v", ws)
		}
		return time.Until(tt.sessions.calls[0].Deadline)
	}
	within := func(got, want time.Duration) bool { return got > want-time.Second && got <= want }
	if got := deadline(0); !within(got, defaultTransitionActionTimeout) {
		t.Fatalf("zero timeout gave a deadline %v away, want the default %v", got, defaultTransitionActionTimeout)
	}
	if got := deadline(-time.Second); !within(got, defaultTransitionActionTimeout) {
		t.Fatalf("negative timeout gave a deadline %v away, want the default", got)
	}
	if got := deadline(time.Hour); !within(got, transitionTriggerBudget) {
		t.Fatalf("an hour's timeout gave a deadline %v away, want the %v budget", got, transitionTriggerBudget)
	}
}

func TestTransitionTrigger_DetachedFromRequest(t *testing.T) {
	tt := newTriggerTest()
	tt.setActions(trigPrompt(model.SessionPolicyReuse))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if ws := tt.run(ctx); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	if len(tt.sessions.calls) != 1 || tt.sessions.calls[0].Canceled {
		t.Fatalf("dispatch calls = %+v, want one with a live context", tt.sessions.calls)
	}
	evs := tt.itemEvents()
	if len(evs) != 1 || evs[0].EventType != "transition_action_run" {
		t.Fatalf("events = %+v", evs)
	}
	if len(tt.recorder.inputs) != 1 {
		t.Fatalf("RecordRun calls = %d", len(tt.recorder.inputs))
	}
}

func TestTransitionTrigger_RenderErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		reason string
		params map[string]string
	}{
		{"keyed", errTransitionPromptTooLarge(agentMaxTransitionPrompt), "transition_action_prompt_too_large", nil},
		{"unkeyed", errors.New("loading the item"), "transition_action_dispatch_failed", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTriggerTest()
			tt.setActions(trigPrompt(model.SessionPolicyReuse))
			tt.renderer.errs = map[uuid.UUID]error{tt.actions.list[0].ID: tc.err}
			w := wantReason(t, tt.run(context.Background()), tc.reason)
			_, want := model.ErrorKey(tc.err)
			if !reflect.DeepEqual(w.ReasonParams, want) {
				t.Fatalf("ReasonParams = %+v, want %+v", w.ReasonParams, want)
			}
			if len(tt.sessions.calls) != 0 || len(tt.recorder.inputs) != 0 {
				t.Fatal("a render failure still dispatched or recorded")
			}
		})
	}
}

func TestTransitionTrigger_EmptyPromptPassesThrough(t *testing.T) {
	tt := newTriggerTest()
	end := trigAction(model.TransitionActionEndSession, model.SessionPolicyEnd)
	tt.setActions(end)
	tt.renderer.out = map[uuid.UUID]string{end.ID: ""}
	tt.sessions.fn = func(context.Context, model.TransitionAction, string) (*SessionDispatch, error) {
		return &SessionDispatch{RowID: uuid.New(), Outcome: DispatchCloseRequested}, nil
	}
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	if len(tt.sessions.calls) != 1 || tt.sessions.calls[0].Prompt != "" {
		t.Fatalf("dispatch calls = %+v", tt.sessions.calls)
	}
	evs := tt.itemEvents()
	if len(evs) != 1 || evs[0].Metadata["outcome"] != DispatchCloseRequested {
		t.Fatalf("events = %+v", evs)
	}
	if len(tt.recorder.inputs) != 1 || tt.recorder.inputs[0].Dispatch == nil ||
		tt.recorder.inputs[0].Dispatch.Outcome != DispatchCloseRequested {
		t.Fatalf("RecordRun inputs = %+v", tt.recorder.inputs)
	}
}

func TestTransitionTrigger_RecorderErrorIsNotAWarning(t *testing.T) {
	tt := newTriggerTest()
	tt.setActions(trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse))
	tt.recorder.err = errors.New("db down")
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	evs := tt.itemEvents()
	if len(evs) != 2 || evs[0].EventType != "transition_action_run" || evs[1].EventType != "transition_action_run" {
		t.Fatalf("events = %+v", evs)
	}
}

func TestTransitionTrigger_EventErrorIsNotReturned(t *testing.T) {
	tt := newTriggerTest()
	events := &failingTriggerEvents{}
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Events = events })
	tt.setActions(trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse))
	second := tt.actions.list[1].ID
	tt.sessions.fn = func(_ context.Context, a model.TransitionAction, _ string) (*SessionDispatch, error) {
		if a.ID == second {
			return nil, errTransitionNoSession()
		}
		return &SessionDispatch{RowID: uuid.New(), Outcome: DispatchPrompted}, nil
	}
	wantReason(t, tt.run(context.Background()), "transition_action_no_session")
	if events.calls != 2 {
		t.Fatalf("Events.Create calls = %d, want 2", events.calls)
	}
}

func TestTransitionTrigger_LookupError(t *testing.T) {
	tt := newTriggerTest()
	tt.actions.err = errors.New("db down")
	w := wantReason(t, tt.run(context.Background()), "transition_action_lookup_failed")
	if w.Params["from"] != "open" || w.Params["to"] != "in_progress" {
		t.Fatalf("params = %+v", w.Params)
	}
	for _, k := range []string{"action_id", "action_type", "action_number", "action_count"} {
		if _, has := w.Params[k]; has {
			t.Fatalf("params has %q: %+v", k, w.Params)
		}
	}
	if w.ReasonParams != nil {
		t.Fatalf("ReasonParams = %+v, want nil", w.ReasonParams)
	}
	if len(tt.sessions.calls) != 0 {
		t.Fatal("dispatched after a lookup failure")
	}
}

func TestTransitionTrigger_DisplayNameFallback(t *testing.T) {
	fail := func(tt *triggerTest) model.WorkItemWarning {
		tt.setActions(trigPrompt(model.SessionPolicyReuse))
		tt.sessions.fn = func(context.Context, model.TransitionAction, string) (*SessionDispatch, error) {
			return nil, errTransitionNoSession()
		}
		return wantReason(t, tt.run(context.Background()), "transition_action_no_session")
	}

	t.Run("ListStatuses errors", func(t *testing.T) {
		tt := newTriggerTest()
		tt.statuses.err = errors.New("db down")
		w := fail(tt)
		if w.Params["from_name"] != "open" || w.Params["to_name"] != "in_progress" {
			t.Fatalf("params = %+v", w.Params)
		}
	})

	t.Run("the list lacks a status", func(t *testing.T) {
		tt := newTriggerTest()
		delete(tt.statuses.names, "in_progress")
		w := fail(tt)
		if w.Params["from_name"] != "Open" || w.Params["to_name"] != "in_progress" {
			t.Fatalf("params = %+v", w.Params)
		}
	})

	t.Run("a blank display name falls back", func(t *testing.T) {
		tt := newTriggerTest()
		tt.statuses.names["open"] = ""
		w := fail(tt)
		if w.Params["from_name"] != "open" {
			t.Fatalf("params = %+v", w.Params)
		}
	})
}

func TestTransitionTrigger_StatusesLoadedOnce(t *testing.T) {
	tt := newTriggerTest()
	tt.setActions(trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse))
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	if tt.statuses.calls != 1 {
		t.Fatalf("ListStatuses calls = %d, want 1", tt.statuses.calls)
	}
}

func TestTransitionTrigger_StatusesLoadedOnceAfterError(t *testing.T) {
	tt := newTriggerTest()
	tt.statuses.err = errors.New("db down")
	tt.setActions(trigPrompt(model.SessionPolicyReuse), trigPrompt(model.SessionPolicyReuse))
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	if tt.statuses.calls != 1 {
		t.Fatalf("ListStatuses calls = %d, want 1 even after an error", tt.statuses.calls)
	}
}

func TestTransitionTrigger_NowDefaultsToTheWallClock(t *testing.T) {
	tt := newTriggerTest()
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Now = nil })
	tt.setActions(trigPrompt(model.SessionPolicyReuse))
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	if len(tt.sessions.calls) != 1 {
		t.Fatalf("dispatches = %d, want 1", len(tt.sessions.calls))
	}
}

// --- run_agent ---

type fakeTriggerRuns struct {
	calls     []AssistantRunEnqueue
	deadlines []time.Time
	outcome   string
	runID     uuid.UUID
	err       error
}

func (f *fakeTriggerRuns) Enqueue(ctx context.Context, _ *model.AuthInfo, in AssistantRunEnqueue) (string, uuid.UUID, error) {
	f.calls = append(f.calls, in)
	dl, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, dl)
	if f.err != nil {
		return "", uuid.Nil, f.err
	}
	return f.outcome, f.runID, nil
}

func trigSkill(prompt string) model.TransitionAction {
	a := trigAction(model.TransitionActionRunAgent, model.SessionPolicyItemChat)
	skill := "triage"
	a.SkillName = &skill
	if prompt != "" {
		a.Prompt = &prompt
	}
	return a
}

func TestTransitionTrigger_AssistantSkillEnqueues(t *testing.T) {
	tt := newTriggerTest()
	runs := &fakeTriggerRuns{outcome: model.AssistantRunOutcomeQueued, runID: uuid.New()}
	tt.svc.SetAssistantRuns(runs)
	a := trigSkill("focus on {{priority}}")
	tt.renderer.out = map[uuid.UUID]string{a.ID: "focus on high"}
	tt.setActions(trigPrompt(model.SessionPolicyReuse), a)
	tt.sessions.fn = nil

	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v, want none", ws)
	}
	if len(runs.calls) != 1 {
		t.Fatalf("Enqueue calls = %d, want 1", len(runs.calls))
	}
	got := runs.calls[0]
	if got.Extra != "focus on high" || got.ActionNumber != 2 || got.Action.ID != a.ID ||
		got.Item != tt.move.Item || got.From != "open" || got.To != "in_progress" ||
		got.FromName != "Open" || got.ToName != "In Progress" {
		t.Fatalf("Enqueue input = %+v", got)
	}
	// Only the prompt_session action reached the session executor and the recorder.
	if ids := tt.sessions.ids(); len(ids) != 1 || ids[0] == a.ID {
		t.Fatalf("session dispatches = %v, want the prompt action only", ids)
	}
	if len(tt.recorder.inputs) != 1 {
		t.Fatalf("RecordRun calls = %d, want 1 (the prompt action)", len(tt.recorder.inputs))
	}
	var runEvents []model.WorkItemEvent
	for _, e := range tt.itemEvents() {
		if e.EventType == transitionActionRunEvent && e.Metadata["action_id"] == a.ID.String() {
			runEvents = append(runEvents, e)
		}
	}
	if len(runEvents) != 1 {
		t.Fatalf("run events for the skill action = %d, want 1", len(runEvents))
	}
	md := runEvents[0].Metadata
	if md["outcome"] != "queued" || md["run_id"] != runs.runID.String() || md["action_number"] != 2 {
		t.Fatalf("event metadata = %+v", md)
	}
}

func TestTransitionTrigger_AssistantSkillOnlyAction(t *testing.T) {
	tt := newTriggerTest()
	runs := &fakeTriggerRuns{outcome: model.AssistantRunOutcomeQueued, runID: uuid.New()}
	tt.svc.SetAssistantRuns(runs)
	tt.setActions(trigSkill(""))
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	if len(tt.sessions.calls) != 0 || len(tt.recorder.inputs) != 0 {
		t.Fatal("a skill action reached the session executor or RecordRun")
	}
	if len(runs.calls) != 1 || runs.calls[0].ActionNumber != 1 {
		t.Fatalf("Enqueue calls = %+v", runs.calls)
	}
}

// A run_agent action late in a move gets only what is left of the move's
// budget, as a session action does, not the whole action timeout.
func TestTransitionTrigger_AssistantSkillTakesWhatRemains(t *testing.T) {
	tt := newTriggerTest()
	runs := &fakeTriggerRuns{outcome: model.AssistantRunOutcomeQueued, runID: uuid.New()}
	tt.svc.SetAssistantRuns(runs)
	tt.setActions(trigPrompt(model.SessionPolicyReuse), trigSkill(""))
	tt.sessions.fn = func(context.Context, model.TransitionAction, string) (*SessionDispatch, error) {
		tt.advance(90 * time.Second)
		return &SessionDispatch{RowID: uuid.New(), Outcome: DispatchPrompted}, nil
	}
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	if len(runs.deadlines) != 1 {
		t.Fatalf("Enqueue calls = %d, want 1", len(runs.deadlines))
	}
	left := time.Until(runs.deadlines[0])
	if left <= 9*time.Second || left > 10*time.Second {
		t.Fatalf("Enqueue's deadline is %v away, want what remains of the budget, 10s", left)
	}
}

func TestTransitionTrigger_AssistantSkillWithoutRunsFails(t *testing.T) {
	tt := newTriggerTest()
	tt.setActions(trigSkill(""))
	wantReason(t, tt.run(context.Background()), "assistant_unavailable")
	if len(tt.sessions.calls) != 0 {
		t.Fatal("the session executor was called")
	}
}

// A run_agent action with no skill goes to the queue as well, never to the
// session executor, and an agent turned off since the save becomes the
// warning's reason with its key.
func TestTransitionTrigger_RunAgentActionNeverReachesTheSessionExecutor(t *testing.T) {
	tt := newTriggerTest()
	reason := model.NewKeyedError(model.ErrValidation, "transition_action_agent_not_unattended", "off", map[string]string{"agent": "reader-bot"})
	runs := &fakeTriggerRuns{err: reason}
	tt.svc.SetAssistantRuns(runs)
	a := trigAction(model.TransitionActionRunAgent, model.SessionPolicyItemChat)
	prompt := "look at {{title}}"
	a.Prompt = &prompt
	tt.setActions(a)
	ws := tt.run(context.Background())
	wantReason(t, ws, "transition_action_agent_not_unattended")
	if ws[0].ReasonParams["agent"] != "reader-bot" {
		t.Fatalf("reason params = %v", ws[0].ReasonParams)
	}
	if len(runs.calls) != 1 || runs.calls[0].Action.ID != a.ID {
		t.Fatalf("Enqueue calls = %+v", runs.calls)
	}
	if len(tt.sessions.calls) != 0 || len(tt.recorder.inputs) != 0 {
		t.Fatal("a run_agent action reached the session executor or RecordRun")
	}
}

func TestTransitionTrigger_AssistantSkillEnqueueErrorBecomesReason(t *testing.T) {
	tt := newTriggerTest()
	runs := &fakeTriggerRuns{err: errTransitionActionNeedsAdmin}
	tt.svc.SetAssistantRuns(runs)
	tt.setActions(trigSkill(""))
	wantReason(t, tt.run(context.Background()), "transition_action_needs_admin")
	var failed int
	for _, e := range tt.itemEvents() {
		if e.EventType == transitionActionFailedEvent && e.Metadata["reason"] == "transition_action_needs_admin" {
			failed++
		}
	}
	if failed != 1 {
		t.Fatalf("failed events = %d, want 1: %+v", failed, tt.itemEvents())
	}
}

// eventsOfType is the item's events of the given type.
func (tt *triggerTest) eventsOfType(eventType string) []model.WorkItemEvent {
	var out []model.WorkItemEvent
	for _, e := range tt.itemEvents() {
		if e.EventType == eventType {
			out = append(out, e)
		}
	}
	return out
}

// A run already queued for the item comes back with no run ID: the move
// succeeds, and neither its event nor its server-log entry names a run.
func TestTransitionTrigger_AssistantSkillAlreadyQueued(t *testing.T) {
	tt := newTriggerTest()
	act := &fakeActivity{}
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Log = act })
	tt.svc.SetAssistantRuns(&fakeTriggerRuns{outcome: model.AssistantRunOutcomeAlreadyQueued})
	tt.setActions(trigSkill(""))
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v, want none", ws)
	}
	runs := tt.eventsOfType(transitionActionRunEvent)
	if len(runs) != 1 || len(tt.eventsOfType(transitionActionFailedEvent)) != 0 {
		t.Fatalf("events = %+v, want one run event", tt.itemEvents())
	}
	if runs[0].Metadata["outcome"] != model.AssistantRunOutcomeAlreadyQueued {
		t.Fatalf("event metadata = %+v", runs[0].Metadata)
	}
	if _, ok := runs[0].Metadata["run_id"]; ok {
		t.Fatalf("event metadata = %+v, want no run_id", runs[0].Metadata)
	}
	e := act.only(t, "transition.run_agent")
	if _, ok := e.Metadata["run_id"]; ok || e.Outcome != model.ServerLogOutcomeOK {
		t.Fatalf("entry = %+v, want an ok entry with no run_id", e)
	}
}

// An Enqueue failure with no key is a dispatch failure, and one that is the
// deadline is a timeout; either way the action has a failed event and no run
// event.
func TestTransitionTrigger_AssistantSkillUnkeyedEnqueueErrors(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		reason string
	}{
		{"an unkeyed error", errors.New("boom"), "transition_action_dispatch_failed"},
		{"the deadline", context.DeadlineExceeded, "transition_action_timeout"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tt := newTriggerTest()
			tt.svc.SetAssistantRuns(&fakeTriggerRuns{err: tc.err})
			tt.setActions(trigSkill(""))
			wantReason(t, tt.run(context.Background()), tc.reason)
			failed := tt.eventsOfType(transitionActionFailedEvent)
			if len(failed) != 1 || failed[0].Metadata["reason"] != tc.reason {
				t.Fatalf("failed events = %+v, want one with reason %q", failed, tc.reason)
			}
			if n := len(tt.eventsOfType(transitionActionRunEvent)); n != 0 {
				t.Fatalf("run events = %d, want none", n)
			}
		})
	}
}

// recordingRecorder passes each run to the real recorder and keeps the input.
type recordingRecorder struct {
	inner  TriggerRecorder
	inputs []TransitionRunInput
}

func (r *recordingRecorder) RecordRun(ctx context.Context, in TransitionRunInput) error {
	r.inputs = append(r.inputs, in)
	return r.inner.RecordRun(ctx, in)
}

// A move that ends the session and starts a new one: the end requests the
// close and the start queues behind it. Both are recorded runs; neither
// warns, and the queued one leaves nothing for the output service to collect.
func TestTransitionTrigger_EndThenStartQueues(t *testing.T) {
	tt := newTriggerTest()
	runs := newToFakeRuns()
	rec := &recordingRecorder{inner: NewTransitionOutputService(TransitionOutputDeps{Runs: runs})}
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Recorder = rec })
	end := trigAction(model.TransitionActionEndSession, model.SessionPolicyEnd)
	start := trigAction(model.TransitionActionStartSession, model.SessionPolicyNew)
	start.PostOutputAsComment = true
	tt.setActions(end, start)
	closing := uuid.New()
	tt.sessions.fn = func(_ context.Context, a model.TransitionAction, _ string) (*SessionDispatch, error) {
		if a.ID == end.ID {
			return &SessionDispatch{RowID: closing, Outcome: DispatchCloseRequested}, nil
		}
		return &SessionDispatch{RowID: closing, Outcome: DispatchQueued}, nil
	}

	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}

	evs := tt.itemEvents()
	if len(evs) != 2 || evs[0].EventType != "transition_action_run" || evs[1].EventType != "transition_action_run" ||
		evs[0].Metadata["outcome"] != DispatchCloseRequested || evs[1].Metadata["outcome"] != DispatchQueued {
		t.Fatalf("events = %+v", evs)
	}
	if len(tt.sessions.calls) != 2 {
		t.Fatalf("dispatches = %d, want 2", len(tt.sessions.calls))
	}
	for i, c := range tt.sessions.calls {
		want := ActionMove{WorkflowID: tt.move.WorkflowID, From: "open", To: "in_progress",
			FromName: "Open", ToName: "In Progress", ActionNumber: i + 1}
		if c.Move != want {
			t.Errorf("action %d move = %+v, want %+v", i+1, c.Move, want)
		}
	}
	if len(rec.inputs) != 2 || rec.inputs[1].Dispatch == nil || rec.inputs[1].Dispatch.Outcome != DispatchQueued {
		t.Fatalf("RecordRun inputs = %+v", rec.inputs)
	}
	if len(runs.created) != 0 {
		t.Fatalf("stored runs = %d, want 0", len(runs.created))
	}
}

// A start queued to retry was cut by the action's own deadline as often as not:
// the move reports the retry, not a timeout.
func TestTransitionTrigger_RetryingWinsOverTimeout(t *testing.T) {
	tt := newTriggerTest()
	tt.rebuild(func(d *TransitionTriggerDeps) { d.ActionTimeout = 20 * time.Millisecond })
	until := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	tt.setActions(trigAction(model.TransitionActionStartSession, model.SessionPolicyNew))
	tt.sessions.fn = func(ctx context.Context, _ model.TransitionAction, _ string) (*SessionDispatch, error) {
		<-ctx.Done()
		return nil, errQueuedStartRetrying(until)
	}

	w := wantReason(t, tt.run(context.Background()), reasonQueuedStartRetrying)
	if got := w.ReasonParams["until"]; got != until.Format(time.RFC3339) {
		t.Errorf("until = %q, want %q", got, until.Format(time.RFC3339))
	}
	evs := tt.itemEvents()
	if len(evs) != 1 || evs[0].EventType != transitionActionFailedEvent || evs[0].Metadata["reason"] != reasonQueuedStartRetrying {
		t.Fatalf("events = %+v", evs)
	}
	params, _ := evs[0].Metadata["reason_params"].(map[string]string)
	if params["until"] != until.Format(time.RFC3339) {
		t.Errorf("event reason_params = %v", evs[0].Metadata["reason_params"])
	}
}

func TestTransitionTrigger_QueuedRunRecordsWaitingFor(t *testing.T) {
	tt := newTriggerTest()
	tt.setActions(trigAction(model.TransitionActionStartSession, model.SessionPolicyReuseOrNew))
	tt.sessions.fn = func(context.Context, model.TransitionAction, string) (*SessionDispatch, error) {
		return &SessionDispatch{RowID: uuid.New(), Outcome: DispatchQueued, QueuedFor: model.AgentQueuedStartWaitReady}, nil
	}
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	evs := tt.itemEvents()
	if len(evs) != 1 || evs[0].Metadata["outcome"] != DispatchQueued || evs[0].Metadata["waiting_for"] != "ready" {
		t.Fatalf("events = %+v", evs)
	}
}

// --- server log entries ---

type triggerCtxKey struct{}

func TestTransitionTrigger_RecordsEachActionOutcome(t *testing.T) {
	tt := newTriggerTest()
	act := &fakeActivity{}
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Log = act })
	start := trigAction(model.TransitionActionStartSession, model.SessionPolicyNew)
	prompt := trigPrompt(model.SessionPolicyReuse)
	tt.setActions(start, prompt)
	rowID := uuid.New()
	tt.sessions.fn = func(_ context.Context, a model.TransitionAction, _ string) (*SessionDispatch, error) {
		if a.ID == prompt.ID {
			return nil, errTransitionNoSession()
		}
		return &SessionDispatch{RowID: rowID, Outcome: DispatchStarted}, nil
	}
	wantReason(t, tt.run(context.Background()), "transition_action_no_session")

	if n := len(act.all()); n != 2 {
		t.Fatalf("entries = %d, want 2: %+v", n, act.all())
	}
	ok := act.only(t, "transition.start_session")
	if ok.Kind != model.ServerLogKindAction || ok.Trigger != model.ServerLogTriggerTransition ||
		ok.Outcome != model.ServerLogOutcomeOK || ok.ErrorKey != "" {
		t.Fatalf("start_session = %+v", ok)
	}
	if ok.SessionID == nil || *ok.SessionID != rowID {
		t.Fatalf("start_session SessionID = %v, want %v", ok.SessionID, rowID)
	}
	if ok.Metadata["outcome"] != DispatchStarted || ok.Metadata["from"] != "open" || ok.Metadata["to"] != "in_progress" ||
		ok.Metadata["action_number"] != 1 {
		t.Fatalf("start_session metadata = %+v", ok.Metadata)
	}
	bad := act.only(t, "transition.prompt_session")
	if bad.Outcome != model.ServerLogOutcomeError || bad.ErrorKey != "transition_action_no_session" || bad.Trigger != model.ServerLogTriggerTransition ||
		bad.Metadata["action_number"] != 2 {
		t.Fatalf("prompt_session = %+v", bad)
	}
	for _, e := range []model.ServerLogEntry{ok, bad} {
		if e.WorkItemID == nil || *e.WorkItemID != tt.move.Item.ID {
			t.Fatalf("%s WorkItemID = %v, want the item", e.Name, e.WorkItemID)
		}
		if e.ActorType != model.ServerLogActorUser || e.UserID == nil || *e.UserID != tt.userID || e.UserEmail != "mover@test" {
			t.Fatalf("%s actor = %+v", e.Name, e)
		}
		if e.NamespaceID != nil || e.NamespaceSlug != "" {
			t.Fatalf("%s set a namespace: the resolver derives it", e.Name)
		}
	}
}

func TestTransitionTrigger_RecordsEvenWhenEventWriteFails(t *testing.T) {
	tt := newTriggerTest()
	act := &fakeActivity{}
	events := &failingTriggerEvents{}
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Log, d.Events = act, events })
	tt.setActions(trigPrompt(model.SessionPolicyReuse))
	tt.run(context.Background())
	if events.calls != 1 {
		t.Fatalf("Events.Create calls = %d, want 1", events.calls)
	}
	if e := act.only(t, "transition.prompt_session"); e.Outcome != model.ServerLogOutcomeOK {
		t.Fatalf("entry = %+v", e)
	}
}

func TestTransitionTrigger_SkillActionRecordsRunID(t *testing.T) {
	tt := newTriggerTest()
	act := &fakeActivity{}
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Log = act })
	runID := uuid.New()
	tt.svc.SetAssistantRuns(&fakeTriggerRuns{outcome: model.AssistantRunOutcomeQueued, runID: runID})
	tt.setActions(trigSkill("secret prompt text"))
	if ws := tt.run(context.Background()); len(ws) != 0 {
		t.Fatalf("warnings = %+v", ws)
	}
	e := act.only(t, "transition.run_agent")
	if e.Metadata["run_id"] != runID.String() || e.Metadata["outcome"] != model.AssistantRunOutcomeQueued || e.Outcome != model.ServerLogOutcomeOK {
		t.Fatalf("entry = %+v", e)
	}
	for k, v := range e.Metadata {
		if s, ok := v.(string); ok && strings.Contains(s, "secret prompt") {
			t.Fatalf("metadata %q carries prompt text", k)
		}
	}
}

func TestTransitionTrigger_EntryCarriesRequestContext(t *testing.T) {
	tt := newTriggerTest()
	act := &fakeActivity{}
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Log = act })
	tt.setActions(trigPrompt(model.SessionPolicyReuse))
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), triggerCtxKey{}, "req-1"))
	defer cancel()
	tt.run(ctx)
	if len(act.all()) != 1 {
		t.Fatalf("entries = %+v", act.all())
	}
	if got := act.ctxOf(0).Value(triggerCtxKey{}); got != "req-1" {
		t.Fatalf("ctx value = %v, want req-1", got)
	}
}

func TestTransitionTrigger_LoomRejectionTextNeverReachesTheLog(t *testing.T) {
	tt := newTriggerTest()
	act := &fakeActivity{}
	tt.rebuild(func(d *TransitionTriggerDeps) { d.Log = act })
	tt.setActions(trigAction(model.TransitionActionStartSession, model.SessionPolicyNew))
	tt.sessions.fn = func(context.Context, model.TransitionAction, string) (*SessionDispatch, error) {
		return nil, errLoomRejected(400, "SECRET loom text")
	}
	wantReason(t, tt.run(context.Background()), "loom_rejected")

	e := act.only(t, "transition.start_session")
	if e.ErrorKey != "loom_rejected" || e.Outcome != model.ServerLogOutcomeError {
		t.Fatalf("entry = %+v", e)
	}
	assertEntryHasNoText(t, e, "SECRET loom text")
	evs := tt.itemEvents()
	if len(evs) != 1 {
		t.Fatalf("events = %+v", evs)
	}
	if params, _ := evs[0].Metadata["reason_params"].(map[string]string); params["message"] != "SECRET loom text" {
		t.Fatalf("the item event lost its params: %+v", evs[0].Metadata)
	}
}
