package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. It runs the
// queued-run dedupe of Enqueue and Requeue's unique-violation path, which only
// the partial unique index on assistant_runs decides.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDB_AssistantRun_QueuedDedupeAndRequeueConflict(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAssistantRunRepository(db)
	ctx := context.Background()

	var actionID uuid.UUID
	if err := db.QueryRow(`WITH wf AS (
			INSERT INTO workflows (name, project_id) VALUES ('wf', $1) RETURNING id
		), tr AS (
			INSERT INTO workflow_transitions (workflow_id, from_status, to_status) SELECT id, 'backlog', 'triage' FROM wf RETURNING id
		)
		INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, skill_name, post_output_as_comment, agent_id)
		SELECT id, 'run_agent', 'item_chat', 'triage', false, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin) FROM tr RETURNING id`, w.P1).Scan(&actionID); err != nil {
		t.Fatalf("seeding the action: %v", err)
	}

	var assistantID uuid.UUID
	if err := db.QueryRow(`SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin`).Scan(&assistantID); err != nil {
		t.Fatalf("finding the Assistant: %v", err)
	}
	skill := "triage"
	newRun := func() *model.AssistantRun {
		t.Helper()
		return &model.AssistantRun{
			ID: uuid.Must(uuid.NewV7()), ActionID: &actionID, ActionNumber: 1, WorkItemID: w.I1, UserID: w.User,
			FromStatus: "backlog", ToStatus: "triage", FromName: "Backlog", ToName: "Triage",
			AgentID: assistantID, AgentName: "Assistant", SkillName: &skill, Message: "/triage",
		}
	}
	enqueue := func(run *model.AssistantRun, want bool) {
		t.Helper()
		inserted, err := r.Enqueue(ctx, run)
		if err != nil {
			t.Fatalf("Enqueue: %v", err)
		}
		if inserted != want {
			t.Fatalf("Enqueue inserted = %v, want %v", inserted, want)
		}
	}

	first, dup := newRun(), newRun()
	enqueue(first, true)
	enqueue(dup, false) // the same item and action are queued already
	if _, err := r.GetByID(ctx, dup.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("GetByID(the duplicate): err = %v, want ErrNotFound", err)
	}
	queued, err := r.ListQueued(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != 1 || queued[0].ID != first.ID {
		t.Fatalf("ListQueued = %+v, want only the first run", queued)
	}

	conv := uuid.New()
	if _, err := db.Exec(`INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id)
		VALUES ($1, $2, $3, (SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin))`,
		conv, w.User, w.I1); err != nil {
		t.Fatalf("seeding the chat: %v", err)
	}
	if ok, err := r.MarkRunning(ctx, first.ID, conv, "standard", time.Now()); err != nil || !ok {
		t.Fatalf("MarkRunning = %v, %v", ok, err)
	}
	enqueue(newRun(), true) // a running run does not hold the queued slot

	if err := r.Requeue(ctx, first.ID); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("Requeue over a newer queued run: err = %v, want ErrConflict", err)
	}
	got, err := r.GetByID(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.AssistantRunRunning {
		t.Fatalf("after the refused Requeue the run is %q, want running", got.State)
	}
}
