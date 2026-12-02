package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// --- Helpers for blocking-dependency handler tests ---

// addProject adds a project with the given key to env. role "" leaves the
// env's user out of it; namespaceID nil puts it in the same (nil) namespace
// as TEST.
func (env *workItemTestEnv) addProject(t *testing.T, key, role string, namespaceID *uuid.UUID) *model.Project {
	t.Helper()
	p := &model.Project{ID: uuid.New(), Name: key, Key: key, NamespaceID: namespaceID}
	env.projectRepo.Create(context.Background(), p)
	env.itemRepo.projectKeys[p.ID] = key
	if role != "" {
		env.memberRepo.Add(context.Background(), &model.ProjectMember{
			ID: uuid.New(), ProjectID: p.ID, UserID: env.info.UserID, Role: role,
		})
	}
	return p
}

// addItem stores a work item directly in projectID, bypassing permissions.
func (env *workItemTestEnv) addItem(t *testing.T, projectID uuid.UUID, title string) *model.WorkItem {
	t.Helper()
	item := &model.WorkItem{
		ID: uuid.New(), ProjectID: projectID, Type: "task", Title: title,
		Status: "open", Priority: "medium", ReporterID: env.info.UserID,
		Visibility: "internal", CustomFields: map[string]interface{}{},
	}
	if err := env.itemRepo.Create(context.Background(), item); err != nil {
		t.Fatalf("adding item: %v", err)
	}
	return item
}

// postRelation sends POST .../items/{itemNumber}/relations as env's user.
func (env *workItemTestEnv) postRelation(t *testing.T, projectKey string, itemNumber int, target, relType string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"target_display_id":"` + target + `","relation_type":"` + relType + `"}`
	num := strconv.Itoa(itemNumber)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects/"+projectKey+"/items/"+num+"/relations", bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", projectKey)
	rctx.URLParams.Add("itemNumber", num)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, env.info)
	w := httptest.NewRecorder()
	env.handler.CreateRelation(w, req.WithContext(ctx))
	return w
}

func errorBody(t *testing.T, w *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding body %q: %v", w.Body.String(), err)
	}
	if e, ok := resp["error"].(map[string]interface{}); ok {
		return e
	}
	return resp
}

func expectStatusAndKey(t *testing.T, w *httptest.ResponseRecorder, status int, key string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("expected %d, got %d: %s", status, w.Code, w.Body.String())
	}
	if got := errorBody(t, w)["error_key"]; got != key {
		t.Fatalf("expected error_key %q, got %v (%s)", key, got, w.Body.String())
	}
}

// --- Link creation rules ---

func TestCreateRelation_Handler_RejectsReverseSpelling(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	env.addItem(t, env.projectID, "two")

	if w := env.postRelation(t, "TEST", 1, "TEST-2", "blocks"); w.Code != http.StatusCreated {
		t.Fatalf("setup link: %d %s", w.Code, w.Body.String())
	}
	w := env.postRelation(t, "TEST", 2, "TEST-1", "blocked_by")
	expectStatusAndKey(t, w, http.StatusConflict, "relation_already_exists")
}

func TestCreateRelation_Handler_RejectsExactDuplicate(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	env.addItem(t, env.projectID, "two")

	if w := env.postRelation(t, "TEST", 1, "TEST-2", "relates_to"); w.Code != http.StatusCreated {
		t.Fatalf("setup link: %d %s", w.Code, w.Body.String())
	}
	w := env.postRelation(t, "TEST", 1, "TEST-2", "relates_to")
	expectStatusAndKey(t, w, http.StatusConflict, "relation_already_exists")
}

func TestCreateRelation_Handler_RejectsCycle(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	env.addItem(t, env.projectID, "two")
	env.relationRepo.pathExists = true

	w := env.postRelation(t, "TEST", 1, "TEST-2", "blocks")
	expectStatusAndKey(t, w, http.StatusBadRequest, "relation_cycle")
}

func TestCreateRelation_Handler_RejectsTooDeep(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	env.addItem(t, env.projectID, "two")
	env.relationRepo.pathDepthExceeded = true

	w := env.postRelation(t, "TEST", 1, "TEST-2", "blocked_by")
	expectStatusAndKey(t, w, http.StatusBadRequest, "relation_chain_too_deep")
}

func TestCreateRelation_Handler_CycleCheckSkipsRelatesTo(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	env.addItem(t, env.projectID, "two")
	env.relationRepo.pathExists = true

	if w := env.postRelation(t, "TEST", 1, "TEST-2", "relates_to"); w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
}

func TestCreateRelation_Handler_RejectsUnreadableTarget(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	other := env.addProject(t, "OTHER", "", nil)
	env.addItem(t, other.ID, "hidden")

	unreadable := env.postRelation(t, "TEST", 1, "OTHER-1", "blocks")
	missing := env.postRelation(t, "TEST", 1, "NOPE-1", "blocks")
	if unreadable.Code != http.StatusBadRequest || missing.Code != http.StatusBadRequest {
		t.Fatalf("expected 400/400, got %d/%d", unreadable.Code, missing.Code)
	}
	if u, m := errorBody(t, unreadable)["message"], errorBody(t, missing)["message"]; u != m {
		t.Fatalf("unreadable target must look like a missing one: %q vs %q", u, m)
	}
}

func TestCreateRelation_Handler_RejectsOtherNamespace(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	nsID := uuid.New()
	far := env.addProject(t, "FAR", model.ProjectRoleOwner, &nsID)
	env.addItem(t, far.ID, "far away")

	w := env.postRelation(t, "TEST", 1, "FAR-1", "blocks")
	missing := env.postRelation(t, "TEST", 1, "NOPE-1", "blocks")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if a, b := errorBody(t, w)["message"], errorBody(t, missing)["message"]; a != b {
		t.Fatalf("other-namespace target must look like a missing one: %q vs %q", a, b)
	}
}

func TestCreateRelation_Handler_AllowsReadableCrossProject(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	sib := env.addProject(t, "SIB", model.ProjectRoleViewer, nil)
	env.addItem(t, sib.ID, "sibling")

	if w := env.postRelation(t, "TEST", 1, "SIB-1", "blocks"); w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w.Code, w.Body.String())
	}
}

func TestCreateRelation_Handler_RelatesToNeedsReadAccess(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.addItem(t, env.projectID, "one")
	other := env.addProject(t, "OTHER", "", nil)
	env.addItem(t, other.ID, "hidden")

	if w := env.postRelation(t, "TEST", 1, "OTHER-1", "relates_to"); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

// --- Blocked state on read ---

// getJSON sends a GET to the handler method with chi params and decodes the body.
func (env *workItemTestEnv) getJSON(t *testing.T, fn http.HandlerFunc, target string, params map[string]string) map[string]interface{} {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, env.info)
	w := httptest.NewRecorder()
	fn(w, req.WithContext(ctx))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: expected 200, got %d: %s", target, w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	return resp
}

func TestListWorkItems_Handler_BlockerSummary(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	blocked := env.addItem(t, env.projectID, "blocked")
	env.addItem(t, env.projectID, "free")
	env.itemRepo.blockerSummaries = map[uuid.UUID]model.BlockerSummary{blocked.ID: {Open: 2}}

	resp := env.getJSON(t, env.handler.List, "/api/v1/default/projects/TEST/items", map[string]string{"projectKey": "TEST"})
	byTitle := map[string]map[string]interface{}{}
	for _, d := range resp["data"].([]interface{}) {
		item := d.(map[string]interface{})
		byTitle[item["title"].(string)] = item
	}
	for title, want := range map[string]float64{"blocked": 2, "free": 0} {
		summary, ok := byTitle[title]["blocker_summary"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s: blocker_summary missing: %v", title, byTitle[title])
		}
		if summary["open"] != want {
			t.Fatalf("%s: expected blocker_summary.open %v, got %v", title, want, summary["open"])
		}
	}
}

func TestGetWorkItem_Handler_SubItemSummaryBlocked(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	parent := env.addItem(t, env.projectID, "epic")
	env.itemRepo.blockedChildren = map[uuid.UUID]bool{}
	for i := 0; i < 3; i++ {
		child := env.addItem(t, env.projectID, "child")
		env.itemRepo.items[child.ID].ParentID = &parent.ID
		if i < 2 {
			env.itemRepo.blockedChildren[child.ID] = true
		}
	}

	resp := env.getJSON(t, env.handler.Get, "/api/v1/default/projects/TEST/items/1",
		map[string]string{"projectKey": "TEST", "itemNumber": strconv.Itoa(parent.ItemNumber)})
	summary := resp["data"].(map[string]interface{})["sub_item_summary"].(map[string]interface{})
	if summary["total"] != float64(3) || summary["completed"] != float64(0) || summary["blocked"] != float64(2) {
		t.Fatalf("expected sub_item_summary {total:3 completed:0 blocked:2}, got %v", summary)
	}
}
