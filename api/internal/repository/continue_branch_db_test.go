package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them. They run the
// continue-branch switch through its check constraint and both stores, and the
// branch's pull request lookup and move, which only the real tables decide.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDB_ContinueBranch_OnlyStartSession(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	var transitionID uuid.UUID
	if err := db.QueryRow(`WITH w AS (INSERT INTO workflows (name) VALUES ('wf') RETURNING id)
		INSERT INTO workflow_transitions (workflow_id, from_status, to_status)
		SELECT id, 'open', 'done' FROM w RETURNING id`).Scan(&transitionID); err != nil {
		t.Fatalf("seeding a transition: %v", err)
	}
	skill, prompt := "implement", "go"
	actions := NewTransitionActionRepository(db)

	// A start_session action round-trips the switch and its skill through create, read and update.
	start := &model.TransitionAction{
		ID: uuid.New(), TransitionID: transitionID, ActionType: "start_session", Prompt: &prompt, SkillName: &skill,
		ContextFields: []string{}, SessionPolicy: "new", ContinueBranch: true, Enabled: true,
	}
	if err := actions.Create(ctx, start); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := actions.GetByID(ctx, transitionID, start.ID)
	if err != nil || !got.ContinueBranch || got.SkillName == nil || *got.SkillName != "implement" {
		t.Fatalf("GetByID = %+v, %v; want ContinueBranch true and skill implement", got, err)
	}
	other := "review"
	start.SkillName = &other
	if err := actions.Update(ctx, start); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got, err = actions.GetByID(ctx, transitionID, start.ID); err != nil || !got.ContinueBranch || got.SkillName == nil || *got.SkillName != "review" {
		t.Fatalf("GetByID after Update = %+v, %v; want ContinueBranch true and skill review", got, err)
	}
	start.ContinueBranch = false
	if err := actions.Update(ctx, start); err != nil {
		t.Fatalf("Update to false: %v", err)
	}
	if got, err = actions.GetByID(ctx, transitionID, start.ID); err != nil || got.ContinueBranch {
		t.Fatalf("GetByID after Update to false = %+v, %v; want ContinueBranch false", got, err)
	}

	// Any other type with the switch on fails the check.
	_, err = db.Exec(`INSERT INTO workflow_transition_actions (transition_id, action_type, prompt, session_policy, continue_branch)
		VALUES ($1, 'prompt_session', 'go', 'reuse', true)`, transitionID)
	var pqErr *pq.Error
	if !errors.As(err, &pqErr) || pqErr.Code != "23514" {
		t.Errorf("a prompt_session action with continue_branch = %v, want a check violation", err)
	}
}

// The continue-branch switch survives the upsert, a replace and both reads.
func TestDB_AgentQueuedStart_KeepsContinueBranch(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)

	on := newQueuedStart(w, w.I1, s, "on")
	on.ContinueBranch = true
	if err := r.Upsert(ctx, on); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil || !got.ContinueBranch {
		t.Fatalf("GetForItem = %+v, %v; want ContinueBranch", got, err)
	}
	due, err := r.ListDue(ctx, time.Now(), time.Now().Add(time.Hour), 10)
	if err != nil || len(due) != 1 || !due[0].ContinueBranch {
		t.Fatalf("ListDue = %+v, %v; want one row with ContinueBranch", due, err)
	}

	if err := r.Upsert(ctx, newQueuedStart(w, w.I1, s, "off")); err != nil {
		t.Fatal(err)
	}
	if got, err = r.GetForItem(ctx, w.I1); err != nil || got.ContinueBranch {
		t.Fatalf("after replace = %+v, %v; want ContinueBranch false", got, err)
	}
}

func TestDB_PullRequest_ListForBranchAndMove(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewPullRequestRepository(db)
	ctx := context.Background()

	s1, s2, s3 := seedSessionOn(t, db, w.I1), seedSessionOn(t, db, w.I1), seedSessionOn(t, db, w.I1)
	create := func(branch string, session *uuid.UUID) *model.PullRequest {
		t.Helper()
		pr := newPullRequestFor(w, w.R1, w.P1, session)
		pr.HeadBranch = branch
		if err := r.Create(ctx, pr, w.I1, openedEvent(pr)); err != nil {
			t.Fatalf("Create on %s: %v", branch, err)
		}
		return pr
	}
	// Branch b: A closed, then B open on s1. Branch c: C open on s3.
	a := create("b", seedSessionOn(t, db, w.I1))
	closedBy := w.User
	if moved, err := r.SetState(ctx, a.ID, model.PullRequestOpen, model.PullRequestClosed, &closedBy, eventOf(a.ID, model.PullRequestEventClosed, nil)); err != nil || !moved {
		t.Fatalf("closing A = %v, %v", moved, err)
	}
	b := create("b", s1)
	c := create("c", s3)

	got, err := r.ListForBranch(ctx, w.R1, "b")
	if err != nil || len(got) != 2 || got[0].ID != b.ID || got[1].ID != a.ID {
		t.Fatalf("ListForBranch(b) = %+v, %v; want [B, A]", got, err)
	}
	if none, err := r.ListForBranch(ctx, w.R1, "nope"); err != nil || none == nil || len(none) != 0 {
		t.Errorf("ListForBranch(nope) = %#v, %v; want an empty slice", none, err)
	}
	if none, err := r.ListForBranch(ctx, w.R2, "b"); err != nil || len(none) != 0 {
		t.Errorf("ListForBranch on another repository = %+v, %v; want none", none, err)
	}

	before, err := r.Events(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	updatedBefore := mustGetByNumber(t, r, w.R1, b.Number).UpdatedAt
	if err := r.MoveToSession(ctx, b.ID, *s2); err != nil {
		t.Fatalf("MoveToSession(B, s2) = %v", err)
	}
	if pr, err := r.OpenForSession(ctx, *s2); err != nil || pr.ID != b.ID {
		t.Errorf("OpenForSession(s2) = %+v, %v; want B", pr, err)
	}
	if _, err := r.OpenForSession(ctx, *s1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("OpenForSession(s1) = %v; want ErrNotFound", err)
	}
	after, err := r.Events(ctx, b.ID)
	if err != nil || len(after) != len(before) {
		t.Errorf("events after the move = %d, %v; want the %d from before", len(after), err, len(before))
	}
	if updatedAfter := mustGetByNumber(t, r, w.R1, b.Number).UpdatedAt; !updatedAfter.Equal(updatedBefore) {
		t.Errorf("updated_at moved from %v to %v", updatedBefore, updatedAfter)
	}

	// A closed pull request does not move; a session with an open one takes no second.
	if err := r.MoveToSession(ctx, a.ID, *s2); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("MoveToSession(A, s2) = %v; want ErrNotFound", err)
	}
	if err := r.MoveToSession(ctx, c.ID, *s2); !errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("MoveToSession(C, s2) with B open there = %v; want ErrAlreadyExists", err)
	}
	if err := r.MoveToSession(ctx, uuid.New(), *s2); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("MoveToSession of an unknown pull request = %v; want ErrNotFound", err)
	}
}

func mustGetByNumber(t *testing.T, r *PullRequestRepository, repo uuid.UUID, number int) *model.PullRequest {
	t.Helper()
	pr, err := r.GetByNumber(context.Background(), repo, number)
	if err != nil {
		t.Fatalf("GetByNumber: %v", err)
	}
	return pr
}
