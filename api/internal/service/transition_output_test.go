package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// toFakeRuns is an in-memory TransitionRunRepository that records its calls.
type toFakeRuns struct {
	runs      map[uuid.UUID]*model.TransitionActionRun
	created   []*model.TransitionActionRun
	createErr error

	listPendingCalls     int
	listUndeliveredCalls int
	listUndeliveredErr   error
	markErr              error
	clearErr             error
	delivered            []uuid.UUID
	cleared              []toClearCall
	listPendingErr       error
	decided              []toDecideCall
	decideErr            error
	decideSettled        bool // Decide answers false: another worker settled the run
	taken                bool // ReplyTurnTaken's answer
	takenErr             error
	takenArgs            []int64
}

type toClearCall struct {
	id     uuid.UUID
	reason string
}

type toDecideCall struct {
	id uuid.UUID
	d  model.TransitionRunDecision
	at time.Time
}

func newToFakeRuns() *toFakeRuns {
	return &toFakeRuns{runs: map[uuid.UUID]*model.TransitionActionRun{}}
}

func (f *toFakeRuns) Create(_ context.Context, run *model.TransitionActionRun) error {
	if f.createErr != nil {
		return f.createErr
	}
	cp := *run
	f.runs[run.ID] = &cp
	f.created = append(f.created, &cp)
	return nil
}

func (f *toFakeRuns) ListPending(_ context.Context, limit int) ([]model.TransitionActionRun, error) {
	f.listPendingCalls++
	if f.listPendingErr != nil {
		return nil, f.listPendingErr
	}
	var out []model.TransitionActionRun
	for _, r := range f.runs {
		if r.State == model.TransitionRunPending {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *toFakeRuns) ListUndelivered(_ context.Context, limit int) ([]model.TransitionActionRun, error) {
	f.listUndeliveredCalls++
	if f.listUndeliveredErr != nil {
		return nil, f.listUndeliveredErr
	}
	var out []model.TransitionActionRun
	for _, r := range f.runs {
		if r.State != model.TransitionRunPending && r.CommentID != nil && r.CommentPostedAt == nil {
			out = append(out, *r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (f *toFakeRuns) HasPendingForSession(context.Context, uuid.UUID) (bool, error) {
	return false, nil
}

func (f *toFakeRuns) Decide(_ context.Context, id uuid.UUID, d model.TransitionRunDecision, at time.Time) (bool, error) {
	f.decided = append(f.decided, toDecideCall{id: id, d: d, at: at})
	if f.decideErr != nil {
		return false, f.decideErr
	}
	run := f.runs[id]
	if f.decideSettled || run == nil || run.State != model.TransitionRunPending {
		return false, nil
	}
	run.State = d.State
	run.ReplyTurnID = d.ReplyTurnID
	run.CommentID = d.CommentID
	run.CommentBody = d.CommentBody
	run.Error = d.Error
	return true, nil
}

func (f *toFakeRuns) MarkDelivered(_ context.Context, id uuid.UUID, at time.Time) error {
	if f.markErr != nil {
		return f.markErr
	}
	f.delivered = append(f.delivered, id)
	if run := f.runs[id]; run != nil && run.CommentPostedAt == nil {
		run.CommentPostedAt = &at
	}
	return nil
}

func (f *toFakeRuns) ClearUndeliverable(_ context.Context, id uuid.UUID, reason string, _ time.Time) error {
	if f.clearErr != nil {
		return f.clearErr
	}
	f.cleared = append(f.cleared, toClearCall{id: id, reason: reason})
	if run := f.runs[id]; run != nil && run.CommentPostedAt == nil {
		run.CommentID = nil
	}
	return nil
}

func (f *toFakeRuns) ReplyTurnTaken(_ context.Context, _ uuid.UUID, turnID int64, _ uuid.UUID) (bool, error) {
	f.takenArgs = append(f.takenArgs, turnID)
	return f.taken, f.takenErr
}

func toRecorderInput(flag bool, d *SessionDispatch) TransitionRunInput {
	return TransitionRunInput{
		Action: model.TransitionAction{
			ID:                  uuid.New(),
			ActionType:          "prompt_agent",
			Position:            3,
			PostOutputAsComment: flag,
		},
		WorkItemID:  uuid.New(),
		WorkflowID:  uuid.New(),
		Dispatch:    d,
		FromStatus:  "Ready",
		ToStatus:    "Review",
		TriggeredBy: uuid.New(),
	}
}

func TestRecordRun_TracksReplyProducingDispatches(t *testing.T) {
	sent := time.Date(2026, 12, 6, 14, 30, 0, 0, time.FixedZone("x", 2*3600))
	cases := []struct {
		name         string
		dispatch     SessionDispatch
		wantSent     bool
		wantSince    string
		wantStatusBf string
	}{
		{"started", SessionDispatch{RowID: uuid.New(), Outcome: DispatchStarted, SentAt: &sent}, true, "", ""},
		{"prompted", SessionDispatch{RowID: uuid.New(), Outcome: DispatchPrompted, SentAt: &sent, SinceBefore: "s0", StatusBefore: "Ready"}, true, "s0", "Ready"},
		{"close_requested", SessionDispatch{RowID: uuid.New(), Outcome: DispatchCloseRequested, FinalPrompt: true}, false, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runs := newToFakeRuns()
			svc := NewTransitionOutputService(TransitionOutputDeps{Runs: runs})
			in := toRecorderInput(true, &tc.dispatch)
			if err := svc.RecordRun(context.Background(), in); err != nil {
				t.Fatalf("RecordRun: %v", err)
			}
			if len(runs.created) != 1 {
				t.Fatalf("created %d runs, want 1", len(runs.created))
			}
			r := runs.created[0]
			if r.State != model.TransitionRunPending {
				t.Errorf("State = %q, want pending", r.State)
			}
			if r.Outcome != tc.dispatch.Outcome {
				t.Errorf("Outcome = %q, want %q", r.Outcome, tc.dispatch.Outcome)
			}
			if r.ActionType != in.Action.ActionType || r.ActionPosition != in.Action.Position {
				t.Errorf("action = %q/%d, want %q/%d", r.ActionType, r.ActionPosition, in.Action.ActionType, in.Action.Position)
			}
			if r.ActionID == nil || *r.ActionID != in.Action.ID {
				t.Errorf("ActionID = %v, want %v", r.ActionID, in.Action.ID)
			}
			if r.WorkItemID != in.WorkItemID {
				t.Errorf("WorkItemID = %v, want %v", r.WorkItemID, in.WorkItemID)
			}
			if r.WorkflowID == nil || *r.WorkflowID != in.WorkflowID {
				t.Errorf("WorkflowID = %v, want %v", r.WorkflowID, in.WorkflowID)
			}
			if r.LoomSessionRowID != tc.dispatch.RowID {
				t.Errorf("LoomSessionRowID = %v, want %v", r.LoomSessionRowID, tc.dispatch.RowID)
			}
			if r.TriggeredBy == nil || *r.TriggeredBy != in.TriggeredBy {
				t.Errorf("TriggeredBy = %v, want %v", r.TriggeredBy, in.TriggeredBy)
			}
			if r.FromStatus != "Ready" || r.ToStatus != "Review" {
				t.Errorf("statuses = %q -> %q", r.FromStatus, r.ToStatus)
			}
			if r.ID.Version() != 7 {
				t.Errorf("ID version = %d, want 7", r.ID.Version())
			}
			if tc.wantSent {
				if r.SentAt == nil || !r.SentAt.Equal(sent) || r.SentAt.Location() != time.UTC {
					t.Errorf("SentAt = %v, want %v in UTC", r.SentAt, sent.UTC())
				}
			} else if r.SentAt != nil {
				t.Errorf("SentAt = %v, want nil", r.SentAt)
			}
			if got := derefString(r.SinceBefore); got != tc.wantSince || (tc.wantSince == "") != (r.SinceBefore == nil) {
				t.Errorf("SinceBefore = %v, want %q (nil when empty)", r.SinceBefore, tc.wantSince)
			}
			if got := derefString(r.StatusBefore); got != tc.wantStatusBf || (tc.wantStatusBf == "") != (r.StatusBefore == nil) {
				t.Errorf("StatusBefore = %v, want %q (nil when empty)", r.StatusBefore, tc.wantStatusBf)
			}
		})
	}
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestRecordRun_ZeroIDsStoreNil(t *testing.T) {
	// A transition with no acting user (an automation) or no workflow must not
	// store the nil UUID, which no foreign key row matches.
	runs := newToFakeRuns()
	svc := NewTransitionOutputService(TransitionOutputDeps{Runs: runs})
	sent := time.Now()
	in := toRecorderInput(true, &SessionDispatch{RowID: uuid.New(), Outcome: DispatchStarted, SentAt: &sent})
	in.TriggeredBy, in.WorkflowID, in.Action.ID = uuid.Nil, uuid.Nil, uuid.Nil
	if err := svc.RecordRun(context.Background(), in); err != nil {
		t.Fatalf("RecordRun: %v", err)
	}
	if len(runs.created) != 1 {
		t.Fatalf("created %d runs, want 1", len(runs.created))
	}
	r := runs.created[0]
	if r.TriggeredBy != nil || r.WorkflowID != nil || r.ActionID != nil {
		t.Errorf("TriggeredBy/WorkflowID/ActionID = %v/%v/%v, want all nil", r.TriggeredBy, r.WorkflowID, r.ActionID)
	}
}

func TestRecordRun_IgnoresTheRest(t *testing.T) {
	sent := time.Now()
	cases := []struct {
		name string
		flag bool
		d    *SessionDispatch
	}{
		{"flag off, started", false, &SessionDispatch{RowID: uuid.New(), Outcome: DispatchStarted, SentAt: &sent}},
		{"flag off, prompted", false, &SessionDispatch{RowID: uuid.New(), Outcome: DispatchPrompted, SentAt: &sent}},
		{"flag off, close with final prompt", false, &SessionDispatch{RowID: uuid.New(), Outcome: DispatchCloseRequested, FinalPrompt: true}},
		{"flag off, noop", false, &SessionDispatch{Outcome: DispatchNoop}},
		{"noop", true, &SessionDispatch{Outcome: DispatchNoop}},
		{"close without final prompt", true, &SessionDispatch{RowID: uuid.New(), Outcome: DispatchCloseRequested}},
		{"unknown outcome", true, &SessionDispatch{RowID: uuid.New(), Outcome: "other"}},
		{"nil dispatch", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runs := newToFakeRuns()
			svc := NewTransitionOutputService(TransitionOutputDeps{Runs: runs})
			if err := svc.RecordRun(context.Background(), toRecorderInput(tc.flag, tc.d)); err != nil {
				t.Fatalf("RecordRun: %v", err)
			}
			if len(runs.created) != 0 {
				t.Errorf("created %d runs, want none", len(runs.created))
			}
		})
	}
}

func TestRecordRun_StoreError(t *testing.T) {
	boom := errors.New("boom")
	runs := newToFakeRuns()
	runs.createErr = boom
	svc := NewTransitionOutputService(TransitionOutputDeps{Runs: runs})
	sent := time.Now()
	err := svc.RecordRun(context.Background(), toRecorderInput(true, &SessionDispatch{RowID: uuid.New(), Outcome: DispatchStarted, SentAt: &sent}))
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap %v", err, boom)
	}
}

func TestNewTransitionOutputService_Defaults(t *testing.T) {
	svc := NewTransitionOutputService(TransitionOutputDeps{})
	if svc.d.Timeout != defaultTransitionOutputTimeout {
		t.Errorf("Timeout = %v, want %v", svc.d.Timeout, defaultTransitionOutputTimeout)
	}
	if svc.d.Now == nil {
		t.Error("Now is nil, want time.Now")
	}
	custom := NewTransitionOutputService(TransitionOutputDeps{Timeout: time.Hour})
	if custom.d.Timeout != time.Hour {
		t.Errorf("Timeout = %v, want 1h", custom.d.Timeout)
	}
}

// toFakeSessionRows is an in-memory OutputSessionRows.
type toFakeSessionRows struct {
	rows map[uuid.UUID]*model.LoomSession
	err  error
}

func (f *toFakeSessionRows) GetForItem(_ context.Context, id, _ uuid.UUID) (*model.LoomSession, error) {
	if f.err != nil {
		return nil, f.err
	}
	row, ok := f.rows[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	cp := *row
	return &cp, nil
}

// toFakeLoom is an OutputLoom: Session answers a configured state, Turns
// answers pages keyed by the query's `before` ("" for the newest).
type toFakeLoom struct {
	state        loom.SessionState
	sessionErr   error
	sessionCalls int
	onSession    func()
	pages        map[string]loomTurnsPage
	turnsErr     error
	queries      []url.Values
}

func (f *toFakeLoom) Session(context.Context, int64) (json.RawMessage, loom.SessionState, error) {
	f.sessionCalls++
	if f.onSession != nil {
		f.onSession()
	}
	return nil, f.state, f.sessionErr
}

func (f *toFakeLoom) Turns(_ context.Context, _ int64, q url.Values) (json.RawMessage, error) {
	f.queries = append(f.queries, q)
	if f.turnsErr != nil {
		return nil, f.turnsErr
	}
	page, ok := f.pages[q.Get("before")]
	if !ok {
		return nil, fmt.Errorf("no page for before=%q", q.Get("before"))
	}
	return json.Marshal(page)
}

// toFakeStatuses names the workflow's two statuses.
type toFakeStatuses struct {
	err error
}

func (f *toFakeStatuses) ListStatuses(context.Context, uuid.UUID) ([]model.WorkflowStatus, error) {
	if f.err != nil {
		return nil, f.err
	}
	return []model.WorkflowStatus{
		{Name: "in_progress", DisplayName: "In Progress"},
		{Name: "in_review", DisplayName: "In Review"},
	}, nil
}

var toT0 = time.Date(2026, 12, 6, 14, 0, 0, 0, time.UTC)

const (
	toHeader      = "**Agent output: In Progress → In Review**"
	toRawHeader   = "**Agent output: in_progress → in_review**"
	toSinceBefore = "2026-12-06T13:59:00Z"
)

const toBotEmail = "agent@weaver.test"

type toHarness struct {
	svc      *TransitionOutputService
	runs     *toFakeRuns
	rows     *toFakeSessionRows
	loom     *toFakeLoom
	statuses *toFakeStatuses
	comments *toFakeComments
	poster   *toFakePoster
	items    *toFakeItems
	projects *asFakeProjects
	users    *asFakeUsers
	members  *asFakeMembers
	project  *model.Project
	item     *model.WorkItem
	bot      *model.User
	now      time.Time
	row      *model.LoomSession
	run      *model.TransitionActionRun
}

// toFakeComments is an OutputComments holding the comments the poster wrote.
type toFakeComments struct {
	byID map[uuid.UUID]*model.Comment
	err  error
}

func (f *toFakeComments) GetByID(_ context.Context, id uuid.UUID) (*model.Comment, error) {
	if f.err != nil {
		return nil, f.err
	}
	if c, ok := f.byID[id]; ok {
		return c, nil
	}
	return nil, model.ErrNotFound
}

type toPostCall struct {
	info       model.AuthInfo
	projectKey string
	number     int
	input      CreateCommentInput
}

// toFakePoster is an OutputCommentPoster. Each call takes the next error from
// errs (nil once it is empty); a call that returns nil stores the comment.
type toFakePoster struct {
	comments *toFakeComments
	calls    []toPostCall
	errs     []error
	onCall   func()
}

func (f *toFakePoster) CreateComment(_ context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input CreateCommentInput) (*model.Comment, error) {
	f.calls = append(f.calls, toPostCall{info: *info, projectKey: projectKey, number: itemNumber, input: input})
	if f.onCall != nil {
		f.onCall()
	}
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		if err != nil {
			return nil, err
		}
	}
	c := &model.Comment{ID: input.ID, Body: input.Body, Visibility: input.Visibility}
	f.comments.byID[c.ID] = c
	return c, nil
}

// toFakeItems is an AgentWrapUpItems.
type toFakeItems struct {
	byID map[uuid.UUID]*model.WorkItem
	err  error
}

func (f *toFakeItems) GetByID(_ context.Context, id uuid.UUID) (*model.WorkItem, error) {
	if f.err != nil {
		return nil, f.err
	}
	if it, ok := f.byID[id]; ok {
		return it, nil
	}
	return nil, model.ErrNotFound
}

// newToHarness builds a service with one pending run of the given outcome
// whose prompt was sent at toT0, and loom answering Running with no turns.
func newToHarness(outcome string) *toHarness {
	h := &toHarness{now: toT0.Add(5 * time.Minute)}
	loomID := int64(42)
	h.row = &model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), LoomSessionID: &loomID}
	h.rows = &toFakeSessionRows{rows: map[uuid.UUID]*model.LoomSession{h.row.ID: h.row}}
	h.loom = &toFakeLoom{state: loom.SessionState{Status: loomStatusRunning}, pages: map[string]loomTurnsPage{}}
	h.statuses = &toFakeStatuses{}
	h.runs = newToFakeRuns()
	workflowID := uuid.New()
	sent := toT0
	h.run = &model.TransitionActionRun{
		ID:               uuid.Must(uuid.NewV7()),
		ActionType:       "prompt_session",
		ActionPosition:   0,
		WorkItemID:       h.row.WorkItemID,
		LoomSessionRowID: h.row.ID,
		WorkflowID:       &workflowID,
		Outcome:          outcome,
		FromStatus:       "in_progress",
		ToStatus:         "in_review",
		State:            model.TransitionRunPending,
		CreatedAt:        toT0,
	}
	if outcome != DispatchCloseRequested {
		h.run.SentAt = &sent
	}
	h.runs.runs[h.run.ID] = h.run

	h.project = &model.Project{ID: uuid.New(), Key: "TEST"}
	h.item = &model.WorkItem{ID: h.row.WorkItemID, ProjectID: h.project.ID, ItemNumber: 7}
	h.bot = &model.User{ID: uuid.New(), Email: toBotEmail, GlobalRole: "user", IsActive: true}
	h.items = &toFakeItems{byID: map[uuid.UUID]*model.WorkItem{h.item.ID: h.item}}
	h.projects = &asFakeProjects{byKey: map[string]*model.Project{h.project.Key: h.project}}
	h.users = &asFakeUsers{byEmail: map[string]*model.User{toBotEmail: h.bot}}
	h.members = &asFakeMembers{roles: map[[2]uuid.UUID]string{{h.project.ID, h.bot.ID}: model.ProjectRoleMember}}
	h.comments = &toFakeComments{byID: map[uuid.UUID]*model.Comment{}}
	h.poster = &toFakePoster{comments: h.comments}
	h.svc = NewTransitionOutputService(TransitionOutputDeps{
		Runs:           h.runs,
		Sessions:       h.rows,
		Loom:           h.loom,
		Comments:       h.comments,
		Poster:         h.poster,
		Items:          h.items,
		Projects:       h.projects,
		Statuses:       h.statuses,
		Users:          h.users,
		Members:        h.members,
		AgentUserEmail: toBotEmail,
		Now:            func() time.Time { return h.now },
	})
	return h
}

// settle turns the harness's run into a settled one with a comment still to
// deliver, as collecting leaves it.
func (h *toHarness) settle(state string) {
	id := uuid.Must(uuid.NewV7())
	body := "the comment body"
	h.run.State, h.run.CommentID, h.run.CommentBody = state, &id, &body
}

func (h *toHarness) newestPage(turns ...loomTurn) {
	h.loom.pages[""] = loomTurnsPage{Conversation: "conv-1", Turns: turns}
}

func (h *toHarness) ready(since time.Time) {
	h.loom.state = loom.SessionState{Status: loomStatusReady, Since: since.Format(time.RFC3339)}
}

func (h *toHarness) advance(t *testing.T) *model.TransitionActionRun {
	t.Helper()
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	return h.runs.runs[h.run.ID]
}

func (h *toHarness) wantPending(t *testing.T) {
	t.Helper()
	got := h.runs.runs[h.run.ID]
	if got.State != model.TransitionRunPending || len(h.runs.decided) != 0 {
		t.Fatalf("State = %q after %d Decide calls, want pending with none", got.State, len(h.runs.decided))
	}
}

func toTurn(id int64, at time.Time, from string, items ...loomItem) loomTurn {
	return loomTurn{ID: id, At: at.Format(time.RFC3339), From: from, Items: items}
}

func toText(s string) loomItem { return loomItem{Kind: "text", Text: &s} }

func wantRun(t *testing.T, got *model.TransitionActionRun, state, errText string) {
	t.Helper()
	if got.State != state {
		t.Fatalf("State = %q, want %q (Error %q)", got.State, state, derefString(got.Error))
	}
	if errText == "" {
		if got.Error != nil {
			t.Errorf("Error = %q, want nil", *got.Error)
		}
	} else if derefString(got.Error) != errText {
		t.Errorf("Error = %q, want %q", derefString(got.Error), errText)
	}
}

func wantBody(t *testing.T, got *model.TransitionActionRun, want string) {
	t.Helper()
	if got.CommentBody == nil || *got.CommentBody != want {
		t.Errorf("CommentBody = %q, want %q", derefString(got.CommentBody), want)
	}
	if got.CommentID == nil || got.CommentID.Version() != 7 {
		t.Errorf("CommentID = %v, want a UUIDv7", got.CommentID)
	}
}

func wantFailureNote(reason string) string {
	return toHeader + "\n\nNo reply was collected for action 1 (prompt_session): " + reason + "."
}

func TestAdvance_StartedPostsTheFirstTurnsReply(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunPosted, "")
	wantBody(t, got, toHeader+"\n\nDone.")
	if got.ReplyTurnID == nil || *got.ReplyTurnID != 1 {
		t.Errorf("ReplyTurnID = %v, want 1", got.ReplyTurnID)
	}
	if len(h.runs.decided) != 1 || !h.runs.decided[0].at.Equal(h.now) {
		t.Errorf("decided = %+v, want one call at %v", h.runs.decided, h.now)
	}
}

func TestAdvance_PromptedFromReadyWaitsThenPosts(t *testing.T) {
	h := newToHarness(DispatchPrompted)
	since := toSinceBefore
	h.run.SinceBefore = &since
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.loom.state = loom.SessionState{Status: loomStatusRunning, Since: toT0.Add(time.Second).Format(time.RFC3339)}
	h.advance(t)
	h.wantPending(t)

	h.ready(toT0.Add(30 * time.Second))
	wantRun(t, h.advance(t), model.TransitionRunPosted, "")
}

func TestAdvance_PromptedSinceEqualToSinceBeforeWaits(t *testing.T) {
	h := newToHarness(DispatchPrompted)
	since := toT0.Add(30 * time.Second).Format(time.RFC3339)
	h.run.SinceBefore = &since
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	h.advance(t)
	h.wantPending(t)
}

func TestAdvance_QueuedPromptSkipsTheRunningTurn(t *testing.T) {
	h := newToHarness(DispatchPrompted)
	h.newestPage(
		toTurn(1, toT0.Add(-time.Second), "you", toText("the busy turn's reply")),
		toTurn(2, toT0.Add(3*time.Second), "you", toText("ours")),
	)
	h.ready(toT0.Add(30 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunPosted, "")
	wantBody(t, got, toHeader+"\n\nours")
	if *got.ReplyTurnID != 2 {
		t.Errorf("ReplyTurnID = %d, want 2", *got.ReplyTurnID)
	}
}

func TestAdvance_LaterTurnEndsTheReply(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage(
		toTurn(1, toT0.Add(time.Second), "you", toText("ours")),
		toTurn(2, toT0.Add(20*time.Second), "you", toText("wrap-up")),
	)
	h.loom.state = loom.SessionState{Status: loomStatusRunning, Since: toT0.Add(21 * time.Second).Format(time.RFC3339)}
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunPosted, "")
	wantBody(t, got, toHeader+"\n\nours")
}

func closeHarness(step string) *toHarness {
	h := newToHarness(DispatchCloseRequested)
	requested := toT0
	h.row.CloseRequestedAt = &requested
	h.row.CloseStep = &step
	return h
}

func TestAdvance_CloseRunWaitsForTheSend(t *testing.T) {
	h := closeHarness(model.LoomCloseStepWrappingUp)
	h.advance(t)
	h.wantPending(t)
}

func TestAdvance_CloseRunDroppedPrompt(t *testing.T) {
	h := closeHarness(model.LoomCloseStepPausing)
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunFailed, "the close dropped the final prompt")
	wantBody(t, got, wantFailureNote("the close dropped the final prompt"))
}

func TestAdvance_CloseRunUsesTheRowsSendTime(t *testing.T) {
	h := closeHarness(model.LoomCloseStepWrappingUp)
	sent := toT0.Add(2 * time.Minute)
	since := toT0.Add(3 * time.Minute).Format(time.RFC3339)
	h.row.ClosePromptSentAt = &sent
	h.row.ClosePromptSince = &since
	h.newestPage(
		toTurn(1, toT0.Add(time.Minute), "you", toText("old")),
		toTurn(2, sent.Add(time.Second), "you", toText("closing reply")),
	)
	// since equals the row's ClosePromptSince: the turn has not ended.
	h.ready(toT0.Add(3 * time.Minute))
	h.advance(t)
	h.wantPending(t)

	h.ready(toT0.Add(4 * time.Minute))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunPosted, "")
	wantBody(t, got, toHeader+"\n\nclosing reply")
}

func TestAdvance_PagesBackToFindTheTurn(t *testing.T) {
	h := newToHarness(DispatchStarted)
	earlier := int64(900)
	h.loom.pages[""] = loomTurnsPage{Conversation: "conv-9", Turns: []loomTurn{
		toTurn(3, toT0.Add(50*time.Second), "plugin", toText("later")),
	}, Earlier: &earlier}
	h.loom.pages["900"] = loomTurnsPage{Conversation: "conv-9", Turns: []loomTurn{
		toTurn(1, toT0.Add(-10*time.Second), "you", toText("before")),
		toTurn(2, toT0.Add(time.Second), "you", toText("ours")),
	}}
	h.ready(toT0.Add(60 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunPosted, "")
	wantBody(t, got, toHeader+"\n\nours")
	if len(h.loom.queries) != 2 {
		t.Fatalf("Turns called %d times, want 2", len(h.loom.queries))
	}
	if q := h.loom.queries[0]; q.Get("before") != "" {
		t.Errorf("first query = %v, want no before", q)
	}
	if q := h.loom.queries[1]; q.Get("before") != "900" || q.Get("conversation") != "conv-9" {
		t.Errorf("second query = %v, want before=900 and conversation=conv-9", q)
	}
}

func TestAdvance_PageBound(t *testing.T) {
	h := newToHarness(DispatchStarted)
	key := ""
	for i := 0; i < transitionOutputMaxPages+2; i++ {
		earlier := int64(1000 - 10*i)
		h.loom.pages[key] = loomTurnsPage{Conversation: "c", Turns: []loomTurn{
			toTurn(int64(100-i), toT0.Add(time.Duration(60+i)*time.Second), "peer"),
		}, Earlier: &earlier}
		key = strconv.FormatInt(earlier, 10)
	}
	h.ready(toT0.Add(10 * time.Minute))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunFailed, "the reply could not be found in the transcript")
	if len(h.loom.queries) != transitionOutputMaxPages {
		t.Errorf("Turns called %d times, want %d", len(h.loom.queries), transitionOutputMaxPages)
	}
}

func TestAdvance_PausedBeforeReplying(t *testing.T) {
	const reason = "the agent session was paused before it replied"
	for _, status := range []string{loomStatusPaused, loomStatusRecoverable} {
		t.Run("no turn yet, "+status, func(t *testing.T) {
			h := newToHarness(DispatchStarted)
			h.newestPage()
			h.loom.state = loom.SessionState{Status: status}
			wantRun(t, h.advance(t), model.TransitionRunFailed, reason)
		})
		t.Run("turn not ended, "+status, func(t *testing.T) {
			h := newToHarness(DispatchStarted)
			h.newestPage(toTurn(1, toT0, "you", toText("half")))
			h.loom.state = loom.SessionState{Status: status}
			wantRun(t, h.advance(t), model.TransitionRunFailed, reason)
		})
	}
}

func TestAdvance_RowEnded(t *testing.T) {
	const reason = "the agent session ended before it replied"
	t.Run("ended", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		ended := toT0
		h.row.EndedAt = &ended
		wantRun(t, h.advance(t), model.TransitionRunFailed, reason)
		if h.loom.sessionCalls != 0 {
			t.Errorf("loom read %d times, want 0", h.loom.sessionCalls)
		}
	})
	t.Run("row gone", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		delete(h.rows.rows, h.row.ID)
		wantRun(t, h.advance(t), model.TransitionRunFailed, reason)
	})
}

func TestAdvance_RowLookupErrorWaits(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.rows.err = errors.New("db down")
	h.advance(t)
	h.wantPending(t)

	h.now = toT0.Add(31 * time.Minute)
	h.advance(t)
	h.wantPending(t)
}

func TestAdvance_RowWithoutLoomSessionWaits(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.row.LoomSessionID = nil
	h.advance(t)
	h.wantPending(t)
	if h.loom.sessionCalls != 0 {
		t.Errorf("loom read %d times, want 0", h.loom.sessionCalls)
	}
}

func TestAdvance_LoomLostTheSession(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.loom.sessionErr = fmt.Errorf("reading: %w", loom.ErrNotFound)
	wantRun(t, h.advance(t), model.TransitionRunFailed, "loom no longer has the agent session")
}

func TestAdvance_PromptingKeepsWaiting(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage(toTurn(1, toT0, "you", toText("asking")))
	h.loom.state = loom.SessionState{Status: loomStatusPrompting, Since: toT0.Add(30 * time.Second).Format(time.RFC3339)}
	h.advance(t)
	h.wantPending(t)
}

func TestAdvance_NoTurnYetWaits(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage()
	h.advance(t)
	h.wantPending(t)
}

func TestAdvance_LoomUnreachableStaysPending(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(h *toHarness)
	}{
		{"session", func(h *toHarness) { h.loom.sessionErr = fmt.Errorf("x: %w", loom.ErrUnreachable) }},
		{"turns", func(h *toHarness) { h.loom.turnsErr = fmt.Errorf("x: %w", loom.ErrUnreachable) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newToHarness(DispatchStarted)
			tc.setup(h)
			h.advance(t)
			h.wantPending(t)

			// Without loom's status there is no idle time to count.
			h.now = toT0.Add(defaultTransitionOutputTimeout + time.Second)
			h.advance(t)
			h.wantPending(t)
		})
	}
}

func TestAdvance_TimeoutNote(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage()
	h.ready(toT0)
	h.now = toT0.Add(31 * time.Minute)
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunTimedOut, "no reply after the session sat idle for 30 minutes")
	wantBody(t, got, toHeader+"\n\nNo reply was collected for action 1 (prompt_session): no reply after the session sat idle for 30 minutes.")
}

func TestAdvance_RunningNeverTimesOut(t *testing.T) {
	for _, status := range []string{loomStatusRunning, loomStatusLoading, loomStatusPrompting} {
		t.Run(status, func(t *testing.T) {
			h := newToHarness(DispatchStarted)
			h.newestPage()
			h.loom.state = loom.SessionState{Status: status, Since: toT0.Format(time.RFC3339)}
			h.now = toT0.Add(3 * time.Hour)
			h.advance(t)
			h.wantPending(t)
		})
	}
}

func TestAdvance_IdleCountsFromSince(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage()
	h.ready(toT0.Add(20 * time.Minute))
	h.now = toT0.Add(45 * time.Minute)
	h.advance(t)
	h.wantPending(t)

	h.now = toT0.Add(51 * time.Minute)
	wantRun(t, h.advance(t), model.TransitionRunTimedOut, "no reply after the session sat idle for 30 minutes")
}

func TestAdvance_IdleUnparseableSinceCountsFromCreated(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage()
	h.loom.state = loom.SessionState{Status: loomStatusReady, Since: "garbage"}
	h.now = toT0.Add(31 * time.Minute)
	wantRun(t, h.advance(t), model.TransitionRunTimedOut, "no reply after the session sat idle for 30 minutes")
}

func TestAdvance_FinishedReplyPostedAfterTheTimeout(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage(toTurn(1, toT0, "you", toText("Late but done.")))
	h.ready(toT0.Add(40 * time.Minute))
	h.now = toT0.Add(45 * time.Minute)
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunPosted, "")
	wantBody(t, got, toHeader+"\n\nLate but done.")
}

func TestAdvance_EmptyReply(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage(toTurn(1, toT0, "you", toText("")))
	h.ready(toT0.Add(30 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunEmpty, "the agent's reply was empty")
	if got.CommentID != nil || got.CommentBody != nil {
		t.Errorf("CommentID/CommentBody = %v/%v, want none", got.CommentID, got.CommentBody)
	}
	if got.ReplyTurnID == nil || *got.ReplyTurnID != 1 {
		t.Errorf("ReplyTurnID = %v, want 1", got.ReplyTurnID)
	}
}

func TestAdvance_ErrorNote(t *testing.T) {
	h := newToHarness(DispatchStarted)
	note := "rate limited"
	h.newestPage(toTurn(1, toT0, "you", toText("partial"), loomItem{Kind: "note", Error: true, Text: &note}))
	h.ready(toT0.Add(30 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunFailed, "the agent stopped with an error: rate limited")
	wantBody(t, got, wantFailureNote("the agent stopped with an error: rate limited"))
}

func TestAdvance_OlderLoomWithoutText(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage(toTurn(1, toT0, "you", loomItem{Kind: "text"}))
	h.ready(toT0.Add(30 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunFailed, "this loom sends no reply text; upgrade loom")
}

func TestAdvance_MergedTurn(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.runs.taken = true
	h.newestPage(toTurn(7, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunEmpty, "answered together with an earlier run")
	if got.CommentID != nil || got.CommentBody != nil {
		t.Errorf("CommentID/CommentBody = %v/%v, want none", got.CommentID, got.CommentBody)
	}
	if len(h.runs.takenArgs) != 1 || h.runs.takenArgs[0] != 7 {
		t.Errorf("ReplyTurnTaken turn ids = %v, want [7]", h.runs.takenArgs)
	}
}

func TestAdvance_ReplyTurnTakenErrorWaits(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.runs.takenErr = errors.New("db down")
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	h.advance(t)
	h.wantPending(t)
}

func TestAdvance_StatusLookupFails(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.statuses.err = errors.New("db down")
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunPosted, "")
	wantBody(t, got, toRawHeader+"\n\nDone.")
}

func TestAdvance_NamesFallBackWithoutAWorkflow(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.run.WorkflowID = nil
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	wantBody(t, h.advance(t), toRawHeader+"\n\nDone.")
}

func TestAdvance_StartedRunWithoutSendTimeFails(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.run.SentAt = nil
	wantRun(t, h.advance(t), model.TransitionRunFailed, "the send time was not recorded")
}

func TestAdvance_DecideOnSettledRunIsANoop(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.runs.decideSettled = true
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(h.runs.decided) != 1 {
		t.Errorf("Decide called %d times, want 1", len(h.runs.decided))
	}
	if len(h.runs.takenArgs) != 1 || len(h.loom.queries) != 1 || h.loom.sessionCalls != 1 {
		t.Errorf("further calls: taken %v, turns %d, session %d", h.runs.takenArgs, len(h.loom.queries), h.loom.sessionCalls)
	}
}

func TestAdvance_DecideErrorDoesNotStopThePass(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.runs.decideErr = errors.New("db down")
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	if err := h.svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if len(h.runs.decided) != 1 {
		t.Errorf("Decide called %d times, want 1", len(h.runs.decided))
	}
}

func TestAdvance_StopsAtTheBudget(t *testing.T) {
	h := newToHarness(DispatchStarted)
	for i := 1; i <= 2; i++ {
		run := *h.run
		run.ID = uuid.Must(uuid.NewV7())
		run.CreatedAt = toT0.Add(time.Duration(i) * time.Second)
		h.runs.runs[run.ID] = &run
	}
	h.newestPage()
	h.loom.onSession = func() { h.now = h.now.Add(40 * time.Second) }
	h.advance(t)
	if h.loom.sessionCalls != 2 {
		t.Errorf("loom read %d times, want 2", h.loom.sessionCalls)
	}
}

func TestAdvance_ListPendingError(t *testing.T) {
	h := newToHarness(DispatchStarted)
	boom := errors.New("boom")
	h.runs.listPendingErr = boom
	if err := h.svc.Advance(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap %v", err, boom)
	}
}

func TestAdvance_LoomOff(t *testing.T) {
	runs := newToFakeRuns()
	svc := NewTransitionOutputService(TransitionOutputDeps{Runs: runs})
	if err := svc.Advance(context.Background()); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if runs.listPendingCalls != 0 {
		t.Errorf("ListPending called %d times, want 0", runs.listPendingCalls)
	}
}

func TestAdvance_DeliversPostedPublicAndNotesInternal(t *testing.T) {
	for _, tc := range []struct {
		state, visibility string
	}{
		{model.TransitionRunPosted, model.VisibilityPublic},
		{model.TransitionRunTimedOut, model.VisibilityInternal},
		{model.TransitionRunFailed, model.VisibilityInternal},
	} {
		t.Run(tc.state, func(t *testing.T) {
			h := newToHarness(DispatchStarted)
			h.bot.Kind = model.UserKindAgent
			h.settle(tc.state)
			got := h.advance(t)
			if len(h.poster.calls) != 1 {
				t.Fatalf("CreateComment called %d times, want 1", len(h.poster.calls))
			}
			c := h.poster.calls[0]
			if c.info.Kind != model.UserKindAgent {
				t.Errorf("info.Kind = %q, want the bot row's kind", c.info.Kind)
			}
			if c.input.Visibility != tc.visibility {
				t.Errorf("Visibility = %q, want %q", c.input.Visibility, tc.visibility)
			}
			if c.input.ID != *h.run.CommentID || c.input.Body != "the comment body" {
				t.Errorf("input = %+v, want the run's comment id and body", c.input)
			}
			if c.info.UserID != h.bot.ID || c.info.Email != h.bot.Email || c.info.GlobalRole != h.bot.GlobalRole {
				t.Errorf("info = %+v, want the bot %+v", c.info, h.bot)
			}
			if c.projectKey != "TEST" || c.number != 7 {
				t.Errorf("posted to %s-%d, want TEST-7", c.projectKey, c.number)
			}
			if got.CommentPostedAt == nil || !got.CommentPostedAt.Equal(h.now) {
				t.Errorf("CommentPostedAt = %v, want %v", got.CommentPostedAt, h.now)
			}
		})
	}
}

func TestAdvance_DeliveryRetrySkipsExistingComment(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	h.comments.byID[*h.run.CommentID] = &model.Comment{ID: *h.run.CommentID}
	got := h.advance(t)
	if len(h.poster.calls) != 0 {
		t.Errorf("CreateComment called %d times, want 0", len(h.poster.calls))
	}
	if got.CommentPostedAt == nil || len(h.runs.delivered) != 1 {
		t.Errorf("CommentPostedAt = %v, delivered %v, want delivered once", got.CommentPostedAt, h.runs.delivered)
	}
}

func TestAdvance_DeliveryLookupErrorLeavesTheRun(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	h.comments.err = errors.New("db down")
	got := h.advance(t)
	if len(h.poster.calls) != 0 || got.CommentPostedAt != nil || len(h.runs.cleared) != 0 {
		t.Errorf("posted %d, CommentPostedAt %v, cleared %v; want a run left for the next pass", len(h.poster.calls), got.CommentPostedAt, h.runs.cleared)
	}
}

func TestAdvance_DeliveryFailureRetriesWithSameID(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	h.poster.errs = []error{errors.New("db down")}
	got := h.advance(t)
	if got.CommentPostedAt != nil || len(h.runs.cleared) != 0 {
		t.Fatalf("CommentPostedAt = %v, cleared %v; want the run left undelivered", got.CommentPostedAt, h.runs.cleared)
	}
	got = h.advance(t)
	if got.CommentPostedAt == nil {
		t.Fatal("the retry did not deliver")
	}
	if len(h.poster.calls) != 2 || h.poster.calls[0].input.ID != h.poster.calls[1].input.ID {
		t.Errorf("calls = %+v, want two with the same comment id", h.poster.calls)
	}
}

func TestAdvance_DeliveryFollowsOnTheNextRun(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.newestPage(toTurn(1, toT0, "you", toText("Done.")))
	h.ready(toT0.Add(30 * time.Second))
	got := h.advance(t)
	wantRun(t, got, model.TransitionRunPosted, "")
	if len(h.poster.calls) != 0 || got.CommentPostedAt != nil {
		t.Fatalf("the settling pass posted %d comments, want none", len(h.poster.calls))
	}
	got = h.advance(t)
	if len(h.poster.calls) != 1 || got.CommentPostedAt == nil {
		t.Fatalf("the next pass posted %d comments (CommentPostedAt %v), want 1", len(h.poster.calls), got.CommentPostedAt)
	}
	if h.poster.calls[0].input.Body != toHeader+"\n\nDone." {
		t.Errorf("Body = %q", h.poster.calls[0].input.Body)
	}
}

func TestAdvance_EmptyRunIsNeverDelivered(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.run.State = model.TransitionRunEmpty
	h.advance(t)
	if len(h.poster.calls) != 0 {
		t.Errorf("CreateComment called %d times, want 0", len(h.poster.calls))
	}
}

// wantUndeliverable checks that the run's comment was given up once, with
// reason, and that a second pass leaves it alone.
func wantUndeliverable(t *testing.T, h *toHarness, reason string) {
	t.Helper()
	h.advance(t)
	if len(h.runs.cleared) != 1 || h.runs.cleared[0].id != h.run.ID || h.runs.cleared[0].reason != reason {
		t.Fatalf("cleared = %+v, want one call for the run with %q", h.runs.cleared, reason)
	}
	if h.runs.runs[h.run.ID].CommentPostedAt != nil {
		t.Error("an undeliverable run was marked delivered")
	}
	posts := len(h.poster.calls)
	h.advance(t)
	if len(h.runs.cleared) != 1 || len(h.poster.calls) != posts {
		t.Errorf("the second pass cleared %d, posted %d more; want it to leave the run alone", len(h.runs.cleared)-1, len(h.poster.calls)-posts)
	}
}

func TestAdvance_UndeliverableItemGone(t *testing.T) {
	t.Run("item row gone", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		h.settle(model.TransitionRunPosted)
		delete(h.items.byID, h.item.ID)
		wantUndeliverable(t, h, "work item gone")
		if len(h.poster.calls) != 0 {
			t.Errorf("CreateComment called %d times, want 0", len(h.poster.calls))
		}
	})
	t.Run("soft-deleted item", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		h.settle(model.TransitionRunPosted)
		h.poster.errs = []error{fmt.Errorf("getting item: %w", model.ErrNotFound)}
		wantUndeliverable(t, h, "getting item: not found")
	})
}

func TestAdvance_UndeliverableProjectGone(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	delete(h.projects.byKey, h.project.Key) // a soft-deleted project is no longer found
	wantUndeliverable(t, h, "project gone")
	if len(h.poster.calls) != 0 {
		t.Errorf("CreateComment called %d times, want 0", len(h.poster.calls))
	}
}

func TestAdvance_UndeliverableCommentBodyMissing(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	h.run.CommentBody = nil
	wantUndeliverable(t, h, "comment body missing")
}

func TestAdvance_DeliveryConflictCountsAsDelivered(t *testing.T) {
	// The insert landed before a crash and the comment was then deleted, so
	// GetByID no longer finds it and the preset ID collides on the primary key.
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	h.poster.errs = []error{fmt.Errorf("creating comment: %w", model.ErrConflict)}
	got := h.advance(t)
	if got.CommentPostedAt == nil {
		t.Fatal("CommentPostedAt = nil, want the run marked delivered")
	}
	if len(h.poster.calls) != 1 || len(h.runs.cleared) != 0 {
		t.Errorf("posted %d, cleared %v; want one post and no give-up", len(h.poster.calls), h.runs.cleared)
	}
	h.advance(t)
	if len(h.poster.calls) != 1 {
		t.Errorf("the second pass posted again (%d calls)", len(h.poster.calls))
	}
}

func TestAdvance_UndeliverableForbidden(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	h.poster.errs = []error{model.ErrForbidden}
	wantUndeliverable(t, h, model.ErrForbidden.Error())
}

func TestAdvance_UndeliverableBotNotMember(t *testing.T) {
	t.Run("not a member", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		h.settle(model.TransitionRunPosted)
		delete(h.members.roles, [2]uuid.UUID{h.project.ID, h.bot.ID})
		wantUndeliverable(t, h, errAgentUserNotMember().Error())
		if len(h.poster.calls) != 0 {
			t.Errorf("CreateComment called %d times, want 0", len(h.poster.calls))
		}
	})
	t.Run("bot missing", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		h.settle(model.TransitionRunPosted)
		delete(h.users.byEmail, toBotEmail)
		wantUndeliverable(t, h, errAgentUserMissing().Error())
	})
}

func TestAdvance_DeliveryErrorsRetry(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(h *toHarness)
	}{
		{"item lookup", func(h *toHarness) { h.items.err = errors.New("db down") }},
		{"project lookup", func(h *toHarness) { h.svc.d.Projects = &toFailingProjects{} }},
		{"bot lookup", func(h *toHarness) { h.svc.d.Users = &toFailingUsers{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newToHarness(DispatchStarted)
			h.settle(model.TransitionRunPosted)
			tc.setup(h)
			got := h.advance(t)
			if len(h.runs.cleared) != 0 || got.CommentPostedAt != nil || len(h.poster.calls) != 0 {
				t.Errorf("cleared %v, CommentPostedAt %v, posted %d; want the run left for the next pass", h.runs.cleared, got.CommentPostedAt, len(h.poster.calls))
			}
		})
	}
}

type toFailingProjects struct{}

func (*toFailingProjects) GetByID(context.Context, uuid.UUID) (*model.Project, error) {
	return nil, errors.New("db down")
}

type toFailingUsers struct{}

func (*toFailingUsers) GetByEmail(context.Context, string) (*model.User, error) {
	return nil, errors.New("db down")
}

func TestAdvance_DeliveryCountsAgainstTheBudget(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	h.poster.onCall = func() { h.now = h.now.Add(transitionOutputBudget + time.Second) }
	pending := *h.run
	pending.ID = uuid.Must(uuid.NewV7())
	pending.State, pending.CommentID, pending.CommentBody = model.TransitionRunPending, nil, nil
	h.runs.runs[pending.ID] = &pending
	h.advance(t)
	if len(h.poster.calls) != 1 {
		t.Fatalf("posted %d comments, want 1", len(h.poster.calls))
	}
	if h.loom.sessionCalls != 0 {
		t.Errorf("loom read %d times after delivery spent the budget, want 0", h.loom.sessionCalls)
	}
}

func TestAdvance_DeliveryStopsAtTheBudget(t *testing.T) {
	h := newToHarness(DispatchStarted)
	h.settle(model.TransitionRunPosted)
	second := *h.run
	second.ID = uuid.Must(uuid.NewV7())
	second.CreatedAt = toT0.Add(time.Second)
	id := uuid.Must(uuid.NewV7())
	second.CommentID = &id
	h.runs.runs[second.ID] = &second
	h.poster.onCall = func() { h.now = h.now.Add(transitionOutputBudget + time.Second) }
	h.advance(t)
	if len(h.poster.calls) != 1 {
		t.Errorf("posted %d comments, want 1: the budget ended after the first", len(h.poster.calls))
	}
}

func TestAdvance_StopsWhenTheContextIsCancelled(t *testing.T) {
	t.Run("collecting", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		second := *h.run
		second.ID = uuid.Must(uuid.NewV7())
		second.CreatedAt = toT0.Add(time.Second)
		h.runs.runs[second.ID] = &second
		h.newestPage()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.loom.onSession = cancel
		if err := h.svc.Advance(ctx); err != nil {
			t.Fatalf("Advance: %v", err)
		}
		if h.loom.sessionCalls != 1 {
			t.Errorf("loom read %d times, want 1: the second run waits for the next pass", h.loom.sessionCalls)
		}
	})
	t.Run("delivering", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		h.settle(model.TransitionRunPosted)
		second := *h.run
		second.ID = uuid.Must(uuid.NewV7())
		second.CreatedAt = toT0.Add(time.Second)
		id := uuid.Must(uuid.NewV7())
		second.CommentID = &id
		h.runs.runs[second.ID] = &second
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		h.poster.onCall = cancel
		if err := h.svc.Advance(ctx); err != nil {
			t.Fatalf("Advance: %v", err)
		}
		if len(h.poster.calls) != 1 {
			t.Errorf("posted %d comments, want 1", len(h.poster.calls))
		}
		if h.runs.listPendingCalls != 0 {
			t.Errorf("ListPending called %d times after the cancel, want 0", h.runs.listPendingCalls)
		}
	})
}

func TestAdvance_OlderPagesKeepTheFirstConversation(t *testing.T) {
	h := newToHarness(DispatchStarted)
	e1, e2 := int64(900), int64(800)
	h.loom.pages[""] = loomTurnsPage{Conversation: "conv-9", Turns: []loomTurn{
		toTurn(4, toT0.Add(50*time.Second), "plugin", toText("later")),
	}, Earlier: &e1}
	h.loom.pages["900"] = loomTurnsPage{Turns: []loomTurn{ // omits its conversation
		toTurn(3, toT0.Add(40*time.Second), "plugin", toText("middle")),
	}, Earlier: &e2}
	h.loom.pages["800"] = loomTurnsPage{Turns: []loomTurn{
		toTurn(1, toT0.Add(-10*time.Second), "you", toText("before")),
		toTurn(2, toT0.Add(time.Second), "you", toText("ours")),
	}}
	h.ready(toT0.Add(60 * time.Second))
	wantBody(t, h.advance(t), toHeader+"\n\nours")
	if len(h.loom.queries) != 3 {
		t.Fatalf("Turns called %d times, want 3", len(h.loom.queries))
	}
	for _, q := range h.loom.queries[1:] {
		if q.Get("conversation") != "conv-9" {
			t.Errorf("query %v, want conversation=conv-9", q)
		}
	}
}

func TestAdvance_ResetOnAnOlderPageWaits(t *testing.T) {
	// Loom answers an older-page query for a conversation that is no longer
	// current with the current conversation's newest page and reset=true; those
	// turns are not older than the first page's.
	h := newToHarness(DispatchStarted)
	earlier := int64(900)
	h.loom.pages[""] = loomTurnsPage{Conversation: "conv-9", Turns: []loomTurn{
		toTurn(3, toT0.Add(50*time.Second), "plugin", toText("later")),
	}, Earlier: &earlier}
	h.loom.pages["900"] = loomTurnsPage{Conversation: "conv-10", Reset: true, Turns: []loomTurn{
		toTurn(1, toT0.Add(-10*time.Second), "you", toText("before")),
		toTurn(2, toT0.Add(time.Second), "you", toText("ours")),
	}}
	h.ready(toT0.Add(60 * time.Second))
	h.advance(t)
	h.wantPending(t)
	if len(h.loom.queries) != 2 {
		t.Errorf("Turns called %d times, want 2", len(h.loom.queries))
	}
}

func TestAdvance_DeliveryStoreErrorsDoNotStopThePass(t *testing.T) {
	t.Run("listing", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		h.runs.listUndeliveredErr = errors.New("db down")
		h.newestPage()
		h.advance(t)
		if h.loom.sessionCalls != 1 {
			t.Errorf("loom read %d times, want the pass to go on to collecting", h.loom.sessionCalls)
		}
	})
	t.Run("marking delivered", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		h.settle(model.TransitionRunPosted)
		h.runs.markErr = errors.New("db down")
		if got := h.advance(t); got.CommentPostedAt != nil {
			t.Errorf("CommentPostedAt = %v, want the run left for the next pass", got.CommentPostedAt)
		}
	})
	t.Run("giving up", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		h.settle(model.TransitionRunPosted)
		delete(h.items.byID, h.item.ID)
		h.runs.clearErr = errors.New("db down")
		if got := h.advance(t); got.CommentID == nil {
			t.Error("the comment id was cleared despite the store error")
		}
	})
}

// --- server log entries ---

// logged sets the harness's recorder and returns it.
func (h *toHarness) logged() *fakeActivity {
	act := &fakeActivity{}
	h.svc.d.Log = act
	return act
}

func TestTransitionOutput_RecordsPostedAndFailed(t *testing.T) {
	t.Run("posted", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		act := h.logged()
		h.settle(model.TransitionRunPosted)
		h.advance(t)
		en := act.only(t, "transition_output.posted")
		if en.Kind != model.ServerLogKindAction || en.Trigger != model.ServerLogTriggerSchedule || en.Outcome != model.ServerLogOutcomeOK ||
			en.ErrorKey != "" || en.ActorType != model.ServerLogActorSystem {
			t.Fatalf("entry = %+v", en)
		}
		if en.WorkItemID == nil || *en.WorkItemID != h.item.ID || en.SessionID == nil || *en.SessionID != h.row.ID {
			t.Fatalf("item %v session %v, want %v and %v", en.WorkItemID, en.SessionID, h.item.ID, h.row.ID)
		}
		if en.Metadata["run_id"] != h.run.ID.String() || len(en.Metadata) != 1 {
			t.Fatalf("metadata = %+v, want the run's identifier only", en.Metadata)
		}
		if en.NamespaceID != nil || en.NamespaceSlug != "" {
			t.Fatalf("a capture site never sets the namespace: %+v", en)
		}
		assertEntryHasNoText(t, en, "the comment body")
		h.advance(t)
		if n := len(act.named("transition_output.posted")); n != 1 {
			t.Fatalf("%d posted entries after another pass, want 1", n)
		}
	})

	cases := []struct {
		name    string
		setup   func(h *toHarness)
		wantKey string
	}{
		{"item gone", func(h *toHarness) { delete(h.items.byID, h.item.ID) }, "work_item_gone"},
		{"project gone", func(h *toHarness) { delete(h.projects.byKey, h.project.Key) }, "project_gone"},
		{"comment body missing", func(h *toHarness) { h.run.CommentBody = nil }, "comment_body_missing"},
		{"agent user missing", func(h *toHarness) { delete(h.users.byEmail, toBotEmail) }, "agent_user_missing"},
		{"agent user not a member", func(h *toHarness) { delete(h.members.roles, [2]uuid.UUID{h.project.ID, h.bot.ID}) }, "agent_user_not_member"},
		// The poster's errors carry text and, here, no key: the entry leaves
		// the key empty rather than carry the text.
		{"poster says not found", func(h *toHarness) { h.poster.errs = []error{fmt.Errorf("SECRET text: %w", model.ErrNotFound)} }, ""},
		{"poster says forbidden", func(h *toHarness) { h.poster.errs = []error{fmt.Errorf("SECRET text: %w", model.ErrForbidden)} }, ""},
		{"poster says forbidden with a key", func(h *toHarness) {
			h.poster.errs = []error{model.NewKeyedError(model.ErrForbidden, "comment_locked", "SECRET text", map[string]string{"why": "SECRET text"})}
		}, "comment_locked"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newToHarness(DispatchStarted)
			act := h.logged()
			h.settle(model.TransitionRunPosted)
			tc.setup(h)
			h.advance(t)
			en := act.only(t, "transition_output.failed")
			if en.Kind != model.ServerLogKindAction || en.Trigger != model.ServerLogTriggerSchedule || en.Outcome != model.ServerLogOutcomeError ||
				en.ErrorKey != tc.wantKey || en.ActorType != model.ServerLogActorSystem {
				t.Fatalf("entry = %+v, want an error %q", en, tc.wantKey)
			}
			if en.WorkItemID == nil || *en.WorkItemID != h.item.ID || en.SessionID == nil || *en.SessionID != h.row.ID {
				t.Fatalf("item %v session %v", en.WorkItemID, en.SessionID)
			}
			assertEntryHasNoText(t, en, "SECRET text")
			if got := act.named("transition_output.posted"); len(got) != 0 {
				t.Fatalf("posted entries = %+v", got)
			}
			h.advance(t)
			if n := len(act.named("transition_output.failed")); n != 1 {
				t.Fatalf("%d failed entries after another pass, want 1", n)
			}
		})
	}
}

// A comment that already exists was not posted by this pass, and a give-up
// that could not be stored is not a give-up yet.
func TestTransitionOutput_RecordsNothingWhenNothingHappened(t *testing.T) {
	t.Run("the comment exists", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		act := h.logged()
		h.settle(model.TransitionRunPosted)
		h.poster.errs = []error{fmt.Errorf("creating comment: %w", model.ErrConflict)}
		h.advance(t)
		if got := act.all(); len(got) != 0 {
			t.Fatalf("entries = %+v, want none", got)
		}
	})
	t.Run("a transient post failure", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		act := h.logged()
		h.settle(model.TransitionRunPosted)
		h.poster.errs = []error{errors.New("db down")}
		h.advance(t)
		if got := act.all(); len(got) != 0 {
			t.Fatalf("entries = %+v, want none", got)
		}
	})
	t.Run("the give-up was not stored", func(t *testing.T) {
		h := newToHarness(DispatchStarted)
		act := h.logged()
		h.settle(model.TransitionRunPosted)
		delete(h.items.byID, h.item.ID)
		h.runs.clearErr = errors.New("db down")
		h.advance(t)
		if got := act.all(); len(got) != 0 {
			t.Fatalf("entries = %+v, want none", got)
		}
	})
}
