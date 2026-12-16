package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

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
