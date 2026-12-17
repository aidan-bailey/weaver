package model

import (
	"time"

	"github.com/google/uuid"
)

// Transition action types: what an action does to the work item's agent session.
const (
	TransitionActionStartSession  = "start_session"
	TransitionActionPromptSession = "prompt_session"
	TransitionActionEndSession    = "end_session"
	// TransitionActionRunAgent runs an assistant agent on the work item,
	// unattended, in the item's chat with that agent: a skill, a prompt or both.
	TransitionActionRunAgent = "run_agent"
	// TransitionActionRunAssistantSkill is the deprecated name of
	// run_agent naming the Assistant. TransitionActionService saves an action
	// that says it as run_agent, and no read returns it.
	TransitionActionRunAssistantSkill = "run_assistant_skill"
)

// Session policies: how an action treats the work item's active agent session.
// A work item has at most one active session (loom_sessions_active).
const (
	// SessionPolicyNew starts a new session, and fails if the item already has an active one.
	SessionPolicyNew = "new"
	// SessionPolicyReuse prompts the active session, and fails without one.
	SessionPolicyReuse = "reuse"
	// SessionPolicyReuseOrNew prompts the active session, or starts one.
	SessionPolicyReuseOrNew = "reuse_or_new"
	// SessionPolicyEnd optionally sends a final prompt, then ends the active session.
	SessionPolicyEnd = "end"
	// SessionPolicyItemChat runs in the work item's assistant chat, the only
	// policy of a run_agent action.
	SessionPolicyItemChat = "item_chat"
)

// TransitionActionContextFields lists the work item data an action can send
// along with its prompt, in display order.
var TransitionActionContextFields = []string{
	"title",
	"description",
	"comments",
	"repositories",
	"relations",
	"labels",
	"sub_items",
}

// TransitionActionPlaceholders lists the names a prompt template may use as
// {{name}}: every context field, plus the item's scalar fields and the
// transition being taken.
var TransitionActionPlaceholders = append(append([]string{}, TransitionActionContextFields...),
	"display_id",
	"type",
	"status",
	"priority",
	"complexity",
	"from_status",
	"to_status",
	"project_key",
	"url",
)

// TransitionAction is an agentic action attached to a workflow transition,
// run when a human moves a work item across that transition.
type TransitionAction struct {
	ID                  uuid.UUID  `json:"id"`
	TransitionID        uuid.UUID  `json:"transition_id"`
	ActionType          string     `json:"action_type"`
	Prompt              *string    `json:"prompt,omitempty"`
	ContextFields       []string   `json:"context_fields"`
	SessionPolicy       string     `json:"session_policy"`
	PostOutputAsComment bool       `json:"post_output_as_comment"`
	SkillName           *string    `json:"skill_name"`      // run_agent or start_session: the skill it runs, if any
	Agent               *string    `json:"agent"`           // run_agent: the key of the agent it runs; start_session: the session agent it runs as, if any; read through the join, so a deleted agent's key stays
	AgentID             *uuid.UUID `json:"-"`               // the agent's row id
	AllowHomeRepo       bool       `json:"allow_home_repo"` // start_session only: run in the project's home repository when the item has none or several
	ContinueBranch      bool       `json:"continue_branch"` // start_session only: continue the item's open pull request's branch, when it has one
	Enabled             bool       `json:"enabled"`
	Position            int        `json:"position"`
	CreatedBy           *uuid.UUID `json:"created_by,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// TransitionActionTypeRule is what one action type allows: the session
// policies it can run with, and whether it needs a prompt or an agent.
// SkillRequired is kept for old clients and is always false: a run_agent
// action needs a skill or a prompt, not a skill.
type TransitionActionTypeRule struct {
	Type            string   `json:"type"`
	SessionPolicies []string `json:"session_policies"`
	PromptRequired  bool     `json:"prompt_required"`
	SkillRequired   bool     `json:"skill_required"`
	AgentRequired   bool     `json:"agent_required"`
	// AgentOptional: the type may name an agent but needs none (start_session,
	// whose agent is a session agent).
	AgentOptional bool `json:"agent_optional"`
}

// TransitionActionAgentOption is an agent a run_agent action may name: one
// whose unattended rule isn't off.
type TransitionActionAgentOption struct {
	Key            string `json:"key"`
	Name           string `json:"name"`
	UnattendedRule string `json:"unattended_rule"`
}

// TransitionActionSessionAgent is a session agent a start_session action may
// name.
type TransitionActionSessionAgent struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// TransitionActionOptions is the rule set that validates a transition action,
// served to admin clients so none keeps its own copy.
type TransitionActionOptions struct {
	ActionTypes     []TransitionActionTypeRule     `json:"action_types"`
	Agents          []TransitionActionAgentOption  `json:"agents"`
	SessionAgents   []TransitionActionSessionAgent `json:"session_agents"` // never null
	ContextFields   []string                       `json:"context_fields"`
	Placeholders    []string                       `json:"placeholders"`
	PromptMaxLength int                            `json:"prompt_max_length"`
}

// TransitionScope is a transition together with its workflow's scope, which
// decides whether actions may attach to it.
type TransitionScope struct {
	Transition        WorkflowTransition
	WorkflowProjectID *uuid.UUID
}
