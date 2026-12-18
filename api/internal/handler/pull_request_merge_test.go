package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs"
	vcsgithub "github.com/aidan-bailey/weaver/internal/vcs/github"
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

// onGitHubPullRequest opens the pull request and stores it as GitHub pull
// request #348 at the same head, as the worker's open step leaves it, and
// returns its path.
func (e *prhEnv) onGitHubPullRequest(t *testing.T) string {
	t.Helper()
	path := e.openedPullRequest(t)
	number, head := 348, prhHead
	e.store.prs[0].GitHubNumber, e.store.prs[0].GitHubHead = &number, &head
	return path
}

func TestPullRequestHandler_Merge_MergesOnGitHub(t *testing.T) {
	e := newPRHEnv(t)
	path := e.onGitHubPullRequest(t)

	w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), e.user(model.ProjectRoleMember))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["state"] != "merged" || data["landed_commit"] != prhMergeCommit || data["merged_at"] == nil {
		t.Errorf("data = %v", data)
	}
	if land, ok := data["land"]; !ok || land != nil {
		t.Errorf("land = %v (present %v), want null", land, ok)
	}
	if _, ok := data["item_moves"].([]any); !ok {
		t.Errorf("item_moves = %v, want an array", data["item_moves"])
	}
	if !reflect.DeepEqual(e.github.merges, []string{"[TEST-7] Merge branch 'weaver/feature'"}) {
		t.Errorf("merges = %q, want one titled for the session item and the branch", e.github.merges)
	}
	evs := mergedEvents(e)
	if len(evs) != 1 {
		t.Fatalf("merged events = %d", len(evs))
	}
	if m := evs[0].Metadata; m["commit"] != prhMergeCommit || m["head"] != prhHead || m["base"] != "main" || m["via"] != "weaver" {
		t.Errorf("metadata = %v", m)
	}
}

func TestPullRequestHandler_Merge_Roles(t *testing.T) {
	e := newPRHEnv(t)
	path := e.onGitHubPullRequest(t)
	body := mergeBody(prhHead)
	memberKey := e.user(model.ProjectRoleMember)
	memberKey.KeyType, memberKey.KeyID = model.KeyTypeUser, uuid.New()
	for _, tt := range []struct {
		name    string
		info    *model.AuthInfo
		want    int
		wantKey string
	}{
		{"viewer", e.user(model.ProjectRoleViewer), http.StatusForbidden, ""},
		{"customer", e.user(model.ProjectRoleCustomer), http.StatusNotFound, ""},
		{"non-member", e.user(""), http.StatusNotFound, ""},
		{"a member's user key", memberKey, http.StatusForbidden, "pull_request_merge_requires_sign_in"},
		{"system key", &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyID: uuid.New(), GlobalRole: model.RoleAdmin}, http.StatusForbidden, "pull_request_merge_requires_sign_in"},
	} {
		w := e.do(http.MethodPost, path+"/merge", body, tt.info)
		if w.Code != tt.want || ashErrorKey(t, w) != tt.wantKey {
			t.Errorf("%s: status %d key %q, want %d %q: %s", tt.name, w.Code, ashErrorKey(t, w), tt.want, tt.wantKey, w.Body.String())
		}
	}
	if e.github.gets != 0 || len(e.github.merges) != 0 {
		t.Fatalf("a refused merge reached GitHub: %d gets, %q", e.github.gets, e.github.merges)
	}
	if w := e.do(http.MethodPost, path+"/merge", body, e.user(model.ProjectRoleMember)); w.Code != http.StatusOK {
		t.Errorf("member's session: status %d, want 200: %s", w.Code, w.Body.String())
	}

	e = newPRHEnv(t)
	path = e.onGitHubPullRequest(t)
	admin := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}
	if w := e.do(http.MethodPost, path+"/merge", body, admin); w.Code != http.StatusOK {
		t.Errorf("global admin: status %d, want 200: %s", w.Code, w.Body.String())
	}
}

func TestPullRequestHandler_Merge_BadBody(t *testing.T) {
	e := newPRHEnv(t)
	path := e.onGitHubPullRequest(t)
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
	if e.github.gets != 0 || len(e.github.merges) != 0 {
		t.Fatalf("a refused body reached GitHub: %d gets, %q", e.github.gets, e.github.merges)
	}
}

func TestPullRequestHandler_Merge_Refusals(t *testing.T) {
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
		{"not on GitHub", func(e *prhEnv, _ *testing.T, _ string) { e.store.prs[0].GitHubNumber = nil }, prhHead, "pull_request_not_on_github", 409, model.PullRequestOpen},
		{"base ahead", func(e *prhEnv, _ *testing.T, _ string) { e.branches.relation = model.SendRelationAhead }, prhHead, "pull_request_base_ahead", 409, model.PullRequestOpen},
		{"closed on GitHub", func(e *prhEnv, _ *testing.T, _ string) { e.github.pull.State = "closed" }, prhHead, "pull_request_closed", 409, model.PullRequestOpen},
		{"GitHub's head moved", func(e *prhEnv, _ *testing.T, _ string) { e.github.pull.HeadSHA = prhBase }, prhHead, "pull_request_head_moved", 409, model.PullRequestOpen},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newPRHEnv(t)
			path := e.onGitHubPullRequest(t)
			if tt.setup != nil {
				tt.setup(e, t, path)
			}
			w := e.do(http.MethodPost, path+"/merge", mergeBody(tt.head), e.user(model.ProjectRoleMember))
			if w.Code != tt.want || ashErrorKey(t, w) != tt.wantKey {
				t.Fatalf("status %d key %q, want %d %q: %s", w.Code, ashErrorKey(t, w), tt.want, tt.wantKey, w.Body.String())
			}
			if len(e.github.merges) != 0 {
				t.Errorf("a refused merge reached GitHub's merge: %q", e.github.merges)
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

func TestPullRequestHandler_Merge_GitHubRefusals(t *testing.T) {
	for _, tt := range []struct {
		name    string
		err     error
		want    int
		wantKey string
		wantMsg string
	}{
		{"not mergeable", &vcsgithub.PullError{Kind: vcs.ErrPullNotMergeable, Message: "Pull Request is not mergeable"}, 409, "pull_request_not_mergeable", "Pull Request is not mergeable"},
		{"unknown outcome", fmt.Errorf("calling github: %w", errors.New("context deadline exceeded")), 503, "pull_request_merge_unconfirmed", ""},
		{"rate limited", vcs.ErrRateLimited, 503, "repo_rate_limited", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newPRHEnv(t)
			path := e.onGitHubPullRequest(t)
			e.github.mergeErr = tt.err
			w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), e.user(model.ProjectRoleMember))
			if w.Code != tt.want || ashErrorKey(t, w) != tt.wantKey {
				t.Fatalf("status %d key %q, want %d %q: %s", w.Code, ashErrorKey(t, w), tt.want, tt.wantKey, w.Body.String())
			}
			if tt.wantMsg != "" && !strings.Contains(w.Body.String(), tt.wantMsg) {
				t.Errorf("body lacks GitHub's message %q: %s", tt.wantMsg, w.Body.String())
			}
			pr := e.store.prs[0]
			if pr.State != model.PullRequestOpen || pr.LandedCommit != nil || len(mergedEvents(e)) != 0 {
				t.Errorf("state %q, landed_commit %v: a refused merge recorded a merge", pr.State, pr.LandedCommit)
			}
			if e.pullSync.n != 1 {
				t.Errorf("pull syncs = %d, want 1", e.pullSync.n)
			}
		})
	}
}

// prhTokens is a credential resolver that fails as the worker's does when
// the repository's credential cannot be had.
type prhTokens struct{ err error }

func (r prhTokens) Resolve(context.Context, *model.SourceRepo) (string, error) { return "", r.err }

// A credential that cannot be resolved (the App installation gone or
// suspended, the App's own credentials refused, a token that no longer
// decrypts) sends nothing to GitHub, so it is a 409 with the credential's key,
// never the unconfirmed 503 that says the outcome is unknown. Merge, Close and
// Update alike.
func TestPullRequestHandler_CredentialFailureIsNotUnconfirmed(t *testing.T) {
	for _, tt := range []struct {
		name, method, route string
		body                any
		err                 error
		wantKey             string
	}{
		{"merge, installation gone", http.MethodPost, "/merge", mergeBody(prhHead), vcs.ErrInstallationGone, model.SourceRepoErrAppUnavailable},
		{"merge, installation suspended", http.MethodPost, "/merge", mergeBody(prhHead), vcs.ErrInstallationSuspended, model.SourceRepoErrAppUnavailable},
		{"merge, App credentials refused", http.MethodPost, "/merge", mergeBody(prhHead), vcs.ErrAppAuth, model.SourceRepoErrAppUnavailable},
		{"merge, token does not decrypt", http.MethodPost, "/merge", mergeBody(prhHead), vcs.ErrAuth, model.SourceRepoErrAuthFailed},
		{"close, installation gone", http.MethodPost, "/close", nil, vcs.ErrInstallationGone, model.SourceRepoErrAppUnavailable},
		{"update, installation gone", http.MethodPatch, "", map[string]any{"title": "New"}, vcs.ErrInstallationGone, model.SourceRepoErrAppUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests++
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer srv.Close()
			credErr := fmt.Errorf("minting installation token: %w", tt.err)
			e := newPRHEnvWith(t, func(d *service.PullRequestDeps) {
				d.GitHub = vcsgithub.NewRepoPulls(vcsgithub.NewPullsClient(srv.URL, srv.Client()), prhTokens{err: credErr})
			})
			path := e.onGitHubPullRequest(t)
			w := e.do(tt.method, path+tt.route, tt.body, e.user(model.ProjectRoleMember))
			if w.Code != http.StatusConflict || ashErrorKey(t, w) != tt.wantKey {
				t.Fatalf("status %d key %q, want 409 %q: %s", w.Code, ashErrorKey(t, w), tt.wantKey, w.Body.String())
			}
			if requests != 0 {
				t.Errorf("GitHub was sent %d requests, want none", requests)
			}
			if pr := e.store.prs[0]; pr.State != model.PullRequestOpen || len(e.store.events) != 0 {
				t.Errorf("state %s, events %d; want nothing changed", pr.State, len(e.store.events))
			}
		})
	}
}

func TestPullRequestHandler_Merge_AlreadyMergedAnswersUnchanged(t *testing.T) {
	e := newPRHEnv(t)
	path := e.onGitHubPullRequest(t)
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
	if len(e.github.merges) != 1 || e.github.gets != 1 {
		t.Errorf("GitHub saw %d gets and merges %q, want one of each", e.github.gets, e.github.merges)
	}
	if got := mergedEvents(e); len(got) != 1 {
		t.Errorf("merged events = %d, want 1", len(got))
	}
}

// A press whose merge went through on GitHub without an answer reaching
// Weaver is safe to repeat: the repeat finds it merged there and records it.
func TestPullRequestHandler_Merge_RetryAfterUnconfirmed(t *testing.T) {
	e := newPRHEnv(t)
	path := e.onGitHubPullRequest(t)
	member := e.user(model.ProjectRoleMember)
	e.github.mergeErr = errors.New("calling github: EOF")
	w := e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), member)
	if w.Code != http.StatusServiceUnavailable || ashErrorKey(t, w) != "pull_request_merge_unconfirmed" {
		t.Fatalf("first: status %d key %q: %s", w.Code, ashErrorKey(t, w), w.Body.String())
	}
	if got := mergedEvents(e); len(got) != 0 {
		t.Fatalf("an unconfirmed merge recorded %d merged events", len(got))
	}

	mergedAt := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	e.github.pull.State, e.github.pull.Merged, e.github.pull.MergeCommitSHA, e.github.pull.MergedAt = "closed", true, prhMergeCommit, &mergedAt
	w = e.do(http.MethodPost, path+"/merge", mergeBody(prhHead), member)
	if w.Code != http.StatusOK {
		t.Fatalf("retry: status %d: %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if data["state"] != "merged" || data["landed_commit"] != prhMergeCommit {
		t.Errorf("data = %v, want merged at GitHub's merge commit", data)
	}
	if got := mergedEvents(e); len(got) != 1 {
		t.Fatalf("merged events = %d, want 1", len(got))
	}
	if len(e.github.merges) != 1 {
		t.Errorf("merges = %q, want only the first press's", e.github.merges)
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
		path := e.onGitHubPullRequest(t)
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
		path := e.onGitHubPullRequest(t)
		moves := mergeItemMoves(t, e, path)
		want := []any{map[string]any{"item": "TEST-7", "status": "done", "status_name": "Shipped", "moved": true, "reason": "", "warnings": []any{}}}
		if !reflect.DeepEqual(moves, want) {
			t.Errorf("item_moves = %v, want %v", moves, want)
		}
	})

	t.Run("nothing to move", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.onGitHubPullRequest(t) // no workflow for the item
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
		path := e.onGitHubPullRequest(t)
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
				path := e.onGitHubPullRequest(t)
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
		path := e.onGitHubPullRequest(t)
		moves := mergeItemMoves(t, e, path)
		warns := moves[0].(map[string]any)["warnings"].([]any)
		if len(warns) != 1 || warns[0].(map[string]any)["code"] != "transition_action_not_assignee" {
			t.Errorf("warnings = %v", warns)
		}
	})
}
