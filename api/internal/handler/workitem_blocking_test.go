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

// --- Start warning ---

// withWorkflow gives TEST a default workflow with two in-progress statuses
// and every transition allowed.
func (env *workItemTestEnv) withWorkflow(t *testing.T) {
	t.Helper()
	statuses := []model.WorkflowStatus{
		{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
		{Name: "in_progress", DisplayName: "In Progress", Category: model.CategoryInProgress, Position: 1},
		{Name: "review", DisplayName: "Review", Category: model.CategoryInProgress, Position: 2},
		{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 3},
	}
	var transitions []model.WorkflowTransition
	for _, from := range statuses {
		for _, to := range statuses {
			if from.Name != to.Name {
				transitions = append(transitions, model.WorkflowTransition{FromStatus: from.Name, ToStatus: to.Name})
			}
		}
	}
	wf := &model.Workflow{ID: uuid.New(), Name: "Flow", IsDefault: true, Statuses: statuses, Transitions: transitions}
	env.workflowRepo.Create(context.Background(), wf)
	project, err := env.projectRepo.GetByKey(context.Background(), env.projectKey)
	if err != nil {
		t.Fatalf("getting project: %v", err)
	}
	project.DefaultWorkflowID = &wf.ID
	env.projectRepo.Update(context.Background(), project, nil)
}

// patchItem sends PATCH .../items/{itemNumber} and decodes the response.
func (env *workItemTestEnv) patchItem(t *testing.T, itemNumber int, body string) map[string]interface{} {
	t.Helper()
	num := strconv.Itoa(itemNumber)
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/default/projects/TEST/items/"+num, bytes.NewBufferString(body))
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", "TEST")
	rctx.URLParams.Add("itemNumber", num)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, env.info)
	w := httptest.NewRecorder()
	env.handler.Update(w, req.WithContext(ctx))
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH: expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	return resp["data"].(map[string]interface{})
}

func (env *workItemTestEnv) blockedBy(item *model.WorkItem, refs ...model.BlockerRef) {
	if env.relationRepo.openBlockers == nil {
		env.relationRepo.openBlockers = map[uuid.UUID][]model.BlockerRef{}
	}
	env.relationRepo.openBlockers[item.ID] = refs
}

func TestUpdateWorkItem_Handler_WarnsWhenStartingBlocked(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	item := env.addItem(t, env.projectID, "blocked")
	env.blockedBy(item, model.BlockerRef{ID: uuid.New(), ProjectID: env.projectID, DisplayID: "TEST-9", Title: "blocker"})

	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)
	if data["status"] != "in_progress" {
		t.Fatalf("status not changed: %v", data["status"])
	}
	got, _ := json.Marshal(data["warnings"])
	if want := `[{"blockers":["TEST-9"],"code":"blocked_item_started","hidden_blockers":0}]`; string(got) != want {
		t.Fatalf("warnings = %s, want %s", got, want)
	}
}

func TestUpdateWorkItem_Handler_WarningHidesUnreadableBlocker(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	hidden := env.addProject(t, "HIDE", "", nil)
	item := env.addItem(t, env.projectID, "blocked")
	env.blockedBy(item, model.BlockerRef{ID: uuid.New(), ProjectID: hidden.ID, DisplayID: "HIDE-1", Title: "secret"})

	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)
	got, _ := json.Marshal(data["warnings"])
	if want := `[{"blockers":[],"code":"blocked_item_started","hidden_blockers":1}]`; string(got) != want {
		t.Fatalf("warnings = %s, want %s", got, want)
	}
}

func TestUpdateWorkItem_Handler_NoWarningBetweenInProgressStatuses(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	item := env.addItem(t, env.projectID, "blocked")
	env.itemRepo.items[item.ID].Status = "in_progress"
	env.blockedBy(item, model.BlockerRef{ID: uuid.New(), ProjectID: env.projectID, DisplayID: "TEST-9"})

	data := env.patchItem(t, item.ItemNumber, `{"status":"review"}`)
	if _, ok := data["warnings"]; ok {
		t.Fatalf("expected no warnings, got %v", data["warnings"])
	}
}

func TestUpdateWorkItem_Handler_NoWarningWhenUnblocked(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	item := env.addItem(t, env.projectID, "free")

	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress"}`)
	if _, ok := data["warnings"]; ok {
		t.Fatalf("expected no warnings, got %v", data["warnings"])
	}
}

func TestUpdateWorkItem_Handler_WarnsWithOtherFields(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	env.withWorkflow(t)
	item := env.addItem(t, env.projectID, "blocked")
	env.blockedBy(item, model.BlockerRef{ID: uuid.New(), ProjectID: env.projectID, DisplayID: "TEST-9"})

	data := env.patchItem(t, item.ItemNumber, `{"status":"in_progress","title":"renamed"}`)
	if data["title"] != "renamed" {
		t.Fatalf("title not changed: %v", data["title"])
	}
	if ws, ok := data["warnings"].([]interface{}); !ok || len(ws) != 1 {
		t.Fatalf("expected one warning, got %v", data["warnings"])
	}
}

func TestListBlockers_Handler_SplitsReadable(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	hidden := env.addProject(t, "HIDE", "", nil)
	item := env.addItem(t, env.projectID, "blocked")
	env.blockedBy(item,
		model.BlockerRef{ID: uuid.New(), ProjectID: env.projectID, DisplayID: "TEST-9", Title: "visible blocker"},
		model.BlockerRef{ID: uuid.New(), ProjectID: hidden.ID, DisplayID: "HIDE-1", Title: "secret"},
	)

	params := map[string]string{"projectKey": "TEST", "itemNumber": strconv.Itoa(item.ItemNumber)}
	resp := env.getJSON(t, env.handler.ListBlockers, "/api/v1/default/projects/TEST/items/1/blockers", params)
	got, _ := json.Marshal(resp["data"])
	if want := `{"blockers":[{"display_id":"TEST-9","title":"visible blocker"}],"hidden_blockers":1}`; string(got) != want {
		t.Fatalf("data = %s, want %s", got, want)
	}

	// A caller outside the project gets 404, as GET on the item does.
	outsider := *env.info
	outsider.UserID = uuid.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/1/blockers", nil)
	rctx := chi.NewRouteContext()
	for k, v := range params {
		rctx.URLParams.Add(k, v)
	}
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, &outsider)
	w := httptest.NewRecorder()
	env.handler.ListBlockers(w, req.WithContext(ctx))
	if w.Code != http.StatusNotFound {
		t.Fatalf("outsider: expected 404, got %d: %s", w.Code, w.Body.String())
	}
}

// --- Dependency filter ---

func (env *workItemTestEnv) listStatus(t *testing.T, query string) int {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items?"+query, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", "TEST")
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, env.info)
	w := httptest.NewRecorder()
	env.handler.List(w, req.WithContext(ctx))
	return w.Code
}

func TestListWorkItems_Handler_DependencyParam(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())

	for _, v := range []string{"blocked", "ready"} {
		if code := env.listStatus(t, "dependency="+v); code != http.StatusOK {
			t.Fatalf("dependency=%s: expected 200, got %d", v, code)
		}
		if got := env.itemRepo.lastFilter.Dependency; got != v {
			t.Fatalf("dependency=%s reached the repository as %q", v, got)
		}
	}
	if code := env.listStatus(t, "dependency=bogus"); code != http.StatusBadRequest {
		t.Fatalf("dependency=bogus: expected 400, got %d", code)
	}
}

func TestListWorkItems_Handler_DependencyQualifier(t *testing.T) {
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())

	if code := env.listStatus(t, "q=is%3Ablocked+fix"); code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if f := env.itemRepo.lastFilter; f.Dependency != "blocked" || f.Search != "fix" {
		t.Fatalf("is:blocked should set Dependency and leave the rest as search; got %q / %q", f.Dependency, f.Search)
	}

	// An explicit param wins over a qualifier in the search text.
	if code := env.listStatus(t, "dependency=ready&q=is%3Ablocked"); code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if got := env.itemRepo.lastFilter.Dependency; got != "ready" {
		t.Fatalf("explicit dependency=ready should win, got %q", got)
	}
}
