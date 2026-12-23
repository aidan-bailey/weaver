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
	"github.com/aidan-bailey/weaver/internal/service"
)

type subItemHandlerEnv struct {
	router     chi.Router
	handler    *WorkItemHandler
	svc        *service.WorkItemService
	itemRepo   *mockWorkItemRepo
	projRepo   *mockProjectRepo
	memberRepo *mockProjectMemberRepo
	wfRepo     *mockWorkflowRepo
	watcher    *mockWatcherRepo
	info       *model.AuthInfo
	project    *model.Project
	users      *mockAdminUserRepo
}

func newSubItemHandlerEnv(t *testing.T) *subItemHandlerEnv {
	t.Helper()

	projRepo := newMockProjectRepo()
	memberRepo := newMockProjectMemberRepo()
	itemRepo := newMockWorkItemRepo()
	eventRepo := newMockWorkItemEventRepo()
	commentRepo := newMockCommentRepo()
	relationRepo := newMockRelationRepo()
	wfRepo := newMockWorkflowRepo()
	typeWfRepo := newMockTypeWorkflowRepo()
	queueRepo := newMockQueueRepo()
	milestoneRepo := newMockMilestoneRepo()
	attachRepo := newMockAttachmentRepo()
	timeEntryRepo := newMockTimeEntryRepo()
	slaRepo := newMockSLARepo()
	store := newMockStorage()
	watcherRepo := newMockWatcherRepo()

	slaSvc := service.NewSLAService(slaRepo, projRepo, memberRepo, wfRepo)
	users := newMockAdminUserRepo()
	svc := service.NewWorkItemService(
		service.WithWorkItemRepos(itemRepo, eventRepo, commentRepo, relationRepo, attachRepo, timeEntryRepo, watcherRepo),
		service.WithProjectContext(projRepo, memberRepo, wfRepo, typeWfRepo, queueRepo, milestoneRepo, users),
		service.WithSLA(slaRepo, slaSvc),
		service.WithStorage(store, 50*1024*1024),
	)
	h := NewWorkItemHandler(svc, slaSvc, 50*1024*1024, "https://weaver.test")

	wf := &model.Workflow{
		ID:        uuid.New(),
		Name:      "Default",
		IsDefault: true,
		Statuses: []model.WorkflowStatus{
			{Name: "open", DisplayName: "Open", Category: model.CategoryTodo, Position: 0},
			{Name: "in_progress", DisplayName: "In Progress", Category: model.CategoryInProgress, Position: 1},
			{Name: "done", DisplayName: "Done", Category: model.CategoryDone, Position: 2},
			{Name: "cancelled", DisplayName: "Cancelled", Category: model.CategoryCancelled, Position: 3},
		},
		Transitions: []model.WorkflowTransition{
			{FromStatus: "open", ToStatus: "in_progress"},
			{FromStatus: "open", ToStatus: "done"},
			{FromStatus: "in_progress", ToStatus: "done"},
			{FromStatus: "open", ToStatus: "cancelled"},
		},
	}
	if err := wfRepo.Create(context.Background(), wf); err != nil {
		t.Fatalf("setup workflow: %v", err)
	}

	nsID := uuid.New()
	proj := &model.Project{
		ID:                uuid.New(),
		NamespaceID:       &nsID,
		Name:              "Test Project",
		Key:               "TEST",
		DefaultWorkflowID: &wf.ID,
	}
	if err := projRepo.Create(context.Background(), proj); err != nil {
		t.Fatalf("setup project: %v", err)
	}
	itemRepo.projectKeys[proj.ID] = proj.Key

	info := &model.AuthInfo{
		UserID:     uuid.New(),
		Email:      "owner@test.com",
		GlobalRole: model.RoleUser,
	}
	if err := memberRepo.Add(context.Background(), &model.ProjectMember{
		ID:        uuid.New(),
		ProjectID: proj.ID,
		UserID:    info.UserID,
		Role:      model.ProjectRoleOwner,
	}); err != nil {
		t.Fatalf("setup member: %v", err)
	}

	r := chi.NewRouter()
	r.Route("/api/v1/{namespace}/"+PathProjects+"/{projectKey}/"+PathItems, func(r chi.Router) {
		r.Get("/", h.List)
		r.Post("/", h.Create)
		r.Route("/{itemNumber}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Patch("/", h.Update)
			r.Post("/"+PathRelations, h.CreateRelation)
			r.Route("/"+PathSubItems, func(r chi.Router) {
				r.Get("/", h.ListSubItems)
				r.Post("/", h.AddSubItem)
				r.Post("/from-checkbox", h.CreateSubItemFromCheckbox)
				r.Patch("/reorder", h.ReorderSubItems)
				r.Delete("/{childId}", h.UnlinkSubItem)
			})
		})
	})
	r.Get("/api/v1/user/watchlist", h.ListWatchedItemIDs)

	return &subItemHandlerEnv{
		router:     r,
		handler:    h,
		svc:        svc,
		itemRepo:   itemRepo,
		projRepo:   projRepo,
		memberRepo: memberRepo,
		wfRepo:     wfRepo,
		watcher:    watcherRepo,
		info:       info,
		project:    proj,
		users:      users,
	}
}

func (e *subItemHandlerEnv) do(t *testing.T, method, path, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	t.Helper()
	var buf *bytes.Buffer
	if body != "" {
		buf = bytes.NewBufferString(body)
	} else {
		buf = &bytes.Buffer{}
	}
	req := httptest.NewRequest(method, path, buf)
	req.Header.Set("Content-Type", "application/json")
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

func (e *subItemHandlerEnv) createItem(t *testing.T, projectKey, title string, desc *string) *model.WorkItem {
	t.Helper()
	item, err := e.svc.Create(context.Background(), e.info, projectKey, service.CreateWorkItemInput{
		Type:        model.WorkItemTypeTask,
		Title:       title,
		Description: desc,
	})
	if err != nil {
		t.Fatalf("create item %q: %v", title, err)
	}
	return item
}

func decodeJSONMap(t *testing.T, w *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var out map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode json %q: %v", w.Body.String(), err)
	}
	return out
}

func TestSubItemHandler_List(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	parent := env.createItem(t, "TEST", "Parent item", nil)

	// Empty list returns [] and meta {total: 0, completed: 0}
	w := env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(parent.ItemNumber)+"/sub-items", "", env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	body := decodeJSONMap(t, w)
	data, ok := body["data"].([]interface{})
	if !ok || len(data) != 0 {
		t.Fatalf("expected empty data array, got %T %v", body["data"], body["data"])
	}
	meta := body["meta"].(map[string]interface{})
	if meta["total"].(float64) != 0 || meta["completed"].(float64) != 0 {
		t.Fatalf("expected meta {0, 0}, got %v", meta)
	}

	// Create two sub-items and mark one done
	child1, err := env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: "First child"})
	if err != nil {
		t.Fatalf("create sub-item 1: %v", err)
	}
	_, err = env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: "Second child"})
	if err != nil {
		t.Fatalf("create sub-item 2: %v", err)
	}
	doneStatus := "done"
	if _, err := env.svc.Update(context.Background(), env.info, "TEST", child1.ItemNumber, service.UpdateWorkItemInput{Status: &doneStatus}); err != nil {
		t.Fatalf("mark child1 done: %v", err)
	}

	w = env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(parent.ItemNumber)+"/sub-items", "", env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	body = decodeJSONMap(t, w)
	data = body["data"].([]interface{})
	if len(data) != 2 {
		t.Fatalf("expected 2 sub-items, got %d", len(data))
	}
	meta = body["meta"].(map[string]interface{})
	if meta["total"].(float64) != 2 || meta["completed"].(float64) != 1 {
		t.Fatalf("expected meta {total: 2, completed: 1}, got %v", meta)
	}
}

// TestSubItemHandler_List_BlockerSummary pins blocker_summary on each child row,
// which the sub-item list needs to show a blocked child's badge (ADEVT-408).
func TestSubItemHandler_List_BlockerSummary(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	parent := env.createItem(t, "TEST", "Parent item", nil)
	blocked, err := env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: "Blocked child"})
	if err != nil {
		t.Fatalf("create blocked child: %v", err)
	}
	if _, err := env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: "Free child"}); err != nil {
		t.Fatalf("create free child: %v", err)
	}
	env.itemRepo.blockerSummaries = map[uuid.UUID]model.BlockerSummary{blocked.ID: {Open: 2}}

	w := env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(parent.ItemNumber)+"/sub-items", "", env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	byTitle := map[string]map[string]interface{}{}
	for _, d := range decodeJSONMap(t, w)["data"].([]interface{}) {
		child := d.(map[string]interface{})
		byTitle[child["title"].(string)] = child
	}
	for title, want := range map[string]float64{"Blocked child": 2, "Free child": 0} {
		summary, ok := byTitle[title]["blocker_summary"].(map[string]interface{})
		if !ok {
			t.Fatalf("%s: blocker_summary missing: %v", title, byTitle[title])
		}
		if summary["open"] != want {
			t.Fatalf("%s: expected blocker_summary.open %v, got %v", title, want, summary["open"])
		}
	}
}

func TestSubItemHandler_CreateAndLink(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	parent := env.createItem(t, "TEST", "Parent", nil)
	otherParent := env.createItem(t, "TEST", "Other Parent", nil)
	existingChild := env.createItem(t, "TEST", "Existing Child", nil)

	subItemsURL := "/api/v1/default/projects/TEST/items/" + strconv.Itoa(parent.ItemNumber) + "/sub-items"

	// Create mode -> 201
	w := env.do(t, http.MethodPost, subItemsURL, `{"title":"Created sub-item","type":"task","priority":"high"}`, env.info)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for create mode, got %d: %s", w.Code, w.Body.String())
	}
	resp := decodeJSONMap(t, w)
	created := resp["data"].(map[string]interface{})
	if created["title"] != "Created sub-item" || created["priority"] != "high" {
		t.Fatalf("unexpected created sub-item: %v", created)
	}

	// Link mode -> 200
	w = env.do(t, http.MethodPost, subItemsURL, `{"child_display_id":"`+existingChild.DisplayID+`"}`, env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for link mode, got %d: %s", w.Code, w.Body.String())
	}
	resp = decodeJSONMap(t, w)
	linked := resp["data"].(map[string]interface{})
	if linked["display_id"] != existingChild.DisplayID {
		t.Fatalf("expected display_id %s, got %v", existingChild.DisplayID, linked["display_id"])
	}

	// Both title and child_display_id -> 400
	w = env.do(t, http.MethodPost, subItemsURL, `{"title":"Oops","child_display_id":"`+existingChild.DisplayID+`"}`, env.info)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when both provided, got %d: %s", w.Code, w.Body.String())
	}

	// Neither title nor child_display_id -> 400
	w = env.do(t, http.MethodPost, subItemsURL, `{}`, env.info)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when neither provided, got %d: %s", w.Code, w.Body.String())
	}

	// Already has visible parent -> 409 sub_item_already_has_parent with params.parent
	otherURL := "/api/v1/default/projects/TEST/items/" + strconv.Itoa(otherParent.ItemNumber) + "/sub-items"
	w = env.do(t, http.MethodPost, otherURL, `{"child_display_id":"`+existingChild.DisplayID+`"}`, env.info)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for already-has-parent, got %d: %s", w.Code, w.Body.String())
	}
	errObj := decodeJSONMap(t, w)["error"].(map[string]interface{})
	if errObj["error_key"] != "sub_item_already_has_parent" {
		t.Fatalf("expected error_key sub_item_already_has_parent, got %v", errObj["error_key"])
	}
	params := errObj["params"].(map[string]interface{})
	if params["parent"] != parent.DisplayID {
		t.Fatalf("expected params.parent == %s, got %v", parent.DisplayID, params["parent"])
	}

	// Hidden parent (Review Focus #3): caller lacks read access on existing parent's project
	secretProj := &model.Project{
		ID:                uuid.New(),
		NamespaceID:       env.project.NamespaceID,
		Name:              "Secret Project",
		Key:               "SEC",
		DefaultWorkflowID: env.project.DefaultWorkflowID,
	}
	if err := env.projRepo.Create(context.Background(), secretProj); err != nil {
		t.Fatalf("create secret project: %v", err)
	}
	env.itemRepo.projectKeys[secretProj.ID] = secretProj.Key

	secretAdmin := &model.AuthInfo{UserID: uuid.New(), Email: "sec@test.com", GlobalRole: model.RoleUser}
	if err := env.memberRepo.Add(context.Background(), &model.ProjectMember{
		ID: uuid.New(), ProjectID: secretProj.ID, UserID: secretAdmin.UserID, Role: model.ProjectRoleOwner,
	}); err != nil {
		t.Fatalf("add secret owner: %v", err)
	}
	secretParent := &model.WorkItem{
		ID:         uuid.New(),
		ProjectID:  secretProj.ID,
		ItemNumber: 1,
		DisplayID:  "SEC-1",
		Type:       model.WorkItemTypeTask,
		Title:      "Secret parent",
		Status:     "open",
		Priority:   model.PriorityMedium,
		ReporterID: secretAdmin.UserID,
	}
	if err := env.itemRepo.Create(context.Background(), secretParent); err != nil {
		t.Fatalf("create secret parent: %v", err)
	}
	secretChild := env.createItem(t, "TEST", "Cross-project child", nil)
	if err := env.itemRepo.SetParent(context.Background(), secretChild.ID, &secretParent.ID, 0); err != nil {
		t.Fatalf("set hidden parent: %v", err)
	}

	w = env.do(t, http.MethodPost, otherURL, `{"child_display_id":"`+secretChild.DisplayID+`"}`, env.info)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for hidden parent, got %d: %s", w.Code, w.Body.String())
	}
	errObj = decodeJSONMap(t, w)["error"].(map[string]interface{})
	if errObj["error_key"] != "sub_item_already_has_hidden_parent" {
		t.Fatalf("expected error_key sub_item_already_has_hidden_parent, got %v", errObj["error_key"])
	}
	if _, hasParams := errObj["params"]; hasParams {
		t.Fatalf("expected no params for hidden parent, got %v", errObj["params"])
	}
}

func TestSubItemHandler_FromCheckbox(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	desc := "Intro\n- [ ] Write handler tests\n- [x] Already done"
	parent := env.createItem(t, "TEST", "Checklist parent", &desc)

	url := "/api/v1/default/projects/TEST/items/" + strconv.Itoa(parent.ItemNumber) + "/sub-items/from-checkbox"

	// Stale description (Review Focus #4) -> 409 description_changed
	w := env.do(t, http.MethodPost, url, `{"line_number":2,"expected_line":"- [ ] Outdated text"}`, env.info)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale description, got %d: %s", w.Code, w.Body.String())
	}
	errObj := decodeJSONMap(t, w)["error"].(map[string]interface{})
	if errObj["error_key"] != "description_changed" {
		t.Fatalf("expected error_key description_changed, got %v", errObj["error_key"])
	}

	// Checked checkbox -> 400 checkbox_already_checked
	w = env.do(t, http.MethodPost, url, `{"line_number":3,"expected_line":"- [x] Already done"}`, env.info)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for checked box, got %d: %s", w.Code, w.Body.String())
	}
	errObj = decodeJSONMap(t, w)["error"].(map[string]interface{})
	if errObj["error_key"] != "checkbox_already_checked" {
		t.Fatalf("expected error_key checkbox_already_checked, got %v", errObj["error_key"])
	}

	// Success -> 201 with sub_item and rewritten description
	w = env.do(t, http.MethodPost, url, `{"line_number":2,"expected_line":"- [ ] Write handler tests","type":"task"}`, env.info)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 for checkbox conversion, got %d: %s", w.Code, w.Body.String())
	}
	data := decodeJSONMap(t, w)["data"].(map[string]interface{})
	subItem := data["sub_item"].(map[string]interface{})
	if subItem["title"] != "Write handler tests" {
		t.Fatalf("expected title 'Write handler tests', got %v", subItem["title"])
	}
	wantDesc := "Intro\n- [ ] " + subItem["display_id"].(string) + "\n- [x] Already done"
	if data["description"] != wantDesc {
		t.Fatalf("expected description %q, got %v", wantDesc, data["description"])
	}
}

func TestSubItemHandler_ReorderAndUnlink(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	parent := env.createItem(t, "TEST", "Parent", nil)
	c1, err := env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: "One"})
	if err != nil {
		t.Fatalf("create sub-item 1: %v", err)
	}
	c2, err := env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: "Two"})
	if err != nil {
		t.Fatalf("create sub-item 2: %v", err)
	}

	baseURL := "/api/v1/default/projects/TEST/items/" + strconv.Itoa(parent.ItemNumber) + "/sub-items"

	// Invalid UUID in reorder -> 400
	w := env.do(t, http.MethodPatch, baseURL+"/reorder", `{"ordered_ids":["not-a-uuid"]}`, env.info)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid reorder UUID, got %d: %s", w.Code, w.Body.String())
	}

	// Valid reorder -> 200 {ok: true}
	w = env.do(t, http.MethodPatch, baseURL+"/reorder", `{"ordered_ids":["`+c2.ID.String()+`","`+c1.ID.String()+`"]}`, env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for reorder, got %d: %s", w.Code, w.Body.String())
	}
	data := decodeJSONMap(t, w)["data"].(map[string]interface{})
	if data["ok"] != true {
		t.Fatalf("expected ok: true, got %v", data)
	}

	// Invalid UUID in unlink -> 400
	w = env.do(t, http.MethodDelete, baseURL+"/not-a-uuid", "", env.info)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid childId, got %d: %s", w.Code, w.Body.String())
	}

	// Valid unlink -> 204
	w = env.do(t, http.MethodDelete, baseURL+"/"+c1.ID.String(), "", env.info)
	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for unlink, got %d: %s", w.Code, w.Body.String())
	}
}

func TestWorkItemHandler_Update_IncompleteSubItemsReturns409(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	parent := env.createItem(t, "TEST", "Parent", nil)
	if _, err := env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: "Open child"}); err != nil {
		t.Fatalf("create sub-item: %v", err)
	}

	w := env.do(t, http.MethodPatch, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(parent.ItemNumber), `{"status":"done"}`, env.info)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", w.Code, w.Body.String())
	}
	errObj := decodeJSONMap(t, w)["error"].(map[string]interface{})
	if errObj["error_key"] != "sub_items_incomplete" {
		t.Fatalf("expected error_key sub_items_incomplete, got %v", errObj["error_key"])
	}
	params := errObj["params"].(map[string]interface{})
	if params["count"] != "1" {
		t.Fatalf("expected params.count == \"1\", got %v", params["count"])
	}
}

func TestWorkItemHandler_List_HierarchyParamsAndEnrichedFields(t *testing.T) {
	env := newSubItemHandlerEnv(t)

	// Create another project PROJ in the same namespace with PROJ-12 for parent display ID resolution.
	proj2 := &model.Project{
		ID:                uuid.New(),
		NamespaceID:       env.project.NamespaceID,
		Name:              "Proj",
		Key:               "PROJ",
		DefaultWorkflowID: env.project.DefaultWorkflowID,
	}
	if err := env.projRepo.Create(context.Background(), proj2); err != nil {
		t.Fatalf("create proj2: %v", err)
	}
	env.itemRepo.projectKeys[proj2.ID] = proj2.Key
	if err := env.memberRepo.Add(context.Background(), &model.ProjectMember{
		ID: uuid.New(), ProjectID: proj2.ID, UserID: env.info.UserID, Role: model.ProjectRoleOwner,
	}); err != nil {
		t.Fatalf("add member to proj2: %v", err)
	}
	proj12 := &model.WorkItem{
		ID:         uuid.New(),
		ProjectID:  proj2.ID,
		ItemNumber: 12,
		DisplayID:  "PROJ-12",
		Type:       model.WorkItemTypeTask,
		Title:      "Proj parent",
		Status:     "open",
		Priority:   model.PriorityMedium,
		ReporterID: env.info.UserID,
	}
	env.itemRepo.items[proj12.ID] = proj12
	env.itemRepo.byProjectNum[wiKey(proj2.ID, 12)] = proj12

	parent := env.createItem(t, "TEST", "Parent item", nil)
	child, err := env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: "Child item"})
	if err != nil {
		t.Fatalf("create sub-item: %v", err)
	}

	// 1. has_parent=false&has_sub_items=true reaches lastFilter + enriched fields in list response
	w := env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items?has_parent=false&has_sub_items=true", "", env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if env.itemRepo.lastFilter == nil || env.itemRepo.lastFilter.HasParent == nil || *env.itemRepo.lastFilter.HasParent != false {
		t.Fatalf("expected HasParent == false in lastFilter, got %+v", env.itemRepo.lastFilter)
	}
	if env.itemRepo.lastFilter.HasSubItems == nil || *env.itemRepo.lastFilter.HasSubItems != true {
		t.Fatalf("expected HasSubItems == true in lastFilter, got %+v", env.itemRepo.lastFilter)
	}

	listData := decodeJSONMap(t, w)["data"].([]interface{})
	var gotParent, gotChild map[string]interface{}
	for _, raw := range listData {
		m := raw.(map[string]interface{})
		switch m["id"] {
		case parent.ID.String():
			gotParent = m
		case child.ID.String():
			gotChild = m
		}
	}
	if gotParent == nil || gotChild == nil {
		t.Fatalf("expected both parent and child in list response, got %v", listData)
	}
	subSummary := gotParent["sub_item_summary"].(map[string]interface{})
	if subSummary["total"].(float64) != 1 || subSummary["completed"].(float64) != 0 {
		t.Fatalf("expected parent sub_item_summary {1, 0}, got %v", subSummary)
	}
	if gotChild["parent_id"] != parent.ID.String() {
		t.Fatalf("expected child parent_id %s, got %v", parent.ID.String(), gotChild["parent_id"])
	}
	parentSummary := gotChild["parent"].(map[string]interface{})
	if parentSummary["display_id"] != parent.DisplayID || parentSummary["title"] != "Parent item" {
		t.Fatalf("unexpected child parent summary: %v", parentSummary)
	}

	// 2. parent=PROJ-12 reaches lastFilter
	w = env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items?parent=PROJ-12", "", env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for parent=PROJ-12, got %d: %s", w.Code, w.Body.String())
	}
	if env.itemRepo.lastFilter.ParentDisplayID != "PROJ-12" {
		t.Fatalf("expected ParentDisplayID PROJ-12, got %q", env.itemRepo.lastFilter.ParentDisplayID)
	}
	if env.itemRepo.lastFilter.ParentID == nil || *env.itemRepo.lastFilter.ParentID != proj12.ID {
		t.Fatalf("expected resolved ParentID %s, got %v", proj12.ID, env.itemRepo.lastFilter.ParentID)
	}

	// 3. Invalid query params return 400
	for _, qs := range []string{"?has_parent=nope", "?has_sub_items=1", "?parent=invalid", "?parent=PROJ-0"} {
		w = env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items"+qs, "", env.info)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d: %s", qs, w.Code, w.Body.String())
		}
	}

	// 4. Get single item includes enriched fields
	w = env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(child.ItemNumber), "", env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on Get, got %d: %s", w.Code, w.Body.String())
	}
	gotGet := decodeJSONMap(t, w)["data"].(map[string]interface{})
	if gotGet["parent_id"] != parent.ID.String() || gotGet["parent"] == nil {
		t.Fatalf("expected enriched parent on Get, got %v", gotGet)
	}

	// 5. ListWatchedItemIDs?mode=list includes enriched fields
	if err := env.watcher.Create(context.Background(), &model.WorkItemWatcher{
		ID: uuid.New(), WorkItemID: child.ID, UserID: env.info.UserID, AddedBy: env.info.UserID,
	}); err != nil {
		t.Fatalf("watch child: %v", err)
	}
	w = env.do(t, http.MethodGet, "/api/v1/user/watchlist?mode=list&project=TEST", "", env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 on watchlist, got %d: %s", w.Code, w.Body.String())
	}
	watched := decodeJSONMap(t, w)["data"].([]interface{})
	if len(watched) != 1 {
		t.Fatalf("expected 1 watched item, got %d", len(watched))
	}
	watchedItem := watched[0].(map[string]interface{})
	if watchedItem["parent_id"] != parent.ID.String() || watchedItem["parent"] == nil {
		t.Fatalf("expected enriched parent on watched list, got %v", watchedItem)
	}
}

func TestWorkItemHandler_CreateRelation_ParentChildReturns400(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	item1 := env.createItem(t, "TEST", "Item 1", nil)
	item2 := env.createItem(t, "TEST", "Item 2", nil)

	w := env.do(t, http.MethodPost, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(item1.ItemNumber)+"/relations",
		`{"target_display_id":"`+item2.DisplayID+`","relation_type":"parent_of"}`, env.info)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	errObj := decodeJSONMap(t, w)["error"].(map[string]interface{})
	if errObj["error_key"] != "relation_type_use_sub_items" {
		t.Fatalf("expected error_key relation_type_use_sub_items, got %v", errObj["error_key"])
	}
}

func TestSubItemHandler_ValidationAndAuthErrors(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	parent := env.createItem(t, "TEST", "Parent", nil)
	baseURL := "/api/v1/default/projects/TEST/items/" + strconv.Itoa(parent.ItemNumber) + "/sub-items"

	// Unauthenticated -> 401 across endpoints
	for _, tc := range []struct {
		method, url string
	}{
		{http.MethodGet, baseURL},
		{http.MethodPost, baseURL},
		{http.MethodPost, baseURL + "/from-checkbox"},
		{http.MethodPatch, baseURL + "/reorder"},
		{http.MethodDelete, baseURL + "/" + uuid.NewString()},
	} {
		w := env.do(t, tc.method, tc.url, "", nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s unauth: expected 401, got %d", tc.method, tc.url, w.Code)
		}
	}

	// Invalid itemNumber -> 400
	w := env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items/abc/sub-items", "", env.info)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid itemNumber, got %d", w.Code)
	}

	// Malformed JSON and invalid fields -> 400
	for _, tc := range []struct {
		method, url, body string
	}{
		{http.MethodPost, baseURL, "{"},
		{http.MethodPost, baseURL, `{"title":"Bad assignee","assignee_id":"not-uuid"}`},
		{http.MethodPost, baseURL + "/from-checkbox", "{"},
		{http.MethodPost, baseURL + "/from-checkbox", `{"line_number":0,"expected_line":"- [ ] a"}`},
		{http.MethodPost, baseURL + "/from-checkbox", `{"line_number":1,"expected_line":""}`},
		{http.MethodPatch, baseURL + "/reorder", "{"},
	} {
		w := env.do(t, tc.method, tc.url, tc.body, env.info)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s %s body=%s: expected 400, got %d: %s", tc.method, tc.url, tc.body, w.Code, w.Body.String())
		}
	}

	// Missing work item -> 404
	missingBase := "/api/v1/default/projects/TEST/items/9999/sub-items"
	for _, tc := range []struct {
		method, url, body string
	}{
		{http.MethodGet, missingBase, ""},
		{http.MethodPost, missingBase, `{"title":"Child"}`},
		{http.MethodPost, missingBase + "/from-checkbox", `{"line_number":1,"expected_line":"- [ ] x"}`},
		{http.MethodPatch, missingBase + "/reorder", `{"ordered_ids":[]}`},
		{http.MethodDelete, missingBase + "/" + uuid.NewString(), ""},
	} {
		w := env.do(t, tc.method, tc.url, tc.body, env.info)
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s %s: expected 404, got %d: %s", tc.method, tc.url, w.Code, w.Body.String())
		}
	}

	// Valid assignee_id + replace_parent=true
	w = env.do(t, http.MethodPost, baseURL, `{"title":"Assigned","assignee_id":"`+env.info.UserID.String()+`"}`, env.info)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 with assignee_id, got %d: %s", w.Code, w.Body.String())
	}
	created := decodeJSONMap(t, w)["data"].(map[string]interface{})
	otherParent := env.createItem(t, "TEST", "New Parent", nil)
	w = env.do(t, http.MethodPost, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(otherParent.ItemNumber)+"/sub-items",
		`{"child_display_id":"`+created["display_id"].(string)+`","replace_parent":true}`, env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 with replace_parent=true, got %d: %s", w.Code, w.Body.String())
	}
}

// A sub-item create reaches the assignee check through the item create.
func TestCreateSubItem_AgentAssignee_Refused(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	agent := addAgentMember(t, env.users, env.memberRepo, env.project.ID)
	parent := env.createItem(t, "TEST", "Parent", nil)

	w := env.do(t, http.MethodPost, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(parent.ItemNumber)+"/sub-items",
		`{"title":"Child","type":"task","assignee_id":"`+agent.ID.String()+`"}`, env.info)

	assertAgentRefusal(t, w, "agent_not_assignable")
	if len(env.itemRepo.items) != 1 {
		t.Errorf("stored %d items, want only the parent", len(env.itemRepo.items))
	}
}

func TestSubItemHandler_List_MarksAgentAssignee(t *testing.T) {
	env := newSubItemHandlerEnv(t)
	agentUserID := uuid.New()
	env.itemRepo.users = map[uuid.UUID]model.User{agentUserID: {Kind: model.UserKindAgent, AgentIcon: "wrench"}}

	parent := env.createItem(t, "TEST", "Parent", nil)
	var child uuid.UUID
	for _, title := range []string{"Unassigned", "Agent's"} {
		made, err := env.svc.CreateSubItem(context.Background(), env.info, "TEST", parent.ItemNumber, service.CreateSubItemInput{Title: title})
		if err != nil {
			t.Fatalf("create sub-item %q: %v", title, err)
		}
		child = made.ID
	}
	env.itemRepo.items[child].AssigneeID = &agentUserID

	w := env.do(t, http.MethodGet, "/api/v1/default/projects/TEST/items/"+strconv.Itoa(parent.ItemNumber)+"/sub-items", "", env.info)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	subs := decodeDataAs[[]map[string]any](t, w)
	if len(subs) != 2 {
		t.Fatalf("expected 2 sub-items, got %v", subs)
	}
	for _, s := range subs {
		if s["id"] == child.String() {
			requireUserMark(t, s, "assignee_", "agent", "wrench")
		} else {
			requireUserMark(t, s, "assignee_", "person", "")
		}
	}
}
