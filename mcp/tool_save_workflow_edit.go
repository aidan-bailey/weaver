package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// The edit path of save_workflow: read the workflow, apply the listed changes
// to its full lists, and PATCH them back.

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
		t, ok, err := findTransition(cur, entry)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("nothing was saved: drops_actions_on %q: %v", entry, err)), nil
		}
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
			var err error
			if name, ok, err = resolveStatusName(base, ch.Name); err != nil {
				return nil, nil, nil, fmt.Errorf("statuses[%d]: %w", i, err)
			} else if !ok {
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
			// A name that is another status's display name more likely means
			// that status than a new one, so the entry is refused rather than
			// read either way.
			if shown, ok, err := matchDisplayName(bodyLabels(list), name); err != nil {
				return nil, nil, nil, fmt.Errorf("statuses[%d]: %w", i, err)
			} else if ok {
				return nil, nil, nil, fmt.Errorf("statuses[%d]: %q is the display name of %s, not a status name: give the status name (%s) to change it, or another name to add a status", i, name, shown, shown)
			}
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
		from, ok, err := resolveStatusName(against, ch.From)
		if err != nil {
			return nil, nil, fmt.Errorf("transitions[%d]: from %w", i, err)
		}
		if !ok {
			return nil, nil, fmt.Errorf("transitions[%d]: from %q is not a status of this workflow (its statuses %s: %s)", i, ch.From, which, statusBodyNames(against))
		}
		to, ok, err := resolveStatusName(against, ch.To)
		if err != nil {
			return nil, nil, fmt.Errorf("transitions[%d]: to %w", i, err)
		}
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

// resolveStatusName finds ref among statuses with matchStatus.
func resolveStatusName(statuses []workflowStatusBody, ref string) (string, bool, error) {
	return matchStatus(bodyLabels(statuses), ref)
}

func bodyLabels(statuses []workflowStatusBody) []statusLabel {
	labels := make([]statusLabel, len(statuses))
	for i, s := range statuses {
		labels[i] = statusLabel{name: s.Name, display: s.DisplayName}
	}
	return labels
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
