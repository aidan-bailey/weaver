package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// aagRepo is an in-memory AssistantAgentRepo. List returns the live rows in
// the real query's order, lower(name) then id.
type aagRepo struct {
	mu   sync.Mutex
	rows []model.AssistantAgent
	err  error // returned by every read when set
}

func newAagRepo(rows ...model.AssistantAgent) *aagRepo {
	return &aagRepo{rows: rows}
}

// aagBuiltinAssistant is the built-in Assistant's row as migration 000096
// inserts it, with the given id.
func aagBuiltinAssistant(id uuid.UUID) model.AssistantAgent {
	return model.AssistantAgent{ID: id, Key: assistant.AgentKeyAssistant, Name: "Assistant", Description: "The general assistant",
		Icon: "sparkles", ToolSet: assistant.ToolSetAssistant, UnattendedRule: assistant.UnattendedStandard, Builtin: true}
}

func (r *aagRepo) List(_ context.Context) ([]model.AssistantAgent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	out := []model.AssistantAgent{}
	for _, a := range r.rows {
		if a.DeletedAt == nil {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b model.AssistantAgent) int {
		if c := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	return out, nil
}

func (r *aagRepo) find(match func(a *model.AssistantAgent) bool) (*model.AssistantAgent, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	for i := range r.rows {
		if a := &r.rows[i]; a.DeletedAt == nil && match(a) {
			cp := *a
			return &cp, nil
		}
	}
	return nil, model.ErrNotFound
}

func (r *aagRepo) GetByKey(_ context.Context, key string) (*model.AssistantAgent, error) {
	return r.find(func(a *model.AssistantAgent) bool { return a.Key == key })
}

func (r *aagRepo) GetByID(_ context.Context, id uuid.UUID) (*model.AssistantAgent, error) {
	return r.find(func(a *model.AssistantAgent) bool { return a.ID == id })
}

func (r *aagRepo) Create(_ context.Context, a *model.AssistantAgent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, x := range r.rows {
		if x.DeletedAt == nil && x.Key == a.Key {
			return model.ErrConflict
		}
	}
	a.ID, a.Builtin = uuid.New(), false
	r.rows = append(r.rows, *a)
	return nil
}

func (r *aagRepo) Update(_ context.Context, a *model.AssistantAgent) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rows {
		if r.rows[i].ID == a.ID && r.rows[i].DeletedAt == nil {
			key, builtin := r.rows[i].Key, r.rows[i].Builtin
			r.rows[i] = *a
			r.rows[i].Key, r.rows[i].Builtin = key, builtin
			return nil
		}
	}
	return model.ErrNotFound
}

func (r *aagRepo) SoftDelete(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.rows {
		if r.rows[i].ID == id && r.rows[i].DeletedAt == nil && !r.rows[i].Builtin {
			now := r.rows[i].UpdatedAt
			r.rows[i].DeletedAt = &now
			return nil
		}
	}
	return model.ErrNotFound
}

func aagCustom(name, set, rule, text string) model.AssistantAgent {
	return model.AssistantAgent{ID: uuid.New(), Key: strings.ToLower(name), Name: name, Description: name + " agent", Icon: "search",
		Instructions: &text, ToolSet: set, UnattendedRule: rule}
}

func TestResolveAgent_BuiltinTakesItsSetRuleAndDefaultFromCode(t *testing.T) {
	row := aagBuiltinAssistant(uuid.New())
	row.ToolSet, row.UnattendedRule = assistant.ToolSetReader, assistant.UnattendedOff // a stale or tampered row
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(row)})
	b, _ := assistant.BuiltinAgentByKey(assistant.AgentKeyAssistant)

	for name, resolve := range map[string]func() (*ResolvedAgent, error){
		"by key": func() (*ResolvedAgent, error) {
			return s.ResolveByKey(context.Background(), assistant.AgentKeyAssistant)
		},
		"by id": func() (*ResolvedAgent, error) { return s.ResolveByID(context.Background(), row.ID) },
	} {
		t.Run(name, func(t *testing.T) {
			a, err := resolve()
			if err != nil {
				t.Fatal(err)
			}
			if a.Set.Name != assistant.ToolSetAssistant || a.Rule != assistant.UnattendedStandard {
				t.Errorf("set %q rule %q, want code's %q, %q", a.Set.Name, a.Rule, assistant.ToolSetAssistant, assistant.UnattendedStandard)
			}
			if a.ToolSet != assistant.ToolSetAssistant || a.UnattendedRule != assistant.UnattendedStandard {
				t.Errorf("embedded ToolSet %q UnattendedRule %q, want code's", a.ToolSet, a.UnattendedRule)
			}
			if a.Text != b.Instructions || !a.InstructionsDefault {
				t.Errorf("Text default = %v, Text %.40q; want code's default", a.InstructionsDefault, a.Text)
			}
			if a.ID != row.ID || a.Name != "Assistant" {
				t.Errorf("resolved %+v, want the row's id and name", a.AssistantAgent)
			}
			if ref := a.Ref(); ref != (model.AssistantAgentRef{ID: row.ID, Key: "assistant", Name: "Assistant", Icon: "sparkles"}) {
				t.Errorf("Ref = %+v", ref)
			}
			if p := a.promptAgent(); p.Name != "Assistant" || p.Instructions != b.Instructions || p.Set.Name != assistant.ToolSetAssistant {
				t.Errorf("promptAgent = %+v", p)
			}
		})
	}
}

func TestResolveAgent_EditedBuiltinRunsItsEdit(t *testing.T) {
	row := aagBuiltinAssistant(uuid.New())
	edit := "Be terse."
	row.Instructions = &edit
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(row)})
	a, err := s.ResolveByKey(context.Background(), assistant.AgentKeyAssistant)
	if err != nil {
		t.Fatal(err)
	}
	if a.Text != edit || a.InstructionsDefault {
		t.Fatalf("Text %q default %v, want the edit and false", a.Text, a.InstructionsDefault)
	}
	if a.Set.Name != assistant.ToolSetAssistant {
		t.Fatalf("set %q, want code's", a.Set.Name)
	}
}

func TestResolveAgent_Custom(t *testing.T) {
	row := aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedReadOnly, "Critique the item.")
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(aagBuiltinAssistant(uuid.New()), row)})
	a, err := s.ResolveByID(context.Background(), row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if a.Set.Name != assistant.ToolSetReader || a.Rule != assistant.UnattendedReadOnly || a.Text != "Critique the item." || a.InstructionsDefault {
		t.Fatalf("resolved set %q rule %q text %q default %v", a.Set.Name, a.Rule, a.Text, a.InstructionsDefault)
	}
	if a.Key != "critic" || a.Builtin {
		t.Fatalf("resolved %+v", a.AssistantAgent)
	}
}

func TestResolveAgent_UnknownOrDeleted(t *testing.T) {
	gone := aagCustom("Gone", assistant.ToolSetReader, assistant.UnattendedOff, "x")
	at := gone.CreatedAt
	gone.DeletedAt = &at
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(aagBuiltinAssistant(uuid.New()), gone)})
	ctx := context.Background()
	checks := map[string]error{}
	_, checks["unknown key"] = s.ResolveByKey(ctx, "nope")
	_, checks["random id"] = s.ResolveByID(ctx, uuid.New())
	_, checks["deleted key"] = s.ResolveByKey(ctx, "gone")
	_, checks["deleted id"] = s.ResolveByID(ctx, gone.ID)
	for name, err := range checks {
		if !errors.Is(err, model.ErrNotFound) || errKey(err) != "assistant_agent_unknown" {
			t.Errorf("%s: err = %v, want assistant_agent_unknown", name, err)
		}
	}
}

func TestResolveAgent_BuiltinCodeDoesNotKnow(t *testing.T) {
	row := aagBuiltinAssistant(uuid.New())
	row.Key = "retired"
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(row)})
	if _, err := s.ResolveByKey(context.Background(), "retired"); errKey(err) != "assistant_agent_unknown" {
		t.Fatalf("err = %v, want assistant_agent_unknown", err)
	}
}

func TestResolveAgent_CustomOnAnUnknownSet(t *testing.T) {
	row := aagCustom("Odd", "no-such-set", assistant.UnattendedOff, "x")
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(row)})
	_, err := s.ResolveByKey(context.Background(), "odd")
	if !errors.Is(err, model.ErrConflict) || errKey(err) != "assistant_toolset_unknown" {
		t.Fatalf("err = %v, want assistant_toolset_unknown", err)
	}
}

func TestResolveAgent_RepoError(t *testing.T) {
	repo := newAagRepo()
	repo.err = errors.New("db down")
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: repo})
	ctx := context.Background()
	if _, err := s.ResolveByKey(ctx, "x"); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("ResolveByKey: err = %v, want the repository's error", err)
	}
	if _, err := s.ResolveByID(ctx, uuid.New()); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("ResolveByID: err = %v, want the repository's error", err)
	}
	if _, err := s.ListResolved(ctx); err == nil {
		t.Error("ListResolved: want the repository's error")
	}
}

func TestListResolved_AssistantFirstThenByName(t *testing.T) {
	beta := aagCustom("Beta", assistant.ToolSetReader, assistant.UnattendedOff, "b")
	alpha := aagCustom("alpha", assistant.ToolSetAssistant, assistant.UnattendedStandard, "a")
	broken := aagCustom("Broken", "no-such-set", assistant.UnattendedOff, "x")
	builtin := aagBuiltinAssistant(uuid.New())
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(beta, builtin, broken, alpha)})
	got, err := s.ListResolved(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range got {
		names = append(names, a.Name)
	}
	if !slices.Equal(names, []string{"Assistant", "alpha", "Beta"}) {
		t.Fatalf("ListResolved = %q, want [Assistant alpha Beta]", names)
	}
	if got[0].Set.Name != assistant.ToolSetAssistant || got[2].Set.Name != assistant.ToolSetReader {
		t.Fatalf("sets %q, %q", got[0].Set.Name, got[2].Set.Name)
	}
}

// TestAssistant_NoAgentResolver pins the worker's AssistantService (no Agents):
// a path that needs an agent answers assistant_agent_unknown, never panics.
func TestAssistant_NoAgentResolver(t *testing.T) {
	e := newAsvEnv(t)
	e.svc.agents = nil
	e.workItem(7)
	ctx := context.Background()
	ref := model.AssistantItemLookup{Namespace: "acme", ProjectKey: "ADEVT", ItemNumber: 7}
	for _, create := range []bool{true, false} {
		if _, err := e.svc.OpenItemConversation(ctx, e.admin, ref, create); errKey(err) != "assistant_agent_unknown" {
			t.Errorf("OpenItemConversation(create %v): err = %v, want assistant_agent_unknown", create, err)
		}
	}
	if _, err := e.svc.EnsureRunChat(ctx, e.admin.UserID, uuid.New()); errKey(err) != "assistant_agent_unknown" {
		t.Errorf("EnsureRunChat: err = %v, want assistant_agent_unknown", err)
	}
}
