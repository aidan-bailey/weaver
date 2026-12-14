package main

import (
	"fmt"
	"strings"
	"testing"
)

const testWorkflowsRoute = "/api/v1/admin/workflows"

// serveWorkflowList answers the workflow list with one workflow named name.
func serveWorkflowList(api *fakeAPI, names ...string) {
	list := make([]map[string]any, len(names))
	for i, n := range names {
		list[i] = map[string]any{"id": fmt.Sprintf("wf%d", i+1), "name": n}
	}
	api.data("GET "+testWorkflowsRoute, list)
}

// devStatuses is a three-status create's statuses.
func devStatuses() []any {
	return []any{
		map[string]any{"name": "open", "display_name": "Open", "category": "todo"},
		map[string]any{"name": "in_progress", "display_name": "In Progress", "category": "in_progress"},
		map[string]any{"name": "done", "display_name": "Done", "category": "done"},
	}
}

// The POST reply is workflowDetailResponse (api/internal/handler/workflow.go).
func TestSaveWorkflow_CreateSendsStatusesInOrder(t *testing.T) {
	api := newFakeAPI(t)
	serveWorkflowList(api, "Default")
	api.data("POST "+testWorkflowsRoute, map[string]any{
		"id": "wf9", "name": "Dev", "description": "For dev", "is_default": false,
		"statuses": []map[string]any{
			{"id": "s1", "name": "open", "display_name": "Open", "category": "todo", "position": 0},
		},
		"transitions": []map[string]any{},
	})

	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{
		"name":        "Dev",
		"description": "For dev",
		"statuses":    devStatuses(),
		"transitions": []any{
			map[string]any{"from": "Open", "to": "in_progress", "name": "Start"},
			map[string]any{"from": "in_progress", "to": "DONE"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantJSONBody(t, onlyOne(t, api, "POST "+testWorkflowsRoute), map[string]any{
		"name":        "Dev",
		"description": "For dev",
		"statuses": []map[string]any{
			{"name": "open", "display_name": "Open", "category": "todo", "position": 0},
			{"name": "in_progress", "display_name": "In Progress", "category": "in_progress", "position": 1},
			{"name": "done", "display_name": "Done", "category": "done", "position": 2},
		},
		"transitions": []map[string]any{
			{"from_status": "open", "to_status": "in_progress", "name": "Start"},
			{"from_status": "in_progress", "to_status": "done"},
		},
	})
	for _, w := range []string{"wf9", "Dev", "3 statuses, 2 transitions"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
	if got := writesOf(api); len(got) != 1 {
		t.Errorf("writes = %v, want one POST", got)
	}
}

func TestSaveWorkflow_RefusesBadCallsBeforeAnyRequest(t *testing.T) {
	status := func(name, display, category string) map[string]any {
		return map[string]any{"name": name, "display_name": display, "category": category}
	}
	one := func(s map[string]any) []any { return []any{s} }
	open := status("open", "Open", "todo")
	with := func(extra map[string]any) map[string]any {
		args := map[string]any{"name": "Dev", "statuses": one(open)}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	many := func(n int, item map[string]any) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = item
		}
		return out
	}
	cases := []struct {
		name string
		args map[string]any
	}{
		{"nothing at all", map[string]any{}},
		{"create without name", map[string]any{"statuses": one(open)}},
		{"create without statuses", map[string]any{"name": "Dev"}},
		{"create with drops_actions_on", with(map[string]any{"drops_actions_on": []any{"open -> done"}})},
		{"create with a status remove", with(map[string]any{"statuses": []any{open, map[string]any{"name": "done", "display_name": "Done", "category": "done", "remove": true}}})},
		{"create with a status position", with(map[string]any{"statuses": one(map[string]any{"name": "open", "display_name": "Open", "category": "todo", "position": 0})})},
		{"status name with capitals and a space", with(map[string]any{"statuses": one(status("In Review", "In Review", "todo"))})},
		{"status name of 51 characters", with(map[string]any{"statuses": one(status("a"+strings.Repeat("b", 50), "Long", "todo"))})},
		{"create status without display_name", with(map[string]any{"statuses": one(map[string]any{"name": "open", "category": "todo"})})},
		{"category doing", with(map[string]any{"statuses": one(status("open", "Open", "doing"))})},
		{"first status is done", with(map[string]any{"statuses": []any{status("done", "Done", "done"), open}})},
		{"repeated status name", with(map[string]any{"statuses": []any{open, status("open", "Again", "done")}})},
		{"transition to an unlisted status", with(map[string]any{"transitions": []any{map[string]any{"from": "open", "to": "review"}}})},
		{"repeated transition pair", with(map[string]any{"statuses": []any{open, status("done", "Done", "done")}, "transitions": []any{
			map[string]any{"from": "open", "to": "done"}, map[string]any{"from": "Open", "to": "Done"}}})},
		{"edit with only drops_actions_on", map[string]any{"workflow": "Default", "drops_actions_on": []any{"open -> done"}}},
		{"201 statuses and transitions", with(map[string]any{
			"statuses":    one(open),
			"transitions": many(200, map[string]any{"from": "open", "to": "open"}),
		})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			text, isErr := runTool(t, handleSaveWorkflow, tc.args)
			if !isErr {
				t.Errorf("want an error result, got: %s", text)
			}
			if got := api.requests(); len(got) != 0 {
				t.Errorf("requests = %v, want none", got)
			}
		})
	}
}

func TestSaveWorkflow_CreateRefusesATakenName(t *testing.T) {
	api := newFakeAPI(t)
	serveWorkflowList(api, "dev")
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{"name": "Dev", "statuses": devStatuses()})
	if !isErr || !strings.Contains(text, `"Dev" is taken`) {
		t.Errorf("want an error naming the taken name, got (error %v): %s", isErr, text)
	}
	if got := writesOf(api); len(got) != 0 {
		t.Errorf("writes = %v, want none", got)
	}
}

func TestSaveWorkflow_NonAdminIsRefused(t *testing.T) {
	api := newFakeAPI(t)
	api.fails("GET "+testWorkflowsRoute, 403, "forbidden")
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{"name": "Dev", "statuses": devStatuses()})
	if !isErr || !strings.Contains(text, "needs a system admin") {
		t.Errorf("want a system admin refusal, got (error %v): %s", isErr, text)
	}
	if got := writesOf(api); len(got) != 0 {
		t.Errorf("writes = %v, want none", got)
	}
}
