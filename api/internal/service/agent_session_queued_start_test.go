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

// qsStartCall is one call of the fake starter.
type qsStartCall struct {
	info       model.AuthInfo
	projectKey string
	itemNumber int
	in         StartAgentInput
}

// qsConfirmCall is one ConfirmStart call: the row and the create, as passed.
type qsConfirmCall struct {
	row    model.LoomSession
	create *ConfirmCreate
}

// lookupOnlyCall reports whether c was a lookup that cannot create: the start's
// own continue switch carried, as the last lookup and a closing row's send it.
func lookupOnlyCall(c qsConfirmCall) bool { return c.create != nil && c.create.LookupOnly }

// qsResult is one scripted answer of ConfirmStart.
type qsResult struct {
	adopted bool
	err     error
}

// qsStarter records its calls and returns scripted results. Start returns
// startErrs in turn, then err, or a new session row. ConfirmStart returns
// confirms in turn, the last repeating; an adopt stores a loom ID on the row in
// sessions, as the real one does. DiscardUnconfirmed deletes the row from
// sessions. Each call's name is appended to log.
type qsStarter struct {
	calls     []qsStartCall
	startErrs []error
	err       error
	row       *model.LoomSession
	onStart   func() // runs inside each call, before it returns

	confirmCalls []qsConfirmCall
	confirms     []qsResult

	discards  []uuid.UUID
	onDiscard func(row *model.LoomSession) // runs inside each call, before the row goes

	promptCalls []string
	promptRows  []model.LoomSession // the session each PromptQueued call got
	promptBy    []uuid.UUID         // the person each PromptQueued call was on behalf of
	prompts     []qsPrompt          // PromptQueued's answers in turn, the last repeating; none: (nil, nil)

	sessions *asFakeSessions
	log      []string
}

func (f *qsStarter) Start(_ context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput) (*model.LoomSession, error) {
	f.log = append(f.log, "start")
	f.calls = append(f.calls, qsStartCall{info: *info, projectKey: projectKey, itemNumber: itemNumber, in: in})
	if f.onStart != nil {
		f.onStart()
	}
	if len(f.startErrs) > 0 {
		err := f.startErrs[0]
		f.startErrs = f.startErrs[1:]
		if err != nil {
			return nil, err
		}
		return f.row, nil
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.row, nil
}

func (f *qsStarter) ConfirmStart(_ context.Context, row *model.LoomSession, create *ConfirmCreate) (bool, error) {
	f.log = append(f.log, "confirm")
	f.confirmCalls = append(f.confirmCalls, qsConfirmCall{row: *row, create: create})
	var r qsResult
	if len(f.confirms) > 0 {
		r = f.confirms[0]
		if len(f.confirms) > 1 {
			f.confirms = f.confirms[1:]
		}
	}
	if r.adopted && r.err == nil && f.sessions != nil {
		if stored := f.sessions.rows[row.ID]; stored != nil {
			id := int64(4242)
			stored.LoomSessionID = &id
		}
	}
	return r.adopted, r.err
}

func (f *qsStarter) DiscardUnconfirmed(_ context.Context, row *model.LoomSession) {
	f.log = append(f.log, "discard")
	f.discards = append(f.discards, row.ID)
	if f.onDiscard != nil {
		f.onDiscard(row)
	}
	if f.sessions != nil {
		delete(f.sessions.rows, row.ID)
	}
}

// qsPrompt is one scripted answer of PromptQueued.
type qsPrompt struct {
	d   *SessionDispatch
	err error
}

func (f *qsStarter) PromptQueued(_ context.Context, row *model.LoomSession, prompt string, by uuid.UUID) (*SessionDispatch, error) {
	f.promptBy = append(f.promptBy, by)
	f.log = append(f.log, "prompt")
	f.promptCalls = append(f.promptCalls, prompt)
	f.promptRows = append(f.promptRows, *row)
	if len(f.prompts) == 0 {
		return nil, nil
	}
	r := f.prompts[0]
	if len(f.prompts) > 1 {
		f.prompts = f.prompts[1:]
	}
	return r.d, r.err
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

func (f *qsFaults) Delete(ctx context.Context, id uuid.UUID) (bool, error) {
	if f.deleteErr != nil {
		return false, f.deleteErr
	}
	return f.asFakeQueue.Delete(ctx, id)
}

func (f *qsFaults) Fail(ctx context.Context, id uuid.UUID, key string, params map[string]string, at time.Time) (bool, error) {
	if f.failErr != nil {
		return false, f.failErr
	}
	return f.asFakeQueue.Fail(ctx, id, key, params, at)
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
	log      ActivityRecorder   // the service's Log; nil unless a test sets it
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
	x.starter = &qsStarter{row: x.started, sessions: x.sessions}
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

// addOwn stores the start's own marked row, created at, with no loom ID.
func (x *qsTest) addOwn(at time.Time) *model.LoomSession {
	own := &model.LoomSession{ID: uuid.New(), WorkItemID: x.item.ID, StartedBy: &x.mover.ID, QueuedStartID: &x.q.ID,
		LoomWorkspace: "ws", Title: "PROJ-1", CreatedAt: at}
	x.sessions.rows[own.ID] = own
	return own
}

func (x *qsTest) service() *QueuedStartService {
	return NewQueuedStartService(QueuedStartDeps{
		Queue: x.queueDep, Sessions: x.sessions, Starter: x.starter, Items: x.items, Projects: x.projects,
		Users: x.users, Recorder: x.recorder, Events: x.events, Log: x.log, Now: func() time.Time { return x.now },
	})
}

// queuedStarts is a queued start service over the env's queue and sessions,
// with the env's AgentSessionService as its starter, for item 23 in PROJ, the
// item's events going to events.
func (e *asEnv) queuedStarts(events TriggerEvents) *QueuedStartService {
	return NewQueuedStartService(QueuedStartDeps{
		Queue: e.queue, Sessions: e.sessions, Starter: e.svc,
		Items:    &asFakeItems{byNumber: map[int]*model.WorkItem{23: e.item}},
		Projects: &asFakeProjects{byKey: map[string]*model.Project{"PROJ": e.project}},
		Users:    e.users, Recorder: &fakeTriggerRecorder{}, Events: events, Now: func() time.Time { return e.now },
	})
}

// continuingStart queues a start that continues the item's branch, with the
// marked own row its first try left unconfirmed (holding a key), and an open
// pull request on the branch it continues, held by an earlier session, moved
// by an active member. Loom has a session for the own row when found is set.
func (e *asEnv) continuingStart(found bool) (*model.AgentQueuedStart, *model.LoomSession, model.PullRequest) {
	s1 := e.seedBranched(e.repo.ID, "agent/1", 3*time.Hour)
	pr := e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, 2*time.Hour)
	key, until := "loom_unreachable", e.now
	mover := e.starter(model.ProjectRoleMember)
	e.users.byEmail[mover.Email] = &model.User{ID: mover.UserID, Email: mover.Email, GlobalRole: mover.GlobalRole, IsActive: true}
	q := &model.AgentQueuedStart{ID: uuid.New(), WorkItemID: e.item.ID, ContinueBranch: true, ToStatus: e.item.Status, RequestedBy: mover.UserID,
		ActionType: model.TransitionActionStartSession, State: model.AgentQueuedStartQueued, Attempts: 12,
		RetryUntil: &until, RetryError: &key, CreatedAt: e.now.Add(-time.Hour), UpdatedAt: e.now.Add(-time.Minute)}
	e.queue.rows[e.item.ID] = q
	keyID := uuid.New()
	own := &model.LoomSession{ID: uuid.New(), WorkItemID: e.item.ID, SourceRepositoryID: &e.repo.ID, LoomWorkspace: "weaver",
		Title: agentSessionTitle("PROJ-23", e.item.Title), APIKeyID: &keyID, QueuedStartID: &q.ID,
		Status: model.LoomSessionStarting, CreatedAt: e.now.Add(-time.Hour)}
	e.sessions.rows[own.ID] = own
	if found {
		e.loom.found = []loom.FoundSession{{ID: 9, CreatedAt: own.CreatedAt}}
	}
	return q, own, pr
}

// The last lookup of a start that continues the item's branch moves the
// branch's open pull request to the session it adopts, as an earlier try's
// confirm does; one that finds nothing creates nothing, fails the start and
// discards the row. The sweep's lookup of such a start, once failed, does the
// same.
func TestQueuedStart_LastLookupOfAContinuingStart(t *testing.T) {
	ctx := context.Background()
	t.Run("give up, found", func(t *testing.T) {
		e := newASEnv(t)
		_, own, pr := e.continuingStart(true)
		if err := e.queuedStarts(newMockWorkItemEventRepo()).Advance(ctx); err != nil {
			t.Fatal(err)
		}
		if e.queue.rows[e.item.ID] != nil || own.LoomSessionID == nil || *own.LoomSessionID != 9 {
			t.Fatalf("queued row %+v, own loom ID %v; want the row finished and the session adopted", e.queue.rows[e.item.ID], own.LoomSessionID)
		}
		if len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != own.ID {
			t.Fatalf("moves %v, want %s -> %s", e.pulls.moves, pr.ID, own.ID)
		}
		if len(e.loom.created) != 0 {
			t.Errorf("created %d, want none", len(e.loom.created))
		}
	})
	t.Run("give up, nothing found", func(t *testing.T) {
		e := newASEnv(t)
		_, own, _ := e.continuingStart(false)
		if err := e.queuedStarts(newMockWorkItemEventRepo()).Advance(ctx); err != nil {
			t.Fatal(err)
		}
		if r := e.queue.rows[e.item.ID]; r == nil || r.State != model.AgentQueuedStartFailed || strVal(r.Error) != "loom_unreachable" {
			t.Fatalf("queued row %+v, want failed with loom_unreachable", r)
		}
		if e.sessions.rows[own.ID] != nil || len(e.keys.revoked) != 1 {
			t.Errorf("own row kept %v, revoked %v; want it discarded with its key", e.sessions.rows[own.ID] != nil, e.keys.revoked)
		}
		if len(e.loom.created) != 0 || len(e.keys.minted) != 0 || e.pulls.moveCalls != 0 {
			t.Errorf("created %d, minted %d, moves %v; want nothing", len(e.loom.created), len(e.keys.minted), e.pulls.moves)
		}
	})
	t.Run("sweep of the failed start, found", func(t *testing.T) {
		e := newASEnv(t)
		q, own, pr := e.continuingStart(true)
		q.State, q.RetryUntil = model.AgentQueuedStartFailed, nil
		if err := e.queuedStarts(newMockWorkItemEventRepo()).Advance(ctx); err != nil {
			t.Fatal(err)
		}
		if own.LoomSessionID == nil || len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != own.ID {
			t.Fatalf("own loom ID %v, moves %v; want adopted with %s -> %s", own.LoomSessionID, e.pulls.moves, pr.ID, own.ID)
		}
	})
	t.Run("a closing own row, found", func(t *testing.T) {
		e := newASEnv(t)
		q, own, pr := e.continuingStart(true)
		q.RetryUntil, q.RetryError = nil, nil
		own.CloseRequestedAt = &e.now
		if err := e.queuedStarts(newMockWorkItemEventRepo()).Advance(ctx); err != nil {
			t.Fatal(err)
		}
		if e.queue.rows[e.item.ID] != nil || len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != own.ID {
			t.Fatalf("queued row %+v, moves %v; want finished with %s -> %s", e.queue.rows[e.item.ID], e.pulls.moves, pr.ID, own.ID)
		}
		if len(e.loom.created) != 0 {
			t.Errorf("created %d, want none: a closing row is never created again", len(e.loom.created))
		}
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
		// A start with no anchor session waits on nothing.
		{name: "no-anchor-session", setup: func(x *qsTest) { x.q.AfterSessionID = nil },
			starts: 1, wantEvents: []string{"transition_action_run:started"}, wantRun: true},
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
				if call.in.QueuedStartID == nil || *call.in.QueuedStartID != x.q.ID {
					t.Errorf("start marked %v, want the queued start %s", call.in.QueuedStartID, x.q.ID)
				}
				call.in.QueuedStartID = nil
				wantInfo := model.AuthInfo{UserID: x.mover.ID, Email: x.mover.Email, GlobalRole: model.RoleUser}
				wantIn := StartAgentInput{TransitionPrompt: x.q.Prompt, PostOutput: x.q.PostOutput}
				if call.projectKey != "PROJ" || call.itemNumber != 1 || fmt.Sprint(call.info) != fmt.Sprint(wantInfo) ||
					fmt.Sprint(call.in) != fmt.Sprint(wantIn) {
					t.Errorf("start %+v, want PROJ-1 as %+v with %+v", call, wantInfo, wantIn)
				}
			}
		})
	}
}

func TestQueuedStart_StartCarriesTheMoversKind(t *testing.T) {
	x := newQSTest(t)
	x.mover.Kind = model.UserKindAgent
	x.advance()
	if len(x.starter.calls) != 1 || x.starter.calls[0].info.Kind != model.UserKindAgent {
		t.Fatalf("starts = %+v, want one carrying the mover row's kind", x.starter.calls)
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

// A delete that fails after a successful start leaves the row starting and
// records nothing. Past agentStaleStart the stale rule finds the session the
// start marked, with its loom ID, deletes the row and records the start, once,
// without a second Start.
func TestQueuedStart_DeleteFailsAfterStartThenStaleRuleDeletes(t *testing.T) {
	x := newQSTest(t)
	faults := &qsFaults{asFakeQueue: x.queue, deleteErr: errors.New("db down")}
	x.queueDep = faults
	loomID := int64(7)
	x.starter.onStart = func() {
		x.started.CreatedAt, x.started.StartedBy = x.now.Add(time.Second), &x.mover.ID
		x.started.QueuedStartID, x.started.LoomSessionID = x.starter.calls[0].in.QueuedStartID, &loomID
		x.sessions.rows[x.started.ID] = x.started
	}
	x.advance()
	if row := x.queue.rows[x.item.ID]; row == nil || row.State != model.AgentQueuedStartStarting {
		t.Fatalf("row %+v, want it still starting", row)
	}
	if got := x.eventNames(x.item.ID); len(got) != 0 || len(x.recorder.inputs) != 0 {
		t.Fatalf("events %v and %d runs after a failed delete, want none: the later run records", got, len(x.recorder.inputs))
	}

	faults.deleteErr = nil
	x.now = x.now.Add(agentStaleStart + time.Minute)
	x.advance()
	x.advance()

	if x.queue.rows[x.item.ID] != nil {
		t.Error("the stale row was not deleted")
	}
	if len(x.starter.calls) != 1 || len(x.starter.confirmCalls) != 0 {
		t.Errorf("%d starts and %d confirms, want 1 and 0", len(x.starter.calls), len(x.starter.confirmCalls))
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_run:started" {
		t.Errorf("events %v, want the start recorded once", got)
	}
	if len(x.recorder.inputs) != 1 || !x.recorder.inputs[0].Dispatch.SentAt.Equal(x.started.CreatedAt) {
		t.Errorf("runs %+v, want one sent at the row's creation", x.recorder.inputs)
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

// qsChangedAfterList is a queue whose row changes just after ListDue read it,
// as the API's CancelQueued or a new move's Upsert can between the worker's
// list and its fail or delete.
type qsChangedAfterList struct {
	*asFakeQueue
	then func()
}

func (f qsChangedAfterList) ListDue(ctx context.Context, now, staleBefore time.Time, limit int) ([]model.AgentQueuedStart, error) {
	rows, err := f.asFakeQueue.ListDue(ctx, now, staleBefore, limit)
	f.then()
	return rows, err
}

// A fail or a delete that finds the row cancelled or replaced since the list
// ends nothing, so it records no event and no server log entry; a replacing
// row is left as the new move queued it.
func TestQueuedStart_CancelledOrReplacedAfterTheListRecordsNothing(t *testing.T) {
	ends := []struct {
		name  string
		setup func(x *qsTest)
	}{
		{name: "close failed", setup: func(x *qsTest) {
			step := model.LoomCloseStepFailed
			x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep = nil, nil, &step
		}},
		{name: "give up", setup: func(x *qsTest) {
			key, until := "loom_unreachable", x.now
			x.q.RetryUntil, x.q.Attempts, x.q.RetryError = &until, 12, &key
		}},
		{name: "item moved", setup: func(x *qsTest) { x.item.Status = "done" }},
		{name: "item gone", setup: func(x *qsTest) { delete(x.items.byID, x.item.ID) }},
	}
	for _, end := range ends {
		for _, replaced := range []bool{false, true} {
			name := end.name + ", cancelled"
			if replaced {
				name = end.name + ", replaced"
			}
			t.Run(name, func(t *testing.T) {
				x := newQSTest(t)
				act := &fakeActivity{}
				x.log = act
				end.setup(x)
				var replacement *model.AgentQueuedStart
				x.queueDep = qsChangedAfterList{asFakeQueue: x.queue, then: func() {
					delete(x.queue.rows, x.item.ID)
					if replaced {
						replacement = &model.AgentQueuedStart{ID: uuid.New(), WorkItemID: x.item.ID,
							State: model.AgentQueuedStartQueued, CreatedAt: x.now, UpdatedAt: x.now}
						x.queue.rows[x.item.ID] = replacement
					}
				}}
				x.advance()

				if got := x.eventNames(x.item.ID); len(got) != 0 {
					t.Errorf("events %v, want none", got)
				}
				if got := act.all(); len(got) != 0 {
					t.Errorf("entries %+v, want none", got)
				}
				if len(x.starter.discards) != 0 {
					t.Errorf("discards %v, want none", x.starter.discards)
				}
				if replaced {
					if r := x.state(); r != replacement || r.State != model.AgentQueuedStartQueued || r.Error != nil {
						t.Errorf("row %+v, want the replacement still queued", r)
					}
				}
			})
		}
	}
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
// resolveStale (the old session, the item's latest session, the start's own
// marked row, the project, a mover that fails to load for a reason other than
// not found, the session a ready row waits on) and the failures of RecordRun,
// Retry and Release are not tested. Each only logs and returns, leaving the row to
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

	events := newMockWorkItemEventRepo()
	qs := e.queuedStarts(events)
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
	qs := e.queuedStarts(events)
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

	// The show rules for a pending start beyond AfterSessionID, and what it
	// waits on, from one ended latest session (nil: the item has none).
	later := func(e *asEnv) time.Time { return e.now.Add(time.Hour) }
	pending := []struct {
		name       string
		noSession  bool
		session    func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) // shapes the row and the start
		state      string
		status     string
		wantShown  bool
		wantWaitOn string
	}{
		{name: "no session: queued shows with a null session, waiting for loom", noSession: true, state: model.AgentQueuedStartQueued,
			wantShown: true, wantWaitOn: "loom"},
		{name: "no session: starting shows, a try under way", noSession: true, state: model.AgentQueuedStartStarting, wantShown: true, wantWaitOn: "closed"},
		{name: "no session: a failed start shows while the item is in to_status", noSession: true, state: model.AgentQueuedStartFailed,
			status: "design", wantShown: true, wantWaitOn: ""},
		{name: "no session: a failed start hides once the item moved on", noSession: true, state: model.AgentQueuedStartFailed,
			status: "review", wantShown: false},
		{name: "the session it waits on, closed", state: model.AgentQueuedStartQueued, wantShown: true, wantWaitOn: "closed",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				q.WaitFor = model.AgentQueuedStartWaitClosed
			}},
		{name: "the session it waits on, ready", state: model.AgentQueuedStartQueued, wantShown: true, wantWaitOn: "ready",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				q.WaitFor = model.AgentQueuedStartWaitReady
			}},
		{name: "a due next attempt is not backing off", state: model.AgentQueuedStartQueued, wantShown: true, wantWaitOn: "closed",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				past := e.now.Add(-time.Second)
				q.NextAttemptAt = &past
			}},
		{name: "a future next attempt waits for loom, before the session it follows", state: model.AgentQueuedStartQueued, wantShown: true, wantWaitOn: "loom",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				q.WaitFor = model.AgentQueuedStartWaitReady
				next := e.now.Add(time.Minute)
				q.NextAttemptAt = &next
			}},
		{name: "its own marked row with no loom ID is confirmed, before a future next attempt", state: model.AgentQueuedStartQueued, wantShown: true, wantWaitOn: "confirm",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				latest.QueuedStartID, latest.LoomSessionID, latest.EndedAt = &q.ID, nil, nil
				latest.Status = model.LoomSessionStarting
				q.AfterSessionID = nil
				next := e.now.Add(time.Minute)
				q.NextAttemptAt = &next
			}},
		{name: "a try under way with its own marked row is not confirmed", state: model.AgentQueuedStartStarting, wantShown: true, wantWaitOn: "closed",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				latest.QueuedStartID, latest.LoomSessionID, latest.EndedAt = &q.ID, nil, nil
				latest.Status = model.LoomSessionStarting
				q.AfterSessionID = nil
			}},
		{name: "a try under way, retried before, is not backing off", state: model.AgentQueuedStartStarting, wantShown: true, wantWaitOn: "closed",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				q.AfterSessionID = nil
				past := e.now.Add(-time.Second)
				q.NextAttemptAt = &past
			}},
		{name: "a try under way, waiting for a ready session, stays ready", state: model.AgentQueuedStartStarting, wantShown: true, wantWaitOn: "ready",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				q.WaitFor = model.AgentQueuedStartWaitReady
			}},
		{name: "its own marked row shows though a later one began after the move", state: model.AgentQueuedStartStarting, wantShown: true, wantWaitOn: "closed",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				latest.QueuedStartID = &q.ID
				latest.CreatedAt = later(e)
				q.AfterSessionID = nil
			}},
		{name: "waiting on no session: a session older than the move shows", state: model.AgentQueuedStartQueued, wantShown: true, wantWaitOn: "loom",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				latest.CreatedAt = e.now.Add(-time.Hour)
				q.AfterSessionID = nil
			}},
		{name: "waiting on no session: a session begun with the move shows", state: model.AgentQueuedStartQueued, wantShown: true, wantWaitOn: "loom",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				latest.CreatedAt = q.CreatedAt
				q.AfterSessionID = nil
			}},
		{name: "waiting on no session: a session begun after the move hides it", state: model.AgentQueuedStartQueued, wantShown: false,
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				latest.CreatedAt = later(e)
				q.AfterSessionID = nil
			}},
		{name: "a failed start is not waiting for anything", state: model.AgentQueuedStartFailed, status: "design", wantShown: true, wantWaitOn: "",
			session: func(e *asEnv, latest *model.LoomSession, q *model.AgentQueuedStart) {
				at := later(e)
				q.FailedAt = &at
				next := e.now.Add(time.Minute)
				q.NextAttemptAt = &next
			}},
	}
	for _, c := range pending {
		t.Run(c.name, func(t *testing.T) {
			e := newASEnv(t)
			var latest *model.LoomSession
			if !c.noSession {
				latest = e.sessions.rows[e.start(t).ID]
				ended := e.now
				latest.EndedAt = &ended
			}
			e.item.Status = "design"
			if c.status != "" {
				e.item.Status = c.status
			}
			q := &model.AgentQueuedStart{ID: uuid.New(), WorkItemID: e.item.ID, ToStatus: "design", State: c.state,
				CreatedAt: e.now, WaitFor: model.AgentQueuedStartWaitClosed}
			if latest != nil {
				q.AfterSessionID = &latest.ID
			}
			if c.state == model.AgentQueuedStartFailed {
				at, key := e.now.Add(time.Minute), "loom_rejected"
				q.FailedAt, q.Error = &at, &key
			}
			if c.session != nil {
				c.session(e, latest, q)
			}
			e.queue.rows[e.item.ID] = q

			view, err := e.svc.Get(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23)
			if !c.wantShown && c.noSession {
				if key, _ := model.ErrorKey(err); key != "agent_session_not_found" || !errors.Is(err, model.ErrNotFound) {
					t.Fatalf("got %+v, %v; want agent_session_not_found", view, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := view.QueuedStart != nil; got != c.wantShown {
				t.Fatalf("shown %v, want %v: %+v", got, c.wantShown, view.QueuedStart)
			}
			if (view.Session == nil) != c.noSession {
				t.Fatalf("session %+v, want nil %v", view.Session, c.noSession)
			}
			if view.QueuedWaitingFor != c.wantWaitOn {
				t.Fatalf("waiting for %q, want %q", view.QueuedWaitingFor, c.wantWaitOn)
			}
		})
	}

	t.Run("no session and no start is not found", func(t *testing.T) {
		e := newASEnv(t)
		_, err := e.svc.Get(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23)
		if key, _ := model.ErrorKey(err); key != "agent_session_not_found" {
			t.Fatalf("got %v", err)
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

			qs := e.queuedStarts(newMockWorkItemEventRepo())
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

// A queued start's continue-branch switch reaches the start's input, and the
// input the retry's confirm creates again from.
func TestQueuedStart_ContinueBranchSwitch(t *testing.T) {
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprint(on), func(t *testing.T) {
			x := newQSTest(t)
			x.q.ContinueBranch = on
			x.starter.startErrs = []error{qsUnconfirmed()}
			x.starter.onStart = func() {
				own := x.addOwn(x.now)
				own.QueuedStartID = x.starter.calls[0].in.QueuedStartID
			}
			x.starter.confirms = []qsResult{{adopted: true}}
			x.advance()
			x.untilDue()
			x.advance()

			if len(x.starter.calls) != 1 || x.starter.calls[0].in.ContinueBranch != on {
				t.Fatalf("starts %+v, want one with ContinueBranch %v", x.starter.calls, on)
			}
			if len(x.starter.confirmCalls) != 1 || x.starter.confirmCalls[0].create == nil ||
				x.starter.confirmCalls[0].create.In.ContinueBranch != on {
				t.Fatalf("confirms %+v, want one creating with ContinueBranch %v", x.starter.confirmCalls, on)
			}
		})
	}
}

// qsNotSent and qsUnconfirmed are Start's errors for a create that never
// connected and one loom gave no clear answer to.
func qsNotSent() error     { return fmt.Errorf("%w: %w", errStartNotSent, errLoomUnreachable()) }
func qsUnconfirmed() error { return fmt.Errorf("%w: %w", errStartUnconfirmed, errLoomUnreachable()) }

// qsLookupFailed is ConfirmStart's error for a lookup loom answered with err.
func qsLookupFailed(err error) error { return fmt.Errorf("%w: %w", errLookupFailed, err) }

// qsRetries is a queue that counts its Retry calls.
type qsRetries struct {
	*asFakeQueue
	n int
}

func (f *qsRetries) Retry(ctx context.Context, id uuid.UUID, key string, next, until, at time.Time) error {
	f.n++
	return f.asFakeQueue.Retry(ctx, id, key, next, until, at)
}

// qsFails is a queue that counts its Fail calls.
type qsFails struct {
	*asFakeQueue
	n int
}

func (f *qsFails) Fail(ctx context.Context, id uuid.UUID, key string, params map[string]string, at time.Time) (bool, error) {
	f.n++
	return f.asFakeQueue.Fail(ctx, id, key, params, at)
}

// state is the item's queued start, or nil once deleted.
func (x *qsTest) state() *model.AgentQueuedStart { return x.queue.rows[x.item.ID] }

// untilDue advances the clock to the row's next attempt, or by step when none
// is set.
func (x *qsTest) untilDue() {
	if r := x.state(); r != nil && r.NextAttemptAt != nil && r.NextAttemptAt.After(x.now) {
		x.now = *r.NextAttemptAt
	}
}

func TestQueuedStart_LoomDownRetriesUntilItWorks(t *testing.T) {
	x := newQSTest(t)
	t0 := x.now
	x.starter.startErrs = []error{qsNotSent(), qsNotSent(), qsNotSent()}
	var tries []time.Duration
	x.starter.onStart = func() { tries = append(tries, x.now.Sub(t0)) }
	for x.now.Before(t0.Add(3*time.Minute)) && x.state() != nil {
		x.advance()
		x.now = x.now.Add(time.Second)
	}

	want := []time.Duration{0, 15 * time.Second, 45 * time.Second, 105 * time.Second}
	if fmt.Sprint(tries) != fmt.Sprint(want) {
		t.Errorf("tries at %v, want %v", tries, want)
	}
	if x.state() != nil {
		t.Errorf("row %+v left after the start worked", x.state())
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_failed:queued_start_retrying,transition_action_run:started" {
		t.Errorf("events %v", got)
	}
	ev := x.events.events[x.item.ID][0]
	params, _ := ev.Metadata["reason_params"].(map[string]string)
	if params["until"] != t0.Add(time.Hour).Format(time.RFC3339) {
		t.Errorf("retrying event params %v, want until %s", ev.Metadata["reason_params"], t0.Add(time.Hour).Format(time.RFC3339))
	}
	if len(x.recorder.inputs) != 1 {
		t.Errorf("%d runs recorded, want 1", len(x.recorder.inputs))
	}
}

func TestQueuedStart_GivesUpAfterAnHour(t *testing.T) {
	x := newQSTest(t)
	t0 := x.now
	x.starter.err = qsNotSent()
	for i := 0; i < 100 && x.state().State != model.AgentQueuedStartFailed; i++ {
		x.advance()
		x.untilDue()
	}

	row := x.state()
	if row.State != model.AgentQueuedStartFailed || strVal(row.Error) != "loom_unreachable" {
		t.Fatalf("row %+v, want failed with loom_unreachable", row)
	}
	if row.FailedAt == nil || !row.FailedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("failed at %v, want %v", row.FailedAt, t0.Add(time.Hour))
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_failed:queued_start_retrying,transition_action_failed:loom_unreachable" {
		t.Errorf("events %v", got)
	}
	tries := len(x.starter.calls)
	x.now = x.now.Add(time.Hour)
	x.advance()
	if len(x.starter.calls) != tries {
		t.Errorf("%d starts after giving up", len(x.starter.calls)-tries)
	}
}

func TestQueuedStart_NextAttemptIsCappedAtTheLimit(t *testing.T) {
	x := newQSTest(t)
	until, key := x.now.Add(2*time.Minute), "loom_unreachable"
	x.q.RetryUntil, x.q.Attempts, x.q.RetryError = &until, 6, &key
	x.starter.err = qsNotSent()
	x.advance()

	row := x.state()
	if row.State != model.AgentQueuedStartQueued || row.NextAttemptAt == nil || !row.NextAttemptAt.Equal(until) || row.Attempts != 7 {
		t.Fatalf("row %+v, want queued, attempt 7, next at %v", row, until)
	}
	if got := x.eventNames(x.item.ID); len(got) != 0 {
		t.Errorf("events %v, want none: the retrying event was already recorded", got)
	}
}

func TestQueuedStart_UnauthorizedForAnHourFailsWithIt(t *testing.T) {
	x := newQSTest(t)
	t0 := x.now
	own := x.addOwn(x.now.Add(-time.Minute))
	x.starter.confirms = []qsResult{{err: qsLookupFailed(errLoomUnauthorized())}}
	var tries []time.Duration
	for i := 0; i < 100 && x.state().State != model.AgentQueuedStartFailed; i++ {
		before := len(x.starter.confirmCalls)
		x.advance()
		if len(x.starter.confirmCalls) > before {
			tries = append(tries, x.now.Sub(t0))
		}
		x.untilDue()
	}

	if len(tries) < 4 || tries[1] != 15*time.Second || tries[2] != 45*time.Second || tries[3] != 105*time.Second {
		t.Errorf("tries at %v, want the backoff", tries)
	}
	row := x.state()
	if row.State != model.AgentQueuedStartFailed || strVal(row.Error) != "loom_unauthorized" || !row.FailedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("row %+v, want failed with loom_unauthorized at the limit", row)
	}
	if len(x.starter.calls) != 0 {
		t.Errorf("%d starts, want none: the start has its own row", len(x.starter.calls))
	}
	if fmt.Sprint(x.starter.discards) != fmt.Sprint([]uuid.UUID{own.ID}) {
		t.Errorf("discards %v, want the own row %s", x.starter.discards, own.ID)
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_failed:queued_start_retrying,transition_action_failed:loom_unauthorized" {
		t.Errorf("events %v", got)
	}
}

// The queued start waits on a closed session (it has an anchor): the row its
// unclear create left is the item's latest, and does not supersede it.
func TestQueuedStart_UnclearThenAdopted(t *testing.T) {
	x := newQSTest(t)
	var own *model.LoomSession
	x.starter.startErrs = []error{qsUnconfirmed()}
	x.starter.onStart = func() {
		own = x.addOwn(x.now)
		own.QueuedStartID = x.starter.calls[0].in.QueuedStartID
	}
	x.starter.confirms = []qsResult{{adopted: true}}
	x.advance()
	if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued || strVal(row.RetryError) != "loom_unreachable" {
		t.Fatalf("row %+v, want queued to retry", row)
	}
	x.untilDue()
	x.advance()

	if len(x.starter.calls) != 1 || len(x.starter.confirmCalls) != 1 {
		t.Fatalf("%d starts and %d confirms, want 1 and 1", len(x.starter.calls), len(x.starter.confirmCalls))
	}
	cc := x.starter.confirmCalls[0]
	if cc.row.ID != own.ID || cc.create == nil {
		t.Fatalf("confirm %+v, want the own row with a create", cc)
	}
	if cc.create.ProjectKey != "PROJ" || cc.create.ItemNumber != 1 || cc.create.Info.UserID != x.mover.ID ||
		fmt.Sprint(cc.create.In) != fmt.Sprint(x.starter.calls[0].in) {
		t.Errorf("create %+v, want Start's input %+v", cc.create, x.starter.calls[0].in)
	}
	if x.state() != nil {
		t.Error("the queued start is still stored after its session was adopted")
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_failed:queued_start_retrying,transition_action_run:started" {
		t.Errorf("events %v", got)
	}
	if ev := x.events.events[x.item.ID][1]; ev.Metadata["session_id"] != own.ID.String() {
		t.Errorf("started event for %v, want %s", ev.Metadata["session_id"], own.ID)
	}
	if len(x.recorder.inputs) != 1 || x.recorder.inputs[0].Dispatch.RowID != own.ID || !x.recorder.inputs[0].Dispatch.SentAt.Equal(own.CreatedAt) {
		t.Errorf("runs %+v, want one for the own row sent at its creation", x.recorder.inputs)
	}
}

func TestQueuedStart_ClosingOwnRowIsNeverCreatedAgain(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-time.Minute))
	own.CloseRequestedAt = &x.now
	x.advance()

	if len(x.starter.confirmCalls) != 1 || !lookupOnlyCall(x.starter.confirmCalls[0]) {
		t.Fatalf("confirms %+v, want one lookup only", x.starter.confirmCalls)
	}
	if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued || row.Attempts != 1 {
		t.Errorf("row %+v, want queued to look again", row)
	}
	if len(x.starter.calls) != 0 || len(x.starter.discards) != 0 {
		t.Errorf("%d starts and discards %v", len(x.starter.calls), x.starter.discards)
	}
}

// failedThenDiscarded asserts the row failed with key, with its failed event,
// before the own row was discarded.
func (x *qsTest) failedThenDiscarded(key string, own *model.LoomSession) {
	x.t.Helper()
	row := x.state()
	if row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != key {
		x.t.Fatalf("row %+v, want failed with %s", row, key)
	}
	if fmt.Sprint(x.starter.discards) != fmt.Sprint([]uuid.UUID{own.ID}) {
		x.t.Errorf("discards %v, want the own row %s", x.starter.discards, own.ID)
	}
	if x.sessions.rows[own.ID] != nil {
		x.t.Error("the own row is still stored")
	}
}

// orderAtDiscard records, when the own row is discarded, the queued start's
// state and the item's events then.
func (x *qsTest) orderAtDiscard() *string {
	var seen string
	x.starter.onDiscard = func(*model.LoomSession) {
		seen = x.state().State + " " + strings.Join(x.eventNames(x.item.ID), ",")
	}
	return &seen
}

func TestQueuedStart_OlderLoomFailsThenDiscards(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-time.Minute))
	x.starter.confirms = []qsResult{{err: fmt.Errorf("%w: %w", errLookupUnsupported, errLoomUnreachable())}}
	seen := x.orderAtDiscard()
	x.advance()

	x.failedThenDiscarded("loom_unreachable", own)
	if want := "failed transition_action_failed:loom_unreachable"; *seen != want {
		t.Errorf("at the discard %q, want %q", *seen, want)
	}
}

func TestQueuedStart_GiveUpFailsBeforeItDiscards(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-time.Hour))
	until, key := x.now, "loom_unreachable"
	x.q.RetryUntil, x.q.Attempts, x.q.RetryError = &until, 12, &key
	seen := x.orderAtDiscard()
	x.advance()

	x.failedThenDiscarded("loom_unreachable", own)
	if want := "failed transition_action_failed:loom_unreachable"; *seen != want {
		t.Errorf("at the discard %q, want %q", *seen, want)
	}
	if len(x.starter.calls) != 0 || len(x.starter.confirmCalls) != 1 || !lookupOnlyCall(x.starter.confirmCalls[0]) {
		t.Errorf("starts %d, confirms %+v at the limit, want no start and one lookup that creates nothing",
			len(x.starter.calls), x.starter.confirmCalls)
	}
}

// At its limit a start with an unconfirmed own row asks loom once more: a
// session found is adopted and the start finishes; nothing found, or a lookup
// that fails, fails the start and discards the row.
func TestQueuedStart_GiveUpLooksUpOnceMore(t *testing.T) {
	for _, tc := range []struct {
		name    string
		confirm qsResult
		adopted bool
	}{
		{name: "adopted", confirm: qsResult{adopted: true}, adopted: true},
		{name: "nothing found", confirm: qsResult{}},
		{name: "lookup failed", confirm: qsResult{err: qsLookupFailed(errLoomUnreachable())}},
		{name: "an older loom", confirm: qsResult{err: fmt.Errorf("%w: %w", errLookupUnsupported, errLoomUnreachable())}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newQSTest(t)
			fails := &qsFails{asFakeQueue: x.queue}
			x.queueDep = fails
			own := x.addOwn(x.now.Add(-time.Hour))
			until, key := x.now, "loom_unreachable"
			x.q.RetryUntil, x.q.Attempts, x.q.RetryError = &until, 12, &key
			x.starter.confirms = []qsResult{tc.confirm}
			x.advance()

			if len(x.starter.confirmCalls) != 1 || !lookupOnlyCall(x.starter.confirmCalls[0]) || x.starter.confirmCalls[0].row.ID != own.ID {
				t.Fatalf("confirms %+v, want one lookup of the own row that creates nothing", x.starter.confirmCalls)
			}
			if len(x.starter.calls) != 0 {
				t.Errorf("%d starts, want none", len(x.starter.calls))
			}
			if !tc.adopted {
				x.failedThenDiscarded("loom_unreachable", own)
				return
			}
			if x.state() != nil || fails.n != 0 || len(x.starter.discards) != 0 {
				t.Fatalf("row %+v, %d fails, discards %v; want the row deleted, never failed, nothing discarded",
					x.state(), fails.n, x.starter.discards)
			}
			if got := strings.Join(x.eventNames(x.item.ID), ","); got != "transition_action_run:started" {
				t.Errorf("events %q, want the start recorded", got)
			}
		})
	}
}

// qsFoundUnrecorded is ConfirmStart's error for a lookup that found the session
// but could not store its loom ID on the row.
func qsFoundUnrecorded() error {
	return fmt.Errorf("%w: recording the found loom session id: %w", errStartUnconfirmed, errors.New("db down"))
}

// A last lookup that finds the session but fails to record it fails the start
// and keeps the row, which holds a live session's keys: the sweep looks it up
// again, here in the same pass, and adopts it.
func TestQueuedStart_GiveUpKeepsAFoundSessionItCouldNotRecord(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-time.Hour))
	until, key := x.now, "loom_unreachable"
	x.q.RetryUntil, x.q.Attempts, x.q.RetryError = &until, 12, &key
	x.starter.confirms = []qsResult{{err: qsFoundUnrecorded()}, {adopted: true}}
	x.advance()

	if row := x.state(); row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != "loom_unreachable" {
		t.Fatalf("row %+v, want failed with loom_unreachable", row)
	}
	if got := strings.Join(x.eventNames(x.item.ID), ","); got != "transition_action_failed:loom_unreachable" {
		t.Errorf("events %q, want the failure recorded", got)
	}
	if len(x.starter.discards) != 0 {
		t.Errorf("discards %v, want none", x.starter.discards)
	}
	if len(x.starter.confirmCalls) != 2 || x.starter.confirmCalls[1].row.ID != own.ID {
		t.Fatalf("%d confirms, want the last lookup, then the sweep's of the own row", len(x.starter.confirmCalls))
	}
	if stored := x.sessions.rows[own.ID]; stored == nil || stored.LoomSessionID == nil {
		t.Errorf("own row %+v, want it kept and adopted by the sweep", stored)
	}
}

// A row the sweep finds at its limit but fails to record is kept, its keys
// with it, for the next sweep to look up again.
func TestQueuedStart_SweepKeepsAFoundSessionItCouldNotRecord(t *testing.T) {
	x := newQSTest(t)
	own := x.unwanted()
	own.CreatedAt = x.now.Add(-time.Hour)
	x.starter.confirms = []qsResult{{err: qsFoundUnrecorded()}}
	x.advance()

	if len(x.starter.confirmCalls) != 1 || len(x.starter.discards) != 0 || x.sessions.rows[own.ID] == nil {
		t.Errorf("%d confirms, discards %v, row kept %v; want one lookup and the row kept",
			len(x.starter.confirmCalls), x.starter.discards, x.sessions.rows[own.ID] != nil)
	}
}

// A row that waits for its session to be ready gives up with the reason its
// session gives, when it never had a transient one.
func TestQueuedStart_ReadyRowGivesUpWithTheSessionsState(t *testing.T) {
	for status, want := range map[string]string{
		"Paused": "agent_session_paused", "Recoverable": "agent_session_paused", "Loading": "agent_session_starting",
	} {
		t.Run(status, func(t *testing.T) {
			x := newQSTest(t)
			x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep, x.old.Status = nil, nil, nil, status
			until := x.now
			x.q.WaitFor, x.q.RetryUntil = model.AgentQueuedStartWaitReady, &until
			x.advance()

			if row := x.state(); row.State != model.AgentQueuedStartFailed || strVal(row.Error) != want {
				t.Fatalf("row %+v, want failed with %s", row, want)
			}
			if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_failed:"+want {
				t.Errorf("events %v", got)
			}
		})
	}
}

// Before its limit, a row that waits for its session to be ready is not tried
// here (its wait and its try are the prompt's).
func TestQueuedStart_ReadyRowIsNotStarted(t *testing.T) {
	x := newQSTest(t)
	x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep, x.old.Status = nil, nil, nil, "Paused"
	until := x.now.Add(time.Hour)
	x.q.WaitFor, x.q.RetryUntil = model.AgentQueuedStartWaitReady, &until
	x.advance()

	if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued {
		t.Fatalf("row %+v, want it still queued", row)
	}
	if len(x.starter.calls) != 0 || len(x.starter.confirmCalls) != 0 {
		t.Errorf("%d starts and %d confirms", len(x.starter.calls), len(x.starter.confirmCalls))
	}
}

func TestQueuedStart_RefusedAtCreateAgainDiscards(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-time.Minute))
	x.starter.confirms = []qsResult{{err: errLoomRejected(409, "title taken")}}
	seen := x.orderAtDiscard()
	x.advance()

	x.failedThenDiscarded("loom_rejected", own)
	if want := "failed transition_action_failed:loom_rejected"; *seen != want {
		t.Errorf("at the discard %q, want %q", *seen, want)
	}
}

func TestQueuedStart_FailedCheckLeavesTheRowToTheSweep(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-time.Minute))
	x.starter.confirms = []qsResult{{err: errAgentNotAssignee()}}
	x.advance()

	if row := x.state(); row.State != model.AgentQueuedStartFailed || strVal(row.Error) != "agent_not_assignee" {
		t.Fatalf("row %+v, want failed with agent_not_assignee", row)
	}
	if len(x.starter.discards) != 0 || x.sessions.rows[own.ID] == nil {
		t.Errorf("discards %v, want the own row left", x.starter.discards)
	}
}

// A confirm that ends with no error key (a store failure after loom answered,
// or in the checks before a create again) is a failed try, never a failure for
// good, and keeps the own row.
func TestQueuedStart_UnkeyedUnclearConfirmRetries(t *testing.T) {
	for name, res := range map[string]qsResult{
		"not found":         {},
		"unclear, no key":   {err: fmt.Errorf("%w: recording the loom session id: %w", errStartUnconfirmed, errors.New("db down"))},
		"never sent, keyed": {err: qsNotSent()},
	} {
		t.Run(name, func(t *testing.T) {
			x := newQSTest(t)
			own := x.addOwn(x.now.Add(-time.Minute))
			x.starter.confirms = []qsResult{res}
			x.advance()

			if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued || strVal(row.RetryError) != "loom_unreachable" {
				t.Fatalf("row %+v, want queued to retry with loom_unreachable", row)
			}
			if len(x.starter.discards) != 0 || x.sessions.rows[own.ID] == nil {
				t.Errorf("discards %v, want the own row kept", x.starter.discards)
			}
		})
	}
}

func TestQueuedStart_ChecksRunBeforeEveryTry(t *testing.T) {
	cases := []struct {
		name       string
		own        bool // the first try leaves a marked row
		change     func(x *qsTest)
		wantState  string // "" when deleted
		wantEvent  string // the event after the retrying one
		wantStarts int
	}{
		{name: "item moved", change: func(x *qsTest) { x.item.Status = "done" },
			wantEvent: "transition_action_failed:" + queuedStartItemMoved},
		{name: "item moved, own row kept", own: true, change: func(x *qsTest) { x.item.Status = "done" },
			wantEvent: "transition_action_failed:" + queuedStartItemMoved},
		{name: "mover inactive", change: func(x *qsTest) { x.mover.IsActive = false },
			wantState: model.AgentQueuedStartFailed, wantEvent: "transition_action_failed:" + queuedStartMoverInactive},
		{name: "hand-started newer session", change: func(x *qsTest) {
			id := uuid.New()
			x.sessions.rows[id] = &model.LoomSession{ID: id, WorkItemID: x.item.ID, CreatedAt: x.now}
		}},
		{name: "cancelled", change: func(x *qsTest) { delete(x.queue.rows, x.item.ID) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := newQSTest(t)
			var own *model.LoomSession
			if c.own {
				x.starter.startErrs = []error{qsUnconfirmed()}
				x.starter.onStart = func() { own = x.addOwn(x.now) }
			} else {
				x.starter.startErrs = []error{qsNotSent()}
			}
			x.advance()
			x.untilDue()
			c.change(x)
			x.advance()

			// The kept own row is fresh, so the sweep leaves it for now.
			if len(x.starter.calls) != 1 || len(x.starter.confirmCalls) != 0 {
				t.Errorf("%d starts and %d confirms, want 1 and 0", len(x.starter.calls), len(x.starter.confirmCalls))
			}
			row := x.state()
			switch {
			case c.wantState == "" && row != nil:
				t.Errorf("row %+v, want it dropped", row)
			case c.wantState != "" && (row == nil || row.State != c.wantState):
				t.Errorf("row %+v, want %s", row, c.wantState)
			}
			want := []string{"transition_action_failed:queued_start_retrying"}
			if c.wantEvent != "" {
				want = append(want, c.wantEvent)
			}
			if got := x.eventNames(x.item.ID); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("events %v, want %v", got, want)
			}
			if own != nil && (len(x.starter.discards) != 0 || x.sessions.rows[own.ID] == nil) {
				t.Errorf("discards %v, want the own row left to the sweep", x.starter.discards)
			}
		})
	}
}

func TestQueuedStart_NullAnchorStartsWhenDue(t *testing.T) {
	t.Run("due", func(t *testing.T) {
		x := newQSTest(t)
		past := x.now.Add(-time.Second)
		x.q.AfterSessionID, x.q.NextAttemptAt = nil, &past
		x.advance()
		if len(x.starter.calls) != 1 || x.state() != nil {
			t.Fatalf("%d starts, row %+v, want one start and the row gone", len(x.starter.calls), x.state())
		}
	})
	t.Run("not due", func(t *testing.T) {
		x := newQSTest(t)
		future := x.now.Add(time.Second)
		x.q.AfterSessionID, x.q.NextAttemptAt = nil, &future
		if due, _ := x.queue.ListDue(context.Background(), x.now, x.now.Add(-agentStaleStart), 10); len(due) != 0 {
			t.Fatalf("ListDue returned %+v", due)
		}
		x.advance()
		if len(x.starter.calls) != 0 || x.state() == nil || x.state().State != model.AgentQueuedStartQueued {
			t.Fatalf("%d starts, row %+v, want it left queued", len(x.starter.calls), x.state())
		}
	})
	t.Run("a session newer than the start supersedes it", func(t *testing.T) {
		x := newQSTest(t)
		x.q.AfterSessionID = nil
		id := uuid.New()
		x.sessions.rows[id] = &model.LoomSession{ID: id, WorkItemID: x.item.ID, CreatedAt: x.q.CreatedAt.Add(time.Second)}
		x.advance()
		if len(x.starter.calls) != 0 || x.state() != nil {
			t.Fatalf("%d starts, row %+v, want it dropped", len(x.starter.calls), x.state())
		}
		if got := x.eventNames(x.item.ID); len(got) != 0 {
			t.Errorf("events %v, want none", got)
		}
	})
	t.Run("its own row does not supersede it", func(t *testing.T) {
		x := newQSTest(t)
		x.q.AfterSessionID = nil
		x.addOwn(x.q.CreatedAt.Add(time.Second))
		x.advance()
		if len(x.starter.confirmCalls) != 1 || x.state() == nil {
			t.Fatalf("%d confirms, row %+v, want a confirm and the row kept", len(x.starter.confirmCalls), x.state())
		}
	})
}

func TestQueuedStart_OwnRowWithALoomIDFinishesTheStart(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-time.Minute))
	loomID := int64(9)
	own.LoomSessionID = &loomID
	x.advance()
	x.advance()

	if len(x.starter.calls) != 0 || len(x.starter.confirmCalls) != 0 {
		t.Errorf("%d starts and %d confirms, want no loom call", len(x.starter.calls), len(x.starter.confirmCalls))
	}
	if x.state() != nil {
		t.Error("the queued start is still stored")
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_run:started" {
		t.Errorf("events %v, want the start recorded once", got)
	}
	if len(x.recorder.inputs) != 1 || x.recorder.inputs[0].Dispatch.RowID != own.ID || !x.recorder.inputs[0].Dispatch.SentAt.Equal(own.CreatedAt) {
		t.Errorf("runs %+v", x.recorder.inputs)
	}
}

func TestQueuedStart_Stale(t *testing.T) {
	loomID := int64(11)
	cases := []struct {
		name       string
		setup      func(x *qsTest)
		wantState  string // "" when deleted
		wantKey    string
		wantEvents []string
		wantNext   string // the next run's loom call: "start", "confirm" or ""
	}{
		{name: "own row with a loom ID: the start worked", setup: func(x *qsTest) {
			x.addOwn(x.now.Add(-9 * time.Minute)).LoomSessionID = &loomID
		}, wantEvents: []string{"transition_action_run:started"}},
		{name: "own row without one: released to be confirmed", setup: func(x *qsTest) {
			x.addOwn(x.now.Add(-9 * time.Minute))
		}, wantState: model.AgentQueuedStartQueued, wantNext: "confirm"},
		{name: "no own row, a ready row's open session", setup: func(x *qsTest) {
			x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep, x.old.LoomSessionID = nil, nil, nil, &loomID
			x.q.WaitFor = model.AgentQueuedStartWaitReady
		}, wantState: model.AgentQueuedStartFailed, wantKey: queuedStartInterrupted,
			wantEvents: []string{"transition_action_failed:" + queuedStartInterrupted}},
		{name: "no own row, a ready row's session with no loom ID: released", setup: func(x *qsTest) {
			x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep = nil, nil, nil
			x.q.WaitFor = model.AgentQueuedStartWaitReady
		}, wantState: model.AgentQueuedStartQueued},
		{name: "no own row: released to be tried again", wantState: model.AgentQueuedStartQueued, wantNext: "start"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := newQSTest(t)
			x.q.State, x.q.UpdatedAt = model.AgentQueuedStartStarting, x.now.Add(-10*time.Minute)
			if c.setup != nil {
				c.setup(x)
			}
			x.advance()

			if len(x.starter.calls) != 0 || len(x.starter.confirmCalls) != 0 || len(x.starter.discards) != 0 {
				t.Errorf("%d starts, %d confirms, discards %v, want none", len(x.starter.calls), len(x.starter.confirmCalls), x.starter.discards)
			}
			row := x.state()
			switch {
			case c.wantState == "" && row != nil:
				t.Errorf("row %+v, want it deleted", row)
			case c.wantState != "" && (row == nil || row.State != c.wantState || (row.Error == nil) != (c.wantKey == "") ||
				(c.wantKey != "" && *row.Error != c.wantKey)):
				t.Errorf("row %+v, want %s %s", row, c.wantState, c.wantKey)
			}
			if got := x.eventNames(x.item.ID); strings.Join(got, ",") != strings.Join(c.wantEvents, ",") {
				t.Errorf("events %v, want %v", got, c.wantEvents)
			}
			x.advance()
			if got := strings.Join(x.starter.log, ","); got != c.wantNext {
				t.Errorf("the next run called %q, want %q", got, c.wantNext)
			}
		})
	}
}

func TestQueuedStart_ClaimLostDoesNothing(t *testing.T) {
	for _, withOwn := range []bool{false, true} {
		t.Run(fmt.Sprint("own row ", withOwn), func(t *testing.T) {
			x := newQSTest(t)
			if withOwn {
				x.addOwn(x.now.Add(-time.Minute))
			}
			x.queueDep = qsClaimLost{x.queue}
			x.advance()
			if len(x.starter.calls) != 0 || len(x.starter.confirmCalls) != 0 {
				t.Errorf("%d starts and %d confirms, want none", len(x.starter.calls), len(x.starter.confirmCalls))
			}
			if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued {
				t.Errorf("row %+v, want it left queued", row)
			}
		})
	}
}

// Loom refusing a fresh create, 401 included, fails the start at once.
func TestQueuedStart_UnauthorizedStartFailsWithoutRetry(t *testing.T) {
	x := newQSTest(t)
	retries := &qsRetries{asFakeQueue: x.queue}
	x.queueDep = retries
	x.starter.err = errLoomUnauthorized()
	x.advance()

	if row := x.state(); row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != "loom_unauthorized" {
		t.Fatalf("row %+v, want failed with loom_unauthorized", row)
	}
	if retries.n != 0 || len(x.starter.calls) != 1 {
		t.Errorf("%d Retry calls and %d starts, want 0 and 1", retries.n, len(x.starter.calls))
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_failed:loom_unauthorized" {
		t.Errorf("events %v", got)
	}
}

// A lookup loom refused (400) is a failed try: retried, the own row kept.
func TestQueuedStart_RefusedLookupRetries(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-time.Minute))
	x.starter.confirms = []qsResult{{err: qsLookupFailed(errLoomRejected(400, "bad query"))}}
	x.advance()

	if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued || strVal(row.RetryError) != "loom_rejected" || row.Attempts != 1 {
		t.Fatalf("row %+v, want queued to retry with loom_rejected", row)
	}
	if len(x.starter.discards) != 0 || x.sessions.rows[own.ID] == nil {
		t.Errorf("discards %v, want the own row kept", x.starter.discards)
	}
}

// Loom refusing the create again with a 401 (not a lookup) fails the start and
// leaves the own row to the sweep.
func TestQueuedStart_UnauthorizedCreateAgainFails(t *testing.T) {
	x := newQSTest(t)
	retries := &qsRetries{asFakeQueue: x.queue}
	x.queueDep = retries
	own := x.addOwn(x.now.Add(-time.Minute))
	x.starter.confirms = []qsResult{{err: errLoomUnauthorized()}}
	x.advance()

	if row := x.state(); row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != "loom_unauthorized" {
		t.Fatalf("row %+v, want failed with loom_unauthorized", row)
	}
	if retries.n != 0 {
		t.Errorf("%d Retry calls, want none", retries.n)
	}
	if len(x.starter.discards) != 0 || x.sessions.rows[own.ID] == nil {
		t.Errorf("discards %v, want the own row left to the sweep", x.starter.discards)
	}
}

// A session that exists is never reported as failed: an own row with a loom ID
// finishes the start even past its give-up time.
func TestQueuedStart_OwnRowWithALoomIDPastTheLimitFinishes(t *testing.T) {
	x := newQSTest(t)
	fails := &qsFails{asFakeQueue: x.queue}
	x.queueDep = fails
	own := x.addOwn(x.now.Add(-time.Hour))
	loomID := int64(12)
	own.LoomSessionID = &loomID
	until, key := x.now.Add(-time.Minute), "loom_unreachable"
	x.q.RetryUntil, x.q.Attempts, x.q.RetryError = &until, 12, &key
	x.advance()
	x.advance()

	if fails.n != 0 || x.state() != nil {
		t.Fatalf("%d Fail calls, row %+v, want no Fail and the row gone", fails.n, x.state())
	}
	if got := x.eventNames(x.item.ID); strings.Join(got, ",") != "transition_action_run:started" {
		t.Errorf("events %v, want the start recorded once", got)
	}
	if len(x.starter.discards) != 0 || len(x.starter.calls) != 0 || len(x.starter.confirmCalls) != 0 {
		t.Errorf("discards %v, %d starts, %d confirms, want none", x.starter.discards, len(x.starter.calls), len(x.starter.confirmCalls))
	}
}

// qsCounted is a queue that counts both its Retry and its Fail calls.
type qsCounted struct {
	*qsRetries
	fails *qsFails
}

func (f qsCounted) Fail(ctx context.Context, id uuid.UUID, key string, params map[string]string, at time.Time) (bool, error) {
	return f.fails.Fail(ctx, id, key, params, at)
}

// An unkeyed, unmarked confirm error (a store failure in the lookup's held-ID
// check) is retried with loom_unreachable: loom may hold the session.
func TestQueuedStart_UnkeyedConfirmErrorRetries(t *testing.T) {
	x := newQSTest(t)
	retries := &qsRetries{asFakeQueue: x.queue}
	fails := &qsFails{asFakeQueue: x.queue}
	x.queueDep = qsCounted{retries, fails}
	own := x.addOwn(x.now.Add(-time.Minute))
	x.starter.confirms = []qsResult{{err: fmt.Errorf("checking whether loom session 9 is taken: %w", errors.New("db down"))}}
	x.advance()

	if retries.n != 1 || fails.n != 0 {
		t.Fatalf("%d Retry and %d Fail calls, want 1 and 0", retries.n, fails.n)
	}
	if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued || strVal(row.RetryError) != "loom_unreachable" {
		t.Fatalf("row %+v, want queued to retry with loom_unreachable", row)
	}
	if len(x.starter.discards) != 0 || x.sessions.rows[own.ID] == nil {
		t.Errorf("discards %v, want the own row kept", x.starter.discards)
	}
}

// An unkeyed error from a fresh Start failed inside Weaver: the start fails.
func TestQueuedStart_UnkeyedStartErrorFails(t *testing.T) {
	x := newQSTest(t)
	retries := &qsRetries{asFakeQueue: x.queue}
	x.queueDep = retries
	x.starter.err = errors.New("db down")
	x.advance()

	if row := x.state(); row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != reasonTransitionDispatchError {
		t.Fatalf("row %+v, want failed with %s", row, reasonTransitionDispatchError)
	}
	if retries.n != 0 {
		t.Errorf("%d Retry calls, want none", retries.n)
	}
}

// readyRow makes the test's queued start wait for the item's session to be
// ready: the session is open, with a loom ID, stored with status, and the row
// gives up an hour after the move. The prompt carries no post-output note.
func (x *qsTest) readyRow(status string) {
	x.t.Helper()
	loomID := int64(7)
	x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep = nil, nil, nil
	x.old.Status, x.old.LoomSessionID = status, &loomID
	until := x.now.Add(time.Hour)
	x.q.WaitFor, x.q.RetryUntil, x.q.PostOutput = model.AgentQueuedStartWaitReady, &until, false
}

func qsPromptNotSent() error {
	return fmt.Errorf("%w: %w", errPromptNotSent, errLoomUnreachable())
}

// What a start waiting for its session to be ready does, by the session's
// state and by what loom says to the prompt.
func TestQueuedStart_Ready(t *testing.T) {
	prompted := &SessionDispatch{Outcome: DispatchPrompted}
	cases := []struct {
		name string
		// setup runs after readyRow; answer is PromptQueued's.
		setup  func(x *qsTest)
		answer qsPrompt

		wantLog    string // the starter's calls
		wantState  string // "" when the row is deleted
		wantError  string // the row's error, or its retry error when queued
		wantEvents string
	}{
		{name: "the session is gone", setup: func(x *qsTest) { x.q.AfterSessionID = nil; delete(x.sessions.rows, x.old.ID) },
			wantLog: "start", wantState: "", wantEvents: "transition_action_run:started"},
		{name: "the anchor row is deleted", setup: func(x *qsTest) { delete(x.sessions.rows, x.old.ID) },
			wantLog: "start", wantState: "", wantEvents: "transition_action_run:started"},
		{name: "the session ended", setup: func(x *qsTest) { at := x.now.Add(-time.Minute); x.old.EndedAt = &at },
			wantLog: "start", wantState: "", wantEvents: "transition_action_run:started"},
		{name: "the session is closing", setup: func(x *qsTest) { at := x.now.Add(-time.Minute); x.old.CloseRequestedAt = &at },
			wantState: model.AgentQueuedStartQueued},
		{name: "the session has no loom ID", setup: func(x *qsTest) { x.old.LoomSessionID = nil },
			wantState: model.AgentQueuedStartQueued},
		{name: "prompt sent", answer: qsPrompt{d: prompted}, wantLog: "prompt", wantState: "",
			wantEvents: "transition_action_run:prompted"},
		{name: "cannot take it yet", wantLog: "prompt", wantState: model.AgentQueuedStartQueued},
		{name: "never connected", answer: qsPrompt{err: qsPromptNotSent()}, wantLog: "prompt",
			wantState: model.AgentQueuedStartQueued, wantError: "loom_unreachable",
			wantEvents: "transition_action_failed:queued_start_retrying"},
		{name: "never connected, no key", answer: qsPrompt{err: fmt.Errorf("%w: boom", errPromptNotSent)}, wantLog: "prompt",
			wantState: model.AgentQueuedStartQueued, wantError: "loom_unreachable",
			wantEvents: "transition_action_failed:queued_start_retrying"},
		{name: "the session is gone from loom", answer: qsPrompt{err: errAgentSessionGone()}, wantLog: "prompt",
			wantState: model.AgentQueuedStartQueued},
		{name: "loom refuses", answer: qsPrompt{err: errLoomRejected(400, "no")}, wantLog: "prompt",
			wantState: model.AgentQueuedStartFailed, wantError: "loom_rejected", wantEvents: "transition_action_failed:loom_rejected"},
		{name: "no clear answer", answer: qsPrompt{err: errLoomUnreachable()}, wantLog: "prompt",
			wantState: model.AgentQueuedStartFailed, wantError: "loom_unreachable", wantEvents: "transition_action_failed:loom_unreachable"},
		{name: "an unkeyed failure", answer: qsPrompt{err: errors.New("store")}, wantLog: "prompt",
			wantState: model.AgentQueuedStartFailed, wantError: reasonTransitionDispatchError,
			wantEvents: "transition_action_failed:" + reasonTransitionDispatchError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := newQSTest(t)
			x.readyRow("Idle")
			if tc.setup != nil {
				tc.setup(x)
			}
			if tc.answer != (qsPrompt{}) {
				if tc.answer.d != nil {
					tc.answer.d = &SessionDispatch{RowID: x.old.ID, Outcome: DispatchPrompted}
				}
				x.starter.prompts = []qsPrompt{tc.answer}
			}
			x.advance()

			if got := strings.Join(x.starter.log, ","); got != tc.wantLog {
				t.Errorf("starter calls %q, want %q", got, tc.wantLog)
			}
			row := x.state()
			switch {
			case tc.wantState == "" && row != nil:
				t.Fatalf("row %+v, want it deleted", row)
			case tc.wantState != "" && (row == nil || row.State != tc.wantState):
				t.Fatalf("row %+v, want %s", row, tc.wantState)
			}
			if row != nil {
				got := strVal(row.Error)
				if row.State == model.AgentQueuedStartQueued {
					got = strVal(row.RetryError)
				}
				if got == "<nil>" {
					got = ""
				}
				if got != tc.wantError {
					t.Errorf("row error %q, want %q", got, tc.wantError)
				}
			}
			if got := strings.Join(x.eventNames(x.item.ID), ","); got != tc.wantEvents {
				t.Errorf("events %q, want %q", got, tc.wantEvents)
			}
			if tc.wantLog == "prompt" {
				if rows := x.starter.promptRows; len(rows) != 1 || rows[0].ID != x.old.ID {
					t.Fatalf("prompted %+v, want the item's open session", rows)
				}
				if got := x.starter.promptCalls[0]; got != x.q.Prompt {
					t.Errorf("prompt %q, want the stored one", got)
				}
				if got := x.starter.promptBy; len(got) != 1 || got[0] != x.mover.ID {
					t.Errorf("prompted on behalf of %v, want the mover %v", got, x.mover.ID)
				}
			}
		})
	}
}

// The prompt is the stored one plus the note the move would have added, and
// is sent once: the run is recorded and the row is gone.
func TestQueuedStart_ReadySendsThePostOutputNoteOnce(t *testing.T) {
	x := newQSTest(t)
	x.readyRow("Idle")
	x.q.PostOutput = true
	sentAt := x.now
	x.starter.prompts = []qsPrompt{{d: &SessionDispatch{RowID: x.old.ID, Outcome: DispatchPrompted, SentAt: &sentAt}}}
	x.advance()
	x.advance()

	if len(x.starter.promptCalls) != 1 {
		t.Fatalf("%d prompts, want 1", len(x.starter.promptCalls))
	}
	if want := x.q.Prompt + postOutputNote("PROJ-1"); x.starter.promptCalls[0] != want {
		t.Errorf("prompt %q, want %q", x.starter.promptCalls[0], want)
	}
	if len(x.recorder.inputs) != 1 {
		t.Fatalf("%d runs, want 1", len(x.recorder.inputs))
	}
	in := x.recorder.inputs[0]
	if in.Dispatch == nil || in.Dispatch.Outcome != DispatchPrompted || in.Dispatch.RowID != x.old.ID || !in.Action.PostOutputAsComment {
		t.Errorf("run %+v, want a prompted dispatch for the session", in)
	}
	ev := x.events.events[x.item.ID]
	if len(ev) != 1 || ev[0].EventType != "transition_action_run" || ev[0].Metadata["outcome"] != DispatchPrompted ||
		ev[0].Metadata["session_id"] != x.old.ID.String() {
		t.Errorf("events %+v, want one prompted run for the session", ev)
	}
	if x.state() != nil {
		t.Error("the queued start is still stored")
	}
}

// A session that ended while the start waited gets a new session, started with
// the stored prompt and marked with the queued start.
func TestQueuedStart_ReadySessionEndedStartsANewOne(t *testing.T) {
	x := newQSTest(t)
	x.readyRow("Idle")
	at := x.now.Add(-time.Minute)
	x.old.EndedAt = &at
	x.advance()

	if len(x.starter.calls) != 1 || len(x.starter.promptCalls) != 0 {
		t.Fatalf("%d starts and %d prompts, want 1 and 0", len(x.starter.calls), len(x.starter.promptCalls))
	}
	in := x.starter.calls[0].in
	if in.TransitionPrompt != x.q.Prompt || in.QueuedStartID == nil || *in.QueuedStartID != x.q.ID {
		t.Errorf("start input %+v, want the stored prompt and the queued start's ID", in)
	}
}

// At its limit a start waiting for its session says what it waited on; a
// transient failure it had wins.
func TestQueuedStart_ReadyGivesUpWithWhatItWaitedOn(t *testing.T) {
	for _, tc := range []struct {
		name, status, retryErr, want string
	}{
		{"paused", "Paused", "", "agent_session_paused"},
		{"starting", "starting", "", "agent_session_starting"},
		{"retry error wins", "Paused", "loom_unreachable", "loom_unreachable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newQSTest(t)
			x.readyRow(tc.status)
			x.q.RetryUntil = &x.now
			if tc.retryErr != "" {
				x.q.RetryError = &tc.retryErr
			}
			x.advance()

			if row := x.state(); row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != tc.want {
				t.Fatalf("row %+v, want failed with %s", row, tc.want)
			}
			if len(x.starter.log) != 0 {
				t.Errorf("starter calls %v, want none", x.starter.log)
			}
		})
	}
}

// Two prompts that never connected record the retrying event once.
func TestQueuedStart_ReadyRetryRecordsTheRetryingEventOnce(t *testing.T) {
	x := newQSTest(t)
	x.readyRow("Idle")
	x.starter.prompts = []qsPrompt{{err: qsPromptNotSent()}}
	x.advance()
	x.untilDue()
	x.advance()

	if len(x.starter.promptCalls) != 2 {
		t.Fatalf("%d prompts, want 2", len(x.starter.promptCalls))
	}
	if got := strings.Join(x.eventNames(x.item.ID), ","); got != "transition_action_failed:queued_start_retrying" {
		t.Errorf("events %q, want one retrying event", got)
	}
	if row := x.state(); row.Attempts != 2 || strVal(row.RetryError) != "loom_unreachable" {
		t.Errorf("row %+v, want 2 attempts and loom_unreachable", row)
	}
}

// A read that reaches the session clears the last try's transient reason: a
// start that later gives up says what it waited on, not that loom was
// unreachable an hour ago, and a later transient failure does not record a
// second retrying event.
func TestQueuedStart_ReadyGoodReadClearsTheRetryReason(t *testing.T) {
	x := newQSTest(t)
	x.readyRow("Idle")
	x.starter.prompts = []qsPrompt{{err: qsPromptNotSent()}, {}, {err: qsPromptNotSent()}, {}}
	for range 4 {
		x.advance()
		x.untilDue()
	}
	if len(x.starter.promptCalls) != 4 {
		t.Fatalf("%d prompts, want 4", len(x.starter.promptCalls))
	}
	if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued || strVal(row.RetryError) != "" {
		t.Fatalf("row %+v, want queued with no retry reason", row)
	}

	x.old.Status = "Paused"
	x.now = x.state().RetryUntil.Add(time.Second)
	x.advance()

	if row := x.state(); row == nil || row.State != model.AgentQueuedStartFailed || strVal(row.Error) != "agent_session_paused" {
		t.Fatalf("row %+v, want failed with agent_session_paused", row)
	}
	want := "transition_action_failed:queued_start_retrying,transition_action_failed:agent_session_paused"
	if got := strings.Join(x.eventNames(x.item.ID), ","); got != want {
		t.Errorf("events %q, want %q", got, want)
	}
}

// The sweep: kept session rows nothing wants.

// unwanted turns the test's queued start into one that no longer names own, as
// a cancelled one does when its row is deleted.
func (x *qsTest) unwanted() *model.LoomSession {
	own := x.addOwn(x.now.Add(-2 * agentStaleStart))
	delete(x.queue.rows, x.item.ID)
	return own
}

func (x *qsTest) confirmedRows() []uuid.UUID {
	var ids []uuid.UUID
	for _, c := range x.starter.confirmCalls {
		ids = append(ids, c.row.ID)
		if c.create != nil && !c.create.LookupOnly {
			x.t.Errorf("a confirm of %s carried a create, want a lookup only", c.row.ID)
		}
	}
	return ids
}

func TestQueuedStart_SweepAdoptsAnUnwantedRow(t *testing.T) {
	x := newQSTest(t)
	own := x.unwanted()
	x.advance()
	x.advance()

	if got := x.confirmedRows(); fmt.Sprint(got) != fmt.Sprint([]uuid.UUID{own.ID, own.ID}) {
		t.Errorf("confirmed %v, want the row on each run", got)
	}
	if len(x.starter.calls) != 0 || len(x.starter.discards) != 0 {
		t.Errorf("%d starts and %d discards, want none", len(x.starter.calls), len(x.starter.discards))
	}
	if got := x.events.events[x.item.ID]; len(got) != 0 {
		t.Errorf("events %v, want none", got)
	}
}

// A row whose queued start names it and has not failed is Advance's: queued but
// not yet due, or starting and not stale.
func TestQueuedStart_SweepSkipsAWantedRow(t *testing.T) {
	for _, state := range []string{model.AgentQueuedStartQueued, model.AgentQueuedStartStarting} {
		t.Run(state, func(t *testing.T) {
			x := newQSTest(t)
			x.addOwn(x.now.Add(-2 * agentStaleStart))
			later := x.now.Add(time.Minute)
			x.q.State, x.q.NextAttemptAt, x.q.UpdatedAt = state, &later, x.now
			x.advance()

			if len(x.starter.confirmCalls) != 0 || len(x.starter.discards) != 0 {
				t.Errorf("%d confirms and %d discards, want none", len(x.starter.confirmCalls), len(x.starter.discards))
			}
		})
	}
}

// A queued start that replaced the row's own no longer wants the row.
func TestQueuedStart_SweepTakesOverAfterTheStartWasReplaced(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-2 * agentStaleStart))
	later := x.now.Add(time.Minute)
	replaced := x.q.ID
	own.QueuedStartID = &replaced
	x.q.ID, x.q.NextAttemptAt = uuid.New(), &later // a later queued start, not yet due
	x.advance()

	if got := x.confirmedRows(); fmt.Sprint(got) != fmt.Sprint([]uuid.UUID{own.ID}) {
		t.Errorf("confirmed %v, want the replaced start's row", got)
	}
}

// A worker that died between failing the start and discarding its row leaves
// the sweep to take over.
func TestQueuedStart_SweepTakesOverAfterTheStartFailed(t *testing.T) {
	x := newQSTest(t)
	own := x.addOwn(x.now.Add(-2 * agentStaleStart))
	key, at := "loom_unreachable", x.now.Add(-time.Second)
	x.q.State, x.q.Error, x.q.FailedAt = model.AgentQueuedStartFailed, &key, &at
	x.advance()

	if got := x.confirmedRows(); fmt.Sprint(got) != fmt.Sprint([]uuid.UUID{own.ID}) {
		t.Errorf("confirmed %v, want the failed start's row", got)
	}
}

// A row this pass just confirmed for a start that goes on waiting is left to
// that start: the sweep does not look it up a second time.
func TestQueuedStart_SweepLeavesTheRowThisPassConfirmed(t *testing.T) {
	x := newQSTest(t)
	x.addOwn(x.now.Add(-2 * agentStaleStart))
	x.advance()

	if len(x.starter.confirmCalls) != 1 || x.starter.confirmCalls[0].create == nil || x.starter.confirmCalls[0].create.LookupOnly {
		t.Errorf("confirms %+v, want one, with a create, from the due row", x.starter.confirmCalls)
	}
}

func TestQueuedStart_SweepDiscardsAtTheLimitAndOnAnOlderLoom(t *testing.T) {
	t.Run("at the limit", func(t *testing.T) {
		x := newQSTest(t)
		own := x.unwanted()
		own.CreatedAt = x.now.Add(-time.Hour)
		x.advance()

		if len(x.starter.confirmCalls) != 1 || fmt.Sprint(x.starter.discards) != fmt.Sprint([]uuid.UUID{own.ID}) {
			t.Errorf("%d confirms, discards %v, want one last lookup, then a discard of the row", len(x.starter.confirmCalls), x.starter.discards)
		}
	})
	t.Run("at the limit, a lookup that fails", func(t *testing.T) {
		x := newQSTest(t)
		own := x.unwanted()
		own.CreatedAt = x.now.Add(-time.Hour)
		x.starter.confirms = []qsResult{{err: qsLookupFailed(errLoomUnreachable())}}
		x.advance()

		if fmt.Sprint(x.starter.discards) != fmt.Sprint([]uuid.UUID{own.ID}) {
			t.Errorf("discards %v, want the row", x.starter.discards)
		}
	})
	t.Run("at the limit, found", func(t *testing.T) {
		x := newQSTest(t)
		own := x.unwanted()
		own.CreatedAt = x.now.Add(-time.Hour)
		x.starter.confirms = []qsResult{{adopted: true}}
		x.advance()

		if len(x.starter.confirmCalls) != 1 || len(x.starter.discards) != 0 || x.sessions.rows[own.ID].LoomSessionID == nil {
			t.Errorf("%d confirms, discards %v, want the row adopted and kept", len(x.starter.confirmCalls), x.starter.discards)
		}
	})
	t.Run("just before it", func(t *testing.T) {
		x := newQSTest(t)
		own := x.unwanted()
		own.CreatedAt = x.now.Add(-time.Hour + time.Second)
		x.advance()

		if len(x.starter.confirmCalls) != 1 || len(x.starter.discards) != 0 {
			t.Errorf("%d confirms and %d discards, want 1 and 0", len(x.starter.confirmCalls), len(x.starter.discards))
		}
	})
	t.Run("an older loom", func(t *testing.T) {
		x := newQSTest(t)
		own := x.unwanted()
		x.starter.confirms = []qsResult{{err: fmt.Errorf("%w: %w", errLookupUnsupported, errLoomUnreachable())}}
		x.advance()

		if fmt.Sprint(x.starter.discards) != fmt.Sprint([]uuid.UUID{own.ID}) {
			t.Errorf("discards %v, want the row", x.starter.discards)
		}
	})
	t.Run("another failure", func(t *testing.T) {
		x := newQSTest(t)
		x.unwanted()
		x.starter.confirms = []qsResult{{err: qsLookupFailed(errLoomUnreachable())}}
		x.advance()

		if len(x.starter.discards) != 0 || len(x.events.events[x.item.ID]) != 0 {
			t.Errorf("discards %v, events %v, want neither", x.starter.discards, x.events.events[x.item.ID])
		}
	})
}

// A row whose create may still be under way (the move has not queued its
// start yet) is not looked up and, on an older loom, not discarded; past
// agentStaleStart it is.
func TestQueuedStart_SweepLeavesAFreshRowAlone(t *testing.T) {
	for _, tc := range []struct {
		name      string
		age       time.Duration
		wantTouch bool
	}{
		{"fresh", agentStaleStart - time.Second, false},
		{"stale", agentStaleStart, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := newQSTest(t)
			own := x.unwanted()
			own.CreatedAt = x.now.Add(-tc.age)
			x.starter.confirms = []qsResult{{err: fmt.Errorf("%w: %w", errLookupUnsupported, errLoomUnreachable())}}
			x.advance()

			confirmed, discarded := len(x.starter.confirmCalls) == 1, len(x.starter.discards) == 1
			if confirmed != tc.wantTouch || discarded != tc.wantTouch {
				t.Errorf("confirmed %v, discarded %v, want both %v", confirmed, discarded, tc.wantTouch)
			}
			if !tc.wantTouch && x.sessions.rows[own.ID] == nil {
				t.Error("the fresh row was deleted")
			}
		})
	}
}

// qsClaimThenCancel is a queue whose claim succeeds and is followed by a
// shutdown; it counts its Fail calls.
type qsClaimThenCancel struct {
	*asFakeQueue
	cancel context.CancelFunc
	fails  *int
}

func (f qsClaimThenCancel) Claim(ctx context.Context, id uuid.UUID, at time.Time) (bool, error) {
	ok, err := f.asFakeQueue.Claim(ctx, id, at)
	f.cancel()
	return ok, err
}

func (f qsClaimThenCancel) Fail(ctx context.Context, id uuid.UUID, key string, params map[string]string, at time.Time) (bool, error) {
	*f.fails++
	return f.asFakeQueue.Fail(ctx, id, key, params, at)
}

// A shutdown just after the claim puts the row back: it neither starts nor
// fails for good.
func TestQueuedStart_ShutdownAfterTheClaimReleasesTheRow(t *testing.T) {
	x := newQSTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var fails int
	x.queueDep = qsClaimThenCancel{asFakeQueue: x.queue, cancel: cancel, fails: &fails}
	if err := x.service().Advance(ctx); err != nil {
		t.Fatal(err)
	}

	if row := x.state(); row == nil || row.State != model.AgentQueuedStartQueued || row.Error != nil {
		t.Errorf("row %+v, want it queued again", row)
	}
	if len(x.starter.calls) != 0 || fails != 0 {
		t.Errorf("%d starts and %d fails, want none", len(x.starter.calls), fails)
	}
}

// The sweep stops at the budget: the same unwanted row is looked up when the
// deadline has not passed.
func TestQueuedStart_SweepRespectsTheBudget(t *testing.T) {
	for _, tc := range []struct {
		name         string
		passDeadline bool
	}{{"deadline passed", true}, {"deadline not passed", false}} {
		t.Run(tc.name, func(t *testing.T) {
			x := newQSTest(t)
			if tc.passDeadline {
				x.starter.onStart = func() { x.now = x.now.Add(queuedStartBudget + time.Second) }
			}
			id := uuid.New()
			stray := &model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), QueuedStartID: &id,
				CreatedAt: x.now.Add(-2 * agentStaleStart)}
			x.sessions.rows[stray.ID] = stray
			x.advance()

			if len(x.starter.calls) != 1 {
				t.Fatalf("%d starts, want 1", len(x.starter.calls))
			}
			if got, want := len(x.starter.confirmCalls), map[bool]int{true: 0, false: 1}[tc.passDeadline]; got != want {
				t.Errorf("%d confirms, want %d", got, want)
			}
			if len(x.starter.discards) != 0 {
				t.Errorf("%d discards, want none", len(x.starter.discards))
			}
		})
	}
}

func TestQueuedStart_CompleteRecordsQueuedStartTrigger(t *testing.T) {
	x := newQSTest(t)
	act := &fakeActivity{}
	x.log = act
	x.advance()

	e := act.only(t, "transition.start_session")
	if e.Trigger != model.ServerLogTriggerQueuedStart || e.Outcome != model.ServerLogOutcomeOK || e.ErrorKey != "" {
		t.Fatalf("entry = %+v", e)
	}
	if e.WorkItemID == nil || *e.WorkItemID != x.item.ID || e.SessionID == nil || *e.SessionID != x.started.ID {
		t.Fatalf("item %v session %v, want %v and %v", e.WorkItemID, e.SessionID, x.item.ID, x.started.ID)
	}
	if e.UserID == nil || *e.UserID != x.mover.ID || e.ActorType != model.ServerLogActorUser {
		t.Fatalf("actor = %+v", e)
	}
	if e.Metadata["outcome"] != DispatchStarted || e.Metadata["action_number"] != 2 || e.Metadata["from"] != "triage" || e.Metadata["to"] != "design" {
		t.Fatalf("metadata = %+v", e.Metadata)
	}
}

func TestQueuedStart_FailRecordsError(t *testing.T) {
	x := newQSTest(t)
	act := &fakeActivity{}
	x.log = act
	x.starter.err = model.NewKeyedError(model.ErrConflict, "agent_repo_not_linked", "no repo", map[string]string{"item": "PROJ-1"})
	x.advance()

	e := act.only(t, "transition.start_session")
	if e.Trigger != model.ServerLogTriggerQueuedStart || e.Outcome != model.ServerLogOutcomeError || e.ErrorKey != "agent_repo_not_linked" {
		t.Fatalf("entry = %+v", e)
	}
	if e.WorkItemID == nil || *e.WorkItemID != x.item.ID {
		t.Fatalf("WorkItemID = %v", e.WorkItemID)
	}
	if _, has := e.Metadata["reason_params"]; has {
		t.Fatalf("metadata = %+v: an entry never carries an error's params", e.Metadata)
	}
	// The item's own event keeps them.
	evs := x.events.events[x.item.ID]
	if len(evs) != 1 || evs[0].Metadata["reason_params"] == nil {
		t.Fatalf("events = %+v, want the params kept on the item event", evs)
	}
}

func TestQueuedStart_LoomRejectionTextNeverReachesTheLog(t *testing.T) {
	x := newQSTest(t)
	act := &fakeActivity{}
	x.log = act
	x.starter.err = errLoomRejected(400, "SECRET loom text")
	x.advance()

	e := act.only(t, "transition.start_session")
	if e.ErrorKey != "loom_rejected" || e.Outcome != model.ServerLogOutcomeError {
		t.Fatalf("entry = %+v", e)
	}
	assertEntryHasNoText(t, e, "SECRET loom text")
	evs := x.events.events[x.item.ID]
	if len(evs) != 1 {
		t.Fatalf("events = %+v", evs)
	}
	if params, _ := evs[0].Metadata["reason_params"].(map[string]string); params["message"] != "SECRET loom text" {
		t.Fatalf("the item event lost its params: %+v", evs[0].Metadata)
	}
}

// A failed start stores its error key's params on the row, for the Agent tab
// to fill the key's placeholders; a key without params stores none.
func TestQueuedStart_FailStoresTheErrorParams(t *testing.T) {
	x := newQSTest(t)
	x.starter.err = errLoomRejected(400, "no such workspace")
	x.advance()
	r := x.state()
	if r == nil || r.State != model.AgentQueuedStartFailed || *r.Error != "loom_rejected" || r.ErrorParams["message"] != "no such workspace" {
		t.Fatalf("row %+v, want failed with loom_rejected and its message", r)
	}

	x = newQSTest(t)
	x.starter.err = errAgentNotAssignee()
	x.advance()
	if r := x.state(); r == nil || r.State != model.AgentQueuedStartFailed || r.ErrorParams != nil {
		t.Fatalf("row %+v, want failed with no params", r)
	}
}

// endEntries are the entries that say a queued start ended: its action's
// outcome (transition.<type>, as complete and recordFailed record it) or
// queued_start.* where neither ran.
func endEntries(act *fakeActivity, item uuid.UUID) []model.ServerLogEntry {
	var out []model.ServerLogEntry
	for _, en := range act.all() {
		if en.WorkItemID == nil || *en.WorkItemID != item {
			continue
		}
		if strings.HasPrefix(en.Name, "transition.") || strings.HasPrefix(en.Name, "queued_start.") {
			out = append(out, en)
		}
	}
	return out
}

// Every end of a queued start is exactly one entry: the ones complete and
// recordFailed already record count, so giving up, going stale and failing add
// none of their own, and only an end that reaches neither (a drop) records its
// own.
func TestQueuedStart_EveryEndIsOneEntry(t *testing.T) {
	loomID := int64(11)
	until := func(x *qsTest) *time.Time { u := x.now; return &u }
	cases := []struct {
		name     string
		setup    func(x *qsTest)
		stale    bool // the row is one a dead try left starting
		wantName string
		wantOut  string
		wantKey  string
	}{
		{name: "complete", wantName: "transition.start_session", wantOut: model.ServerLogOutcomeOK},
		{name: "fail", setup: func(x *qsTest) { x.starter.err = errAgentNotAssignee() },
			wantName: "transition.start_session", wantOut: model.ServerLogOutcomeError, wantKey: "agent_not_assignee"},
		{name: "mover inactive", setup: func(x *qsTest) { x.mover.IsActive = false },
			wantName: "transition.start_session", wantOut: model.ServerLogOutcomeError, wantKey: queuedStartMoverInactive},
		{name: "give up", setup: func(x *qsTest) {
			key := "loom_unreachable"
			x.q.RetryUntil, x.q.Attempts, x.q.RetryError = until(x), 12, &key
		}, wantName: "transition.start_session", wantOut: model.ServerLogOutcomeError, wantKey: "loom_unreachable"},
		{name: "give up with its own unconfirmed row", setup: func(x *qsTest) {
			x.addOwn(x.now.Add(-time.Hour))
			key := "loom_unreachable"
			x.q.RetryUntil, x.q.Attempts, x.q.RetryError = until(x), 12, &key
		}, wantName: "transition.start_session", wantOut: model.ServerLogOutcomeError, wantKey: "loom_unreachable"},
		{name: "give up waiting for a ready session", setup: func(x *qsTest) {
			x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep, x.old.Status = nil, nil, nil, "Paused"
			x.q.WaitFor, x.q.RetryUntil = model.AgentQueuedStartWaitReady, until(x)
		}, wantName: "transition.start_session", wantOut: model.ServerLogOutcomeError, wantKey: "agent_session_paused"},
		{name: "stale: the start worked", stale: true, setup: func(x *qsTest) {
			x.addOwn(x.now.Add(-9 * time.Minute)).LoomSessionID = &loomID
		}, wantName: "transition.start_session", wantOut: model.ServerLogOutcomeOK},
		{name: "stale: the prompt may have been delivered", stale: true, setup: func(x *qsTest) {
			x.old.EndedAt, x.old.CloseRequestedAt, x.old.CloseStep, x.old.LoomSessionID = nil, nil, nil, &loomID
			x.q.WaitFor = model.AgentQueuedStartWaitReady
		}, wantName: "transition.start_session", wantOut: model.ServerLogOutcomeError, wantKey: queuedStartInterrupted},
		{name: "dropped: superseded", setup: func(x *qsTest) {
			id := uuid.New()
			x.sessions.rows[id] = &model.LoomSession{ID: id, WorkItemID: x.item.ID, CreatedAt: x.now.Add(-time.Second)}
		}, wantName: "queued_start.dropped", wantOut: model.ServerLogOutcomeOK},
		{name: "dropped: the item is gone", setup: func(x *qsTest) { delete(x.items.byID, x.item.ID) },
			wantName: "queued_start.dropped", wantOut: model.ServerLogOutcomeOK},
		{name: "dropped: the project is gone", setup: func(x *qsTest) { delete(x.projects.byKey, "PROJ") },
			wantName: "queued_start.dropped", wantOut: model.ServerLogOutcomeOK},
		{name: "dropped: a hand start won", setup: func(x *qsTest) {
			x.starter.err = model.NewKeyedError(model.ErrConflict, "agent_session_active", "already active", nil)
		}, wantName: "queued_start.dropped", wantOut: model.ServerLogOutcomeOK},
		// Dropping the row is followed by the failed event: that is the one entry.
		{name: "the item moved on", setup: func(x *qsTest) { x.item.Status = "done" },
			wantName: "transition.start_session", wantOut: model.ServerLogOutcomeError, wantKey: queuedStartItemMoved},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := newQSTest(t)
			act := &fakeActivity{}
			x.log = act
			if tc.stale {
				x.q.State, x.q.UpdatedAt = model.AgentQueuedStartStarting, x.now.Add(-10*time.Minute)
			}
			if tc.setup != nil {
				tc.setup(x)
			}
			x.advance()

			if x.state() != nil && x.state().State != model.AgentQueuedStartFailed {
				t.Fatalf("row %+v, want the start ended", x.state())
			}
			got := endEntries(act, x.item.ID)
			if len(got) != 1 {
				t.Fatalf("%d end entries, want 1: %+v", len(got), got)
			}
			en := got[0]
			if en.Name != tc.wantName || en.Outcome != tc.wantOut || en.ErrorKey != tc.wantKey || en.Trigger != model.ServerLogTriggerQueuedStart {
				t.Fatalf("entry = %+v, want %s %s %q by queued_start", en, tc.wantName, tc.wantOut, tc.wantKey)
			}
			// Another run finds nothing more to end.
			x.advance()
			if n := len(endEntries(act, x.item.ID)); n != 1 {
				t.Fatalf("%d end entries after another run, want 1", n)
			}
		})
	}
}

func TestQueuedStart_DroppedEntry(t *testing.T) {
	x := newQSTest(t)
	act := &fakeActivity{}
	x.log = act
	delete(x.items.byID, x.item.ID)
	x.advance()

	en := act.only(t, "queued_start.dropped")
	if en.Kind != model.ServerLogKindAction || en.Trigger != model.ServerLogTriggerQueuedStart || en.Outcome != model.ServerLogOutcomeOK ||
		en.ErrorKey != "" || en.ActorType != model.ServerLogActorSystem {
		t.Fatalf("entry = %+v", en)
	}
	if en.WorkItemID == nil || *en.WorkItemID != x.item.ID || en.SessionID != nil || en.NamespaceID != nil || en.NamespaceSlug != "" {
		t.Fatalf("entry = %+v, want the item only", en)
	}
	if en.UserID == nil || *en.UserID != x.mover.ID {
		t.Fatalf("UserID = %v, want the mover", en.UserID)
	}
}

// A row that cannot be deleted is not dropped, so nothing is recorded.
func TestQueuedStart_FailedDropRecordsNothing(t *testing.T) {
	x := newQSTest(t)
	act := &fakeActivity{}
	x.log = act
	x.queueDep = &qsFaults{asFakeQueue: x.queue, deleteErr: errors.New("db down")}
	delete(x.items.byID, x.item.ID)
	x.advance()
	if got := act.all(); len(got) != 0 {
		t.Fatalf("entries = %+v, want none", got)
	}
}

// qsSessionAgent is a session agent that sets every setting.
func qsSessionAgent(key string) model.AssistantAgent {
	instructions, mdl, effort, account, mode := "Build it.", "opus", "high", "work", "auto"
	return model.AssistantAgent{
		ID: uuid.New(), Key: key, Name: key, Instructions: &instructions, ToolSet: assistant.ToolSetAgent,
		UnattendedRule: assistant.UnattendedOff, Model: &mdl, Effort: &effort, Account: &account,
		PermissionMode: &mode, Place: assistant.PlaceSession,
	}
}

// runQueuedAgentStart queues a start_session action's start behind the item's
// closing session, as the transition does, names agentID on it (what a later
// task's action will do), then lets the close end and the worker's queue run
// it through the real session service, with the given agents. It leaves in
// loom's created only what the worker's start sent, and returns the queued
// start's row as the queue holds it, nil once it is gone.
func (e *asEnv) runQueuedAgentStart(t *testing.T, agents []model.AssistantAgent, agentID uuid.UUID) *model.AgentQueuedStart {
	t.Helper()
	ctx := context.Background()
	d := e.deps(e.loom)
	d.Agents = NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(agents...)}).In(assistant.PlaceSession)
	e.svc = NewAgentSessionService(d)

	old := e.seed(t, "closing")
	e.linkRepos(0)
	e.home.repo = e.homeRepo(true)
	e.item.Status = testMove.To
	mover := e.starter(model.ProjectRoleMember)
	e.users.byEmail[mover.Email] = &model.User{ID: mover.UserID, Email: mover.Email, GlobalRole: mover.GlobalRole, IsActive: true}
	start, err := e.svc.ApplyTransitionAction(ctx, mover, "PROJ", 23,
		model.TransitionAction{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew, AllowHomeRepo: true},
		startPrompt, testMove)
	if err != nil || start.Outcome != DispatchQueued {
		t.Fatalf("start: %+v %v", start, err)
	}
	e.queue.rows[e.item.ID].AgentID = &agentID
	ended, step := e.now, model.LoomCloseStepClosed
	old.EndedAt, old.CloseStep = &ended, &step
	created := len(e.loom.created)

	qs := e.queuedStarts(newMockWorkItemEventRepo())
	if err := qs.Advance(ctx); err != nil {
		t.Fatal(err)
	}
	e.loom.created = e.loom.created[created:] // what the worker's start sent
	return e.queue.rows[e.item.ID]
}

// The worker's start resolves the agent the queued start names, as it is when
// the session starts.
func TestQueuedStart_KeepsItsAgent(t *testing.T) {
	e := newASEnv(t)
	agent := qsSessionAgent("implementer")
	if q := e.runQueuedAgentStart(t, []model.AssistantAgent{agent}, agent.ID); q != nil {
		t.Fatalf("the queued start is still stored after its session started: %+v", q)
	}
	if len(e.loom.created) != 1 {
		t.Fatalf("loom creates = %d, want 1", len(e.loom.created))
	}
	req := e.loom.created[0]
	if req.Model != "opus" || req.Effort != "high" || req.Account != "work" || req.PermissionMode != "auto" ||
		req.MCPServers["weaver"].Env["WEAVER_TOOLSET"] != assistant.ToolSetAgent {
		t.Fatalf("create = %+v, want the agent's settings", req)
	}
	var started *model.LoomSession
	for _, r := range e.sessions.rows {
		if r.QueuedStartID != nil {
			started = r
		}
	}
	if started == nil || started.AgentID == nil || *started.AgentID != agent.ID {
		t.Fatalf("the started session = %+v, want AgentID %s", started, agent.ID)
	}
}

// An agent deleted between the queueing and the start fails the queued start
// with its key, and loom is never asked.
func TestQueuedStart_AgentGoneFails(t *testing.T) {
	e := newASEnv(t)
	q := e.runQueuedAgentStart(t, nil, uuid.New())
	if q == nil || q.State != model.AgentQueuedStartFailed || strVal(q.Error) != "agent_session_agent_unknown" {
		t.Fatalf("queued start %+v, want failed with agent_session_agent_unknown", q)
	}
	if len(e.loom.created) != 0 {
		t.Fatalf("loom creates = %d, want 0", len(e.loom.created))
	}
}
