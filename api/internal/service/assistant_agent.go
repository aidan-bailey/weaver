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

// resolveAgent overlays a stored row with code. A built-in takes its tool set
// and unattended rule from the built-in agent of its key (one code doesn't know
// is errAssistantAgentUnknown) and runs its stored instructions or code's
// default. A custom agent runs its own, and a tool set ToolSetByName doesn't
// know is errAssistantToolSetUnknown.
func resolveAgent(row *model.AssistantAgent) (*ResolvedAgent, error) {
	a := &ResolvedAgent{AssistantAgent: *row}
	if row.Builtin {
		b, ok := assistant.BuiltinAgentByKey(row.Key)
		if !ok {
			return nil, errAssistantAgentUnknown
		}
		a.ToolSet, a.UnattendedRule, a.BuiltinText = b.ToolSet, b.UnattendedRule, &b.Instructions
		if row.Instructions != nil {
			a.Text = *row.Instructions
		} else {
			a.Text, a.InstructionsDefault = b.Instructions, true
		}
	} else if row.Instructions != nil {
		a.Text = *row.Instructions
	}
	set, ok := assistant.ToolSetByName(a.ToolSet)
	if !ok {
		return nil, errAssistantToolSetUnknown
	}
	a.Set, a.Rule = set, a.UnattendedRule
	return a, nil
}

// The limits on what an admin gives an agent.
const (
	assistantAgentKeyPattern  = `^[a-z0-9][a-z0-9-]{0,63}$`
	assistantAgentNameMax     = 40
	assistantAgentDescMax     = 200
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
	errAssistantAgentInstructionsTooLarge = model.NewKeyedError(model.ErrValidation, "assistant_agent_instructions_too_large",
		"an agent's instructions must be at most "+strconv.Itoa(assistant.MaxAgentInstructionsBytes)+" bytes",
		map[string]string{"max": strconv.Itoa(assistant.MaxAgentInstructionsBytes)})
	errAssistantAgentBuiltin = model.NewKeyedError(model.ErrValidation, "assistant_agent_builtin",
		"a built-in agent's key, tool set and unattended rule come from code, and it can't be deleted", nil)
	errAssistantAgentNotBuiltin = model.NewKeyedError(model.ErrValidation, "assistant_agent_not_builtin",
		"only a built-in agent has default instructions to reset to", nil)
)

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

// AssistantAgentInput is a create. Model and Effort "" mean unset;
// UnattendedRule nil means off.
type AssistantAgentInput struct {
	Key, Name, Description, Icon, Instructions, ToolSet string
	UnattendedRule                                      *string
	Model, Effort                                       string
}

// AssistantAgentPatch is an update: nil keeps a field; Model or Effort ""
// clears it.
type AssistantAgentPatch struct {
	Name, Description, Icon, Instructions, ToolSet, UnattendedRule, Model, Effort *string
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
	row := &model.AssistantAgent{Key: in.Key, Instructions: &in.Instructions, UnattendedRule: assistant.UnattendedOff}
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
	if row.ToolSet, err = agentToolSet(in.ToolSet); err != nil {
		return nil, err
	}
	if in.UnattendedRule != nil {
		if row.UnattendedRule, err = agentRule(*in.UnattendedRule); err != nil {
			return nil, err
		}
	}
	if err := checkAgentInstructions(in.Instructions); err != nil {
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
		if err := checkAgentInstructions(*in.Instructions); err != nil {
			return nil, err
		}
		text := *in.Instructions
		row.Instructions = &text
		if row.Builtin && text == b.Instructions {
			row.Instructions = nil
		}
	}
	setChanged := false
	if row.Builtin {
		if (in.ToolSet != nil && *in.ToolSet != b.ToolSet) || (in.UnattendedRule != nil && *in.UnattendedRule != b.UnattendedRule) {
			return nil, errAssistantAgentBuiltin
		}
	} else {
		if in.ToolSet != nil {
			set, err := agentToolSet(*in.ToolSet)
			if err != nil {
				return nil, err
			}
			setChanged, row.ToolSet = set != row.ToolSet, set
		}
		if in.UnattendedRule != nil {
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
		// A missed stop is covered by the runner retiring a process whose
		// tool set a turn no longer names.
		if err := s.chats.StopAgentChats(ctx, row.ID); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("agent_key", row.Key).Msg("stopping the chats of an assistant agent whose tool set changed")
		}
	}
	return resolveAgent(row)
}

// Delete deletes a custom agent and closes its open chats. A close that fails
// is returned after the delete stands.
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
	if s.chats != nil {
		if err := s.chats.CloseAgentChats(ctx, row.ID); err != nil {
			return fmt.Errorf("closing the chats of deleted assistant agent %q: %w", key, err)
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

// Options returns the tool sets, unattended rules, icons and instructions
// limit an agent can have.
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
// zero-width space, a bidi override). The zero-width joiner and non-joiner stay
// allowed, since emoji sequences and Persian and Indic words need them.
func hiddenInLine(r rune) bool {
	if r == '\u200c' || r == '\u200d' {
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

func agentToolSet(name string) (string, error) {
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

func checkAgentInstructions(s string) error {
	if len(s) > assistant.MaxAgentInstructionsBytes {
		return errAssistantAgentInstructionsTooLarge
	}
	return nil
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
