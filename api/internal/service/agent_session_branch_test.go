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
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
	"github.com/aidan-bailey/weaver/internal/weburl"
)

// seedBranched records an ended session of the env's item, started ago before
// now, that pushed branch in the repository repoID.
func (e *asEnv) seedBranched(repoID uuid.UUID, branch string, ago time.Duration) *model.LoomSession {
	created := e.now.Add(-ago)
	ended := created.Add(time.Minute)
	r := &model.LoomSession{ID: uuid.New(), WorkItemID: e.item.ID, SourceRepositoryID: &repoID, Branch: &branch,
		LoomWorkspace: "weaver", Status: "ended", CreatedAt: created, EndedAt: &ended}
	e.sessions.rows[r.ID] = r
	return r
}

// seedPull adds a pull request in the env's repository from branch, in state,
// opened ago before now by session.
func (e *asEnv) seedPull(branch, state string, number int, session uuid.UUID, ago time.Duration) model.PullRequest {
	pr := model.PullRequest{ID: uuid.New(), RepositoryID: e.repo.ID, RepositoryName: e.repo.Name, Number: number,
		ProjectID: e.project.ID, SessionID: &session, HeadBranch: branch, BaseBranch: "main", State: state,
		CreatedAt: e.now.Add(-ago)}
	e.pulls.byBranch = append(e.pulls.byBranch, pr) // seed newest first
	return pr
}

// startContinuing starts a continuing session of the env's item.
func (e *asEnv) startContinuing(t *testing.T) (*model.LoomSession, error) {
	t.Helper()
	return e.svc.Start(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{ContinueBranch: true})
}

// mustStartContinuing is startContinuing for a start that must succeed; it
// returns the row and the create loom got.
func (e *asEnv) mustStartContinuing(t *testing.T) (*model.LoomSession, loom.CreateRequest) {
	t.Helper()
	row, err := e.startContinuing(t)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if len(e.loom.created) != 1 {
		t.Fatalf("loom got %d creates, want 1", len(e.loom.created))
	}
	return row, e.loom.created[0]
}

func TestStart_ContinueBranchSendsNewestSameRepoBranch(t *testing.T) {
	e := newASEnv(t)
	e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	e.seedBranched(uuid.New(), "agent/2", time.Hour) // newer, but another repository
	_, req := e.mustStartContinuing(t)
	if req.Branch != "agent/1" {
		t.Fatalf("branch %q, want agent/1", req.Branch)
	}
	if !strings.Contains(req.Prompt, "## Your branch") || !strings.Contains(req.Prompt, "agent/1") {
		t.Fatalf("the prompt should name the continued branch:\n%s", req.Prompt)
	}
	if strings.Contains(req.Prompt, "agent/2") {
		t.Fatalf("the prompt names the other repository's branch:\n%s", req.Prompt)
	}
	if got := e.branches.resolved; len(got) != 1 || got[0] != "agent/1" {
		t.Fatalf("mirror resolved %v, want [agent/1]", got)
	}
}

func TestStart_ContinueBranchCutsNewBranch(t *testing.T) {
	cases := []struct {
		name string
		seed func(e *asEnv)
		// mirrorAsked says the start resolved the branch in the mirror: only
		// a case the sessions and pull requests don't settle gets that far.
		mirrorAsked bool
	}{
		{"no session", func(*asEnv) {}, false},
		{"merged pull request", func(e *asEnv) {
			s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			e.seedPull("agent/1", model.PullRequestOpen, 4, s1.ID, time.Hour)
			e.seedPull("agent/1", model.PullRequestMerged, 3, s1.ID, 2*time.Hour)
		}, false},
		{"closed and none open", func(e *asEnv) {
			s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			e.seedPull("agent/1", model.PullRequestClosed, 3, s1.ID, time.Hour)
		}, false},
		{"mirror lacks the branch", func(e *asEnv) {
			e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			e.branches.resolveErr = fmt.Errorf("x: %w", gitmirror.ErrRefNotFound)
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newASEnv(t)
			tc.seed(e)
			_, req := e.mustStartContinuing(t)
			if req.Branch != "" {
				t.Fatalf("branch %q, want a new one", req.Branch)
			}
			if strings.Contains(req.Prompt, "## Your branch") {
				t.Fatalf("a new branch has no branch section:\n%s", req.Prompt)
			}
			if e.pulls.moveCalls != 0 {
				t.Fatalf("%d MoveToSession calls, want none", e.pulls.moveCalls)
			}
			if asked := len(e.branches.resolved) > 0; asked != tc.mirrorAsked {
				t.Fatalf("mirror asked for %q, want asked = %v", e.branches.resolved, tc.mirrorAsked)
			}
		})
	}
}

func TestStart_ContinueBranchMirrorOffSendsBranch(t *testing.T) {
	t.Run("mirroring off", func(t *testing.T) {
		e := newASEnv(t)
		e.branches = nil
		e.svc = NewAgentSessionService(e.deps(e.loom))
		e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
		if _, req := e.mustStartContinuing(t); req.Branch != "agent/1" {
			t.Fatalf("branch %q, want agent/1", req.Branch)
		}
	})
	t.Run("repository not mirrored", func(t *testing.T) {
		e := newASEnv(t)
		e.branches.exists = false
		e.branches.resolveErr = gitmirror.ErrRefNotFound // never asked
		e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
		if _, req := e.mustStartContinuing(t); req.Branch != "agent/1" {
			t.Fatalf("branch %q, want agent/1", req.Branch)
		}
		if len(e.branches.resolved) != 0 {
			t.Fatalf("resolved %v in a repository with no mirror", e.branches.resolved)
		}
	})
}

// An open pull request outranks the mirror: a branch the mirror never fetched
// is still sent and its pull request moves, rather than a new branch leaving
// that pull request open beside the new session's.
func TestStart_ContinueBranchOpenPullRequestOutranksTheMirror(t *testing.T) {
	e := newASEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	pr := e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
	e.branches.resolveErr = fmt.Errorf("x: %w", gitmirror.ErrRefNotFound)
	row, req := e.mustStartContinuing(t)
	if req.Branch != "agent/1" {
		t.Fatalf("branch %q, want agent/1: the open pull request's branch goes to loom unchecked", req.Branch)
	}
	if len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != row.ID {
		t.Fatalf("moves %v, want %s → %s", e.pulls.moves, pr.ID, row.ID)
	}
}

func TestStart_ContinueBranchMirrorBusySendsBranch(t *testing.T) {
	e := newASEnv(t)
	e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	e.branches.resolveErr = fmt.Errorf("resolving: %w", gitmirror.ErrBusy)
	if _, req := e.mustStartContinuing(t); req.Branch != "agent/1" {
		t.Fatalf("branch %q, want agent/1: a busy mirror says nothing about the branch", req.Branch)
	}
}

func TestStart_ContinueBranchRefusedFailsWithoutFallback(t *testing.T) {
	for _, status := range []int{409, 400} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			e := newASEnv(t)
			s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
			e.loom.createErr = &loom.RejectedError{Status: status, Message: "branch agent/1 is checked out elsewhere"}
			row, err := e.startContinuing(t)
			if asKey(err) != "loom_rejected" || row != nil {
				t.Fatalf("got %v, %v; want loom_rejected", row, err)
			}
			if len(e.loom.created) != 1 || e.loom.created[0].Branch != "agent/1" {
				t.Fatalf("loom got %+v; want one create, with the branch, and no fallback", e.loom.created)
			}
			if len(e.sessions.rows) != 1 || e.sessions.rows[s1.ID] == nil {
				t.Fatalf("rows %v; the refused start must leave none", e.sessions.rows)
			}
			if e.pulls.moveCalls != 0 {
				t.Fatalf("%d MoveToSession calls; a refused start moves nothing", e.pulls.moveCalls)
			}
		})
	}
}

func TestStart_ContinueBranchMovesOpenPullRequest(t *testing.T) {
	e := newASEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	pr := e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
	row, req := e.mustStartContinuing(t)
	if req.Branch != "agent/1" {
		t.Fatalf("branch %q, want agent/1", req.Branch)
	}
	if len(e.pulls.moves) != 1 || e.pulls.moves[pr.ID] != row.ID {
		t.Fatalf("moves %v, want %s → %s", e.pulls.moves, pr.ID, row.ID)
	}
	url := weburl.PullRequest("http://weaver.test", "acme", "PROJ", e.repo.ID, 3)
	for _, want := range []string{"weaver!3", url} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("the prompt should contain %q:\n%s", want, req.Prompt)
		}
	}
}

func TestStart_ContinueBranchMovesNewestOfTwoOpen(t *testing.T) {
	e := newASEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	newest := e.seedPull("agent/1", model.PullRequestOpen, 5, s1.ID, time.Hour)
	e.seedPull("agent/1", model.PullRequestOpen, 3, uuid.New(), 2*time.Hour)
	row, req := e.mustStartContinuing(t)
	if len(e.pulls.moves) != 1 || e.pulls.moves[newest.ID] != row.ID {
		t.Fatalf("moves %v, want only the newest (%s)", e.pulls.moves, newest.ID)
	}
	if !strings.Contains(req.Prompt, "weaver!5") || strings.Contains(req.Prompt, "weaver!3") {
		t.Fatalf("the prompt should name the newest pull request only:\n%s", req.Prompt)
	}
}

func TestStart_ContinueBranchMoveRaceKeepsStart(t *testing.T) {
	for _, moveErr := range []error{model.ErrNotFound, model.ErrAlreadyExists} {
		t.Run(moveErr.Error(), func(t *testing.T) {
			e := newASEnv(t)
			s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
			e.pulls.moveErr = moveErr
			row, _ := e.mustStartContinuing(t)
			if row == nil || row.LoomSessionID == nil || e.sessions.rows[row.ID] == nil {
				t.Fatalf("row %+v; a failed move must keep the started session", row)
			}
			if e.pulls.moveCalls != 1 {
				t.Fatalf("%d MoveToSession calls, want 1", e.pulls.moveCalls)
			}
		})
	}
}

func TestStart_ContinueBranchListErrorFailsTheStart(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]func(e *asEnv){
		"sessions":      func(e *asEnv) { e.sessions.branchedErr = boom },
		"pull requests": func(e *asEnv) { e.pulls.listErr = boom },
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			e := newASEnv(t)
			e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
			fail(e)
			if _, err := e.startContinuing(t); !errors.Is(err, boom) {
				t.Fatalf("got %v, want boom", err)
			}
			if len(e.loom.created) != 0 || len(e.sessions.rows) != 1 || e.sessions.createCalls != 0 {
				t.Fatalf("the start recorded or sent something: %d creates, %d rows", len(e.loom.created), len(e.sessions.rows))
			}
		})
	}
}

func TestStart_WithoutContinueBranchSendsNoBranch(t *testing.T) {
	e := newASEnv(t)
	s1 := e.seedBranched(e.repo.ID, "agent/1", 2*time.Hour)
	e.seedPull("agent/1", model.PullRequestOpen, 3, s1.ID, time.Hour)
	if _, err := e.svc.Start(context.Background(), e.starter(model.ProjectRoleMember), "PROJ", 23, StartAgentInput{}); err != nil {
		t.Fatal(err)
	}
	if req := e.loom.created[0]; req.Branch != "" || strings.Contains(req.Prompt, "## Your branch") {
		t.Fatalf("branch %q; a start without the switch cuts a new branch", req.Branch)
	}
	if e.pulls.moveCalls != 0 {
		t.Fatalf("%d MoveToSession calls, want none", e.pulls.moveCalls)
	}
}

func TestTakePullRequest_NothingToTake(t *testing.T) {
	e := newASEnv(t)
	row := &model.LoomSession{ID: uuid.New()}
	ctx := context.Background()
	e.svc.takePullRequest(ctx, row, nil)
	e.svc.takePullRequest(ctx, row, &continuedBranch{Branch: "agent/1"})
	if e.pulls.moveCalls != 0 {
		t.Fatalf("%d MoveToSession calls, want none", e.pulls.moveCalls)
	}
	e.svc.pullRequests = nil // a service built without PullRequests
	e.svc.takePullRequest(ctx, row, &continuedBranch{Branch: "agent/1", PullRequest: &model.PullRequest{ID: uuid.New()}})
	if e.pulls.moveCalls != 0 {
		t.Fatalf("%d MoveToSession calls without pull requests, want none", e.pulls.moveCalls)
	}
}
