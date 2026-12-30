package handler

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// fakeTrigger records each Run and reports one failed action.
type fakeTrigger struct {
	calls []service.TransitionMove
}

func (f *fakeTrigger) Run(_ context.Context, _ *model.AuthInfo, move service.TransitionMove) []model.WorkItemWarning {
	f.calls = append(f.calls, move)
	return []model.WorkItemWarning{{
		Code: model.WarningTransitionActionFailed,
		Params: map[string]string{
			"from": "open", "to": "in_progress", "reason": "transition_action_no_session",
		},
		ReasonParams: map[string]string{"max": "49152"},
	}}
}

func TestUpdateWorkItem_Handler_RunsTransitionActions(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	item := env.addItem(t, env.projectID, "moves")
	f := &fakeTrigger{}
	env.handler.items.SetTransitionTrigger(f)

	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)

	if len(f.calls) != 1 {
		t.Fatalf("trigger calls = %d, want 1: the handler must flag a person's move", len(f.calls))
	}
	warnings, _ := data["warnings"].([]interface{})
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one", data["warnings"])
	}
	w := warnings[0].(map[string]interface{})
	if w["code"] != "transition_action_failed" {
		t.Errorf("code = %v, want transition_action_failed", w["code"])
	}
	if got := w["params"].(map[string]interface{})["reason"]; got != "transition_action_no_session" {
		t.Errorf("params.reason = %v, want transition_action_no_session", got)
	}
	if got := w["reason_params"].(map[string]interface{})["max"]; got != "49152" {
		t.Errorf("reason_params.max = %v, want 49152", got)
	}
}

// The fakes below satisfy the service's exported interfaces, to wire a real
// TransitionTriggerService and AssistantRunService behind the real handler.

type skillTriggerActions struct{ list []model.TransitionAction }

func (f *skillTriggerActions) ActionsFor(context.Context, uuid.UUID, string, string) ([]model.TransitionAction, error) {
	return f.list, nil
}

type skillTriggerRenderer struct{}

func (skillTriggerRenderer) RenderTransitionPrompt(context.Context, *model.AuthInfo, *model.WorkItem,
	model.TransitionAction, string, string) (string, error) {
	return "", nil
}

// skillTriggerSessions fails the test when the session executor is reached: a
// skill action must never start a loom session.
type skillTriggerSessions struct{ t *testing.T }

func (f skillTriggerSessions) ApplyTransitionAction(context.Context, *model.AuthInfo, string, int,
	model.TransitionAction, string, service.ActionMove) (*service.SessionDispatch, error) {
	f.t.Error("a skill action reached the session executor")
	return nil, nil
}

type skillTriggerRecorder struct{ t *testing.T }

func (f skillTriggerRecorder) RecordRun(context.Context, service.TransitionRunInput) error {
	f.t.Error("a skill action reached RecordRun")
	return nil
}

type skillTriggerStatuses struct{}

func (skillTriggerStatuses) ListStatuses(context.Context, uuid.UUID) ([]model.WorkflowStatus, error) {
	return nil, nil
}

// skillRunStore keeps the queued runs.
type skillRunStore struct{ runs []*model.AssistantRun }

func (f *skillRunStore) Enqueue(_ context.Context, run *model.AssistantRun) (bool, error) {
	f.runs = append(f.runs, run)
	return true, nil
}
func (f *skillRunStore) GetByID(context.Context, uuid.UUID) (*model.AssistantRun, error) {
	return nil, model.ErrNotFound
}
func (f *skillRunStore) ListQueued(context.Context, int) ([]model.AssistantRun, error) {
	return nil, nil
}
func (f *skillRunStore) ListRunning(context.Context) ([]model.AssistantRun, error) { return nil, nil }
func (f *skillRunStore) MarkRunning(context.Context, uuid.UUID, uuid.UUID, string, time.Time) (bool, error) {
	return false, nil
}
func (f *skillRunStore) Requeue(context.Context, uuid.UUID) error { return nil }
func (f *skillRunStore) EndQueued(context.Context, uuid.UUID, string, string, map[string]string, time.Time) (bool, error) {
	return false, nil
}
func (f *skillRunStore) EndRunning(context.Context, uuid.UUID, string, string, map[string]string, time.Time) (bool, error) {
	return false, nil
}
func (f *skillRunStore) AddRefusal(context.Context, uuid.UUID, model.AssistantRunRefusal) error {
	return nil
}

// skillRunChats is an available assistant; the dispatcher never runs here.
type skillRunChats struct{}

func (skillRunChats) Available(context.Context) bool { return true }
func (skillRunChats) EnsureRunChat(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (uuid.UUID, error) {
	return uuid.New(), nil
}
func (skillRunChats) StartRun(context.Context, uuid.UUID, service.AssistantRunTurn) error { return nil }
func (skillRunChats) StopRun(context.Context, uuid.UUID) error                            { return nil }
func (skillRunChats) StopIdleChat(context.Context, uuid.UUID) bool                        { return false }
func (skillRunChats) RunInFlight(context.Context, uuid.UUID) (bool, error)                { return false, nil }
func (skillRunChats) ReattachRun(context.Context, uuid.UUID, uuid.UUID, string)           {}
func (skillRunChats) HoldForRuns()                                                        {}
func (skillRunChats) RunsSettled()                                                        {}

// skillRunAgents resolves every agent id to one agent with the rule.
type skillRunAgents struct{ rule string }

func (f skillRunAgents) ResolveByID(_ context.Context, id uuid.UUID) (*service.ResolvedAgent, error) {
	return &service.ResolvedAgent{
		AssistantAgent: model.AssistantAgent{ID: id, Key: "assistant", Name: "Assistant"}, Rule: f.rule,
	}, nil
}

type skillRunSkills struct{}

func (skillRunSkills) Find(_ context.Context, _ *model.AuthInfo, _, _ string, _ bool, name string) (*model.AssistantSkill, error) {
	return &model.AssistantSkill{Name: name}, nil
}
func (skillRunSkills) InEffect(context.Context, *model.AuthInfo, string, string) (*model.AssistantSkillsInEffect, error) {
	return &model.AssistantSkillsInEffect{}, nil
}

type skillRunItemRefs struct{}

func (skillRunItemRefs) GetItemRefByWorkItem(_ context.Context, id uuid.UUID) (*model.AssistantItemRef, error) {
	return &model.AssistantItemRef{WorkItemID: id, Namespace: "default", ProjectKey: "TEST", Number: 1}, nil
}

// runAgentAction is a run_agent action of the skill "triage" naming an agent.
func runAgentAction() model.TransitionAction {
	skill, agentID, key := "triage", uuid.New(), "assistant"
	return model.TransitionAction{
		ID: uuid.New(), ActionType: model.TransitionActionRunAgent,
		SessionPolicy: model.SessionPolicyItemChat, SkillName: &skill, AgentID: &agentID, Agent: &key, Enabled: true,
	}
}

func TestWorkItemUpdate_AssistantSkillActionNeedsAdmin(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	action := runAgentAction()
	store := &skillRunStore{}
	runs := service.NewAssistantRunService(service.AssistantRunDeps{
		Runs: store, Chats: skillRunChats{}, Agents: skillRunAgents{rule: "standard"}, Skills: skillRunSkills{}, ItemRefs: skillRunItemRefs{},
	})
	env.handler.items.SetTransitionTrigger(newSkillTrigger(t, env, action, runs))

	// A member assignee's move is refused, and nothing is queued.
	item := env.addItem(t, env.projectID, "needs admin")
	env.itemRepo.items[item.ID].AssigneeID = &env.info.UserID
	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)
	warnings, _ := data["warnings"].([]interface{})
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one", data["warnings"])
	}
	w := warnings[0].(map[string]interface{})
	if w["code"] != "transition_action_failed" {
		t.Errorf("code = %v, want transition_action_failed", w["code"])
	}
	if got := w["params"].(map[string]interface{})["reason"]; got != "transition_action_needs_admin" {
		t.Errorf("params.reason = %v, want transition_action_needs_admin", got)
	}
	if len(store.runs) != 0 {
		t.Fatalf("queued runs = %d, want 0", len(store.runs))
	}

	// The same move by an admin assignee queues one run.
	env.info.GlobalRole = model.RoleAdmin
	item2 := env.addItem(t, env.projectID, "admin move")
	env.itemRepo.items[item2.ID].AssigneeID = &env.info.UserID
	data = env.patchItem(t, item2.ItemNumber, `{"status":"in_progress"}`)
	if ws, _ := data["warnings"].([]interface{}); len(ws) != 0 {
		t.Fatalf("warnings = %v, want none", ws)
	}
	if len(store.runs) != 1 {
		t.Fatalf("queued runs = %d, want 1", len(store.runs))
	}
	if r := store.runs[0]; r.WorkItemID != item2.ID || r.UserID != env.info.UserID || r.SkillName == nil || *r.SkillName != "triage" || r.Message != "/triage" ||
		r.AgentID != *action.AgentID || r.AgentName != "Assistant" {
		t.Errorf("queued run = %+v", r)
	}
}

// A move whose action names an agent that was turned off since the action was
// saved warns with transition_action_agent_not_unattended and the agent's key,
// and queues nothing.
func TestWorkItemUpdate_RunAgentActionOfAnAgentTurnedOffWarns(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	env.info.GlobalRole = model.RoleAdmin
	store := &skillRunStore{}
	runs := service.NewAssistantRunService(service.AssistantRunDeps{
		Runs: store, Chats: skillRunChats{}, Agents: skillRunAgents{rule: "off"}, Skills: skillRunSkills{}, ItemRefs: skillRunItemRefs{},
	})
	env.handler.items.SetTransitionTrigger(newSkillTrigger(t, env, runAgentAction(), runs))
	item := env.addItem(t, env.projectID, "agent off")
	env.itemRepo.items[item.ID].AssigneeID = &env.info.UserID

	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)

	warnings, _ := data["warnings"].([]interface{})
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one", data["warnings"])
	}
	w := warnings[0].(map[string]interface{})
	if got := w["params"].(map[string]interface{})["reason"]; got != "transition_action_agent_not_unattended" {
		t.Errorf("params.reason = %v, want transition_action_agent_not_unattended", got)
	}
	if got := w["reason_params"].(map[string]interface{})["agent"]; got != "assistant" {
		t.Errorf("reason_params.agent = %v, want assistant", got)
	}
	if len(store.runs) != 0 {
		t.Fatalf("queued runs = %d, want 0", len(store.runs))
	}
}

// A move through a run_agent action that names no skill and whose prompt
// renders to nothing for the item warns with transition_action_prompt_empty,
// and queues nothing.
func TestWorkItemUpdate_RunAgentActionWhosePromptRendersEmptyWarns(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	env.info.GlobalRole = model.RoleAdmin
	store := &skillRunStore{}
	runs := service.NewAssistantRunService(service.AssistantRunDeps{
		Runs: store, Chats: skillRunChats{}, Agents: skillRunAgents{rule: "standard"}, Skills: skillRunSkills{}, ItemRefs: skillRunItemRefs{},
	})
	action := runAgentAction()
	prompt := "{{description}}"
	action.SkillName, action.Prompt = nil, &prompt // skillTriggerRenderer renders every prompt to ""
	env.handler.items.SetTransitionTrigger(newSkillTrigger(t, env, action, runs))
	item := env.addItem(t, env.projectID, "empty prompt")
	env.itemRepo.items[item.ID].AssigneeID = &env.info.UserID

	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)

	if data["status"] != "in_progress" {
		t.Errorf("status = %v, want in_progress: the move stands", data["status"])
	}
	warnings, _ := data["warnings"].([]interface{})
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one", data["warnings"])
	}
	w := warnings[0].(map[string]interface{})
	if got := w["params"].(map[string]interface{})["reason"]; got != "transition_action_prompt_empty" {
		t.Errorf("params.reason = %v, want transition_action_prompt_empty", got)
	}
	if len(store.runs) != 0 {
		t.Fatalf("queued runs = %d, want 0", len(store.runs))
	}
}

func newSkillTrigger(t *testing.T, env *workItemTestEnv, action model.TransitionAction, runs service.TriggerAssistantRuns) *service.TransitionTriggerService {
	t.Helper()
	trig := service.NewTransitionTriggerService(service.TransitionTriggerDeps{
		Actions:  &skillTriggerActions{list: []model.TransitionAction{action}},
		Renderer: skillTriggerRenderer{},
		Sessions: skillTriggerSessions{t},
		Recorder: skillTriggerRecorder{t},
		Events:   env.eventRepo,
		Statuses: skillTriggerStatuses{},
	})
	trig.SetAssistantRuns(runs)
	return trig
}

// retryingSessions is a session executor whose start cannot reach loom and is
// queued to be tried again until a give-up time.
type retryingSessions struct{ until string }

func (f retryingSessions) ApplyTransitionAction(context.Context, *model.AuthInfo, string, int,
	model.TransitionAction, string, service.ActionMove) (*service.SessionDispatch, error) {
	return nil, model.NewKeyedError(model.ErrUnavailable, "queued_start_retrying",
		"loom could not be reached; the start will be retried", map[string]string{"until": f.until})
}

// A move whose start is queued to be retried answers with a warning naming
// queued_start_retrying and the give-up time, through the real trigger.
func TestWorkItemHandler_Update_TransientStartWarnsRetrying(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	action := model.TransitionAction{
		ID: uuid.New(), ActionType: model.TransitionActionStartSession,
		SessionPolicy: model.SessionPolicyNew, Enabled: true,
	}
	until := "2026-12-12T13:00:00Z"
	env.handler.items.SetTransitionTrigger(service.NewTransitionTriggerService(service.TransitionTriggerDeps{
		Actions:  &skillTriggerActions{list: []model.TransitionAction{action}},
		Renderer: skillTriggerRenderer{},
		Sessions: retryingSessions{until: until},
		Recorder: skillTriggerRecorder{t},
		Events:   env.eventRepo,
		Statuses: skillTriggerStatuses{},
	}))
	item := env.addItem(t, env.projectID, "transient start")
	env.itemRepo.items[item.ID].AssigneeID = &env.info.UserID

	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)

	warnings, _ := data["warnings"].([]interface{})
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one", data["warnings"])
	}
	w := warnings[0].(map[string]interface{})
	if w["code"] != "transition_action_failed" {
		t.Errorf("code = %v, want transition_action_failed", w["code"])
	}
	if got := w["params"].(map[string]interface{})["reason"]; got != "queued_start_retrying" {
		t.Errorf("params.reason = %v, want queued_start_retrying", got)
	}
	if got := w["reason_params"].(map[string]interface{})["until"]; got != until {
		t.Errorf("reason_params.until = %v, want %s", got, until)
	}
}

// failingSessions is a session executor that answers every action with err, and
// counts the calls.
type failingSessions struct {
	err   error
	calls *int
}

func (f failingSessions) ApplyTransitionAction(context.Context, *model.AuthInfo, string, int,
	model.TransitionAction, string, service.ActionMove) (*service.SessionDispatch, error) {
	*f.calls++
	return nil, f.err
}

// A move that can't run its start action still saves: a mover who is not the
// item's assignee gets transition_action_not_assignee and no session starts,
// and an item whose session is live under policy "new" gets
// transition_action_session_active. The service tests pin each link (the
// trigger's assignee gate, the executor's keyed conflict for a live session,
// and a warning never stopping the update); this sends the PATCH through them.
func TestWorkItemHandler_Update_StartThatCannotRunKeepsTheMove(t *testing.T) {
	tests := []struct {
		name       string
		assignedTo func(env *workItemTestEnv) *uuid.UUID
		sessionErr error
		wantReason string
		wantCalls  int
	}{
		{
			name:       "mover is not the assignee",
			assignedTo: func(*workItemTestEnv) *uuid.UUID { other := uuid.New(); return &other },
			wantReason: "transition_action_not_assignee",
			wantCalls:  0,
		},
		{
			name:       "a live session under policy new",
			assignedTo: func(env *workItemTestEnv) *uuid.UUID { return &env.info.UserID },
			sessionErr: model.NewKeyedError(model.ErrConflict, "transition_action_session_active", "this work item already has an active agent session", nil),
			wantReason: "transition_action_session_active",
			wantCalls:  1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := newWorkItemTestEnv(t, newMockWorkItemRepo())
			env.withWorkflow(t)
			action := model.TransitionAction{
				ID: uuid.New(), ActionType: model.TransitionActionStartSession,
				SessionPolicy: model.SessionPolicyNew, ContinueBranch: true, Enabled: true,
			}
			calls := 0
			env.handler.items.SetTransitionTrigger(service.NewTransitionTriggerService(service.TransitionTriggerDeps{
				Actions:  &skillTriggerActions{list: []model.TransitionAction{action}},
				Renderer: skillTriggerRenderer{},
				Sessions: failingSessions{err: tc.sessionErr, calls: &calls},
				Recorder: skillTriggerRecorder{t},
				Events:   env.eventRepo,
				Statuses: skillTriggerStatuses{},
			}))
			item := env.addItem(t, env.projectID, "start that cannot run")
			env.itemRepo.items[item.ID].AssigneeID = tc.assignedTo(env)

			data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)

			if data["status"] != "in_progress" {
				t.Errorf("status = %v, want in_progress: the move stands", data["status"])
			}
			if saved := env.itemRepo.items[item.ID].Status; saved != "in_progress" {
				t.Errorf("stored status = %q, want in_progress", saved)
			}
			warnings, _ := data["warnings"].([]interface{})
			if len(warnings) != 1 {
				t.Fatalf("warnings = %v, want one", data["warnings"])
			}
			w := warnings[0].(map[string]interface{})
			if w["code"] != "transition_action_failed" {
				t.Errorf("code = %v, want transition_action_failed", w["code"])
			}
			if got := w["params"].(map[string]interface{})["reason"]; got != tc.wantReason {
				t.Errorf("params.reason = %v, want %s", got, tc.wantReason)
			}
			if calls != tc.wantCalls {
				t.Errorf("session executor calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}
