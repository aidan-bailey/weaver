package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// listIncludeBody is the project list response with the include=relations keys.
type listIncludeBody struct {
	Data         []map[string]interface{} `json:"data"`
	Relations    []map[string]interface{} `json:"relations"`
	RelatedItems []map[string]interface{} `json:"related_items"`
	Error        struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// includeEnv is a project list env with items a and b in TEST.
type includeEnv struct {
	*workItemTestEnv
	a, b *model.WorkItem
}

func newIncludeEnv(t *testing.T) *includeEnv {
	t.Helper()
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	e := &includeEnv{workItemTestEnv: env}
	e.a = e.addItem(env.projectID, "TEST", 1)
	e.b = e.addItem(env.projectID, "TEST", 2)
	return e
}

// addItem stores an item and registers its end for the relation lookup.
func (e *includeEnv) addItem(projectID uuid.UUID, key string, number int) *model.WorkItem {
	item := &model.WorkItem{
		ID: uuid.New(), ProjectID: projectID, ItemNumber: number,
		Type: "task", Title: key + " item", Status: "open", Priority: "medium",
	}
	e.itemRepo.items[item.ID] = item
	if e.relationRepo.ends == nil {
		e.relationRepo.ends = map[uuid.UUID]model.RelationItem{}
	}
	e.relationRepo.ends[item.ID] = model.RelationItem{
		ID: item.ID, ProjectID: projectID, ProjectKey: key, NamespaceSlug: "default",
		ItemNumber: number, Type: item.Type, Title: item.Title, Status: item.Status,
		StatusCategory: model.CategoryTodo,
	}
	return item
}

func (e *includeEnv) relate(source, target *model.WorkItem, relType string) *model.WorkItemRelation {
	rel := &model.WorkItemRelation{ID: uuid.New(), SourceID: source.ID, TargetID: target.ID, RelationType: relType}
	e.relationRepo.relations[rel.ID] = rel
	return rel
}

// otherProject adds project OTHER; the caller is a member with role, or none when role is "".
func (e *includeEnv) otherProject(role string) uuid.UUID {
	p := &model.Project{ID: uuid.New(), Name: "Other", Key: "OTHER"}
	_ = e.projectRepo.Create(context.Background(), p)
	e.itemRepo.projectKeys[p.ID] = p.Key
	if role != "" {
		_ = e.memberRepo.Add(context.Background(), &model.ProjectMember{
			ID: uuid.New(), ProjectID: p.ID, UserID: e.info.UserID, Role: role,
		})
	}
	return p.ID
}

// list sends GET …/items<query> through a chi route context with the projectKey.
func (e *includeEnv) list(t *testing.T, query string) (*httptest.ResponseRecorder, listIncludeBody) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items"+query, nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("projectKey", e.projectKey)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	ctx = model.ContextWithAuthInfo(ctx, e.info)
	w := httptest.NewRecorder()
	e.handler.List(w, req.WithContext(ctx))

	var body listIncludeBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	return w, body
}

func rawKeys(t *testing.T, w *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	return raw
}

func TestListWorkItems_WithoutInclude_NoRelationKeys(t *testing.T) {
	e := newIncludeEnv(t)
	e.relate(e.a, e.b, model.RelationBlocks)
	e.itemRepo.categories = map[uuid.UUID]string{e.a.ID: model.CategoryInProgress}

	w, body := e.list(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	raw := rawKeys(t, w)
	for _, k := range []string{"relations", "related_items"} {
		if _, ok := raw[k]; ok {
			t.Errorf("response has %q without include", k)
		}
	}
	if len(body.Data) != 2 {
		t.Fatalf("data rows = %d, want 2", len(body.Data))
	}
	for _, row := range body.Data {
		if _, ok := row["status_category"]; ok {
			t.Errorf("row has status_category without include: %v", row)
		}
	}
}

func TestListWorkItems_IncludeRelations_BothOnPage(t *testing.T) {
	e := newIncludeEnv(t)
	rel := e.relate(e.a, e.b, model.RelationBlocks)

	w, body := e.list(t, "?include=relations")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	want := map[string]interface{}{
		"id": rel.ID.String(), "source_id": e.a.ID.String(), "target_id": e.b.ID.String(), "relation_type": "blocks",
	}
	if len(body.Relations) != 1 {
		t.Fatalf("relations = %v, want one edge", body.Relations)
	}
	if len(body.Relations[0]) != len(want) {
		t.Errorf("edge has keys %v, want exactly %v", body.Relations[0], want)
	}
	for k, v := range want {
		if body.Relations[0][k] != v {
			t.Errorf("edge[%q] = %v, want %v", k, body.Relations[0][k], v)
		}
	}
	// related_items is present and an empty array, not null.
	if got := string(rawKeys(t, w)["related_items"]); got != "[]" {
		t.Errorf("related_items = %s, want []", got)
	}
}

func TestListWorkItems_IncludeRelations_RelatedItemInReadableProject(t *testing.T) {
	e := newIncludeEnv(t)
	otherID := e.otherProject(model.ProjectRoleViewer)
	c := e.addItem(otherID, "OTHER", 1)
	e.relate(e.a, c, model.RelationRelatesTo)

	w, body := e.list(t, "?include=relations")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if len(body.Relations) != 1 {
		t.Fatalf("relations = %v, want one edge", body.Relations)
	}
	if len(body.RelatedItems) != 1 {
		t.Fatalf("related_items = %v, want one item", body.RelatedItems)
	}
	want := map[string]interface{}{
		"id": c.ID.String(), "display_id": "OTHER-1", "project_key": "OTHER", "item_number": float64(1),
		"namespace_slug": "default", "type": "task", "title": "OTHER item", "status": "open",
		"status_category": "todo",
	}
	got := body.RelatedItems[0]
	if len(got) != len(want) {
		t.Errorf("related item has keys %v, want exactly %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("related_items[0][%q] = %v, want %v", k, got[k], v)
		}
	}
}

func TestListWorkItems_IncludeRelations_UnreadableEndLeftOut(t *testing.T) {
	e := newIncludeEnv(t)
	otherID := e.otherProject("") // the caller is not a member of OTHER
	c := e.addItem(otherID, "OTHER", 1)
	e.relate(e.a, c, model.RelationRelatesTo)

	w, _ := e.list(t, "?include=relations")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	raw := rawKeys(t, w)
	for _, k := range []string{"relations", "related_items"} {
		if got := string(raw[k]); got != "[]" {
			t.Errorf("%s = %s, want []", k, got)
		}
	}
}

func TestListWorkItems_IncludeRelations_FillsStatusCategory(t *testing.T) {
	e := newIncludeEnv(t)
	delete(e.itemRepo.items, e.b.ID)
	e.itemRepo.categories = map[uuid.UUID]string{e.a.ID: model.CategoryInProgress}

	w, body := e.list(t, "?include=relations")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if len(body.Data) != 1 {
		t.Fatalf("data rows = %d, want 1", len(body.Data))
	}
	if got := body.Data[0]["status_category"]; got != "in_progress" {
		t.Errorf("data[0].status_category = %v, want in_progress", got)
	}
}

func TestListWorkItems_IncludeRelations_LookupFailure500(t *testing.T) {
	e := newIncludeEnv(t)
	e.relationRepo.listTouchingErr = context.DeadlineExceeded

	w, _ := e.list(t, "?include=relations")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
}

func TestListWorkItems_InvalidInclude400(t *testing.T) {
	e := newIncludeEnv(t)
	for _, query := range []string{"?include=children", "?include=relations,children"} {
		w, body := e.list(t, query)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400: %s", query, w.Code, w.Body.String())
		}
		if body.Error.Code != CodeValidationError {
			t.Errorf("%s: error code = %q, want %q", query, body.Error.Code, CodeValidationError)
		}
		if body.Error.Message != "invalid include parameter: use relations" {
			t.Errorf("%s: message = %q", query, body.Error.Message)
		}
	}
}

func TestListWorkItems_EmptyInclude_IsNoInclude(t *testing.T) {
	e := newIncludeEnv(t)
	w, _ := e.list(t, "?include=")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if _, ok := rawKeys(t, w)["relations"]; ok {
		t.Error("an empty include added the relations key")
	}
}
