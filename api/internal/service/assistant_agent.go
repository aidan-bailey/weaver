package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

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
}

// AssistantAgentService resolves stored agents against code's tables of
// built-in agents and tool sets.
type AssistantAgentService struct {
	repo AssistantAgentRepo
}

// NewAssistantAgentService creates an AssistantAgentService.
func NewAssistantAgentService(d AssistantAgentDeps) *AssistantAgentService {
	return &AssistantAgentService{repo: d.Repo}
}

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
		a.ToolSet, a.UnattendedRule = b.ToolSet, b.UnattendedRule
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
