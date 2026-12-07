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

// writeTransitionAction sends body with method to path and decodes the one
// action the API answers with.
func (c *Client) writeTransitionAction(method, path string, body any) (*TransitionAction, error) {
	data, err := c.doRequest(method, path, body)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var a TransitionAction
	if err := json.Unmarshal(resp.Data, &a); err != nil {
		return nil, fmt.Errorf("decode transition action: %w", err)
	}
	return &a, nil
}

func (c *Client) CreateTransitionAction(workflowID, transitionID string, body map[string]any) (*TransitionAction, error) {
	return c.writeTransitionAction("POST", transitionActionsPath(workflowID, transitionID), body)
}

func (c *Client) UpdateTransitionAction(workflowID, transitionID, actionID string, body map[string]any) (*TransitionAction, error) {
	return c.writeTransitionAction("PATCH", transitionActionsPath(workflowID, transitionID)+"/"+url.PathEscape(actionID), body)
}

// DeleteTransitionAction deletes an action; the API answers 204 with no body.
func (c *Client) DeleteTransitionAction(workflowID, transitionID, actionID string) error {
	_, err := c.doRequest("DELETE", transitionActionsPath(workflowID, transitionID)+"/"+url.PathEscape(actionID), nil)
	return err
}

func (c *Client) ReorderTransitionActions(workflowID, transitionID string, actionIDs []string) ([]TransitionAction, error) {
	data, err := c.doRequest("PUT", transitionActionsPath(workflowID, transitionID)+"/order", map[string]any{"action_ids": actionIDs})
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var actions []TransitionAction
	if err := json.Unmarshal(resp.Data, &actions); err != nil {
		return nil, fmt.Errorf("decode transition actions: %w", err)
	}
	return actions, nil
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

func createTransitionActionTool() mcp.Tool {
	return mcp.NewTool("create_transition_action",
		mcp.WithDescription("Add an agentic action to a transition of a system workflow; it runs when a work item takes that transition, after the actions already there. "+
			"action_type: start_session starts a new agent session on the work item and sends it the prompt; prompt_session sends the prompt to an existing session; end_session ends the work item's session (its prompt is optional). "+
			"session_policy defaults to end for end_session and otherwise reuse_or_new; get_workflow's Rules section lists the valid values for each type. "+
			promptGrammarSentence+". Only one action per transition may post its output as a comment."),
		mcp.WithString("workflow_id", mcp.Required(), mcp.Description("Workflow ID, from list_workflows")),
		mcp.WithString("transition_id", mcp.Required(), mcp.Description("Transition ID, from get_workflow")),
		mcp.WithString("action_type", mcp.Required(), mcp.Description("start_session, prompt_session or end_session")),
		mcp.WithString("session_policy", mcp.Description("Valid values depend on action_type; see get_workflow's Rules section")),
		mcp.WithString("prompt", mcp.Description("Prompt template sent to the session; required except for end_session")),
		mcp.WithArray("context_fields", mcp.WithStringItems(), mcp.Description("Work item fields to attach to the prompt, from get_workflow's Rules section")),
		mcp.WithBoolean("post_output_as_comment", mcp.Description("Post the session's output as a comment on the work item")),
		mcp.WithBoolean("enabled", mcp.Description("Whether the action runs; defaults to true")),
	)
}

func updateTransitionActionTool() mcp.Tool {
	return mcp.NewTool("update_transition_action",
		mcp.WithDescription("Change an agentic action. An omitted argument is kept as it is. \"prompt\": \"\" clears the prompt (accepted only on end_session), \"context_fields\": [] clears the fields, and \"enabled\": false switches the action off. "+
			promptGrammarSentence+". Only one action per transition may post its output as a comment."),
		mcp.WithString("workflow_id", mcp.Required(), mcp.Description("Workflow ID, from list_workflows")),
		mcp.WithString("transition_id", mcp.Required(), mcp.Description("Transition ID, from get_workflow")),
		mcp.WithString("action_id", mcp.Required(), mcp.Description("Action ID, from get_workflow or list_transition_actions")),
		mcp.WithString("action_type", mcp.Description("start_session, prompt_session or end_session")),
		mcp.WithString("session_policy", mcp.Description("Valid values depend on action_type; see get_workflow's Rules section")),
		mcp.WithString("prompt", mcp.Description("New prompt template; \"\" clears it")),
		mcp.WithArray("context_fields", mcp.WithStringItems(), mcp.Description("New context fields; [] clears them")),
		mcp.WithBoolean("post_output_as_comment", mcp.Description("Post the session's output as a comment on the work item")),
		mcp.WithBoolean("enabled", mcp.Description("false switches the action off, true on")),
	)
}

func deleteTransitionActionTool() mcp.Tool {
	return mcp.NewTool("delete_transition_action",
		mcp.WithDescription("Delete an agentic action permanently. Prefer update_transition_action with enabled: false when the action may be wanted back."),
		mcp.WithString("workflow_id", mcp.Required(), mcp.Description("Workflow ID, from list_workflows")),
		mcp.WithString("transition_id", mcp.Required(), mcp.Description("Transition ID, from get_workflow")),
		mcp.WithString("action_id", mcp.Required(), mcp.Description("Action ID, from get_workflow or list_transition_actions")),
	)
}

func reorderTransitionActionsTool() mcp.Tool {
	return mcp.NewTool("reorder_transition_actions",
		mcp.WithDescription("Set the run order of a transition's agentic actions. List every action of the transition exactly once, in the order they should run."),
		mcp.WithString("workflow_id", mcp.Required(), mcp.Description("Workflow ID, from list_workflows")),
		mcp.WithString("transition_id", mcp.Required(), mcp.Description("Transition ID, from get_workflow")),
		mcp.WithArray("action_ids", mcp.Required(), mcp.WithStringItems(), mcp.Description("Every action ID of the transition, in the new order")),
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

// actionBody builds a create or update body from the keys the model gave: a
// key is sent exactly when it is present, so an update keeps what it omits and
// "prompt": "" or "context_fields": [] clears the field.
func actionBody(args map[string]any) (map[string]any, error) {
	body := map[string]any{}
	for _, key := range []string{"action_type", "session_policy", "prompt"} {
		v, ok := args[key]
		if !ok {
			continue
		}
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s must be a string", key)
		}
		body[key] = str
	}
	if v, ok := args["context_fields"]; ok {
		fields, err := stringList(v, "context_fields")
		if err != nil {
			return nil, err
		}
		body["context_fields"] = fields
	}
	for _, key := range []string{"post_output_as_comment", "enabled"} {
		v, ok := args[key]
		if !ok {
			continue
		}
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("%s must be a boolean", key)
		}
		body[key] = b
	}
	return body, nil
}

// stringList reads a JSON array of strings; mcp-go delivers it as []any.
func stringList(v any, name string) ([]string, error) {
	items, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be an array of strings", name)
	}
	out := make([]string, 0, len(items))
	for i, item := range items {
		str, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s[%d] must be a string", name, i)
		}
		out = append(out, str)
	}
	return out, nil
}

// requireStrings reads the named required string arguments, in order.
func requireStrings(request mcp.CallToolRequest, names ...string) ([]string, error) {
	out := make([]string, 0, len(names))
	for _, name := range names {
		v, err := request.RequireString(name)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func handleCreateTransitionAction(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ids, err := requireStrings(request, "workflow_id", "transition_id", "action_type")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	body, err := actionBody(request.GetArguments())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	action, err := client.CreateTransitionAction(ids[0], ids[1], body)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to create transition action: %v", err)), nil
	}
	var sb strings.Builder
	sb.WriteString("Created action:\n")
	formatTransitionAction(&sb, *action)
	return mcp.NewToolResultText(sb.String()), nil
}

func handleUpdateTransitionAction(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ids, err := requireStrings(request, "workflow_id", "transition_id", "action_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	body, err := actionBody(request.GetArguments())
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	action, err := client.UpdateTransitionAction(ids[0], ids[1], ids[2], body)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to update transition action: %v", err)), nil
	}
	var sb strings.Builder
	sb.WriteString("Updated action:\n")
	formatTransitionAction(&sb, *action)
	return mcp.NewToolResultText(sb.String()), nil
}

func handleDeleteTransitionAction(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ids, err := requireStrings(request, "workflow_id", "transition_id", "action_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	if err := client.DeleteTransitionAction(ids[0], ids[1], ids[2]); err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to delete transition action: %v", err)), nil
	}
	return mcp.NewToolResultText("Deleted action " + ids[2]), nil
}

func handleReorderTransitionActions(_ context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	client, err := getClient()
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	ids, err := requireStrings(request, "workflow_id", "transition_id")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	raw, ok := request.GetArguments()["action_ids"]
	if !ok {
		return mcp.NewToolResultError("required argument \"action_ids\" not found"), nil
	}
	actionIDs, err := stringList(raw, "action_ids")
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	actions, err := client.ReorderTransitionActions(ids[0], ids[1], actionIDs)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("Failed to reorder transition actions: %v", err)), nil
	}
	var sb strings.Builder
	sb.WriteString("Actions in the new order:\n")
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
