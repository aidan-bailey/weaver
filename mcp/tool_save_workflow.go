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
		"Create or edit a system workflow, listing only changes; needs a system admin. Statuses match by name, transitions by from and to (name or display name): a new one adds, remove: true removes it and its transitions. Removing a transition deletes its actions: list each in drops_actions_on, or nothing saves.",
		`{"type":"object","properties":{
"workflow":{"type":"string","description":"Name or ID; omit to create"},
"name":{"type":"string"},
"description":{"type":"string","description":"Empty clears"},
"agent_moves_items":{"type":"boolean","description":"Agent sessions move items"},
"merged_status":{"type":"string","description":"Status for items on PR merge; empty clears"},
"statuses":{"type":"array","items":{"type":"object","required":["name"],"properties":{
"name":{"type":"string","description":"Lowercase, e.g. in_review"},
"display_name":{"type":"string"},
"category":{"type":"string","enum":["todo","in_progress","done","cancelled"]},
"position":{"type":"integer","description":"Edit only: 0-based in the final list"},
"remove":{"type":"boolean"}}}},
"transitions":{"type":"array","items":{"type":"object","required":["from","to"],"properties":{
"from":{"type":"string"},"to":{"type":"string"},
"name":{"type":"string","description":"Empty clears"},
"remove":{"type":"boolean"}}}},
"drops_actions_on":{"type":"array","items":{"type":"string"},"description":"'from -> to' of each"}}}`)
}

type saveWorkflowArgs struct {
	Workflow        string             `json:"workflow"`
	Name            *string            `json:"name"`
	Description     *string            `json:"description"`
	AgentMovesItems *bool              `json:"agent_moves_items"`
	MergedStatus    *string            `json:"merged_status"`
	Statuses        []statusChange     `json:"statuses"`
	Transitions     []transitionChange `json:"transitions"`
	DropsActionsOn  []string           `json:"drops_actions_on"`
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

// The keys save_workflow takes, exactly. encoding/json binds a key in any
// case, and the approval card (web/src/utils/workflowApproval.ts) reads exact
// keys only, so checkSaveWorkflowKeys refuses any other key before binding.
var (
	saveWorkflowKeys = []string{"workflow", "name", "description", "agent_moves_items", "merged_status", "statuses", "transitions", "drops_actions_on"}
	statusKeys       = []string{"name", "display_name", "category", "position", "remove"}
	transitionKeys   = []string{"from", "to", "name", "remove"}
)

// checkSaveWorkflowKeys refuses a key the tool doesn't take, at the top level
// or in a status or transition. A value of the wrong type is left to binding.
func checkSaveWorkflowKeys(args map[string]any) error {
	if err := checkKeys(args, saveWorkflowKeys, "", "save_workflow"); err != nil {
		return err
	}
	for _, list := range []struct {
		key, what string
		keys      []string
	}{{"statuses", "a status", statusKeys}, {"transitions", "a transition", transitionKeys}} {
		elems, _ := args[list.key].([]any)
		for i, el := range elems {
			if obj, ok := el.(map[string]any); ok {
				if err := checkKeys(obj, list.keys, fmt.Sprintf("%s[%d]: ", list.key, i), list.what); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func checkKeys(obj map[string]any, allowed []string, prefix, what string) error {
	var unknown []string
	for k := range obj {
		if !slices.Contains(allowed, k) {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	return fmt.Errorf("%sunknown key %q: %s takes only %s (keys are case-sensitive)", prefix, unknown[0], what, strings.Join(allowed, ", "))
}

func handleSaveWorkflow(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if err := checkSaveWorkflowKeys(request.GetArguments()); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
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
		return editWorkflow(args)
	}
	transitions, err := checkNewWorkflow(args)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	return createWorkflow(args, transitions)
}

// checkSaveWorkflowArgs refuses a call that cannot work, before any request.
func checkSaveWorkflowArgs(args saveWorkflowArgs, creating bool) error {
	blankName := args.Name == nil || strings.TrimSpace(*args.Name) == ""
	switch {
	case creating && blankName:
		return fmt.Errorf("give the new workflow a name, or give workflow to change an existing one")
	case args.Name != nil && blankName:
		return fmt.Errorf("name can't be empty: leave it out to keep the workflow's name")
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
		return nil // checkNewWorkflow holds the rest of a create
	}
	if args.Name == nil && args.Description == nil && args.AgentMovesItems == nil && args.MergedStatus == nil && len(args.Statuses) == 0 && len(args.Transitions) == 0 {
		return fmt.Errorf("nothing to do: give name, description, agent_moves_items, merged_status, statuses or transitions (drops_actions_on only names transitions that statuses or transitions remove)")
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

// checkNewWorkflow holds a create, which checkSaveWorkflowArgs has accepted,
// to what the API accepts: a first status of the todo category and
// transitions between listed statuses. It returns the transitions resolved.
func checkNewWorkflow(args saveWorkflowArgs) ([]workflowTransitionBody, error) {
	if len(args.Statuses) == 0 {
		return nil, fmt.Errorf("a new workflow needs statuses, the first of category todo")
	}
	if len(args.Statuses) > maxWorkflowStatuses {
		return nil, fmt.Errorf("%d statuses; a workflow has at most %d", len(args.Statuses), maxWorkflowStatuses)
	}
	if len(args.DropsActionsOn) > 0 {
		return nil, fmt.Errorf("drops_actions_on is for edits: a new workflow has no actions to drop")
	}
	if *args.Statuses[0].Category != "todo" {
		return nil, fmt.Errorf("the first status must be of category todo, not %s", *args.Statuses[0].Category)
	}
	seen := map[string]bool{}
	for i, st := range args.Statuses {
		if seen[st.Name] {
			return nil, fmt.Errorf("statuses[%d]: the name %q is listed twice", i, st.Name)
		}
		seen[st.Name] = true
	}
	if args.MergedStatus != nil && *args.MergedStatus != "" && !seen[*args.MergedStatus] {
		return nil, fmt.Errorf("merged_status %q is not a status of this workflow (statuses: %s): name one of them, or leave merged_status out", *args.MergedStatus, newStatusNames(args))
	}
	return newWorkflowTransitions(args)
}

// statusLabel is a status's name and display name, the two ways a call can
// name it.
type statusLabel struct{ name, display string }

// matchStatus finds ref among statuses by name, then by display name, both
// case-insensitive.
func matchStatus(statuses []statusLabel, ref string) (string, bool, error) {
	ref = strings.TrimSpace(ref)
	for _, s := range statuses {
		if strings.EqualFold(s.name, ref) {
			return s.name, true, nil
		}
	}
	return matchDisplayName(statuses, ref)
}

// matchDisplayName finds the status whose display name is ref,
// case-insensitive. A display name several statuses share names none of them
// for sure, so it is refused rather than read as the first.
func matchDisplayName(statuses []statusLabel, ref string) (string, bool, error) {
	ref = strings.TrimSpace(ref)
	var names []string
	display := ""
	for _, s := range statuses {
		if d := strings.TrimSpace(s.display); strings.EqualFold(d, ref) {
			names = append(names, s.name)
			display = d
		}
	}
	switch len(names) {
	case 0:
		return "", false, nil
	case 1:
		return names[0], true, nil
	}
	return "", false, fmt.Errorf("%q is the display name of several statuses (%s): give the status name", display, strings.Join(names, ", "))
}

// newWorkflowTransitions resolves each transition's from and to against the
// statuses of the create (matchStatus), and refuses one to an unlisted status
// and a repeated pair.
func newWorkflowTransitions(args saveWorkflowArgs) ([]workflowTransitionBody, error) {
	labels := make([]statusLabel, len(args.Statuses))
	for i, st := range args.Statuses {
		labels[i] = statusLabel{name: st.Name}
		if st.DisplayName != nil {
			labels[i].display = *st.DisplayName
		}
	}
	out := make([]workflowTransitionBody, 0, len(args.Transitions))
	pairs := map[string]bool{}
	for i, tr := range args.Transitions {
		from, ok, err := matchStatus(labels, tr.From)
		if err != nil {
			return nil, fmt.Errorf("transitions[%d]: from %w", i, err)
		}
		if !ok {
			return nil, fmt.Errorf("transitions[%d]: from %q is not a status of this workflow (statuses: %s)", i, tr.From, newStatusNames(args))
		}
		to, ok, err := matchStatus(labels, tr.To)
		if err != nil {
			return nil, fmt.Errorf("transitions[%d]: to %w", i, err)
		}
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
// has accepted, with the transitions it resolved.
func createWorkflow(args saveWorkflowArgs, transitions []workflowTransitionBody) (*mcp.CallToolResult, error) {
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
	body := workflowSaveBody{Name: &name, Description: args.Description, AgentMovesItems: args.AgentMovesItems, Transitions: transitions}
	if args.MergedStatus != nil && *args.MergedStatus != "" { // "" is none, which an absent field also means
		body.MergedStatus = args.MergedStatus
	}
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
