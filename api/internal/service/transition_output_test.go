package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// toFakeRuns is an in-memory TransitionRunRepository that records its calls.
type toFakeRuns struct {
	runs      map[uuid.UUID]*model.TransitionActionRun
	created   []*model.TransitionActionRun
	createErr error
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

func (f *toFakeRuns) ListPending(context.Context, int) ([]model.TransitionActionRun, error) {
	return nil, nil
}

func (f *toFakeRuns) ListUndelivered(context.Context, int) ([]model.TransitionActionRun, error) {
	return nil, nil
}

func (f *toFakeRuns) HasPendingForSession(context.Context, uuid.UUID) (bool, error) {
	return false, nil
}

func (f *toFakeRuns) Decide(context.Context, uuid.UUID, model.TransitionRunDecision, time.Time) (bool, error) {
	return false, nil
}

func (f *toFakeRuns) MarkDelivered(context.Context, uuid.UUID, time.Time) error { return nil }

func (f *toFakeRuns) ClearUndeliverable(context.Context, uuid.UUID, string, time.Time) error {
	return nil
}

func (f *toFakeRuns) ReplyTurnTaken(context.Context, uuid.UUID, int64, uuid.UUID) (bool, error) {
	return false, nil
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
