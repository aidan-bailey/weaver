package main

import (
	"net/http"
	"strings"
	"testing"
)

const (
	gwEngineering      = "0198f1a0-aaaa-7000-8000-0000000000e1"
	gwSupport          = "0198f1a0-aaaa-7000-8000-0000000000e2"
	gwTransOne         = "0198f1a0-bbbb-7000-8000-0000000000f1"
	gwTransTwo         = "0198f1a0-bbbb-7000-8000-0000000000f2"
	gwAction           = "0198f1a0-cccc-7000-8000-0000000000a1"
	gwStartSkillAction = "0198f1a0-cccc-7000-8000-0000000000a4"
	gwSkillAction      = "0198f1a0-cccc-7000-8000-0000000000a2"
	gwPromptAction     = "0198f1a0-cccc-7000-8000-0000000000a3"
)

var gwStatuses = []map[string]any{
	{"id": "s1", "name": "open", "display_name": "Open", "category": "todo"},
	{"id": "s2", "name": "doing", "display_name": "Doing", "category": "in_progress"},
	{"id": "s3", "name": "done", "display_name": "Done", "category": "done"},
}

var gwOptions = map[string]any{
	"action_types": []map[string]any{
		{"type": "start_session", "session_policies": []string{"new", "reuse_or_new"}, "prompt_required": true},
		{"type": "end_session", "session_policies": []string{"end"}, "prompt_required": false},
		{"type": "run_agent", "session_policies": []string{"item_chat"}, "prompt_required": false, "agent_required": true},
	},
	"context_fields": []string{"title", "comments"}, "placeholders": []string{"title", "display_id"}, "prompt_max_length": 20000,
	"agents": []map[string]any{
		{"key": "assistant", "name": "Assistant", "unattended_rule": "standard"},
		{"key": "designer", "name": "Designer", "unattended_rule": "read_only"},
	},
}

// gwServe registers the workflow list, Engineering (a system workflow with two
// transitions, the first with one action) and Support (a project workflow).
func gwServe(api *fakeAPI, prompt string) {
	api.data("GET /api/v1/admin/workflows", []map[string]any{
		{"id": gwEngineering, "name": "Engineering", "is_default": true, "statuses": gwStatuses},
		{"id": gwSupport, "name": "Support", "project_id": "p1", "statuses": gwStatuses[:1]},
	})
	api.data("GET /api/v1/admin/workflows/"+gwEngineering, map[string]any{
		"id": gwEngineering, "name": "Engineering", "is_default": true, "statuses": gwStatuses,
		"transitions": []map[string]any{
			{"id": gwTransOne, "from_status": "open", "to_status": "doing"},
			{"id": gwTransTwo, "from_status": "doing", "to_status": "done", "name": "Finish"},
		},
	})
	api.data("GET /api/v1/admin/workflows/"+gwSupport, map[string]any{
		"id": gwSupport, "name": "Support", "project_id": "p1", "statuses": gwStatuses[:1],
		"transitions": []map[string]any{{"id": "t-p", "from_status": "open", "to_status": "open"}},
	})
	api.data("GET /api/v1/admin/workflows/"+gwEngineering+"/transitions/"+gwTransOne+"/actions", []map[string]any{
		{"id": gwAction, "transition_id": gwTransOne, "action_type": "start_session", "prompt": prompt, "context_fields": []string{"title"},
			"session_policy": "reuse_or_new", "post_output_as_comment": true, "allow_home_repo": true, "enabled": true, "position": 0},
		{"id": gwSkillAction, "transition_id": gwTransOne, "action_type": "run_agent", "agent": "assistant", "prompt": nil, "context_fields": []string{},
			"session_policy": "item_chat", "skill_name": "triage", "post_output_as_comment": false, "enabled": true, "position": 1},
		{"id": gwPromptAction, "transition_id": gwTransOne, "action_type": "run_agent", "agent": "designer", "prompt": "Design {{title}}", "context_fields": []string{},
			"session_policy": "item_chat", "skill_name": nil, "post_output_as_comment": false, "enabled": true, "position": 2},
		{"id": gwStartSkillAction, "transition_id": gwTransOne, "action_type": "start_session", "prompt": "Go", "context_fields": []string{},
			"session_policy": "new", "skill_name": "implement", "post_output_as_comment": false, "allow_home_repo": false, "continue_branch": true, "enabled": true, "position": 3},
	})
	api.data("GET /api/v1/admin/workflows/"+gwEngineering+"/transitions/"+gwTransTwo+"/actions", []map[string]any{})
	api.data("GET /api/v1/admin/workflows/transition-action-options", gwOptions)
}

func TestGetWorkflows_WithoutArgumentsListsEveryWorkflowWithItsStatuses(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/admin/workflows", []map[string]any{
		{"id": "wf-1", "name": "Engineering", "is_default": true, "statuses": gwStatuses},
		{"id": "wf-2", "name": "Support", "statuses": gwStatuses[2:]},
		{"id": "wf-3", "name": "engineering", "project_id": "p1", "statuses": gwStatuses[:1]},
	})
	text, isErr := runTool(t, handleGetWorkflows, map[string]any{})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"- **Engineering** (id wf-1) (default)", "  - open (Open, todo)", "  - doing (Doing, in_progress)",
		"- **Support**\n  - done (Done, done)", "- **engineering** (id wf-3) (project workflow)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "wf-2") {
		t.Errorf("a unique name needs no ID:\n%s", text)
	}
}

func TestGetWorkflows_ByNameReadsTransitionsActionsAndTheRulesOnce(t *testing.T) {
	api := newFakeAPI(t)
	prompt := "Work on {{display_id}}:\n```\nmake test\n```"
	gwServe(api, prompt)
	text, isErr := runTool(t, handleGetWorkflows, map[string]any{"workflows": []string{"engineering", "Support"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"## Engineering", "The default workflow.", "- open (Open, todo)",
		"#### open → doing\n\nTransition ID: " + gwTransOne, "#### doing → done\n\nTransition ID: " + gwTransTwo, "Name: Finish",
		"- Action " + gwAction + ": start_session, session policy reuse_or_new", "may run in the home repository: true", "````\n" + prompt + "\n````", "No actions",
		"## Support", "A project workflow: actions can't attach to it",
		"start_session: new, reuse_or_new", "end_session: end (prompt optional)",
		"run_agent: item_chat (prompt optional) (agent required)",
		"Action " + gwSkillAction + ": run_agent, agent assistant, skill /triage",
		"Action " + gwStartSkillAction + ": start_session, session policy new, skill /implement", "continues the item's branch: true",
		"Action " + gwPromptAction + ": run_agent, agent designer, enabled",
		"Agents a move may run: assistant (Assistant, standard), designer (Designer, read_only)",
		"Prompt limit: 20000 characters",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if n := strings.Count(text, "## Rules"); n != 1 {
		t.Errorf("the rules print %d times, want once:\n%s", n, text)
	}
	// The prompt-only action names no skill: its line has no skill part at all.
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "Action "+gwPromptAction+":") && strings.Contains(line, "skill /") {
			t.Errorf("the prompt-only action prints a skill part: %q", line)
		}
	}
	if n := strings.Count(text, "may run in the home repository"); n != 2 {
		t.Errorf("the home-repository switch prints %d times, want twice (the two start_session actions only):\n%s", n, text)
	}
	if n := strings.Count(text, "continues the item's branch"); n != 2 {
		t.Errorf("the branch switch prints %d times, want twice (the two start_session actions only):\n%s", n, text)
	}
	if n := len(api.sent("GET /api/v1/admin/workflows/" + gwEngineering + "/transitions/")); n != 2 {
		t.Errorf("read %d transitions' actions, want 2 (none for the project workflow)", n)
	}
}

func TestGetWorkflows_ByIDSkipsTheList(t *testing.T) {
	api := newFakeAPI(t)
	gwServe(api, "Go")
	text, isErr := runTool(t, handleGetWorkflows, map[string]any{"workflows": []string{gwSupport}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(api.sent("GET /api/v1/admin/workflows/transition-action-options")) != 0 || strings.Contains(text, "## Rules") {
		t.Errorf("a project workflow alone needs no rules:\n%s", text)
	}
	for _, c := range api.sent("GET /api/v1/admin/workflows") {
		if c.Path == "/api/v1/admin/workflows" {
			t.Errorf("an ID needs no list lookup")
		}
	}
}

func TestGetWorkflows_ForbiddenSaysItNeedsASystemAdmin(t *testing.T) {
	api := newFakeAPI(t)
	api.fails("GET /api/v1/admin/workflows", http.StatusForbidden, "admin access required")
	api.fails("GET /api/v1/admin/workflows/"+gwEngineering, http.StatusForbidden, "admin access required")
	for _, args := range []map[string]any{{}, {"workflows": []string{"Engineering"}}, {"workflows": []string{gwEngineering}}} {
		text, isErr := runTool(t, handleGetWorkflows, args)
		if !isErr || !strings.Contains(text, "needs a system administrator") || !strings.Contains(text, "HTTP 403") {
			t.Errorf("%v: want the admin error, got %v: %s", args, isErr, text)
		}
	}
}

func TestGetWorkflows_UnknownOrAmbiguousNames(t *testing.T) {
	api := newFakeAPI(t)
	gwServe(api, "Go")
	text, isErr := runTool(t, handleGetWorkflows, map[string]any{"workflows": []string{"Ops"}})
	if !isErr || !strings.Contains(text, `no workflow "Ops". There are: Engineering, Support (project workflow)`) {
		t.Errorf("want the candidates, got %v: %s", isErr, text)
	}

	api2 := newFakeAPI(t)
	api2.data("GET /api/v1/admin/workflows", []map[string]any{
		{"id": "wf-1", "name": "Engineering"}, {"id": "wf-2", "name": "Engineering", "project_id": "p1"},
	})
	text, isErr = runTool(t, handleGetWorkflows, map[string]any{"workflows": []string{"Engineering"}})
	if !isErr || !strings.Contains(text, "matches several") || !strings.Contains(text, "id wf-2") {
		t.Errorf("want the ambiguous candidates with IDs, got %v: %s", isErr, text)
	}
}

// A type that needs an agent with no agent runnable says "none"; options with
// no such type print no agents line.
func TestFormatActionRules_SaysWhenNoAgentIsRunnable(t *testing.T) {
	rules := func(agentRequired bool) string {
		var sb strings.Builder
		formatActionRules(&sb, &TransitionActionOptions{
			ActionTypes: []TransitionActionTypeRule{{Type: "run_agent", SessionPolicies: []string{"item_chat"}, AgentRequired: agentRequired}},
		})
		return sb.String()
	}
	if got := rules(true); !strings.Contains(got, "\nAgents a move may run: none\n") {
		t.Errorf("the rules lack the none line:\n%s", got)
	}
	if got := rules(false); strings.Contains(got, "Agents a move may run") {
		t.Errorf("the rules print an agents line though no type needs an agent:\n%s", got)
	}
}

func TestGetWorkflows_PrintsAgentSettings(t *testing.T) {
	statuses := gwStatuses
	t.Run("one workflow", func(t *testing.T) {
		api := newFakeAPI(t)
		api.data("GET /api/v1/admin/workflows", []map[string]any{
			{"id": "wf-1", "name": "Flow", "statuses": statuses, "agent_moves_items": true, "merged_status": "done"},
			{"id": "wf-2", "name": "Plain", "statuses": statuses, "agent_moves_items": false, "merged_status": nil},
		})
		for _, wf := range []struct {
			ref, name string
			moves     bool
			merged    any // the API's merged_status: a status name or null
			want      []string
		}{
			{"wf-1", "Flow", true, "done", []string{"Agent sessions move items: yes", "On merge, items move to: Done (done)"}},
			{"wf-2", "Plain", false, nil, []string{"Agent sessions move items: no", "On merge, items move to: (nothing)"}},
		} {
			ref, want := wf.ref, wf.want
			api.data("GET /api/v1/admin/workflows/"+ref, map[string]any{
				"id": ref, "name": wf.name, "statuses": statuses, "transitions": []any{},
				"agent_moves_items": wf.moves, "merged_status": wf.merged,
			})
			text, isErr := runTool(t, handleGetWorkflows, map[string]any{"workflows": []any{ref}})
			if isErr {
				t.Fatalf("%s: error result: %s", ref, text)
			}
			for _, w := range want {
				if !strings.Contains(text, w) {
					t.Errorf("%s: result lacks %q:\n%s", ref, w, text)
				}
			}
		}
	})
	t.Run("the list marks a workflow whose sessions move items", func(t *testing.T) {
		api := newFakeAPI(t)
		api.data("GET /api/v1/admin/workflows", []map[string]any{
			{"id": "wf-1", "name": "Flow", "statuses": statuses, "agent_moves_items": true, "merged_status": "done"},
			{"id": "wf-2", "name": "Plain", "statuses": statuses},
		})
		text, isErr := runTool(t, handleGetWorkflows, map[string]any{})
		if isErr {
			t.Fatalf("error result: %s", text)
		}
		if !strings.Contains(text, "- **Flow** (agent sessions move items)\n") {
			t.Errorf("result lacks the mark on Flow:\n%s", text)
		}
		if !strings.Contains(text, "- **Plain**\n") {
			t.Errorf("Plain should carry no mark:\n%s", text)
		}
	})
}

func TestFormatTransitionAction_StartSessionWithAgent(t *testing.T) {
	format := func(agent, skill *string) string {
		var sb strings.Builder
		formatTransitionAction(&sb, TransitionAction{
			ID: "a1", ActionType: "start_session", SessionPolicy: "new_session",
			Agent: agent, SkillName: skill, Enabled: true,
		})
		return sb.String()
	}
	key, skill := "reviewer", "implement"
	if got, want := format(&key, nil), "- Action a1: start_session, session policy new_session, agent reviewer, enabled,"; !strings.HasPrefix(got, want) {
		t.Errorf("a start with an agent prints %q, want a prefix %q", got, want)
	}
	if got, want := format(&key, &skill), "- Action a1: start_session, session policy new_session, agent reviewer, skill /implement, enabled,"; !strings.HasPrefix(got, want) {
		t.Errorf("a start with an agent and a skill prints %q, want a prefix %q", got, want)
	}
	// A start with no agent prints as it did before agents could be named.
	if got, want := format(nil, nil), "- Action a1: start_session, session policy new_session, enabled,"; !strings.HasPrefix(got, want) {
		t.Errorf("a start with no agent prints %q, want a prefix %q", got, want)
	}
	if got, want := format(nil, &skill), "- Action a1: start_session, session policy new_session, skill /implement, enabled,"; !strings.HasPrefix(got, want) {
		t.Errorf("a start with a skill prints %q, want a prefix %q", got, want)
	}
}

func TestFormatActionRules_SessionAgents(t *testing.T) {
	rules := func(o TransitionActionOptions) string {
		var sb strings.Builder
		formatActionRules(&sb, &o)
		return sb.String()
	}
	types := []TransitionActionTypeRule{
		{Type: "start_session", SessionPolicies: []string{"new_session"}, AgentOptional: true},
		{Type: "run_agent", SessionPolicies: []string{"item_chat"}, AgentRequired: true},
	}
	got := rules(TransitionActionOptions{
		ActionTypes:   types,
		Agents:        []TransitionActionAgent{{Key: "designer", Name: "Designer", UnattendedRule: "allow"}},
		SessionAgents: []TransitionActionAgent{{Key: "reviewer", Name: "Reviewer"}, {Key: "builder", Name: "Builder"}},
	})
	for _, want := range []string{
		"- start_session: new_session (prompt optional) (agent optional)\n",
		"- run_agent: item_chat (prompt optional) (agent required)\n",
		"\nAgents a move may run: designer (Designer, allow)\nAgents a start may run as: reviewer (Reviewer), builder (Builder)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the rules lack %q:\n%s", want, got)
		}
	}

	// An API that predates session agents prints what it always did.
	old := rules(TransitionActionOptions{
		ActionTypes: []TransitionActionTypeRule{{Type: "start_session", SessionPolicies: []string{"new_session"}}},
	})
	for _, bad := range []string{"agent optional", "Agents a start may run as"} {
		if strings.Contains(old, bad) {
			t.Errorf("rules from an API with no session agents print %q:\n%s", bad, old)
		}
	}
}
