package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// mockTransitionActionRepo keeps transitions and actions in memory. Its
// ActionsFor mirrors the SQL: enabled actions of a system-wide workflow's
// transition, by position.
type mockTransitionActionRepo struct {
	scopes  map[uuid.UUID]model.TransitionScope // by transition ID
	actions map[uuid.UUID]*model.TransitionAction
	created int
}

func newMockTransitionActionRepo() *mockTransitionActionRepo {
	return &mockTransitionActionRepo{
		scopes:  make(map[uuid.UUID]model.TransitionScope),
		actions: make(map[uuid.UUID]*model.TransitionAction),
	}
}

func (m *mockTransitionActionRepo) addTransition(workflowID uuid.UUID, projectID *uuid.UUID, from, to string) uuid.UUID {
	id := uuid.New()
	m.scopes[id] = model.TransitionScope{
		Transition:        model.WorkflowTransition{ID: id, WorkflowID: workflowID, FromStatus: from, ToStatus: to},
		WorkflowProjectID: projectID,
	}
	return id
}

func (m *mockTransitionActionRepo) GetTransitionScope(_ context.Context, workflowID, transitionID uuid.UUID) (*model.TransitionScope, error) {
	sc, ok := m.scopes[transitionID]
	if !ok || sc.Transition.WorkflowID != workflowID {
		return nil, model.ErrNotFound
	}
	return &sc, nil
}

func (m *mockTransitionActionRepo) sorted(keep func(*model.TransitionAction) bool) []model.TransitionAction {
	var out []model.TransitionAction
	for _, a := range m.actions {
		if keep(a) {
			out = append(out, *a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Position != out[j].Position {
			return out[i].Position < out[j].Position
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

func (m *mockTransitionActionRepo) ListByTransition(_ context.Context, transitionID uuid.UUID) ([]model.TransitionAction, error) {
	return m.sorted(func(a *model.TransitionAction) bool { return a.TransitionID == transitionID }), nil
}

func (m *mockTransitionActionRepo) GetByID(_ context.Context, transitionID, actionID uuid.UUID) (*model.TransitionAction, error) {
	a, ok := m.actions[actionID]
	if !ok || a.TransitionID != transitionID {
		return nil, model.ErrNotFound
	}
	cp := *a
	return &cp, nil
}

func (m *mockTransitionActionRepo) Create(_ context.Context, a *model.TransitionAction) error {
	pos := 0
	for _, other := range m.actions {
		if other.TransitionID == a.TransitionID && other.Position >= pos {
			pos = other.Position + 1
		}
	}
	m.created++
	a.Position = pos
	a.CreatedAt = time.Unix(int64(m.created), 0).UTC()
	a.UpdatedAt = a.CreatedAt
	cp := *a
	m.actions[a.ID] = &cp
	return nil
}

func (m *mockTransitionActionRepo) Update(_ context.Context, a *model.TransitionAction) error {
	if _, ok := m.actions[a.ID]; !ok {
		return model.ErrNotFound
	}
	cp := *a
	m.actions[a.ID] = &cp
	return nil
}

func (m *mockTransitionActionRepo) Delete(_ context.Context, transitionID, actionID uuid.UUID) error {
	a, ok := m.actions[actionID]
	if !ok || a.TransitionID != transitionID {
		return model.ErrNotFound
	}
	delete(m.actions, actionID)
	return nil
}

func (m *mockTransitionActionRepo) Reorder(_ context.Context, transitionID uuid.UUID, ids []uuid.UUID) error {
	for i, id := range ids {
		a, ok := m.actions[id]
		if !ok || a.TransitionID != transitionID {
			return model.ErrNotFound
		}
		a.Position = i
	}
	return nil
}

func (m *mockTransitionActionRepo) ActionsFor(_ context.Context, workflowID uuid.UUID, from, to string) ([]model.TransitionAction, error) {
	return m.sorted(func(a *model.TransitionAction) bool {
		sc := m.scopes[a.TransitionID]
		return a.Enabled && sc.WorkflowProjectID == nil && sc.Transition.WorkflowID == workflowID &&
			sc.Transition.FromStatus == from && sc.Transition.ToStatus == to
	}), nil
}

type transitionActionFixture struct {
	svc          *TransitionActionService
	repo         *mockTransitionActionRepo
	admin        *model.AuthInfo
	workflowID   uuid.UUID
	transitionID uuid.UUID
}

// fakeActionAgents is the TransitionActionAgents of these tests. It holds the
// built-in Assistant (standard), reader-bot (read_only) and parked (off), all
// chat agents, and implementer, a session agent, and
// answers a missing or deleted agent as AssistantAgentService does.
type fakeActionAgents struct {
	agents []ResolvedAgent
	err    error // when set, every call fails with it
}

func newFakeActionAgents() *fakeActionAgents {
	mk := func(key, name, rule string, builtin bool) ResolvedAgent {
		return ResolvedAgent{AssistantAgent: model.AssistantAgent{ID: uuid.New(), Key: key, Name: name, Builtin: builtin}, Rule: rule}
	}
	implementer := mk("implementer", "Implementer", "off", false)
	implementer.Place = assistant.PlaceSession
	return &fakeActionAgents{agents: []ResolvedAgent{
		mk("assistant", "Assistant", "standard", true),
		mk("reader-bot", "Reader Bot", "read_only", false),
		mk("parked", "Parked", "off", false),
		implementer,
	}}
}

func (f *fakeActionAgents) find(match func(ResolvedAgent) bool) (*ResolvedAgent, error) {
	if f.err != nil {
		return nil, f.err
	}
	for _, a := range f.agents {
		if a.DeletedAt == nil && match(a) {
			return &a, nil
		}
	}
	return nil, errAssistantAgentUnknown
}

func (f *fakeActionAgents) ResolveByKey(_ context.Context, key string) (*ResolvedAgent, error) {
	return f.find(func(a ResolvedAgent) bool { return a.Key == key })
}

func (f *fakeActionAgents) ResolveByID(_ context.Context, id uuid.UUID) (*ResolvedAgent, error) {
	return f.find(func(a ResolvedAgent) bool { return a.ID == id })
}

func (f *fakeActionAgents) ListResolved(context.Context) ([]ResolvedAgent, error) {
	if f.err != nil {
		return nil, f.err
	}
	return slices.Clone(f.agents), nil
}

func newTransitionActionFixture() transitionActionFixture {
	repo := newMockTransitionActionRepo()
	wf := uuid.New()
	svc := NewTransitionActionService(repo)
	svc.SetAgents(newFakeActionAgents())
	return transitionActionFixture{
		svc:          svc,
		repo:         repo,
		admin:        &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin},
		workflowID:   wf,
		transitionID: repo.addTransition(wf, nil, "open", "in_progress"),
	}
}

func (f transitionActionFixture) create(t *testing.T, in CreateTransitionActionInput) *model.TransitionAction {
	t.Helper()
	a, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID, in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return a
}

func startInput(prompt string) CreateTransitionActionInput {
	return CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: &prompt}
}

// wantKey fails unless err is a validation error carrying the given key.
func wantKey(t *testing.T, err error, sentinel error, key string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %q, got nil", key)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected %v, got %v", sentinel, err)
	}
	if got, _ := model.ErrorKey(err); got != key {
		t.Fatalf("expected key %q, got %q (%v)", key, got, err)
	}
}

func TestTransitionActionCreate_DefaultsAndAppends(t *testing.T) {
	f := newTransitionActionFixture()

	first := f.create(t, CreateTransitionActionInput{
		ActionType:    model.TransitionActionStartSession,
		Prompt:        strPtr("Work on {{display_id}}: {{ title }}"),
		ContextFields: []string{"description", "comments"},
	})
	if first.SessionPolicy != model.SessionPolicyReuseOrNew {
		t.Errorf("session_policy = %q, want reuse_or_new", first.SessionPolicy)
	}
	if !first.Enabled || !first.PostOutputAsComment {
		t.Errorf("enabled=%v post_output_as_comment=%v, want both true", first.Enabled, first.PostOutputAsComment)
	}
	if first.Position != 0 {
		t.Errorf("first position = %d, want 0", first.Position)
	}
	if first.CreatedBy == nil || *first.CreatedBy != f.admin.UserID {
		t.Errorf("created_by = %v, want %s", first.CreatedBy, f.admin.UserID)
	}
	if first.TransitionID != f.transitionID {
		t.Errorf("transition_id = %s, want %s", first.TransitionID, f.transitionID)
	}

	second := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionEndSession})
	if second.SessionPolicy != model.SessionPolicyEnd {
		t.Errorf("end_session default policy = %q, want end", second.SessionPolicy)
	}
	if second.Position != 1 {
		t.Errorf("second position = %d, want 1", second.Position)
	}
	if second.ContextFields == nil {
		t.Error("context_fields is nil, want an empty list")
	}
}

func TestTransitionActionCreate_ExplicitFlags(t *testing.T) {
	f := newTransitionActionFixture()
	in := startInput("go")
	in.SessionPolicy = model.SessionPolicyNew
	in.Enabled = ptr(false)
	in.PostOutputAsComment = ptr(false)

	a := f.create(t, in)
	if a.SessionPolicy != model.SessionPolicyNew || a.Enabled || a.PostOutputAsComment {
		t.Errorf("got policy=%q enabled=%v post=%v", a.SessionPolicy, a.Enabled, a.PostOutputAsComment)
	}
}

func TestTransitionActionCreate_SystemKeyHasNoCreator(t *testing.T) {
	f := newTransitionActionFixture()
	info := &model.AuthInfo{GlobalRole: model.RoleAdmin, KeyType: "system"}
	a, err := f.svc.Create(context.Background(), info, f.workflowID, f.transitionID, startInput("go"))
	if err != nil {
		t.Fatal(err)
	}
	if a.CreatedBy != nil {
		t.Errorf("created_by = %v, want nil for a caller without a user", a.CreatedBy)
	}
}

func TestTransitionActionCreate_Validation(t *testing.T) {
	long := strings.Repeat("x", maxTransitionActionPromptLength+1)
	cases := []struct {
		name string
		in   CreateTransitionActionInput
		key  string
	}{
		{"unknown type", CreateTransitionActionInput{ActionType: "launch", Prompt: strPtr("x")}, "transition_action_invalid_type"},
		{"unknown policy", CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), SessionPolicy: "sometimes"}, "transition_action_invalid_policy"},
		{"start with reuse", CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), SessionPolicy: model.SessionPolicyReuse}, "transition_action_policy_mismatch"},
		{"start with end", CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), SessionPolicy: model.SessionPolicyEnd}, "transition_action_policy_mismatch"},
		{"prompt with new", CreateTransitionActionInput{ActionType: model.TransitionActionPromptSession, Prompt: strPtr("x"), SessionPolicy: model.SessionPolicyNew}, "transition_action_policy_mismatch"},
		{"end with reuse", CreateTransitionActionInput{ActionType: model.TransitionActionEndSession, SessionPolicy: model.SessionPolicyReuse}, "transition_action_policy_mismatch"},
		{"start without prompt", CreateTransitionActionInput{ActionType: model.TransitionActionStartSession}, "transition_action_prompt_required"},
		{"prompt_session without prompt", CreateTransitionActionInput{ActionType: model.TransitionActionPromptSession}, "transition_action_prompt_required"},
		{"blank prompt", CreateTransitionActionInput{ActionType: model.TransitionActionPromptSession, Prompt: strPtr("  \n ")}, "transition_action_prompt_required"},
		{"prompt too long", CreateTransitionActionInput{ActionType: model.TransitionActionPromptSession, Prompt: &long}, "transition_action_prompt_too_long"},
		{"unknown context field", CreateTransitionActionInput{ActionType: model.TransitionActionEndSession, ContextFields: []string{"title", "secrets"}}, "transition_action_unknown_context_field"},
		{"duplicate context field", CreateTransitionActionInput{ActionType: model.TransitionActionEndSession, ContextFields: []string{"title", "title"}}, "transition_action_duplicate_context_field"},
		{"unknown placeholder", startInput("Do {{titel}}"), "transition_action_unknown_placeholder"},
		{"empty placeholder", startInput("Do {{ }}"), "transition_action_unknown_placeholder"},
		{"unclosed placeholder", startInput("Do {{title"), "transition_action_malformed_placeholder"},
		{"nested braces", startInput("Do {{{title}}}"), "transition_action_malformed_placeholder"},
		{"stray closing braces", startInput("Do title}}"), "transition_action_malformed_placeholder"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTransitionActionFixture()
			_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID, tc.in)
			wantKey(t, err, model.ErrValidation, tc.key)
			if len(f.repo.actions) != 0 {
				t.Error("an invalid action was stored")
			}
		})
	}
}

func TestTransitionActionCreate_ValidCombinations(t *testing.T) {
	cases := []CreateTransitionActionInput{
		{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), SessionPolicy: model.SessionPolicyNew},
		{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), SessionPolicy: model.SessionPolicyReuseOrNew},
		{ActionType: model.TransitionActionPromptSession, Prompt: strPtr("x"), SessionPolicy: model.SessionPolicyReuse},
		{ActionType: model.TransitionActionPromptSession, Prompt: strPtr("x"), SessionPolicy: model.SessionPolicyReuseOrNew},
		{ActionType: model.TransitionActionEndSession, SessionPolicy: model.SessionPolicyEnd},
		{ActionType: model.TransitionActionEndSession, Prompt: strPtr("Wrap up: {{comments}}")},
		{ActionType: model.TransitionActionRunAgent, Agent: strPtr("assistant"), SkillName: strPtr("triage")},
	}
	for _, in := range cases {
		f := newTransitionActionFixture()
		if _, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID, in); err != nil {
			t.Errorf("%s/%s: %v", in.ActionType, in.SessionPolicy, err)
		}
	}
}

// A skill action takes the item_chat policy and never posts, even when no
// other action on the transition does, and needs no prompt.
func TestTransitionActionCreate_SkillActionDefaults(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
	if a.SessionPolicy != model.SessionPolicyItemChat {
		t.Errorf("session_policy = %q, want item_chat", a.SessionPolicy)
	}
	if a.PostOutputAsComment {
		t.Error("post_output_as_comment = true, want false")
	}
	if a.Prompt != nil {
		t.Errorf("prompt = %q, want nil", *a.Prompt)
	}
	if a.SkillName == nil || *a.SkillName != "triage" {
		t.Errorf("skill_name = %v, want triage", a.SkillName)
	}
	if len(a.ContextFields) != 0 {
		t.Errorf("context_fields = %v, want empty", a.ContextFields)
	}
}

func TestTransitionAction_SkillValidation(t *testing.T) {
	skill := model.TransitionActionRunAgent
	cases := []struct {
		name string
		in   CreateTransitionActionInput
		key  string
	}{
		{"no skill or prompt", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant")}, "transition_action_run_needs_skill_or_prompt"},
		{"blank skill and prompt", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("  "), Prompt: strPtr(" ")}, "transition_action_run_needs_skill_or_prompt"},
		{"no agent", CreateTransitionActionInput{ActionType: skill, SkillName: strPtr("triage")}, "transition_action_agent_required"},
		{"blank agent", CreateTransitionActionInput{ActionType: skill, Agent: strPtr(" "), SkillName: strPtr("triage")}, "transition_action_agent_required"},
		{"unknown agent", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("nobody"), SkillName: strPtr("triage")}, "transition_action_agent_unknown"},
		{"agent off", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("parked"), SkillName: strPtr("triage")}, "transition_action_agent_not_unattended"},
		{"agent on prompt_session", CreateTransitionActionInput{ActionType: model.TransitionActionPromptSession, Prompt: strPtr("x"), Agent: strPtr("implementer")}, "transition_action_agent_unsupported"},
		{"chat agent on start_session", CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), Agent: strPtr("assistant")}, "transition_action_agent_place"},
		{"unknown agent on start_session", CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), Agent: strPtr("nobody")}, "transition_action_agent_unknown"},
		{"agent on end_session", CreateTransitionActionInput{ActionType: model.TransitionActionEndSession, Agent: strPtr("assistant")}, "transition_action_agent_unsupported"},
		{"unknown placeholder in prompt", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), Prompt: strPtr("{{nope}}")}, "transition_action_unknown_placeholder"},
		{"uppercase skill", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("Triage")}, "transition_action_skill_invalid"},
		{"scoped skill", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("me:triage")}, "transition_action_skill_invalid"},
		{"context fields", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("triage"), ContextFields: []string{"title"}}, "transition_action_context_fields_unsupported"},
		{"post output", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("triage"), PostOutputAsComment: ptr(true)}, "transition_action_post_output_unsupported"},
		{"skill on end_session", CreateTransitionActionInput{ActionType: model.TransitionActionEndSession, SkillName: strPtr("triage")}, "transition_action_skill_unsupported"},
		{"skill with start policy", CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("triage"), SessionPolicy: model.SessionPolicyNew}, "transition_action_policy_mismatch"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTransitionActionFixture()
			_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID, tc.in)
			wantKey(t, err, model.ErrValidation, tc.key)
			if len(f.repo.actions) != 0 {
				t.Error("an invalid action was stored")
			}
		})
	}
}

func TestTransitionAction_SkillValidationParams(t *testing.T) {
	f := newTransitionActionFixture()
	_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID,
		CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("assistant"), SkillName: strPtr("me:triage")})
	_, params := model.ErrorKey(err)
	if params["skill"] != "me:triage" {
		t.Errorf("params = %v, want skill=me:triage", params)
	}
	_, err = f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID,
		CreateTransitionActionInput{ActionType: model.TransitionActionPromptSession, SessionPolicy: model.SessionPolicyReuse, Prompt: strPtr("x"), SkillName: strPtr("triage")})
	_, params = model.ErrorKey(err)
	if params["type"] != model.TransitionActionPromptSession {
		t.Errorf("params = %v, want type=prompt_session", params)
	}
}

// A skill action does not count as the transition's posting action: it never
// posts, so a later start_session still defaults to posting.
func TestTransitionActionCreate_SkillActionLeavesPostOutputFree(t *testing.T) {
	f := newTransitionActionFixture()
	f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
	if a := f.create(t, startInput("x")); !a.PostOutputAsComment {
		t.Error("start_session after a skill action did not default to posting")
	}
}

func TestTransitionActionUpdate_SkillAction(t *testing.T) {
	ctx := context.Background()
	skill := model.TransitionActionRunAgent

	t.Run("changes the skill", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := f.create(t, CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
		got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{SkillName: strPtr("review")})
		if err != nil {
			t.Fatal(err)
		}
		if got.SkillName == nil || *got.SkillName != "review" {
			t.Errorf("skill_name = %v, want review", got.SkillName)
		}
	})

	t.Run("empty skill clears it and then a skill or prompt is required", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := f.create(t, CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
		_, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{SkillName: strPtr("")})
		wantKey(t, err, model.ErrValidation, "transition_action_run_needs_skill_or_prompt")
	})

	t.Run("type change away from skill clears the skill", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := f.create(t, CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
		got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
			ActionType:    ptr(model.TransitionActionStartSession),
			SessionPolicy: ptr(model.SessionPolicyNew),
			Prompt:        strPtr("start"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if got.SkillName != nil {
			t.Errorf("skill_name = %q, want cleared", *got.SkillName)
		}
		if got.ActionType != model.TransitionActionStartSession {
			t.Errorf("action_type = %q", got.ActionType)
		}
	})

	t.Run("type change away from skill still validates the rest", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := f.create(t, CreateTransitionActionInput{ActionType: skill, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
		_, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
			ActionType:    ptr(model.TransitionActionStartSession),
			SessionPolicy: ptr(model.SessionPolicyNew),
		})
		wantKey(t, err, model.ErrValidation, "transition_action_prompt_required")
	})

	t.Run("type change to skill keeps the item_chat policy requirement", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := f.create(t, startInput("x"))
		_, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
			ActionType: ptr(skill),
			Agent:      strPtr("assistant"),
			SkillName:  strPtr("triage"),
		})
		wantKey(t, err, model.ErrValidation, "transition_action_policy_mismatch")
	})
}

func TestTransitionActionCreate_EveryKnownPlaceholderAccepted(t *testing.T) {
	f := newTransitionActionFixture()
	var b strings.Builder
	for _, p := range model.TransitionActionPlaceholders {
		b.WriteString("{{" + p + "}} ")
	}
	f.create(t, startInput(b.String()))
}

func TestTransitionActionCreate_BlankEndPromptStoredAsNil(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionEndSession, Prompt: strPtr("   ")})
	if a.Prompt != nil {
		t.Errorf("prompt = %q, want nil", *a.Prompt)
	}
}

func TestTransitionActionCreate_ProjectWorkflowRejected(t *testing.T) {
	f := newTransitionActionFixture()
	projectWF := uuid.New()
	tr := f.repo.addTransition(projectWF, ptr(uuid.New()), "open", "done")

	_, err := f.svc.Create(context.Background(), f.admin, projectWF, tr, startInput("x"))
	wantKey(t, err, model.ErrValidation, "transition_action_project_workflow")
}

func TestTransitionActionCreate_TransitionOfAnotherWorkflow(t *testing.T) {
	f := newTransitionActionFixture()
	_, err := f.svc.Create(context.Background(), f.admin, uuid.New(), f.transitionID, startInput("x"))
	wantKey(t, err, model.ErrNotFound, "transition_not_found")
}

func TestTransitionAction_NonAdminRejected(t *testing.T) {
	f := newTransitionActionFixture()
	existing := f.create(t, startInput("x"))
	ctx := context.Background()

	for _, info := range []*model.AuthInfo{nil, {UserID: uuid.New(), GlobalRole: model.RoleUser}} {
		calls := map[string]error{}
		_, calls["list"] = f.svc.List(ctx, info, f.workflowID, f.transitionID)
		_, calls["create"] = f.svc.Create(ctx, info, f.workflowID, f.transitionID, startInput("x"))
		_, calls["update"] = f.svc.Update(ctx, info, f.workflowID, f.transitionID, existing.ID, UpdateTransitionActionInput{Enabled: ptr(false)})
		calls["delete"] = f.svc.Delete(ctx, info, f.workflowID, f.transitionID, existing.ID)
		_, calls["reorder"] = f.svc.Reorder(ctx, info, f.workflowID, f.transitionID, []uuid.UUID{existing.ID})
		for op, err := range calls {
			if !errors.Is(err, model.ErrForbidden) {
				t.Errorf("%s as %v: got %v, want forbidden", op, info, err)
			}
		}
	}
	if len(f.repo.actions) != 1 || !f.repo.actions[existing.ID].Enabled {
		t.Error("a rejected call changed the stored actions")
	}
}

func TestTransitionActionList_OrderedByPosition(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, startInput("a"))
	b := f.create(t, startInput("b"))
	// Another transition's action stays out of the list.
	other := f.repo.addTransition(f.workflowID, nil, "in_progress", "done")
	if _, err := f.svc.Create(context.Background(), f.admin, f.workflowID, other, startInput("c")); err != nil {
		t.Fatal(err)
	}

	got, err := f.svc.List(context.Background(), f.admin, f.workflowID, f.transitionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != a.ID || got[1].ID != b.ID {
		t.Fatalf("got %v, want [a b]", ids(got))
	}
}

func TestTransitionActionList_ProjectWorkflowRejected(t *testing.T) {
	f := newTransitionActionFixture()
	projectWF := uuid.New()
	tr := f.repo.addTransition(projectWF, ptr(uuid.New()), "open", "done")
	_, err := f.svc.List(context.Background(), f.admin, projectWF, tr)
	wantKey(t, err, model.ErrValidation, "transition_action_project_workflow")
}

func TestTransitionActionUpdate_MergesFields(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{
		ActionType:    model.TransitionActionStartSession,
		Prompt:        strPtr("start {{title}}"),
		ContextFields: []string{"title"},
	})

	got, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
		ActionType:    ptr(model.TransitionActionEndSession),
		SessionPolicy: ptr(model.SessionPolicyEnd),
		Prompt:        strPtr(""),
		ContextFields: []string{},
		Enabled:       ptr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ActionType != model.TransitionActionEndSession || got.SessionPolicy != model.SessionPolicyEnd {
		t.Errorf("type/policy = %s/%s", got.ActionType, got.SessionPolicy)
	}
	if got.Prompt != nil {
		t.Errorf("prompt = %q, want cleared", *got.Prompt)
	}
	if len(got.ContextFields) != 0 || got.ContextFields == nil {
		t.Errorf("context_fields = %v, want empty", got.ContextFields)
	}
	if got.Enabled || !got.PostOutputAsComment {
		t.Errorf("enabled=%v post=%v, want false/true", got.Enabled, got.PostOutputAsComment)
	}
	if got.Position != a.Position || got.CreatedBy == nil || *got.CreatedBy != *a.CreatedBy {
		t.Error("update changed position or created_by")
	}
	if stored := f.repo.actions[a.ID]; stored.Enabled {
		t.Error("update was not stored")
	}
}

func TestTransitionActionUpdate_OmittedFieldsKept(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{
		ActionType:    model.TransitionActionStartSession,
		Prompt:        strPtr("start"),
		ContextFields: []string{"labels"},
	})
	got, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
		PostOutputAsComment: ptr(false),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Prompt == nil || *got.Prompt != "start" || len(got.ContextFields) != 1 || got.PostOutputAsComment {
		t.Errorf("got prompt=%v fields=%v post=%v", got.Prompt, got.ContextFields, got.PostOutputAsComment)
	}
}

func TestTransitionActionUpdate_ValidatesMergedResult(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, startInput("start"))

	// Clearing a start_session's prompt leaves an action that cannot run.
	_, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Prompt: strPtr("")})
	wantKey(t, err, model.ErrValidation, "transition_action_prompt_required")

	// Switching the type without a policy that suits it is refused, not guessed.
	_, err = f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{ActionType: ptr(model.TransitionActionEndSession)})
	wantKey(t, err, model.ErrValidation, "transition_action_policy_mismatch")

	if stored := f.repo.actions[a.ID]; stored.Prompt == nil || stored.ActionType != model.TransitionActionStartSession {
		t.Error("a refused update changed the stored action")
	}
}

func TestTransitionActionUpdate_ActionOfAnotherTransition(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, startInput("x"))
	other := f.repo.addTransition(f.workflowID, nil, "in_progress", "done")

	_, err := f.svc.Update(context.Background(), f.admin, f.workflowID, other, a.ID, UpdateTransitionActionInput{Enabled: ptr(false)})
	wantKey(t, err, model.ErrNotFound, "transition_action_not_found")
}

func TestTransitionActionDelete(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, startInput("x"))

	if err := f.svc.Delete(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.repo.actions) != 0 {
		t.Error("action not deleted")
	}
	err := f.svc.Delete(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID)
	wantKey(t, err, model.ErrNotFound, "transition_action_not_found")
}

func TestTransitionActionReorder(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, startInput("a"))
	b := f.create(t, startInput("b"))
	c := f.create(t, startInput("c"))

	got, err := f.svc.Reorder(context.Background(), f.admin, f.workflowID, f.transitionID, []uuid.UUID{c.ID, a.ID, b.ID})
	if err != nil {
		t.Fatal(err)
	}
	want := []uuid.UUID{c.ID, a.ID, b.ID}
	for i := range want {
		if got[i].ID != want[i] || got[i].Position != i {
			t.Fatalf("got %v, want c a b at positions 0..2", ids(got))
		}
	}
}

func TestTransitionActionReorder_RequiresExactSet(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, startInput("a"))
	b := f.create(t, startInput("b"))

	for name, order := range map[string][]uuid.UUID{
		"missing one": {a.ID},
		"duplicate":   {a.ID, a.ID},
		"foreign id":  {a.ID, uuid.New()},
		"extra id":    {a.ID, b.ID, uuid.New()},
		"empty":       {},
	} {
		_, err := f.svc.Reorder(context.Background(), f.admin, f.workflowID, f.transitionID, order)
		if got, _ := model.ErrorKey(err); got != "transition_action_reorder_mismatch" || !errors.Is(err, model.ErrValidation) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if f.repo.actions[a.ID].Position != 0 || f.repo.actions[b.ID].Position != 1 {
		t.Error("a refused reorder changed positions")
	}
}

func TestTransitionActionActionsFor_EnabledInPositionOrder(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, startInput("a"))
	disabled := startInput("off")
	disabled.Enabled = ptr(false)
	f.create(t, disabled)
	c := f.create(t, startInput("c"))
	if _, err := f.svc.Reorder(context.Background(), f.admin, f.workflowID, f.transitionID, []uuid.UUID{c.ID, a.ID, f.idAt(t, 1)}); err != nil {
		t.Fatal(err)
	}

	got, err := f.svc.ActionsFor(context.Background(), f.workflowID, "open", "in_progress")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != c.ID || got[1].ID != a.ID {
		t.Fatalf("got %v, want [c a]", ids(got))
	}

	none, err := f.svc.ActionsFor(context.Background(), f.workflowID, "open", "done")
	if err != nil || len(none) != 0 {
		t.Fatalf("unconfigured transition: got %v, %v", none, err)
	}
}

// idAt returns the ID of the fixture transition's action at a position.
func (f transitionActionFixture) idAt(t *testing.T, pos int) uuid.UUID {
	t.Helper()
	for _, a := range f.repo.actions {
		if a.TransitionID == f.transitionID && a.Position == pos {
			return a.ID
		}
	}
	t.Fatalf("no action at position %d", pos)
	return uuid.Nil
}

func ids(actions []model.TransitionAction) []uuid.UUID {
	out := make([]uuid.UUID, len(actions))
	for i, a := range actions {
		out[i] = a.ID
	}
	return out
}

// reorderRacesDelete fails Reorder as the repository does when an action is
// deleted between the service's set check and the update.
type reorderRacesDelete struct{ *mockTransitionActionRepo }

func (reorderRacesDelete) Reorder(context.Context, uuid.UUID, []uuid.UUID) error {
	return model.ErrNotFound
}

func TestTransitionActionReorder_ConcurrentDeleteIsAMismatch(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, startInput("a"))
	svc := NewTransitionActionService(reorderRacesDelete{f.repo})

	_, err := svc.Reorder(context.Background(), f.admin, f.workflowID, f.transitionID, []uuid.UUID{a.ID})
	wantKey(t, err, model.ErrValidation, "transition_action_reorder_mismatch")
}

func TestTransitionActionCreate_OmittedFlagYieldsToAnotherPostingAction(t *testing.T) {
	f := newTransitionActionFixture()
	first := f.create(t, startInput("one"))
	if !first.PostOutputAsComment {
		t.Fatal("the first action should post by default")
	}
	second := f.create(t, startInput("two"))
	if second.PostOutputAsComment {
		t.Error("a second action defaulted to posting while the first posts")
	}
}

func TestTransitionActionCreate_OmittedFlagPostsWhenNoneDoes(t *testing.T) {
	f := newTransitionActionFixture()
	in := startInput("one")
	in.PostOutputAsComment = ptr(false)
	f.create(t, in)

	if second := f.create(t, startInput("two")); !second.PostOutputAsComment {
		t.Error("an action defaulted to not posting although none posts")
	}
}

func TestTransitionActionCreate_ExplicitTrueRejectedWhenTaken(t *testing.T) {
	f := newTransitionActionFixture()
	f.create(t, startInput("one"))

	in := startInput("two")
	in.PostOutputAsComment = ptr(true)
	_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID, in)
	wantKey(t, err, model.ErrValidation, "transition_action_post_output_taken")
	if n := len(f.repo.actions); n != 1 {
		t.Errorf("%d actions stored, want the rejected one not stored", n)
	}
}

func TestTransitionActionCreate_PostingActionOnAnotherTransitionDoesNotCount(t *testing.T) {
	f := newTransitionActionFixture()
	f.create(t, startInput("one"))
	other := f.repo.addTransition(f.workflowID, nil, "open", "done")

	in := startInput("two")
	in.PostOutputAsComment = ptr(true)
	a, err := f.svc.Create(context.Background(), f.admin, f.workflowID, other, in)
	if err != nil || !a.PostOutputAsComment {
		t.Fatalf("got %v, %v; want a posting action on the other transition", a, err)
	}
}

func TestTransitionActionUpdate_SettingTrueRejectedWhenTaken(t *testing.T) {
	f := newTransitionActionFixture()
	f.create(t, startInput("one"))
	in := startInput("two")
	in.PostOutputAsComment = ptr(false)
	second := f.create(t, in)

	_, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, second.ID,
		UpdateTransitionActionInput{PostOutputAsComment: ptr(true)})
	wantKey(t, err, model.ErrValidation, "transition_action_post_output_taken")
	if f.repo.actions[second.ID].PostOutputAsComment {
		t.Error("the rejected update was stored")
	}
}

func TestTransitionActionUpdate_PostingActionMayChangeItself(t *testing.T) {
	f := newTransitionActionFixture()
	first := f.create(t, startInput("one"))
	in := startInput("two")
	in.PostOutputAsComment = ptr(false)
	f.create(t, in)

	got, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, first.ID,
		UpdateTransitionActionInput{Prompt: strPtr("edited"), PostOutputAsComment: ptr(true), Enabled: ptr(false)})
	if err != nil {
		t.Fatalf("updating the posting action itself: %v", err)
	}
	if !got.PostOutputAsComment || got.Prompt == nil || *got.Prompt != "edited" {
		t.Errorf("got post=%v prompt=%v", got.PostOutputAsComment, got.Prompt)
	}
}

func TestTransitionActionUpdate_LegacyDoublePostingActionCanStillBeEdited(t *testing.T) {
	f := newTransitionActionFixture()
	first := f.create(t, startInput("one"))
	// Rows from before the rule: two actions post. Seed the second directly.
	legacy := *first
	legacy.ID = uuid.New()
	legacy.Position = 1
	f.repo.actions[legacy.ID] = &legacy

	// Editing without touching the flag must not be blocked by the old state.
	if _, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, legacy.ID,
		UpdateTransitionActionInput{Prompt: strPtr("edited")}); err != nil {
		t.Fatalf("editing a legacy action without the flag: %v", err)
	}
}

func TestTransitionActionPostOutputTaken_DisabledActionStillCounts(t *testing.T) {
	f := newTransitionActionFixture()
	in := startInput("one")
	in.Enabled = ptr(false)
	f.create(t, in)

	in2 := startInput("two")
	in2.PostOutputAsComment = ptr(true)
	_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID, in2)
	wantKey(t, err, model.ErrValidation, "transition_action_post_output_taken")
}

func TestTransitionActionService_Options(t *testing.T) {
	f := newTransitionActionFixture()
	opts, err := f.svc.Options(context.Background(), f.admin)
	if err != nil {
		t.Fatalf("Options: %v", err)
	}

	wantOrder := []string{model.TransitionActionStartSession, model.TransitionActionPromptSession, model.TransitionActionEndSession, model.TransitionActionRunAgent}
	if len(opts.ActionTypes) != len(wantOrder) {
		t.Fatalf("got %d action types, want %d", len(opts.ActionTypes), len(wantOrder))
	}
	for i, rule := range opts.ActionTypes {
		if rule.Type != wantOrder[i] {
			t.Errorf("action type %d = %q, want %q", i, rule.Type, wantOrder[i])
		}
		if !slices.Equal(rule.SessionPolicies, allowedSessionPolicies[rule.Type]) {
			t.Errorf("%s session policies = %v, want %v", rule.Type, rule.SessionPolicies, allowedSessionPolicies[rule.Type])
		}
		wantRequired := rule.Type == model.TransitionActionStartSession || rule.Type == model.TransitionActionPromptSession
		if rule.PromptRequired != wantRequired {
			t.Errorf("%s prompt_required = %v, want %v", rule.Type, rule.PromptRequired, wantRequired)
		}
		if rule.SkillRequired {
			t.Errorf("%s skill_required = true, want always false", rule.Type)
		}
		wantAgent := rule.Type == model.TransitionActionRunAgent
		if rule.AgentRequired != wantAgent {
			t.Errorf("%s agent_required = %v, want %v", rule.Type, rule.AgentRequired, wantAgent)
		}
		if wantOptional := rule.Type == model.TransitionActionStartSession; rule.AgentOptional != wantOptional {
			t.Errorf("%s agent_optional = %v, want %v", rule.Type, rule.AgentOptional, wantOptional)
		}
	}
	last := opts.ActionTypes[len(opts.ActionTypes)-1]
	if !slices.Equal(last.SessionPolicies, []string{model.SessionPolicyItemChat}) {
		t.Errorf("run_agent session policies = %v, want [item_chat]", last.SessionPolicies)
	}
	if !slices.Equal(opts.ContextFields, model.TransitionActionContextFields) {
		t.Errorf("context fields = %v", opts.ContextFields)
	}
	if !slices.Equal(opts.Placeholders, model.TransitionActionPlaceholders) {
		t.Errorf("placeholders = %v", opts.Placeholders)
	}
	if opts.PromptMaxLength != 20000 {
		t.Errorf("prompt max length = %d, want 20000", opts.PromptMaxLength)
	}

	// The result is a copy: changing it must not change the package's lists.
	wantFields := slices.Clone(model.TransitionActionContextFields)
	wantPlaceholders := slices.Clone(model.TransitionActionPlaceholders)
	wantPolicies := slices.Clone(allowedSessionPolicies[model.TransitionActionStartSession])
	opts.ContextFields[0] = "mutated"
	opts.Placeholders[0] = "mutated"
	opts.ActionTypes[0].SessionPolicies[0] = "mutated"
	if !slices.Equal(model.TransitionActionContextFields, wantFields) {
		t.Error("mutating the result changed model.TransitionActionContextFields")
	}
	if !slices.Equal(model.TransitionActionPlaceholders, wantPlaceholders) {
		t.Error("mutating the result changed model.TransitionActionPlaceholders")
	}
	if !slices.Equal(allowedSessionPolicies[model.TransitionActionStartSession], wantPolicies) {
		t.Error("mutating the result changed allowedSessionPolicies")
	}
}

func TestTransitionActionTypeOrder_CoversEveryType(t *testing.T) {
	got := slices.Clone(transitionActionTypeOrder)
	slices.Sort(got)
	want := make([]string, 0, len(allowedSessionPolicies))
	for typ := range allowedSessionPolicies {
		want = append(want, typ)
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("transitionActionTypeOrder = %v, want the keys of allowedSessionPolicies %v", got, want)
	}
}

func TestTransitionActionService_OptionsNonAdmin(t *testing.T) {
	f := newTransitionActionFixture()
	for _, info := range []*model.AuthInfo{nil, {UserID: uuid.New(), GlobalRole: model.RoleUser}} {
		opts, err := f.svc.Options(context.Background(), info)
		if !errors.Is(err, model.ErrForbidden) {
			t.Errorf("Options as %v: got %v, want forbidden", info, err)
		}
		if opts != nil {
			t.Errorf("Options as %v returned %v with the error", info, opts)
		}
	}
}

func TestTransitionAction_HomeRepoSwitch(t *testing.T) {
	ctx := context.Background()
	f := newTransitionActionFixture()

	on := startInput("start")
	on.AllowHomeRepo = ptr(true)
	a := f.create(t, on)
	if !a.AllowHomeRepo || !f.repo.actions[a.ID].AllowHomeRepo {
		t.Fatalf("start_session created with the switch on: %+v", a)
	}
	if off := f.create(t, startInput("start")); off.AllowHomeRepo {
		t.Error("the switch defaults to off")
	}

	prompt := "prompt"
	_, err := f.svc.Create(ctx, f.admin, f.workflowID, f.transitionID, CreateTransitionActionInput{
		ActionType: model.TransitionActionPromptSession, Prompt: &prompt, AllowHomeRepo: ptr(true)})
	wantKey(t, err, model.ErrValidation, "transition_action_home_repo_type")

	// Changing the type while the switch stays on is refused...
	_, err = f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
		ActionType: ptr(model.TransitionActionPromptSession), SessionPolicy: ptr(model.SessionPolicyReuse)})
	wantKey(t, err, model.ErrValidation, "transition_action_home_repo_type")
	if stored := f.repo.actions[a.ID]; stored.ActionType != model.TransitionActionStartSession {
		t.Error("a refused update changed the stored action")
	}

	// ...and accepted when the same patch turns the switch off.
	got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
		ActionType: ptr(model.TransitionActionPromptSession), SessionPolicy: ptr(model.SessionPolicyReuse), AllowHomeRepo: ptr(false)})
	if err != nil {
		t.Fatal(err)
	}
	if got.ActionType != model.TransitionActionPromptSession || got.AllowHomeRepo {
		t.Errorf("got %+v", got)
	}

	// An update that omits the switch keeps it.
	kept := f.create(t, on)
	got, err = f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, kept.ID, UpdateTransitionActionInput{Enabled: ptr(false)})
	if err != nil || !got.AllowHomeRepo {
		t.Fatalf("omitted switch: %+v, %v", got, err)
	}
}

func TestTransitionAction_ContinueBranchSwitch(t *testing.T) {
	ctx := context.Background()
	f := newTransitionActionFixture()

	on := startInput("start")
	on.ContinueBranch = ptr(true)
	a := f.create(t, on)
	if !a.ContinueBranch || !f.repo.actions[a.ID].ContinueBranch {
		t.Fatalf("start_session created with the switch on: %+v", a)
	}
	if off := f.create(t, startInput("start")); off.ContinueBranch {
		t.Error("the switch defaults to off")
	}

	prompt := "prompt"
	_, err := f.svc.Create(ctx, f.admin, f.workflowID, f.transitionID, CreateTransitionActionInput{
		ActionType: model.TransitionActionPromptSession, Prompt: &prompt, ContinueBranch: ptr(true)})
	wantKey(t, err, model.ErrValidation, "transition_action_continue_branch_type")

	// Changing the type while the switch stays on is refused...
	_, err = f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
		ActionType: ptr(model.TransitionActionPromptSession), SessionPolicy: ptr(model.SessionPolicyReuse)})
	wantKey(t, err, model.ErrValidation, "transition_action_continue_branch_type")
	if stored := f.repo.actions[a.ID]; stored.ActionType != model.TransitionActionStartSession {
		t.Error("a refused update changed the stored action")
	}

	// ...and accepted when the same patch turns the switch off.
	got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
		ActionType: ptr(model.TransitionActionPromptSession), SessionPolicy: ptr(model.SessionPolicyReuse), ContinueBranch: ptr(false)})
	if err != nil {
		t.Fatal(err)
	}
	if got.ActionType != model.TransitionActionPromptSession || got.ContinueBranch {
		t.Errorf("got %+v", got)
	}

	// An update that omits the switch keeps it.
	kept := f.create(t, on)
	got, err = f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, kept.ID, UpdateTransitionActionInput{Enabled: ptr(false)})
	if err != nil || !got.ContinueBranch {
		t.Fatalf("omitted switch: %+v, %v", got, err)
	}
}

func TestTransitionAction_StartSessionSkill(t *testing.T) {
	ctx := context.Background()
	f := newTransitionActionFixture()

	a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew,
		Prompt: strPtr("Moved."), SkillName: strPtr("implement")})
	if a.SkillName == nil || *a.SkillName != "implement" {
		t.Fatalf("skill = %v, want implement", a.SkillName)
	}
	if stored := f.repo.actions[a.ID]; stored.SkillName == nil || *stored.SkillName != "implement" {
		t.Errorf("stored skill = %v, want implement", stored.SkillName)
	}

	_, err := f.svc.Create(ctx, f.admin, f.workflowID, f.transitionID, CreateTransitionActionInput{
		ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), SkillName: strPtr("Implement")})
	wantKey(t, err, model.ErrValidation, "transition_action_skill_invalid")

	_, err = f.svc.Create(ctx, f.admin, f.workflowID, f.transitionID, CreateTransitionActionInput{
		ActionType: model.TransitionActionStartSession, SkillName: strPtr("implement")})
	wantKey(t, err, model.ErrValidation, "transition_action_prompt_required")

	_, err = f.svc.Create(ctx, f.admin, f.workflowID, f.transitionID, CreateTransitionActionInput{
		ActionType: model.TransitionActionPromptSession, SessionPolicy: model.SessionPolicyReuse, Prompt: strPtr("x"), SkillName: strPtr("implement")})
	wantKey(t, err, model.ErrValidation, "transition_action_skill_unsupported")
	_, params := model.ErrorKey(err)
	if params["type"] != model.TransitionActionPromptSession {
		t.Errorf("params = %v, want type=prompt_session", params)
	}
}

// Turning a start_session action with a skill into a prompt_session is
// refused while the skill stays, and accepted when the same patch clears it
// (SkillName ""), as the web form sends it.
func TestTransitionAction_TypeChangeClearsTheSkill(t *testing.T) {
	ctx := context.Background()
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, SessionPolicy: model.SessionPolicyNew,
		Prompt: strPtr("Moved."), SkillName: strPtr("implement")})

	_, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
		ActionType: ptr(model.TransitionActionPromptSession), SessionPolicy: ptr(model.SessionPolicyReuse)})
	wantKey(t, err, model.ErrValidation, "transition_action_skill_unsupported")
	if stored := f.repo.actions[a.ID]; stored.ActionType != model.TransitionActionStartSession || stored.SkillName == nil {
		t.Errorf("a refused update changed the stored action: %+v", stored)
	}

	got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{
		ActionType: ptr(model.TransitionActionPromptSession), SessionPolicy: ptr(model.SessionPolicyReuse), SkillName: ptr("")})
	if err != nil {
		t.Fatalf("update clearing the skill: %v", err)
	}
	if got.ActionType != model.TransitionActionPromptSession || got.SkillName != nil {
		t.Errorf("got type %q, skill %v; want prompt_session and no skill", got.ActionType, got.SkillName)
	}
	if stored := f.repo.actions[a.ID]; stored.SkillName != nil {
		t.Errorf("stored skill = %v, want nil", stored.SkillName)
	}
}

func TestTransitionActionService_OptionsListsAgentsThatMayRun(t *testing.T) {
	f := newTransitionActionFixture()
	opts, err := f.svc.Options(context.Background(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.TransitionActionAgentOption{
		{Key: "assistant", Name: "Assistant", UnattendedRule: "standard"},
		{Key: "reader-bot", Name: "Reader Bot", UnattendedRule: "read_only"},
	}
	if !slices.Equal(opts.Agents, want) {
		t.Errorf("agents = %+v, want %+v (the off agent left out)", opts.Agents, want)
	}

	none := NewTransitionActionService(f.repo)
	opts, err = none.Options(context.Background(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Agents == nil || len(opts.Agents) != 0 {
		t.Errorf("agents with none set = %#v, want an empty list", opts.Agents)
	}
	if opts.SessionAgents == nil || len(opts.SessionAgents) != 0 {
		t.Errorf("session agents with none set = %#v, want an empty list", opts.SessionAgents)
	}

	broken := NewTransitionActionService(f.repo)
	broken.SetAgents(&fakeActionAgents{err: errors.New("db down")})
	if _, err := broken.Options(context.Background(), f.admin); err == nil {
		t.Error("Options hid a failure to list the agents")
	}
}

// The options list the session agents, which a start_session may name, apart
// from the chat agents a run_agent may.
func TestTransitionActionService_OptionsListsSessionAgents(t *testing.T) {
	f := newTransitionActionFixture()
	opts, err := f.svc.Options(context.Background(), f.admin)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.TransitionActionSessionAgent{{Key: "implementer", Name: "Implementer"}}
	if !slices.Equal(opts.SessionAgents, want) {
		t.Errorf("session agents = %+v, want %+v", opts.SessionAgents, want)
	}
}

// A start_session action's agent is stored with its row id, kept by a partial
// update, and cleared by a blank one or a type change; the unattended rule is
// run_agent's alone, so an "off" session agent is allowed.
func TestTransitionAction_StartSessionAgent(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), Agent: strPtr("implementer")})
	implementer, _ := f.svc.agents.ResolveByKey(context.Background(), "implementer")
	if a.AgentID == nil || *a.AgentID != implementer.ID || a.Agent == nil || *a.Agent != "implementer" {
		t.Fatalf("agent = %v / %v, want implementer with its row id", a.Agent, a.AgentID)
	}

	kept, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Prompt: strPtr("y")})
	if err != nil || kept.AgentID == nil || *kept.AgentID != implementer.ID {
		t.Fatalf("after a partial update: %+v, %v; want the agent kept", kept, err)
	}

	cleared, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Agent: strPtr("")})
	if err != nil || cleared.Agent != nil || cleared.AgentID != nil {
		t.Fatalf("after a blank agent: %+v, %v; want none", cleared, err)
	}

	again, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Agent: strPtr("implementer")})
	if err != nil || again.AgentID == nil {
		t.Fatalf("naming the agent again: %+v, %v", again, err)
	}
	moved, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID,
		UpdateTransitionActionInput{ActionType: strPtr(model.TransitionActionPromptSession), SessionPolicy: strPtr(model.SessionPolicyReuse)})
	if err != nil || moved.Agent != nil || moved.AgentID != nil {
		t.Fatalf("after a type change: %+v, %v; want the agent cleared", moved, err)
	}

	// Changing to run_agent drops the session agent, so the action then needs a chat one.
	b := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), Agent: strPtr("implementer")})
	_, err = f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, b.ID,
		UpdateTransitionActionInput{ActionType: strPtr(model.TransitionActionRunAgent), SessionPolicy: strPtr(model.SessionPolicyItemChat)})
	wantKey(t, err, model.ErrValidation, "transition_action_agent_required")
}

// A start_session agent that was deleted after the save is unknown when the
// action is saved again with it kept.
func TestTransitionAction_StartSessionAgentDeletedIsUnknown(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), Agent: strPtr("implementer")})
	now := time.Now()
	agents := f.svc.agents.(*fakeActionAgents)
	for i := range agents.agents {
		if agents.agents[i].Key == "implementer" {
			agents.agents[i].DeletedAt = &now
		}
	}
	_, err := f.svc.Update(context.Background(), f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Prompt: strPtr("y")})
	wantKey(t, err, model.ErrValidation, "transition_action_agent_unknown")
}

// With no agent service set, a start_session with no agent still saves.
func TestTransitionActionCreate_StartSessionNoAgentServiceSet(t *testing.T) {
	f := newTransitionActionFixture()
	f.svc = NewTransitionActionService(f.repo)
	a, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID,
		CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x")})
	if err != nil || a.Agent != nil {
		t.Fatalf("Create: %+v, %v", a, err)
	}
	_, err = f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID,
		CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), Agent: strPtr("implementer")})
	wantKey(t, err, model.ErrValidation, "transition_action_agent_unknown")
}

// With no agent service set, a run_agent save has no agent to find.
func TestTransitionActionCreate_NoAgentServiceSet(t *testing.T) {
	f := newTransitionActionFixture()
	f.svc = NewTransitionActionService(f.repo)
	_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID,
		CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
	wantKey(t, err, model.ErrValidation, "transition_action_agent_unknown")
}

func TestTransitionActionCreate_RunAgentStoresTheAgent(t *testing.T) {
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("reader-bot"), Prompt: strPtr("Look at {{title}}")})
	reader, _ := f.svc.agents.ResolveByKey(context.Background(), "reader-bot")
	if a.AgentID == nil || *a.AgentID != reader.ID || a.Agent == nil || *a.Agent != "reader-bot" {
		t.Errorf("agent = %v / %v, want reader-bot with its row id", a.Agent, a.AgentID)
	}
	if a.SkillName != nil || a.Prompt == nil || a.SessionPolicy != model.SessionPolicyItemChat || a.PostOutputAsComment {
		t.Errorf("action = %+v", a)
	}
}

func TestTransitionActionCreate_AgentErrorParams(t *testing.T) {
	f := newTransitionActionFixture()
	for agent, key := range map[string]string{"nobody": "transition_action_agent_unknown", "parked": "transition_action_agent_not_unattended"} {
		_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID,
			CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr(agent), SkillName: strPtr("triage")})
		wantKey(t, err, model.ErrValidation, key)
		if _, params := model.ErrorKey(err); params["agent"] != agent {
			t.Errorf("%s params = %v, want agent=%s", key, params, agent)
		}
	}
	_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID,
		CreateTransitionActionInput{ActionType: model.TransitionActionPromptSession, Prompt: strPtr("x"), Agent: strPtr("assistant")})
	if _, params := model.ErrorKey(err); params["type"] != model.TransitionActionPromptSession {
		t.Errorf("agent_unsupported params = %v, want type=prompt_session", params)
	}
	_, err = f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID,
		CreateTransitionActionInput{ActionType: model.TransitionActionStartSession, Prompt: strPtr("x"), Agent: strPtr("assistant")})
	wantKey(t, err, model.ErrValidation, "transition_action_agent_place")
	want := map[string]string{"agent": "assistant", "type": model.TransitionActionStartSession, "place": "session"}
	if _, params := model.ErrorKey(err); !maps.Equal(params, want) {
		t.Errorf("agent_place params = %v, want %v", params, want)
	}
}

// An agent whose tool set code lacks exists, so the action's author gets the
// tool-set key, not the unknown-agent one. Any other failure to resolve is not
// a validation error.
func TestTransitionActionCreate_ResolveErrors(t *testing.T) {
	f := newTransitionActionFixture()
	in := CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("assistant"), SkillName: strPtr("triage")}

	f.svc.SetAgents(&fakeActionAgents{err: errAssistantToolSetUnknown})
	_, err := f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID, in)
	wantKey(t, err, model.ErrConflict, "assistant_toolset_unknown")

	f.svc.SetAgents(&fakeActionAgents{err: errors.New("db down")})
	_, err = f.svc.Create(context.Background(), f.admin, f.workflowID, f.transitionID, in)
	if err == nil || errors.Is(err, model.ErrValidation) {
		t.Errorf("err = %v, want a plain wrapped failure", err)
	}
}

func TestTransitionActionCreate_DeprecatedType(t *testing.T) {
	ctx := context.Background()
	f := newTransitionActionFixture()
	a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionRunAssistantSkill, SkillName: strPtr("triage")})
	if a.ActionType != model.TransitionActionRunAgent || a.Agent == nil || *a.Agent != "assistant" || a.AgentID == nil {
		t.Errorf("stored %s naming %v (%v), want run_agent naming the Assistant", a.ActionType, a.Agent, a.AgentID)
	}
	if len(f.repo.actions) != 1 || f.repo.actions[a.ID].ActionType != model.TransitionActionRunAgent {
		t.Error("the repository holds the old type")
	}

	_, err := f.svc.Create(ctx, f.admin, f.workflowID, f.transitionID,
		CreateTransitionActionInput{ActionType: model.TransitionActionRunAssistantSkill, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
	wantKey(t, err, model.ErrValidation, "transition_action_type_deprecated_conflict")
	if len(f.repo.actions) != 1 {
		t.Error("a refused alias save was stored")
	}
}

func TestTransitionActionUpdate_DeprecatedType(t *testing.T) {
	ctx := context.Background()
	alias := ptr(model.TransitionActionRunAssistantSkill)

	t.Run("on an action naming the Assistant keeps it", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
		got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{ActionType: alias})
		if err != nil {
			t.Fatal(err)
		}
		if got.ActionType != model.TransitionActionRunAgent || *got.Agent != "assistant" || *got.SkillName != "triage" {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("never re-points another agent's action", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("reader-bot"), SkillName: strPtr("triage")})
		_, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{ActionType: alias})
		wantKey(t, err, model.ErrValidation, "transition_action_type_deprecated_conflict")
		if got := f.repo.actions[a.ID]; *got.Agent != "reader-bot" {
			t.Errorf("stored agent = %s, want reader-bot", *got.Agent)
		}
	})

	t.Run("with an agent is refused", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("assistant"), SkillName: strPtr("triage")})
		_, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{ActionType: alias, Agent: strPtr("assistant")})
		wantKey(t, err, model.ErrValidation, "transition_action_type_deprecated_conflict")
	})
}

func TestTransitionActionUpdate_RunAgentMerge(t *testing.T) {
	ctx := context.Background()
	newAction := func(f transitionActionFixture) *model.TransitionAction {
		return f.create(t, CreateTransitionActionInput{ActionType: model.TransitionActionRunAgent, Agent: strPtr("reader-bot"), SkillName: strPtr("triage")})
	}

	t.Run("a prompt alone keeps the agent and the skill", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := newAction(f)
		got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Prompt: strPtr("x")})
		if err != nil {
			t.Fatal(err)
		}
		if *got.Agent != "reader-bot" || *got.SkillName != "triage" || *got.AgentID != *a.AgentID {
			t.Errorf("got agent %v skill %v id %v", *got.Agent, *got.SkillName, *got.AgentID)
		}
	})

	t.Run("a new agent is resolved again", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := newAction(f)
		got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Agent: strPtr("assistant")})
		if err != nil {
			t.Fatal(err)
		}
		assistantAgent, _ := f.svc.agents.ResolveByKey(ctx, "assistant")
		if *got.Agent != "assistant" || *got.AgentID != assistantAgent.ID {
			t.Errorf("got %s / %s, want the Assistant's id", *got.Agent, got.AgentID)
		}
		_, err = f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Agent: strPtr("parked")})
		wantKey(t, err, model.ErrValidation, "transition_action_agent_not_unattended")
	})

	t.Run("a kept agent is found by its row id, not its key", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := newAction(f)
		fake := f.svc.agents.(*fakeActionAgents)
		now := time.Now()
		fake.agents[1].DeletedAt = &now
		replacement := fake.agents[1]
		replacement.ID, replacement.DeletedAt = uuid.New(), nil
		fake.agents = append(fake.agents, replacement)

		_, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{Enabled: ptr(false)})
		wantKey(t, err, model.ErrValidation, "transition_action_agent_unknown")
		if got := f.repo.actions[a.ID]; *got.AgentID != *a.AgentID || !got.Enabled {
			t.Error("a refused update changed the stored action")
		}
	})

	t.Run("a type change away clears the agent and the skill", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := newAction(f)
		got, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{ActionType: ptr(model.TransitionActionEndSession), SessionPolicy: ptr(model.SessionPolicyEnd)})
		if err != nil {
			t.Fatal(err)
		}
		if got.Agent != nil || got.AgentID != nil || got.SkillName != nil {
			t.Errorf("agent %v id %v skill %v, want all cleared", got.Agent, got.AgentID, got.SkillName)
		}
	})

	t.Run("a type change away that still sends an agent is refused", func(t *testing.T) {
		f := newTransitionActionFixture()
		a := newAction(f)
		_, err := f.svc.Update(ctx, f.admin, f.workflowID, f.transitionID, a.ID, UpdateTransitionActionInput{ActionType: ptr(model.TransitionActionEndSession), SessionPolicy: ptr(model.SessionPolicyEnd), Agent: strPtr("assistant")})
		wantKey(t, err, model.ErrValidation, "transition_action_agent_unsupported")
	})
}
