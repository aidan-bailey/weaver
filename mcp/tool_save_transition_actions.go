package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// save_transition_actions: create, change and reorder the agentic actions of
// one transition of a system workflow. The routes are admin-only and not
// namespaced.

func saveTransitionActionsTool(string) mcp.Tool {
	return rawTool("save_transition_actions",
		"Create, change, reorder actions of one system-workflow transition. An action with id changes it, keeping what it omits (an empty prompt or context_fields clears it); one without id is added last. "+
			"action_type: start_session starts a session with prompt, then skill_name's text; prompt_session prompts it; end_session ends it (prompt optional); run_agent runs agent (a get_workflows key) unattended in the item chat, with skill_name and/or prompt. "+
			promptGrammarSentence+". At most one action per transition may post its output as a comment. order runs last. Needs a system admin. A failure doesn't stop the rest; nothing is rolled back.",
		`{"type":"object","required":["workflow","transition"],"properties":{
"workflow":{"type":"string","description":"Name or ID"},
"transition":{"type":"string","description":"Transition ID, or 'from_status -> to_status'"},
"actions":{"type":"array","items":{"type":"object","properties":{
"id":{"type":"string","description":"Omit to create"},
"action_type":{"type":"string"},
"agent":{"type":"string","description":"Key: run_agent's agent, or the one a start_session runs as"},
"session_policy":{"type":"string","description":"Per type: get_workflows' rules"},
"prompt":{"type":"string"},
"skill_name":{"type":"string","description":"Shared skill name, no slash"},
"context_fields":{"type":"array","items":{"type":"string"}},
"post_output_as_comment":{"type":"boolean"},
"allow_home_repo":{"type":"boolean","description":"start_session only: for an item with no or several repos, use the project's home one; not if the work needs the item's own."},
"continue_branch":{"type":"boolean","description":"start_session only: continue the item's earlier branch and take over its open pull request, not a new branch."},
"enabled":{"type":"boolean"}}}},
"order":{"type":"array","items":{"type":"string"},"description":"Every action ID, in run order"}}}`)
}

func handleSaveTransitionActions(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Workflow   string           `json:"workflow"`
		Transition string           `json:"transition"`
		Actions    []map[string]any `json:"actions"`
		Order      []string         `json:"order"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if strings.TrimSpace(args.Workflow) == "" || strings.TrimSpace(args.Transition) == "" {
		return mcp.NewToolResultError("give workflow (name or ID) and transition (ID, or 'from_status -> to_status')"), nil
	}
	if len(args.Actions) == 0 && len(args.Order) == 0 {
		return mcp.NewToolResultError("nothing to do: give actions, order or both"), nil
	}
	bodies := make([]map[string]any, len(args.Actions))
	ids := make([]string, len(args.Actions)) // "" for an action to create
	for i, a := range args.Actions {
		body, err := actionBody(a)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("actions[%d]: %v", i, err)), nil
		}
		if raw, ok := a["id"]; ok {
			id, ok := raw.(string)
			if !ok || strings.TrimSpace(id) == "" {
				return mcp.NewToolResultError(fmt.Sprintf("actions[%d]: id must be a non-empty string", i)), nil
			}
			if len(body) == 0 {
				return mcp.NewToolResultError(fmt.Sprintf("actions[%d] changes nothing: give at least one field besides id", i)), nil
			}
			ids[i] = strings.TrimSpace(id)
		} else if _, ok := body["action_type"]; !ok {
			return mcp.NewToolResultError(fmt.Sprintf("actions[%d] creates an action and needs action_type", i)), nil
		}
		bodies[i] = body
	}
	for i, id := range args.Order {
		if strings.TrimSpace(id) == "" {
			return mcp.NewToolResultError(fmt.Sprintf("order[%d] is empty", i)), nil
		}
	}
	if err := checkTargets(len(args.Actions)+len(args.Order), "actions and order IDs together"); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	tr, err := resolveTransitionByRef(c, args.Workflow, args.Transition)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var rep report
	for i, body := range bodies {
		if ids[i] == "" {
			a, err := c.CreateTransitionAction(tr.WorkflowID, tr.TransitionID, body)
			if err != nil {
				rep.fail(fmt.Sprintf("actions[%d] (new %v)", i, body["action_type"]), needsSystemAdmin(err))
				continue
			}
			rep.ok("%s: created action %s (%s)", tr.Label, a.ID, a.ActionType)
			continue
		}
		if _, err := c.UpdateTransitionAction(tr.WorkflowID, tr.TransitionID, ids[i], body); err != nil {
			rep.fail("action "+ids[i], needsSystemAdmin(err))
			continue
		}
		rep.ok("%s: updated action %s (%s)", tr.Label, ids[i], strings.Join(slices.Sorted(maps.Keys(body)), ", "))
	}
	if len(args.Order) > 0 {
		if _, err := c.ReorderTransitionActions(tr.WorkflowID, tr.TransitionID, args.Order); err != nil {
			rep.fail("order", needsSystemAdmin(err))
		} else {
			rep.ok("%s: actions run in the order %s", tr.Label, strings.Join(args.Order, ", "))
		}
	}
	return rep.result(), nil
}

// needsSystemAdmin names the role the workflow routes need when the API
// refused one with 403.
func needsSystemAdmin(err error) error {
	if err != nil && strings.Contains(err.Error(), "HTTP 403") {
		return fmt.Errorf("this needs a system admin (the workflow routes are admin-only): %w", err)
	}
	return err
}

// resolveWorkflowByRef resolves a workflow by name or ID.
func resolveWorkflowByRef(c *Client, ref string) (named, error) {
	w, err := resolveNamed("workflow", ref, "workflows|named", func() ([]named, error) {
		list, err := c.ListWorkflows()
		if err != nil {
			return nil, err
		}
		out := make([]named, len(list))
		for i, w := range list {
			out[i] = named{ID: w.ID, Names: []string{w.Name}, Label: w.Name}
		}
		return out, nil
	})
	return w, needsSystemAdmin(err)
}

// transitionLoc is a resolved workflow transition.
type transitionLoc struct {
	WorkflowID, TransitionID string
	Label                    string // "Workflow: from -> to"
}

// resolveTransitionByRef resolves a workflow reference and, within it, a
// transition given by ID or as "from_status -> to_status" (status names or
// display names).
func resolveTransitionByRef(c *Client, workflowRef, transitionRef string) (transitionLoc, error) {
	wf, err := resolveWorkflowByRef(c, workflowRef)
	if err != nil {
		return transitionLoc{}, err
	}
	var detail *WorkflowDetail
	var ambiguous error
	for _, refresh := range []bool{false, true} {
		detail, err = lookup("workflow|"+wf.ID, refresh, func() (*WorkflowDetail, error) { return c.GetWorkflow(wf.ID) })
		if err != nil {
			return transitionLoc{}, needsSystemAdmin(fmt.Errorf("reading workflow %s: %w", wf.Label, err))
		}
		t, ok, findErr := findTransition(detail, transitionRef)
		if ok {
			return transitionLoc{
				WorkflowID:   wf.ID,
				TransitionID: t.ID,
				Label:        fmt.Sprintf("%s: %s -> %s", wf.Label, t.FromStatus, t.ToStatus),
			}, nil
		}
		ambiguous = findErr // a cached copy can be stale, so only the fresh one's answer stands
	}
	if ambiguous != nil {
		return transitionLoc{}, fmt.Errorf("workflow %s: %w", wf.Label, ambiguous)
	}
	candidates := make([]string, len(detail.Transitions))
	for i, t := range detail.Transitions {
		candidates[i] = fmt.Sprintf("%s -> %s (id %s)", t.FromStatus, t.ToStatus, t.ID)
	}
	if len(candidates) == 0 {
		return transitionLoc{}, fmt.Errorf("workflow %s has no transitions", wf.Label)
	}
	return transitionLoc{}, fmt.Errorf("workflow %s has no transition %q. Its transitions: %s", wf.Label, transitionRef, strings.Join(candidates, "; "))
}

// findTransition finds the transition ref names, by ID or as "from -> to"
// with each status matched by matchStatus.
func findTransition(d *WorkflowDetail, ref string) (WorkflowTransition, bool, error) {
	ref = strings.TrimSpace(ref)
	for _, t := range d.Transitions {
		if t.ID == ref {
			return t, true, nil
		}
	}
	fromRef, toRef, ok := strings.Cut(strings.ReplaceAll(ref, "→", "->"), "->")
	if !ok {
		return WorkflowTransition{}, false, nil
	}
	labels := make([]statusLabel, len(d.Statuses))
	for i, s := range d.Statuses {
		labels[i] = statusLabel{name: s.Name, display: s.DisplayName}
	}
	from, okFrom, err := matchStatus(labels, fromRef)
	if err != nil {
		return WorkflowTransition{}, false, err
	}
	to, okTo, err := matchStatus(labels, toRef)
	if err != nil || !okFrom || !okTo {
		return WorkflowTransition{}, false, err
	}
	for _, t := range d.Transitions {
		if t.FromStatus == from && t.ToStatus == to {
			return t, true, nil
		}
	}
	return WorkflowTransition{}, false, nil
}
