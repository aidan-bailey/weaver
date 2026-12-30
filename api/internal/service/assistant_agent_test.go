package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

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

// aagBuiltinAssistant is the built-in Assistant's row as migration 000097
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

// RefsByID returns every row asked for, deleted ones included, as the real
// query does.
func (r *aagRepo) RefsByID(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	out := map[uuid.UUID]model.AssistantAgentRef{}
	for _, a := range r.rows {
		if slices.Contains(ids, a.ID) {
			out[a.ID] = model.AssistantAgentRef{ID: a.ID, Key: a.Key, Name: a.Name, Icon: a.Icon}
		}
	}
	return out, nil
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

// aagSession is a custom session agent's row.
func aagSession(name string) model.AssistantAgent {
	row := aagCustom(name, assistant.ToolSetAgent, assistant.UnattendedOff, "Implement the item.")
	row.Place = assistant.PlaceSession
	return row
}

func TestPlacedAgents_OtherPlaceIsUnknown(t *testing.T) {
	chat := aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedReadOnly, "Critique.")
	sess := aagSession("Implementer")
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: newAagRepo(aagBuiltinAssistant(uuid.New()), chat, sess)})
	ctx := context.Background()
	inChat, inSession := s.In(assistant.PlaceChat), s.In(assistant.PlaceSession)

	// The whole service still sees both places.
	if _, err := s.ResolveByKey(ctx, "implementer"); err != nil {
		t.Fatalf("the whole service: %v", err)
	}

	checks := map[string]error{}
	_, checks["chat view, session key"] = inChat.ResolveByKey(ctx, "implementer")
	_, checks["chat view, session id"] = inChat.ResolveByID(ctx, sess.ID)
	_, checks["session view, chat key"] = inSession.ResolveByKey(ctx, "critic")
	_, checks["session view, chat id"] = inSession.ResolveByID(ctx, chat.ID)
	_, checks["chat view, no such key"] = inChat.ResolveByKey(ctx, "nope")
	_, checks["chat view, no such id"] = inChat.ResolveByID(ctx, uuid.New())
	for name, err := range checks {
		if !errors.Is(err, model.ErrNotFound) || errKey(err) != "assistant_agent_unknown" || !errors.Is(err, errAssistantAgentUnknown) {
			t.Errorf("%s: err = %v, want errAssistantAgentUnknown", name, err)
		}
	}

	if a, err := inChat.ResolveByKey(ctx, "critic"); err != nil || a.Key != "critic" {
		t.Errorf("chat view, chat key: %v %v", a, err)
	}
	if a, err := inChat.ResolveByID(ctx, chat.ID); err != nil || a.ID != chat.ID {
		t.Errorf("chat view, chat id: %v %v", a, err)
	}
	if a, err := inSession.ResolveByKey(ctx, "implementer"); err != nil || a.ID != sess.ID {
		t.Errorf("session view, session key: %v %v", a, err)
	}
	if a, err := inSession.ResolveByID(ctx, sess.ID); err != nil || a.Key != "implementer" {
		t.Errorf("session view, session id: %v %v", a, err)
	}

	keys := func(p *PlacedAgents) []string {
		got, err := p.ListResolved(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, a := range got {
			out = append(out, a.Key)
		}
		return out
	}
	if got := keys(inChat); !slices.Equal(got, []string{"assistant", "critic"}) {
		t.Errorf("chat ListResolved = %q, want [assistant critic]", got)
	}
	if got := keys(inSession); !slices.Equal(got, []string{"implementer"}) {
		t.Errorf("session ListResolved = %q, want [implementer]", got)
	}
}

// Refs names the agents of stored rows whatever their place and deleted mark;
// an unknown id is absent and a repository error passes through wrapped.
func TestPlacedAgents_RefsIgnoresPlaceAndDeletedMark(t *testing.T) {
	chat := aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedReadOnly, "Critique.")
	sess := aagSession("Implementer")
	sess.Icon = "hammer"
	gone := aagSession("Retired")
	deleted := gone.UpdatedAt
	gone.DeletedAt = &deleted
	repo := newAagRepo(chat, sess, gone)
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: repo})
	ctx := context.Background()

	unknown := uuid.New()
	for name, refs := range map[string]interface {
		Refs(context.Context, []uuid.UUID) (map[uuid.UUID]model.AssistantAgentRef, error)
	}{"the service": s, "a chat view": s.In(assistant.PlaceChat), "a session view": s.In(assistant.PlaceSession)} {
		got, err := refs.Refs(ctx, []uuid.UUID{chat.ID, sess.ID, gone.ID, unknown})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := map[uuid.UUID]model.AssistantAgentRef{
			chat.ID: {ID: chat.ID, Key: "critic", Name: "Critic", Icon: "search"},
			sess.ID: {ID: sess.ID, Key: "implementer", Name: "Implementer", Icon: "hammer"},
			gone.ID: {ID: gone.ID, Key: "retired", Name: "Retired", Icon: "search"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: refs = %v, want %v", name, got, want)
		}
	}

	repo.err = errors.New("db down")
	if _, err := s.In(assistant.PlaceSession).Refs(ctx, []uuid.UUID{sess.ID}); err == nil || !strings.Contains(err.Error(), "db down") {
		t.Errorf("repository error: err = %v, want it wrapped", err)
	}
}

func TestPlacedAgents_RepoErrorPassesThrough(t *testing.T) {
	repo := newAagRepo()
	repo.err = errors.New("db down")
	p := NewAssistantAgentService(AssistantAgentDeps{Repo: repo}).In(assistant.PlaceChat)
	ctx := context.Background()
	if _, err := p.ResolveByKey(ctx, "x"); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("ResolveByKey: err = %v, want the repository's error", err)
	}
	if _, err := p.ResolveByID(ctx, uuid.New()); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("ResolveByID: err = %v, want the repository's error", err)
	}
	if _, err := p.ListResolved(ctx); err == nil {
		t.Error("ListResolved: want the repository's error")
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
	if _, err := e.svc.EnsureRunChat(ctx, e.admin.UserID, uuid.New(), asvAssistantAgentID); errKey(err) != "assistant_agent_unknown" {
		t.Errorf("EnsureRunChat: err = %v, want assistant_agent_unknown", err)
	}
	for name, call := range map[string]func() error{
		"send": func() error { _, err := e.svc.Send(ctx, e.admin, e.admin.UserID, "hi", nil); return err },
		"list": func() error { _, err := e.svc.ListConversations(ctx, e.admin); return err },
		"temp": func() error { _, err := e.svc.CreateTempConversation(ctx, e.admin); return err },
	} {
		if err := call(); errKey(err) != "assistant_agent_unknown" {
			t.Errorf("%s: err = %v, want assistant_agent_unknown", name, err)
		}
	}
	if n := len(e.runner.turnsCopy()); n != 0 {
		t.Errorf("%d turns sent", n)
	}
	if got, err := e.svc.ListAgents(ctx, e.admin); err != nil || got == nil || len(got) != 0 {
		t.Errorf("ListAgents = %v, %v, want an empty list", got, err)
	}
}

// --- managing agents ---

// aagChats records the AssistantAgentChats calls, by agent id.
type aagChats struct {
	mu            sync.Mutex
	stops, closes []uuid.UUID
	err           error         // returned by both methods when set
	hold          chan struct{} // StopAgentChats waits for it to close, unless nil
}

func (c *aagChats) StopAgentChats(ctx context.Context, id uuid.UUID) error {
	if c.hold != nil {
		<-c.hold
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stops = append(c.stops, id)
	return c.err
}

func (c *aagChats) CloseAgentChats(_ context.Context, id uuid.UUID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closes = append(c.closes, id)
	return c.err
}

func (c *aagChats) calls() (stops, closes []uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.stops), slices.Clone(c.closes)
}

var aagAdmin = &model.AuthInfo{UserID: uuid.MustParse("0190a0a0-0000-7000-8000-0000000000ff"), GlobalRole: model.RoleAdmin}

// newAagManaged is a service over the built-in Assistant and the given rows,
// with a recording AssistantAgentChats.
func newAagManaged(rows ...model.AssistantAgent) (*AssistantAgentService, *aagRepo, *aagChats) {
	repo := newAagRepo(append([]model.AssistantAgent{aagBuiltinAssistant(uuid.New())}, rows...)...)
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: repo})
	chats := &aagChats{}
	s.SetChats(chats)
	return s, repo, chats
}

func aagInput() AssistantAgentInput {
	return AssistantAgentInput{Key: "critic", Name: "Critic", Description: "Critiques an item", Icon: "search",
		Instructions: "Critique the item.", ToolSet: assistant.ToolSetReader}
}

func TestAssistantAgentCreate_Validates(t *testing.T) {
	cases := []struct {
		name string
		edit func(in *AssistantAgentInput)
		key  string // "" means accepted
	}{
		{"key uppercase", func(in *AssistantAgentInput) { in.Key = "Bad" }, "assistant_agent_key_invalid"},
		{"key leading dash", func(in *AssistantAgentInput) { in.Key = "-a" }, "assistant_agent_key_invalid"},
		{"key 65 chars", func(in *AssistantAgentInput) { in.Key = strings.Repeat("a", 65) }, "assistant_agent_key_invalid"},
		{"key 64 chars", func(in *AssistantAgentInput) { in.Key = strings.Repeat("a", 64) }, ""},
		{"key empty", func(in *AssistantAgentInput) { in.Key = "" }, "assistant_agent_key_invalid"},
		{"key padded", func(in *AssistantAgentInput) { in.Key = " critic" }, "assistant_agent_key_invalid"},
		{"key new", func(in *AssistantAgentInput) { in.Key = "new" }, "assistant_agent_key_invalid"},
		{"key options", func(in *AssistantAgentInput) { in.Key = "options" }, "assistant_agent_key_invalid"},
		{"key assistant", func(in *AssistantAgentInput) { in.Key = "assistant" }, "assistant_agent_key_invalid"},
		{"key planner", func(in *AssistantAgentInput) { in.Key = "planner" }, "assistant_agent_key_invalid"},
		{"key taken", func(in *AssistantAgentInput) { in.Key = "taken" }, "assistant_agent_key_taken"},
		{"name empty", func(in *AssistantAgentInput) { in.Name = "" }, "assistant_agent_name_invalid"},
		{"name blank", func(in *AssistantAgentInput) { in.Name = "   " }, "assistant_agent_name_invalid"},
		{"name 41 runes", func(in *AssistantAgentInput) { in.Name = strings.Repeat("é", 41) }, "assistant_agent_name_invalid"},
		{"name 40 runes", func(in *AssistantAgentInput) { in.Name = strings.Repeat("é", 40) }, ""},
		{"name newline", func(in *AssistantAgentInput) { in.Name = "a\nb" }, "assistant_agent_name_invalid"},
		{"name tab", func(in *AssistantAgentInput) { in.Name = "a\tb" }, "assistant_agent_name_invalid"},
		{"description empty", func(in *AssistantAgentInput) { in.Description = "" }, "assistant_agent_description_invalid"},
		{"description 201 runes", func(in *AssistantAgentInput) { in.Description = strings.Repeat("d", 201) }, "assistant_agent_description_invalid"},
		{"description 200 runes", func(in *AssistantAgentInput) { in.Description = strings.Repeat("d", 200) }, ""},
		{"description return", func(in *AssistantAgentInput) { in.Description = "a\rb" }, "assistant_agent_description_invalid"},
		{"description NUL", func(in *AssistantAgentInput) { in.Description = "a\x00b" }, "assistant_agent_description_invalid"},
		{"icon bot", func(in *AssistantAgentInput) { in.Icon = "bot" }, "assistant_agent_icon_invalid"},
		{"tool set full", func(in *AssistantAgentInput) { in.ToolSet = "full" }, "assistant_agent_toolset_invalid"},
		{"rule sometimes", func(in *AssistantAgentInput) { in.UnattendedRule = ptr("sometimes") }, "assistant_agent_rule_invalid"},
		{"rule read_only", func(in *AssistantAgentInput) { in.UnattendedRule = ptr(assistant.UnattendedReadOnly) }, ""},
		{"model", func(in *AssistantAgentInput) { in.Model = "a b" }, "assistant_model_invalid"},
		{"effort", func(in *AssistantAgentInput) { in.Effort = "huge" }, "assistant_effort_invalid"},
		{"model and effort set", func(in *AssistantAgentInput) { in.Model, in.Effort = "opus", "high" }, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _ := newAagManaged(aagCustom("Taken", assistant.ToolSetReader, assistant.UnattendedOff, "x"))
			in := aagInput()
			tc.edit(&in)
			a, err := s.Create(context.Background(), aagAdmin, in)
			if tc.key == "" {
				if err != nil {
					t.Fatalf("err = %v, want accepted", err)
				}
				if a.Key != in.Key || a.Builtin {
					t.Fatalf("created %+v", a.AssistantAgent)
				}
				return
			}
			if errKey(err) != tc.key {
				t.Fatalf("err = %v, want %s", err, tc.key)
			}
			want := model.ErrValidation
			if tc.key == "assistant_agent_key_taken" {
				want = model.ErrConflict
			}
			if !errors.Is(err, want) {
				t.Fatalf("err = %v, want it to wrap %v", err, want)
			}
		})
	}
}

func TestAssistantAgentCreate_ParamsAndStoredValues(t *testing.T) {
	s, repo, _ := newAagManaged()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		edit         func(in *AssistantAgentInput)
		param, value string
	}{
		"key":         {func(in *AssistantAgentInput) { in.Key = "BAD" }, "pattern", "^[a-z0-9][a-z0-9-]{0,63}$"},
		"name":        {func(in *AssistantAgentInput) { in.Name = "" }, "max", "40"},
		"description": {func(in *AssistantAgentInput) { in.Description = "" }, "max", "200"},
	} {
		in := aagInput()
		tc.edit(&in)
		_, err := s.Create(ctx, aagAdmin, in)
		if _, p := model.ErrorKey(err); p[tc.param] != tc.value {
			t.Errorf("%s: params %v, want %s %q", name, p, tc.param, tc.value)
		}
	}

	in := aagInput()
	in.Name, in.Description, in.Model, in.Effort = "  Critic  ", "\tCritiques an item ", "opus", "high"
	a, err := s.Create(ctx, aagAdmin, in)
	if err != nil {
		t.Fatal(err)
	}
	row, _ := repo.GetByKey(ctx, "critic")
	if row.Name != "Critic" || row.Description != "Critiques an item" || a.Name != "Critic" {
		t.Errorf("stored name %q description %q", row.Name, row.Description)
	}
	if row.Model == nil || *row.Model != "opus" || row.Effort == nil || *row.Effort != "high" {
		t.Errorf("stored model %v effort %v", row.Model, row.Effort)
	}
}

func TestAssistantAgentCreate_KeyRaceIsTaken(t *testing.T) {
	repo := &aagRaceRepo{aagRepo: newAagRepo()}
	s := NewAssistantAgentService(AssistantAgentDeps{Repo: repo})
	_, err := s.Create(context.Background(), aagAdmin, aagInput())
	if !errors.Is(err, model.ErrConflict) || errKey(err) != "assistant_agent_key_taken" {
		t.Fatalf("err = %v, want assistant_agent_key_taken", err)
	}
}

// aagRaceRepo answers Create with ErrConflict, as an insert that lost a race
// for the key does.
type aagRaceRepo struct{ *aagRepo }

func (r *aagRaceRepo) Create(context.Context, *model.AssistantAgent) error { return model.ErrConflict }

func TestAssistantAgentCreate_InstructionsLimit(t *testing.T) {
	s, _, _ := newAagManaged()
	ctx := context.Background()
	in := aagInput()
	in.Instructions = strings.Repeat("é", 32768)
	if len(in.Instructions) != assistant.MaxAgentInstructionsBytes {
		t.Fatalf("setup: %d bytes", len(in.Instructions))
	}
	a, err := s.Create(ctx, aagAdmin, in)
	if err != nil || a.Text != in.Instructions {
		t.Fatalf("at the limit: err = %v", err)
	}
	in.Key, in.Instructions = "critic-2", in.Instructions+"x"
	_, err = s.Create(ctx, aagAdmin, in)
	if !errors.Is(err, model.ErrValidation) || errKey(err) != "assistant_agent_instructions_too_large" {
		t.Fatalf("over the limit: err = %v", err)
	}
	if _, p := model.ErrorKey(err); p["max"] != "65536" {
		t.Fatalf("params %v", p)
	}
}

func TestAssistantAgentCreate_Defaults(t *testing.T) {
	s, _, _ := newAagManaged()
	ctx := context.Background()
	in := aagInput()
	in.Instructions = ""
	a, err := s.Create(ctx, aagAdmin, in)
	if err != nil {
		t.Fatal(err)
	}
	if a.UnattendedRule != assistant.UnattendedOff || a.Rule != assistant.UnattendedOff {
		t.Errorf("rule %q / %q, want off", a.UnattendedRule, a.Rule)
	}
	if a.Model != nil || a.Effort != nil {
		t.Errorf("model %v effort %v, want unset", a.Model, a.Effort)
	}
	got, err := s.ResolveByKey(ctx, "critic")
	if err != nil {
		t.Fatal(err)
	}
	if got.Builtin || got.Set.Name != assistant.ToolSetReader || got.Text != "" || got.InstructionsDefault || got.ID != a.ID {
		t.Errorf("resolved %+v set %q text %q", got.AssistantAgent, got.Set.Name, got.Text)
	}
}

func TestAssistantAgentGetAndList(t *testing.T) {
	s, _, _ := newAagManaged(aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedOff, "x"))
	ctx := context.Background()
	a, err := s.Get(ctx, aagAdmin, "critic")
	if err != nil || a.Name != "Critic" {
		t.Fatalf("Get = %+v, %v", a, err)
	}
	if _, err := s.Get(ctx, aagAdmin, "nope"); errKey(err) != "assistant_agent_unknown" {
		t.Fatalf("Get unknown: err = %v", err)
	}
	all, err := s.List(ctx, aagAdmin)
	if err != nil || len(all) != 2 || all[0].Key != assistant.AgentKeyAssistant || all[1].Key != "critic" {
		t.Fatalf("List = %+v, %v", all, err)
	}
}

func TestAssistantAgentUpdate_Builtin(t *testing.T) {
	s, repo, chats := newAagManaged()
	ctx := context.Background()
	b, _ := assistant.BuiltinAgentByKey(assistant.AgentKeyAssistant)
	key := assistant.AgentKeyAssistant

	a, err := s.Update(ctx, aagAdmin, key, AssistantAgentPatch{Name: ptr(" Helper "), Description: ptr("Helps"),
		Icon: ptr("compass"), Model: ptr("opus"), Effort: ptr("max")})
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "Helper" || a.Description != "Helps" || a.Icon != "compass" || *a.Model != "opus" || *a.Effort != "max" {
		t.Fatalf("updated %+v", a.AssistantAgent)
	}
	if a.Key != key || !a.Builtin || a.Set.Name != assistant.ToolSetAssistant || a.Rule != assistant.UnattendedStandard {
		t.Fatalf("updated built-in lost code's values: %+v", a.AssistantAgent)
	}

	for name, p := range map[string]AssistantAgentPatch{
		"tool set": {ToolSet: ptr(assistant.ToolSetReader)},
		"rule":     {UnattendedRule: ptr(assistant.UnattendedOff)},
	} {
		_, err := s.Update(ctx, aagAdmin, key, p)
		if !errors.Is(err, model.ErrValidation) || errKey(err) != "assistant_agent_builtin" {
			t.Errorf("%s: err = %v, want assistant_agent_builtin", name, err)
		}
	}
	if _, err := s.Update(ctx, aagAdmin, key, AssistantAgentPatch{ToolSet: ptr(assistant.ToolSetAssistant),
		UnattendedRule: ptr(assistant.UnattendedStandard)}); err != nil {
		t.Fatalf("code's own set and rule: err = %v", err)
	}

	a, err = s.Update(ctx, aagAdmin, key, AssistantAgentPatch{Instructions: ptr(b.Instructions)})
	if err != nil {
		t.Fatal(err)
	}
	row, _ := repo.GetByKey(ctx, key)
	if row.Instructions != nil || !a.InstructionsDefault || a.Text != b.Instructions {
		t.Fatalf("default instructions stored %v, default %v", row.Instructions, a.InstructionsDefault)
	}

	a, err = s.Update(ctx, aagAdmin, key, AssistantAgentPatch{Instructions: ptr("Be terse.")})
	if err != nil {
		t.Fatal(err)
	}
	row, _ = repo.GetByKey(ctx, key)
	if row.Instructions == nil || *row.Instructions != "Be terse." || a.InstructionsDefault || a.Text != "Be terse." {
		t.Fatalf("edited instructions stored %v, default %v", row.Instructions, a.InstructionsDefault)
	}

	a, err = s.ResetInstructions(ctx, aagAdmin, key)
	if err != nil {
		t.Fatal(err)
	}
	row, _ = repo.GetByKey(ctx, key)
	if row.Instructions != nil || !a.InstructionsDefault || a.Text != b.Instructions {
		t.Fatalf("reset stored %v, default %v", row.Instructions, a.InstructionsDefault)
	}
	if a.Name != "Helper" {
		t.Fatalf("reset changed the name: %q", a.Name)
	}

	if _, err := s.Update(ctx, aagAdmin, key, AssistantAgentPatch{Model: ptr(""), Effort: ptr("")}); err != nil {
		t.Fatal(err)
	}
	row, _ = repo.GetByKey(ctx, key)
	if row.Model != nil || row.Effort != nil {
		t.Fatalf("model %v effort %v, want cleared", row.Model, row.Effort)
	}
	if stops, _ := chats.calls(); len(stops) != 0 {
		t.Fatalf("a built-in's update stopped chats: %v", stops)
	}
}

func TestAssistantAgentUpdate_Validates(t *testing.T) {
	custom := aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedOff, "x")
	s, _, _ := newAagManaged(custom)
	ctx := context.Background()
	cases := map[string]struct {
		key   string
		patch AssistantAgentPatch
		want  string
	}{
		"unknown agent":            {"nope", AssistantAgentPatch{Name: ptr("X")}, "assistant_agent_unknown"},
		"name blank":               {"critic", AssistantAgentPatch{Name: ptr("  ")}, "assistant_agent_name_invalid"},
		"name tab":                 {"critic", AssistantAgentPatch{Name: ptr("a\tb")}, "assistant_agent_name_invalid"},
		"description NUL":          {"critic", AssistantAgentPatch{Description: ptr("a\x00b")}, "assistant_agent_description_invalid"},
		"icon":                     {"critic", AssistantAgentPatch{Icon: ptr("bot")}, "assistant_agent_icon_invalid"},
		"tool set":                 {"critic", AssistantAgentPatch{ToolSet: ptr("full")}, "assistant_agent_toolset_invalid"},
		"rule":                     {"critic", AssistantAgentPatch{UnattendedRule: ptr("sometimes")}, "assistant_agent_rule_invalid"},
		"instructions":             {"critic", AssistantAgentPatch{Instructions: ptr(strings.Repeat("x", 65537))}, "assistant_agent_instructions_too_large"},
		"model":                    {"critic", AssistantAgentPatch{Model: ptr("a b")}, "assistant_model_invalid"},
		"effort":                   {"critic", AssistantAgentPatch{Effort: ptr("huge")}, "assistant_effort_invalid"},
		"built-in instructions":    {"assistant", AssistantAgentPatch{Instructions: ptr(strings.Repeat("x", 65537))}, "assistant_agent_instructions_too_large"},
		"built-in name newline":    {"assistant", AssistantAgentPatch{Name: ptr("a\nb")}, "assistant_agent_name_invalid"},
		"built-in unknown toolset": {"assistant", AssistantAgentPatch{ToolSet: ptr("full")}, "assistant_agent_builtin"},
	}
	for name, tc := range cases {
		if _, err := s.Update(ctx, aagAdmin, tc.key, tc.patch); errKey(err) != tc.want {
			t.Errorf("%s: err = %v, want %s", name, err, tc.want)
		}
	}
	a, _ := s.Get(ctx, aagAdmin, "critic")
	if a.Name != "Critic" || a.ToolSet != assistant.ToolSetReader || a.Text != "x" {
		t.Fatalf("a refused update changed the agent: %+v", a.AssistantAgent)
	}
}

func TestAssistantAgentUpdate_Custom(t *testing.T) {
	custom := aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedOff, "x")
	s, repo, _ := newAagManaged(custom)
	ctx := context.Background()
	a, err := s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{Instructions: ptr(""),
		UnattendedRule: ptr(assistant.UnattendedReadOnly), Description: ptr(" New ")})
	if err != nil {
		t.Fatal(err)
	}
	row, _ := repo.GetByKey(ctx, "critic")
	if row.Instructions == nil || *row.Instructions != "" || row.UnattendedRule != assistant.UnattendedReadOnly || row.Description != "New" {
		t.Fatalf("stored %+v", row)
	}
	if a.Text != "" || a.Rule != assistant.UnattendedReadOnly || a.Name != "Critic" {
		t.Fatalf("resolved %+v", a)
	}
}

func TestAssistantAgentUpdate_CustomToolSetStopsItsChats(t *testing.T) {
	custom := aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedOff, "x")
	s, _, chats := newAagManaged(custom)
	ctx := context.Background()

	if _, err := s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{Name: ptr("Reviewer")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{ToolSet: ptr(assistant.ToolSetReader)}); err != nil {
		t.Fatal(err)
	}
	if stops, closes := chats.calls(); len(stops) != 0 || len(closes) != 0 {
		t.Fatalf("an update that kept the set: stops %v closes %v", stops, closes)
	}

	a, err := s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{ToolSet: ptr(assistant.ToolSetAssistant)})
	if err != nil {
		t.Fatal(err)
	}
	if a.Set.Name != assistant.ToolSetAssistant {
		t.Fatalf("set %q", a.Set.Name)
	}
	stopped := func(n int) {
		t.Helper()
		eventually(t, "the chats stopped", func() bool {
			stops, _ := chats.calls()
			return slices.Equal(stops, slices.Repeat([]uuid.UUID{custom.ID}, n))
		})
	}
	stopped(1)

	// The stop can wait for a send that is under way: the admin doesn't, and it goes on
	// when their request is over.
	chats.hold = make(chan struct{})
	reqCtx, cancel := context.WithCancel(ctx)
	if _, err := s.Update(reqCtx, aagAdmin, "critic", AssistantAgentPatch{ToolSet: ptr(assistant.ToolSetReader)}); err != nil {
		t.Fatal(err)
	}
	cancel()
	close(chats.hold)
	stopped(2)

	// A failed stop is logged; the saved update stands.
	chats.mu.Lock()
	chats.err = errors.New("runner down")
	chats.mu.Unlock()
	a, err = s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{ToolSet: ptr(assistant.ToolSetAssistant)})
	if err != nil || a.Set.Name != assistant.ToolSetAssistant {
		t.Fatalf("update with a failing stop: %+v, %v", a, err)
	}
	stopped(3)
}

func TestAssistantAgentDelete(t *testing.T) {
	custom := aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedOff, "x")
	s, _, chats := newAagManaged(custom)
	ctx := context.Background()

	err := s.Delete(ctx, aagAdmin, assistant.AgentKeyAssistant)
	if !errors.Is(err, model.ErrValidation) || errKey(err) != "assistant_agent_builtin" {
		t.Fatalf("built-in: err = %v", err)
	}
	if err := s.Delete(ctx, aagAdmin, "critic"); err != nil {
		t.Fatal(err)
	}
	if _, closes := chats.calls(); !slices.Equal(closes, []uuid.UUID{custom.ID}) {
		t.Fatalf("closes %v, want [%s]", closes, custom.ID)
	}
	if _, err := s.ResolveByKey(ctx, "critic"); errKey(err) != "assistant_agent_unknown" {
		t.Fatalf("resolve after delete: err = %v", err)
	}
	if err := s.Delete(ctx, aagAdmin, "critic"); errKey(err) != "assistant_agent_unknown" {
		t.Fatalf("delete again: err = %v", err)
	}
	// The key is free again.
	if _, err := s.Create(ctx, aagAdmin, aagInput()); err != nil {
		t.Fatalf("re-create: %v", err)
	}
}

// A close that fails once the agent is deleted is logged with the agent's key
// and not returned: the delete stands, and a retry would answer that the agent
// is unknown.
func TestAssistantAgentDelete_CloseErrorAfterDelete(t *testing.T) {
	custom := aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedOff, "x")
	s, _, chats := newAagManaged(custom)
	chats.err = errors.New("runner down")
	var out logBuffer
	ctx := zerolog.New(&out).WithContext(context.Background())
	if err := s.Delete(ctx, aagAdmin, "critic"); err != nil {
		t.Fatalf("err = %v, want the delete to answer success", err)
	}
	if _, closes := chats.calls(); !slices.Equal(closes, []uuid.UUID{custom.ID}) {
		t.Fatalf("closes %v, want [%s]", closes, custom.ID)
	}
	if _, err := s.ResolveByKey(ctx, "critic"); errKey(err) != "assistant_agent_unknown" {
		t.Fatalf("the delete did not stand: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, `"level":"warn"`) || !strings.Contains(got, `"agent_key":"critic"`) || !strings.Contains(got, "runner down") {
		t.Fatalf("log = %s, want a warning with the agent key and the error", got)
	}
}

// aagCounter is an AgentActionCounter that reports a fixed count and records
// the agents it was asked about.
type aagCounter struct {
	n     int
	err   error
	asked []uuid.UUID
}

func (c *aagCounter) CountByAgent(_ context.Context, id uuid.UUID) (int, error) {
	c.asked = append(c.asked, id)
	return c.n, c.err
}

func TestAssistantAgent_InUse(t *testing.T) {
	ctx := context.Background()
	newEnv := func(rule string, c *aagCounter) (*AssistantAgentService, model.AssistantAgent) {
		custom := aagCustom("Critic", assistant.ToolSetReader, rule, "x")
		d := AssistantAgentDeps{Repo: newAagRepo(aagBuiltinAssistant(uuid.New()), custom)}
		if c != nil { // a nil *aagCounter in the interface would not be a nil counter
			d.Actions = c
		}
		return NewAssistantAgentService(d), custom
	}
	off := assistant.UnattendedOff

	t.Run("a delete and a turn-off name the count", func(t *testing.T) {
		s, custom := newEnv(assistant.UnattendedStandard, &aagCounter{n: 3})
		err := s.Delete(ctx, aagAdmin, "critic")
		if !errors.Is(err, model.ErrConflict) || errKey(err) != "assistant_agent_in_use" {
			t.Fatalf("delete: err = %v, want a keyed conflict", err)
		}
		if _, params := model.ErrorKey(err); params["count"] != "3" {
			t.Errorf("delete params %v, want count 3", params)
		}
		_, err = s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{UnattendedRule: &off})
		if !errors.Is(err, model.ErrConflict) || errKey(err) != "assistant_agent_in_use" {
			t.Fatalf("update: err = %v, want a keyed conflict", err)
		}
		if got, _ := s.ResolveByID(ctx, custom.ID); got == nil || got.Rule != assistant.UnattendedStandard {
			t.Errorf("after the refusals: %+v", got)
		}
	})

	t.Run("a built-in is refused as a built-in without counting", func(t *testing.T) {
		c := &aagCounter{n: 3}
		s, _ := newEnv(assistant.UnattendedStandard, c)
		if err := s.Delete(ctx, aagAdmin, assistant.AgentKeyAssistant); errKey(err) != "assistant_agent_builtin" {
			t.Fatalf("err = %v, want assistant_agent_builtin", err)
		}
		if len(c.asked) != 0 {
			t.Errorf("counted %v for a built-in", c.asked)
		}
	})

	t.Run("no counter counts nothing", func(t *testing.T) {
		s, _ := newEnv(assistant.UnattendedStandard, nil)
		if _, err := s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{UnattendedRule: &off}); err != nil {
			t.Fatal(err)
		}
		if err := s.Delete(ctx, aagAdmin, "critic"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a counter error is returned and nothing changes", func(t *testing.T) {
		c := &aagCounter{err: errors.New("db down")}
		s, custom := newEnv(assistant.UnattendedStandard, c)
		if err := s.Delete(ctx, aagAdmin, "critic"); !errors.Is(err, c.err) {
			t.Fatalf("delete: err = %v, want the counter's", err)
		}
		if _, err := s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{UnattendedRule: &off}); !errors.Is(err, c.err) {
			t.Fatalf("update: err = %v, want the counter's", err)
		}
		if got, err := s.ResolveByID(ctx, custom.ID); err != nil || got.Rule != assistant.UnattendedStandard {
			t.Errorf("after the failures: %+v, %v", got, err)
		}
	})

	t.Run("an agent already off is not counted", func(t *testing.T) {
		c := &aagCounter{n: 3}
		s, _ := newEnv(assistant.UnattendedOff, c)
		if _, err := s.Update(ctx, aagAdmin, "critic", AssistantAgentPatch{UnattendedRule: &off}); err != nil {
			t.Fatal(err)
		}
		if len(c.asked) != 0 {
			t.Errorf("counted %v for an agent already off", c.asked)
		}
	})
}

func TestAssistantAgentReset_CustomRefused(t *testing.T) {
	s, _, _ := newAagManaged(aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedOff, "x"))
	ctx := context.Background()
	_, err := s.ResetInstructions(ctx, aagAdmin, "critic")
	if !errors.Is(err, model.ErrValidation) || errKey(err) != "assistant_agent_not_builtin" {
		t.Fatalf("err = %v, want assistant_agent_not_builtin", err)
	}
	if _, err := s.ResetInstructions(ctx, aagAdmin, "nope"); errKey(err) != "assistant_agent_unknown" {
		t.Fatalf("unknown: err = %v", err)
	}
}

func TestAssistantAgentOptions(t *testing.T) {
	s, _, _ := newAagManaged()
	o, err := s.Options(context.Background(), aagAdmin)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, set := range o.ToolSets {
		names = append(names, set.Name)
	}
	if !slices.Equal(names, []string{assistant.ToolSetAssistant, assistant.ToolSetReader, assistant.ToolSetAuthor}) {
		t.Fatalf("sets %q", names)
	}
	asks := func(set AssistantToolSetOption, tool string) (AssistantToolOption, bool) {
		i := slices.IndexFunc(set.Tools, func(t AssistantToolOption) bool { return t.Name == tool })
		if i < 0 {
			return AssistantToolOption{}, false
		}
		return set.Tools[i], true
	}
	for tool, want := range map[string]bool{"delete": true, "update_items": true, "get_items": false} {
		got, ok := asks(o.ToolSets[0], tool)
		if !ok || got.Asks != want {
			t.Errorf("assistant %s: %+v (found %v), want asks %v", tool, got, ok, want)
		}
	}
	if d, _ := asks(o.ToolSets[0], "delete"); d.Kind != string(assistant.ToolDelete) {
		t.Errorf("delete kind %q", d.Kind)
	}
	if len(o.ToolSets[1].Tools) == 0 {
		t.Fatal("reader has no tools")
	}
	for _, tool := range o.ToolSets[1].Tools {
		if tool.Asks {
			t.Errorf("reader %s asks", tool.Name)
		}
	}
	if !slices.Equal(o.UnattendedRules, assistant.UnattendedRules) || !slices.Equal(o.Icons, assistant.AgentIcons) ||
		o.InstructionsMaxBytes != 65536 {
		t.Fatalf("options %+v", o)
	}
}

func TestAssistantAgentService_AdminOnly(t *testing.T) {
	s, _, chats := newAagManaged(aagCustom("Critic", assistant.ToolSetReader, assistant.UnattendedOff, "x"))
	ctx := context.Background()
	user := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	checks := map[string]error{}
	_, checks["list"] = s.List(ctx, user)
	_, checks["get"] = s.Get(ctx, user, "critic")
	_, checks["create"] = s.Create(ctx, user, aagInput())
	_, checks["update"] = s.Update(ctx, user, "critic", AssistantAgentPatch{ToolSet: ptr(assistant.ToolSetAssistant)})
	checks["delete"] = s.Delete(ctx, user, "critic")
	_, checks["reset"] = s.ResetInstructions(ctx, user, assistant.AgentKeyAssistant)
	_, checks["options"] = s.Options(ctx, user)
	_, checks["nil info"] = s.List(ctx, nil)
	for name, err := range checks {
		if !errors.Is(err, model.ErrForbidden) {
			t.Errorf("%s: err = %v, want ErrForbidden", name, err)
		}
	}
	if stops, closes := chats.calls(); len(stops) != 0 || len(closes) != 0 {
		t.Fatalf("a refused call reached the chats: %v %v", stops, closes)
	}
}

func TestOverlayBuiltin_SessionAgent(t *testing.T) {
	other := "bypassPermissions"
	row := model.AssistantAgent{ID: uuid.New(), Key: "implementer", Name: "Implementer", Builtin: true,
		ToolSet: assistant.ToolSetReader, UnattendedRule: assistant.UnattendedStandard, PermissionMode: &other}
	b := assistant.BuiltinAgent{Key: "implementer", Place: assistant.PlaceSession, ToolSet: assistant.ToolSetAgent,
		UnattendedRule: assistant.UnattendedStandard, PermissionMode: "plan", Instructions: "Build it."}

	a := &ResolvedAgent{AssistantAgent: row}
	overlayBuiltin(a, &row, b)
	if a.Place != assistant.PlaceSession || a.ToolSet != assistant.ToolSetAgent || a.UnattendedRule != assistant.UnattendedOff ||
		a.PermissionMode == nil || *a.PermissionMode != "plan" || a.Text != "Build it." || !a.InstructionsDefault {
		t.Fatalf("overlaid %+v", a)
	}
	if *row.PermissionMode != other {
		t.Errorf("the row's permission mode changed to %q", *row.PermissionMode)
	}

	// A chat built-in takes its place from code too, and has no permission mode.
	chat := assistant.BuiltinAgent{Key: "assistant", ToolSet: assistant.ToolSetAssistant, UnattendedRule: assistant.UnattendedStandard}
	a = &ResolvedAgent{AssistantAgent: row}
	overlayBuiltin(a, &row, chat)
	if a.Place != assistant.PlaceChat || a.PermissionMode != nil || a.UnattendedRule != assistant.UnattendedStandard {
		t.Errorf("overlaid chat built-in %+v", a)
	}
}

func TestResolveAgent_SessionAgent(t *testing.T) {
	text := "Build it."
	row := model.AssistantAgent{ID: uuid.New(), Key: "implementer", Name: "Implementer", Place: assistant.PlaceSession,
		ToolSet: assistant.ToolSetAgent, UnattendedRule: assistant.UnattendedStandard, Instructions: &text}
	a, err := resolveAgent(&row)
	if err != nil {
		t.Fatal(err)
	}
	if a.Place != assistant.PlaceSession || a.Rule != assistant.UnattendedOff || a.UnattendedRule != assistant.UnattendedOff ||
		a.ToolSet != assistant.ToolSetAgent || a.Text != text {
		t.Errorf("resolved %+v", a)
	}
	if !reflect.DeepEqual(a.Set, assistant.ToolSet{}) {
		t.Errorf("a session agent has the chat tool set %+v", a.Set)
	}

	// A chat tool set is not a session agent's, and the agent tool set is not a chat agent's.
	row.ToolSet = assistant.ToolSetReader
	if _, err := resolveAgent(&row); !errors.Is(err, errAssistantToolSetUnknown) {
		t.Errorf("a session agent on a chat tool set: err = %v", err)
	}
	row.Place, row.ToolSet = "", assistant.ToolSetAgent
	if _, err := resolveAgent(&row); !errors.Is(err, errAssistantToolSetUnknown) {
		t.Errorf("a chat agent on the agent tool set: err = %v", err)
	}
}

func aagSessionInput() AssistantAgentInput {
	return AssistantAgentInput{Key: "implementer", Name: "Implementer", Description: "Builds things", Icon: "wrench",
		Instructions: "Build it.", ToolSet: assistant.ToolSetAgent, Place: assistant.PlaceSession, Account: "work", PermissionMode: "auto"}
}

func TestAssistantAgentOptions_Places(t *testing.T) {
	s, _, _ := newAagManaged()
	o, err := s.Options(context.Background(), aagAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.Places, assistant.Places) || !slices.Equal(o.SessionToolSets, assistant.SessionToolSets) ||
		!slices.Equal(o.PermissionModes, assistant.PermissionModes) || o.SessionInstructionsMaxBytes != assistant.MaxSessionAgentInstructionsBytes {
		t.Errorf("options %+v", o)
	}
}

func TestAssistantAgentCreate_SessionAgentNeverReachesTheChatChecks(t *testing.T) {
	s, repo, _ := newAagManaged()
	a, err := s.Create(context.Background(), aagAdmin, aagSessionInput())
	if err != nil {
		t.Fatal(err)
	}
	stored := repo.rows[1] // after the built-in Assistant
	if stored.Place != assistant.PlaceSession || stored.UnattendedRule != assistant.UnattendedOff ||
		stored.Account == nil || *stored.Account != "work" || stored.PermissionMode == nil || *stored.PermissionMode != "auto" {
		t.Errorf("stored %+v", stored)
	}
	if a.Place != assistant.PlaceSession || a.Rule != assistant.UnattendedOff {
		t.Errorf("resolved %+v", a)
	}

	// A chat agent refused for an account or permission mode is never written.
	in := aagInput()
	in.Account = "work"
	if _, err := s.Create(context.Background(), aagAdmin, in); errKey(err) != "assistant_agent_field_place" {
		t.Fatalf("err = %v", err)
	}
	if len(repo.rows) != 2 {
		t.Errorf("%d rows, want 2", len(repo.rows))
	}
}
