package main

import (
	"cmp"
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
		"Create (omit workflow) or edit a system workflow, listing only changes. Statuses match by name, transitions by from and to (name or display name): a new one adds, remove: true removes. Removing a transition deletes its actions: list each in drops_actions_on, or nothing is saved.",
		`{"type":"object","properties":{
"workflow":{"type":"string","description":"Name or ID; omit to create"},
"name":{"type":"string"},
"description":{"type":"string","description":"Empty clears it"},
"agent_moves_items":{"type":"boolean","description":"A session started on an item moves it through the statuses"},
"merged_status":{"type":"string","description":"Status name an item moves to when its pull request merges; empty clears it"},
"statuses":{"type":"array","items":{"type":"object","required":["name"],"properties":{
"name":{"type":"string","description":"Lowercase, e.g. in_review"},
"display_name":{"type":"string"},
"category":{"type":"string","enum":["todo","in_progress","done","cancelled"]},
"position":{"type":"integer","description":"Edit only: 0-based"},
"remove":{"type":"boolean"}}}},
"transitions":{"type":"array","items":{"type":"object","required":["from","to"],"properties":{
"from":{"type":"string"},"to":{"type":"string"},
"name":{"type":"string","description":"Empty clears it"},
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
	return createWorkflow(args)
}

// checkSaveWorkflowArgs refuses a call that cannot work, before any request.
func checkSaveWorkflowArgs(args saveWorkflowArgs, creating bool) error {
	if args.Name != nil && strings.TrimSpace(*args.Name) == "" {
		if creating {
			return fmt.Errorf("give the new workflow a name")
		}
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
		return checkNewWorkflow(args)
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
	if args.MergedStatus != nil && *args.MergedStatus != "" && !seen[*args.MergedStatus] {
		return fmt.Errorf("merged_status %q is not a status of this workflow (statuses: %s): name one of them, or leave merged_status out", *args.MergedStatus, newStatusNames(args))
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

// maxWorkflowTransitions is the API's limit (WorkflowService.Update).
const maxWorkflowTransitions = 500

// editWorkflow applies an edit to a system workflow. The PATCH replaces both
// lists and deletes every transition they leave out, with its actions, so the
// call is refused, with nothing saved, unless drops_actions_on names exactly
// the removed transitions that have actions.
func editWorkflow(args saveWorkflowArgs) (*mcp.CallToolResult, error) {
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	wf, err := resolveWorkflowByRef(c, args.Workflow)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	cur, err := c.GetWorkflow(wf.ID)
	if err != nil {
		return mcp.NewToolResultError(needsSystemAdmin(fmt.Errorf("reading workflow %s: %w", wf.Label, err)).Error()), nil
	}
	if cur.ProjectID != nil && *cur.ProjectID != "" {
		return mcp.NewToolResultError(fmt.Sprintf("workflow %s is a project workflow: save_workflow changes system workflows only; change it in its project's settings", cur.Name)), nil
	}
	if args.Name != nil {
		name := strings.TrimSpace(*args.Name)
		if name != cur.Name {
			existing, err := c.ListWorkflows()
			if err != nil {
				return mcp.NewToolResultError(needsSystemAdmin(fmt.Errorf("listing workflows: %w", err)).Error()), nil
			}
			for _, w := range existing {
				if w.ID != cur.ID && strings.EqualFold(strings.TrimSpace(w.Name), name) {
					return mcp.NewToolResultError(fmt.Sprintf("the workflow name %q is taken (by %q, id %s): pick another name", name, w.Name, w.ID)), nil
				}
			}
		}
	}
	edit, err := applyWorkflowChanges(cur, args)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	type actionCount struct {
		n   int
		err error
	}
	counts := parallelMap(len(edit.Removed), func(i int) actionCount {
		actions, err := c.ListTransitionActions(cur.ID, edit.Removed[i].ID)
		return actionCount{len(actions), err}
	})
	for i, ac := range counts {
		if ac.err != nil {
			t := edit.Removed[i]
			return mcp.NewToolResultError("nothing was saved: " + needsSystemAdmin(fmt.Errorf("reading the actions of %s -> %s: %w", t.FromStatus, t.ToStatus, ac.err)).Error()), nil
		}
	}
	actioned := map[string]bool{}
	for i, t := range edit.Removed {
		if counts[i].n > 0 {
			actioned[t.ID] = true
		}
	}
	listed := map[string]bool{}
	var missing, extra, unpaired []string
	for _, entry := range args.DropsActionsOn {
		// The card shows each entry as given, so it must name the pair: a
		// transition ID tells the user nothing.
		if !strings.Contains(entry, "->") && !strings.Contains(entry, "→") {
			unpaired = append(unpaired, fmt.Sprintf("%q", entry))
			continue
		}
		t, ok := findTransition(cur, entry)
		if !ok || !actioned[t.ID] {
			extra = append(extra, fmt.Sprintf("%q", entry))
			continue
		}
		listed[t.ID] = true
	}
	for i, t := range edit.Removed {
		if counts[i].n > 0 && !listed[t.ID] {
			missing = append(missing, fmt.Sprintf("%s -> %s (%d action%s)", t.FromStatus, t.ToStatus, counts[i].n, plural(counts[i].n)))
		}
	}
	if len(missing) > 0 || len(extra) > 0 || len(unpaired) > 0 {
		parts := []string{"nothing was saved"}
		if len(unpaired) > 0 {
			parts = append(parts, `give each drops_actions_on entry as "from -> to" (status names or display names), not a transition ID: `+strings.Join(unpaired, ", "))
		}
		if len(missing) > 0 {
			parts = append(parts, "this edit removes transitions that have actions, and their actions are deleted with them; to go ahead, list each in drops_actions_on: "+strings.Join(missing, ", "))
		}
		if len(extra) > 0 {
			parts = append(parts, "take these off drops_actions_on, as they name no transition this edit removes that has actions: "+strings.Join(extra, ", "))
		}
		return mcp.NewToolResultError(strings.Join(parts, "; ")), nil
	}

	var rep report
	updated, err := c.UpdateWorkflow(cur.ID, edit.Body)
	if err != nil {
		rep.fail("workflow "+cur.Name, needsSystemAdmin(err))
		return rep.result(), nil
	}
	resetLookups() // the cached workflow and its transitions are stale
	rep.ok("updated workflow %s (id %s)", updated.Name, updated.ID)
	for _, line := range edit.Changes {
		rep.note("%s", line)
	}
	for i, t := range edit.Removed {
		if n := counts[i].n; n > 0 {
			rep.note("deleted %d action%s on %s -> %s", n, plural(n), t.FromStatus, t.ToStatus)
		}
	}
	return rep.result(), nil
}

// workflowEdit is an edit applied to a workflow: the PATCH body with both
// full lists, the transitions of the workflow it leaves out, and the report's
// lines.
type workflowEdit struct {
	Body    workflowSaveBody
	Removed []WorkflowTransition
	Changes []string
}

// applyWorkflowChanges applies args to the workflow cur, refusing a change
// that names what isn't there or leaves the workflow in a shape the API
// refuses, and a call that changes nothing.
func applyWorkflowChanges(cur *WorkflowDetail, args saveWorkflowArgs) (workflowEdit, error) {
	var edit workflowEdit
	if args.Name != nil {
		name := strings.TrimSpace(*args.Name)
		edit.Body.Name = &name
		if name != cur.Name {
			edit.Changes = append(edit.Changes, "renamed the workflow to "+name)
		}
	}
	if args.Description != nil {
		edit.Body.Description = args.Description
		old := ""
		if cur.Description != nil {
			old = *cur.Description
		}
		switch {
		case *args.Description == old:
		case *args.Description == "":
			edit.Changes = append(edit.Changes, "cleared the description")
		default:
			edit.Changes = append(edit.Changes, "set the description")
		}
	}

	if args.AgentMovesItems != nil {
		edit.Body.AgentMovesItems = args.AgentMovesItems
		switch {
		case *args.AgentMovesItems == cur.AgentMovesItems:
		case *args.AgentMovesItems:
			edit.Changes = append(edit.Changes, "agent sessions now move items")
		default:
			edit.Changes = append(edit.Changes, "agent sessions no longer move items")
		}
	}
	storedMerged := ""
	if cur.MergedStatus != nil {
		storedMerged = *cur.MergedStatus
	}
	if args.MergedStatus != nil {
		edit.Body.MergedStatus = args.MergedStatus
		switch {
		case *args.MergedStatus == storedMerged:
		case *args.MergedStatus == "":
			edit.Changes = append(edit.Changes, "cleared the merged status")
		default:
			edit.Changes = append(edit.Changes, "set the merged status to "+*args.MergedStatus)
		}
	}

	base := make([]workflowStatusBody, len(cur.Statuses))
	for i, s := range cur.Statuses {
		base[i] = workflowStatusBody{Name: s.Name, DisplayName: s.DisplayName, Category: s.Category, Position: s.Position, Color: s.Color}
	}
	slices.SortStableFunc(base, func(a, b workflowStatusBody) int { return cmp.Compare(a.Position, b.Position) })
	statuses, removedStatuses, lines, err := applyStatusChanges(base, args.Statuses)
	if err != nil {
		return workflowEdit{}, err
	}
	edit.Body.Statuses = statuses
	edit.Changes = append(edit.Changes, lines...)
	if err := checkMergedStatus(args.MergedStatus, storedMerged, statuses); err != nil {
		return workflowEdit{}, err
	}

	transitions, lines, err := applyTransitionChanges(cur, base, statuses, removedStatuses, args.Transitions)
	if err != nil {
		return workflowEdit{}, err
	}
	edit.Body.Transitions = transitions
	edit.Changes = append(edit.Changes, lines...)
	kept := map[string]bool{}
	for _, t := range transitions {
		kept[t.FromStatus+" -> "+t.ToStatus] = true
	}
	for _, t := range cur.Transitions {
		if !kept[t.FromStatus+" -> "+t.ToStatus] {
			edit.Removed = append(edit.Removed, t)
			edit.Changes = append(edit.Changes, fmt.Sprintf("removed transition %s -> %s", t.FromStatus, t.ToStatus))
		}
	}
	if len(edit.Changes) == 0 {
		return workflowEdit{}, fmt.Errorf("nothing to change: the workflow already is as this call describes")
	}
	return edit, nil
}

// checkMergedStatus refuses an edit that leaves merged_status naming a status
// the final list lacks, as the API would (workflow_merged_status_unknown),
// before any request. given is the call's merged_status (nil keeps stored).
func checkMergedStatus(given *string, stored string, statuses []workflowStatusBody) error {
	merged := stored
	if given != nil {
		merged = *given
	}
	if merged == "" || slices.ContainsFunc(statuses, func(s workflowStatusBody) bool { return s.Name == merged }) {
		return nil
	}
	if given == nil {
		return fmt.Errorf("this edit removes the status %q, which the workflow's merged_status names: set merged_status to another status or to \"\" in the same call", merged)
	}
	return fmt.Errorf("merged_status %q is not a status of this workflow after this edit (its statuses: %s): name one of them, or give \"\" to clear it", merged, statusBodyNames(statuses))
}

// applyStatusChanges applies the status changes to base, the workflow's
// statuses in position order: removals, field changes and additions in input
// order, then moves, each to its own position in the new list, then
// re-numbering. It returns the new
// list, the names of the removed statuses and the report's lines.
func applyStatusChanges(base []workflowStatusBody, changes []statusChange) ([]workflowStatusBody, map[string]bool, []string, error) {
	list := slices.Clone(base)
	indexOf := func(name string) int {
		return slices.IndexFunc(list, func(s workflowStatusBody) bool { return s.Name == name })
	}
	removed := map[string]bool{}
	added := map[string]bool{}
	seen := map[string]bool{}
	resolved := make([]string, len(changes)) // each change's status name
	fields := make([][]string, len(changes)) // what each change sets on an existing status
	for i, ch := range changes {
		name := ch.Name
		if ch.Remove {
			var ok bool
			if name, ok = resolveStatusName(base, ch.Name); !ok {
				return nil, nil, nil, fmt.Errorf("statuses[%d]: the workflow has no status %q (its statuses: %s)", i, ch.Name, statusBodyNames(base))
			}
			if ch.Position != nil {
				return nil, nil, nil, fmt.Errorf("statuses[%d]: a removed status takes no position", i)
			}
		}
		if seen[name] {
			return nil, nil, nil, fmt.Errorf("statuses[%d]: the status %q is listed twice", i, name)
		}
		seen[name] = true
		resolved[i] = name
		j := indexOf(name)
		switch {
		case ch.Remove:
			removed[name] = true
			list = slices.Delete(list, j, j+1)
		case j < 0:
			if ch.DisplayName == nil || strings.TrimSpace(*ch.DisplayName) == "" {
				return nil, nil, nil, fmt.Errorf("statuses[%d]: %q is not a status of this workflow, and a new status needs display_name", i, name)
			}
			if ch.Category == nil {
				return nil, nil, nil, fmt.Errorf("statuses[%d]: %q is not a status of this workflow, and a new status needs category (%s)", i, name, strings.Join(workflowCategories, ", "))
			}
			added[name] = true
			list = append(list, workflowStatusBody{Name: name, DisplayName: strings.TrimSpace(*ch.DisplayName), Category: *ch.Category})
		default:
			st := &list[j]
			if ch.DisplayName != nil {
				display := strings.TrimSpace(*ch.DisplayName)
				if display == "" {
					return nil, nil, nil, fmt.Errorf("statuses[%d]: display_name can't be empty", i)
				}
				if display != st.DisplayName {
					st.DisplayName = display
					fields[i] = append(fields[i], fmt.Sprintf("display name %q", display))
				}
			}
			if ch.Category != nil && *ch.Category != st.Category {
				st.Category = *ch.Category
				fields[i] = append(fields[i], "category "+*ch.Category)
			}
		}
	}
	// Every moved status comes out first, then goes back in ascending order of
	// its position, so each lands exactly where it was put: one after the
	// other, a later move would shift an earlier one.
	type move struct {
		to int
		st workflowStatusBody
	}
	var moves []move
	movedTo := map[int]int{} // position -> the change that takes it
	for i, ch := range changes {
		if ch.Position == nil {
			continue
		}
		p := *ch.Position
		if p >= len(list) {
			return nil, nil, nil, fmt.Errorf("statuses[%d]: position %d is out of range: the workflow will have %d statuses, at positions 0 to %d", i, p, len(list), len(list)-1)
		}
		if first, taken := movedTo[p]; taken {
			return nil, nil, nil, fmt.Errorf("statuses[%d]: position %d is given twice (statuses[%d] takes it too)", i, p, first)
		}
		movedTo[p] = i
		moves = append(moves, move{p, list[indexOf(resolved[i])]})
	}
	for _, mv := range moves {
		j := indexOf(mv.st.Name)
		list = slices.Delete(list, j, j+1)
	}
	slices.SortFunc(moves, func(a, b move) int { return cmp.Compare(a.to, b.to) })
	for _, mv := range moves {
		list = slices.Insert(list, mv.to, mv.st)
	}
	if len(list) == 0 {
		return nil, nil, nil, fmt.Errorf("a workflow needs at least one status, the first of category todo")
	}
	if len(list) > maxWorkflowStatuses {
		return nil, nil, nil, fmt.Errorf("the workflow would have %d statuses; a workflow has at most %d", len(list), maxWorkflowStatuses)
	}
	for i := range list {
		list[i].Position = i
	}
	if list[0].Category != "todo" {
		return nil, nil, nil, fmt.Errorf("the first status (position 0) must be of category todo, and %s is %s: give a todo status position 0", list[0].Name, list[0].Category)
	}

	var lines []string
	wasAt := map[string]int{}
	for i, s := range base {
		wasAt[s.Name] = i
	}
	for i, ch := range changes {
		name := resolved[i]
		switch {
		case ch.Remove:
			lines = append(lines, "removed status "+name)
		case added[name]:
			st := list[indexOf(name)]
			lines = append(lines, fmt.Sprintf("added status %s (%s, %s) at position %d", name, st.DisplayName, st.Category, st.Position))
		default:
			if at := indexOf(name); ch.Position != nil && at != wasAt[name] {
				fields[i] = append(fields[i], fmt.Sprintf("position %d", at))
			}
			if len(fields[i]) > 0 {
				lines = append(lines, fmt.Sprintf("changed status %s: %s", name, strings.Join(fields[i], ", ")))
			}
		}
	}
	return list, removed, lines, nil
}

// applyTransitionChanges applies the transition changes to cur's transitions,
// less those of a removed status. A removal names its statuses as base, the
// workflow's statuses, has them; any other change names them as statuses, the
// new list, has them.
func applyTransitionChanges(cur *WorkflowDetail, base, statuses []workflowStatusBody, removedStatuses map[string]bool, changes []transitionChange) ([]workflowTransitionBody, []string, error) {
	var list []workflowTransitionBody
	for _, t := range cur.Transitions {
		if removedStatuses[t.FromStatus] || removedStatuses[t.ToStatus] {
			continue
		}
		body := workflowTransitionBody{FromStatus: t.FromStatus, ToStatus: t.ToStatus, Name: t.Name}
		if body.Name != nil && *body.Name == "" {
			body.Name = nil
		}
		list = append(list, body)
	}
	indexOf := func(from, to string) int {
		return slices.IndexFunc(list, func(t workflowTransitionBody) bool { return t.FromStatus == from && t.ToStatus == to })
	}
	var lines []string
	seen := map[string]bool{}
	for i, ch := range changes {
		against, which := statuses, "after this edit"
		if ch.Remove {
			against, which = base, "now"
		}
		from, ok := resolveStatusName(against, ch.From)
		if !ok {
			return nil, nil, fmt.Errorf("transitions[%d]: from %q is not a status of this workflow (its statuses %s: %s)", i, ch.From, which, statusBodyNames(against))
		}
		to, ok := resolveStatusName(against, ch.To)
		if !ok {
			return nil, nil, fmt.Errorf("transitions[%d]: to %q is not a status of this workflow (its statuses %s: %s)", i, ch.To, which, statusBodyNames(against))
		}
		pair := from + " -> " + to
		if seen[pair] {
			return nil, nil, fmt.Errorf("transitions[%d]: %s is listed twice", i, pair)
		}
		seen[pair] = true
		j := indexOf(from, to)
		if ch.Remove {
			if !slices.ContainsFunc(cur.Transitions, func(t WorkflowTransition) bool { return t.FromStatus == from && t.ToStatus == to }) {
				return nil, nil, fmt.Errorf("transitions[%d]: the workflow has no transition %s (its transitions: %s)", i, pair, transitionPairs(cur.Transitions))
			}
			if j >= 0 {
				list = slices.Delete(list, j, j+1)
			}
			continue
		}
		var name *string
		if ch.Name != nil {
			if n := strings.TrimSpace(*ch.Name); n != "" {
				name = &n
			}
		}
		if j < 0 {
			list = append(list, workflowTransitionBody{FromStatus: from, ToStatus: to, Name: name})
			if name != nil {
				lines = append(lines, fmt.Sprintf("added transition %s %q", pair, *name))
			} else {
				lines = append(lines, "added transition "+pair)
			}
			continue
		}
		if ch.Name == nil {
			continue
		}
		old := list[j].Name
		switch {
		case name == nil && old != nil:
			lines = append(lines, "cleared the name of transition "+pair)
		case name != nil && (old == nil || *old != *name):
			lines = append(lines, fmt.Sprintf("named transition %s %q", pair, *name))
		}
		list[j].Name = name
	}
	if len(list) > maxWorkflowTransitions {
		return nil, nil, fmt.Errorf("the workflow would have %d transitions; a workflow has at most %d", len(list), maxWorkflowTransitions)
	}
	if list == nil {
		list = []workflowTransitionBody{} // an empty list, never null
	}
	return list, lines, nil
}

// resolveStatusName finds ref among statuses by name, then by display name,
// case-insensitive, as findTransition does.
func resolveStatusName(statuses []workflowStatusBody, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	for _, s := range statuses {
		if strings.EqualFold(s.Name, ref) {
			return s.Name, true
		}
	}
	for _, s := range statuses {
		if strings.EqualFold(s.DisplayName, ref) {
			return s.Name, true
		}
	}
	return "", false
}

func statusBodyNames(statuses []workflowStatusBody) string {
	names := make([]string, len(statuses))
	for i, s := range statuses {
		names[i] = s.Name
	}
	return strings.Join(names, ", ")
}

func transitionPairs(transitions []WorkflowTransition) string {
	if len(transitions) == 0 {
		return "none"
	}
	pairs := make([]string, len(transitions))
	for i, t := range transitions {
		pairs[i] = t.FromStatus + " -> " + t.ToStatus
	}
	return strings.Join(pairs, ", ")
}
