package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// The API calls and the formatting for system workflows and the agentic
// actions attached to their transitions, which get_workflows,
// save_transition_actions and delete use. The admin routes are not namespaced.

// promptGrammarSentence states the prompt template grammar the API enforces
// (tokenizePromptTemplate in api/internal/service/prompt_template.go).
const promptGrammarSentence = `{{name}} inserts a placeholder; \{{ and \}} write a literal {{ and }}`

// WorkflowDetail is a workflow with its transitions.
type WorkflowDetail struct {
	ID          string               `json:"id"`
	ProjectID   *string              `json:"project_id,omitempty"`
	Name        string               `json:"name"`
	Description *string              `json:"description,omitempty"`
	IsDefault   bool                 `json:"is_default"`
	Statuses    []WorkflowStatus     `json:"statuses"`
	Transitions []WorkflowTransition `json:"transitions"`
	// AgentMovesItems and MergedStatus are the workflow's two agent settings:
	// whether a session started on an item moves it through the statuses, and
	// the status (by name) the item moves to when its pull request merges.
	AgentMovesItems bool    `json:"agent_moves_items"`
	MergedStatus    *string `json:"merged_status"`
}

// workflowStatusBody, workflowTransitionBody and workflowSaveBody are what
// POST and PATCH /api/v1/admin/workflows take (createWorkflowStatusDTO,
// createWorkflowTransDTO and createWorkflowRequest in
// api/internal/handler/workflow.go). A transition names its statuses by status
// name. On a PATCH, a body with statuses replaces the whole list.
type workflowStatusBody struct {
	Name        string  `json:"name"`
	DisplayName string  `json:"display_name"`
	Category    string  `json:"category"`
	Position    int     `json:"position"`
	Color       *string `json:"color,omitempty"`
}

type workflowTransitionBody struct {
	FromStatus string  `json:"from_status"`
	ToStatus   string  `json:"to_status"`
	Name       *string `json:"name,omitempty"`
}

type workflowSaveBody struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	// AgentMovesItems and MergedStatus are left out when nil, which keeps the
	// stored value; a MergedStatus of "" clears it.
	AgentMovesItems *bool                    `json:"agent_moves_items,omitempty"`
	MergedStatus    *string                  `json:"merged_status,omitempty"`
	Statuses        []workflowStatusBody     `json:"statuses"`
	Transitions     []workflowTransitionBody `json:"transitions"`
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
	Agent               *string  `json:"agent"`
	Prompt              *string  `json:"prompt"`
	ContextFields       []string `json:"context_fields"`
	SessionPolicy       string   `json:"session_policy"`
	SkillName           *string  `json:"skill_name"`
	PostOutputAsComment bool     `json:"post_output_as_comment"`
	AllowHomeRepo       bool     `json:"allow_home_repo"`
	ContinueBranch      bool     `json:"continue_branch"`
	Enabled             bool     `json:"enabled"`
	Position            int      `json:"position"`
}

// TransitionActionTypeRule is what one action type allows.
type TransitionActionTypeRule struct {
	Type            string   `json:"type"`
	SessionPolicies []string `json:"session_policies"`
	PromptRequired  bool     `json:"prompt_required"`
	SkillRequired   bool     `json:"skill_required"`
	AgentRequired   bool     `json:"agent_required"`
	AgentOptional   bool     `json:"agent_optional"`
}

// TransitionActionAgent is an agent a move may run: one whose unattended rule
// is not off.
type TransitionActionAgent struct {
	Key            string `json:"key"`
	Name           string `json:"name"`
	UnattendedRule string `json:"unattended_rule"`
}

// TransitionActionOptions is the rule set that validates a transition action.
type TransitionActionOptions struct {
	ActionTypes     []TransitionActionTypeRule `json:"action_types"`
	ContextFields   []string                   `json:"context_fields"`
	Placeholders    []string                   `json:"placeholders"`
	PromptMaxLength int                        `json:"prompt_max_length"`
	Agents          []TransitionActionAgent    `json:"agents"`
	// SessionAgents are the agents a start_session may run as; their
	// UnattendedRule is empty.
	SessionAgents []TransitionActionAgent `json:"session_agents"`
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

// writeWorkflow sends body with method to path and decodes the one workflow
// the API answers with.
func (c *Client) writeWorkflow(method, path string, body workflowSaveBody) (*WorkflowDetail, error) {
	data, err := c.doRequest(method, path, body)
	if err != nil {
		return nil, err
	}
	var resp apiResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	var w WorkflowDetail
	if err := json.Unmarshal(resp.Data, &w); err != nil {
		return nil, fmt.Errorf("decode workflow: %w", err)
	}
	return &w, nil
}

func (c *Client) CreateWorkflow(body workflowSaveBody) (*WorkflowDetail, error) {
	return c.writeWorkflow("POST", "/api/v1/admin/workflows", body)
}

func (c *Client) UpdateWorkflow(id string, body workflowSaveBody) (*WorkflowDetail, error) {
	return c.writeWorkflow("PATCH", "/api/v1/admin/workflows/"+url.PathEscape(id), body)
}

// DeleteWorkflow deletes a workflow; the API answers 204 with no body.
func (c *Client) DeleteWorkflow(id string) error {
	_, err := c.doRequest("DELETE", "/api/v1/admin/workflows/"+url.PathEscape(id), nil)
	return err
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

// actionBody builds a create or update body from the keys the model gave: a
// key is sent exactly when it is present, so an update keeps what it omits and
// "prompt": "" or "context_fields": [] clears the field.
func actionBody(args map[string]any) (map[string]any, error) {
	body := map[string]any{}
	for _, key := range []string{"action_type", "session_policy", "agent", "prompt", "skill_name"} {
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
	for _, key := range []string{"post_output_as_comment", "allow_home_repo", "continue_branch", "enabled"} {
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

// --- Formatting ---

// formatTransitionAction writes one action: a summary line, then its full
// prompt in a fenced block that no backtick run in the prompt can close.
func formatTransitionAction(sb *strings.Builder, a TransitionAction) {
	state := "enabled"
	if !a.Enabled {
		state = "disabled"
	}
	session := "session policy " + a.SessionPolicy
	hasSkill := a.SkillName != nil && *a.SkillName != ""
	switch {
	case a.ActionType == "start_session" && a.Agent != nil && *a.Agent != "":
		session += ", agent " + *a.Agent
		if hasSkill {
			session += ", skill /" + *a.SkillName
		}
	case a.Agent != nil && *a.Agent != "":
		session = "agent " + *a.Agent
		if hasSkill {
			session += ", skill /" + *a.SkillName
		}
	case hasSkill && a.ActionType == "start_session":
		session += ", skill /" + *a.SkillName
	case hasSkill:
		session = "skill /" + *a.SkillName
	}
	home := ""
	if a.ActionType == "start_session" {
		home = fmt.Sprintf(", may run in the home repository: %t, continues the item's branch: %t", a.AllowHomeRepo, a.ContinueBranch)
	}
	fmt.Fprintf(sb, "- Action %s: %s, %s, %s, position %d, post output as comment: %t%s\n",
		a.ID, a.ActionType, session, state, a.Position, a.PostOutputAsComment, home)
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

// formatActionRules prints the rules a transition action is saved under. The
// agents line reads "none" when a type needs an agent and no agent may run
// from a move, so the reader can tell that from a server that lists no agents.
func formatActionRules(sb *strings.Builder, o *TransitionActionOptions) {
	sb.WriteString("\n## Rules\n\nAction types and their session policies:\n")
	agentRequired := false
	for _, r := range o.ActionTypes {
		agentRequired = agentRequired || r.AgentRequired
		suffix := ""
		if !r.PromptRequired {
			suffix = " (prompt optional)"
		}
		if r.SkillRequired {
			suffix += " (skill required)"
		}
		if r.AgentRequired {
			suffix += " (agent required)"
		}
		if r.AgentOptional {
			suffix += " (agent optional)"
		}
		fmt.Fprintf(sb, "- %s: %s%s\n", r.Type, strings.Join(r.SessionPolicies, ", "), suffix)
	}
	if len(o.Agents) > 0 {
		agents := make([]string, len(o.Agents))
		for i, ag := range o.Agents {
			agents[i] = fmt.Sprintf("%s (%s, %s)", ag.Key, ag.Name, ag.UnattendedRule)
		}
		fmt.Fprintf(sb, "\nAgents a move may run: %s\n", strings.Join(agents, ", "))
	} else if agentRequired {
		sb.WriteString("\nAgents a move may run: none\n")
	}
	if len(o.SessionAgents) > 0 {
		agents := make([]string, len(o.SessionAgents))
		for i, ag := range o.SessionAgents {
			agents[i] = fmt.Sprintf("%s (%s)", ag.Key, ag.Name)
		}
		prefix := "\n"
		if len(o.Agents) > 0 || agentRequired {
			prefix = "" // follows the run agents' line
		}
		fmt.Fprintf(sb, "%sAgents a start may run as: %s\n", prefix, strings.Join(agents, ", "))
	}
	fmt.Fprintf(sb, "\nContext fields: %s\n", strings.Join(o.ContextFields, ", "))
	fmt.Fprintf(sb, "Placeholders: %s\n", strings.Join(o.Placeholders, ", "))
	fmt.Fprintf(sb, "Prompt limit: %d characters. %s.\n", o.PromptMaxLength, promptGrammarSentence)
}
