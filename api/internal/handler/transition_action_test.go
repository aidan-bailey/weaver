package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// mockTransitionActionRepo is an in-memory service.TransitionActionRepository.
// Setting err makes every call fail with it.
type mockTransitionActionRepo struct {
	scopes  map[uuid.UUID]model.TransitionScope
	actions map[uuid.UUID]*model.TransitionAction
	n       int
	err     error
}

func newMockTransitionActionRepo() *mockTransitionActionRepo {
	return &mockTransitionActionRepo{
		scopes:  map[uuid.UUID]model.TransitionScope{},
		actions: map[uuid.UUID]*model.TransitionAction{},
	}
}

func (m *mockTransitionActionRepo) GetTransitionScope(_ context.Context, workflowID, transitionID uuid.UUID) (*model.TransitionScope, error) {
	if m.err != nil {
		return nil, m.err
	}
	sc, ok := m.scopes[transitionID]
	if !ok || sc.Transition.WorkflowID != workflowID {
		return nil, model.ErrNotFound
	}
	return &sc, nil
}

func (m *mockTransitionActionRepo) ListByTransition(_ context.Context, transitionID uuid.UUID) ([]model.TransitionAction, error) {
	out := []model.TransitionAction{}
	for _, a := range m.actions {
		if a.TransitionID == transitionID {
			out = append(out, *a)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Position < out[j].Position })
	return out, nil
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
	a.Position = 0
	for _, o := range m.actions {
		if o.TransitionID == a.TransitionID && o.Position >= a.Position {
			a.Position = o.Position + 1
		}
	}
	m.n++
	a.CreatedAt = time.Unix(int64(m.n), 0).UTC()
	a.UpdatedAt = a.CreatedAt
	cp := *a
	m.actions[a.ID] = &cp
	return nil
}

func (m *mockTransitionActionRepo) Update(_ context.Context, a *model.TransitionAction) error {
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

func (m *mockTransitionActionRepo) Reorder(_ context.Context, _ uuid.UUID, ids []uuid.UUID) error {
	for i, id := range ids {
		m.actions[id].Position = i
	}
	return nil
}

func (m *mockTransitionActionRepo) ActionsFor(context.Context, uuid.UUID, string, string) ([]model.TransitionAction, error) {
	return nil, nil
}

// fakeActionAgents is the service.TransitionActionAgents of these tests: the
// built-in Assistant (standard), reader-bot (read_only), parked (off) and
// implementer, a session agent whose stored rule reads "standard" so that only
// its place keeps it out of a run_agent action. A deleted agent answers as the
// real service does, with assistant_agent_unknown, and the key oddToolsAgent
// answers as an agent whose tool set the assistant container lacks does, with
// assistant_toolset_unknown.
type fakeActionAgents struct {
	agents []service.ResolvedAgent
}

func newFakeActionAgents() *fakeActionAgents {
	mk := func(key, name, rule string, builtin bool) service.ResolvedAgent {
		return service.ResolvedAgent{AssistantAgent: model.AssistantAgent{ID: uuid.New(), Key: key, Name: name, Builtin: builtin,
			Place: assistant.PlaceChat}, Rule: rule}
	}
	implementer := mk("implementer", "Implementer", "standard", false)
	implementer.Place = assistant.PlaceSession
	return &fakeActionAgents{agents: []service.ResolvedAgent{
		mk("assistant", "Assistant", "standard", true),
		mk("reader-bot", "Reader Bot", "read_only", false),
		mk("parked", "Parked", "off", false),
		implementer,
	}}
}

func (f *fakeActionAgents) byKey(key string) *service.ResolvedAgent {
	for i := range f.agents {
		if f.agents[i].Key == key && f.agents[i].DeletedAt == nil {
			return &f.agents[i]
		}
	}
	return nil
}

func (f *fakeActionAgents) find(match func(service.ResolvedAgent) bool) (*service.ResolvedAgent, error) {
	for _, a := range f.agents {
		if a.DeletedAt == nil && match(a) {
			return &a, nil
		}
	}
	return nil, model.NewKeyedError(model.ErrNotFound, "assistant_agent_unknown", "no such assistant agent", nil)
}

// oddToolsAgent is the key of an agent whose tool set the assistant container
// does not know.
const oddToolsAgent = "odd-tools"

func (f *fakeActionAgents) ResolveByKey(_ context.Context, key string) (*service.ResolvedAgent, error) {
	if key == oddToolsAgent {
		return nil, model.NewKeyedError(model.ErrConflict, "assistant_toolset_unknown", "the assistant runner does not know this agent's tool set", nil)
	}
	return f.find(func(a service.ResolvedAgent) bool { return a.Key == key })
}

func (f *fakeActionAgents) ResolveByID(_ context.Context, id uuid.UUID) (*service.ResolvedAgent, error) {
	return f.find(func(a service.ResolvedAgent) bool { return a.ID == id })
}

func (f *fakeActionAgents) ListResolved(context.Context) ([]service.ResolvedAgent, error) {
	return f.agents, nil
}

type transitionActionEnv struct {
	repo         *mockTransitionActionRepo
	agents       *fakeActionAgents
	svc          *service.TransitionActionService
	router       chi.Router
	admin        *model.AuthInfo
	user         *model.AuthInfo
	workflowID   uuid.UUID
	transitionID uuid.UUID
}

// newTransitionActionEnv wires the handler the way api/cmd/server/main.go
// does: under /admin with RequireAdmin, mounted by the handler's own Routes.
func newTransitionActionEnv(t *testing.T) *transitionActionEnv {
	t.Helper()
	repo := newMockTransitionActionRepo()
	agents := newFakeActionAgents()
	svc := service.NewTransitionActionService(repo)
	svc.SetAgents(agents)
	h := NewTransitionActionHandler(svc)

	env := &transitionActionEnv{
		repo:         repo,
		agents:       agents,
		svc:          svc,
		admin:        &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin},
		user:         &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser},
		workflowID:   uuid.New(),
		transitionID: uuid.New(),
	}
	repo.scopes[env.transitionID] = model.TransitionScope{
		Transition: model.WorkflowTransition{ID: env.transitionID, WorkflowID: env.workflowID, FromStatus: "open", ToStatus: "in_progress"},
	}

	r := chi.NewRouter()
	r.Route("/api/v1/admin", func(r chi.Router) {
		r.Use(middleware.RequireAdmin)
		r.Route("/workflows/{workflowId}/transitions/{transitionId}/"+PathTransitionActions, h.Routes)
	})
	env.router = r
	return env
}

func (e *transitionActionEnv) base() string {
	return "/api/v1/admin/workflows/" + e.workflowID.String() + "/transitions/" + e.transitionID.String() + "/actions"
}

func (e *transitionActionEnv) do(t *testing.T, info *model.AuthInfo, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Buffer
	if body != "" {
		rdr = bytes.NewBufferString(body)
	} else {
		rdr = &bytes.Buffer{}
	}
	req := httptest.NewRequest(method, path, rdr)
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

// create posts an action as the admin and returns its decoded response.
func (e *transitionActionEnv) create(t *testing.T, body string) transitionActionResponse {
	t.Helper()
	w := e.do(t, e.admin, http.MethodPost, e.base(), body)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var resp struct{ Data transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Data
}

func TestTransitionActionHandler_Create(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(),
		`{"action_type":"start_session","prompt":"Start {{display_id}}","context_fields":["title","comments"]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	d := resp.Data
	checks := map[string]any{
		"transition_id":          e.transitionID.String(),
		"action_type":            "start_session",
		"prompt":                 "Start {{display_id}}",
		"session_policy":         "reuse_or_new",
		"post_output_as_comment": true,
		"enabled":                true,
		"position":               float64(0),
		"created_by":             e.admin.UserID.String(),
	}
	for k, want := range checks {
		if d[k] != want {
			t.Errorf("%s = %v, want %v", k, d[k], want)
		}
	}
	if fields, _ := d["context_fields"].([]any); len(fields) != 2 {
		t.Errorf("context_fields = %v", d["context_fields"])
	}
}

// decodeData decodes a response's data object.
func actionData(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Data
}

func TestTransitionActionHandler_CreateRunAgent(t *testing.T) {
	t.Run("a skill", func(t *testing.T) {
		e := newTransitionActionEnv(t)
		w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
		}
		checks := map[string]any{
			"action_type":            "run_agent",
			"agent":                  "reader-bot",
			"skill_name":             "triage",
			"session_policy":         "item_chat",
			"post_output_as_comment": false,
		}
		d := actionData(t, w)
		for k, want := range checks {
			if d[k] != want {
				t.Errorf("%s = %v, want %v", k, d[k], want)
			}
		}
		if stored := e.repo.actions[uuid.MustParse(d["id"].(string))]; stored.AgentID == nil || *stored.AgentID != e.agents.byKey("reader-bot").ID {
			t.Errorf("stored agent id = %v, want reader-bot's row id", stored.AgentID)
		}
	})

	t.Run("a prompt only", func(t *testing.T) {
		e := newTransitionActionEnv(t)
		w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"run_agent","agent":"reader-bot","prompt":"Look at {{title}}"}`)
		if w.Code != http.StatusCreated {
			t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
		}
		if d := actionData(t, w); d["prompt"] != "Look at {{title}}" || d["skill_name"] != nil {
			t.Errorf("prompt = %v, skill_name = %v", d["prompt"], d["skill_name"])
		}
	})

	cases := map[string]struct{ body, key string }{
		"neither skill nor prompt": {`{"action_type":"run_agent","agent":"reader-bot"}`, "transition_action_run_needs_skill_or_prompt"},
		"no agent":                 {`{"action_type":"run_agent","skill_name":"triage"}`, "transition_action_agent_required"},
		"unknown agent":            {`{"action_type":"run_agent","agent":"nobody","skill_name":"triage"}`, "transition_action_agent_unknown"},
		"agent that is off":        {`{"action_type":"run_agent","agent":"parked","skill_name":"triage"}`, "transition_action_agent_not_unattended"},
		"agent on prompt_session":  {`{"action_type":"prompt_session","agent":"implementer","prompt":"x"}`, "transition_action_agent_unsupported"},
		"agent on end_session":     {`{"action_type":"end_session","agent":"implementer"}`, "transition_action_agent_unsupported"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newTransitionActionEnv(t)
			w := e.do(t, e.admin, http.MethodPost, e.base(), tc.body)
			if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != tc.key {
				t.Fatalf("expected 400 %s, got %d: %s", tc.key, w.Code, w.Body.String())
			}
			if len(e.repo.actions) != 0 {
				t.Error("a refused action was stored")
			}
		})
	}

	t.Run("agent with an unknown tool set", func(t *testing.T) {
		e := newTransitionActionEnv(t)
		w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"run_agent","agent":"`+oddToolsAgent+`","skill_name":"triage"}`)
		if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_toolset_unknown" {
			t.Fatalf("expected 409 assistant_toolset_unknown, got %d: %s", w.Code, w.Body.String())
		}
		if len(e.repo.actions) != 0 {
			t.Error("a refused action was stored")
		}

		a := e.create(t, `{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage"}`)
		w = e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"agent":"`+oddToolsAgent+`"}`)
		if w.Code != http.StatusConflict || errorKeyOf(t, w) != "assistant_toolset_unknown" {
			t.Fatalf("update: expected 409 assistant_toolset_unknown, got %d: %s", w.Code, w.Body.String())
		}
		if stored := e.repo.actions[a.ID]; stored.AgentID == nil || *stored.AgentID != e.agents.byKey("reader-bot").ID {
			t.Errorf("stored agent id = %v, want reader-bot's row id kept", stored.AgentID)
		}
	})

	t.Run("an unknown agent's error names it", func(t *testing.T) {
		e := newTransitionActionEnv(t)
		w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"run_agent","agent":"nobody","skill_name":"triage"}`)
		var resp struct {
			Error struct {
				Params map[string]string `json:"params"`
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decoding the response: %v", err)
		}
		if resp.Error.Params["agent"] != "nobody" {
			t.Errorf("params = %v, want agent=nobody", resp.Error.Params)
		}
	})

	t.Run("every other type reports a null agent", func(t *testing.T) {
		e := newTransitionActionEnv(t)
		w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"end_session"}`)
		if v, ok := actionData(t, w)["agent"]; !ok || v != nil {
			t.Errorf("end_session agent = %v (present %v), want null", v, ok)
		}
	})
}

func TestTransitionActionHandler_RunAgent_SessionAgentRefused(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"run_agent","agent":"implementer","skill_name":"triage"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Error struct {
			Key    string            `json:"error_key"`
			Params map[string]string `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"agent": "implementer", "type": "run_agent", "place": "chat"}
	if resp.Error.Key != "transition_action_agent_place" || fmt.Sprint(resp.Error.Params) != fmt.Sprint(want) {
		t.Errorf("error %+v, want transition_action_agent_place %v", resp.Error, want)
	}
	if len(e.repo.actions) != 0 {
		t.Errorf("%d actions stored", len(e.repo.actions))
	}
}

func TestTransitionActionHandler_AliasOnCreate(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"run_assistant_skill","skill_name":"triage"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	d := actionData(t, w)
	if d["action_type"] != "run_agent" || d["agent"] != "assistant" || d["skill_name"] != "triage" || d["session_policy"] != "item_chat" {
		t.Errorf("created %v, want run_agent naming assistant", d)
	}

	w = e.do(t, e.admin, http.MethodGet, e.base(), "")
	var list struct{ Data []transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	if len(list.Data) != 1 || list.Data[0].ActionType != "run_agent" || list.Data[0].Agent == nil || *list.Data[0].Agent != "assistant" {
		t.Errorf("list = %+v, want one run_agent naming assistant", list.Data)
	}
}

func TestTransitionActionHandler_AliasWithAgentRefused(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"run_assistant_skill","agent":"assistant","skill_name":"triage"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_type_deprecated_conflict" {
		t.Fatalf("create: expected 400 transition_action_type_deprecated_conflict, got %d: %s", w.Code, w.Body.String())
	}
	if len(e.repo.actions) != 0 {
		t.Error("a refused create was stored")
	}

	created := e.create(t, `{"action_type":"run_agent","agent":"assistant","skill_name":"triage"}`)
	w = e.do(t, e.admin, http.MethodPatch, e.base()+"/"+created.ID.String(), `{"action_type":"run_assistant_skill","agent":"assistant"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_type_deprecated_conflict" {
		t.Fatalf("update: expected 400 transition_action_type_deprecated_conflict, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionUpdate_AliasNeverRepointsAnAgent(t *testing.T) {
	t.Run("another agent's action is refused and kept", func(t *testing.T) {
		e := newTransitionActionEnv(t)
		a := e.create(t, `{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage"}`)
		w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"action_type":"run_assistant_skill"}`)
		if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_type_deprecated_conflict" {
			t.Fatalf("expected 400 transition_action_type_deprecated_conflict, got %d: %s", w.Code, w.Body.String())
		}
		list := e.do(t, e.admin, http.MethodGet, e.base(), "")
		var resp struct{ Data []transitionActionResponse }
		if err := json.Unmarshal(list.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decoding the response: %v", err)
		}
		if len(resp.Data) != 1 || resp.Data[0].Agent == nil || *resp.Data[0].Agent != "reader-bot" {
			t.Errorf("list = %+v, want the action still naming reader-bot", resp.Data)
		}
	})

	t.Run("an action naming the Assistant is saved as run_agent", func(t *testing.T) {
		e := newTransitionActionEnv(t)
		a := e.create(t, `{"action_type":"run_agent","agent":"assistant","skill_name":"triage"}`)
		w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"action_type":"run_assistant_skill"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if d := actionData(t, w); d["action_type"] != "run_agent" || d["agent"] != "assistant" {
			t.Errorf("got %v", d)
		}
	})

	t.Run("a start_session action becomes a run of the Assistant", func(t *testing.T) {
		e := newTransitionActionEnv(t)
		// A start_session action posts by default, which a run_agent action
		// can't, so it is created not posting.
		a := e.create(t, `{"action_type":"start_session","prompt":"Start {{display_id}}","post_output_as_comment":false}`)
		w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(),
			`{"action_type":"run_assistant_skill","session_policy":"item_chat","skill_name":"triage","context_fields":[]}`)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if d := actionData(t, w); d["action_type"] != "run_agent" || d["agent"] != "assistant" || d["skill_name"] != "triage" {
			t.Errorf("got %v", d)
		}
	})
}

func TestTransitionActionHandler_UpdateRunAgent(t *testing.T) {
	e := newTransitionActionEnv(t)
	created := e.create(t, `{"action_type":"run_agent","agent":"assistant","skill_name":"triage"}`)
	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+created.ID.String(), `{"skill_name":"review"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct{ Data transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.SkillName == nil || *resp.Data.SkillName != "review" {
		t.Errorf("skill_name = %v, want review", resp.Data.SkillName)
	}
}

func TestTransitionActionHandler_PatchWithoutTypeIsPartial(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage"}`)
	path := e.base() + "/" + a.ID.String()

	w := e.do(t, e.admin, http.MethodPatch, path, `{"prompt":"x"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if d := actionData(t, w); d["agent"] != "reader-bot" || d["skill_name"] != "triage" || d["prompt"] != "x" {
		t.Errorf("got %v, want the agent and skill kept", d)
	}

	w = e.do(t, e.admin, http.MethodPatch, path, `{"agent":"assistant"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if d := actionData(t, w); d["agent"] != "assistant" {
		t.Errorf("agent = %v, want assistant", d["agent"])
	}

	w = e.do(t, e.admin, http.MethodPatch, path, `{"agent":"parked"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_agent_not_unattended" {
		t.Fatalf("expected 400 transition_action_agent_not_unattended, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionUpdate_KeptAgentResolvedByID(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage"}`)
	before := *e.repo.actions[a.ID].AgentID

	// reader-bot is deleted and a new agent takes its key.
	now := time.Now()
	e.agents.agents[1].DeletedAt = &now
	replacement := e.agents.agents[1]
	replacement.ID, replacement.DeletedAt = uuid.New(), nil
	e.agents.agents = append(e.agents.agents, replacement)

	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"enabled":false}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_agent_unknown" {
		t.Fatalf("expected 400 transition_action_agent_unknown, got %d: %s", w.Code, w.Body.String())
	}
	if got := e.repo.actions[a.ID]; got.AgentID == nil || *got.AgentID != before || !got.Enabled {
		t.Errorf("stored agent id = %v enabled = %v, want %s and true", got.AgentID, got.Enabled, before)
	}
}

func TestTransitionActionHandler_StartSession_WithSessionAgent(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"start_session","agent":"implementer","prompt":"Build {{title}}"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	d := actionData(t, w)
	if d["agent"] != "implementer" || d["action_type"] != "start_session" {
		t.Errorf("created %v, want a start_session naming implementer", d)
	}
	stored := e.repo.actions[uuid.MustParse(d["id"].(string))]
	if stored.AgentID == nil || *stored.AgentID != e.agents.byKey("implementer").ID {
		t.Errorf("stored agent id = %v, want implementer's row id", stored.AgentID)
	}
}

func TestTransitionActionHandler_StartSession_ChatAgentRefused(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"start_session","agent":"reader-bot","prompt":"x"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Error struct {
			Key    string            `json:"error_key"`
			Params map[string]string `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"agent": "reader-bot", "type": "start_session", "place": "session"}
	if resp.Error.Key != "transition_action_agent_place" || resp.Error.Params["place"] != "session" || fmt.Sprint(resp.Error.Params) != fmt.Sprint(want) {
		t.Errorf("error %+v, want transition_action_agent_place %v", resp.Error, want)
	}
	if len(e.repo.actions) != 0 {
		t.Errorf("%d actions stored", len(e.repo.actions))
	}
}

func TestTransitionActionHandler_StartSession_UnknownAgentRefused(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"start_session","agent":"nobody","prompt":"x"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_agent_unknown" {
		t.Fatalf("expected 400 transition_action_agent_unknown, got %d: %s", w.Code, w.Body.String())
	}
}

// A session agent's tool set lives in Weaver's code, not the assistant
// container, so a start_session save naming an agent whose tool set is
// unknown answers as an unknown agent, as a session start does; the run_agent
// place keeps 409 assistant_toolset_unknown (TestTransitionActionHandler_CreateRunAgent).
func TestTransitionActionHandler_StartSession_UnknownToolSetIsUnknownAgent(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"start_session","agent":"`+oddToolsAgent+`","prompt":"x"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_agent_unknown" {
		t.Fatalf("expected 400 transition_action_agent_unknown, got %d: %s", w.Code, w.Body.String())
	}
	if len(e.repo.actions) != 0 {
		t.Error("a refused action was stored")
	}

	a := e.create(t, `{"action_type":"start_session","agent":"implementer","prompt":"x"}`)
	w = e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"agent":"`+oddToolsAgent+`"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_agent_unknown" {
		t.Fatalf("update: expected 400 transition_action_agent_unknown, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_StartSession_NoAgentField(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"start_session","prompt":"x"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	if v, ok := actionData(t, w)["agent"]; !ok || v != nil {
		t.Errorf("agent = %v (present %v), want null", v, ok)
	}
}

func TestTransitionActionHandler_StartSession_ClearsItsAgent(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"start_session","agent":"implementer","prompt":"x"}`)
	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"agent":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if v := actionData(t, w)["agent"]; v != nil {
		t.Errorf("agent = %v, want null", v)
	}
	if stored := e.repo.actions[a.ID]; stored.AgentID != nil || stored.Agent != nil {
		t.Errorf("stored agent = %v / %v, want none", stored.Agent, stored.AgentID)
	}
}

func TestTransitionActionHandler_StartSession_KeepsItsAgentOnAPartialUpdate(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"start_session","agent":"implementer","prompt":"x"}`)
	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"prompt":"y"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if d := actionData(t, w); d["agent"] != "implementer" || d["prompt"] != "y" {
		t.Errorf("got %v, want the agent kept", d)
	}
}

// A start_session that names an agent can change to another type only by
// dropping the agent: prompt_session takes none.
func TestTransitionActionHandler_StartSession_TypeChangeClearsItsAgent(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"start_session","agent":"implementer","prompt":"x"}`)
	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"action_type":"prompt_session","session_policy":"reuse"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if d := actionData(t, w); d["action_type"] != "prompt_session" || d["agent"] != nil {
		t.Errorf("got %v, want a prompt_session with no agent", d)
	}
	if stored := e.repo.actions[a.ID]; stored.AgentID != nil {
		t.Errorf("stored agent id = %v, want nil", stored.AgentID)
	}
}

func TestTransitionActionHandler_PromptSession_AgentStillRefused(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"prompt_session","agent":"implementer","prompt":"x"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_agent_unsupported" {
		t.Fatalf("expected 400 transition_action_agent_unsupported, got %d: %s", w.Code, w.Body.String())
	}
	a := e.create(t, `{"action_type":"prompt_session","prompt":"x"}`)
	w = e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"agent":"implementer"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_agent_unsupported" {
		t.Fatalf("expected 400 transition_action_agent_unsupported on update, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_TypeChangeAwayFromRunAgentClearsIt(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage"}`)
	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"action_type":"end_session","session_policy":"end"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	d := actionData(t, w)
	if d["action_type"] != "end_session" || d["agent"] != nil || d["skill_name"] != nil {
		t.Errorf("got %v, want the agent and skill cleared", d)
	}
	if stored := e.repo.actions[a.ID]; stored.AgentID != nil {
		t.Errorf("stored agent id = %v, want nil", stored.AgentID)
	}
}

func TestTransitionActionHandler_CreateEndSessionHasNullPrompt(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"end_session"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	if v, ok := resp.Data["prompt"]; !ok || v != nil {
		t.Errorf("prompt = %v (present %v), want null", v, ok)
	}
	if fields, ok := resp.Data["context_fields"].([]any); !ok || len(fields) != 0 {
		t.Errorf("context_fields = %v, want []", resp.Data["context_fields"])
	}
}

func TestTransitionActionHandler_CreateValidationErrors(t *testing.T) {
	cases := map[string]struct{ body, key string }{
		"prompt_session without prompt": {`{"action_type":"prompt_session"}`, "transition_action_prompt_required"},
		"unknown context field":         {`{"action_type":"end_session","context_fields":["secrets"]}`, "transition_action_unknown_context_field"},
		"unknown placeholder":           {`{"action_type":"start_session","prompt":"{{nope}}"}`, "transition_action_unknown_placeholder"},
		"policy mismatch":               {`{"action_type":"end_session","session_policy":"new"}`, "transition_action_policy_mismatch"},
		"unknown type":                  {`{"action_type":"explode","prompt":"x"}`, "transition_action_invalid_type"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newTransitionActionEnv(t)
			w := e.do(t, e.admin, http.MethodPost, e.base(), tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
			if got := errorKeyOf(t, w); got != tc.key {
				t.Errorf("error_key = %q, want %q", got, tc.key)
			}
		})
	}
}

func TestTransitionActionHandler_UnknownContextFieldErrorNamesField(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"end_session","context_fields":["secrets"]}`)
	var resp struct {
		Error struct {
			Message string            `json:"message"`
			Params  map[string]string `json:"params"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	if resp.Error.Params["field"] != "secrets" {
		t.Errorf("params = %v, want field=secrets (message %q)", resp.Error.Params, resp.Error.Message)
	}
}

func TestTransitionActionHandler_InvalidBody(t *testing.T) {
	e := newTransitionActionEnv(t)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, e.base(), `{not json`},
		{http.MethodPatch, e.base() + "/" + uuid.NewString(), `[]`},
		{http.MethodPut, e.base() + "/order", `{"action_ids":["not-a-uuid"]}`},
	} {
		w := e.do(t, e.admin, tc.method, tc.path, tc.body)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: expected 400, got %d", tc.method, tc.path, w.Code)
		}
	}
}

func TestTransitionActionHandler_InvalidIDs(t *testing.T) {
	e := newTransitionActionEnv(t)
	for _, path := range []string{
		"/api/v1/admin/workflows/nope/transitions/" + e.transitionID.String() + "/actions",
		"/api/v1/admin/workflows/" + e.workflowID.String() + "/transitions/nope/actions",
		e.base() + "/nope",
	} {
		method := http.MethodGet
		if path == e.base()+"/nope" {
			method = http.MethodDelete
		}
		w := e.do(t, e.admin, method, path, "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", path, w.Code)
		}
	}
}

func TestTransitionActionHandler_NonAdminRejected(t *testing.T) {
	e := newTransitionActionEnv(t)
	existing := e.create(t, `{"action_type":"end_session"}`)
	item := e.base() + "/" + existing.ID.String()

	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, e.base(), ""},
		{http.MethodPost, e.base(), `{"action_type":"end_session"}`},
		{http.MethodPatch, item, `{"enabled":false}`},
		{http.MethodDelete, item, ""},
		{http.MethodPut, e.base() + "/order", `{"action_ids":["` + existing.ID.String() + `"]}`},
	} {
		for _, info := range []*model.AuthInfo{e.user, nil} {
			w := e.do(t, info, tc.method, tc.path, tc.body)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s as %v: expected 403, got %d", tc.method, tc.path, info, w.Code)
			}
		}
	}
	if len(e.repo.actions) != 1 || !e.repo.actions[existing.ID].Enabled {
		t.Error("a rejected request changed the stored actions")
	}
}

// TestTransitionActionHandler_NonAdminRejectedWithoutMiddleware checks the
// service's own admin check, which holds if a route is ever mounted outside
// the RequireAdmin group.
func TestTransitionActionHandler_NonAdminRejectedWithoutMiddleware(t *testing.T) {
	e := newTransitionActionEnv(t)
	h := NewTransitionActionHandler(service.NewTransitionActionService(e.repo))
	r := chi.NewRouter()
	r.Route("/workflows/{workflowId}/transitions/{transitionId}/actions", h.Routes)

	req := httptest.NewRequest(http.MethodPost,
		"/workflows/"+e.workflowID.String()+"/transitions/"+e.transitionID.String()+"/actions",
		bytes.NewBufferString(`{"action_type":"end_session"}`))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.user))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_ProjectWorkflowRejected(t *testing.T) {
	e := newTransitionActionEnv(t)
	pid := uuid.New()
	sc := e.repo.scopes[e.transitionID]
	sc.WorkflowProjectID = &pid
	e.repo.scopes[e.transitionID] = sc

	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"end_session"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_project_workflow" {
		t.Fatalf("expected 400 transition_action_project_workflow, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_UnknownTransition(t *testing.T) {
	e := newTransitionActionEnv(t)
	path := "/api/v1/admin/workflows/" + uuid.NewString() + "/transitions/" + e.transitionID.String() + "/actions"
	w := e.do(t, e.admin, http.MethodGet, path, "")
	if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "transition_not_found" {
		t.Fatalf("expected 404 transition_not_found, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_List(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"start_session","prompt":"a"}`)
	b := e.create(t, `{"action_type":"end_session","enabled":false}`)

	w := e.do(t, e.admin, http.MethodGet, e.base(), "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var resp struct{ Data []transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	if len(resp.Data) != 2 || resp.Data[0].ID != a.ID || resp.Data[1].ID != b.ID {
		t.Fatalf("got %+v, want [a b] with the disabled one included", resp.Data)
	}
}

func TestTransitionActionHandler_ListEmptyIsArray(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodGet, e.base(), "")
	if got := w.Body.String(); got != "{\"data\":[]}\n" {
		t.Fatalf("body = %q, want an empty array", got)
	}
}

func TestTransitionActionHandler_Update(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"end_session","prompt":"Wrap up"}`)

	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(),
		`{"prompt":"","enabled":false,"context_fields":["labels"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct{ Data transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	if resp.Data.Prompt != nil || resp.Data.Enabled || len(resp.Data.ContextFields) != 1 {
		t.Fatalf("got %+v", resp.Data)
	}
}

func TestTransitionActionHandler_UpdateInvalidCombination(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"end_session"}`)

	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"action_type":"prompt_session"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_policy_mismatch" {
		t.Fatalf("expected 400 transition_action_policy_mismatch, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_Delete(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"end_session"}`)
	path := e.base() + "/" + a.ID.String()

	if w := e.do(t, e.admin, http.MethodDelete, path, ""); w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", w.Code, w.Body.String())
	}
	w := e.do(t, e.admin, http.MethodDelete, path, "")
	if w.Code != http.StatusNotFound || errorKeyOf(t, w) != "transition_action_not_found" {
		t.Fatalf("second delete: expected 404 transition_action_not_found, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_Reorder(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"start_session","prompt":"a"}`)
	b := e.create(t, `{"action_type":"end_session"}`)

	w := e.do(t, e.admin, http.MethodPut, e.base()+"/order",
		`{"action_ids":["`+b.ID.String()+`","`+a.ID.String()+`"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct{ Data []transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	if len(resp.Data) != 2 || resp.Data[0].ID != b.ID || resp.Data[0].Position != 0 || resp.Data[1].ID != a.ID {
		t.Fatalf("got %+v, want [b a]", resp.Data)
	}

	w = e.do(t, e.admin, http.MethodPut, e.base()+"/order", `{"action_ids":["`+a.ID.String()+`"]}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_reorder_mismatch" {
		t.Fatalf("partial order: expected 400 transition_action_reorder_mismatch, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_InternalError(t *testing.T) {
	e := newTransitionActionEnv(t)
	e.repo.err = errors.New("database down")
	w := e.do(t, e.admin, http.MethodGet, e.base(), "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", w.Code, w.Body.String())
	}
	if bytes.Contains(w.Body.Bytes(), []byte("database down")) {
		t.Error("the internal error leaked into the response")
	}
}

func TestTransitionActionHandler_CreateRejectsSecondPostingAction(t *testing.T) {
	e := newTransitionActionEnv(t)
	e.create(t, `{"action_type":"start_session","prompt":"one"}`)

	w := e.do(t, e.admin, http.MethodPost, e.base(),
		`{"action_type":"start_session","prompt":"two","post_output_as_comment":true}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if got := errorKeyOf(t, w); got != "transition_action_post_output_taken" {
		t.Errorf("error_key = %q, want transition_action_post_output_taken", got)
	}
}

func TestTransitionActionHandler_CreateOmittedFlagDefaultsOffWhenTaken(t *testing.T) {
	e := newTransitionActionEnv(t)
	first := e.create(t, `{"action_type":"start_session","prompt":"one"}`)
	second := e.create(t, `{"action_type":"end_session"}`)
	if !first.PostOutputAsComment || second.PostOutputAsComment {
		t.Errorf("post_output_as_comment first=%v second=%v, want true/false", first.PostOutputAsComment, second.PostOutputAsComment)
	}
}

func TestTransitionActionHandler_UpdateRejectsSecondPostingAction(t *testing.T) {
	e := newTransitionActionEnv(t)
	e.create(t, `{"action_type":"start_session","prompt":"one"}`)
	second := e.create(t, `{"action_type":"end_session"}`)

	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+second.ID.String(), `{"post_output_as_comment":true}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_post_output_taken" {
		t.Fatalf("expected 400 transition_action_post_output_taken, got %d: %s", w.Code, w.Body.String())
	}
}

// A run_agent action never posts its output, so asking it to is refused as
// unsupported, on update as on create, even when another action posts.
func TestTransitionActionHandler_RunAgentPostOutputUnsupportedWhileTaken(t *testing.T) {
	e := newTransitionActionEnv(t)
	e.create(t, `{"action_type":"start_session","prompt":"one"}`)
	run := e.create(t, `{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage"}`)

	w := e.do(t, e.admin, http.MethodPatch, e.base()+"/"+run.ID.String(), `{"post_output_as_comment":true}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_post_output_unsupported" {
		t.Fatalf("update: expected 400 transition_action_post_output_unsupported, got %d: %s", w.Code, w.Body.String())
	}
	w = e.do(t, e.admin, http.MethodPost, e.base(),
		`{"action_type":"run_agent","agent":"reader-bot","skill_name":"triage","post_output_as_comment":true}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_post_output_unsupported" {
		t.Fatalf("create: expected 400 transition_action_post_output_unsupported, got %d: %s", w.Code, w.Body.String())
	}
}

// optionsRouter mounts the options route the way api/cmd/server/main.go does.
func (e *transitionActionEnv) optionsRouter() chi.Router {
	h := NewTransitionActionHandler(e.svc)
	r := chi.NewRouter()
	r.Route("/api/v1/admin", func(r chi.Router) {
		r.Use(middleware.RequireAdmin)
		r.Get("/workflows/transition-action-options", h.Options)
	})
	return r
}

func TestTransitionActionHandler_Options(t *testing.T) {
	e := newTransitionActionEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows/transition-action-options", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.admin))
	w := httptest.NewRecorder()
	e.optionsRouter().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Data struct {
			ActionTypes []struct {
				Type            string   `json:"type"`
				SessionPolicies []string `json:"session_policies"`
				PromptRequired  bool     `json:"prompt_required"`
				SkillRequired   bool     `json:"skill_required"`
				AgentRequired   bool     `json:"agent_required"`
				AgentOptional   bool     `json:"agent_optional"`
			} `json:"action_types"`
			Agents []struct {
				Key            string `json:"key"`
				Name           string `json:"name"`
				UnattendedRule string `json:"unattended_rule"`
			} `json:"agents"`
			ContextFields   []string `json:"context_fields"`
			Placeholders    []string `json:"placeholders"`
			PromptMaxLength int      `json:"prompt_max_length"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	d := resp.Data
	if len(d.ActionTypes) != 4 {
		t.Fatalf("action_types = %+v", d.ActionTypes)
	}
	if d.ActionTypes[0].Type != "start_session" {
		t.Errorf("action_types[0].type = %q", d.ActionTypes[0].Type)
	}
	if d.ActionTypes[2].PromptRequired {
		t.Error("action_types[2].prompt_required = true, want false")
	}
	if last := d.ActionTypes[3]; last.Type != "run_agent" || !last.AgentRequired || last.AgentOptional || last.SkillRequired || last.PromptRequired {
		t.Errorf("action_types[3] = %+v", last)
	}
	if len(d.Agents) != 2 || d.Agents[0].Key != "assistant" || d.Agents[0].Name != "Assistant" || d.Agents[0].UnattendedRule != "standard" ||
		d.Agents[1].Key != "reader-bot" || d.Agents[1].Name != "Reader Bot" || d.Agents[1].UnattendedRule != "read_only" {
		t.Errorf("agents = %+v, want assistant and reader-bot (not parked)", d.Agents)
	}
	if d.PromptMaxLength != 20000 {
		t.Errorf("prompt_max_length = %d", d.PromptMaxLength)
	}
	if len(d.ContextFields) != 7 {
		t.Errorf("context_fields = %v", d.ContextFields)
	}
	if len(d.Placeholders) == 0 {
		t.Error("placeholders is empty")
	}
}

// TestTransitionActionHandler_Options_AgentsAreChatAgents: the implementer's
// stored rule is "standard", so a filter on the rule alone would offer it.
func TestTransitionActionHandler_Options_AgentsAreChatAgents(t *testing.T) {
	e := newTransitionActionEnv(t)
	if r := e.agents.byKey("implementer"); r == nil || r.Rule != "standard" || r.Place != assistant.PlaceSession {
		t.Fatalf("the fixture's session agent is %+v", r)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows/transition-action-options", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.admin))
	w := httptest.NewRecorder()
	e.optionsRouter().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			Agents []struct {
				Key string `json:"key"`
			} `json:"agents"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, a := range resp.Data.Agents {
		keys = append(keys, a.Key)
	}
	if !slices.Equal(keys, []string{"assistant", "reader-bot"}) {
		t.Fatalf("options.agents = %v, want [assistant reader-bot]", keys)
	}
}

// getOptions reads the options as the admin and returns the raw data object.
func (e *transitionActionEnv) getOptions(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows/transition-action-options", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.admin))
	w := httptest.NewRecorder()
	e.optionsRouter().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Data
}

// session_agents lists the session agents by key and name; the start_session
// rule says its agent is optional while run_agent's stays required.
func TestTransitionActionHandler_Options_SessionAgents(t *testing.T) {
	e := newTransitionActionEnv(t)
	data := e.getOptions(t)

	var sessionAgents []map[string]string
	if err := json.Unmarshal(data["session_agents"], &sessionAgents); err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{{"key": "implementer", "name": "Implementer"}}
	if fmt.Sprint(sessionAgents) != fmt.Sprint(want) {
		t.Errorf("session_agents = %v, want %v", sessionAgents, want)
	}

	var types []struct {
		Type          string `json:"type"`
		AgentRequired bool   `json:"agent_required"`
		AgentOptional bool   `json:"agent_optional"`
	}
	if err := json.Unmarshal(data["action_types"], &types); err != nil {
		t.Fatal(err)
	}
	got := map[string][2]bool{}
	for _, ty := range types {
		got[ty.Type] = [2]bool{ty.AgentRequired, ty.AgentOptional}
	}
	wantFlags := map[string][2]bool{"start_session": {false, true}, "prompt_session": {false, false},
		"end_session": {false, false}, "run_agent": {true, false}}
	if fmt.Sprint(got) != fmt.Sprint(wantFlags) {
		t.Errorf("agent_required/agent_optional by type = %v, want %v", got, wantFlags)
	}

	var agents []struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(data["agents"], &agents); err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if a.Key == "implementer" {
			t.Errorf("options.agents lists the session agent: %+v", agents)
		}
	}
}

// With no session agent, session_agents is an empty array, not null.
func TestTransitionActionHandler_Options_NoSessionAgentsIsEmptyArray(t *testing.T) {
	e := newTransitionActionEnv(t)
	e.agents.agents = e.agents.agents[:3]
	if got := string(e.getOptions(t)["session_agents"]); got != "[]" {
		t.Errorf("session_agents = %s, want []", got)
	}
}

func TestTransitionActionHandler_OptionsNonAdmin(t *testing.T) {
	e := newTransitionActionEnv(t)
	for name, info := range map[string]*model.AuthInfo{"non-admin": e.user, "anonymous": nil} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows/transition-action-options", nil)
		if info != nil {
			req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
		}
		w := httptest.NewRecorder()
		e.optionsRouter().ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s: expected 403, got %d: %s", name, w.Code, w.Body.String())
		}
	}
}

// TestTransitionActionHandler_OptionsNonAdminWithoutMiddleware checks the
// service's own admin check on the options route.
func TestTransitionActionHandler_OptionsNonAdminWithoutMiddleware(t *testing.T) {
	e := newTransitionActionEnv(t)
	h := NewTransitionActionHandler(e.svc)
	r := chi.NewRouter()
	r.Get("/options", h.Options)
	req := httptest.NewRequest(http.MethodGet, "/options", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), e.user))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_HomeRepoSwitch(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"start_session","prompt":"go","allow_home_repo":true}`)
	if !a.AllowHomeRepo {
		t.Fatalf("created %+v, want allow_home_repo echoed", a)
	}
	if off := e.create(t, `{"action_type":"start_session","prompt":"go"}`); off.AllowHomeRepo {
		t.Error("the switch defaults to off")
	}

	w := e.do(t, e.admin, http.MethodGet, e.base(), "")
	var list struct{ Data []transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Data) != 2 || !list.Data[0].AllowHomeRepo || list.Data[1].AllowHomeRepo {
		t.Fatalf("list %+v", list.Data)
	}
	if !strings.Contains(w.Body.String(), `"allow_home_repo":true`) {
		t.Errorf("body lacks allow_home_repo: %s", w.Body.String())
	}

	// Another action type cannot carry the switch.
	w = e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"prompt_session","prompt":"x","allow_home_repo":true}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_home_repo_type" {
		t.Fatalf("expected 400 transition_action_home_repo_type, got %d: %s", w.Code, w.Body.String())
	}

	// Nor can the action's own type change while its switch stays on.
	w = e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"action_type":"prompt_session"}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_home_repo_type" {
		t.Fatalf("type change: expected 400 transition_action_home_repo_type, got %d: %s", w.Code, w.Body.String())
	}
	if kept := e.repo.actions[a.ID]; kept == nil || kept.ActionType != model.TransitionActionStartSession || !kept.AllowHomeRepo {
		t.Fatalf("a refused type change altered the action: %+v", kept)
	}

	// A patch switches it off.
	w = e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"allow_home_repo":false}`)
	var upd struct{ Data transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &upd); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	if w.Code != http.StatusOK || upd.Data.AllowHomeRepo {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_ContinueBranchSwitch(t *testing.T) {
	e := newTransitionActionEnv(t)
	a := e.create(t, `{"action_type":"start_session","prompt":"go","continue_branch":true}`)
	if !a.ContinueBranch {
		t.Fatalf("created %+v, want continue_branch echoed", a)
	}
	if off := e.create(t, `{"action_type":"start_session","prompt":"go"}`); off.ContinueBranch {
		t.Error("the switch defaults to off")
	}

	w := e.do(t, e.admin, http.MethodGet, e.base(), "")
	var list struct{ Data []transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Data) != 2 || !list.Data[0].ContinueBranch || list.Data[1].ContinueBranch {
		t.Fatalf("list %+v", list.Data)
	}
	if !strings.Contains(w.Body.String(), `"continue_branch":true`) {
		t.Errorf("body lacks continue_branch: %s", w.Body.String())
	}

	// Another action type cannot carry the switch.
	w = e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"prompt_session","prompt":"x","continue_branch":true}`)
	if w.Code != http.StatusBadRequest || errorKeyOf(t, w) != "transition_action_continue_branch_type" {
		t.Fatalf("expected 400 transition_action_continue_branch_type, got %d: %s", w.Code, w.Body.String())
	}

	// A patch switches it off.
	w = e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"continue_branch":false}`)
	var upd struct{ Data transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &upd); err != nil {
		t.Fatalf("decoding the response: %v", err)
	}
	if w.Code != http.StatusOK || upd.Data.ContinueBranch {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
}

func TestTransitionActionHandler_StartSessionSkillEchoed(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"start_session","session_policy":"new","prompt":"go","skill_name":"implement"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct{ Data transitionActionResponse }
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.SkillName == nil || *resp.Data.SkillName != "implement" {
		t.Errorf("skill_name = %v, want implement", resp.Data.SkillName)
	}
}
