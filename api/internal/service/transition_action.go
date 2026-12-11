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

// TransitionActionService manages the agentic actions attached to workflow
// transitions. Only system admins configure them, and only on system-wide
// workflows.
type TransitionActionService struct {
	repo TransitionActionRepository
}

// NewTransitionActionService creates a new TransitionActionService.
func NewTransitionActionService(repo TransitionActionRepository) *TransitionActionService {
	return &TransitionActionService{repo: repo}
}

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
	Enabled             *bool
	// SkillName names the assistant skill a run_assistant_skill action runs.
	SkillName *string
}

// UpdateTransitionActionInput holds a partial update: nil fields are kept.
// An empty Prompt or SkillName clears it, and a non-nil empty ContextFields
// clears them. Changing a skill action to another type clears its skill unless
// SkillName says otherwise.
type UpdateTransitionActionInput struct {
	ActionType          *string
	Prompt              *string
	ContextFields       []string
	SessionPolicy       *string
	PostOutputAsComment *bool
	AllowHomeRepo       *bool
	Enabled             *bool
	SkillName           *string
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

	taken, err := s.postOutputTaken(ctx, transitionID, uuid.Nil)
	if err != nil {
		return nil, err
	}
	// A skill action never posts: its run reports through the item chat. An
	// explicit true is refused by normalizeAndValidate, not as "taken".
	skill := input.ActionType == model.TransitionActionRunAssistantSkill
	post := !taken && !skill
	if input.PostOutputAsComment != nil {
		post = *input.PostOutputAsComment
	}
	if post && taken && !skill {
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
		Enabled:             input.Enabled == nil || *input.Enabled,
		SkillName:           input.SkillName,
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

	if err := s.repo.Create(ctx, a); err != nil {
		return nil, fmt.Errorf("creating transition action: %w", err)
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

	if input.ActionType != nil {
		if a.ActionType == model.TransitionActionRunAssistantSkill && *input.ActionType != a.ActionType && input.SkillName == nil {
			a.SkillName = nil
		}
		a.ActionType = *input.ActionType
	}
	if input.SkillName != nil {
		a.SkillName = input.SkillName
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
		if *input.PostOutputAsComment {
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
	if input.Enabled != nil {
		a.Enabled = *input.Enabled
	}
	if err := normalizeAndValidate(a); err != nil {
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
func (s *TransitionActionService) Options(_ context.Context, info *model.AuthInfo) (*model.TransitionActionOptions, error) {
	if info == nil || info.GlobalRole != model.RoleAdmin {
		return nil, fmt.Errorf("only system admins can read transition action options: %w", model.ErrForbidden)
	}
	types := make([]model.TransitionActionTypeRule, 0, len(transitionActionTypeOrder))
	for _, t := range transitionActionTypeOrder {
		types = append(types, model.TransitionActionTypeRule{
			Type:            t,
			SessionPolicies: slices.Clone(allowedSessionPolicies[t]),
			PromptRequired:  promptRequired(t),
			SkillRequired:   t == model.TransitionActionRunAssistantSkill,
		})
	}
	return &model.TransitionActionOptions{
		ActionTypes:     types,
		ContextFields:   slices.Clone(model.TransitionActionContextFields),
		Placeholders:    slices.Clone(model.TransitionActionPlaceholders),
		PromptMaxLength: maxTransitionActionPromptLength,
	}, nil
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
// policy an end_session can have, as item_chat is for a skill action.
func defaultSessionPolicy(actionType string) string {
	switch actionType {
	case model.TransitionActionEndSession:
		return model.SessionPolicyEnd
	case model.TransitionActionRunAssistantSkill:
		return model.SessionPolicyItemChat
	}
	return model.SessionPolicyReuseOrNew
}

// allowedSessionPolicies maps each action type to the policies it can run with.
var allowedSessionPolicies = map[string][]string{
	model.TransitionActionStartSession:  {model.SessionPolicyNew, model.SessionPolicyReuseOrNew},
	model.TransitionActionPromptSession: {model.SessionPolicyReuse, model.SessionPolicyReuseOrNew},
	model.TransitionActionEndSession:    {model.SessionPolicyEnd},

	model.TransitionActionRunAssistantSkill: {model.SessionPolicyItemChat},
}

// transitionActionTypeOrder is the order Options lists the action types in.
var transitionActionTypeOrder = []string{
	model.TransitionActionStartSession,
	model.TransitionActionPromptSession,
	model.TransitionActionEndSession,
	model.TransitionActionRunAssistantSkill,
}

// promptRequired reports whether an action of this type needs a prompt: the
// start and prompt types. end_session's is an optional final message, and a
// skill action's prompt is the skill itself.
func promptRequired(actionType string) bool {
	return actionType != model.TransitionActionEndSession && actionType != model.TransitionActionRunAssistantSkill
}

// normalizeAndValidate stores a blank prompt or skill as nil and a nil field
// list as empty, then checks the action can run.
func normalizeAndValidate(a *model.TransitionAction) error {
	if a.Prompt != nil && strings.TrimSpace(*a.Prompt) == "" {
		a.Prompt = nil
	}
	if a.SkillName != nil && strings.TrimSpace(*a.SkillName) == "" {
		a.SkillName = nil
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
	if err := validateTransitionActionSkill(a); err != nil {
		return err
	}
	if a.AllowHomeRepo && a.ActionType != model.TransitionActionStartSession {
		return model.NewKeyedError(model.ErrValidation, "transition_action_home_repo_type",
			"only a start-session action can run in the home repository", nil)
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

// validateTransitionActionSkill checks the skill-related rules: a skill action
// names a valid skill and sends no context fields and posts nothing, and no
// other type names a skill.
func validateTransitionActionSkill(a *model.TransitionAction) error {
	typeParam := map[string]string{"type": a.ActionType}
	if a.ActionType != model.TransitionActionRunAssistantSkill {
		if a.SkillName != nil {
			return model.NewKeyedError(model.ErrValidation, "transition_action_skill_unsupported",
				fmt.Sprintf("a %s action does not run a skill", a.ActionType), typeParam)
		}
		return nil
	}
	if a.SkillName == nil {
		return model.NewKeyedError(model.ErrValidation, "transition_action_skill_required",
			"a run_assistant_skill action needs a skill", nil)
	}
	if !assistantSkillNamePattern.MatchString(*a.SkillName) {
		return model.NewKeyedError(model.ErrValidation, "transition_action_skill_invalid",
			fmt.Sprintf("%q is not a valid skill name", *a.SkillName), map[string]string{"skill": *a.SkillName})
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
