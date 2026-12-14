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
	// statusesN is n statuses s0..s(n-1), the first of category todo.
	statusesN := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			category := "in_progress"
			if i == 0 {
				category = "todo"
			}
			out[i] = status(fmt.Sprintf("s%d", i), fmt.Sprintf("S%d", i), category)
		}
		return out
	}
	cases := []struct {
		name string
		args map[string]any
		want string // a part of the refusal this case must get
	}{
		{"nothing at all", map[string]any{}, "give the new workflow a name"},
		{"create without name", map[string]any{"statuses": one(open)}, "give the new workflow a name"},
		{"create without statuses", map[string]any{"name": "Dev"}, "needs statuses"},
		{"create with drops_actions_on", with(map[string]any{"drops_actions_on": []any{"open -> done"}}), "drops_actions_on is for edits"},
		{"create with a status remove", with(map[string]any{"statuses": []any{open, map[string]any{"name": "done", "display_name": "Done", "category": "done", "remove": true}}}), "no status to remove"},
		{"create with a status position", with(map[string]any{"statuses": one(map[string]any{"name": "open", "display_name": "Open", "category": "todo", "position": 0})}), "position is for edits"},
		{"status name with capitals and a space", with(map[string]any{"statuses": one(status("In Review", "In Review", "todo"))}), "must be a lowercase key"},
		{"status name of 51 characters", with(map[string]any{"statuses": one(status("a"+strings.Repeat("b", 50), "Long", "todo"))}), "at most 50 characters"},
		{"create status without display_name", with(map[string]any{"statuses": one(map[string]any{"name": "open", "category": "todo"})}), "needs display_name"},
		{"category doing on a second status", with(map[string]any{"statuses": []any{open, status("review", "Review", "doing")}}), `category "doing" must be one of`},
		{"first status is done", with(map[string]any{"statuses": []any{status("done", "Done", "done"), open}}), "first status must be of category todo"},
		{"repeated status name", with(map[string]any{"statuses": []any{open, status("open", "Again", "done")}}), `the name "open" is listed twice`},
		{"transition to an unlisted status", with(map[string]any{"transitions": []any{map[string]any{"from": "open", "to": "review"}}}), "is not a status of this workflow"},
		{"repeated transition pair", with(map[string]any{"statuses": []any{open, status("done", "Done", "done")}, "transitions": []any{
			map[string]any{"from": "open", "to": "done"}, map[string]any{"from": "Open", "to": "Done"}}}), "open -> done is listed twice"},
		{"edit with only drops_actions_on", map[string]any{"workflow": "Default", "drops_actions_on": []any{"open -> done"}}, "nothing to do"},
		{"201 statuses", map[string]any{"name": "Dev", "statuses": statusesN(201)}, "the limit is 200"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			text, isErr := runTool(t, handleSaveWorkflow, tc.args)
			if !isErr || !strings.Contains(text, tc.want) {
				t.Errorf("want an error result containing %q, got (error %v): %s", tc.want, isErr, text)
			}
			if got := api.requests(); len(got) != 0 {
				t.Errorf("requests = %v, want none", got)
			}
		})
	}
}

// A call of exactly maxTargets statuses and transitions is not refused for its
// size: the limit bounds the sum, and the 50-status cap is the API's.
func TestSaveWorkflow_AcceptsExactlyMaxTargets(t *testing.T) {
	api := newFakeAPI(t)
	serveWorkflowList(api)
	api.data("POST "+testWorkflowsRoute, map[string]any{"id": "wf9", "name": "Big", "statuses": []any{}, "transitions": []any{}})
	statuses := make([]any, 50)
	for i := range statuses {
		category := "in_progress"
		if i == 0 {
			category = "todo"
		}
		statuses[i] = map[string]any{"name": fmt.Sprintf("s%d", i), "display_name": fmt.Sprintf("S%d", i), "category": category}
	}
	var transitions []any
	for i := 0; len(transitions) < maxTargets-len(statuses); i++ {
		transitions = append(transitions, map[string]any{"from": fmt.Sprintf("s%d", i%50), "to": fmt.Sprintf("s%d", (i/50+i%50+1)%50)})
	}
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{"name": "Big", "statuses": statuses, "transitions": transitions})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "50 statuses, 150 transitions") {
		t.Errorf("result lacks the counts:\n%s", text)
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
