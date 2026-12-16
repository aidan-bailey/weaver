package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// get_workflows: the system's workflows, or chosen ones in full with their
// transitions' agentic actions. The routes are admin-only and not namespaced.

func getWorkflowsTool(string) mcp.Tool {
	return rawTool("get_workflows",
		"No args: every workflow's statuses; given workflows, also agent settings, transitions, each transition's actions with prompts, and the action rules. System admins only.",
		`{"type":"object","properties":{
"workflows":{"type":"array","items":{"type":"string"},"description":"Names or IDs"}}}`)
}

// isForbidden reports whether err is the API's HTTP 403.
func isForbidden(err error) bool {
	s := err.Error()
	return strings.Contains(s, "(HTTP 403") || strings.HasPrefix(s, "HTTP 403")
}

// workflowsForbidden is the result for a caller who is not a system
// administrator.
func workflowsForbidden(err error) *mcp.CallToolResult {
	return mcp.NewToolResultError("get_workflows needs a system administrator: the workflow routes answered HTTP 403 (" + err.Error() +
		"). A project's statuses need no admin: get_projects lists them")
}

func handleGetWorkflows(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args struct {
		Workflows []string `json:"workflows"`
	}
	if err := request.BindArguments(&args); err != nil {
		return mcp.NewToolResultError("invalid arguments: " + err.Error()), nil
	}
	if len(args.Workflows) > 0 {
		if err := checkTargets(len(args.Workflows), "workflows"); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
	}
	c, err := apiClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(args.Workflows) == 0 {
		return listWorkflowsResult(c), nil
	}
	return workflowDetailsResult(c, args.Workflows), nil
}

// listWorkflowsResult prints every workflow with its statuses. A workflow is
// printed by name, with its ID only when another workflow has the same name.
func listWorkflowsResult(c *Client) *mcp.CallToolResult {
	workflows, err := c.ListWorkflows()
	if err != nil {
		if isForbidden(err) {
			return workflowsForbidden(err)
		}
		return mcp.NewToolResultError("listing workflows: " + err.Error())
	}
	var out output
	if len(workflows) == 0 {
		out.add("No workflows.\n")
		return out.result()
	}
	seen := map[string]int{}
	for _, w := range workflows {
		seen[strings.ToLower(w.Name)]++
	}
	var notShown []string
	for _, w := range workflows {
		var sb strings.Builder
		fmt.Fprintf(&sb, "- **%s**", w.Name)
		if seen[strings.ToLower(w.Name)] > 1 {
			fmt.Fprintf(&sb, " (id %s)", w.ID)
		}
		if w.IsDefault {
			sb.WriteString(" (default)")
		}
		if w.ProjectID != nil {
			sb.WriteString(" (project workflow)")
		}
		if w.AgentMovesItems {
			sb.WriteString(" (agent sessions move items)")
		}
		sb.WriteString("\n")
		for _, s := range w.Statuses {
			fmt.Fprintf(&sb, "  - %s (%s, %s)\n", s.Name, s.DisplayName, s.Category)
		}
		if !out.add(sb.String()) {
			notShown = append(notShown, w.Name)
		}
	}
	if len(notShown) > 0 {
		out.left("workflows not shown, call get_workflows with them: " + strings.Join(notShown, ", "))
	}
	return out.result()
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// mergedStatusLabel names the status a merge moves items to, as "Display
// (name)", or "(nothing)" when none is set.
func mergedStatusLabel(w *WorkflowDetail) string {
	if w.MergedStatus == nil || *w.MergedStatus == "" {
		return "(nothing)"
	}
	for _, s := range w.Statuses {
		if s.Name == *w.MergedStatus {
			return fmt.Sprintf("%s (%s)", s.DisplayName, s.Name)
		}
	}
	return *w.MergedStatus
}

// resolveWorkflow resolves a workflow by name or ID to its ID.
func resolveWorkflow(c *Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if isUUID(ref) {
		return ref, nil
	}
	got, err := resolveNamed("workflow", ref, "workflows|named", func() ([]named, error) {
		workflows, err := c.ListWorkflows()
		if err != nil {
			return nil, err
		}
		out := make([]named, len(workflows))
		for i, w := range workflows {
			label := w.Name
			if w.ProjectID != nil {
				label += " (project workflow)"
			}
			out[i] = named{ID: w.ID, Names: []string{w.Name}, Label: label}
		}
		return out, nil
	})
	return got.ID, err
}

// workflowRead is one workflow as read, or why it could not be.
type workflowRead struct {
	ref string
	w   *WorkflowDetail
	err error
}

// actionJob reads one transition's actions, or (transition -1) the rules.
type actionJob struct {
	workflow, transition int
}

type actionRead struct {
	actions []TransitionAction
	options *TransitionActionOptions
	err     error
}

func workflowDetailsResult(c *Client, refs []string) *mcp.CallToolResult {
	reads := make([]workflowRead, len(refs))
	for i, ref := range refs {
		reads[i].ref = ref
		id, err := resolveWorkflow(c, ref)
		if err != nil {
			if isForbidden(err) {
				return workflowsForbidden(err)
			}
			reads[i].err = err
			continue
		}
		reads[i].ref = id
	}
	got := parallelMap(len(reads), func(i int) workflowRead {
		r := reads[i]
		if r.err != nil {
			return r
		}
		r.w, r.err = c.GetWorkflow(r.ref)
		return r
	})
	for i := range got {
		if got[i].err != nil && isForbidden(got[i].err) {
			return workflowsForbidden(got[i].err)
		}
		if got[i].err != nil {
			got[i].ref = refs[i]
		}
	}

	// Actions attach to system workflows only; read every transition's
	// actions, and the rules once, together.
	var jobs []actionJob
	for i, r := range got {
		if r.err != nil || r.w.ProjectID != nil {
			continue
		}
		for t := range r.w.Transitions {
			jobs = append(jobs, actionJob{workflow: i, transition: t})
		}
	}
	if len(jobs) > 0 {
		jobs = append(jobs, actionJob{workflow: -1, transition: -1})
	}
	results := parallelMap(len(jobs), func(j int) actionRead {
		job := jobs[j]
		if job.workflow < 0 {
			o, err := c.GetTransitionActionOptions()
			return actionRead{options: o, err: err}
		}
		w := got[job.workflow].w
		list, err := c.ListTransitionActions(w.ID, w.Transitions[job.transition].ID)
		return actionRead{actions: list, err: err}
	})
	actions := map[[2]int]actionRead{}
	var rules string
	for j, job := range jobs {
		if results[j].err != nil && isForbidden(results[j].err) {
			return workflowsForbidden(results[j].err)
		}
		if job.workflow < 0 {
			var sb strings.Builder
			if results[j].err != nil {
				fmt.Fprintf(&sb, "\n## Rules\n\nCould not be read: %v\n", results[j].err)
			} else {
				formatActionRules(&sb, results[j].options)
			}
			rules = sb.String()
			continue
		}
		actions[[2]int{job.workflow, job.transition}] = results[j]
	}

	var out output
	failed := 0
	var leftOut []string
	for i, r := range got {
		if r.err != nil {
			failed++
			out.add(fmt.Sprintf("## %s\n\nFAILED: %v\n\n", r.ref, r.err))
			continue
		}
		w := r.w
		var head strings.Builder
		fmt.Fprintf(&head, "## %s\n\n", w.Name)
		if w.IsDefault {
			head.WriteString("The default workflow.\n")
		}
		if w.ProjectID != nil {
			head.WriteString("A project workflow: actions can't attach to it, so none are listed.\n")
		}
		fmt.Fprintf(&head, "\nAgent sessions move items: %s\nOn merge, items move to: %s\n", yesNo(w.AgentMovesItems), mergedStatusLabel(w))
		head.WriteString("\n### Statuses\n\n")
		for _, s := range w.Statuses {
			fmt.Fprintf(&head, "- %s (%s, %s)\n", s.Name, s.DisplayName, s.Category)
		}
		head.WriteString("\n### Transitions\n")
		if len(w.Transitions) == 0 {
			head.WriteString("\nNone.\n")
		}
		if len(head.String()) > out.room()-len(rules) {
			leftOut = append(leftOut, w.Name+" (all of it)")
			continue
		}
		out.add(head.String())
		var cut []string
		for t, tr := range w.Transitions {
			var sb strings.Builder
			fmt.Fprintf(&sb, "\n#### %s → %s\n\nTransition ID: %s\n", tr.FromStatus, tr.ToStatus, tr.ID)
			if tr.Name != nil && *tr.Name != "" {
				fmt.Fprintf(&sb, "Name: %s\n", *tr.Name)
			}
			if w.ProjectID == nil {
				a := actions[[2]int{i, t}]
				switch {
				case a.err != nil:
					fmt.Fprintf(&sb, "\nActions could not be read: %v\n", a.err)
				case len(a.actions) == 0:
					sb.WriteString("\nNo actions\n")
				default:
					sb.WriteString("\n")
					for _, act := range a.actions {
						formatTransitionAction(&sb, act)
					}
				}
			}
			if len(sb.String()) > out.room()-len(rules) {
				cut = append(cut, tr.FromStatus+" → "+tr.ToStatus)
				continue
			}
			out.add(sb.String())
		}
		if len(cut) > 0 {
			leftOut = append(leftOut, fmt.Sprintf("%s: transitions %s", w.Name, strings.Join(cut, ", ")))
		}
		out.add("\n")
	}
	out.add(rules)
	if len(leftOut) > 0 {
		hint := "call get_workflows with fewer workflows"
		if len(refs) == 1 {
			hint = "their prompts did not fit in one result"
		}
		out.left("did not fit: " + strings.Join(leftOut, "; ") + ". " + hint)
	}
	if failed == len(refs) {
		return mcp.NewToolResultError(out.text())
	}
	return out.result()
}
