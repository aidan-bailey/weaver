package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const testActionsRoute = "/api/v1/admin/workflows/wf1/transitions/t1/actions"

// serveTransitionWorkflow answers the workflow list and workflow wf1
// ("Default": open -> in_progress is t1, in_progress -> done is t2).
func serveTransitionWorkflow(api *fakeAPI) {
	api.data("GET /api/v1/admin/workflows", []map[string]any{
		{"id": "wf1", "name": "Default", "is_default": true},
		{"id": "wf2", "name": "Support"},
	})
	api.data("GET /api/v1/admin/workflows/wf1", map[string]any{
		"id": "wf1", "name": "Default",
		"statuses": []map[string]any{
			{"name": "open", "display_name": "Open", "category": "todo"},
			{"name": "in_progress", "display_name": "In Progress", "category": "in_progress"},
			{"name": "done", "display_name": "Done", "category": "done"},
		},
		"transitions": []map[string]any{
			{"id": "t1", "from_status": "open", "to_status": "in_progress"},
			{"id": "t2", "from_status": "in_progress", "to_status": "done"},
		},
	})
}

// writesOf returns every request that is not a GET.
func writesOf(api *fakeAPI) []string {
	var out []string
	for _, r := range api.requests() {
		if !strings.HasPrefix(r, "GET ") {
			out = append(out, r)
		}
	}
	return out
}

func TestSaveTransitionActions_CreatesUpdatesAndReorders(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	api.data("POST "+testActionsRoute, map[string]any{"id": "a2", "transition_id": "t1", "action_type": "start_session", "enabled": true})
	api.data("PATCH "+testActionsRoute+"/a1", map[string]any{"id": "a1", "transition_id": "t1", "action_type": "prompt_session"})
	api.data("PUT "+testActionsRoute+"/order", []map[string]any{{"id": "a2"}, {"id": "a1"}})

	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow":   "default",
		"transition": "open -> in_progress",
		"actions": []any{
			map[string]any{"action_type": "start_session", "prompt": "Start {{display_id}}", "context_fields": []any{"description"}},
			map[string]any{"id": "a1", "enabled": false, "prompt": ""},
		},
		"order": []any{"a2", "a1"},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	want := []string{"POST " + testActionsRoute, "PATCH " + testActionsRoute + "/a1", "PUT " + testActionsRoute + "/order"}
	if got := writesOf(api); !slices.Equal(got, want) {
		t.Errorf("writes = %v, want %v", got, want)
	}
	wantJSONBody(t, onlyOne(t, api, "POST "+testActionsRoute), map[string]any{"action_type": "start_session", "prompt": "Start {{display_id}}", "context_fields": []string{"description"}})
	wantJSONBody(t, onlyOne(t, api, "PATCH "+testActionsRoute+"/a1"), map[string]any{"enabled": false, "prompt": ""})
	wantJSONBody(t, onlyOne(t, api, "PUT "+testActionsRoute+"/order"), map[string]any{"action_ids": []string{"a2", "a1"}})
	for _, w := range []string{
		"Done: 3 of 3", "Default: open -> in_progress: created action a2 (start_session)",
		"updated action a1 (enabled, prompt)", "actions run in the order a2, a1",
	} {
		if !strings.Contains(text, w) {
			t.Errorf("result lacks %q:\n%s", w, text)
		}
	}
}

func TestSaveTransitionActions_CreatesARunAgentAction(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	api.data("POST "+testActionsRoute, map[string]any{"id": "a9", "transition_id": "t1", "action_type": "run_agent", "agent": "designer", "prompt": "Design {{title}}", "enabled": true})

	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow":   "default",
		"transition": "open -> in_progress",
		"actions": []any{
			map[string]any{"action_type": "run_agent", "agent": "designer", "prompt": "Design {{title}}"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantJSONBody(t, onlyOne(t, api, "POST "+testActionsRoute), map[string]any{"action_type": "run_agent", "agent": "designer", "prompt": "Design {{title}}"})
	if want := "created action a9 (run_agent)"; !strings.Contains(text, want) {
		t.Errorf("result lacks %q:\n%s", want, text)
	}
}

func TestSaveTransitionActions_RefusesANonStringAgent(t *testing.T) {
	api := newFakeAPI(t)
	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "default", "transition": "open -> in_progress",
		"actions": []any{map[string]any{"action_type": "run_agent", "agent": 3, "prompt": "go"}},
	})
	if !isErr || !strings.Contains(text, "agent must be a string") {
		t.Errorf("got isErr=%v %q, want the agent type error", isErr, text)
	}
	if got := api.requests(); len(got) != 0 {
		t.Errorf("requests = %v, want none", got)
	}
}

func TestSaveTransitionActions_RefusesANonStringSkillName(t *testing.T) {
	api := newFakeAPI(t)
	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "default", "transition": "open -> in_progress",
		"actions": []any{map[string]any{"action_type": "run_agent", "agent": "assistant", "skill_name": 3}},
	})
	if !isErr || !strings.Contains(text, "skill_name must be a string") {
		t.Errorf("got isErr=%v %q, want the skill_name type error", isErr, text)
	}
	if got := api.requests(); len(got) != 0 {
		t.Errorf("requests = %v, want none", got)
	}
}

func TestSaveTransitionActions_SendsAllowHomeRepoOnlyWhenGiven(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	api.data("POST "+testActionsRoute, map[string]any{"id": "a2", "transition_id": "t1", "action_type": "start_session"})
	api.data("PATCH "+testActionsRoute+"/a1", map[string]any{"id": "a1", "transition_id": "t1", "action_type": "start_session"})

	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "default", "transition": "t1",
		"actions": []any{
			map[string]any{"action_type": "start_session", "prompt": "go", "allow_home_repo": true},
			map[string]any{"id": "a1", "enabled": false},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantJSONBody(t, onlyOne(t, api, "POST "+testActionsRoute), map[string]any{"action_type": "start_session", "prompt": "go", "allow_home_repo": true})
	wantJSONBody(t, onlyOne(t, api, "PATCH "+testActionsRoute+"/a1"), map[string]any{"enabled": false})

	if text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "default", "transition": "t1",
		"actions": []any{map[string]any{"id": "a1", "allow_home_repo": "yes"}},
	}); !isErr {
		t.Errorf("a non-boolean allow_home_repo was accepted: %s", text)
	}
}

func TestSaveTransitionActions_SendsContinueBranchOnlyWhenGiven(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	api.data("POST "+testActionsRoute, map[string]any{"id": "a2", "transition_id": "t1", "action_type": "start_session"})
	api.data("PATCH "+testActionsRoute+"/a1", map[string]any{"id": "a1", "transition_id": "t1", "action_type": "start_session"})

	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "default", "transition": "t1",
		"actions": []any{
			map[string]any{"action_type": "start_session", "prompt": "go", "skill_name": "implement", "continue_branch": true},
			map[string]any{"id": "a1", "enabled": false},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantJSONBody(t, onlyOne(t, api, "POST "+testActionsRoute), map[string]any{"action_type": "start_session", "prompt": "go", "skill_name": "implement", "continue_branch": true})
	wantJSONBody(t, onlyOne(t, api, "PATCH "+testActionsRoute+"/a1"), map[string]any{"enabled": false})

	if text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "default", "transition": "t1",
		"actions": []any{map[string]any{"id": "a1", "continue_branch": "yes"}},
	}); !isErr {
		t.Errorf("a non-boolean continue_branch was accepted: %s", text)
	}
}

func TestSaveTransitionActions_TransitionByIDOrDisplayName(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	route := "/api/v1/admin/workflows/wf1/transitions/t2/actions/order"
	api.data("PUT "+route, []map[string]any{})
	for _, ref := range []string{"t2", "In Progress → Done"} {
		if text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{"workflow": "wf1", "transition": ref, "order": []any{"a"}}); isErr {
			t.Errorf("transition %q: %s", ref, text)
		}
	}
	if n := len(api.sent("PUT " + route)); n != 2 {
		t.Errorf("reordered t2 %d times, want 2", n)
	}
}

func TestSaveTransitionActions_UnknownTransitionListsThem(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{"workflow": "Default", "transition": "open -> done", "order": []any{"a"}})
	if !isErr || !strings.Contains(text, "open -> in_progress (id t1)") || !strings.Contains(text, "in_progress -> done (id t2)") {
		t.Errorf("want an error listing the transitions, got %v: %s", isErr, text)
	}
	text, isErr = runTool(t, handleSaveTransitionActions, map[string]any{"workflow": "Nope", "transition": "t1", "order": []any{"a"}})
	if !isErr || !strings.Contains(text, "Default") {
		t.Errorf("want an error listing the workflows, got %v: %s", isErr, text)
	}
}

// A transition named through a display name two statuses share is refused
// before any write instead of being read as the first transition that fits.
func TestSaveTransitionActions_RefusesASharedDisplayName(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	api.data("GET /api/v1/admin/workflows/wf1", map[string]any{
		"id": "wf1", "name": "Default",
		"statuses": []map[string]any{
			{"name": "open", "display_name": "Open", "category": "todo"},
			{"name": "in_review", "display_name": "Review", "category": "in_progress"},
			{"name": "qa_review", "display_name": "Review", "category": "in_progress"},
			{"name": "done", "display_name": "Done", "category": "done"},
		},
		"transitions": []map[string]any{
			{"id": "t1", "from_status": "in_review", "to_status": "done"},
			{"id": "t2", "from_status": "qa_review", "to_status": "done"},
		},
	})
	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{"workflow": "Default", "transition": "Review -> done", "order": []any{"a"}})
	want := `"Review" is the display name of several statuses (in_review, qa_review): give the status name`
	if !isErr || !strings.Contains(text, want) {
		t.Errorf("want an error result containing %q, got (error %v): %s", want, isErr, text)
	}
	if got := writesOf(api); len(got) != 0 {
		t.Errorf("writes = %v, want none", got)
	}
}

func TestSaveTransitionActions_403SaysItNeedsASystemAdmin(t *testing.T) {
	api := newFakeAPI(t)
	api.fails("GET /api/v1/admin/workflows", http.StatusForbidden, "forbidden")
	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{"workflow": "Default", "transition": "t1", "order": []any{"a"}})
	if !isErr || !strings.Contains(text, "system admin") {
		t.Errorf("listing: want a system-admin error, got %v: %s", isErr, text)
	}

	api = newFakeAPI(t)
	serveTransitionWorkflow(api)
	api.fails("POST "+testActionsRoute, http.StatusForbidden, "forbidden")
	text, isErr = runTool(t, handleSaveTransitionActions, map[string]any{"workflow": "Default", "transition": "t1", "actions": []any{map[string]any{"action_type": "end_session"}}})
	if !isErr || !strings.Contains(text, "FAILED actions[0] (new end_session): this needs a system admin") {
		t.Errorf("writing: want a system-admin failure, got %v: %s", isErr, text)
	}
}

func TestSaveTransitionActions_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	api.on("PATCH "+testActionsRoute+"/a1", func(w http.ResponseWriter, _ *http.Request) {
		writeAPIError(w, http.StatusBadRequest, "only one action may post its output")
	})
	api.data("PATCH "+testActionsRoute+"/a2", map[string]any{"id": "a2"})
	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "Default", "transition": "t1",
		"actions": []any{map[string]any{"id": "a1", "post_output_as_comment": true}, map[string]any{"id": "a2", "session_policy": "new"}},
	})
	if isErr || !strings.Contains(text, "Done: 1 of 2") || !strings.Contains(text, "FAILED action a1: only one action may post its output") {
		t.Errorf("want one failure and one success, got %v: %s", isErr, text)
	}
}

func TestSaveTransitionActions_RefusesMalformedCallsBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	base := func(extra map[string]any) map[string]any {
		args := map[string]any{"workflow": "Default", "transition": "t1"}
		for k, v := range extra {
			args[k] = v
		}
		return args
	}
	cases := map[string]map[string]any{
		"no workflow":             {"transition": "t1", "order": []any{"a"}},
		"no transition":           {"workflow": "Default", "order": []any{"a"}},
		"nothing to do":           base(nil),
		"create sans action_type": base(map[string]any{"actions": []any{map[string]any{"prompt": "x"}}}),
		"update changing nothing": base(map[string]any{"actions": []any{map[string]any{"id": "a1"}}}),
		"id not a string":         base(map[string]any{"actions": []any{map[string]any{"id": 5, "enabled": true}}}),
		"context_fields a string": base(map[string]any{"actions": []any{map[string]any{"id": "a1", "context_fields": "title"}}}),
		"enabled not a boolean":   base(map[string]any{"actions": []any{map[string]any{"id": "a1", "enabled": "yes"}}}),
		"empty order id":          base(map[string]any{"order": []any{"a", ""}}),
		"order not strings":       base(map[string]any{"order": []any{"a", 2}}),
		"over the target limit":   base(map[string]any{"order": make([]any, maxTargets+1)}),
	}
	cases["over the target limit"]["order"] = func() []any {
		ids := make([]any, maxTargets+1)
		for i := range ids {
			ids[i] = "a"
		}
		return ids
	}()
	for name, args := range cases {
		if text, isErr := runTool(t, handleSaveTransitionActions, args); !isErr {
			t.Errorf("%s: want a refusal, got %s", name, text)
		}
	}
	if got := api.requests(); len(got) != 0 {
		t.Errorf("malformed calls made requests: %v", got)
	}
}

func TestSaveTransitionActions_DescriptionCarriesThePromptGrammar(t *testing.T) {
	if d := saveTransitionActionsTool(setFull).Description; !strings.Contains(d, promptGrammarSentence) {
		t.Errorf("description lacks the prompt grammar sentence:\n%s", d)
	}
}

// skill_name applies to start_session and run_agent alike, so the hint that it
// names a shared skill without a slash belongs to the property, and the
// start_session clause does not repeat it.
func TestSaveTransitionActions_SkillNamePropertyCarriesNoSlash(t *testing.T) {
	tool := saveTransitionActionsTool(setFull)
	var schema struct {
		Properties struct {
			Actions struct {
				Items struct {
					Properties map[string]struct {
						Description string `json:"description"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"actions"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(tool.RawInputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Properties.Actions.Items.Properties["skill_name"].Description; !strings.Contains(got, "no slash") {
		t.Errorf("skill_name description = %q, want it to say \"no slash\"", got)
	}
	if strings.Contains(tool.Description, "no slash") {
		t.Errorf("the start_session clause still carries the hint:\n%s", tool.Description)
	}
	if !strings.Contains(tool.Description, "may post its output as a comment") {
		t.Errorf("description does not say what commenting means:\n%s", tool.Description)
	}
}

// A start_session's agent travels as run_agent's does: sent when given, and ""
// is sent too, which clears it on an update.
func TestSaveTransitionActions_SendsAStartSessionsAgentOnlyWhenGiven(t *testing.T) {
	api := newFakeAPI(t)
	serveTransitionWorkflow(api)
	api.data("POST "+testActionsRoute, map[string]any{"id": "a2", "transition_id": "t1", "action_type": "start_session"})
	api.data("PATCH "+testActionsRoute+"/a1", map[string]any{"id": "a1", "transition_id": "t1", "action_type": "start_session"})
	api.data("PATCH "+testActionsRoute+"/a3", map[string]any{"id": "a3", "transition_id": "t1", "action_type": "start_session"})

	text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "default", "transition": "t1",
		"actions": []any{
			map[string]any{"action_type": "start_session", "prompt": "go", "agent": "reviewer"},
			map[string]any{"id": "a1", "enabled": false},
			map[string]any{"id": "a3", "agent": ""},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	wantJSONBody(t, onlyOne(t, api, "POST "+testActionsRoute), map[string]any{"action_type": "start_session", "prompt": "go", "agent": "reviewer"})
	wantJSONBody(t, onlyOne(t, api, "PATCH "+testActionsRoute+"/a1"), map[string]any{"enabled": false})
	wantJSONBody(t, onlyOne(t, api, "PATCH "+testActionsRoute+"/a3"), map[string]any{"agent": ""})

	api2 := newFakeAPI(t)
	serveTransitionWorkflow(api2)
	api2.data("POST "+testActionsRoute, map[string]any{"id": "a4", "transition_id": "t1", "action_type": "start_session"})
	if text, isErr := runTool(t, handleSaveTransitionActions, map[string]any{
		"workflow": "default", "transition": "t1",
		"actions": []any{map[string]any{"action_type": "start_session", "prompt": "go"}},
	}); isErr {
		t.Fatalf("error result: %s", text)
	}
	wantJSONBody(t, onlyOne(t, api2, "POST "+testActionsRoute), map[string]any{"action_type": "start_session", "prompt": "go"})
}
