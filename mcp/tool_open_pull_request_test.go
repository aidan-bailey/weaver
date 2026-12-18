package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

const agentPullRequestRoute = "POST /api/v1/user/agent-pull-request"

// worktreeAt makes a git repository with one commit, changes into it for the
// test, and returns its directory and HEAD.
func worktreeAt(t *testing.T) (dir, head string) {
	t.Helper()
	dir = gitRepo(t)
	t.Chdir(dir)
	return dir, strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
}

// agentPullRequestReply is the fake's answer to POST /api/v1/user/agent-pull-request:
// the data of agentPullRequestResponse (api/internal/handler/pull_request.go),
// the pull request detail plus already_open and url.
func agentPullRequestReply(head string, alreadyOpen bool) map[string]any {
	return map[string]any{
		"id":            "0190a000-0000-7000-8000-0000000000a1",
		"repository":    map[string]any{"id": "0190a000-0000-7000-8000-0000000000b1", "name": "weaver", "full_name": nil},
		"number":        4,
		"state":         "open",
		"title":         "T",
		"head_branch":   "agent/x",
		"base_branch":   "main",
		"opened_commit": head,
		"head_commit":   head,
		"description":   "D",
		"items":         []any{},
		"session":       map[string]any{"id": "0190a000-0000-7000-8000-0000000000c1", "title": "S", "status": "running", "ended_at": nil, "head": head},
		"already_open":  alreadyOpen,
		"url":           "https://w.example/d/projects/P/pull-requests/r/4",
	}
}

func replyWith(status int, reply map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		writeAPIData(w, reply, nil)
	}
}

func TestOpenPullRequest_PostsAndNamesIt(t *testing.T) {
	_, head := worktreeAt(t)
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, agentPullRequestReply(head, false)))

	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"Opened pull request #4: T", "https://w.example/d/projects/P/pull-requests/r/4", "It shows " + head[:7]} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q: %s", want, text)
		}
	}
	for _, bad := range []string{"Your branch is at", "uncommitted"} {
		if strings.Contains(text, bad) {
			t.Errorf("result has %q: %s", bad, text)
		}
	}
	calls := api.sent(agentPullRequestRoute)
	if len(calls) != 1 {
		t.Fatalf("made %d requests, want 1: %v", len(calls), api.requests())
	}
	if got := bodyOf(t, calls[0]); len(got) != 2 || got["title"] != "T" || got["description"] != "D" {
		t.Errorf("body = %s, want title T and description D only", calls[0].Body)
	}
}

func TestOpenPullRequest_AlreadyOpenSaysUnchanged(t *testing.T) {
	_, head := worktreeAt(t)
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusOK, agentPullRequestReply(head, true)))

	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "Pull request #4 is already open (left unchanged): T") {
		t.Errorf("result = %s", text)
	}
	if strings.Contains(text, "Opened pull request") {
		t.Errorf("result claims to have opened it: %s", text)
	}
}

func TestOpenPullRequest_HeadBehindSaysSo(t *testing.T) {
	_, head := worktreeAt(t)
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, agentPullRequestReply(strings.Repeat("a", 40), false)))

	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"It shows aaaaaaa", "Your branch is at " + head[:7]} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q: %s", want, text)
		}
	}
}

// An abbreviated hash from the API names the same commit as the full local
// HEAD, so the branch does not read as ahead.
func TestOpenPullRequest_AbbreviatedHeadIsNotBehind(t *testing.T) {
	_, head := worktreeAt(t)
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, agentPullRequestReply(head[:12], false)))

	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "It shows "+head[:7]) || strings.Contains(text, "Your branch is at") {
		t.Errorf("result = %s", text)
	}
}

// The HEAD read and the status read fail apart: with an index git can't
// read, status fails and HEAD is still compared.
func TestOpenPullRequest_AFailedStatusReadKeepsTheHeadComparison(t *testing.T) {
	dir, head := worktreeAt(t)
	writeFile(t, filepath.Join(dir, ".git", "index"), "not an index", 0o644)
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, agentPullRequestReply(strings.Repeat("a", 40), false)))

	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "Your branch is at "+head[:7]) || strings.Contains(text, "uncommitted") {
		t.Errorf("result = %s", text)
	}
}

func TestOpenPullRequest_ShowsTheOpenedCommitWhenThereIsNoHead(t *testing.T) {
	_, head := worktreeAt(t)
	reply := agentPullRequestReply(head, false)
	reply["head_commit"] = nil
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, reply))

	text, _ := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if !strings.Contains(text, "It shows "+head[:7]) {
		t.Errorf("result = %s", text)
	}
}

func TestOpenPullRequest_UncommittedTrackedFilesWarn(t *testing.T) {
	dir, head := worktreeAt(t)
	writeFile(t, filepath.Join(dir, "README"), "changed\n", 0o644)
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, agentPullRequestReply(head, false)))

	text, _ := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	want := "1 file has uncommitted changes, which the pull request doesn't include: commit them."
	if !strings.Contains(text, want) {
		t.Errorf("result lacks %q: %s", want, text)
	}

	writeFile(t, filepath.Join(dir, "SECOND"), "x\n", 0o644)
	git(t, dir, "add", "SECOND")
	text, _ = runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	want = "2 files have uncommitted changes, which the pull request doesn't include: commit them."
	if !strings.Contains(text, want) {
		t.Errorf("result lacks %q: %s", want, text)
	}
}

func TestOpenPullRequest_UntrackedFilesAreNotUncommitted(t *testing.T) {
	dir, head := worktreeAt(t)
	writeFile(t, filepath.Join(dir, "scratch.txt"), "x\n", 0o644)
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, agentPullRequestReply(head, false)))

	text, _ := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if strings.Contains(text, "uncommitted") {
		t.Errorf("result warns about an untracked file: %s", text)
	}
}

func TestOpenPullRequest_OutsideAGitRepositoryPrintsNoLocalLines(t *testing.T) {
	t.Chdir(plainDir(t))
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, agentPullRequestReply(strings.Repeat("a", 40), false)))

	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "Opened pull request #4: T") || strings.Contains(text, "Your branch is at") || strings.Contains(text, "uncommitted") {
		t.Errorf("result = %s", text)
	}
}

func TestOpenPullRequest_PassesTheAPIError(t *testing.T) {
	worktreeAt(t)
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
			"code": "conflict", "error_key": "pull_request_already_on_base", "message": "the branch has nothing the base lacks",
		}})
	})
	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if !isErr || !strings.Contains(text, "pull_request_already_on_base") || !strings.Contains(text, "HTTP 409") {
		t.Errorf("want the API's error with its key, got %v: %s", isErr, text)
	}
}

func TestOpenPullRequest_RefusesUnknownKeysAndBlankTitle(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"unknown key", map[string]any{"title": "T", "item": "X"}, `"item"`},
		{"blank title", map[string]any{"title": "  "}, "title"},
		{"missing title", map[string]any{"description": "D"}, "title"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			worktreeAt(t)
			api := newFakeAPI(t)
			text, isErr := runTool(t, handleOpenPullRequest, tc.args)
			if !isErr || !strings.Contains(text, tc.want) {
				t.Errorf("want an error naming %s, got %v: %.200s", tc.want, isErr, text)
			}
			if n := len(api.requests()); n != 0 {
				t.Errorf("made %d requests, want none", n)
			}
		})
	}
}

func TestOpenPullRequest_NamesTheGitHubPullRequest(t *testing.T) {
	_, head := worktreeAt(t)
	reply := agentPullRequestReply(head, false)
	reply["github_url"] = "https://github.com/acme/api/pull/348"
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, reply))

	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "\nOn GitHub: https://github.com/acme/api/pull/348") {
		t.Errorf("result lacks the GitHub line: %s", text)
	}
	if strings.Contains(text, "don't use gh") {
		t.Errorf("result says Weaver will open it, but GitHub has it: %s", text)
	}
}

func TestOpenPullRequest_SaysWeaverOpensTheGitHubOne(t *testing.T) {
	_, head := worktreeAt(t)
	reply := agentPullRequestReply(head, false)
	reply["github_url"] = nil
	api := newFakeAPI(t)
	api.on(agentPullRequestRoute, replyWith(http.StatusCreated, reply))

	text, isErr := runTool(t, handleOpenPullRequest, map[string]any{"title": "T", "description": "D"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "Weaver sends the branch to GitHub and opens the pull request there; don't use gh.") {
		t.Errorf("result lacks the sentence: %s", text)
	}
	if strings.Contains(text, "On GitHub:") {
		t.Errorf("result names a GitHub link there is none of: %s", text)
	}
}
