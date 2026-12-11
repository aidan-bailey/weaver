package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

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

type transitionActionEnv struct {
	repo         *mockTransitionActionRepo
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
	h := NewTransitionActionHandler(service.NewTransitionActionService(repo))

	env := &transitionActionEnv{
		repo:         repo,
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

func TestTransitionActionHandler_CreateSkillAction(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"run_assistant_skill","skill_name":"triage"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	checks := map[string]any{
		"action_type":            "run_assistant_skill",
		"skill_name":             "triage",
		"session_policy":         "item_chat",
		"post_output_as_comment": false,
	}
	for k, want := range checks {
		if resp.Data[k] != want {
			t.Errorf("%s = %v, want %v", k, resp.Data[k], want)
		}
	}

	// Every other type still reports the field, as null.
	w = e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"end_session"}`)
	var other struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &other)
	if v, ok := other.Data["skill_name"]; !ok || v != nil {
		t.Errorf("end_session skill_name = %v (present %v), want null", v, ok)
	}
}

func TestTransitionActionHandler_UpdateSkillAction(t *testing.T) {
	e := newTransitionActionEnv(t)
	created := e.create(t, `{"action_type":"run_assistant_skill","skill_name":"triage"}`)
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

func TestTransitionActionHandler_CreateEndSessionHasNullPrompt(t *testing.T) {
	e := newTransitionActionEnv(t)
	w := e.do(t, e.admin, http.MethodPost, e.base(), `{"action_type":"end_session"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data map[string]any `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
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
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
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
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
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
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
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
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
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

// optionsRouter mounts the options route the way api/cmd/server/main.go does.
func (e *transitionActionEnv) optionsRouter() chi.Router {
	h := NewTransitionActionHandler(service.NewTransitionActionService(e.repo))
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
			} `json:"action_types"`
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
	if last := d.ActionTypes[3]; last.Type != "run_assistant_skill" || !last.SkillRequired || last.PromptRequired {
		t.Errorf("action_types[3] = %+v", last)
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
	h := NewTransitionActionHandler(service.NewTransitionActionService(e.repo))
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

	// A patch switches it off.
	w = e.do(t, e.admin, http.MethodPatch, e.base()+"/"+a.ID.String(), `{"allow_home_repo":false}`)
	var upd struct{ Data transitionActionResponse }
	_ = json.Unmarshal(w.Body.Bytes(), &upd)
	if w.Code != http.StatusOK || upd.Data.AllowHomeRepo {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
}
