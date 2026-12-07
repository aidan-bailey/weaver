package handler

import (
	"context"
	"testing"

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
