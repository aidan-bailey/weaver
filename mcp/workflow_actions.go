package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// Tools that read a system workflow and the agentic actions attached to its
// transitions. The admin routes are not namespaced.

// promptGrammarSentence states the prompt template grammar the API enforces
// (tokenizePromptTemplate in api/internal/service/prompt_template.go).
const promptGrammarSentence = `{{name}} inserts a placeholder; \{{ and \}} write a literal {{ and }}`

// WorkflowDetail is a workflow with its transitions.
type WorkflowDetail struct {
	ID          string               `json:"id"`
	ProjectID   *string              `json:"project_id,omitempty"`
	Name        string               `json:"name"`
	IsDefault   bool                 `json:"is_default"`
	Statuses    []WorkflowStatus     `json:"statuses"`
	Transitions []WorkflowTransition `json:"transitions"`
}

// WorkflowTransition is a move between two statuses, named by status name.
type WorkflowTransition struct {
	ID         string  `json:"id"`
	FromStatus string  `json:"from_status"`
	ToStatus   string  `json:"to_status"`
	Name       *string `json:"name,omitempty"`
}

// TransitionAction is an agentic action run when a work item takes a transition.
type TransitionAction struct {
	ID                  string   `json:"id"`
	TransitionID        string   `json:"transition_id"`
	ActionType          string   `json:"action_type"`
	Prompt              *string  `json:"prompt"`
	ContextFields       []string `json:"context_fields"`
	SessionPolicy       string   `json:"session_policy"`
	PostOutputAsComment bool     `json:"post_output_as_comment"`
	Enabled             bool     `json:"enabled"`
	Position            int      `json:"position"`
}

// TransitionActionTypeRule is what one action type allows.
type TransitionActionTypeRule struct {
	Type            string   `json:"type"`
	SessionPolicies []string `json:"session_policies"`
	PromptRequired  bool     `json:"prompt_required"`
}

// TransitionActionOptions is the rule set that validates a transition action.
type TransitionActionOptions struct {
	ActionTypes     []TransitionActionTypeRule `json:"action_types"`
	ContextFields   []string                   `json:"context_fields"`
	Placeholders    []string                   `json:"placeholders"`
	PromptMaxLength int                        `json:"prompt_max_length"`
}

func transitionActionsPath(workflowID, transitionID string) string {
	return "/api/v1/admin/workflows/" + url.PathEscape(workflowID) +
		"/transitions/" + url.PathEscape(transitionID) + "/actions"
}

// getData GETs path and returns the response's "data" payload decoded into out.
func (c *Client) getData(path, what string, out any) error {
	data, err := c.doRequest("GET", path, nil)
	if err != nil {
		return err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if err := json.Unmarshal(resp.Data, out); err != nil {
		return fmt.Errorf("decode %s: %w", what, err)
	}
	return nil
}

func (c *Client) GetWorkflow(id string) (*WorkflowDetail, error) {
	var w WorkflowDetail
	if err := c.getData("/api/v1/admin/workflows/"+url.PathEscape(id), "workflow", &w); err != nil {
		return nil, err
	}
	return &w, nil
}

func (c *Client) ListTransitionActions(workflowID, transitionID string) ([]TransitionAction, error) {
	var actions []TransitionAction
	if err := c.getData(transitionActionsPath(workflowID, transitionID), "transition actions", &actions); err != nil {
		return nil, err
	}
	return actions, nil
}

func (c *Client) GetTransitionActionOptions() (*TransitionActionOptions, error) {
	var opts TransitionActionOptions
	if err := c.getData("/api/v1/admin/workflows/transition-action-options", "transition action options", &opts); err != nil {
		return nil, err
	}
	return &opts, nil
}

// --- Tools ---

func listWorkflowsTool() mcp.Tool {
	return mcp.NewTool("list_workflows",
		mcp.WithDescription("List the system-wide workflows with their statuses; agentic actions attach only to these."),
	)
}

func getWorkflowTool() mcp.Tool {
	return mcp.NewTool("get_workflow",
		mcp.WithDescription("Get a workflow: its statuses, transitions with IDs, every transition's agentic actions with full prompts, and a Rules section listing the valid action types and their session policies, context fields and placeholders; call it before creating or changing actions. "+promptGrammarSentence+"."),
		mcp.WithString("workflow_id", mcp.Required(), mcp.Description("Workflow ID, from list_workflows")),
	)
}

func listTransitionActionsTool() mcp.Tool {
	return mcp.NewTool("list_transition_actions",
		mcp.WithDescription("List one transition's agentic actions, in run order, with full prompts."),
		mcp.WithString("workflow_id", mcp.Required(), mcp.Description("Workflow ID, from list_workflows")),
		mcp.WithString("transition_id", mcp.Required(), mcp.Description("Transition ID, from get_workflow")),
	)
}

// --- Handlers ---

func handleListWorkflows(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	workflows, err := client.ListWorkflows()
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to list workflows: %v", err)), nil
	}
	if len(workflows) == 0 {
		return mcp.NewToolResultText("No workflows found."), nil
	}

	var sb strings.Builder
	for _, w := range workflows {
		fmt.Fprintf(&sb, "- **%s** (ID: %s)", w.Name, w.ID)
		if w.IsDefault {
			sb.WriteString(" (default)")
		}
		if w.ProjectID != nil {
			sb.WriteString(" (project workflow)")
		}
		sb.WriteString("\n")
		for _, s := range w.Statuses {
			fmt.Fprintf(&sb, "  - %s (%s, %s)\n", s.DisplayName, s.Name, s.Category)
		}
	}
	return mcp.NewToolResultText(sb.String()), nil
}

func handleGetWorkflow(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	id, err := request.RequireString("workflow_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	workflow, err := client.GetWorkflow(id)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to get workflow: %v", err)), nil
	}

	isProject := workflow.ProjectID != nil
	actions := make(map[string][]TransitionAction, len(workflow.Transitions))
	if !isProject {
		for _, t := range workflow.Transitions {
			list, err := client.ListTransitionActions(workflow.ID, t.ID)
			if err != nil {
				return mcp.NewToolResultError(fmt.Sprintf("Failed to list actions of transition %s: %v", t.ID, err)), nil
			}
			actions[t.ID] = list
		}
	}
	options, err := client.GetTransitionActionOptions()
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to get the action rules: %v", err)), nil
	}

	return mcp.NewToolResultText(formatWorkflow(workflow, actions, options)), nil
}

func handleListTransitionActions(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	workflowID, err := request.RequireString("workflow_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	transitionID, err := request.RequireString("transition_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	actions, err := client.ListTransitionActions(workflowID, transitionID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to list transition actions: %v", err)), nil
	}
	if len(actions) == 0 {
		return mcp.NewToolResultText("No actions on this transition."), nil
	}
	var sb strings.Builder
	for _, a := range actions {
		formatTransitionAction(&sb, a)
	}
	return mcp.NewToolResultText(sb.String()), nil
}

// --- Formatting ---

func formatWorkflow(w *WorkflowDetail, actions map[string][]TransitionAction, options *TransitionActionOptions) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s\n\nID: %s\n", w.Name, w.ID)
	if w.IsDefault {
		sb.WriteString("This is the default workflow.\n")
	}

	sb.WriteString("\n## Statuses\n\n")
	labels := make(map[string]string, len(w.Statuses))
	for _, s := range w.Statuses {
		labels[s.Name] = fmt.Sprintf("%s (%s)", s.DisplayName, s.Name)
		fmt.Fprintf(&sb, "- %s (%s)\n", s.DisplayName, s.Category)
	}

	sb.WriteString("\n## Transitions\n")
	if w.ProjectID != nil {
		sb.WriteString("\nThis is a project workflow: actions can't attach to it, so none are listed.\n")
	}
	for _, t := range w.Transitions {
		from, ok := labels[t.FromStatus]
		if !ok {
			from = t.FromStatus
		}
		to, ok := labels[t.ToStatus]
		if !ok {
			to = t.ToStatus
		}
		fmt.Fprintf(&sb, "\n### %s → %s\n\nTransition ID: %s\n", from, to, t.ID)
		if t.Name != nil && *t.Name != "" {
			fmt.Fprintf(&sb, "Name: %s\n", *t.Name)
		}
		if w.ProjectID != nil {
			continue
		}
		list := actions[t.ID]
		if len(list) == 0 {
			sb.WriteString("\nNo actions\n")
			continue
		}
		sb.WriteString("\n")
		for _, a := range list {
			formatTransitionAction(&sb, a)
		}
	}

	formatActionRules(&sb, options)
	return sb.String()
}

// formatTransitionAction writes one action: a summary line, then its full
// prompt in a fenced block that no backtick run in the prompt can close.
func formatTransitionAction(sb *strings.Builder, a TransitionAction) {
	state := "enabled"
	if !a.Enabled {
		state = "disabled"
	}
	fmt.Fprintf(sb, "- Action %s: %s, session policy %s, %s, position %d, post output as comment: %t\n",
		a.ID, a.ActionType, a.SessionPolicy, state, a.Position, a.PostOutputAsComment)
	if len(a.ContextFields) == 0 {
		sb.WriteString("  Context fields: none\n")
	} else {
		fmt.Fprintf(sb, "  Context fields: %s\n", strings.Join(a.ContextFields, ", "))
	}
	if a.Prompt == nil || *a.Prompt == "" {
		sb.WriteString("  Prompt: none\n")
		return
	}
	fence := promptFence(*a.Prompt)
	fmt.Fprintf(sb, "  Prompt:\n%s\n%s\n%s\n", fence, *a.Prompt, fence)
}

// promptFence returns a backtick fence one longer than the longest backtick
// run in text, and at least four.
func promptFence(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(4, longest+1))
}

func formatActionRules(sb *strings.Builder, o *TransitionActionOptions) {
	sb.WriteString("\n## Rules\n\nAction types and their session policies:\n")
	for _, r := range o.ActionTypes {
		suffix := ""
		if !r.PromptRequired {
			suffix = " (prompt optional)"
		}
		fmt.Fprintf(sb, "- %s: %s%s\n", r.Type, strings.Join(r.SessionPolicies, ", "), suffix)
	}
	fmt.Fprintf(sb, "\nContext fields: %s\n", strings.Join(o.ContextFields, ", "))
	fmt.Fprintf(sb, "Placeholders: %s\n", strings.Join(o.Placeholders, ", "))
	fmt.Fprintf(sb, "Prompt limit: %d characters. %s.\n", o.PromptMaxLength, promptGrammarSentence)
}
