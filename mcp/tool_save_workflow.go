package main

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// save_workflow: create a system workflow, or change one's name, description,
// statuses and transitions by listing only what changes. The routes are
// admin-only and not namespaced.

func saveWorkflowTool(string) mcp.Tool {
	return rawTool("save_workflow",
		"Create a system workflow (omit workflow) or change one; an edit lists only what changes. Statuses match by name: a new name adds, remove: true removes it and its transitions. Transitions match by from and to (status name or display name): a new pair adds, remove: true removes. Removing a transition deletes its actions: list each that has actions in drops_actions_on, or nothing is saved. Needs a system admin.",
		`{"type":"object","properties":{
"workflow":{"type":"string","description":"Name or ID to change; omit to create"},
"name":{"type":"string"},
"description":{"type":"string","description":"Empty clears it"},
"statuses":{"type":"array","items":{"type":"object","required":["name"],"properties":{
"name":{"type":"string","description":"Lowercase key, e.g. in_review"},
"display_name":{"type":"string"},
"category":{"type":"string","enum":["todo","in_progress","done","cancelled"]},
"position":{"type":"integer","description":"Edit only: 0-based place"},
"remove":{"type":"boolean"}}}},
"transitions":{"type":"array","items":{"type":"object","required":["from","to"],"properties":{
"from":{"type":"string"},"to":{"type":"string"},
"name":{"type":"string","description":"Empty clears it"},
"remove":{"type":"boolean"}}}},
"drops_actions_on":{"type":"array","items":{"type":"string"},"description":"'from -> to' of each"}}}`)
}

type saveWorkflowArgs struct {
	Workflow       string             `json:"workflow"`
	Name           *string            `json:"name"`
	Description    *string            `json:"description"`
	Statuses       []statusChange     `json:"statuses"`
	Transitions    []transitionChange `json:"transitions"`
	DropsActionsOn []string           `json:"drops_actions_on"`
}

type statusChange struct {
	Name        string  `json:"name"`
	DisplayName *string `json:"display_name"`
	Category    *string `json:"category"`
	Position    *int    `json:"position"`
	Remove      bool    `json:"remove"`
}

type transitionChange struct {
	From   string  `json:"from"`
	To     string  `json:"to"`
	Name   *string `json:"name"`
	Remove bool    `json:"remove"`
}

const maxStatusNameLen = 50

// statusNamePattern is the editor's rule for a status name
// (web/src/utils/workflowStatusDraft.ts).
var statusNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

var workflowCategories = []string{"todo", "in_progress", "done", "cancelled"}

// maxWorkflowStatuses is the API's limit (WorkflowService.Create).
const maxWorkflowStatuses = 50

func handleSaveWorkflow(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args saveWorkflowArgs
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	args.Workflow = strings.TrimSpace(args.Workflow)
	creating := args.Workflow == ""
	if err := checkSaveWorkflowArgs(args, creating); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if !creating {
		return mcp.NewToolResultError("editing is not built yet"), nil
	}
	return createWorkflow(args)
}

// checkSaveWorkflowArgs refuses a call that cannot work, before any request.
func checkSaveWorkflowArgs(args saveWorkflowArgs, creating bool) error {
	if args.Name != nil && strings.TrimSpace(*args.Name) == "" && creating {
		return fmt.Errorf("give the new workflow a name")
	}
	for i, st := range args.Statuses {
		if err := checkStatusChange(st, creating); err != nil {
			return fmt.Errorf("statuses[%d]: %w", i, err)
		}
	}
	for i, tr := range args.Transitions {
		if strings.TrimSpace(tr.From) == "" || strings.TrimSpace(tr.To) == "" {
			return fmt.Errorf("transitions[%d]: give from and to", i)
		}
		if creating && tr.Remove {
			return fmt.Errorf("transitions[%d]: a new workflow has no transition to remove", i)
		}
	}
	for i, d := range args.DropsActionsOn {
		if strings.TrimSpace(d) == "" {
			return fmt.Errorf("drops_actions_on[%d] is empty", i)
		}
	}
	if n := len(args.Statuses) + len(args.Transitions); n > maxTargets {
		return fmt.Errorf("%d statuses and transitions in one call; the limit is %d. Split it into several calls", n, maxTargets)
	}
	if creating {
		return checkNewWorkflow(args)
	}
	if args.Name == nil && args.Description == nil && len(args.Statuses) == 0 && len(args.Transitions) == 0 {
		return fmt.Errorf("nothing to do: give name, description, statuses or transitions (drops_actions_on only names transitions that statuses or transitions remove)")
	}
	return nil
}

func checkStatusChange(st statusChange, creating bool) error {
	if !(st.Remove && !creating) {
		if !statusNamePattern.MatchString(st.Name) || len(st.Name) > maxStatusNameLen {
			return fmt.Errorf("name %q must be a lowercase key of at most %d characters (letters, digits, underscores, starting with a letter), e.g. in_review; put the readable name in display_name", st.Name, maxStatusNameLen)
		}
	}
	if st.Category != nil && !slices.Contains(workflowCategories, *st.Category) {
		return fmt.Errorf("category %q must be one of %s", *st.Category, strings.Join(workflowCategories, ", "))
	}
	if st.Position != nil && *st.Position < 0 {
		return fmt.Errorf("position must be 0 or more")
	}
	if creating {
		switch {
		case st.Remove:
			return fmt.Errorf("a new workflow has no status to remove: leave it out of the list")
		case st.Position != nil:
			return fmt.Errorf("position is for edits: a new workflow's statuses take the order of the list")
		case st.DisplayName == nil || strings.TrimSpace(*st.DisplayName) == "":
			return fmt.Errorf("a new status needs display_name")
		case st.Category == nil:
			return fmt.Errorf("a new status needs category (%s)", strings.Join(workflowCategories, ", "))
		}
	}
	return nil
}

// checkNewWorkflow holds a create to what the API accepts: a name, a first
// status of the todo category, and transitions between listed statuses.
func checkNewWorkflow(args saveWorkflowArgs) error {
	if args.Name == nil || strings.TrimSpace(*args.Name) == "" {
		return fmt.Errorf("give the new workflow a name, or give workflow to change an existing one")
	}
	if len(args.Statuses) == 0 {
		return fmt.Errorf("a new workflow needs statuses, the first of category todo")
	}
	if len(args.Statuses) > maxWorkflowStatuses {
		return fmt.Errorf("%d statuses; a workflow has at most %d", len(args.Statuses), maxWorkflowStatuses)
	}
	if len(args.DropsActionsOn) > 0 {
		return fmt.Errorf("drops_actions_on is for edits: a new workflow has no actions to drop")
	}
	if *args.Statuses[0].Category != "todo" {
		return fmt.Errorf("the first status must be of category todo, not %s", *args.Statuses[0].Category)
	}
	seen := map[string]bool{}
	for i, st := range args.Statuses {
		if seen[st.Name] {
			return fmt.Errorf("statuses[%d]: the name %q is listed twice", i, st.Name)
		}
		seen[st.Name] = true
	}
	_, err := newWorkflowTransitions(args)
	return err
}

// newWorkflowTransitions resolves each transition's from and to against the
// statuses of the create, by name or display name (case-insensitive), and
// refuses one to an unlisted status and a repeated pair.
func newWorkflowTransitions(args saveWorkflowArgs) ([]workflowTransitionBody, error) {
	resolve := func(ref string) (string, bool) {
		ref = strings.TrimSpace(ref)
		for _, st := range args.Statuses {
			if strings.EqualFold(st.Name, ref) {
				return st.Name, true
			}
		}
		for _, st := range args.Statuses {
			if st.DisplayName != nil && strings.EqualFold(strings.TrimSpace(*st.DisplayName), ref) {
				return st.Name, true
			}
		}
		return "", false
	}
	out := make([]workflowTransitionBody, 0, len(args.Transitions))
	pairs := map[string]bool{}
	for i, tr := range args.Transitions {
		from, ok := resolve(tr.From)
		if !ok {
			return nil, fmt.Errorf("transitions[%d]: from %q is not a status of this workflow (statuses: %s)", i, tr.From, newStatusNames(args))
		}
		to, ok := resolve(tr.To)
		if !ok {
			return nil, fmt.Errorf("transitions[%d]: to %q is not a status of this workflow (statuses: %s)", i, tr.To, newStatusNames(args))
		}
		if pairs[from+"->"+to] {
			return nil, fmt.Errorf("transitions[%d]: %s -> %s is listed twice", i, from, to)
		}
		pairs[from+"->"+to] = true
		body := workflowTransitionBody{FromStatus: from, ToStatus: to}
		if tr.Name != nil && strings.TrimSpace(*tr.Name) != "" {
			name := strings.TrimSpace(*tr.Name)
			body.Name = &name
		}
		out = append(out, body)
	}
	return out, nil
}

func newStatusNames(args saveWorkflowArgs) string {
	names := make([]string, len(args.Statuses))
	for i, st := range args.Statuses {
		names[i] = st.Name
	}
	return strings.Join(names, ", ")
}

// createWorkflow creates the workflow args describe, which checkNewWorkflow
// has accepted.
func createWorkflow(args saveWorkflowArgs) (*mcp.CallToolResult, error) {
	transitions, err := newWorkflowTransitions(args)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	name := strings.TrimSpace(*args.Name)
	existing, err := c.ListWorkflows()
	if err != nil {
		return mcp.NewToolResultError(needsSystemAdmin(fmt.Errorf("listing workflows: %w", err)).Error()), nil
	}
	for _, w := range existing {
		if strings.EqualFold(strings.TrimSpace(w.Name), name) {
			return mcp.NewToolResultError(fmt.Sprintf("the workflow name %q is taken (by %q, id %s): pick another name, or give workflow to change that one", name, w.Name, w.ID)), nil
		}
	}
	body := workflowSaveBody{Name: &name, Description: args.Description, Transitions: transitions}
	body.Statuses = make([]workflowStatusBody, len(args.Statuses))
	for i, st := range args.Statuses {
		body.Statuses[i] = workflowStatusBody{
			Name:        st.Name,
			DisplayName: strings.TrimSpace(*st.DisplayName),
			Category:    *st.Category,
			Position:    i,
		}
	}
	var rep report
	created, err := c.CreateWorkflow(body)
	if err != nil {
		rep.fail("workflow "+name, needsSystemAdmin(err))
		return rep.result(), nil
	}
	rep.ok("created workflow %s (id %s): %d statuses, %d transitions", created.Name, created.ID, len(body.Statuses), len(body.Transitions))
	return rep.result(), nil
}
