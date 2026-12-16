package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

func workflowTestSetup(t *testing.T) (*WorkflowHandler, *service.WorkflowService, *model.AuthInfo) {
	t.Helper()
	repo := newMockWorkflowRepo()
	svc := service.NewWorkflowService(repo)
	h := NewWorkflowHandler(svc, nil)

	info := &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "user@test.com",
		GlobalRole: model.RoleUser,
	}

	return h, svc, info
}

func TestWorkflowHandler_List(t *testing.T) {
	h, svc, info := workflowTestSetup(t)

	// Seed workflows so there's data
	if err := svc.SeedDefaultWorkflows(context.Background()); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()

	h.List(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]json.RawMessage
	json.Unmarshal(w.Body.Bytes(), &resp)

	var workflows []json.RawMessage
	json.Unmarshal(resp["data"], &workflows)
	if len(workflows) != 3 {
		t.Fatalf("expected the 3 built-in workflows, got %d", len(workflows))
	}
}

func TestWorkflowHandler_Create(t *testing.T) {
	h, _, info := workflowTestSetup(t)

	body := `{
		"name": "Custom WF",
		"statuses": [
			{"name": "open", "display_name": "Open", "category": "todo", "position": 0},
			{"name": "done", "display_name": "Done", "category": "done", "position": 1}
		],
		"transitions": [
			{"from_status": "open", "to_status": "done", "name": "Complete"}
		]
	}`

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/workflows", bytes.NewBufferString(body))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
}

func TestWorkflowHandler_Create_MissingName(t *testing.T) {
	h, _, info := workflowTestSetup(t)

	body := `{
		"name": "",
		"statuses": [
			{"name": "open", "display_name": "Open", "category": "todo", "position": 0}
		]
	}`

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/workflows", bytes.NewBufferString(body))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()

	h.Create(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestWorkflowHandler_Get(t *testing.T) {
	h, svc, info := workflowTestSetup(t)

	created, err := svc.Create(context.Background(), service.CreateWorkflowInput{
		Name: "Test WF",
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 1},
		},
		Transitions: []model.WorkflowTransition{
			{FromStatus: "open", ToStatus: "done"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	r.Get("/api/v1/admin/workflows/{workflowId}", h.Get)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows/"+created.ID.String(), nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestWorkflowHandler_Get_NotFound(t *testing.T) {
	h, _, info := workflowTestSetup(t)

	r := chi.NewRouter()
	r.Get("/api/v1/admin/workflows/{workflowId}", h.Get)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows/"+uuid.New().String(), nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
}

func TestWorkflowHandler_Update(t *testing.T) {
	h, svc, info := workflowTestSetup(t)

	created, err := svc.Create(context.Background(), service.CreateWorkflowInput{
		Name: "Old Name",
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	body := `{"name": "New Name"}`
	r := chi.NewRouter()
	r.Patch("/api/v1/admin/workflows/{workflowId}", h.Update)

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/workflows/"+created.ID.String(), bytes.NewBufferString(body))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]json.RawMessage
	json.Unmarshal(w.Body.Bytes(), &resp)

	var data map[string]interface{}
	json.Unmarshal(resp["data"], &data)
	if data["name"] != "New Name" {
		t.Fatalf("expected name 'New Name', got %v", data["name"])
	}
}

// patchWorkflow sends a PATCH with body to a workflow created from a single
// todo status and returns the recorder.
func patchWorkflow(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	h, svc, info := workflowTestSetup(t)

	created, err := svc.Create(context.Background(), service.CreateWorkflowInput{
		Name: "Patched",
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	r.Patch("/api/v1/admin/workflows/{workflowId}", h.Update)

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/workflows/"+created.ID.String(), bytes.NewBufferString(body))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestWorkflowHandler_Update_RefusesInvalidCategory(t *testing.T) {
	w := patchWorkflow(t, `{"statuses":[{"name":"open","display_name":"Open","category":"todo","position":0},{"name":"x","display_name":"X","category":"bogus","position":1}],"transitions":[]}`)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "invalid status category") {
		t.Fatalf("expected an invalid status category message, got %s", w.Body.String())
	}
}

func TestWorkflowHandler_Update_RefusesNonTodoFirstStatus(t *testing.T) {
	w := patchWorkflow(t, `{"statuses":[{"name":"done","display_name":"Done","category":"done","position":0},{"name":"open","display_name":"Open","category":"todo","position":1}]}`)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "todo-category status at position 0") {
		t.Fatalf("expected a to-do-first message, got %s", w.Body.String())
	}
}

func TestWorkflowHandler_Update_ReplacesValidStatuses(t *testing.T) {
	w := patchWorkflow(t, `{"statuses":[{"name":"open","display_name":"Open","category":"todo","position":0},{"name":"done","display_name":"Done","category":"done","position":1}],"transitions":[{"from_status":"open","to_status":"done"}]}`)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			Statuses    []json.RawMessage `json:"statuses"`
			Transitions []json.RawMessage `json:"transitions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Data.Statuses) != 2 || len(resp.Data.Transitions) != 1 {
		t.Fatalf("expected 2 statuses and 1 transition, got %d and %d: %s", len(resp.Data.Statuses), len(resp.Data.Transitions), w.Body.String())
	}
}

func TestWorkflowHandler_ListTransitions(t *testing.T) {
	h, svc, info := workflowTestSetup(t)

	created, err := svc.Create(context.Background(), service.CreateWorkflowInput{
		Name: "Test",
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "wip", DisplayName: "WIP", Category: model.CategoryInProgress, Position: 1},
			{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 2},
		},
		Transitions: []model.WorkflowTransition{
			{FromStatus: "open", ToStatus: "wip"},
			{FromStatus: "wip", ToStatus: "done"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	r.Get("/api/v1/admin/workflows/{workflowId}/transitions", h.ListTransitions)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows/"+created.ID.String()+"/transitions", nil)
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()

	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp map[string]json.RawMessage
	json.Unmarshal(w.Body.Bytes(), &resp)

	var data map[string][]json.RawMessage
	json.Unmarshal(resp["data"], &data)
	if len(data["open"]) != 1 {
		t.Fatalf("expected 1 transition from 'open', got %d", len(data["open"]))
	}
	if len(data["wip"]) != 1 {
		t.Fatalf("expected 1 transition from 'wip', got %d", len(data["wip"]))
	}
}

func TestWorkflowHandler_Create_AdminRequired(t *testing.T) {
	h, _, _ := workflowTestSetup(t)

	body := `{
		"name": "Custom WF",
		"statuses": [
			{"name": "open", "display_name": "Open", "category": "todo", "position": 0},
			{"name": "done", "display_name": "Done", "category": "done", "position": 1}
		],
		"transitions": [
			{"from_status": "open", "to_status": "done", "name": "Complete"}
		]
	}`

	// Regular user should get 403 via RequireAdmin middleware
	userInfo := &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "user@test.com",
		GlobalRole: model.RoleUser,
	}

	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireAdmin)
		r.Post("/api/v1/admin/workflows", h.Create)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/workflows", bytes.NewBufferString(body))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), userInfo))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin, got %d: %s", w.Code, w.Body.String())
	}

	// Admin user should succeed
	adminInfo := &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "admin@test.com",
		GlobalRole: model.RoleAdmin,
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/admin/workflows", bytes.NewBufferString(body))
	req2 = req2.WithContext(model.ContextWithAuthInfo(req2.Context(), adminInfo))
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)

	if w2.Code != http.StatusCreated {
		t.Fatalf("expected 201 for admin, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestWorkflowHandler_Update_AdminRequired(t *testing.T) {
	h, svc, _ := workflowTestSetup(t)

	created, err := svc.Create(context.Background(), service.CreateWorkflowInput{
		Name: "Old Name",
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	body := `{"name": "New Name"}`

	// Regular user should get 403
	userInfo := &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "user@test.com",
		GlobalRole: model.RoleUser,
	}

	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(middleware.RequireAdmin)
		r.Patch("/api/v1/admin/workflows/{workflowId}", h.Update)
	})

	req := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/workflows/"+created.ID.String(), bytes.NewBufferString(body))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), userInfo))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin, got %d: %s", w.Code, w.Body.String())
	}

	// Admin user should succeed
	adminInfo := &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "admin@test.com",
		GlobalRole: model.RoleAdmin,
	}

	req2 := httptest.NewRequest(http.MethodPatch, "/api/v1/admin/workflows/"+created.ID.String(), bytes.NewBufferString(body))
	req2 = req2.WithContext(model.ContextWithAuthInfo(req2.Context(), adminInfo))
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)

	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin, got %d: %s", w2.Code, w2.Body.String())
	}
}

func TestWorkflowHandler_Unauthenticated(t *testing.T) {
	h, _, _ := workflowTestSetup(t)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/workflows", nil)
	// No auth info in context
	w := httptest.NewRecorder()

	h.List(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

// --- Agent settings: agent_moves_items and merged_status ---

// workflowAgentBody is a two-status workflow body ("open", "done") with extra
// top-level JSON members spliced in.
func workflowAgentBody(extra string) string {
	if extra != "" {
		extra = "," + extra
	}
	return `{"name":"Agent WF","statuses":[` +
		`{"name":"open","display_name":"Open","category":"todo","position":0},` +
		`{"name":"done","display_name":"Done","category":"done","position":1}],` +
		`"transitions":[{"from_status":"open","to_status":"done"}]` + extra + `}`
}

// workflowAgentData decodes a workflow response's data object.
func workflowAgentData(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding %s: %v", w.Body.String(), err)
	}
	return resp.Data
}

// workflowErrorKey decodes an error response's error_key and params.
func workflowErrorKey(t *testing.T, w *httptest.ResponseRecorder) (string, map[string]string) {
	t.Helper()
	var resp struct {
		Error struct {
			Key    string            `json:"error_key"`
			Params map[string]string `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding %s: %v", w.Body.String(), err)
	}
	return resp.Error.Key, resp.Error.Params
}

// adminWorkflowRouter wires the admin create and update routes on h.
func adminWorkflowRouter(h *WorkflowHandler) chi.Router {
	r := chi.NewRouter()
	r.Post("/api/v1/admin/workflows", h.Create)
	r.Patch("/api/v1/admin/workflows/{workflowId}", h.Update)
	return r
}

// sendWorkflow sends one request through r as info.
func sendWorkflow(r http.Handler, info *model.AuthInfo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestWorkflowHandler_Create_AgentSettings(t *testing.T) {
	h, _, info := workflowTestSetup(t)

	w := sendWorkflow(adminWorkflowRouter(h), info, http.MethodPost, "/api/v1/admin/workflows",
		workflowAgentBody(`"agent_moves_items":true,"merged_status":"done"`))

	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
	data := workflowAgentData(t, w)
	if data["agent_moves_items"] != true {
		t.Fatalf("agent_moves_items = %v, want true: %s", data["agent_moves_items"], w.Body.String())
	}
	if data["merged_status"] != "done" {
		t.Fatalf("merged_status = %v, want done: %s", data["merged_status"], w.Body.String())
	}
}

func TestWorkflowHandler_Create_AgentSettingsDefault(t *testing.T) {
	cases := map[string]string{
		"neither field sent":      "",
		"merged_status is empty":  `"merged_status":""`,
		"both fields sent as off": `"agent_moves_items":false,"merged_status":""`,
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			h, _, info := workflowTestSetup(t)

			w := sendWorkflow(adminWorkflowRouter(h), info, http.MethodPost, "/api/v1/admin/workflows", workflowAgentBody(extra))

			if w.Code != http.StatusCreated {
				t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
			}
			data := workflowAgentData(t, w)
			if v, ok := data["agent_moves_items"]; !ok || v != false {
				t.Fatalf("agent_moves_items = %v (present %v), want false: %s", v, ok, w.Body.String())
			}
			if v, ok := data["merged_status"]; !ok || v != nil {
				t.Fatalf("merged_status = %v (present %v), want null: %s", v, ok, w.Body.String())
			}
		})
	}
}

func TestWorkflowHandler_Update_AgentSettings(t *testing.T) {
	h, _, info := workflowTestSetup(t)
	r := adminWorkflowRouter(h)

	created := sendWorkflow(r, info, http.MethodPost, "/api/v1/admin/workflows",
		workflowAgentBody(`"agent_moves_items":true,"merged_status":"done"`))
	if created.Code != http.StatusCreated {
		t.Fatalf("setup: expected 201, got %d: %s", created.Code, created.Body.String())
	}
	path := "/api/v1/admin/workflows/" + workflowAgentData(t, created)["id"].(string)

	// A patch that names neither setting keeps both.
	w := sendWorkflow(r, info, http.MethodPatch, path, `{"name":"x"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rename: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	data := workflowAgentData(t, w)
	if data["name"] != "x" || data["agent_moves_items"] != true || data["merged_status"] != "done" {
		t.Fatalf("rename changed a setting: %s", w.Body.String())
	}

	// An empty merged_status clears it and leaves agent_moves_items alone.
	w = sendWorkflow(r, info, http.MethodPatch, path, `{"merged_status":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	data = workflowAgentData(t, w)
	if v, ok := data["merged_status"]; !ok || v != nil {
		t.Fatalf("merged_status = %v (present %v), want null: %s", v, ok, w.Body.String())
	}
	if data["agent_moves_items"] != true {
		t.Fatalf("clearing merged_status changed agent_moves_items: %s", w.Body.String())
	}

	// Setting merged_status again, then turning agent_moves_items off.
	w = sendWorkflow(r, info, http.MethodPatch, path, `{"merged_status":"open"}`)
	if w.Code != http.StatusOK || workflowAgentData(t, w)["merged_status"] != "open" {
		t.Fatalf("set: expected 200 and merged_status open, got %d: %s", w.Code, w.Body.String())
	}
	w = sendWorkflow(r, info, http.MethodPatch, path, `{"agent_moves_items":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("off: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	data = workflowAgentData(t, w)
	if data["agent_moves_items"] != false || data["merged_status"] != "open" {
		t.Fatalf("turning agent_moves_items off changed merged_status: %s", w.Body.String())
	}
}

func TestWorkflowHandler_MergedStatusUnknown(t *testing.T) {
	assertUnknown := func(t *testing.T, w *httptest.ResponseRecorder, status string) {
		t.Helper()
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
		key, params := workflowErrorKey(t, w)
		if key != "workflow_merged_status_unknown" || params["status"] != status {
			t.Fatalf("error_key %q params %v, want workflow_merged_status_unknown for %q: %s", key, params, status, w.Body.String())
		}
	}

	t.Run("create", func(t *testing.T) {
		h, _, info := workflowTestSetup(t)
		w := sendWorkflow(adminWorkflowRouter(h), info, http.MethodPost, "/api/v1/admin/workflows",
			workflowAgentBody(`"merged_status":"nope"`))
		assertUnknown(t, w, "nope")
	})

	// newWorkflow creates a workflow whose merged_status is "done".
	newWorkflow := func(t *testing.T) (chi.Router, *model.AuthInfo, string) {
		t.Helper()
		h, _, info := workflowTestSetup(t)
		r := adminWorkflowRouter(h)
		created := sendWorkflow(r, info, http.MethodPost, "/api/v1/admin/workflows",
			workflowAgentBody(`"merged_status":"done"`))
		if created.Code != http.StatusCreated {
			t.Fatalf("setup: expected 201, got %d: %s", created.Code, created.Body.String())
		}
		return r, info, "/api/v1/admin/workflows/" + workflowAgentData(t, created)["id"].(string)
	}

	t.Run("update names an unknown status", func(t *testing.T) {
		r, info, path := newWorkflow(t)
		w := sendWorkflow(r, info, http.MethodPatch, path, `{"merged_status":"nope"}`)
		assertUnknown(t, w, "nope")
	})

	const withoutDone = `"statuses":[{"name":"open","display_name":"Open","category":"todo","position":0}],"transitions":[]`

	t.Run("update drops the merged status", func(t *testing.T) {
		r, info, path := newWorkflow(t)
		w := sendWorkflow(r, info, http.MethodPatch, path, `{`+withoutDone+`}`)
		assertUnknown(t, w, "done")
	})

	t.Run("update drops the merged status and clears it", func(t *testing.T) {
		r, info, path := newWorkflow(t)
		w := sendWorkflow(r, info, http.MethodPatch, path, `{"merged_status":"",`+withoutDone+`}`)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if v := workflowAgentData(t, w)["merged_status"]; v != nil {
			t.Fatalf("merged_status = %v, want null", v)
		}
	})

	t.Run("update replaces statuses and names one of the new ones", func(t *testing.T) {
		r, info, path := newWorkflow(t)
		w := sendWorkflow(r, info, http.MethodPatch, path, `{"merged_status":"open",`+withoutDone+`}`)
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}
		if v := workflowAgentData(t, w)["merged_status"]; v != "open" {
			t.Fatalf("merged_status = %v, want open", v)
		}
	})
}

func TestWorkflowHandler_Project_AgentSettings(t *testing.T) {
	projectRepo := newMockProjectRepo()
	userRepo := newMockUserRepo()
	workflowRepo := newMockWorkflowRepo()
	projectSvc := service.NewProjectService(projectRepo, newMockProjectMemberRepo(), userRepo, workflowRepo, newMockTypeWorkflowRepo(),
		newMockSystemSettingRepo(), newMockProjectInviteRepo(), noopInboxRepo{}, noopWatcherRepo{}, noopUserSettingRepo{})
	info := &model.AuthInfo{UserID: uuid.New(), Email: "owner@test.com", GlobalRole: model.RoleUser}
	if err := userRepo.Create(context.Background(), &model.User{ID: info.UserID, Email: info.Email, DisplayName: "Owner", IsActive: true}); err != nil {
		t.Fatal(err)
	}
	createTestProject(t, NewProjectHandler(projectSvc, "http://localhost:3000"), info)

	h := NewWorkflowHandler(service.NewWorkflowService(workflowRepo), projectSvc)
	r := chi.NewRouter()
	r.Post("/api/v1/projects/{projectKey}/workflows", h.CreateProjectWorkflow)
	r.Patch("/api/v1/projects/{projectKey}/workflows/{workflowId}", h.UpdateProjectWorkflow)

	w := sendWorkflow(r, info, http.MethodPost, "/api/v1/projects/TEST/workflows",
		workflowAgentBody(`"agent_moves_items":true,"merged_status":"done"`))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: expected 201, got %d: %s", w.Code, w.Body.String())
	}
	data := workflowAgentData(t, w)
	if data["agent_moves_items"] != true || data["merged_status"] != "done" {
		t.Fatalf("create dropped a setting: %s", w.Body.String())
	}
	path := "/api/v1/projects/TEST/workflows/" + data["id"].(string)

	w = sendWorkflow(r, info, http.MethodPatch, path, `{"name":"renamed"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rename: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	data = workflowAgentData(t, w)
	if data["agent_moves_items"] != true || data["merged_status"] != "done" {
		t.Fatalf("rename changed a setting: %s", w.Body.String())
	}

	w = sendWorkflow(r, info, http.MethodPatch, path, `{"agent_moves_items":false,"merged_status":""}`)
	if w.Code != http.StatusOK {
		t.Fatalf("clear: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	data = workflowAgentData(t, w)
	if data["agent_moves_items"] != false || data["merged_status"] != nil {
		t.Fatalf("clear left a setting: %s", w.Body.String())
	}

	w = sendWorkflow(r, info, http.MethodPatch, path, `{"merged_status":"nope"}`)
	if key, _ := workflowErrorKey(t, w); w.Code != http.StatusBadRequest || key != "workflow_merged_status_unknown" {
		t.Fatalf("unknown: expected 400 workflow_merged_status_unknown, got %d %q: %s", w.Code, key, w.Body.String())
	}

	w = sendWorkflow(r, info, http.MethodPost, "/api/v1/projects/TEST/workflows",
		workflowAgentBody(`"merged_status":"nope"`))
	if key, _ := workflowErrorKey(t, w); w.Code != http.StatusBadRequest || key != "workflow_merged_status_unknown" {
		t.Fatalf("create unknown: expected 400 workflow_merged_status_unknown, got %d %q: %s", w.Code, key, w.Body.String())
	}
}
