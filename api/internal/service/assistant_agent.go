package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

var (
	errAssistantAgentUnknown = model.NewKeyedError(model.ErrNotFound, "assistant_agent_unknown",
		"no such assistant agent", nil)
	errAssistantToolSetUnknown = model.NewKeyedError(model.ErrConflict, "assistant_toolset_unknown",
		"the assistant runner does not know this agent's tool set", nil)
)

// ResolvedAgent is an agent as it runs: its stored row overlaid with what code
// fixes. A built-in agent's tool set and unattended rule come from code, in
// the embedded row too, and its instructions are the stored edit or, with
// none, code's default.
type ResolvedAgent struct {
	model.AssistantAgent
	Set  assistant.ToolSet
	Rule string // the unattended rule
	Text string // the instructions that run
	// InstructionsDefault is whether Text is a built-in agent's default from
	// code (no edit stored).
	InstructionsDefault bool
	// BuiltinText is a built-in agent's default instructions from code, kept
	// when an edit overrides them; nil for a custom agent.
	BuiltinText *string
}

// Ref is the agent as other things show it.
func (a *ResolvedAgent) Ref() model.AssistantAgentRef {
	return model.AssistantAgentRef{ID: a.ID, Key: a.Key, Name: a.Name, Icon: a.Icon}
}

// promptAgent is what the prompt frame takes from the agent.
func (a *ResolvedAgent) promptAgent() promptAgent {
	return promptAgent{Name: a.Name, Instructions: a.Text, Set: a.Set}
}

// AssistantAgentRepo persists assistant agents. Every method sees only live
// (undeleted) agents.
type AssistantAgentRepo interface {
	// List returns the live agents ordered by lower(name), then id.
	List(ctx context.Context) ([]model.AssistantAgent, error)
	GetByKey(ctx context.Context, key string) (*model.AssistantAgent, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.AssistantAgent, error)
	// RefsByID returns the key, name and icon of each agent in ids that
	// exists, deleted ones included (the one method that sees a deleted agent).
	RefsByID(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error)
	// Create inserts a custom agent; a taken key answers model.ErrConflict.
	Create(ctx context.Context, a *model.AssistantAgent) error
	Update(ctx context.Context, a *model.AssistantAgent) error
	// SoftDelete deletes a custom agent; a built-in answers model.ErrNotFound.
	SoftDelete(ctx context.Context, id uuid.UUID) error
}

// AssistantAgentDeps are AssistantAgentService's dependencies.
type AssistantAgentDeps struct {
	Repo AssistantAgentRepo
	// Actions counts the transition actions that run an agent; nil counts none.
	Actions AgentActionCounter
}

// AgentActionCounter counts the transition actions that name an agent.
type AgentActionCounter interface {
	// CountByAgent counts every action naming the agent, disabled ones too.
	CountByAgent(ctx context.Context, agentID uuid.UUID) (int, error)
}

// AssistantAgentChats acts on an agent's chats when the agent changes.
type AssistantAgentChats interface {
	// StopAgentChats stops every live process of the agent's open chats and
	// revokes their keys; the chats stay open.
	StopAgentChats(ctx context.Context, agentID uuid.UUID) error
	// CloseAgentChats closes every open chat of the agent, as
	// CloseConversation closes one.
	CloseAgentChats(ctx context.Context, agentID uuid.UUID) error
}

// AssistantAgentService resolves stored agents against code's tables of
// built-in agents and tool sets, and lets admins manage them.
type AssistantAgentService struct {
	repo    AssistantAgentRepo
	actions AgentActionCounter  // nil: no action is counted
	chats   AssistantAgentChats // nil: nothing to stop or close
}

// NewAssistantAgentService creates an AssistantAgentService.
func NewAssistantAgentService(d AssistantAgentDeps) *AssistantAgentService {
	return &AssistantAgentService{repo: d.Repo, actions: d.Actions}
}

// SetChats sets what stops and closes an agent's chats. It is set after
// construction because the AssistantService that does it resolves its agents
// through this service.
func (s *AssistantAgentService) SetChats(c AssistantAgentChats) { s.chats = c }

// ResolveByKey resolves the live agent with the key. A missing or deleted one
// answers errAssistantAgentUnknown, a custom one on a tool set code lacks
// errAssistantToolSetUnknown.
func (s *AssistantAgentService) ResolveByKey(ctx context.Context, key string) (*ResolvedAgent, error) {
	row, err := s.repo.GetByKey(ctx, key)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errAssistantAgentUnknown
	}
	if err != nil {
		return nil, fmt.Errorf("loading assistant agent %q: %w", key, err)
	}
	return resolveAgent(row)
}

// ResolveByID resolves the live agent with the id, answering as ResolveByKey.
func (s *AssistantAgentService) ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error) {
	row, err := s.repo.GetByID(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errAssistantAgentUnknown
	}
	if err != nil {
		return nil, fmt.Errorf("loading assistant agent %s: %w", id, err)
	}
	return resolveAgent(row)
}

// Refs returns the key, name and icon of each agent in ids that exists, for
// what shows who a stored row ran as. It filters neither a place nor the
// deleted mark: a deleted agent still names the sessions it ran, and the
// stored rows are not resolved against code. An unknown id is absent.
func (s *AssistantAgentService) Refs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error) {
	refs, err := s.repo.RefsByID(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("loading assistant agent names: %w", err)
	}
	return refs, nil
}

// ListResolved returns every live agent that resolves: the built-in Assistant
// first, then the rest in the repository's order (by name). An agent that
// doesn't resolve is logged and left out.
func (s *AssistantAgentService) ListResolved(ctx context.Context) ([]ResolvedAgent, error) {
	rows, err := s.repo.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing assistant agents: %w", err)
	}
	out := make([]ResolvedAgent, 0, len(rows))
	for i := range rows {
		a, err := resolveAgent(&rows[i])
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("agent_key", rows[i].Key).Msg("skipping an assistant agent that does not resolve")
			continue
		}
		out = append(out, *a)
	}
	if i := slices.IndexFunc(out, func(a ResolvedAgent) bool { return a.Builtin && a.Key == assistant.AgentKeyAssistant }); i > 0 {
		first := out[i]
		copy(out[1:i+1], out[:i])
		out[0] = first
	}
	return out, nil
}

// PlacedAgents is the agents of one place: an agent of another place is
// unknown to it, as a key or id that was never stored is. The chat side (the
// picker, item chats, runs) reads agents only through In(assistant.PlaceChat),
// so a session agent, whose Set is empty, never reaches it.
type PlacedAgents struct {
	agents *AssistantAgentService
	place  string
}

var (
	_ AssistantAgentResolver = (*PlacedAgents)(nil)
	_ AssistantRunAgents     = (*PlacedAgents)(nil)
)

// In returns the agents of one place.
func (s *AssistantAgentService) In(place string) *PlacedAgents {
	return &PlacedAgents{agents: s, place: place}
}

// holds reports whether the resolved agent is of the view's place; a row that
// holds no place is a chat agent's.
func (p *PlacedAgents) holds(a *ResolvedAgent) bool {
	return rowPlace(&a.AssistantAgent) == p.place
}

// ResolveByKey resolves as the service does, with an agent of another place
// answering errAssistantAgentUnknown.
func (p *PlacedAgents) ResolveByKey(ctx context.Context, key string) (*ResolvedAgent, error) {
	a, err := p.agents.ResolveByKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if !p.holds(a) {
		return nil, errAssistantAgentUnknown
	}
	return a, nil
}

// ResolveByID resolves as the service does, with an agent of another place
// answering errAssistantAgentUnknown.
func (p *PlacedAgents) ResolveByID(ctx context.Context, id uuid.UUID) (*ResolvedAgent, error) {
	a, err := p.agents.ResolveByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !p.holds(a) {
		return nil, errAssistantAgentUnknown
	}
	return a, nil
}

// Refs answers as the service does and ignores the place: a session that ran
// as an agent still shows the name it has, whatever the agent is now.
func (p *PlacedAgents) Refs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error) {
	return p.agents.Refs(ctx, ids)
}

// ListResolved lists the service's agents of this place, in its order.
func (p *PlacedAgents) ListResolved(ctx context.Context) ([]ResolvedAgent, error) {
	all, err := p.agents.ListResolved(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ResolvedAgent, 0, len(all))
	for i := range all {
		if p.holds(&all[i]) {
			out = append(out, all[i])
		}
	}
	return out, nil
}

// resolveAgent overlays a stored row with code. A built-in takes its tool set,
// unattended rule, place and permission mode from the built-in agent of its key
// (one code doesn't know is errAssistantAgentUnknown) and runs its stored
// instructions or code's default. A custom agent runs its own. A chat agent's
// tool set that ToolSetByName doesn't know is errAssistantToolSetUnknown. A
// session agent's tool set must be in assistant.SessionToolSets, its rule is
// always off and its Set is the zero ToolSet: the chat runner never starts it.
func resolveAgent(row *model.AssistantAgent) (*ResolvedAgent, error) {
	a := &ResolvedAgent{AssistantAgent: *row}
	if row.Builtin {
		b, ok := assistant.BuiltinAgentByKey(row.Key)
		if !ok {
			return nil, errAssistantAgentUnknown
		}
		overlayBuiltin(a, row, b)
	} else {
		a.Place = rowPlace(row)
		if row.Instructions != nil {
			a.Text = *row.Instructions
		}
	}
	if a.Place == assistant.PlaceSession {
		if !assistant.ValidSessionToolSet(a.ToolSet) {
			return nil, errAssistantToolSetUnknown
		}
		a.UnattendedRule, a.Rule = assistant.UnattendedOff, assistant.UnattendedOff
		return a, nil
	}
	set, ok := assistant.ToolSetByName(a.ToolSet)
	if !ok {
		return nil, errAssistantToolSetUnknown
	}
	a.Set, a.Rule = set, a.UnattendedRule
	return a, nil
}

// overlayBuiltin sets on a what code fixes about a built-in agent: its tool
// set, unattended rule (always off for a session agent), place and permission
// mode, b's default instructions (BuiltinText), and the instructions that run
// (the stored edit, else b's default). row is the stored row a was copied
// from; it is not changed.
func overlayBuiltin(a *ResolvedAgent, row *model.AssistantAgent, b assistant.BuiltinAgent) {
	a.ToolSet, a.UnattendedRule, a.Place, a.BuiltinText = b.ToolSet, b.UnattendedRule, b.PlaceOrChat(), &b.Instructions
	if a.Place == assistant.PlaceSession {
		a.UnattendedRule = assistant.UnattendedOff
	}
	a.PermissionMode = nil
	if b.PermissionMode != "" {
		mode := b.PermissionMode
		a.PermissionMode = &mode
	}
	if row.Instructions != nil {
		a.Text = *row.Instructions
	} else {
		a.Text, a.InstructionsDefault = b.Instructions, true
	}
}

// rowPlace is a stored agent's place: "chat" for a row that holds none.
func rowPlace(row *model.AssistantAgent) string {
	if row.Place == "" {
		return assistant.PlaceChat
	}
	return row.Place
}

// The limits on what an admin gives an agent.
const (
	assistantAgentKeyPattern  = `^[a-z0-9][a-z0-9-]{0,63}$`
	assistantAgentNameMax     = 40
	assistantAgentDescMax     = 200
	assistantAgentAccountMax  = 64 // bytes
	assistantAgentReservedNew = "new"
	assistantAgentReservedOpt = "options"
)

var assistantAgentKey = regexp.MustCompile(assistantAgentKeyPattern)

var (
	errAssistantAgentKeyTaken = model.NewKeyedError(model.ErrConflict, "assistant_agent_key_taken",
		"another agent has this key", nil)
	errAssistantAgentKeyInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_key_invalid",
		"an agent's key must match "+assistantAgentKeyPattern+" and not be reserved",
		map[string]string{"pattern": assistantAgentKeyPattern})
	errAssistantAgentNameInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_name_invalid",
		"an agent's name must be 1 to "+strconv.Itoa(assistantAgentNameMax)+" characters on one line",
		map[string]string{"max": strconv.Itoa(assistantAgentNameMax)})
	errAssistantAgentDescriptionInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_description_invalid",
		"an agent's description must be 1 to "+strconv.Itoa(assistantAgentDescMax)+" characters on one line",
		map[string]string{"max": strconv.Itoa(assistantAgentDescMax)})
	errAssistantAgentIconInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_icon_invalid",
		"an agent's icon must be one of "+strings.Join(assistant.AgentIcons, ", "), nil)
	errAssistantAgentToolSetInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_toolset_invalid",
		"an agent's tool set must be one of "+strings.Join(assistant.ToolSetNames(), ", "), nil)
	errAssistantAgentRuleInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_rule_invalid",
		"an agent's unattended rule must be one of "+strings.Join(assistant.UnattendedRules, ", "), nil)
	errAssistantAgentChatInstructionsTooLarge    = errAssistantAgentInstructionsTooLarge(assistant.MaxAgentInstructionsBytes)
	errAssistantAgentSessionInstructionsTooLarge = errAssistantAgentInstructionsTooLarge(assistant.MaxSessionAgentInstructionsBytes)
	errAssistantAgentInstructionsRequired        = model.NewKeyedError(model.ErrValidation, "assistant_agent_instructions_required",
		"a session agent needs instructions", nil)
	errAssistantAgentPlaceInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_place_invalid",
		"an agent's place must be one of "+strings.Join(assistant.Places, ", "), nil)
	errAssistantAgentPlaceFixed = model.NewKeyedError(model.ErrValidation, "assistant_agent_place_fixed",
		"an agent stays where it was made: its place can't be changed", nil)
	errAssistantAgentPermissionModeInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_permission_mode_invalid",
		"an agent's permission mode must be one of "+strings.Join(assistant.PermissionModes, ", "), nil)
	errAssistantAgentAccountInvalid = model.NewKeyedError(model.ErrValidation, "assistant_agent_account_invalid",
		"an agent's account must be at most "+strconv.Itoa(assistantAgentAccountMax)+" bytes on one line",
		map[string]string{"max": strconv.Itoa(assistantAgentAccountMax)})
	errAssistantAgentBuiltin = model.NewKeyedError(model.ErrValidation, "assistant_agent_builtin",
		"a built-in agent's key, tool set and unattended rule come from code, and it can't be deleted", nil)
	errAssistantAgentNotBuiltin = model.NewKeyedError(model.ErrValidation, "assistant_agent_not_builtin",
		"only a built-in agent has default instructions to reset to", nil)
)

func errAssistantAgentInstructionsTooLarge(max int) error {
	return model.NewKeyedError(model.ErrValidation, "assistant_agent_instructions_too_large",
		"an agent's instructions must be at most "+strconv.Itoa(max)+" bytes",
		map[string]string{"max": strconv.Itoa(max)})
}

// errAssistantAgentFieldPlace is the refusal of a field the agent's place has
// no use for: field is its JSON name.
func errAssistantAgentFieldPlace(field, place string) error {
	return model.NewKeyedError(model.ErrValidation, "assistant_agent_field_place",
		"a "+place+" agent has no "+field,
		map[string]string{"field": field, "place": place})
}

// errAssistantAgentInUse is the refusal to delete or turn off an agent that n
// transition actions run.
func errAssistantAgentInUse(n int) error {
	return model.NewKeyedError(model.ErrConflict, "assistant_agent_in_use",
		strconv.Itoa(n)+" transition actions run this agent: change or delete them first",
		map[string]string{"count": strconv.Itoa(n)})
}

// checkNotInUse refuses while a transition action names the agent. An action
// created between this count and the write is caught by the run's own checks
// at queue and start.
func (s *AssistantAgentService) checkNotInUse(ctx context.Context, row *model.AssistantAgent) error {
	if s.actions == nil {
		return nil
	}
	n, err := s.actions.CountByAgent(ctx, row.ID)
	if err != nil {
		return fmt.Errorf("counting the actions that run assistant agent %q: %w", row.Key, err)
	}
	if n > 0 {
		return errAssistantAgentInUse(n)
	}
	return nil
}

// AssistantAgentInput is a create. Model, Effort, Account and PermissionMode
// "" mean unset; UnattendedRule nil means off; Place "" means a chat agent.
type AssistantAgentInput struct {
	Key, Name, Description, Icon, Instructions, ToolSet string
	UnattendedRule                                      *string
	Model, Effort                                       string
	Place, Account, PermissionMode                      string
}

// AssistantAgentPatch is an update: nil keeps a field; Model, Effort, Account
// or PermissionMode "" clears it. Place may only repeat the agent's own.
type AssistantAgentPatch struct {
	Name, Description, Icon, Instructions, ToolSet, UnattendedRule, Model, Effort *string
	Place, Account, PermissionMode                                                *string
}

// AssistantToolOption is one tool of a set, as the agent form shows it.
type AssistantToolOption struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Asks bool   `json:"asks"` // whether the tool asks the user before it runs
}

// AssistantToolSetOption is one tool set an agent can have.
type AssistantToolSetOption struct {
	Name  string                `json:"name"`
	Tools []AssistantToolOption `json:"tools"`
}

// AssistantAgentOptions are the choices the agent form offers.
type AssistantAgentOptions struct {
	ToolSets             []AssistantToolSetOption `json:"tool_sets"`
	UnattendedRules      []string                 `json:"unattended_rules"`
	Icons                []string                 `json:"icons"`
	InstructionsMaxBytes int                      `json:"instructions_max_bytes"`

	Places                      []string `json:"places"`
	SessionToolSets             []string `json:"session_tool_sets"`
	PermissionModes             []string `json:"permission_modes"`
	SessionInstructionsMaxBytes int      `json:"session_instructions_max_bytes"`
}

// List returns every live agent that resolves, the Assistant first.
func (s *AssistantAgentService) List(ctx context.Context, info *model.AuthInfo) ([]ResolvedAgent, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	return s.ListResolved(ctx)
}

// Get returns the live agent with the key.
func (s *AssistantAgentService) Get(ctx context.Context, info *model.AuthInfo, key string) (*ResolvedAgent, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	return s.ResolveByKey(ctx, key)
}

// Create creates a custom agent.
func (s *AssistantAgentService) Create(ctx context.Context, info *model.AuthInfo, in AssistantAgentInput) (*ResolvedAgent, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	if !assistantAgentKey.MatchString(in.Key) || reservedAgentKey(in.Key) {
		return nil, errAssistantAgentKeyInvalid
	}
	row := &model.AssistantAgent{Key: in.Key, Instructions: &in.Instructions, UnattendedRule: assistant.UnattendedOff, Place: in.Place}
	if row.Place == "" {
		row.Place = assistant.PlaceChat
	}
	if !assistant.ValidPlace(row.Place) {
		return nil, errAssistantAgentPlaceInvalid
	}
	session := row.Place == assistant.PlaceSession
	var err error
	if row.Name, err = agentLine(in.Name, assistantAgentNameMax, errAssistantAgentNameInvalid); err != nil {
		return nil, err
	}
	if row.Description, err = agentLine(in.Description, assistantAgentDescMax, errAssistantAgentDescriptionInvalid); err != nil {
		return nil, err
	}
	if row.Icon, err = agentIcon(in.Icon); err != nil {
		return nil, err
	}
	if row.ToolSet, err = agentToolSet(row.Place, in.ToolSet); err != nil {
		return nil, err
	}
	if in.UnattendedRule != nil {
		if session {
			if *in.UnattendedRule != assistant.UnattendedOff {
				return nil, errAssistantAgentFieldPlace("unattended_rule", row.Place)
			}
		} else if row.UnattendedRule, err = agentRule(*in.UnattendedRule); err != nil {
			return nil, err
		}
	}
	if err := checkAgentInstructions(row.Place, in.Instructions); err != nil {
		return nil, err
	}
	if row.Account, row.PermissionMode, err = agentSessionSettings(row.Place, in.Account, in.PermissionMode); err != nil {
		return nil, err
	}
	if row.Model, err = agentModelSetting(in.Model, assistant.ValidModel, errAssistantModelInvalid); err != nil {
		return nil, err
	}
	if row.Effort, err = agentModelSetting(in.Effort, assistant.ValidEffort, errAssistantEffortInvalid); err != nil {
		return nil, err
	}

	_, err = s.repo.GetByKey(ctx, in.Key)
	if err == nil {
		return nil, errAssistantAgentKeyTaken
	}
	if !errors.Is(err, model.ErrNotFound) {
		return nil, fmt.Errorf("checking assistant agent key %q: %w", in.Key, err)
	}
	if err := s.repo.Create(ctx, row); errors.Is(err, model.ErrConflict) {
		return nil, errAssistantAgentKeyTaken // a create that won the race for the key
	} else if err != nil {
		return nil, fmt.Errorf("creating assistant agent %q: %w", in.Key, err)
	}
	return resolveAgent(row)
}

// Update changes the agent with the key. A built-in's tool set and unattended
// rule come from code, so a patch may only repeat them, and instructions equal
// to its default store none, so it keeps getting the release's text. A custom
// agent whose tool set changes has its live chats stopped, so the next turn
// starts on the new set.
func (s *AssistantAgentService) Update(ctx context.Context, info *model.AuthInfo, key string, in AssistantAgentPatch) (*ResolvedAgent, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	row, b, err := s.loadForChange(ctx, key)
	if err != nil {
		return nil, err
	}
	place := rowPlace(row)
	if row.Builtin {
		place = b.PlaceOrChat()
	}
	if in.Place != nil && *in.Place != place {
		return nil, errAssistantAgentPlaceFixed
	}
	if in.Name != nil {
		if row.Name, err = agentLine(*in.Name, assistantAgentNameMax, errAssistantAgentNameInvalid); err != nil {
			return nil, err
		}
	}
	if in.Description != nil {
		if row.Description, err = agentLine(*in.Description, assistantAgentDescMax, errAssistantAgentDescriptionInvalid); err != nil {
			return nil, err
		}
	}
	if in.Icon != nil {
		if row.Icon, err = agentIcon(*in.Icon); err != nil {
			return nil, err
		}
	}
	if in.Instructions != nil {
		if err := checkAgentInstructions(place, *in.Instructions); err != nil {
			return nil, err
		}
		text := *in.Instructions
		row.Instructions = &text
		if row.Builtin && text == b.Instructions {
			row.Instructions = nil
		}
	}
	if in.Account != nil || in.PermissionMode != nil {
		// Checked as a create is, whichever of the two the patch names.
		account, mode, err := agentSessionSettings(place, deref(in.Account), deref(in.PermissionMode))
		if err != nil {
			return nil, err
		}
		if in.Account != nil {
			row.Account = account
		}
		if in.PermissionMode != nil {
			if row.Builtin {
				// A built-in's permission mode comes from code: a patch may only repeat it.
				if deref(mode) != b.PermissionMode {
					return nil, errAssistantAgentBuiltin
				}
			} else {
				row.PermissionMode = mode
			}
		}
	}
	setChanged := false
	if place == assistant.PlaceSession && in.UnattendedRule != nil && *in.UnattendedRule != assistant.UnattendedOff {
		return nil, errAssistantAgentFieldPlace("unattended_rule", place)
	}
	if row.Builtin {
		if (in.ToolSet != nil && *in.ToolSet != b.ToolSet) || (in.UnattendedRule != nil && *in.UnattendedRule != b.UnattendedRule && place != assistant.PlaceSession) {
			return nil, errAssistantAgentBuiltin
		}
	} else {
		if in.ToolSet != nil {
			set, err := agentToolSet(place, *in.ToolSet)
			if err != nil {
				return nil, err
			}
			setChanged, row.ToolSet = place == assistant.PlaceChat && set != row.ToolSet, set
		}
		if in.UnattendedRule != nil && place == assistant.PlaceChat {
			was := row.UnattendedRule
			if row.UnattendedRule, err = agentRule(*in.UnattendedRule); err != nil {
				return nil, err
			}
			if row.UnattendedRule == assistant.UnattendedOff && was != assistant.UnattendedOff {
				if err := s.checkNotInUse(ctx, row); err != nil {
					return nil, err
				}
			}
		}
	}
	if in.Model != nil {
		if row.Model, err = agentModelSetting(*in.Model, assistant.ValidModel, errAssistantModelInvalid); err != nil {
			return nil, err
		}
	}
	if in.Effort != nil {
		if row.Effort, err = agentModelSetting(*in.Effort, assistant.ValidEffort, errAssistantEffortInvalid); err != nil {
			return nil, err
		}
	}

	if err := s.save(ctx, row); err != nil {
		return nil, err
	}
	if setChanged && s.chats != nil {
		// Off the request, since a chat whose send is under way is stopped after
		// it. A missed stop is covered by the runner retiring a process whose
		// tool set a turn no longer names.
		id, key := row.ID, row.Key
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), assistantStopTimeout)
			defer cancel()
			if err := s.chats.StopAgentChats(ctx, id); err != nil {
				log.Ctx(ctx).Error().Err(err).Str("agent_key", key).Msg("stopping the chats of an assistant agent whose tool set changed")
			}
		}()
	}
	return resolveAgent(row)
}

// Delete deletes a custom agent and closes its open chats. A close that fails
// is logged and not returned: the delete stands, so the caller is answered
// success, and a chat left open refuses its next send because its agent is
// gone.
func (s *AssistantAgentService) Delete(ctx context.Context, info *model.AuthInfo, key string) error {
	if err := requireAdmin(info); err != nil {
		return err
	}
	row, _, err := s.loadForChange(ctx, key)
	if err != nil {
		return err
	}
	if row.Builtin {
		return errAssistantAgentBuiltin
	}
	if err := s.checkNotInUse(ctx, row); err != nil {
		return err
	}
	if err := s.repo.SoftDelete(ctx, row.ID); errors.Is(err, model.ErrNotFound) {
		return errAssistantAgentUnknown
	} else if err != nil {
		return fmt.Errorf("deleting assistant agent %q: %w", key, err)
	}
	if s.chats != nil && rowPlace(row) == assistant.PlaceChat { // a session agent has no chats
		if err := s.chats.CloseAgentChats(ctx, row.ID); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("agent_key", key).Msg("closing the chats of a deleted assistant agent")
		}
	}
	return nil
}

// ResetInstructions drops a built-in agent's edited instructions, so it runs
// code's default again.
func (s *AssistantAgentService) ResetInstructions(ctx context.Context, info *model.AuthInfo, key string) (*ResolvedAgent, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	row, _, err := s.loadForChange(ctx, key)
	if err != nil {
		return nil, err
	}
	if !row.Builtin {
		return nil, errAssistantAgentNotBuiltin
	}
	row.Instructions = nil
	if err := s.save(ctx, row); err != nil {
		return nil, err
	}
	return resolveAgent(row)
}

// Options returns the places, tool sets, unattended rules, icons, permission
// modes and instructions limits an agent can have.
func (s *AssistantAgentService) Options(_ context.Context, info *model.AuthInfo) (*AssistantAgentOptions, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	sets := make([]AssistantToolSetOption, 0, len(assistant.ToolSets))
	for _, set := range assistant.ToolSets {
		noAsk := set.NoAsk()
		tools := make([]AssistantToolOption, 0, len(set.Tools))
		for _, t := range set.Tools {
			tools = append(tools, AssistantToolOption{Name: t.Name, Kind: string(t.Kind), Asks: !slices.Contains(noAsk, t.Name)})
		}
		sets = append(sets, AssistantToolSetOption{Name: set.Name, Tools: tools})
	}
	return &AssistantAgentOptions{
		ToolSets:             sets,
		UnattendedRules:      slices.Clone(assistant.UnattendedRules),
		Icons:                slices.Clone(assistant.AgentIcons),
		InstructionsMaxBytes: assistant.MaxAgentInstructionsBytes,

		Places:                      slices.Clone(assistant.Places),
		SessionToolSets:             slices.Clone(assistant.SessionToolSets),
		PermissionModes:             slices.Clone(assistant.PermissionModes),
		SessionInstructionsMaxBytes: assistant.MaxSessionAgentInstructionsBytes,
	}, nil
}

// loadForChange loads the live agent with the key and, for a built-in, code's
// agent of that key. A missing agent, or a built-in code no longer knows,
// answers errAssistantAgentUnknown.
func (s *AssistantAgentService) loadForChange(ctx context.Context, key string) (*model.AssistantAgent, assistant.BuiltinAgent, error) {
	row, err := s.repo.GetByKey(ctx, key)
	if errors.Is(err, model.ErrNotFound) {
		return nil, assistant.BuiltinAgent{}, errAssistantAgentUnknown
	}
	if err != nil {
		return nil, assistant.BuiltinAgent{}, fmt.Errorf("loading assistant agent %q: %w", key, err)
	}
	var b assistant.BuiltinAgent
	if row.Builtin {
		var ok bool
		if b, ok = assistant.BuiltinAgentByKey(row.Key); !ok {
			return nil, assistant.BuiltinAgent{}, errAssistantAgentUnknown
		}
	}
	return row, b, nil
}

// save stores an updated agent; one deleted meanwhile is errAssistantAgentUnknown.
func (s *AssistantAgentService) save(ctx context.Context, row *model.AssistantAgent) error {
	if err := s.repo.Update(ctx, row); errors.Is(err, model.ErrNotFound) {
		return errAssistantAgentUnknown
	} else if err != nil {
		return fmt.Errorf("updating assistant agent %q: %w", row.Key, err)
	}
	return nil
}

// reservedAgentKey reports whether key is one no custom agent can take: a
// built-in agent's, or a word the admin routes use.
func reservedAgentKey(key string) bool {
	if key == assistantAgentReservedNew || key == assistantAgentReservedOpt {
		return true
	}
	_, builtin := assistant.BuiltinAgentByKey(key)
	return builtin
}

// agentLine trims s and checks it is 1 to limit runes with no hidden
// character: the name is printed unescaped into the prompt's first line.
func agentLine(s string, limit int, refusal error) (string, error) {
	s = strings.TrimSpace(s)
	if n := utf8.RuneCountInString(s); n < 1 || n > limit || strings.ContainsFunc(s, hiddenInLine) {
		return "", refusal
	}
	return s, nil
}

// hiddenInLine reports whether r breaks or disguises a printed line: a
// control character, a line or paragraph separator, or a format character (a
// zero-width space, a bidi override or isolate). Five format characters stay
// allowed: the zero-width non-joiner and joiner (U+200C, U+200D), which emoji
// sequences and Persian and Indic words need, and the bidi marks LRM, RLM and
// ALM (U+200E, U+200F, U+061C), which mixed Hebrew or Arabic and Latin text
// pasted from other apps carries and which, unlike an override or an isolate,
// cannot reorder the text around them.
func hiddenInLine(r rune) bool {
	switch r {
	case '\u200c', '\u200d', '\u200e', '\u200f', '\u061c':
		return false
	}
	return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
}

func agentIcon(icon string) (string, error) {
	if !slices.Contains(assistant.AgentIcons, icon) {
		return "", errAssistantAgentIconInvalid
	}
	return icon, nil
}

// agentToolSet checks a tool set name against the place's: the chat runner's
// for a chat agent, assistant.SessionToolSets for a session agent.
func agentToolSet(place, name string) (string, error) {
	if place == assistant.PlaceSession {
		if !assistant.ValidSessionToolSet(name) {
			return "", errAssistantAgentToolSetInvalid
		}
		return name, nil
	}
	if _, ok := assistant.ToolSetByName(name); !ok {
		return "", errAssistantAgentToolSetInvalid
	}
	return name, nil
}

func agentRule(rule string) (string, error) {
	if !assistant.ValidUnattendedRule(rule) {
		return "", errAssistantAgentRuleInvalid
	}
	return rule, nil
}

// checkAgentInstructions checks the instructions against the place's limit. A
// session agent also needs some: instructions that are empty or white space are
// refused. A chat agent's may be empty.
func checkAgentInstructions(place, s string) error {
	if place == assistant.PlaceSession {
		if strings.TrimSpace(s) == "" {
			return errAssistantAgentInstructionsRequired
		}
		if len(s) > assistant.MaxSessionAgentInstructionsBytes {
			return errAssistantAgentSessionInstructionsTooLarge
		}
		return nil
	}
	if len(s) > assistant.MaxAgentInstructionsBytes {
		return errAssistantAgentChatInstructionsTooLarge
	}
	return nil
}

// agentSessionSettings checks an agent's loom account and permission mode for
// its place. A chat agent has neither, so a non-empty one is refused; a session
// agent's account is at most assistantAgentAccountMax bytes on one line and its
// permission mode one of assistant.PermissionModes. "" is unset (nil).
func agentSessionSettings(place, account, mode string) (acc, pm *string, err error) {
	if place != assistant.PlaceSession {
		if account != "" {
			return nil, nil, errAssistantAgentFieldPlace("account", place)
		}
		if mode != "" {
			return nil, nil, errAssistantAgentFieldPlace("permission_mode", place)
		}
		return nil, nil, nil
	}
	account = strings.TrimSpace(account)
	if len(account) > assistantAgentAccountMax || strings.ContainsFunc(account, unicode.IsControl) {
		return nil, nil, errAssistantAgentAccountInvalid
	}
	if mode != "" && !assistant.ValidPermissionMode(mode) {
		return nil, nil, errAssistantAgentPermissionModeInvalid
	}
	if account != "" {
		acc = &account
	}
	if mode != "" {
		pm = &mode
	}
	return acc, pm, nil
}

// agentModelSetting checks an agent's model or effort: "" is unset (nil).
func agentModelSetting(v string, valid func(string) bool, refusal error) (*string, error) {
	if v == "" {
		return nil, nil
	}
	if !valid(v) {
		return nil, refusal
	}
	return &v, nil
}
