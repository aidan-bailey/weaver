package repository

// The test in this file needs Postgres: it is a TestDB_* test, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. It runs the
// agent join of the transition action reads, the in-use count and the run
// columns migration 000104 added, which only the real schema decides.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestDB_RunAgentQueries(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	agents := NewAssistantAgentRepository(db)
	actions := NewTransitionActionRepository(db)
	runs := NewAssistantRunRepository(db)
	ctx := context.Background()

	var workflowID, transitionID uuid.UUID
	if err := db.QueryRow(`INSERT INTO workflows (name) VALUES ('run-agent-wf') RETURNING id`).Scan(&workflowID); err != nil {
		t.Fatalf("seeding the workflow: %v", err)
	}
	if err := db.QueryRow(`INSERT INTO workflow_transitions (workflow_id, from_status, to_status)
		VALUES ($1, 'backlog', 'triage') RETURNING id`, workflowID).Scan(&transitionID); err != nil {
		t.Fatalf("seeding the transition: %v", err)
	}

	instructions := "Review things."
	reviewer := &model.AssistantAgent{Key: "reviewer", Name: "Reviewer", Description: "Reviews", Icon: "search",
		Instructions: &instructions, ToolSet: "assistant", UnattendedRule: "read_only"}
	if err := agents.Create(ctx, reviewer); err != nil {
		t.Fatalf("Create(reviewer): %v", err)
	}

	skill, prompt := "triage", "Look at {{display_id}}."
	newAction := func(enabled bool, skill, prompt *string) *model.TransitionAction {
		t.Helper()
		a := &model.TransitionAction{
			ID: uuid.New(), TransitionID: transitionID, ActionType: model.TransitionActionRunAgent,
			ContextFields: []string{}, SessionPolicy: model.SessionPolicyItemChat,
			SkillName: skill, Prompt: prompt, AgentID: &reviewer.ID, Enabled: enabled,
		}
		if err := actions.Create(ctx, a); err != nil {
			t.Fatalf("Create: %v", err)
		}
		return a
	}
	first := newAction(true, &skill, nil)
	second := newAction(false, nil, &prompt) // a prompt alone, disabled

	// The key comes back through every read.
	checkKey := func(where string, a *model.TransitionAction) {
		t.Helper()
		if a.Agent == nil || *a.Agent != "reviewer" || a.AgentID == nil || *a.AgentID != reviewer.ID {
			t.Errorf("%s: agent = %v, id = %v; want reviewer and its id", where, a.Agent, a.AgentID)
		}
	}
	listed, err := actions.ListByTransition(ctx, transitionID)
	if err != nil || len(listed) != 2 {
		t.Fatalf("ListByTransition = %d actions, %v; want 2", len(listed), err)
	}
	checkKey("ListByTransition", &listed[0])
	checkKey("ListByTransition", &listed[1])
	got, err := actions.GetByID(ctx, transitionID, second.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	checkKey("GetByID", got)
	if got.SkillName != nil || got.Prompt == nil || *got.Prompt != prompt {
		t.Errorf("GetByID of the prompt-only action: skill = %v, prompt = %v", got.SkillName, got.Prompt)
	}
	enabled, err := actions.ActionsFor(ctx, workflowID, "backlog", "triage")
	if err != nil || len(enabled) != 1 || enabled[0].ID != first.ID {
		t.Fatalf("ActionsFor = %+v, %v; want only the enabled action", enabled, err)
	}
	checkKey("ActionsFor", &enabled[0])

	// A session action names no agent.
	startPrompt := "go"
	session := &model.TransitionAction{
		ID: uuid.New(), TransitionID: transitionID, ActionType: model.TransitionActionStartSession,
		ContextFields: []string{}, SessionPolicy: model.SessionPolicyNew, Prompt: &startPrompt, Enabled: true,
	}
	if err := actions.Create(ctx, session); err != nil {
		t.Fatalf("Create(start_session): %v", err)
	}
	if got, err := actions.GetByID(ctx, transitionID, session.ID); err != nil || got.Agent != nil || got.AgentID != nil {
		t.Errorf("a session action reads agent %v, id %v, err %v; want none", got.Agent, got.AgentID, err)
	}

	// The count includes the disabled action.
	if n, err := actions.CountByAgent(ctx, reviewer.ID); err != nil || n != 2 {
		t.Errorf("CountByAgent = %d, %v; want 2, disabled action included", n, err)
	}
	if n, err := actions.CountByAgent(ctx, uuid.New()); err != nil || n != 0 {
		t.Errorf("CountByAgent of another agent = %d, %v; want 0", n, err)
	}

	// An update moves the action to another agent.
	var assistantID uuid.UUID
	if err := db.QueryRow(`SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin`).Scan(&assistantID); err != nil {
		t.Fatal(err)
	}
	second.AgentID = &assistantID
	if err := actions.Update(ctx, second); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got, err := actions.GetByID(ctx, transitionID, second.ID); err != nil || got.Agent == nil || *got.Agent != "assistant" {
		t.Errorf("after Update the action names %v, %v; want assistant", got.Agent, err)
	}

	// A soft-deleted agent's action still reads its key.
	if err := agents.SoftDelete(ctx, reviewer.ID); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}
	got, err = actions.GetByID(ctx, transitionID, first.ID)
	if err != nil {
		t.Fatalf("GetByID after the agent's deletion: %v", err)
	}
	checkKey("GetByID after SoftDelete", got)

	// A run of a prompt alone keeps its agent and has no skill, and the rule it
	// runs under is written as it starts.
	run := &model.AssistantRun{
		ID: uuid.Must(uuid.NewV7()), ActionID: &second.ID, ActionNumber: 2, WorkItemID: w.I1, UserID: w.User,
		FromStatus: "backlog", ToStatus: "triage", FromName: "Backlog", ToName: "Triage",
		AgentID: assistantID, AgentName: "Assistant", Message: "Look at P1-1.",
	}
	if inserted, err := runs.Enqueue(ctx, run); err != nil || !inserted {
		t.Fatalf("Enqueue = %v, %v", inserted, err)
	}
	queued, err := runs.GetByID(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if queued.SkillName != nil || queued.AgentID != assistantID || queued.AgentName != "Assistant" || queued.UnattendedRule != "" {
		t.Errorf("a queued prompt-only run reads skill %v, agent %v %q, rule %q; want no skill, the Assistant, no rule",
			queued.SkillName, queued.AgentID, queued.AgentName, queued.UnattendedRule)
	}

	conv := uuid.New()
	if _, err := db.Exec(`INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id) VALUES ($1, $2, $3, $4)`,
		conv, w.User, w.I1, assistantID); err != nil {
		t.Fatalf("seeding the chat: %v", err)
	}
	if ok, err := runs.MarkRunning(ctx, run.ID, conv, "read_only", time.Now()); err != nil || !ok {
		t.Fatalf("MarkRunning = %v, %v", ok, err)
	}
	running, err := runs.ListRunning(ctx)
	if err != nil || len(running) != 1 || running[0].UnattendedRule != "read_only" {
		t.Fatalf("ListRunning = %+v, %v; want the run with rule read_only", running, err)
	}
}
