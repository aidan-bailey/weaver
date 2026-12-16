package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// prLander is a PullRequestLander that records each head and answers raw or err.
type prLander struct {
	raw   string
	err   error
	heads []string
	// afterLand, when set, runs once loom has answered, before the answer returns.
	afterLand func()
}

func (l *prLander) LandSession(_ context.Context, _ *model.LoomSession, head string) (json.RawMessage, error) {
	l.heads = append(l.heads, head)
	if l.err != nil {
		return nil, l.err
	}
	if l.afterLand != nil {
		l.afterLand()
	}
	return json.RawMessage(l.raw), nil
}

// mergeFixture is the fixture's own open pull request with the stored head
// cmpHead, its session live in loom (ID 42), and a lander answering a plain
// fast-forward onto main.
func mergeFixture(t *testing.T) (*prFixture, *model.PullRequest, *prLander) {
	t.Helper()
	fx := newPRFixture(t)
	pr := fx.seedOwn()
	head := cmpHead
	pr.HeadCommit = &head
	loomID := int64(42)
	fx.session.LoomSessionID = &loomID
	lander := &prLander{raw: `{"base":"main","head":"` + cmpHead + `","already":false,"notices":null}`}
	fx.svc.lander = lander
	return fx, pr, lander
}

func TestPullRequestService_Merge_LandsAndRecords(t *testing.T) {
	ctx := context.Background()
	fx, pr, lander := mergeFixture(t)
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if !reflect.DeepEqual(lander.heads, []string{cmpHead}) {
		t.Errorf("lander heads = %v", lander.heads)
	}
	if string(res.Land) != lander.raw {
		t.Errorf("land = %s, want loom's answer %s", res.Land, lander.raw)
	}
	if res.Detail.State != model.PullRequestMerged || res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != cmpHead {
		t.Errorf("detail = %+v", res.Detail.PullRequest)
	}
	if len(fx.store.events) != 1 {
		t.Fatalf("events = %d, want 1", len(fx.store.events))
	}
	ev := fx.store.events[0]
	if ev.EventType != model.PullRequestEventMerged || ev.ActorID == nil || *ev.ActorID != fx.member.UserID {
		t.Errorf("event = %+v", ev)
	}
	want := map[string]any{"commit": cmpHead, "base": "main", "already": false}
	if !reflect.DeepEqual(ev.Metadata, want) {
		t.Errorf("metadata = %v, want %v", ev.Metadata, want)
	}
}

// A client that disconnects while the land runs cancels the request's
// context; loom's confirmed land is still recorded.
func TestPullRequestService_Merge_RecordsAfterTheRequestIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx, pr, lander := mergeFixture(t)
	lander.afterLand = cancel
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.Detail.State != model.PullRequestMerged || res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != cmpHead {
		t.Errorf("detail = %+v", res.Detail.PullRequest)
	}
	if len(fx.store.events) != 1 || fx.store.events[0].EventType != model.PullRequestEventMerged {
		t.Errorf("events = %+v, want one merged", fx.store.events)
	}
}

func TestPullRequestService_Merge_Refusals(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	cases := []struct {
		name string
		key  string // the keyed error, "" when want is checked instead
		want error
		head string
		prep func(fx *prFixture, pr *model.PullRequest)
		role string // the caller's project role; "" is a member
	}{
		{"closed", "pull_request_closed", model.ErrConflict, cmpHead, func(_ *prFixture, pr *model.PullRequest) { pr.State = model.PullRequestClosed }, ""},
		{"no stored head", "pull_request_not_in_mirror", model.ErrConflict, cmpHead, func(_ *prFixture, pr *model.PullRequest) { pr.HeadCommit = nil }, ""},
		{"head moved", "pull_request_head_moved", model.ErrConflict, tipBase, nil, ""},
		{"no session", "pull_request_session_ended", model.ErrConflict, cmpHead, func(_ *prFixture, pr *model.PullRequest) { pr.SessionID = nil }, ""},
		{"session row gone", "pull_request_session_ended", model.ErrConflict, cmpHead, func(fx *prFixture, _ *model.PullRequest) { delete(fx.sessions.rows, fx.session.ID) }, ""},
		{"session ended", "pull_request_session_ended", model.ErrConflict, cmpHead, func(fx *prFixture, _ *model.PullRequest) { fx.session.EndedAt = &now }, ""},
		{"never reached loom", "pull_request_session_ended", model.ErrConflict, cmpHead, func(fx *prFixture, _ *model.PullRequest) { fx.session.LoomSessionID = nil }, ""},
		{"no lander", "loom_not_configured", model.ErrUnavailable, cmpHead, func(fx *prFixture, _ *model.PullRequest) { fx.svc.lander = nil }, ""},
		{"viewer", "", model.ErrForbidden, cmpHead, nil, model.ProjectRoleViewer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, pr, lander := mergeFixture(t)
			if tc.prep != nil {
				tc.prep(fx, pr)
			}
			info := fx.member
			if tc.role != "" {
				info = fx.roleOf[tc.role]
			}
			_, err := fx.svc.Merge(ctx, info, "PROJ", fx.repo.ID, pr.Number, tc.head)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.key != "" && keyOf(t, err) != tc.key {
				t.Errorf("key = %q, want %q", keyOf(t, err), tc.key)
			}
			if len(lander.heads) != 0 || fx.store.setMergedCalls != 0 {
				t.Errorf("a refused merge landed %v / recorded %d times", lander.heads, fx.store.setMergedCalls)
			}
		})
	}
}

func TestPullRequestService_Merge_AlreadyMergedAnswersUnchanged(t *testing.T) {
	ctx := context.Background()
	fx, pr, lander := mergeFixture(t)
	pr.State = model.PullRequestMerged
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, tipBase)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.Land != nil || res.Detail.State != model.PullRequestMerged {
		t.Errorf("land = %s, state = %s", res.Land, res.Detail.State)
	}
	if len(lander.heads) != 0 || fx.store.setMergedCalls != 0 {
		t.Errorf("an already merged pull request landed %v / recorded %d times", lander.heads, fx.store.setMergedCalls)
	}
}

func TestPullRequestService_Merge_LanderErrorPassesThrough(t *testing.T) {
	ctx := context.Background()
	fx, pr, lander := mergeFixture(t)
	lander.err = model.NewKeyedError(model.ErrUnavailable, "agent_land_unconfirmed", "x", nil)
	_, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if !errors.Is(err, model.ErrUnavailable) || keyOf(t, err) != "agent_land_unconfirmed" {
		t.Fatalf("err = %v, want ErrUnavailable with key agent_land_unconfirmed", err)
	}
	if fx.store.setMergedCalls != 0 || fx.store.prs[0].State != model.PullRequestOpen {
		t.Errorf("a failed land recorded %d times, state %s", fx.store.setMergedCalls, fx.store.prs[0].State)
	}
}

func TestPullRequestService_Merge_ConcurrentMergeWins(t *testing.T) {
	ctx := context.Background()
	fx, pr, lander := mergeFixture(t)
	fx.store.mergeRace = true
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.Detail.State != model.PullRequestMerged || string(res.Land) != lander.raw {
		t.Errorf("state = %s, land = %s", res.Detail.State, res.Land)
	}
	if len(fx.store.events) != 0 {
		t.Errorf("events = %d, want 0: the winner recorded it", len(fx.store.events))
	}
}

// A Close that lands between loom's land and the record wins the row: Merge
// answers the closed pull request with loom's land, and records no merge.
func TestPullRequestService_Merge_ConcurrentCloseWins(t *testing.T) {
	ctx := context.Background()
	fx, pr, lander := mergeFixture(t)
	fx.store.closeRace = true
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.Detail.State != model.PullRequestClosed || string(res.Land) != lander.raw {
		t.Errorf("state = %s, land = %s; want closed with loom's land", res.Detail.State, res.Land)
	}
	if res.Detail.LandedCommit != nil || res.Detail.MergedAt != nil {
		t.Errorf("landed commit %v, merged at %v; want neither on a closed pull request", res.Detail.LandedCommit, res.Detail.MergedAt)
	}
	if fx.store.setMergedCalls != 1 || len(fx.store.events) != 0 {
		t.Errorf("SetMerged calls = %d, events = %d; want 1 and 0", fx.store.setMergedCalls, len(fx.store.events))
	}
}

func TestPullRequestService_Merge_AnswerWithoutBase(t *testing.T) {
	ctx := context.Background()
	fx, pr, lander := mergeFixture(t)
	lander.raw = `{"head":"` + tipBase + `","already":true}`
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != cmpHead {
		t.Errorf("landed commit = %v, want the verified head %s", res.Detail.LandedCommit, cmpHead)
	}
	if len(fx.store.events) != 1 {
		t.Fatalf("events = %d, want 1", len(fx.store.events))
	}
	md := fx.store.events[0].Metadata
	if md["base"] != "" || md["already"] != true {
		t.Errorf("metadata = %v", md)
	}
}

// prItemMover is a PullRequestItemMover that records each call and answers
// from errs (by item number) and warns.
type prItemMover struct {
	calls []prMoveCall
	errs  map[int]error
	warns []model.WorkItemWarning
}

type prMoveCall struct {
	info       *model.AuthInfo
	projectKey string
	number     int
	input      UpdateWorkItemInput
	ctxErr     error // the context's error when the mover was called
}

func (m *prItemMover) UpdateWithWarnings(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input UpdateWorkItemInput) (*model.WorkItem, []model.WorkItemWarning, error) {
	m.calls = append(m.calls, prMoveCall{info: info, projectKey: projectKey, number: itemNumber, input: input, ctxErr: ctx.Err()})
	if err := m.errs[itemNumber]; err != nil {
		return nil, nil, err
	}
	return &model.WorkItem{ItemNumber: itemNumber}, m.warns, nil
}

// prItemWorkflows is a PullRequestItemWorkflows that answers by item type, and
// model.ErrNotFound for a type it has no workflow for.
type prItemWorkflows struct{ byType map[string]*model.Workflow }

func (w *prItemWorkflows) For(_ context.Context, _ *model.Project, itemType string) (*model.Workflow, error) {
	if wf, ok := w.byType[itemType]; ok {
		return wf, nil
	}
	return nil, model.ErrNotFound
}

// moveFixture is mergeFixture with the session item (PROJ-7, type "task", in
// "review") on a workflow whose merged status is "done", and a mover and a
// resolver wired in.
func moveFixture(t *testing.T) (*prFixture, *model.PullRequest, *prItemMover) {
	t.Helper()
	fx, pr, _ := mergeFixture(t)
	fx.item.Type, fx.item.Status, fx.item.DisplayID = "task", "review", "PROJ-7"
	fx.store.items[0].DisplayID = "PROJ-7"
	mover := &prItemMover{}
	fx.svc.itemMover = mover
	fx.svc.itemWorkflows = &prItemWorkflows{byType: map[string]*model.Workflow{
		"task": {Name: "Task flow", MergedStatus: strPtr("done")},
	}}
	return fx, pr, mover
}

// linkItem stores PROJ-<number> of the given type and status, hand-linked to
// the pull request, and returns it.
func linkItem(fx *prFixture, number int, itemType, status string) *model.WorkItem {
	it := &model.WorkItem{
		ID: uuid.New(), ProjectID: fx.project.ID, ItemNumber: number, DisplayID: fmt.Sprintf("PROJ-%d", number),
		Type: itemType, Status: status,
	}
	fx.items.items[it.ID] = it
	fx.store.items = append(fx.store.items, model.PullRequestItem{WorkItemID: it.ID, ItemNumber: number, DisplayID: it.DisplayID})
	return it
}

func TestPullRequestService_Merge_MovesItemToMergedStatus(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 1 {
		t.Fatalf("mover calls = %d, want 1", len(mover.calls))
	}
	c := mover.calls[0]
	if c.info != fx.member || c.projectKey != "PROJ" || c.number != 7 {
		t.Errorf("call = info %p key %q number %d; want the merging user, PROJ, 7", c.info, c.projectKey, c.number)
	}
	want := UpdateWorkItemInput{Status: strPtr("done"), RunTransitionActions: true}
	if !reflect.DeepEqual(c.input, want) {
		t.Errorf("input = %+v, want only the status and RunTransitionActions", c.input)
	}
	want1 := []PullRequestItemMove{{DisplayID: "PROJ-7", Status: "done", Moved: true}}
	if !reflect.DeepEqual(res.ItemMoves, want1) {
		t.Errorf("ItemMoves = %+v, want %+v", res.ItemMoves, want1)
	}
}

func TestPullRequestService_Merge_MovesEveryLinkedItem(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	linkItem(fx, 8, "task", "in_progress")
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 2 || mover.calls[0].number != 7 || mover.calls[1].number != 8 {
		t.Fatalf("mover calls = %+v, want items 7 then 8", mover.calls)
	}
	if len(res.ItemMoves) != 2 || res.ItemMoves[1].DisplayID != "PROJ-8" || !res.ItemMoves[1].Moved {
		t.Errorf("ItemMoves = %+v", res.ItemMoves)
	}
}

func TestPullRequestService_Merge_SkipsItemsWithNothingToDo(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	fx.svc.itemWorkflows.(*prItemWorkflows).byType["plain"] = &model.Workflow{Name: "No merged status"}
	linkItem(fx, 8, "plain", "review")   // a workflow with no merged status
	linkItem(fx, 9, "task", "done")      // already in the merged status
	linkItem(fx, 10, "orphan", "review") // no workflow for its type
	fx.item.Status = "done"              // the session item is already there too

	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 0 || len(res.ItemMoves) != 0 {
		t.Errorf("mover calls = %+v, ItemMoves = %+v; want none", mover.calls, res.ItemMoves)
	}
}

func TestPullRequestService_Merge_MoveFailureNeverFailsTheMerge(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		reason string
	}{
		{"invalid transition", fmt.Errorf("transition from review to done: %w", model.ErrInvalidTransition), "no_transition"},
		{"keyed error", model.NewKeyedError(model.ErrConflict, "sub_items_incomplete", "2 sub-items open", map[string]string{"count": "2"}), "sub_items_incomplete"},
		{"plain error", errors.New("database is down"), "failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, pr, mover := moveFixture(t)
			mover.errs = map[int]error{7: tc.err}
			res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if err != nil {
				t.Fatalf("Merge: %v, want a merge that stands", err)
			}
			if res.Detail.State != model.PullRequestMerged {
				t.Errorf("state = %s, want merged", res.Detail.State)
			}
			want := []PullRequestItemMove{{DisplayID: "PROJ-7", Status: "done", Moved: false, Reason: tc.reason}}
			if !reflect.DeepEqual(res.ItemMoves, want) {
				t.Errorf("ItemMoves = %+v, want %+v", res.ItemMoves, want)
			}
		})
	}
}

func TestPullRequestService_Merge_CarriesActionWarnings(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	mover.warns = []model.WorkItemWarning{{Code: "transition_action_not_assignee"}}
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.ItemMoves) != 1 || !res.ItemMoves[0].Moved || !reflect.DeepEqual(res.ItemMoves[0].Warnings, mover.warns) {
		t.Errorf("ItemMoves = %+v, want a moved entry carrying %+v", res.ItemMoves, mover.warns)
	}
}

func TestPullRequestService_Merge_MovesOnlyWhenThisCallRecorded(t *testing.T) {
	cases := []struct {
		name string
		prep func(fx *prFixture, pr *model.PullRequest, lander *prLander)
	}{
		{"already merged", func(_ *prFixture, pr *model.PullRequest, _ *prLander) { pr.State = model.PullRequestMerged }},
		{"lost the SetMerged race", func(fx *prFixture, _ *model.PullRequest, _ *prLander) { fx.store.mergeRace = true }},
		{"a close won", func(fx *prFixture, _ *model.PullRequest, _ *prLander) { fx.store.closeRace = true }},
		{"lander error", func(_ *prFixture, _ *model.PullRequest, l *prLander) {
			l.err = model.NewKeyedError(model.ErrUnavailable, "agent_land_unconfirmed", "x", nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, pr, mover := moveFixture(t)
			lander := fx.svc.lander.(*prLander)
			tc.prep(fx, pr, lander)
			res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
			if err == nil {
				if len(res.ItemMoves) != 0 {
					t.Errorf("ItemMoves = %+v, want none", res.ItemMoves)
				}
			}
			if len(mover.calls) != 0 {
				t.Errorf("mover called %d times, want 0", len(mover.calls))
			}
		})
	}
}

// The mover must not inherit the request's cancellation: the merge is
// recorded, so its moves run to completion.
func TestPullRequestService_Merge_MovesAfterTheRequestIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fx, pr, mover := moveFixture(t)
	fx.svc.lander.(*prLander).afterLand = cancel
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 1 || mover.calls[0].ctxErr != nil {
		t.Fatalf("mover calls = %+v, want one with a live context", mover.calls)
	}
	if len(res.ItemMoves) != 1 || !res.ItemMoves[0].Moved {
		t.Errorf("ItemMoves = %+v", res.ItemMoves)
	}
}

func TestPullRequestService_Merge_NoMoverNoMoves(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	fx.svc.itemMover = nil
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil || len(res.ItemMoves) != 0 {
		t.Fatalf("err = %v, ItemMoves = %+v; want a merge with no moves", err, res.ItemMoves)
	}
	fx, pr, mover := moveFixture(t)
	fx.svc.itemWorkflows = nil
	res, err = fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil || len(res.ItemMoves) != 0 || len(mover.calls) != 0 {
		t.Fatalf("err = %v, ItemMoves = %+v, calls = %d; want a merge with no moves", err, res.ItemMoves, len(mover.calls))
	}
}

// A workflow lookup or an item read that fails leaves the item unmoved, with no
// entry for an item that is gone and a "failed" one otherwise.
func TestPullRequestService_Merge_UnreadableItemNeverFailsTheMerge(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	fx.svc.itemWorkflows = &prFailingWorkflows{}
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(mover.calls) != 0 {
		t.Errorf("mover called %d times", len(mover.calls))
	}
	want := []PullRequestItemMove{{DisplayID: "PROJ-7", Moved: false, Reason: "failed"}}
	if !reflect.DeepEqual(res.ItemMoves, want) {
		t.Errorf("ItemMoves = %+v, want %+v", res.ItemMoves, want)
	}

	// An item deleted since it was linked is skipped.
	fx, pr, mover = moveFixture(t)
	delete(fx.items.items, fx.item.ID)
	res, err = fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil || len(res.ItemMoves) != 0 || len(mover.calls) != 0 {
		t.Errorf("err = %v, ItemMoves = %+v, calls = %d; want a merge with no moves", err, res.ItemMoves, len(mover.calls))
	}
}

type prFailingWorkflows struct{}

func (prFailingWorkflows) For(context.Context, *model.Project, string) (*model.Workflow, error) {
	return nil, errors.New("workflow store down")
}

func TestPullRequestService_Merge_RecordsEachItemMove(t *testing.T) {
	const secret = "SECRET-text-never-logged"
	fx, pr, mover := moveFixture(t)
	act := &fakeActivity{}
	fx.svc.log = act
	fx.store.items[0].Title = secret
	second := linkItem(fx, 8, "task", "review")
	mover.errs = map[int]error{8: model.NewKeyedError(model.ErrConflict, "sub_items_incomplete", secret, map[string]string{"reason": secret})}

	if _, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	entries := act.named("pull_request.item_move")
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want one per item (all: %+v)", len(entries), act.all())
	}
	ok, failed := entries[0], entries[1]
	if ok.Kind != model.ServerLogKindAction || ok.Trigger != model.ServerLogTriggerRequest ||
		ok.Outcome != model.ServerLogOutcomeOK || ok.ErrorKey != "" {
		t.Errorf("moved entry = %+v", ok)
	}
	if ok.WorkItemID == nil || *ok.WorkItemID != fx.item.ID || ok.ProjectID == nil || *ok.ProjectID != fx.project.ID ||
		ok.UserID == nil || *ok.UserID != fx.member.UserID || ok.ActorType != model.ServerLogActorUser {
		t.Errorf("moved entry ids = %+v", ok)
	}
	if ok.Metadata["pull_request_id"] != pr.ID.String() || ok.Metadata["to"] != "done" {
		t.Errorf("moved entry metadata = %v", ok.Metadata)
	}
	if failed.Outcome != model.ServerLogOutcomeError || failed.ErrorKey != "sub_items_incomplete" ||
		failed.WorkItemID == nil || *failed.WorkItemID != second.ID {
		t.Errorf("failed entry = %+v", failed)
	}
	for _, e := range entries {
		assertEntryHasNoText(t, e, secret)
	}
}

func TestPullRequestService_Merge_RecordsMoveFailureKeys(t *testing.T) {
	cases := map[string]struct {
		err error
		key string
	}{
		"invalid transition": {model.ErrInvalidTransition, "no_transition"},
		"plain error":        {errors.New("boom"), "failed"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fx, pr, mover := moveFixture(t)
			act := &fakeActivity{}
			fx.svc.log = act
			mover.errs = map[int]error{7: tc.err}
			if _, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err != nil {
				t.Fatalf("Merge: %v", err)
			}
			e := act.only(t, "pull_request.item_move")
			if e.Outcome != model.ServerLogOutcomeError || e.ErrorKey != tc.key {
				t.Errorf("entry = %+v, want an error with key %q", e, tc.key)
			}
		})
	}
}

// Nothing to move records nothing, and a merge with no recorder still moves.
func TestPullRequestService_Merge_MoveLogIsOptionalAndQuietWhenIdle(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	act := &fakeActivity{}
	fx.svc.log = act
	fx.item.Status = "done"
	if _, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if got := act.all(); len(got) != 0 {
		t.Errorf("entries = %+v, want none for a merge with nothing to move", got)
	}

	fx, pr, mover := moveFixture(t)
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil || len(mover.calls) != 1 || len(res.ItemMoves) != 1 {
		t.Fatalf("a nil recorder: err = %v, calls = %d", err, len(mover.calls))
	}
}

// A merge and its moves that happened are not undone by a failed re-read of
// the pull request: the answer is the pull request as the call knows it, and
// the moves.
func TestPullRequestService_Merge_FailedRereadAnswersWithTheMergeAndItsMoves(t *testing.T) {
	fx, pr, mover := moveFixture(t)
	fx.store.rereadErr = errors.New("database is down")
	var logs strings.Builder
	ctx := zerolog.New(&logs).WithContext(context.Background())

	before := time.Now()
	res, err := fx.svc.Merge(ctx, fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v, want the merge that happened", err)
	}
	if res.Detail != nil && (res.Detail.MergedAt == nil || res.Detail.MergedAt.Before(before.Add(-time.Second)) ||
		res.Detail.MergedAt.After(time.Now().Add(time.Second)) || res.Detail.MergedAt.Location() != time.UTC) {
		t.Errorf("merged_at = %v, want the time of this merge, in UTC", res.Detail.MergedAt)
	}
	if res.Detail == nil || res.Detail.State != model.PullRequestMerged || res.Detail.ID != pr.ID ||
		res.Detail.LandedCommit == nil || *res.Detail.LandedCommit != cmpHead {
		t.Errorf("detail = %+v, want the pull request marked merged at the landed head", res.Detail)
	}
	if !strings.Contains(string(res.Land), `"base":"main"`) {
		t.Errorf("land = %s, want loom's answer", res.Land)
	}
	want := []PullRequestItemMove{{DisplayID: "PROJ-7", Status: "done", Moved: true}}
	if !reflect.DeepEqual(res.ItemMoves, want) || len(mover.calls) != 1 {
		t.Errorf("ItemMoves = %+v (mover calls %d), want %+v", res.ItemMoves, len(mover.calls), want)
	}
	if !strings.Contains(logs.String(), `"level":"warn"`) || !strings.Contains(logs.String(), "database is down") {
		t.Errorf("log = %s, want a warning with the re-read error", logs.String())
	}
}

// When this call did not record the merge, it does not know what the row
// became, so a failed re-read is still its error.
func TestPullRequestService_Merge_FailedRereadAfterAnUnrecordedMergeFails(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	fx.store.mergeRace = true
	fx.store.rereadErr = errors.New("database is down")
	if _, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead); err == nil ||
		!strings.Contains(err.Error(), "database is down") {
		t.Fatalf("Merge err = %v, want the re-read error", err)
	}
}

// An item that can't be read has no workflow to name a target status, so its
// entry's status is "" and its server log entry still names the pull
// request's project.
func TestPullRequestService_Merge_UnreadableItemLogEntryNamesTheProject(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	act := &fakeActivity{}
	fx.svc.log = act
	// The read fails once the land has run, so the merge's own checks pass.
	fx.svc.lander.(*prLander).afterLand = func() { fx.items.getErr = errors.New("items store down") }

	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	want := []PullRequestItemMove{{DisplayID: "PROJ-7", Reason: "failed"}}
	if !reflect.DeepEqual(res.ItemMoves, want) {
		t.Fatalf("ItemMoves = %+v, want %+v", res.ItemMoves, want)
	}
	e := act.only(t, "pull_request.item_move")
	if e.ProjectID == nil || *e.ProjectID != fx.project.ID {
		t.Errorf("entry project = %v, want %s", e.ProjectID, fx.project.ID)
	}
	if e.WorkItemID == nil || *e.WorkItemID != fx.item.ID || e.ErrorKey != "failed" {
		t.Errorf("entry = %+v", e)
	}
}

// The status name an entry carries is the display name of the move's status
// in the item's workflow, and "" when the workflow lacks the status.
func TestPullRequestService_Merge_ItemMoveCarriesTheStatusDisplayName(t *testing.T) {
	fx, pr, _ := moveFixture(t)
	fx.svc.itemWorkflows = &prItemWorkflows{byType: map[string]*model.Workflow{
		"task": {Name: "Task flow", MergedStatus: strPtr("done"), Statuses: []model.WorkflowStatus{
			{Name: "review", DisplayName: "In review"}, {Name: "done", DisplayName: "Shipped"},
		}},
	}}
	res, err := fx.svc.Merge(context.Background(), fx.member, "PROJ", fx.repo.ID, pr.Number, cmpHead)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	want := []PullRequestItemMove{{DisplayID: "PROJ-7", Status: "done", StatusName: "Shipped", Moved: true}}
	if !reflect.DeepEqual(res.ItemMoves, want) {
		t.Errorf("ItemMoves = %+v, want %+v", res.ItemMoves, want)
	}
}
