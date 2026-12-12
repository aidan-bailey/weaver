package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// qsStartCall is one call of the fake starter.
type qsStartCall struct {
	info       model.AuthInfo
	projectKey string
	itemNumber int
	in         StartAgentInput
}

// qsStarter records its calls and returns err, or a new session row.
type qsStarter struct {
	calls   []qsStartCall
	err     error
	row     *model.LoomSession
	onStart func() // runs inside each call, before it returns
}

func (f *qsStarter) Start(_ context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput) (*model.LoomSession, error) {
	f.calls = append(f.calls, qsStartCall{info: *info, projectKey: projectKey, itemNumber: itemNumber, in: in})
	if f.onStart != nil {
		f.onStart()
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.row, nil
}

// qsItems is the work items by ID; an ID in errs fails its lookup.
type qsItems struct {
	byID map[uuid.UUID]*model.WorkItem
	errs map[uuid.UUID]error
}

func (f *qsItems) GetByID(_ context.Context, id uuid.UUID) (*model.WorkItem, error) {
	if err := f.errs[id]; err != nil {
		return nil, err
	}
	if it := f.byID[id]; it != nil {
		return it, nil
	}
	return nil, model.ErrNotFound
}

// qsFaults is a queue whose Delete or Fail returns an error while it is set.
type qsFaults struct {
	*asFakeQueue
	deleteErr, failErr error
}

func (f *qsFaults) Delete(ctx context.Context, id uuid.UUID) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	return f.asFakeQueue.Delete(ctx, id)
}

func (f *qsFaults) Fail(ctx context.Context, id uuid.UUID, key string, at time.Time) error {
	if f.failErr != nil {
		return f.failErr
	}
	return f.asFakeQueue.Fail(ctx, id, key, at)
}

// qsClaimLost is a queue another worker always claims first.
type qsClaimLost struct{ *asFakeQueue }

func (qsClaimLost) Claim(context.Context, uuid.UUID, time.Time) (bool, error) { return false, nil }

// qsTest is a queued start waiting on an ended session, for an item still in
// the status the move put it in, with an active mover.
type qsTest struct {
	t        *testing.T
	now      time.Time
	queue    *asFakeQueue
	queueDep AgentQueuedStartRepository // what the service gets; the queue unless a case swaps it
	sessions *asFakeSessions
	starter  *qsStarter
	items    *qsItems
	projects *asFakeProjects
	users    *asFakeUsers
	recorder *fakeTriggerRecorder
	events   *mockWorkItemEventRepo
	project  *model.Project
	mover    *model.User
	item     *model.WorkItem
	old      *model.LoomSession
	q        *model.AgentQueuedStart
	started  *model.LoomSession // what the starter returns
}

func newQSTest(t *testing.T) *qsTest {
	t.Helper()
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	x := &qsTest{t: t, now: now}
	x.queue = &asFakeQueue{rows: map[uuid.UUID]*model.AgentQueuedStart{}}
	x.queueDep = x.queue
	x.sessions = &asFakeSessions{rows: map[uuid.UUID]*model.LoomSession{}, clock: func() time.Time { return now }}
	x.project = &model.Project{ID: uuid.New(), Key: "PROJ"}
	x.projects = &asFakeProjects{byKey: map[string]*model.Project{"PROJ": x.project}}
	x.mover = &model.User{ID: uuid.New(), Email: "mover@example.com", GlobalRole: model.RoleUser, IsActive: true}
	x.users = &asFakeUsers{byEmail: map[string]*model.User{x.mover.Email: x.mover}}
	x.item, x.old, x.q = x.addRow(1, "design")
	x.items = &qsItems{byID: map[uuid.UUID]*model.WorkItem{x.item.ID: x.item}, errs: map[uuid.UUID]error{}}
	x.started = &model.LoomSession{ID: uuid.New(), WorkItemID: x.item.ID}
	x.starter = &qsStarter{row: x.started}
	x.recorder = &fakeTriggerRecorder{}
	x.events = newMockWorkItemEventRepo()
	return x
}

// addRow adds an item in status with a session that closed a minute ago and a
// queued start behind it, created age ago.
func (x *qsTest) addRow(number int, status string) (*model.WorkItem, *model.LoomSession, *model.AgentQueuedStart) {
	item := &model.WorkItem{ID: uuid.New(), ProjectID: x.project.ID, ItemNumber: number, Status: status}
	ended := x.now.Add(-time.Minute)
	step := model.LoomCloseStepClosed
	old := &model.LoomSession{ID: uuid.New(), WorkItemID: item.ID, StartedBy: &x.mover.ID,
		CreatedAt: x.now.Add(-time.Hour), EndedAt: &ended, CloseRequestedAt: &ended, CloseStep: &step}
	x.sessions.rows[old.ID] = old
	actionID := uuid.New()
	wf := uuid.New()
	q := &model.AgentQueuedStart{
		ID: uuid.New(), WorkItemID: item.ID, AfterSessionID: &old.ID,
		Prompt: "Design " + fmt.Sprint(number), PostOutput: true,
		ActionID: &actionID, ActionType: model.TransitionActionStartSession, ActionPosition: 1, ActionNumber: 2,
		WorkflowID: &wf, FromStatus: "triage", ToStatus: "design", FromName: "Triage", ToName: "Design",
		RequestedBy: x.mover.ID, State: model.AgentQueuedStartQueued,
		CreatedAt: x.now.Add(-time.Duration(10-number) * time.Minute), UpdatedAt: x.now.Add(-time.Minute),
	}
	x.queue.rows[item.ID] = q
	if x.items != nil {
		x.items.byID[item.ID] = item
	}
	return item, old, q
}

func (x *qsTest) service() *QueuedStartService {
	return NewQueuedStartService(QueuedStartDeps{
		Queue: x.queueDep, Sessions: x.sessions, Starter: x.starter, Items: x.items, Projects: x.projects,
		Users: x.users, Recorder: x.recorder, Events: x.events, Now: func() time.Time { return x.now },
	})
}

func (x *qsTest) advance() {
	x.t.Helper()
	if err := x.service().Advance(context.Background()); err != nil {
		x.t.Fatal(err)
	}
}

// eventNames is each of the item's events as "<type>:<outcome or reason>".
func (x *qsTest) eventNames(itemID uuid.UUID) []string {
	var out []string
	for _, ev := range x.events.events[itemID] {
		detail, _ := ev.Metadata["outcome"].(string)
		if detail == "" {
			detail, _ = ev.Metadata["reason"].(string)
		}
		out = append(out, ev.EventType+":"+detail)
	}
	return out
}

func TestQueuedStart_Advance(t *testing.T) {
	longAgo := func(x *qsTest) { x.q.State, x.q.UpdatedAt = model.AgentQueuedStartStarting, x.now.Add(-10*time.Minute) }
	cases := []struct {
		name       string
		setup      func(x *qsTest)
		starts     int
		wantState  string // "" when the row is deleted
		wantKey    string
		wantEvents []string
		wantRun    bool
	}{
		{name: "still-closing", setup: func(x *qsTest) {
			x.old.EndedAt, x.old.CloseStep = nil, nil
			x.old.CloseRequestedAt = &x.now
		}, wantState: model.AgentQueuedStartQueued},
		{name: "close-failed", setup: func(x *qsTest) {
			step := model.LoomCloseStepFailed
			x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep = nil, nil, &step
		}, wantState: model.AgentQueuedStartFailed, wantKey: queuedStartCloseFailed,
			wantEvents: []string{"transition_action_failed:" + queuedStartCloseFailed}},
		{name: "ended-closed", starts: 1, wantEvents: []string{"transition_action_run:started"}, wantRun: true},
		{name: "ended-gone", setup: func(x *qsTest) {
			step, closeErr := model.LoomCloseStepFailed, "agent_session_gone"
			x.old.CloseStep, x.old.CloseError = &step, &closeErr
		}, starts: 1, wantEvents: []string{"transition_action_run:started"}, wantRun: true},
		{name: "no-post-output", setup: func(x *qsTest) { x.q.PostOutput = false },
			starts: 1, wantEvents: []string{"transition_action_run:started"}},
		{name: "superseded", setup: func(x *qsTest) {
			id := uuid.New()
			x.sessions.rows[id] = &model.LoomSession{ID: id, WorkItemID: x.item.ID, CreatedAt: x.now.Add(-time.Second)}
		}},
		{name: "anchor-session-deleted", setup: func(x *qsTest) { x.q.AfterSessionID = nil }},
		{name: "retry-not-due-yet", setup: func(x *qsTest) {
			next := x.now.Add(time.Minute)
			x.q.NextAttemptAt = &next
		}, wantState: model.AgentQueuedStartQueued},
		{name: "item-moved", setup: func(x *qsTest) { x.item.Status = "done" },
			wantEvents: []string{"transition_action_failed:" + queuedStartItemMoved}},
		{name: "mover-inactive", setup: func(x *qsTest) { x.mover.IsActive = false },
			wantState: model.AgentQueuedStartFailed, wantKey: queuedStartMoverInactive,
			wantEvents: []string{"transition_action_failed:" + queuedStartMoverInactive}},
		{name: "not-assignee", setup: func(x *qsTest) { x.starter.err = errAgentNotAssignee() }, starts: 1,
			wantState: model.AgentQueuedStartFailed, wantKey: "agent_not_assignee",
			wantEvents: []string{"transition_action_failed:agent_not_assignee"}},
		// A hand Start won the race: a session already runs, which supersedes
		// the queued start, so the row goes with no failed event.
		{name: "agent-session-active", setup: func(x *qsTest) {
			x.starter.err = model.NewKeyedError(model.ErrConflict, "agent_session_active", "already active", nil)
		}, starts: 1},
		{name: "unkeyed-start-error", setup: func(x *qsTest) { x.starter.err = fmt.Errorf("boom") }, starts: 1,
			wantState: model.AgentQueuedStartFailed, wantKey: reasonTransitionDispatchError,
			wantEvents: []string{"transition_action_failed:" + reasonTransitionDispatchError}},
		{name: "claim-lost", setup: func(x *qsTest) { x.queueDep = qsClaimLost{x.queue} },
			wantState: model.AgentQueuedStartQueued},
		{name: "starting-not-stale", setup: func(x *qsTest) { x.q.State = model.AgentQueuedStartStarting },
			wantState: model.AgentQueuedStartStarting},
		{name: "stale-starting-succeeded", setup: func(x *qsTest) {
			longAgo(x)
			x.sessions.rows[x.started.ID] = &model.LoomSession{ID: x.started.ID, WorkItemID: x.item.ID,
				StartedBy: &x.mover.ID, CreatedAt: x.now.Add(-9 * time.Minute)}
		}},
		{name: "stale-starting-other-starter", setup: func(x *qsTest) {
			longAgo(x)
			other := uuid.New()
			x.sessions.rows[x.started.ID] = &model.LoomSession{ID: x.started.ID, WorkItemID: x.item.ID,
				StartedBy: &other, CreatedAt: x.now.Add(-9 * time.Minute)}
		}, wantState: model.AgentQueuedStartFailed, wantKey: queuedStartInterrupted,
			wantEvents: []string{"transition_action_failed:" + queuedStartInterrupted}},
		{name: "stale-starting-session-before-the-claim", setup: func(x *qsTest) {
			longAgo(x)
			x.sessions.rows[x.started.ID] = &model.LoomSession{ID: x.started.ID, WorkItemID: x.item.ID,
				StartedBy: &x.mover.ID, CreatedAt: x.now.Add(-11 * time.Minute)}
		}, wantState: model.AgentQueuedStartFailed, wantKey: queuedStartInterrupted,
			wantEvents: []string{"transition_action_failed:" + queuedStartInterrupted}},
		{name: "stale-starting-unknown", setup: longAgo,
			wantState: model.AgentQueuedStartFailed, wantKey: queuedStartInterrupted,
			wantEvents: []string{"transition_action_failed:" + queuedStartInterrupted}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := newQSTest(t)
			if c.setup != nil {
				c.setup(x)
			}
			x.advance()

			if len(x.starter.calls) != c.starts {
				t.Fatalf("%d starts, want %d", len(x.starter.calls), c.starts)
			}
			row := x.queue.rows[x.item.ID]
			switch {
			case c.wantState == "" && row != nil:
				t.Errorf("row left in state %s, want it deleted", row.State)
			case c.wantState != "" && row == nil:
				t.Errorf("row deleted, want state %s", c.wantState)
			case row != nil:
				if row.State != c.wantState {
					t.Errorf("state %s, want %s", row.State, c.wantState)
				}
				if got := strVal(row.Error); c.wantKey != "" && got != c.wantKey {
					t.Errorf("error %s, want %s", got, c.wantKey)
				}
				if c.wantKey == "" && row.Error != nil {
					t.Errorf("error %s, want none", *row.Error)
				}
			}
			if got := x.eventNames(x.item.ID); strings.Join(got, ",") != strings.Join(c.wantEvents, ",") {
				t.Errorf("events %v, want %v", got, c.wantEvents)
			}
			if c.wantRun != (len(x.recorder.inputs) == 1) || len(x.recorder.inputs) > 1 {
				t.Errorf("%d runs recorded, want run: %v", len(x.recorder.inputs), c.wantRun)
			}
			if c.starts == 1 {
				call := x.starter.calls[0]
				wantInfo := model.AuthInfo{UserID: x.mover.ID, Email: x.mover.Email, GlobalRole: model.RoleUser}
				wantIn := StartAgentInput{TransitionPrompt: x.q.Prompt, PostOutput: x.q.PostOutput, SkipStartProgress: true}
				if call.projectKey != "PROJ" || call.itemNumber != 1 || fmt.Sprint(call.info) != fmt.Sprint(wantInfo) ||
					fmt.Sprint(call.in) != fmt.Sprint(wantIn) {
					t.Errorf("start %+v, want PROJ-1 as %+v with %+v", call, wantInfo, wantIn)
				}
			}
		})
	}
}

// One run spends at most queuedStartBudget: once a start has taken it past
// that, the next due row is not claimed, and stays queued for the next run.
func TestQueuedStart_BudgetStopsBeforeNextClaim(t *testing.T) {
	x := newQSTest(t)
	second, _, _ := x.addRow(2, "design")
	x.starter.onStart = func() { x.now = x.now.Add(queuedStartBudget + time.Second) }
	x.advance()

	if len(x.starter.calls) != 1 || x.starter.calls[0].itemNumber != x.item.ItemNumber {
		t.Fatalf("starts %+v, want only item 1", x.starter.calls)
	}
	if row := x.queue.rows[second.ID]; row == nil || row.State != model.AgentQueuedStartQueued {
		t.Errorf("the second row %+v, want it still queued", row)
	}
}

// A shutdown must not claim a row it will then fail.
func TestQueuedStart_CanceledContextClaimsNothing(t *testing.T) {
	x := newQSTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := x.service().Advance(ctx); err != nil {
		t.Fatal(err)
	}
	if row := x.queue.rows[x.item.ID]; row == nil || row.State != model.AgentQueuedStartQueued {
		t.Errorf("row %+v, want it still queued", row)
	}
	if len(x.starter.calls) != 0 {
		t.Errorf("%d starts", len(x.starter.calls))
	}
}

// A delete that fails after a successful start leaves the row starting. Past
// agentStaleStart the stale rule finds the session the start created after the
// claim and deletes the row quietly, without a second Start.
func TestQueuedStart_DeleteFailsAfterStartThenStaleRuleDeletes(t *testing.T) {
	x := newQSTest(t)
	faults := &qsFaults{asFakeQueue: x.queue, deleteErr: errors.New("db down")}
	x.queueDep = faults
	x.starter.onStart = func() {
		x.started.CreatedAt, x.started.StartedBy = x.now.Add(time.Second), &x.mover.ID
		x.sessions.rows[x.started.ID] = x.started
	}
	x.advance()
	if row := x.queue.rows[x.item.ID]; row == nil || row.State != model.AgentQueuedStartStarting {
		t.Fatalf("row %+v, want it still starting", row)
	}
	eventsAfterStart := x.eventNames(x.item.ID)

	faults.deleteErr = nil
	x.now = x.now.Add(agentStaleStart + time.Minute)
	x.advance()

	if x.queue.rows[x.item.ID] != nil {
		t.Error("the stale row was not deleted")
	}
	if len(x.starter.calls) != 1 {
		t.Errorf("%d starts, want 1", len(x.starter.calls))
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != strings.Join(eventsAfterStart, ",") {
		t.Errorf("events %v, want %v: deleting the stale row is quiet", got, eventsAfterStart)
	}
}

// A row that cannot be deleted or marked failed is logged and left; its
// failed event is not recorded, so the retry does not repeat it.
func TestQueuedStart_StoreErrorsRecordNoEvent(t *testing.T) {
	t.Run("a row that cannot be deleted does not record item-moved", func(t *testing.T) {
		x := newQSTest(t)
		x.queueDep = &qsFaults{asFakeQueue: x.queue, deleteErr: errors.New("db down")}
		x.item.Status = "done"
		x.advance()
		if got := x.eventNames(x.item.ID); len(got) != 0 {
			t.Errorf("events %v", got)
		}
		if row := x.queue.rows[x.item.ID]; row == nil || row.State != model.AgentQueuedStartQueued {
			t.Errorf("row %+v, want it still queued", row)
		}
	})
	t.Run("a row that cannot be failed records no failed event", func(t *testing.T) {
		x := newQSTest(t)
		x.queueDep = &qsFaults{asFakeQueue: x.queue, failErr: errors.New("db down")}
		x.starter.err = errAgentNotAssignee()
		x.advance()
		if got := x.eventNames(x.item.ID); len(got) != 0 {
			t.Errorf("events %v", got)
		}
	})
}

// A started session is recorded for its output and its event, both as the
// trigger records them.
func TestQueuedStart_RecordsTheStart(t *testing.T) {
	x := newQSTest(t)
	x.advance()

	if len(x.recorder.inputs) != 1 {
		t.Fatalf("%d runs", len(x.recorder.inputs))
	}
	in := x.recorder.inputs[0]
	d := in.Dispatch
	if d == nil || d.Outcome != DispatchStarted || d.RowID != x.started.ID || d.SentAt == nil || !d.SentAt.Equal(x.now) ||
		in.Action.ID != *x.q.ActionID || in.Action.ActionType != model.TransitionActionStartSession || in.Action.Position != 1 ||
		!in.Action.PostOutputAsComment || in.WorkItemID != x.item.ID || in.WorkflowID != *x.q.WorkflowID ||
		in.FromStatus != "triage" || in.ToStatus != "design" || in.TriggeredBy != x.mover.ID {
		t.Errorf("run %+v dispatch %+v", in, d)
	}

	evs := x.events.events[x.item.ID]
	if len(evs) != 1 {
		t.Fatalf("%d events", len(evs))
	}
	ev := evs[0]
	want := map[string]interface{}{
		"from": "triage", "to": "design", "from_name": "Triage", "to_name": "Design",
		"action_id": x.q.ActionID.String(), "action_type": model.TransitionActionStartSession, "action_number": 2,
		"outcome": DispatchStarted, "session_id": x.started.ID.String(),
	}
	for k, v := range want {
		if ev.Metadata[k] != v {
			t.Errorf("metadata %s = %v, want %v", k, ev.Metadata[k], v)
		}
	}
	if ev.ActorID == nil || *ev.ActorID != x.mover.ID || ev.ActorType != model.ActorTypeUser || ev.Visibility != model.VisibilityInternal {
		t.Errorf("event actor %v %s visibility %s", ev.ActorID, ev.ActorType, ev.Visibility)
	}
}

func TestQueuedStart_FailedEventNamesTheReason(t *testing.T) {
	x := newQSTest(t)
	x.starter.err = model.NewKeyedError(model.ErrConflict, "agent_repo_not_linked", "no repo", map[string]string{"item": "PROJ-1"})
	x.advance()

	evs := x.events.events[x.item.ID]
	if len(evs) != 1 || evs[0].EventType != "transition_action_failed" {
		t.Fatalf("events %+v", evs)
	}
	md := evs[0].Metadata
	params, _ := md["reason_params"].(map[string]string)
	if md["reason"] != "agent_repo_not_linked" || params["item"] != "PROJ-1" || md["action_number"] != 2 || md["to_name"] != "Design" {
		t.Errorf("metadata %v", md)
	}
	if len(x.recorder.inputs) != 0 {
		t.Errorf("%d runs recorded for a failed start", len(x.recorder.inputs))
	}
}

func TestQueuedStart_LoomDownFailsOnceNoRetry(t *testing.T) {
	x := newQSTest(t)
	x.starter.err = loomError(loom.ErrUnreachable)
	x.advance()
	x.advance()

	row := x.queue.rows[x.item.ID]
	if row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != "loom_unreachable" {
		t.Fatalf("row %+v", row)
	}
	if len(x.starter.calls) != 1 {
		t.Errorf("%d starts, want 1: a failed start is never retried", len(x.starter.calls))
	}
}

func TestQueuedStart_ActionDeletedStillStarts(t *testing.T) {
	x := newQSTest(t)
	x.q.ActionID = nil
	x.advance()

	if len(x.starter.calls) != 1 || len(x.recorder.inputs) != 1 || x.recorder.inputs[0].Action.ID != uuid.Nil {
		t.Fatalf("starts %d runs %+v", len(x.starter.calls), x.recorder.inputs)
	}
	for _, ev := range x.events.events[x.item.ID] {
		if _, ok := ev.Metadata["action_id"]; ok {
			t.Errorf("event %s carries action_id %v", ev.EventType, ev.Metadata["action_id"])
		}
	}
}

// Coverage note: the other lookup-failure branches of advanceOne and
// resolveStale (the old session, the item's latest session, the project, a
// mover that fails to load for a reason other than not found) and the failure
// of RecordRun are not tested. Each only logs and returns, leaving the row to
// the next run, the way the work item lookup does here; a fake per lookup would
// repeat this test without reaching new logic.
func TestQueuedStart_OneRowFailureDoesNotStopOthers(t *testing.T) {
	x := newQSTest(t)
	second, _, _ := x.addRow(2, "design")
	x.items.errs[x.item.ID] = errors.New("db down")
	x.advance()

	if len(x.starter.calls) != 1 || x.starter.calls[0].itemNumber != second.ItemNumber {
		t.Fatalf("starts %+v, want only item 2", x.starter.calls)
	}
	if row := x.queue.rows[x.item.ID]; row == nil || row.State != model.AgentQueuedStartQueued {
		t.Errorf("the failing row %+v, want it still queued", row)
	}
	if x.queue.rows[second.ID] != nil {
		t.Error("the second row was not deleted after its start")
	}
}

func TestQueuedStart_ListDueFailureIsReturned(t *testing.T) {
	x := newQSTest(t)
	x.queueDep = qsListFails{x.queue}
	if err := x.service().Advance(context.Background()); err == nil {
		t.Fatal("Advance returned nil, want the listing's error")
	}
}

type qsListFails struct{ *asFakeQueue }

func (qsListFails) ListDue(context.Context, time.Time, time.Time, int) ([]model.AgentQueuedStart, error) {
	return nil, errors.New("db down")
}

// The done-when test at the service level: the move that ends the session and
// starts a new one leaves a queued start, the worker task waits through the
// close, and starts the second session once the first has ended.
func TestQueuedStart_EndThenStartThroughClose(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	t0 := e.now
	old := e.seed(t, "Ready")
	e.item.Status = testMove.To
	mover := e.starter(model.ProjectRoleMember)
	e.users.byEmail[mover.Email] = &model.User{ID: mover.UserID, Email: mover.Email, GlobalRole: mover.GlobalRole, IsActive: true}

	end, err := e.svc.ApplyTransitionAction(ctx, mover, "PROJ", 23,
		model.TransitionAction{ActionType: model.TransitionActionEndSession, SessionPolicy: model.SessionPolicyEnd}, endPrompt, testMove)
	if err != nil || end.Outcome != DispatchCloseRequested {
		t.Fatalf("end: %+v %v", end, err)
	}
	start, err := e.svc.ApplyTransitionAction(ctx, mover, "PROJ", 23,
		model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew}, startPrompt, testMove)
	if err != nil || start.Outcome != DispatchQueued {
		t.Fatalf("start: %+v %v", start, err)
	}

	items := &asFakeItems{byNumber: map[int]*model.WorkItem{23: e.item}}
	events := newMockWorkItemEventRepo()
	qs := NewQueuedStartService(QueuedStartDeps{
		Queue: e.queue, Sessions: e.sessions, Starter: e.svc, Items: items,
		Projects: &asFakeProjects{byKey: map[string]*model.Project{"PROJ": e.project}},
		Users:    e.users, Recorder: &fakeTriggerRecorder{}, Events: events, Now: func() time.Time { return e.now },
	})
	advanceQueued := func() {
		t.Helper()
		if err := qs.Advance(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// The close sends the final prompt, then the wrap-up; the queued start waits.
	e.advance(t)
	advanceQueued()
	e.now = t0.Add(10 * time.Second)
	e.setLoom("Ready", "2026-11-30T12:00:05Z")
	e.advance(t)
	advanceQueued()
	if len(e.loom.created) != 1 || e.sessions.createCalls != 1 {
		t.Fatalf("%d loom creates and %d rows before the close ended, want 1 and 1", len(e.loom.created), e.sessions.createCalls)
	}
	if row := e.queue.rows[e.item.ID]; row == nil || row.State != model.AgentQueuedStartQueued {
		t.Fatalf("queued row %+v", row)
	}

	// The wrap-up turn ends and the close runs to its end.
	e.now = t0.Add(20 * time.Second)
	e.loom.sessions = []loom.SessionState{{Status: "Ready", Since: "2026-11-30T12:00:15Z"}, {Status: "Paused"}}
	e.loom.archive, e.loom.archiveSize = []byte("ZIP"), 3
	e.advance(t)
	if old.EndedAt == nil || strVal(old.CloseStep) != model.LoomCloseStepClosed {
		t.Fatalf("old row: ended %v step %s error %s", old.EndedAt, strVal(old.CloseStep), strVal(old.CloseError))
	}

	advanceQueued()
	if len(e.loom.created) != 2 || !strings.Contains(e.loom.created[1].Prompt, startPrompt) {
		t.Fatalf("loom creates %d, want a second with the stored prompt", len(e.loom.created))
	}
	if e.queue.rows[e.item.ID] != nil {
		t.Error("the queued start is still stored after its session started")
	}
	if got := events.events[e.item.ID]; len(got) != 1 || got[0].Metadata["outcome"] != DispatchStarted {
		t.Errorf("events %+v, want one started run", got)
	}
}

func TestQueuedStart_CloseFailed(t *testing.T) {
	failedWith := func(key string) func(x *qsTest) {
		return func(x *qsTest) {
			x.q.State, x.q.Error = model.AgentQueuedStartFailed, &key
		}
	}
	cases := []struct {
		name  string
		setup func(x *qsTest)
		want  []string
	}{
		{name: "failed by the close", setup: failedWith(queuedStartCloseFailed),
			want: []string{"transition_action_failed:" + queuedStartCloseFailed}},
		{name: "still queued", setup: func(*qsTest) {}},
		{name: "failed for another reason", setup: failedWith(queuedStartInterrupted)},
		{name: "waits for another session", setup: func(x *qsTest) {
			failedWith(queuedStartCloseFailed)(x)
			other := uuid.New()
			x.q.AfterSessionID = &other
		}},
		{name: "no row", setup: func(x *qsTest) { delete(x.queue.rows, x.item.ID) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := newQSTest(t)
			c.setup(x)
			x.service().CloseFailed(context.Background(), x.old)
			if got := x.eventNames(x.item.ID); strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Fatalf("events %v, want %v", got, c.want)
			}
			if len(c.want) == 0 {
				return
			}
			ev := x.events.events[x.item.ID][0]
			if ev.Metadata["to_name"] != "Design" || ev.Metadata["action_number"] != 2 || ev.Metadata["action_id"] != x.q.ActionID.String() ||
				ev.ActorID == nil || *ev.ActorID != x.mover.ID {
				t.Errorf("event %+v", ev)
			}
		})
	}
}

func TestQueuedStart_CloseFailedLookupErrorRecordsNothing(t *testing.T) {
	x := newQSTest(t)
	x.queueDep = qsGetFails{x.queue}
	x.service().CloseFailed(context.Background(), x.old)
	if got := x.eventNames(x.item.ID); len(got) != 0 {
		t.Errorf("events %v", got)
	}
}

type qsGetFails struct{ *asFakeQueue }

func (qsGetFails) GetForItem(context.Context, uuid.UUID) (*model.AgentQueuedStart, error) {
	return nil, errors.New("db down")
}

// A close that fails for good fails the start waiting on it (as FailClose's
// statement does) and the item's history says so, once.
func TestQueuedStart_FailedCloseRecordsTheFailedStart(t *testing.T) {
	ctx := context.Background()
	e := newASEnv(t)
	e.item.Status = testMove.To
	e.sessions.failCloseQueue = e.queue
	old := e.closingRow(t, model.LoomCloseStepCopying)
	mover := e.starter(model.ProjectRoleMember)
	if d, err := e.svc.ApplyTransitionAction(ctx, mover, "PROJ", 23,
		model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew}, startPrompt, testMove); err != nil || d.Outcome != DispatchQueued {
		t.Fatalf("start: %+v %v", d, err)
	}
	events := newMockWorkItemEventRepo()
	qs := NewQueuedStartService(QueuedStartDeps{
		Queue: e.queue, Sessions: e.sessions, Starter: e.svc, Items: &asFakeItems{byNumber: map[int]*model.WorkItem{23: e.item}},
		Projects: &asFakeProjects{byKey: map[string]*model.Project{"PROJ": e.project}},
		Users:    e.users, Recorder: &fakeTriggerRecorder{}, Events: events, Now: func() time.Time { return e.now },
	})
	e.svc.SetCloseFailures(qs)

	e.loom.chatsErr = rejected(409)
	e.advance(t)
	if err := qs.Advance(ctx); err != nil { // the failed row is not due: no second event
		t.Fatal(err)
	}

	if strVal(old.CloseError) != "loom_chats_unreadable" || old.EndedAt != nil {
		t.Fatalf("old row: step %s error %s", strVal(old.CloseStep), strVal(old.CloseError))
	}
	row := e.queue.rows[e.item.ID]
	if row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != queuedStartCloseFailed {
		t.Fatalf("queued row %+v", row)
	}
	got := events.events[e.item.ID]
	if len(got) != 1 || got[0].EventType != "transition_action_failed" || got[0].Metadata["reason"] != queuedStartCloseFailed {
		t.Errorf("events %+v, want one failed event for queued_start_close_failed", got)
	}
}

// The Agent tab shows a queued or starting start only while it waits on the
// latest session, and a failed one only while it still explains the item's
// state: the item is still in the status the move put it in and the failure is
// newer than the latest session.
func TestAgentSessionGet_QueuedStartShown(t *testing.T) {
	ctx := context.Background()
	key := queuedStartItemMoved
	cases := []struct {
		name   string
		row    func(e *asEnv) *model.AgentQueuedStart // nil: no row
		status string                                 // the item's status
		want   bool
	}{
		{name: "no row", want: false},
		{name: "queued", status: "design", want: true,
			row: func(e *asEnv) *model.AgentQueuedStart {
				return &model.AgentQueuedStart{State: model.AgentQueuedStartQueued}
			}},
		{name: "starting", status: "design", want: true,
			row: func(e *asEnv) *model.AgentQueuedStart {
				return &model.AgentQueuedStart{State: model.AgentQueuedStartStarting}
			}},
		{name: "queued on an older session than the latest", status: "design", want: false,
			row: func(e *asEnv) *model.AgentQueuedStart {
				// A newer ended session began after the one the row waits on.
				id := uuid.New()
				e.sessions.rows[id] = &model.LoomSession{ID: id, WorkItemID: e.item.ID,
					CreatedAt: e.now.Add(time.Hour), EndedAt: &e.now}
				return &model.AgentQueuedStart{State: model.AgentQueuedStartQueued}
			}},
		{name: "starting on an older session than the latest", status: "design", want: false,
			row: func(e *asEnv) *model.AgentQueuedStart {
				id := uuid.New()
				e.sessions.rows[id] = &model.LoomSession{ID: id, WorkItemID: e.item.ID,
					CreatedAt: e.now.Add(time.Hour), EndedAt: &e.now}
				return &model.AgentQueuedStart{State: model.AgentQueuedStartStarting}
			}},
		{name: "failed after the latest session, item still in to_status", status: "design", want: true,
			row: func(e *asEnv) *model.AgentQueuedStart {
				at := e.now.Add(time.Minute)
				return &model.AgentQueuedStart{State: model.AgentQueuedStartFailed, Error: &key, FailedAt: &at}
			}},
		{name: "failed on a moved item", status: "review", want: false,
			row: func(e *asEnv) *model.AgentQueuedStart {
				at := e.now.Add(time.Minute)
				return &model.AgentQueuedStart{State: model.AgentQueuedStartFailed, Error: &key, FailedAt: &at}
			}},
		{name: "failed before the latest session", status: "design", want: false,
			row: func(e *asEnv) *model.AgentQueuedStart {
				at := e.now.Add(-time.Minute)
				return &model.AgentQueuedStart{State: model.AgentQueuedStartFailed, Error: &key, FailedAt: &at}
			}},
		{name: "failed with no failure time", status: "design", want: false,
			row: func(e *asEnv) *model.AgentQueuedStart {
				return &model.AgentQueuedStart{State: model.AgentQueuedStartFailed, Error: &key}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newASEnv(t)
			row := e.start(t)
			ended := e.now
			e.sessions.rows[row.ID].EndedAt = &ended // an ended session: Get never calls loom
			e.item.Status = c.status
			if c.row != nil {
				q := c.row(e)
				q.ID, q.WorkItemID, q.AfterSessionID, q.ToStatus, q.CreatedAt = uuid.New(), e.item.ID, &row.ID, "design", e.now
				e.queue.rows[e.item.ID] = q
			}
			view, err := e.svc.Get(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23)
			if err != nil {
				t.Fatal(err)
			}
			if got := view.QueuedStart != nil; got != c.want {
				t.Fatalf("shown %v, want %v: %+v", got, c.want, view.QueuedStart)
			}
		})
	}

	t.Run("a lookup error leaves the field nil and the session shown", func(t *testing.T) {
		e := newASEnv(t)
		row := e.start(t)
		ended := e.now
		e.sessions.rows[row.ID].EndedAt = &ended
		e.svc.queuedStarts = qsGetFails{e.queue}
		view, err := e.svc.Get(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23)
		if err != nil || view.Session == nil || view.QueuedStart != nil {
			t.Fatalf("got %+v, %v", view, err)
		}
	})
	t.Run("without a repository the field is nil", func(t *testing.T) {
		e := newASEnv(t)
		e.start(t)
		e.svc.queuedStarts = nil
		view, err := e.svc.Get(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23)
		if err != nil || view.QueuedStart != nil {
			t.Fatalf("got %+v, %v", view, err)
		}
	})
}

// A queued start runs in the project's home repository, on an item linked to
// none, only when the action that queued it had the home-repository switch on.
func TestQueuedStart_HomeRepoSwitch(t *testing.T) {
	for _, allowHome := range []bool{true, false} {
		t.Run(fmt.Sprint(allowHome), func(t *testing.T) {
			ctx := context.Background()
			e := newASEnv(t)
			old := e.seed(t, "closing")
			e.linkRepos(0)
			e.home.repo = e.homeRepo(true)
			e.item.Status = testMove.To
			mover := e.starter(model.ProjectRoleMember)
			e.users.byEmail[mover.Email] = &model.User{ID: mover.UserID, Email: mover.Email, GlobalRole: mover.GlobalRole, IsActive: true}

			start, err := e.svc.ApplyTransitionAction(ctx, mover, "PROJ", 23,
				model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew,
					AllowHomeRepo: allowHome}, startPrompt, testMove)
			if err != nil || start.Outcome != DispatchQueued {
				t.Fatalf("start: %+v %v", start, err)
			}
			// The old session's close ends.
			ended, step := e.now, model.LoomCloseStepClosed
			old.EndedAt, old.CloseStep = &ended, &step
			created := len(e.loom.created)

			qs := NewQueuedStartService(QueuedStartDeps{
				Queue: e.queue, Sessions: e.sessions, Starter: e.svc,
				Items:    &asFakeItems{byNumber: map[int]*model.WorkItem{23: e.item}},
				Projects: &asFakeProjects{byKey: map[string]*model.Project{"PROJ": e.project}},
				Users:    e.users, Recorder: &fakeTriggerRecorder{}, Events: newMockWorkItemEventRepo(), Now: func() time.Time { return e.now },
			})
			if err := qs.Advance(ctx); err != nil {
				t.Fatal(err)
			}

			if !allowHome {
				q := e.queue.rows[e.item.ID]
				if q == nil || q.State != model.AgentQueuedStartFailed || strVal(q.Error) != "agent_repo_not_linked" {
					t.Fatalf("queued start %+v, want failed with agent_repo_not_linked", q)
				}
				if n := len(e.loom.created) - created; n != 0 {
					t.Fatalf("loom creates = %d, want 0", n)
				}
				return
			}
			if n := len(e.loom.created) - created; n != 1 || e.loom.created[created].Workspace != "home-ws" {
				t.Fatalf("loom creates %+v, want one in the home repository's workspace", e.loom.created[created:])
			}
			if e.queue.rows[e.item.ID] != nil {
				t.Error("the queued start is still stored after its session started")
			}
		})
	}
}
