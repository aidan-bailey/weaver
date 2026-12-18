package handler

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// githubBlock reads the response's data.github, which is nil when it is null.
func githubBlock(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	v, ok := data["github"]
	if !ok {
		t.Fatalf("response lacks the github key: %v", data)
	}
	if v == nil {
		return nil
	}
	return v.(map[string]any)
}

// getData reads the env's pull request at path as info.
func (e *prhEnv) getData(t *testing.T, path string, info *model.AuthInfo) map[string]any {
	t.Helper()
	w := e.do(http.MethodGet, path, nil, info)
	if w.Code != http.StatusOK {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	return decodeMap(t, w)["data"].(map[string]any)
}

func TestPullRequestHandler_Get_GitHubBlock(t *testing.T) {
	t.Run("null for a repository that is not GitHub's", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		e.store.prs[0].RepositoryProvider = model.SourceRepoProviderGeneric
		if g := githubBlock(t, e.getData(t, path, e.user(model.ProjectRoleViewer))); g != nil {
			t.Errorf("github = %v, want null", g)
		}
	})

	t.Run("null when the service has no mirror", func(t *testing.T) {
		e := newPRHEnvWith(t, func(d *service.PullRequestDeps) { d.GitHub = nil })
		path := e.openedPullRequest(t)
		if g := githubBlock(t, e.getData(t, path, e.user(model.ProjectRoleViewer))); g != nil {
			t.Errorf("github = %v, want null", g)
		}
	})

	t.Run("an object with no number or link before GitHub's pull request exists", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		g := githubBlock(t, e.getData(t, path, e.user(model.ProjectRoleViewer)))
		if g == nil {
			t.Fatal("github is null for a GitHub repository")
		}
		for _, k := range []string{"number", "url", "head", "mergeable", "mergeable_state", "error", "detail", "synced_at"} {
			v, ok := g[k]
			if !ok {
				t.Errorf("github lacks %q: %v", k, g)
			} else if v != nil {
				t.Errorf("github.%s = %v, want null", k, v)
			}
		}
	})

	t.Run("the stored GitHub state once it is there", func(t *testing.T) {
		e := newPRHEnv(t)
		path := e.openedPullRequest(t)
		number, url, head := 348, "https://github.com/acme/api/pull/348", prhHead
		mergeable, state := false, "dirty"
		synced := time.Date(2026, 12, 18, 12, 0, 0, 0, time.FixedZone("x", 7200))
		pr := e.store.prs[0]
		pr.GitHubNumber, pr.GitHubURL, pr.GitHubHead = &number, &url, &head
		pr.GitHubMergeable, pr.GitHubMergeableState, pr.GitHubSyncedAt = &mergeable, &state, &synced

		g := githubBlock(t, e.getData(t, path, e.user(model.ProjectRoleViewer)))
		if g["number"] != float64(348) || g["url"] != url || g["head"] != prhHead {
			t.Errorf("number/url/head = %v / %v / %v", g["number"], g["url"], g["head"])
		}
		if g["mergeable"] != false || g["mergeable_state"] != "dirty" {
			t.Errorf("mergeable/state = %v / %v", g["mergeable"], g["mergeable_state"])
		}
		if g["synced_at"] != "2026-12-18T10:00:00Z" {
			t.Errorf("synced_at = %v, want the UTC time", g["synced_at"])
		}
		if g["error"] != nil {
			t.Errorf("error = %v, want null", g["error"])
		}
	})

	t.Run("a list row carries the block, and null for a non-GitHub repository", func(t *testing.T) {
		e := newPRHEnv(t)
		number := 12
		e.store.listOut = []model.PullRequest{
			{ID: uuid.New(), RepositoryID: e.repo.ID, RepositoryName: "api", Number: 1, State: "open", Title: "On GitHub",
				RepositoryProvider: model.SourceRepoProviderGitHub, GitHubNumber: &number, CreatedAt: time.Now(), UpdatedAt: time.Now()},
			{ID: uuid.New(), RepositoryID: e.repo.ID, RepositoryName: "api", Number: 2, State: "open", Title: "Elsewhere",
				RepositoryProvider: model.SourceRepoProviderGeneric, GitHubNumber: &number, CreatedAt: time.Now(), UpdatedAt: time.Now()},
		}
		w := e.do(http.MethodGet, "/pull-requests", nil, e.user(model.ProjectRoleViewer))
		if w.Code != http.StatusOK {
			t.Fatalf("list: %d %s", w.Code, w.Body.String())
		}
		rows := decodeMap(t, w)["data"].([]any)
		first := githubBlock(t, rows[0].(map[string]any))
		if first == nil || first["number"] != float64(12) {
			t.Errorf("first row github = %v, want number 12", first)
		}
		if second := githubBlock(t, rows[1].(map[string]any)); second != nil {
			t.Errorf("second row github = %v, want null", second)
		}
	})
}

func TestPullRequestHandler_Get_DetailOnlyForWriters(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	key, detail := "pull_request_github_refused", "Validation Failed: head sha can't be blank"
	e.store.prs[0].GitHubErrorKey, e.store.prs[0].GitHubErrorDetail = &key, detail

	for _, role := range []string{model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember} {
		g := githubBlock(t, e.getData(t, path, e.user(role)))
		if g["error"] != key || g["detail"] != detail {
			t.Errorf("%s: error/detail = %v / %v, want %q / %q", role, g["error"], g["detail"], key, detail)
		}
	}

	admin := &model.AuthInfo{UserID: uuid.New(), Email: "a@test.com", GlobalRole: model.RoleAdmin}
	if g := githubBlock(t, e.getData(t, path, admin)); g["detail"] != detail {
		t.Errorf("system admin: detail = %v, want %q", g["detail"], detail)
	}

	g := githubBlock(t, e.getData(t, path, e.user(model.ProjectRoleViewer)))
	if g["error"] != key {
		t.Errorf("viewer: error = %v, want %q", g["error"], key)
	}
	if d, ok := g["detail"]; !ok || d != nil {
		t.Errorf("viewer: detail = %v (present %v), want null", d, ok)
	}

	// No stored detail is null for a writer too, not an empty string.
	e.store.prs[0].GitHubErrorDetail = ""
	if g := githubBlock(t, e.getData(t, path, e.user(model.ProjectRoleMember))); g["detail"] != nil {
		t.Errorf("no detail stored: detail = %v, want null", g["detail"])
	}

	// A list row never carries the detail, whoever asks.
	e.store.listOut = []model.PullRequest{{
		ID: uuid.New(), RepositoryID: e.repo.ID, RepositoryName: "api", Number: 1, State: "open", Title: "Row",
		RepositoryProvider: model.SourceRepoProviderGitHub, GitHubErrorKey: &key, GitHubErrorDetail: detail,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}}
	w := e.do(http.MethodGet, "/pull-requests", nil, e.user(model.ProjectRoleOwner))
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	row := githubBlock(t, decodeMap(t, w)["data"].([]any)[0].(map[string]any))
	if row["error"] != key {
		t.Errorf("row error = %v, want %q", row["error"], key)
	}
	if d, ok := row["detail"]; !ok || d != nil {
		t.Errorf("row detail = %v (present %v), want null", d, ok)
	}
}

func TestPullRequestHandler_WriteAnswers_CarryDetailToTheWriter(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	key, detail := "pull_request_github_refused", "GitHub's words"
	e.store.prs[0].GitHubErrorKey, e.store.prs[0].GitHubErrorDetail = &key, detail

	w := e.do(http.MethodPatch, path, map[string]any{"title": "Renamed"}, e.user(model.ProjectRoleMember))
	if w.Code != http.StatusOK {
		t.Fatalf("update: %d %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if g := githubBlock(t, data); g["detail"] != detail {
		t.Errorf("update answer: detail = %v, want %q", g["detail"], detail)
	}
	if _, ok := data["may_write"]; ok {
		t.Error("the response serializes may_write")
	}
}

func TestPullRequestHandler_RetryGitHub(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	key, detail, head := "pull_request_github_forbidden", "needs Pull requests: write", prhHead
	pr := e.store.prs[0]
	pr.GitHubErrorKey, pr.GitHubErrorDetail, pr.GitHubErrorHead = &key, detail, &head
	pr.GitHubAttempts = 3

	// A viewer may not write.
	if w := e.do(http.MethodPost, path+"/github/retry", nil, e.user(model.ProjectRoleViewer)); w.Code != http.StatusForbidden {
		t.Fatalf("viewer: %d %s, want 403", w.Code, w.Body.String())
	}
	if pr.GitHubErrorKey == nil || e.pullSync.n != 0 || len(e.branches.sends) != 0 {
		t.Fatalf("a refused retry changed the error (%v), asked for a sync (%d) or a send (%v)",
			pr.GitHubErrorKey, e.pullSync.n, e.branches.sends)
	}

	w := e.do(http.MethodPost, path+"/github/retry", nil, e.user(model.ProjectRoleMember))
	if w.Code != http.StatusAccepted {
		t.Fatalf("member: %d %s, want 202", w.Code, w.Body.String())
	}
	if pr.GitHubErrorKey != nil || pr.GitHubErrorDetail != "" || pr.GitHubAttempts != 0 {
		t.Errorf("error not cleared: key %v detail %q attempts %d", pr.GitHubErrorKey, pr.GitHubErrorDetail, pr.GitHubAttempts)
	}
	if e.pullSync.n != 1 {
		t.Errorf("pull syncs requested = %d, want 1", e.pullSync.n)
	}
	if len(e.branches.sends) != 1 || e.branches.sends[0] != pr.ID {
		t.Errorf("sends requested = %v, want one for the pull request", e.branches.sends)
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	g := githubBlock(t, data)
	if data["number"] != float64(1) || g == nil || g["error"] != nil || g["detail"] != nil {
		t.Errorf("answer = number %v github %v, want the pull request with the error cleared", data["number"], g)
	}

	// Pressing it with nothing stored still asks for a sync.
	if w := e.do(http.MethodPost, path+"/github/retry", nil, e.user(model.ProjectRoleMember)); w.Code != http.StatusAccepted {
		t.Fatalf("repeat: %d %s, want 202", w.Code, w.Body.String())
	}
	if e.pullSync.n != 2 {
		t.Errorf("pull syncs requested = %d, want 2", e.pullSync.n)
	}

	// A merged pull request answers 202 too.
	if !mustSetMerged(t, e) {
		t.Fatal("could not merge the row")
	}
	if w := e.do(http.MethodPost, path+"/github/retry", nil, e.user(model.ProjectRoleMember)); w.Code != http.StatusAccepted {
		t.Errorf("merged: %d %s, want 202", w.Code, w.Body.String())
	}
	if len(e.branches.sends) != 2 {
		t.Errorf("sends requested = %d, want 2: none for the merged pull request", len(e.branches.sends))
	}
}

func mustSetMerged(t *testing.T, e *prhEnv) bool {
	t.Helper()
	ok, err := e.store.SetMerged(t.Context(), e.store.prs[0].ID, prhMergeCommit, time.Time{}, &model.PullRequestEvent{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestPullRequestHandler_RetryGitHub_Refusals(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	member := e.user(model.ProjectRoleMember)

	for _, tc := range []struct {
		name, path string
		info       *model.AuthInfo
		want       int
	}{
		{"unknown pull request", "/pull-requests/" + e.repo.ID.String() + "/99/github/retry", member, http.StatusNotFound},
		{"unknown repository", "/pull-requests/" + uuid.NewString() + "/1/github/retry", member, http.StatusNotFound},
		{"bad repository id", "/pull-requests/nope/1/github/retry", member, http.StatusBadRequest},
		{"a stranger", path + "/github/retry", e.user(""), http.StatusNotFound},
		{"no login", path + "/github/retry", nil, http.StatusUnauthorized},
		{"a system key", path + "/github/retry", &model.AuthInfo{KeyType: model.KeyTypeSystem}, http.StatusForbidden},
	} {
		if w := e.do(http.MethodPost, tc.path, nil, tc.info); w.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body.String(), tc.want)
		}
	}
	if e.pullSync.n != 0 {
		t.Errorf("a refused retry asked for %d syncs", e.pullSync.n)
	}
}

func TestPullRequestHandler_RetryGitHub_WithoutASyncStillClears(t *testing.T) {
	e := newPRHEnvWith(t, func(d *service.PullRequestDeps) { d.PullSync = nil })
	path := e.openedPullRequest(t)
	key := "pull_request_github_forbidden"
	e.store.prs[0].GitHubErrorKey = &key
	if w := e.do(http.MethodPost, path+"/github/retry", nil, e.user(model.ProjectRoleMember)); w.Code != http.StatusAccepted {
		t.Fatalf("%d %s, want 202", w.Code, w.Body.String())
	}
	if e.store.prs[0].GitHubErrorKey != nil {
		t.Error("the error was not cleared")
	}
}

// A Reopen in Weaver forgets a stored reopen block (GitHub refused to reopen
// its pull request), which would show a failure on the reopened pull request;
// any other stored error stays.
func TestPullRequestHandler_Reopen_ClearsAReopenBlock(t *testing.T) {
	for _, tc := range []struct {
		key   string
		clear bool
	}{
		{"pull_request_reopen_blocked", true},
		{"pull_request_github_forbidden", false},
	} {
		t.Run(tc.key, func(t *testing.T) {
			e := newPRHEnv(t)
			path := e.openedPullRequest(t)
			member := e.user(model.ProjectRoleMember)
			if w := e.do(http.MethodPost, path+"/close", nil, member); w.Code != http.StatusOK {
				t.Fatalf("close: %d %s", w.Code, w.Body.String())
			}
			key := tc.key
			e.store.prs[0].GitHubErrorKey = &key

			w := e.do(http.MethodPost, path+"/reopen", nil, member)
			if w.Code != http.StatusOK {
				t.Fatalf("reopen: %d %s", w.Code, w.Body.String())
			}
			data := decodeMap(t, w)["data"].(map[string]any)
			g := githubBlock(t, data)
			if data["state"] != "open" || g == nil {
				t.Fatalf("state = %v, github = %v; want open with a github block", data["state"], g)
			}
			if tc.clear && g["error"] != nil {
				t.Errorf("github.error = %v, want null after the reopen", g["error"])
			}
			if !tc.clear && g["error"] != tc.key {
				t.Errorf("github.error = %v, want %s kept", g["error"], tc.key)
			}
		})
	}
}

func TestPullRequestHandler_OpenForAgentSession_GitHubURL(t *testing.T) {
	e := newPRHEnv(t)
	key := e.agentKey()

	w := e.doAgent(`{"title":"T","description":"D"}`, key)
	if w.Code != http.StatusCreated {
		t.Fatalf("first: %d %s", w.Code, w.Body.String())
	}
	data := decodeMap(t, w)["data"].(map[string]any)
	if v, ok := data["github_url"]; !ok || v != nil {
		t.Errorf("new: github_url = %v (present %v), want null", v, ok)
	}

	url := "https://github.com/acme/api/pull/348"
	e.store.prs[0].GitHubURL = &url
	w = e.doAgent(`{"title":"again"}`, key)
	if w.Code != http.StatusOK {
		t.Fatalf("second: %d %s", w.Code, w.Body.String())
	}
	data = decodeMap(t, w)["data"].(map[string]any)
	if data["github_url"] != url || data["already_open"] != true {
		t.Errorf("already open: github_url/already_open = %v / %v, want %q / true", data["github_url"], data["already_open"], url)
	}
}
