package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// mergedEvents is the store's merged events.
func mergedEvents(e *prhEnv) []*model.PullRequestEvent {
	var out []*model.PullRequestEvent
	for _, ev := range e.store.events {
		if ev.EventType == model.PullRequestEventMerged {
			out = append(out, ev)
		}
	}
	return out
}

// doRaw posts raw, unparsed, to path as info.
func (e *prhEnv) doRaw(path, raw string, info *model.AuthInfo) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, prhProjectRoute+path, strings.NewReader(raw))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func mergeBody(head string) map[string]any { return map[string]any{"head": head} }

func TestPullRequestHandler_Merge_LandsAndMarksMerged(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	e.loom.landRaw = `{"base":"main","head":"` + prhHead + `","already":false,"notices":[{"text":"landed\nfast-forward","error":false,"at":"2026-12-15T10:00:00Z"}]}`

	w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["state"] != "merged" || data["landed_commit"] != prhHead || data["merged_at"] == nil {
		t.Errorf("data = %v", data)
	}
	var want any
	if err := json.Unmarshal([]byte(e.loom.landRaw), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(data["land"], want) {
		t.Errorf("land = %v, want loom's answer unchanged: %v", data["land"], want)
	}
	if got := e.loom.landHeads; len(got) != 1 || got[0] != prhHead {
		t.Errorf("landHeads = %q", got)
	}
	evs := mergedEvents(e)
	if len(evs) != 1 {
		t.Fatalf("merged events = %d", len(evs))
	}
	if m := evs[0].Metadata; m["commit"] != prhHead || m["base"] != "main" || m["already"] != false {
		t.Errorf("metadata = %v", m)
	}
	if e.session.LandedHead == nil || *e.session.LandedHead != prhHead {
		t.Errorf("the pull request's own session did not record the land: %v", e.session.LandedHead)
	}
}

func TestPullRequestHandler_Merge_Roles(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	body := mergeBody(prhHead)
	for _, tt := range []struct {
		name string
		info *model.AuthInfo
		want int
	}{
		{"viewer", e.user(model.ProjectRoleViewer), http.StatusForbidden},
		{"customer", e.user(model.ProjectRoleCustomer), http.StatusNotFound},
		{"non-member", e.user(""), http.StatusNotFound},
		{"system key", &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyID: uuid.New(), GlobalRole: model.RoleAdmin}, http.StatusForbidden},
	} {
		if w := e.do(http.MethodPost, path+"/merge", body, tt.info); w.Code != tt.want {
			t.Errorf("%s: status %d, want %d: %s", tt.name, w.Code, tt.want, w.Body.String())
		}
	}
	if len(e.loom.landHeads) != 0 {
		t.Fatalf("a refused merge reached loom: %q", e.loom.landHeads)
	}
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	if w := e.do(http.MethodPost, path+"/merge", body, admin); w.Code != http.StatusOK {
		t.Errorf("global admin: status %d, want 200: %s", w.Code, w.Body.String())
	}
}

func TestPullRequestHandler_Merge_BadBody(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)
	for _, raw := range []string{
		"",
		"{}",
		`{"head":"abc"}`,
		`{"head":"` + strings.Repeat("A", 40) + `"}`,
		`{"head":"` + prhHead + `","x":1}`,
		"[]",
		"{",
		`{"head":"` + prhHead + `"}{}`,
	} {
		if w := e.doRaw(path+"/merge", raw, member); w.Code != http.StatusBadRequest {
			t.Errorf("body %q: status %d, want 400: %s", raw, w.Code, w.Body.String())
		}
	}
	if len(e.loom.landHeads) != 0 {
		t.Fatalf("a refused body reached loom: %q", e.loom.landHeads)
	}
}

func TestPullRequestHandler_Merge_Refusals(t *testing.T) {
	now := time.Now().UTC()
	for _, tt := range []struct {
		name    string
		setup   func(e *prhEnv, t *testing.T, path string)
		head    string
		wantKey string
		want    int
		// wantState is the pull request's state after the refusal.
		wantState string
	}{
		{"closed", func(e *prhEnv, t *testing.T, path string) {
			if w := e.do(http.MethodPost, path+"/close", nil, e.user(model.ProjectRoleMember)); w.Code != http.StatusOK {
				t.Fatalf("close: %d %s", w.Code, w.Body.String())
			}
		}, prhHead, "pull_request_closed", 409, model.PullRequestClosed},
		{"no stored head", func(e *prhEnv, _ *testing.T, _ string) { e.store.prs[0].HeadCommit = nil }, prhHead, "pull_request_not_in_mirror", 409, model.PullRequestOpen},
		{"head moved", nil, prhBase, "pull_request_head_moved", 409, model.PullRequestOpen},
		{"session ended", func(e *prhEnv, _ *testing.T, _ string) { e.session.EndedAt = &now }, prhHead, "pull_request_session_ended", 409, model.PullRequestOpen},
		{"row gone", func(e *prhEnv, _ *testing.T, _ string) { delete(e.sessions.rows, e.session.ID) }, prhHead, "pull_request_session_ended", 409, model.PullRequestOpen},
		{"no session", func(e *prhEnv, _ *testing.T, _ string) { e.store.prs[0].SessionID = nil }, prhHead, "pull_request_session_ended", 409, model.PullRequestOpen},
		{"never reached loom", func(e *prhEnv, _ *testing.T, _ string) { e.session.LoomSessionID = nil }, prhHead, "pull_request_session_ended", 409, model.PullRequestOpen},
		{"closing", func(e *prhEnv, _ *testing.T, _ string) { e.session.CloseRequestedAt = &now }, prhHead, "agent_session_closing", 409, model.PullRequestOpen},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newPRHEnv(t)
			path := e.openedPullRequest(t)
			if tt.setup != nil {
				tt.setup(e, t, path)
			}
			w := e.do(http.MethodPost, path+"/merge", mergeBody(tt.head), e.user(model.ProjectRoleMember))
			if w.Code != tt.want || ashErrorKey(t, w) != tt.wantKey {
				t.Fatalf("status %d key %q, want %d %q: %s", w.Code, ashErrorKey(t, w), tt.want, tt.wantKey, w.Body.String())
			}
			if len(e.loom.landHeads) != 0 {
				t.Errorf("a refused merge reached loom: %q", e.loom.landHeads)
			}
			if got := e.store.prs[0].State; got != tt.wantState {
				t.Errorf("state = %q, want %q", got, tt.wantState)
			}
			if got := mergedEvents(e); len(got) != 0 {
				t.Errorf("merged events = %d, want none", len(got))
			}
		})
	}
}

func TestPullRequestHandler_Merge_AlreadyMergedAnswersUnchanged(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)
	if w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), member); w.Code != http.StatusOK {
		t.Fatalf("merge: %d %s", w.Code, w.Body.String())
	}
	w := e.do(http.MethodPost, path+"/merge", mergeBody(prhBase), member)
	if w.Code != http.StatusOK {
		t.Fatalf("second merge: %d %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["land"] != nil || data["state"] != "merged" {
		t.Errorf("data = %v, want state merged and land null", data)
	}
	if len(e.loom.landHeads) != 1 {
		t.Errorf("landHeads = %q, want one land", e.loom.landHeads)
	}
	if got := mergedEvents(e); len(got) != 1 {
		t.Errorf("merged events = %d, want 1", len(got))
	}
}

func TestPullRequestHandler_Merge_LoomErrors(t *testing.T) {
	for _, tt := range []struct {
		name    string
		err     error
		want    int
		wantKey string
		wantMsg string
	}{
		{"behind main", &loom.RejectedError{Status: 409, Message: "land x: the branch is behind main: merge main into the session first"}, 409, "loom_rejected", "the branch is behind main"},
		{"invalid body", &loom.RejectedError{Status: 400, Message: `invalid body: unknown field "head"`}, 400, "loom_rejected", `unknown field`},
		{"unreachable", loom.ErrUnreachable, 503, "agent_land_unconfirmed", ""},
		{"unreadable answer", fmt.Errorf("%w: POST /sessions/42/land", loom.ErrInvalidBody), 503, "agent_land_unconfirmed", ""},
		{"not sent", loom.ErrNotSent, 503, "loom_unreachable", ""},
		{"unauthorized", loom.ErrUnauthorized, 503, "loom_unauthorized", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newPRHEnv(t)
			path := e.openedPullRequest(t)
			e.loom.landErr = tt.err
			w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), e.user(model.ProjectRoleMember))
			if w.Code != tt.want || ashErrorKey(t, w) != tt.wantKey {
				t.Fatalf("status %d key %q, want %d %q: %s", w.Code, ashErrorKey(t, w), tt.want, tt.wantKey, w.Body.String())
			}
			if tt.wantMsg != "" && !strings.Contains(w.Body.String(), tt.wantMsg) {
				t.Errorf("body lacks %q: %s", tt.wantMsg, w.Body.String())
			}
			pr := e.store.prs[0]
			if pr.State != model.PullRequestOpen || pr.LandedCommit != nil {
				t.Errorf("state %q, landed_commit %v: a failed land recorded a merge", pr.State, pr.LandedCommit)
			}
			if got := mergedEvents(e); len(got) != 0 {
				t.Errorf("merged events = %d, want none", len(got))
			}
		})
	}
}

func TestPullRequestHandler_Merge_RetryAfterUnconfirmed(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)
	e.loom.landErr = loom.ErrUnreachable
	w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), member)
	if w.Code != http.StatusServiceUnavailable || ashErrorKey(t, w) != "agent_land_unconfirmed" {
		t.Fatalf("first: status %d key %q: %s", w.Code, ashErrorKey(t, w), w.Body.String())
	}
	if got := mergedEvents(e); len(got) != 0 {
		t.Fatalf("an unconfirmed land recorded %d merged events", len(got))
	}

	// The land had gone through: loom answers the repeat already, with its own head.
	e.loom.landErr = nil
	e.loom.landRaw = `{"base":"main","head":"` + prhBase + `","already":true,"notices":null}`
	w = e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), member)
	if w.Code != http.StatusOK {
		t.Fatalf("retry: status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["landed_commit"] != prhHead {
		t.Errorf("landed_commit = %v, want the sent head %s, not loom's", data["landed_commit"], prhHead)
	}
	evs := mergedEvents(e)
	if len(evs) != 1 || evs[0].Metadata["already"] != true {
		t.Fatalf("merged events = %+v, want one with already true", evs)
	}
	if got := e.loom.landHeads; len(got) != 2 || got[0] != prhHead || got[1] != prhHead {
		t.Errorf("landHeads = %q, want the sent head twice", got)
	}
}

func TestPullRequestHandler_Merge_Loom404LeavesTheSessionLive(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	e.loom.landErr = loom.ErrNotFound
	w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusNotFound || ashErrorKey(t, w) != "agent_land_unavailable" {
		t.Fatalf("status %d key %q: %s", w.Code, ashErrorKey(t, w), w.Body.String())
	}
	if e.session.EndedAt != nil {
		t.Error("a loom 404 on the land ended the session row")
	}
	if e.store.prs[0].State != model.PullRequestOpen {
		t.Errorf("state = %q, want open", e.store.prs[0].State)
	}
}

// mergeItemMoves merges the opened pull request and answers its item_moves.
func mergeItemMoves(t *testing.T, e *prhEnv, path string) []any {
	t.Helper()
	w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	moves, ok := data["item_moves"].([]any)
	if !ok {
		t.Fatalf("item_moves = %v (%T), want an array: %s", data["item_moves"], data["item_moves"], w.Body.String())
	}
	return moves
}

func TestPullRequestHandler_Merge_ItemMoves(t *testing.T) {
	done := "done"
	withMergedStatus := &model.Workflow{Name: "Superpowers", MergedStatus: &done}

	t.Run("moved", func(t *testing.T) {
		e := newPRHEnv(t)
		e.item.Status = "review"
		e.workflow.wf = withMergedStatus
		path := e.openedPullRequest(t)
		moves := mergeItemMoves(t, e, path)
		want := []any{map[string]any{"item": "TEST-7", "status": "done", "moved": true, "reason": "", "warnings": []any{}}}
		if !reflect.DeepEqual(moves, want) {
			t.Errorf("item_moves = %v, want %v", moves, want)
		}
		if !reflect.DeepEqual(e.mover.statuses, []string{"done"}) {
			t.Errorf("mover statuses = %v", e.mover.statuses)
		}
	})

	t.Run("status name", func(t *testing.T) {
		e := newPRHEnv(t)
		e.item.Status = "review"
		e.workflow.wf = &model.Workflow{Name: "Superpowers", MergedStatus: &done, Statuses: []model.WorkflowStatus{
			{Name: "review", DisplayName: "In review"}, {Name: "done", DisplayName: "Shipped"},
		}}
		path := e.openedPullRequest(t)
		moves := mergeItemMoves(t, e, path)
		want := []any{map[string]any{"item": "TEST-7", "status": "done", "status_name": "Shipped", "moved": true, "reason": "", "warnings": []any{}}}
		if !reflect.DeepEqual(moves, want) {
			t.Errorf("item_moves = %v, want %v", moves, want)
		}
	})

	t.Run("nothing to move", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t) // no workflow for the item
		if moves := mergeItemMoves(t, e, path); len(moves) != 0 {
			t.Errorf("item_moves = %v, want []", moves)
		}
		if len(e.mover.statuses) != 0 {
			t.Errorf("mover called: %v", e.mover.statuses)
		}
	})

	t.Run("already merged", func(t *testing.T) {
		e := newPRHEnv(t)
		e.item.Status = "review"
		e.workflow.wf = withMergedStatus
		path := e.openedPullRequest(t)
		mergeItemMoves(t, e, path)
		w := e.do(http.MethodPost, path+"/merge", mergeBody(prhBase), e.user(model.ProjectRoleMember))
		data := decodeMap(t, w)["data"].(map[string]any)
		if moves, ok := data["item_moves"].([]any); !ok || len(moves) != 0 {
			t.Errorf("item_moves = %v, want [] for a pull request merged already", data["item_moves"])
		}
		if len(e.mover.statuses) != 1 {
			t.Errorf("mover statuses = %v, want the first merge's only", e.mover.statuses)
		}
	})

	t.Run("failed move", func(t *testing.T) {
		for name, tt := range map[string]struct {
			err    error
			reason string
		}{
			"keyed":      {model.NewKeyedError(model.ErrConflict, "sub_items_incomplete", "2 sub-items open", nil), "sub_items_incomplete"},
			"transition": {fmt.Errorf("review to done: %w", model.ErrInvalidTransition), "no_transition"},
			"plain":      {fmt.Errorf("database is down"), "failed"},
		} {
			t.Run(name, func(t *testing.T) {
				e := newPRHEnv(t)
				e.item.Status = "review"
				e.workflow.wf = withMergedStatus
				e.mover.err = tt.err
				path := e.openedPullRequest(t)
				moves := mergeItemMoves(t, e, path)
				want := []any{map[string]any{"item": "TEST-7", "status": "done", "moved": false, "reason": tt.reason, "warnings": []any{}}}
				if !reflect.DeepEqual(moves, want) {
					t.Errorf("item_moves = %v, want %v", moves, want)
				}
				if e.store.prs[0].State != model.PullRequestMerged {
					t.Errorf("state = %s, want a merge that stands", e.store.prs[0].State)
				}
			})
		}
	})

	t.Run("warnings", func(t *testing.T) {
		e := newPRHEnv(t)
		e.item.Status = "review"
		e.workflow.wf = withMergedStatus
		e.mover.warns = []model.WorkItemWarning{{Code: "transition_action_not_assignee"}}
		path := e.openedPullRequest(t)
		moves := mergeItemMoves(t, e, path)
		warns := moves[0].(map[string]any)["warnings"].([]any)
		if len(warns) != 1 || warns[0].(map[string]any)["code"] != "transition_action_not_assignee" {
			t.Errorf("warnings = %v", warns)
		}
	})
}
