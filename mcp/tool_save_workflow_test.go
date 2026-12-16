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
		{"edit with an empty name", map[string]any{"workflow": "Default", "name": " "}, "name can't be empty"},
		{"edit with only drops_actions_on", map[string]any{"workflow": "Default", "drops_actions_on": []any{"open -> done"}}, "nothing to do"},
		{"201 statuses", map[string]any{"name": "Dev", "statuses": statusesN(201)}, "the limit is 200"},
		// encoding/json binds keys case-insensitively, and the approval card
		// reads exact keys only, so a key in another case is refused.
		{"Statuses in another case", map[string]any{"workflow": "Dev", "name": "Dev 2",
			"Statuses": []any{map[string]any{"name": "blocked", "remove": true}}}, `unknown key "Statuses"`},
		{"Drops_actions_on in another case", map[string]any{"workflow": "Dev", "name": "Dev 2",
			"Drops_actions_on": []any{"in_progress -> blocked"}}, `unknown key "Drops_actions_on"`},
		{"an unknown key", map[string]any{"workflow": "Dev", "name": "Dev 2", "foo": 1}, `unknown key "foo"`},
		{"a transition's Remove in another case", map[string]any{"workflow": "Dev",
			"transitions": []any{map[string]any{"from": "open", "to": "in_progress", "Remove": true}}}, `transitions[0]: unknown key "Remove"`},
		{"a status's Position in another case", map[string]any{"workflow": "Dev",
			"statuses": []any{map[string]any{"name": "done", "Position": 0}}}, `statuses[0]: unknown key "Position"`},
		{"a status's unknown key", map[string]any{"workflow": "Dev",
			"statuses": []any{map[string]any{"name": "done", "colour": "red"}}}, `statuses[0]: unknown key "colour"`},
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

// --- Edits ---

const testWorkflowRoute = testWorkflowsRoute + "/wf1"

// editWorkflowDetail is wf1 "Dev" as GET /api/v1/admin/workflows/wf1 answers
// it. Its statuses come out of position order, which the edit must sort.
func editWorkflowDetail() map[string]any {
	return map[string]any{
		"id": "wf1", "name": "Dev", "description": "For dev", "is_default": false,
		"statuses": []map[string]any{
			{"id": "s4", "name": "done", "display_name": "Done", "category": "done", "position": 3},
			{"id": "s1", "name": "open", "display_name": "Open", "category": "todo", "position": 0, "color": "#111"},
			{"id": "s2", "name": "in_progress", "display_name": "In Progress", "category": "in_progress", "position": 1},
			{"id": "s3", "name": "blocked", "display_name": "Blocked", "category": "in_progress", "position": 2},
		},
		"transitions": []map[string]any{
			{"id": "t1", "from_status": "open", "to_status": "in_progress"},
			{"id": "t2", "from_status": "in_progress", "to_status": "done"},
			{"id": "t3", "from_status": "in_progress", "to_status": "blocked"},
			{"id": "t4", "from_status": "blocked", "to_status": "in_progress"},
		},
	}
}

// serveEditWorkflow answers the workflow list (wf1 "Dev", wf2 "Other"), wf1's
// detail and a PATCH of wf1. Action reads are left to each test: t2 has one
// action, t3 two, t1 and t4 none.
func serveEditWorkflow(api *fakeAPI) {
	serveWorkflowList(api, "Dev", "Other")
	api.data("GET "+testWorkflowRoute, editWorkflowDetail())
	api.data("PATCH "+testWorkflowRoute, map[string]any{"id": "wf1", "name": "Dev", "statuses": []any{}, "transitions": []any{}})
}

// serveActions answers the action list of wf1's transition with n actions.
func serveActions(api *fakeAPI, transitionID string, n int) {
	actions := make([]map[string]any, n)
	for i := range actions {
		actions[i] = map[string]any{"id": fmt.Sprintf("a%d", i+1), "transition_id": transitionID, "action_type": "start_session"}
	}
	api.data("GET "+testWorkflowRoute+"/transitions/"+transitionID+"/actions", actions)
}

// wantRefusedBeforeWriting checks an error result containing want, after
// which nothing was written and no actions were read.
func wantRefusedBeforeWriting(t *testing.T, api *fakeAPI, text string, isErr bool, want string) {
	t.Helper()
	if !isErr || !strings.Contains(text, want) {
		t.Errorf("want an error result containing %q, got (error %v): %s", want, isErr, text)
	}
	if got := writesOf(api); len(got) != 0 {
		t.Errorf("writes = %v, want none", got)
	}
	for _, r := range api.requests() {
		if strings.HasSuffix(r, "/actions") {
			t.Errorf("read actions (%s), want no action reads", r)
		}
	}
}

// pairsOf returns a PATCH body's transitions as "from -> to" strings.
func pairsOf(t *testing.T, call apiCall) []string {
	t.Helper()
	var out []string
	list, _ := bodyOf(t, call)["transitions"].([]any)
	for _, raw := range list {
		tr, _ := raw.(map[string]any)
		out = append(out, fmt.Sprintf("%v -> %v", tr["from_status"], tr["to_status"]))
	}
	return out
}

func statusNamesOf(t *testing.T, call apiCall) []string {
	t.Helper()
	var out []string
	list, _ := bodyOf(t, call)["statuses"].([]any)
	for _, raw := range list {
		st, _ := raw.(map[string]any)
		out = append(out, fmt.Sprint(st["name"]))
	}
	return out
}

func TestSaveWorkflow_EditChangesStatusesAndTransitions(t *testing.T) {
	api := newFakeAPI(t)
	serveEditWorkflow(api)
	api.data("PATCH "+testWorkflowRoute, map[string]any{"id": "wf1", "name": "Dev Flow", "statuses": []any{}, "transitions": []any{}})

	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{
		"workflow":    "Dev",
		"name":        "Dev Flow",
		"description": "",
		"statuses": []any{
			map[string]any{"name": "in_review", "display_name": "In Review", "category": "in_progress", "position": 2},
			map[string]any{"name": "done", "category": "cancelled"},
		},
		"transitions": []any{
			map[string]any{"from": "in_progress", "to": "in_review"},
			map[string]any{"from": "Open", "to": "In Progress", "name": "Begin"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantJSONBody(t, onlyOne(t, api, "PATCH "+testWorkflowRoute), map[string]any{
		"name":        "Dev Flow",
		"description": "",
		"statuses": []map[string]any{
			{"name": "open", "display_name": "Open", "category": "todo", "position": 0, "color": "#111"},
			{"name": "in_progress", "display_name": "In Progress", "category": "in_progress", "position": 1},
			{"name": "in_review", "display_name": "In Review", "category": "in_progress", "position": 2},
			{"name": "blocked", "display_name": "Blocked", "category": "in_progress", "position": 3},
			{"name": "done", "display_name": "Done", "category": "cancelled", "position": 4},
		},
		"transitions": []map[string]any{
			{"from_status": "open", "to_status": "in_progress", "name": "Begin"},
			{"from_status": "in_progress", "to_status": "done"},
			{"from_status": "in_progress", "to_status": "blocked"},
			{"from_status": "blocked", "to_status": "in_progress"},
			{"from_status": "in_progress", "to_status": "in_review"},
		},
	})
	for _, r := range api.requests() {
		if strings.HasSuffix(r, "/actions") {
			t.Errorf("read actions (%s) with nothing removed", r)
		}
	}
	for _, w := range []string{"updated workflow Dev Flow", "renamed the workflow to Dev Flow", "cleared the description",
		"added status in_review", "changed status done: category cancelled", "added transition in_progress -> in_review",
		`named transition open -> in_progress "Begin"`} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestSaveWorkflow_DroppedActionsMustBeListed(t *testing.T) {
	remove := map[string]any{"workflow": "Dev", "transitions": []any{map[string]any{"from": "in_progress", "to": "done", "remove": true}}}

	t.Run("unlisted", func(t *testing.T) {
		api := newFakeAPI(t)
		serveEditWorkflow(api)
		serveActions(api, "t2", 1)
		text, isErr := runTool(t, handleSaveWorkflow, remove)
		for _, w := range []string{"to go ahead, list each in drops_actions_on: in_progress -> done (1 action)", "nothing was saved"} {
			if !isErr || !strings.Contains(text, w) {
				t.Errorf("want an error result containing %q, got (error %v): %s", w, isErr, text)
			}
		}
		// Nothing was listed, so the error has only its missing part.
		for _, w := range []string{"take these off drops_actions_on", "not a transition ID"} {
			if strings.Contains(text, w) {
				t.Errorf("an error for a missing entry alone must not say %q:\n%s", w, text)
			}
		}
		if got := writesOf(api); len(got) != 0 {
			t.Errorf("writes = %v, want none", got)
		}
	})

	t.Run("listed", func(t *testing.T) {
		api := newFakeAPI(t)
		serveEditWorkflow(api)
		serveActions(api, "t2", 1)
		args := map[string]any{"drops_actions_on": []any{"in_progress -> done"}}
		for k, v := range remove {
			args[k] = v
		}
		text, isErr := runTool(t, handleSaveWorkflow, args)
		if isErr {
			t.Fatalf("error result: %s", text)
		}
		got := pairsOf(t, onlyOne(t, api, "PATCH "+testWorkflowRoute))
		want := []string{"open -> in_progress", "in_progress -> blocked", "blocked -> in_progress"}
		if strings.Join(got, "; ") != strings.Join(want, "; ") {
			t.Errorf("transitions = %v, want %v", got, want)
		}
		for _, w := range []string{"removed transition in_progress -> done", "deleted 1 action on in_progress -> done"} {
			if !strings.Contains(text, w) {
				t.Errorf("result lacks %q:\n%s", w, text)
			}
		}
	})
}

func TestSaveWorkflow_DropsListThatOverListsIsRefused(t *testing.T) {
	cases := []struct {
		name  string
		drops []any
	}{
		{"a removed transition without actions", []any{"open -> in_progress"}},
		{"a transition the edit keeps", []any{"in_progress -> blocked"}},
		{"no transition at all", []any{"open -> nowhere"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveEditWorkflow(api)
			serveActions(api, "t1", 0)
			text, isErr := runTool(t, handleSaveWorkflow, map[string]any{
				"workflow":         "Dev",
				"transitions":      []any{map[string]any{"from": "open", "to": "in_progress", "remove": true}},
				"drops_actions_on": tc.drops,
			})
			for _, w := range []string{"take these off drops_actions_on", fmt.Sprint(tc.drops[0])} {
				if !isErr || !strings.Contains(text, w) {
					t.Errorf("want an error result containing %q, got (error %v): %s", w, isErr, text)
				}
			}
			if got := writesOf(api); len(got) != 0 {
				t.Errorf("writes = %v, want none", got)
			}
		})
	}
}

func TestSaveWorkflow_DropsListMatchesDisplayNamesAndArrows(t *testing.T) {
	api := newFakeAPI(t)
	serveEditWorkflow(api)
	serveActions(api, "t2", 1)
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{
		"workflow":         "Dev",
		"transitions":      []any{map[string]any{"from": "In Progress", "to": "Done", "remove": true}},
		"drops_actions_on": []any{"In Progress → Done", "in_progress -> done"},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	onlyOne(t, api, "PATCH "+testWorkflowRoute)
}

// A transition ID in drops_actions_on is refused: the card shows the entries
// as given, and an ID tells the user nothing about what loses its actions.
func TestSaveWorkflow_DropsListRefusesATransitionID(t *testing.T) {
	api := newFakeAPI(t)
	serveEditWorkflow(api)
	serveActions(api, "t2", 1)
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{
		"workflow":         "Dev",
		"transitions":      []any{map[string]any{"from": "in_progress", "to": "done", "remove": true}},
		"drops_actions_on": []any{"t2"},
	})
	for _, w := range []string{"nothing was saved", `"t2"`, `"from -> to"`} {
		if !isErr || !strings.Contains(text, w) {
			t.Errorf("want an error result containing %q, got (error %v): %s", w, isErr, text)
		}
	}
	if got := writesOf(api); len(got) != 0 {
		t.Errorf("writes = %v, want none", got)
	}
}

func TestSaveWorkflow_RemovedStatusTakesItsActionedTransitions(t *testing.T) {
	remove := func(extra map[string]any) map[string]any {
		args := map[string]any{"workflow": "Dev", "statuses": []any{map[string]any{"name": "blocked", "remove": true}}}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	serve := func(t *testing.T) *fakeAPI {
		api := newFakeAPI(t)
		serveEditWorkflow(api)
		serveActions(api, "t3", 2)
		serveActions(api, "t4", 0)
		return api
	}

	t.Run("unlisted", func(t *testing.T) {
		api := serve(t)
		text, isErr := runTool(t, handleSaveWorkflow, remove(nil))
		if !isErr || !strings.Contains(text, "in_progress -> blocked (2 actions)") {
			t.Errorf("want an error naming in_progress -> blocked (2 actions), got (error %v): %s", isErr, text)
		}
		if strings.Contains(text, "blocked -> in_progress") {
			t.Errorf("the error names blocked -> in_progress, which has no actions: %s", text)
		}
		if got := writesOf(api); len(got) != 0 {
			t.Errorf("writes = %v, want none", got)
		}
	})

	t.Run("listed", func(t *testing.T) {
		api := serve(t)
		text, isErr := runTool(t, handleSaveWorkflow, remove(map[string]any{"drops_actions_on": []any{"in_progress -> blocked"}}))
		if isErr {
			t.Fatalf("error result: %s", text)
		}
		patch := onlyOne(t, api, "PATCH "+testWorkflowRoute)
		if got, want := strings.Join(statusNamesOf(t, patch), ", "), "open, in_progress, done"; got != want {
			t.Errorf("statuses = %s, want %s", got, want)
		}
		if got, want := strings.Join(pairsOf(t, patch), "; "), "open -> in_progress; in_progress -> done"; got != want {
			t.Errorf("transitions = %s, want %s", got, want)
		}
		for _, w := range []string{"removed status blocked", "removed transition in_progress -> blocked",
			"removed transition blocked -> in_progress", "deleted 2 actions on in_progress -> blocked"} {
			if !strings.Contains(text, w) {
				t.Errorf("result lacks %q:\n%s", w, text)
			}
		}
	})
}

func TestSaveWorkflow_EditRefusesNoTodoFirst(t *testing.T) {
	cases := []struct {
		name   string
		status map[string]any
	}{
		{"done moved to the top", map[string]any{"name": "done", "position": 0}},
		{"open removed", map[string]any{"name": "open", "remove": true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveEditWorkflow(api)
			text, isErr := runTool(t, handleSaveWorkflow, map[string]any{"workflow": "Dev", "statuses": []any{tc.status}})
			wantRefusedBeforeWriting(t, api, text, isErr, "must be of category todo")
		})
	}
}

func TestSaveWorkflow_EditRefusesWhatIsNotThere(t *testing.T) {
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"remove status nope", map[string]any{"statuses": []any{map[string]any{"name": "nope", "remove": true}}}, `no status "nope"`},
		{"remove transition open -> done", map[string]any{"transitions": []any{map[string]any{"from": "open", "to": "done", "remove": true}}}, "no transition open -> done"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveEditWorkflow(api)
			tc.args["workflow"] = "Dev"
			text, isErr := runTool(t, handleSaveWorkflow, tc.args)
			wantRefusedBeforeWriting(t, api, text, isErr, tc.want)
		})
	}
}

// An edit that the workflow refuses is refused before any action read or
// write.
func TestSaveWorkflow_EditRefusesBadChanges(t *testing.T) {
	st := func(fields map[string]any) map[string]any {
		return map[string]any{"workflow": "Dev", "statuses": []any{fields}}
	}
	st2 := func(sts ...any) map[string]any { return map[string]any{"workflow": "Dev", "statuses": sts} }
	tr := func(trs ...any) map[string]any { return map[string]any{"workflow": "Dev", "transitions": trs} }
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"new status without category", st(map[string]any{"name": "review", "display_name": "Review"}), "a new status needs category"},
		{"new status without display_name", st(map[string]any{"name": "review", "category": "in_progress"}), "a new status needs display_name"},
		{"empty display_name on an existing status", st(map[string]any{"name": "done", "display_name": " "}), "display_name can't be empty"},
		{"position past the end", st(map[string]any{"name": "done", "position": 4}), "position 4 is out of range"},
		{"transition to an unknown status", tr(map[string]any{"from": "open", "to": "review"}), `to "review" is not a status`},
		{"transition to a removed status", map[string]any{"workflow": "Dev",
			"statuses":    []any{map[string]any{"name": "blocked", "remove": true}},
			"transitions": []any{map[string]any{"from": "open", "to": "blocked"}}}, `to "blocked" is not a status`},
		{"pair listed twice", tr(map[string]any{"from": "open", "to": "done"}, map[string]any{"from": "Open", "to": "Done"}), "open -> done is listed twice"},
		{"nothing changes", map[string]any{"workflow": "Dev", "name": "Dev", "statuses": []any{map[string]any{"name": "done", "category": "done"}}}, "nothing to change"},
		{"two moves to one position", st2(map[string]any{"name": "done", "position": 1}, map[string]any{"name": "blocked", "position": 1}), "position 1 is given twice"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveEditWorkflow(api)
			text, isErr := runTool(t, handleSaveWorkflow, tc.args)
			wantRefusedBeforeWriting(t, api, text, isErr, tc.want)
		})
	}
}

// Each moved status lands at the position it was given, whatever the order of
// the moves: on [open, in_progress, blocked, done], done to 1 then open to 2
// would, one after the other, leave done at 0.
func TestSaveWorkflow_EditMovesLandAtTheirPositions(t *testing.T) {
	api := newFakeAPI(t)
	serveEditWorkflow(api)
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{
		"workflow": "Dev",
		"statuses": []any{
			map[string]any{"name": "done", "position": 1},
			map[string]any{"name": "open", "position": 2},
			map[string]any{"name": "in_progress", "category": "todo"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	patch := onlyOne(t, api, "PATCH "+testWorkflowRoute)
	if got, want := strings.Join(statusNamesOf(t, patch), ", "), "in_progress, done, open, blocked"; got != want {
		t.Errorf("statuses = %s, want %s", got, want)
	}
	for _, w := range []string{"changed status done: position 1", "changed status open: position 2"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestSaveWorkflow_EditRefusesAProjectWorkflow(t *testing.T) {
	api := newFakeAPI(t)
	serveEditWorkflow(api)
	detail := editWorkflowDetail()
	detail["project_id"] = "p1"
	api.data("GET "+testWorkflowRoute, detail)
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{
		"workflow":    "Dev",
		"transitions": []any{map[string]any{"from": "in_progress", "to": "done", "remove": true}},
	})
	wantRefusedBeforeWriting(t, api, text, isErr, "a project workflow")
}

func TestSaveWorkflow_EditRenameRefusesATakenName(t *testing.T) {
	api := newFakeAPI(t)
	serveEditWorkflow(api)
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{"workflow": "Dev", "name": "other"})
	wantRefusedBeforeWriting(t, api, text, isErr, `"other" is taken`)
}

// A rename that only changes the case of the workflow's own name is not taken.
func TestSaveWorkflow_EditRenameKeepsItsOwnName(t *testing.T) {
	api := newFakeAPI(t)
	serveEditWorkflow(api)
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{"workflow": "Dev", "name": "DEV"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	patch := onlyOne(t, api, "PATCH "+testWorkflowRoute)
	if got := bodyOf(t, patch)["name"]; got != "DEV" {
		t.Errorf("name = %v, want DEV", got)
	}
	// The PATCH always carries both full lists: statuses without transitions
	// would replace the transitions with none.
	if got := len(statusNamesOf(t, patch)); got != 4 {
		t.Errorf("%d statuses sent, want all 4", got)
	}
	if got := len(pairsOf(t, patch)); got != 4 {
		t.Errorf("%d transitions sent, want all 4", got)
	}
}

func TestSaveWorkflow_EditReportsWhatItAddedAndRemoved(t *testing.T) {
	api := newFakeAPI(t)
	serveEditWorkflow(api)
	serveActions(api, "t1", 0)
	text, isErr := runTool(t, handleSaveWorkflow, map[string]any{
		"workflow":    "Dev",
		"statuses":    []any{map[string]any{"name": "review", "display_name": "Review", "category": "in_progress"}},
		"transitions": []any{map[string]any{"from": "open", "to": "in_progress", "remove": true}},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, w := range []string{"updated workflow Dev", "added status review", "removed transition open -> in_progress"} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
	if strings.Contains(text, "deleted") {
		t.Errorf("result reports deleted actions where there were none:\n%s", text)
	}
}

func TestSaveWorkflow_EditNonAdminIsRefused(t *testing.T) {
	edit := map[string]any{"workflow": "Dev", "transitions": []any{map[string]any{"from": "in_progress", "to": "done", "remove": true}}, "drops_actions_on": []any{"in_progress -> done"}}
	cases := []struct {
		name   string
		refuse func(api *fakeAPI)
	}{
		{"the list", func(api *fakeAPI) { api.fails("GET "+testWorkflowsRoute, 403, "forbidden") }},
		{"the workflow", func(api *fakeAPI) { api.fails("GET "+testWorkflowRoute, 403, "forbidden") }},
		{"the actions", func(api *fakeAPI) { api.fails("GET "+testWorkflowRoute+"/transitions/t2/actions", 403, "forbidden") }},
		{"the PATCH", func(api *fakeAPI) { api.fails("PATCH "+testWorkflowRoute, 403, "forbidden") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			serveEditWorkflow(api)
			serveActions(api, "t2", 1)
			tc.refuse(api)
			text, isErr := runTool(t, handleSaveWorkflow, edit)
			if !isErr || !strings.Contains(text, "needs a system admin") {
				t.Errorf("want a system admin refusal, got (error %v): %s", isErr, text)
			}
			// A refused read fails closed: the edit is not sent on what was read so far.
			if got := writesOf(api); tc.name != "the PATCH" && len(got) != 0 {
				t.Errorf("writes after a refused read = %v, want none", got)
			}
		})
	}
}
