package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// maxTransitionActionPromptLength caps a prompt template, in characters.
const maxTransitionActionPromptLength = 20000

// TransitionActionRepository defines persistence for transition actions.
type TransitionActionRepository interface {
	// GetTransitionScope returns the transition and its workflow's project_id,
	// or ErrNotFound when the transition is not in that workflow.
	GetTransitionScope(ctx context.Context, workflowID, transitionID uuid.UUID) (*model.TransitionScope, error)
	ListByTransition(ctx context.Context, transitionID uuid.UUID) ([]model.TransitionAction, error)
	GetByID(ctx context.Context, transitionID, actionID uuid.UUID) (*model.TransitionAction, error)
	// Create stores the action after the transition's last one, setting its
	// Position, CreatedAt and UpdatedAt.
	Create(ctx context.Context, a *model.TransitionAction) error
	// Update stores every field but position and created_by.
	Update(ctx context.Context, a *model.TransitionAction) error
	Delete(ctx context.Context, transitionID, actionID uuid.UUID) error
	// Reorder sets each action's position to its index in ids, atomically,
	// returning ErrNotFound unless ids covers the transition's actions exactly.
	Reorder(ctx context.Context, transitionID uuid.UUID, ids []uuid.UUID) error
	// ActionsFor returns the enabled actions on a system-wide workflow's
	// from→to transition, by position.
	ActionsFor(ctx context.Context, workflowID uuid.UUID, from, to string) ([]model.TransitionAction, error)
}

// TransitionActionAgents resolves the assistant agents a run_agent action
// names. AssistantAgentService implements it.
type TransitionActionAgents interface {
	ResolveByKey(ctx context.Context, key string) (*ResolvedAgent, error)
	ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error)
	ListResolved(ctx context.Context) ([]ResolvedAgent, error)
}

// TransitionActionService manages the agentic actions attached to workflow
// transitions. Only system admins configure them, and only on system-wide
// workflows.
type TransitionActionService struct {
	repo   TransitionActionRepository
	agents TransitionActionAgents // nil: no run_agent action can be saved
}

// NewTransitionActionService creates a new TransitionActionService.
func NewTransitionActionService(repo TransitionActionRepository) *TransitionActionService {
	return &TransitionActionService{repo: repo}
}

// SetAgents sets what resolves a run_agent action's agent. It is set after
// construction because the agent service is built later in main.
func (s *TransitionActionService) SetAgents(a TransitionActionAgents) { s.agents = a }

// CreateTransitionActionInput holds input for creating a transition action.
// An empty SessionPolicy takes the action type's default; nil flags default
// to true.
type CreateTransitionActionInput struct {
	ActionType          string
	Prompt              *string
	ContextFields       []string
	SessionPolicy       string
	PostOutputAsComment *bool
	AllowHomeRepo       *bool
	// ContinueBranch (start_session only) makes the session work on the
	// item's existing branch; nil is false.
	ContinueBranch *bool
	Enabled        *bool
	// SkillName names the assistant skill a run_agent or start_session action
	// runs.
	SkillName *string
	// Agent is the key of the assistant agent a run_agent action runs, or the
	// session agent a start_session action's session runs as (optional there).
	// The deprecated type run_assistant_skill takes none: it means the Assistant.
	Agent *string
}

// UpdateTransitionActionInput holds a partial update: nil fields are kept.
// An empty Prompt or SkillName clears it, and a non-nil empty ContextFields
// clears them. Changing a run_agent action to another type clears its skill
// unless SkillName says otherwise; changing the type of an action that names
// an agent clears it unless Agent says otherwise; a skill stays valid on
// start_session. An Agent that is sent is resolved again, and a blank one
// clears a start_session action's agent.
type UpdateTransitionActionInput struct {
	ActionType          *string
	Prompt              *string
	ContextFields       []string
	SessionPolicy       *string
	PostOutputAsComment *bool
	AllowHomeRepo       *bool
	ContinueBranch      *bool
	Enabled             *bool
	SkillName           *string
	Agent               *string
}

// List returns a transition's actions in run order, disabled ones included.
func (s *TransitionActionService) List(ctx context.Context, info *model.AuthInfo, workflowID, transitionID uuid.UUID) ([]model.TransitionAction, error) {
	if err := s.authorize(ctx, info, workflowID, transitionID); err != nil {
		return nil, err
	}
	actions, err := s.repo.ListByTransition(ctx, transitionID)
	if err != nil {
		return nil, fmt.Errorf("listing transition actions: %w", err)
	}
	return actions, nil
}

// Create validates and stores a new action after the transition's last one.
func (s *TransitionActionService) Create(ctx context.Context, info *model.AuthInfo, workflowID, transitionID uuid.UUID, input CreateTransitionActionInput) (*model.TransitionAction, error) {
	if err := s.authorize(ctx, info, workflowID, transitionID); err != nil {
		return nil, err
	}
	deprecatedType := input.ActionType == model.TransitionActionRunAssistantSkill
	if deprecatedType {
		if input.Agent != nil {
			return nil, errDeprecatedTypeConflict()
		}
		input.ActionType = model.TransitionActionRunAgent
		input.Agent = strPtr(assistant.AgentKeyAssistant)
	}

	taken, err := s.postOutputTaken(ctx, transitionID, uuid.Nil)
	if err != nil {
		return nil, err
	}
	// A run_agent action never posts: its run reports through the item chat. An
	// explicit true is refused by normalizeAndValidate, not as "taken".
	runs := input.ActionType == model.TransitionActionRunAgent
	post := !taken && !runs
	if input.PostOutputAsComment != nil {
		post = *input.PostOutputAsComment
	}
	if post && taken && !runs {
		return nil, errPostOutputTaken()
	}

	a := &model.TransitionAction{
		ID:                  uuid.New(),
		TransitionID:        transitionID,
		ActionType:          input.ActionType,
		Prompt:              input.Prompt,
		ContextFields:       input.ContextFields,
		SessionPolicy:       input.SessionPolicy,
		PostOutputAsComment: post,
		AllowHomeRepo:       input.AllowHomeRepo != nil && *input.AllowHomeRepo,
		ContinueBranch:      input.ContinueBranch != nil && *input.ContinueBranch,
		Enabled:             input.Enabled == nil || *input.Enabled,
		SkillName:           input.SkillName,
		Agent:               input.Agent,
	}
	if a.SessionPolicy == "" {
		a.SessionPolicy = defaultSessionPolicy(a.ActionType)
	}
	if info.UserID != uuid.Nil {
		uid := info.UserID
		a.CreatedBy = &uid
	}
	if err := normalizeAndValidate(a); err != nil {
		return nil, err
	}
	if err := s.resolveActionAgent(ctx, a); err != nil {
		return nil, err
	}

	if err := s.repo.Create(ctx, a); err != nil {
		return nil, fmt.Errorf("creating transition action: %w", err)
	}
	if deprecatedType {
		// After the insert: the line names the action, and a save that failed logs none.
		warnDeprecatedType(ctx, a.ID.String())
	}

	log.Ctx(ctx).Info().
		Str("action_id", a.ID.String()).
		Str("transition_id", transitionID.String()).
		Str("action_type", a.ActionType).
		Msg("transition action created")
	return a, nil
}

// Update applies a partial update and validates the merged action.
func (s *TransitionActionService) Update(ctx context.Context, info *model.AuthInfo, workflowID, transitionID, actionID uuid.UUID, input UpdateTransitionActionInput) (*model.TransitionAction, error) {
	if err := s.authorize(ctx, info, workflowID, transitionID); err != nil {
		return nil, err
	}
	a, err := s.getAction(ctx, transitionID, actionID)
	if err != nil {
		return nil, err
	}

	if input.ActionType != nil && *input.ActionType == model.TransitionActionRunAssistantSkill {
		// The old type always means the Assistant: it can't re-point an action
		// at it from another agent, nor name an agent itself. The key
		// "assistant" is reserved, so no other agent's row holds it.
		if input.Agent != nil || (a.ActionType == model.TransitionActionRunAgent && a.Agent != nil && *a.Agent != assistant.AgentKeyAssistant) {
			return nil, errDeprecatedTypeConflict()
		}
		warnDeprecatedType(ctx, actionID.String())
		input.ActionType = strPtr(model.TransitionActionRunAgent)
		input.Agent = strPtr(assistant.AgentKeyAssistant)
	}
	if input.ActionType != nil && *input.ActionType != a.ActionType {
		if a.ActionType == model.TransitionActionRunAgent && input.SkillName == nil {
			a.SkillName = nil
		}
		if input.Agent == nil {
			a.Agent, a.AgentID = nil, nil
		}
	}
	if input.ActionType != nil {
		a.ActionType = *input.ActionType
	}
	if input.SkillName != nil {
		a.SkillName = input.SkillName
	}
	if input.Agent != nil {
		// A new key is resolved again, as the stored row id no longer applies.
		a.Agent, a.AgentID = input.Agent, nil
	}
	if input.Prompt != nil {
		a.Prompt = input.Prompt
	}
	if input.ContextFields != nil {
		a.ContextFields = input.ContextFields
	}
	if input.SessionPolicy != nil {
		a.SessionPolicy = *input.SessionPolicy
	}
	if input.PostOutputAsComment != nil {
		// A run_agent action never posts: an explicit true is refused by
		// normalizeAndValidate, not as "taken".
		if *input.PostOutputAsComment && a.ActionType != model.TransitionActionRunAgent {
			taken, err := s.postOutputTaken(ctx, transitionID, actionID)
			if err != nil {
				return nil, err
			}
			if taken {
				return nil, errPostOutputTaken()
			}
		}
		a.PostOutputAsComment = *input.PostOutputAsComment
	}
	if input.AllowHomeRepo != nil {
		a.AllowHomeRepo = *input.AllowHomeRepo
	}
	if input.ContinueBranch != nil {
		a.ContinueBranch = *input.ContinueBranch
	}
	if input.Enabled != nil {
		a.Enabled = *input.Enabled
	}
	if err := normalizeAndValidate(a); err != nil {
		return nil, err
	}
	if err := s.resolveActionAgent(ctx, a); err != nil {
		return nil, err
	}

	if err := s.repo.Update(ctx, a); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, actionNotFound()
		}
		return nil, fmt.Errorf("updating transition action: %w", err)
	}
	return s.getAction(ctx, transitionID, actionID)
}

// postOutputTaken reports whether an action other than exceptID on the
// transition posts its output as a comment. A disabled action counts, as it
// does in the admin's list.
func (s *TransitionActionService) postOutputTaken(ctx context.Context, transitionID, exceptID uuid.UUID) (bool, error) {
	actions, err := s.repo.ListByTransition(ctx, transitionID)
	if err != nil {
		return false, fmt.Errorf("listing transition actions: %w", err)
	}
	return slices.ContainsFunc(actions, func(a model.TransitionAction) bool {
		return a.ID != exceptID && a.PostOutputAsComment
	}), nil
}

func errPostOutputTaken() error {
	return model.NewKeyedError(model.ErrValidation, "transition_action_post_output_taken",
		"Another action on this transition already posts its output as a comment.", nil)
}

func errDeprecatedTypeConflict() error {
	return model.NewKeyedError(model.ErrValidation, "transition_action_type_deprecated_conflict",
		"The old type run_assistant_skill always runs the Assistant. Use run_agent to name another agent.", nil)
}

// warnDeprecatedType logs a save of the action actionID under
// run_assistant_skill.
func warnDeprecatedType(ctx context.Context, actionID string) {
	log.Ctx(ctx).Warn().Str("action_id", actionID).
		Str("action_type", model.TransitionActionRunAssistantSkill).
		Msg("the transition action type run_assistant_skill is deprecated and saved as run_agent naming the Assistant; use run_agent")
}

// resolveActionAgent checks the agent an action names exists and is of the
// place its type runs in, and sets the action's AgentID and Agent key from it.
// A run_agent action needs a chat agent that may run unattended. A start_session
// action's agent is optional: none passes, and one must be a session agent. It
// resolves by the stored row id when there is one, so a kept agent whose row was
// deleted is unknown even if a new agent has taken its key. Other types pass.
func (s *TransitionActionService) resolveActionAgent(ctx context.Context, a *model.TransitionAction) error {
	place := assistant.PlaceChat
	switch a.ActionType {
	case model.TransitionActionRunAgent:
	case model.TransitionActionStartSession:
		if a.Agent == nil {
			a.AgentID = nil
			return nil
		}
		place = assistant.PlaceSession
	default:
		return nil
	}
	key := ""
	if a.Agent != nil {
		key = *a.Agent
	}
	if s.agents == nil {
		return errTransitionActionAgentUnknown(key)
	}
	var (
		r   *ResolvedAgent
		err error
	)
	if a.AgentID != nil {
		r, err = s.agents.ResolveByID(ctx, *a.AgentID)
	} else {
		r, err = s.agents.ResolveByKey(ctx, key)
	}
	if err != nil {
		if isAgentGone(err) {
			return errTransitionActionAgentUnknown(key)
		}
		if isToolSetUnknown(err) {
			// A session agent's tool sets are Weaver's own, so updating the
			// assistant container is no remedy: the agent is unknown, as at a start.
			if place == assistant.PlaceSession {
				return errTransitionActionAgentUnknown(key)
			}
			return errAssistantToolSetUnknown
		}
		return fmt.Errorf("resolving the action's agent: %w", err)
	}
	if rowPlace(&r.AssistantAgent) != place {
		return errTransitionActionAgentPlace(r.Key, a.ActionType, place)
	}
	if a.ActionType == model.TransitionActionRunAgent && r.Rule == assistant.UnattendedOff {
		return errTransitionActionAgentNotUnattended(r.Key)
	}
	id := r.ID
	a.AgentID, a.Agent = &id, &r.Key
	return nil
}

// Delete removes an action.
func (s *TransitionActionService) Delete(ctx context.Context, info *model.AuthInfo, workflowID, transitionID, actionID uuid.UUID) error {
	if err := s.authorize(ctx, info, workflowID, transitionID); err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, transitionID, actionID); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return actionNotFound()
		}
		return fmt.Errorf("deleting transition action: %w", err)
	}
	return nil
}

// Reorder sets the run order of a transition's actions. ids must name each of
// the transition's actions exactly once.
func (s *TransitionActionService) Reorder(ctx context.Context, info *model.AuthInfo, workflowID, transitionID uuid.UUID, ids []uuid.UUID) ([]model.TransitionAction, error) {
	if err := s.authorize(ctx, info, workflowID, transitionID); err != nil {
		return nil, err
	}
	current, err := s.repo.ListByTransition(ctx, transitionID)
	if err != nil {
		return nil, fmt.Errorf("listing transition actions: %w", err)
	}
	if !sameIDSet(current, ids) {
		return nil, model.NewKeyedError(model.ErrValidation, "transition_action_reorder_mismatch",
			"the new order must list each of the transition's actions exactly once", nil)
	}
	if err := s.repo.Reorder(ctx, transitionID, ids); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			// An action was created or deleted between the check and the update.
			return nil, model.NewKeyedError(model.ErrValidation, "transition_action_reorder_mismatch",
				"the new order must list each of the transition's actions exactly once", nil)
		}
		return nil, fmt.Errorf("reordering transition actions: %w", err)
	}
	return s.List(ctx, info, workflowID, transitionID)
}

// ActionsFor returns the enabled actions to run when a work item on a
// system-wide workflow moves from one status to another, in run order. It is
// the trigger engine's lookup and does no authorization: the caller has
// already been allowed to make the status change.
func (s *TransitionActionService) ActionsFor(ctx context.Context, workflowID uuid.UUID, from, to string) ([]model.TransitionAction, error) {
	actions, err := s.repo.ActionsFor(ctx, workflowID, from, to)
	if err != nil {
		return nil, fmt.Errorf("looking up actions for transition %s->%s: %w", from, to, err)
	}
	return actions, nil
}

// Options returns the rules an action is validated against: its types with
// their session policies, the context fields and placeholders a prompt can
// use, and the prompt length limit. Only system admins can read them, as only
// they configure actions.
func (s *TransitionActionService) Options(ctx context.Context, info *model.AuthInfo) (*model.TransitionActionOptions, error) {
	if info == nil || info.GlobalRole != model.RoleAdmin {
		return nil, fmt.Errorf("only system admins can read transition action options: %w", model.ErrForbidden)
	}
	types := make([]model.TransitionActionTypeRule, 0, len(transitionActionTypeOrder))
	for _, t := range transitionActionTypeOrder {
		types = append(types, model.TransitionActionTypeRule{
			Type:            t,
			SessionPolicies: slices.Clone(allowedSessionPolicies[t]),
			PromptRequired:  promptRequired(t),
			AgentRequired:   t == model.TransitionActionRunAgent,
			AgentOptional:   t == model.TransitionActionStartSession,
		})
	}
	agents, err := s.runnableAgents(ctx)
	if err != nil {
		return nil, err
	}
	sessionAgents, err := s.sessionAgents(ctx)
	if err != nil {
		return nil, err
	}
	return &model.TransitionActionOptions{
		ActionTypes:     types,
		Agents:          agents,
		SessionAgents:   sessionAgents,
		ContextFields:   slices.Clone(model.TransitionActionContextFields),
		Placeholders:    slices.Clone(model.TransitionActionPlaceholders),
		PromptMaxLength: maxTransitionActionPromptLength,
	}, nil
}

// runnableAgents lists the agents a run_agent action may name: the chat agents
// whose unattended rule isn't off, in ListResolved's order.
func (s *TransitionActionService) runnableAgents(ctx context.Context) ([]model.TransitionActionAgentOption, error) {
	out := []model.TransitionActionAgentOption{}
	if s.agents == nil {
		return out, nil
	}
	all, err := s.agents.ListResolved(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing assistant agents: %w", err)
	}
	for _, a := range all {
		if rowPlace(&a.AssistantAgent) != assistant.PlaceChat || a.Rule == assistant.UnattendedOff {
			continue
		}
		out = append(out, model.TransitionActionAgentOption{Key: a.Key, Name: a.Name, UnattendedRule: a.Rule})
	}
	return out, nil
}

// sessionAgents lists the session agents a start_session action may name, in
// ListResolved's order.
func (s *TransitionActionService) sessionAgents(ctx context.Context) ([]model.TransitionActionSessionAgent, error) {
	out := []model.TransitionActionSessionAgent{}
	if s.agents == nil {
		return out, nil
	}
	all, err := s.agents.ListResolved(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing assistant agents: %w", err)
	}
	for _, a := range all {
		if rowPlace(&a.AssistantAgent) == assistant.PlaceSession {
			out = append(out, model.TransitionActionSessionAgent{Key: a.Key, Name: a.Name})
		}
	}
	return out, nil
}

// authorize checks the caller is a system admin, the transition belongs to
// the workflow, and the workflow is system-wide.
func (s *TransitionActionService) authorize(ctx context.Context, info *model.AuthInfo, workflowID, transitionID uuid.UUID) error {
	if info == nil || info.GlobalRole != model.RoleAdmin {
		return fmt.Errorf("only system admins can manage transition actions: %w", model.ErrForbidden)
	}
	scope, err := s.repo.GetTransitionScope(ctx, workflowID, transitionID)
	if errors.Is(err, model.ErrNotFound) {
		return model.NewKeyedError(model.ErrNotFound, "transition_not_found",
			"transition not found in this workflow", nil)
	}
	if err != nil {
		return fmt.Errorf("loading transition: %w", err)
	}
	if scope.WorkflowProjectID != nil {
		return model.NewKeyedError(model.ErrValidation, "transition_action_project_workflow",
			"actions can only be attached to transitions of system-wide workflows", nil)
	}
	return nil
}

func (s *TransitionActionService) getAction(ctx context.Context, transitionID, actionID uuid.UUID) (*model.TransitionAction, error) {
	a, err := s.repo.GetByID(ctx, transitionID, actionID)
	if errors.Is(err, model.ErrNotFound) {
		return nil, actionNotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("loading transition action: %w", err)
	}
	return a, nil
}

func actionNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "transition_action_not_found",
		"transition action not found", nil)
}

// defaultSessionPolicy is the policy an action takes when none is given:
// reuse_or_new lets a start or prompt action pick up where an earlier
// transition left off (a move back from In Review), and end is the only
// policy an end_session can have, as item_chat is for a run_agent action.
func defaultSessionPolicy(actionType string) string {
	switch actionType {
	case model.TransitionActionEndSession:
		return model.SessionPolicyEnd
	case model.TransitionActionRunAgent:
		return model.SessionPolicyItemChat
	}
	return model.SessionPolicyReuseOrNew
}

// allowedSessionPolicies maps each action type to the policies it can run with.
var allowedSessionPolicies = map[string][]string{
	model.TransitionActionStartSession:  {model.SessionPolicyNew, model.SessionPolicyReuseOrNew},
	model.TransitionActionPromptSession: {model.SessionPolicyReuse, model.SessionPolicyReuseOrNew},
	model.TransitionActionEndSession:    {model.SessionPolicyEnd},

	model.TransitionActionRunAgent: {model.SessionPolicyItemChat},
}

// transitionActionTypeOrder is the order Options lists the action types in.
var transitionActionTypeOrder = []string{
	model.TransitionActionStartSession,
	model.TransitionActionPromptSession,
	model.TransitionActionEndSession,
	model.TransitionActionRunAgent,
}

// promptRequired reports whether an action of this type needs a prompt: the
// start and prompt types. end_session's is an optional final message, and a
// run_agent action needs a skill or a prompt, not both.
func promptRequired(actionType string) bool {
	return actionType != model.TransitionActionEndSession && actionType != model.TransitionActionRunAgent
}

// normalizeAndValidate stores a blank prompt, skill or agent as nil and a nil field
// list as empty, then checks the action can run.
func normalizeAndValidate(a *model.TransitionAction) error {
	if a.Prompt != nil && strings.TrimSpace(*a.Prompt) == "" {
		a.Prompt = nil
	}
	if a.SkillName != nil && strings.TrimSpace(*a.SkillName) == "" {
		a.SkillName = nil
	}
	if a.Agent != nil && strings.TrimSpace(*a.Agent) == "" {
		a.Agent = nil
	}
	if a.ContextFields == nil {
		a.ContextFields = []string{}
	}

	policies, ok := allowedSessionPolicies[a.ActionType]
	if !ok {
		return model.NewKeyedError(model.ErrValidation, "transition_action_invalid_type",
			fmt.Sprintf("unknown action type %q", a.ActionType), map[string]string{"type": a.ActionType})
	}
	if !isSessionPolicy(a.SessionPolicy) {
		return model.NewKeyedError(model.ErrValidation, "transition_action_invalid_policy",
			fmt.Sprintf("unknown session policy %q", a.SessionPolicy), map[string]string{"policy": a.SessionPolicy})
	}
	if !slices.Contains(policies, a.SessionPolicy) {
		return errTransitionPolicyMismatch(a.ActionType, a.SessionPolicy)
	}
	if err := validateTransitionActionRun(a); err != nil {
		return err
	}
	if a.AllowHomeRepo && a.ActionType != model.TransitionActionStartSession {
		return model.NewKeyedError(model.ErrValidation, "transition_action_home_repo_type",
			"only a start-session action can run in the home repository", nil)
	}
	if a.ContinueBranch && a.ActionType != model.TransitionActionStartSession {
		return model.NewKeyedError(model.ErrValidation, "transition_action_continue_branch_type",
			"only a start-session action can continue the item's branch", nil)
	}
	if a.Prompt == nil && promptRequired(a.ActionType) {
		return errTransitionPromptRequired(a.ActionType)
	}
	if a.Prompt != nil {
		if utf8.RuneCountInString(*a.Prompt) > maxTransitionActionPromptLength {
			limit := strconv.Itoa(maxTransitionActionPromptLength)
			return model.NewKeyedError(model.ErrValidation, "transition_action_prompt_too_long",
				"the prompt is longer than "+limit+" characters", map[string]string{"max": limit})
		}
		if err := validatePromptTemplate(*a.Prompt); err != nil {
			return err
		}
	}

	seen := make(map[string]bool, len(a.ContextFields))
	for _, f := range a.ContextFields {
		if !slices.Contains(model.TransitionActionContextFields, f) {
			return model.NewKeyedError(model.ErrValidation, "transition_action_unknown_context_field",
				fmt.Sprintf("unknown context field %q", f), map[string]string{"field": f})
		}
		if seen[f] {
			return model.NewKeyedError(model.ErrValidation, "transition_action_duplicate_context_field",
				fmt.Sprintf("context field %q is listed twice", f), map[string]string{"field": f})
		}
		seen[f] = true
	}
	return nil
}

// validateTransitionActionRun checks the rules of running an agent: a run_agent
// action names an agent, runs a valid skill, a prompt or both, and sends no
// context fields and posts nothing; a start_session action may also run a valid
// skill and name a session agent, and no other type names an agent or a skill. Whether the agent exists
// is resolveActionAgent's check.
func validateTransitionActionRun(a *model.TransitionAction) error {
	typeParam := map[string]string{"type": a.ActionType}
	if a.ActionType != model.TransitionActionRunAgent {
		if a.SkillName != nil {
			if a.ActionType != model.TransitionActionStartSession {
				return model.NewKeyedError(model.ErrValidation, "transition_action_skill_unsupported",
					fmt.Sprintf("a %s action does not run a skill", a.ActionType), typeParam)
			}
			if !assistantSkillNamePattern.MatchString(*a.SkillName) {
				return errTransitionSkillInvalid(*a.SkillName)
			}
		}
		if a.Agent != nil && a.ActionType != model.TransitionActionStartSession {
			return model.NewKeyedError(model.ErrValidation, "transition_action_agent_unsupported",
				fmt.Sprintf("a %s action does not run an agent", a.ActionType), typeParam)
		}
		return nil
	}
	if a.Agent == nil {
		return model.NewKeyedError(model.ErrValidation, "transition_action_agent_required",
			"a run_agent action needs an agent", nil)
	}
	if a.SkillName == nil && a.Prompt == nil {
		return model.NewKeyedError(model.ErrValidation, "transition_action_run_needs_skill_or_prompt",
			"a run_agent action needs a skill, a prompt, or both", nil)
	}
	if a.SkillName != nil && !assistantSkillNamePattern.MatchString(*a.SkillName) {
		return errTransitionSkillInvalid(*a.SkillName)
	}
	if len(a.ContextFields) > 0 {
		return model.NewKeyedError(model.ErrValidation, "transition_action_context_fields_unsupported",
			fmt.Sprintf("a %s action sends no context fields", a.ActionType), typeParam)
	}
	if a.PostOutputAsComment {
		return model.NewKeyedError(model.ErrValidation, "transition_action_post_output_unsupported",
			fmt.Sprintf("a %s action does not post its output as a comment", a.ActionType), typeParam)
	}
	return nil
}

func errTransitionSkillInvalid(skill string) error {
	return model.NewKeyedError(model.ErrValidation, "transition_action_skill_invalid",
		fmt.Sprintf("%q is not a valid skill name", skill), map[string]string{"skill": skill})
}

func isSessionPolicy(p string) bool {
	switch p {
	case model.SessionPolicyNew, model.SessionPolicyReuse, model.SessionPolicyReuseOrNew, model.SessionPolicyEnd, model.SessionPolicyItemChat:
		return true
	}
	return false
}

// sameIDSet reports whether ids names each action exactly once.
func sameIDSet(actions []model.TransitionAction, ids []uuid.UUID) bool {
	if len(actions) != len(ids) {
		return false
	}
	want := make(map[uuid.UUID]bool, len(actions))
	for _, a := range actions {
		want[a.ID] = true
	}
	for _, id := range ids {
		if !want[id] {
			return false
		}
		delete(want, id)
	}
	return true
}
