package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// globalTestEnv is the global handler over in-memory repos with two projects in
// different namespaces: personal/ADEVT and team/TF.
type globalTestEnv struct {
	router   chi.Router
	info     *model.AuthInfo
	itemRepo *mockWorkItemRepo
	msRepo   *mockMilestoneRepo
	scope    *mockProjectRepo
	adevt    model.ScopedProject
	tf       model.ScopedProject
}

func newGlobalTestEnv(t *testing.T) *globalTestEnv {
	t.Helper()

	itemRepo := newMockWorkItemRepo()
	projectRepo := newMockProjectRepo()
	memberRepo := newMockProjectMemberRepo()
	workflowRepo := newMockWorkflowRepo()
	typeWorkflowRepo := newMockTypeWorkflowRepo()
	projectSvc := service.NewProjectService(projectRepo, memberRepo, newMockUserRepo(), workflowRepo, typeWorkflowRepo,
		newMockSystemSettingRepo(), newMockProjectInviteRepo(), noopInboxRepo{}, noopWatcherRepo{}, noopUserSettingRepo{})
	msRepo := newMockMilestoneRepo()
	milestoneSvc := service.NewMilestoneService(msRepo, projectRepo, memberRepo)
	itemSvc := service.NewWorkItemService(
		service.WithWorkItemRepos(itemRepo, newMockWorkItemEventRepo(), newMockCommentRepo(), newMockRelationRepo(),
			newMockAttachmentRepo(), newMockTimeEntryRepo(), newMockWatcherRepo()),
		service.WithProjectContext(projectRepo, memberRepo, workflowRepo, typeWorkflowRepo, newMockQueueRepo(), msRepo),
	)

	adevt := model.ScopedProject{
		ProjectID: uuid.New(), ProjectKey: "ADEVT", ProjectName: "Adev Tasks",
		NamespaceID: uuid.New(), NamespaceSlug: "personal", NamespaceName: "Personal",
		NamespaceIcon: "user", NamespaceColor: "blue", Role: model.ProjectRoleOwner,
	}
	tf := model.ScopedProject{
		ProjectID: uuid.New(), ProjectKey: "TF", ProjectName: "Task Force",
		NamespaceID: uuid.New(), NamespaceSlug: "team", NamespaceName: "Team",
		NamespaceIcon: "building2", NamespaceColor: "green", Role: model.ProjectRoleMember,
	}
	projectRepo.scopeRows = []model.ScopedProject{adevt, tf}

	h := NewGlobalHandler(projectSvc, itemSvc, milestoneSvc, nil, nil, "https://weaver.test")
	r := chi.NewRouter()
	r.Get("/api/v1/items", h.Items)
	r.Get("/api/v1/milestones", h.Milestones)

	return &globalTestEnv{
		router:   r,
		info:     &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser},
		itemRepo: itemRepo,
		msRepo:   msRepo,
		scope:    projectRepo,
		adevt:    adevt,
		tf:       tf,
	}
}

// addItem stores an item in the project the mock repo lists regardless of project.
func (e *globalTestEnv) addItem(p model.ScopedProject, number int, status string) *model.WorkItem {
	item := &model.WorkItem{
		ID: uuid.New(), ProjectID: p.ProjectID, ItemNumber: number,
		DisplayID: p.ProjectKey + "-" + strconv.Itoa(number), Type: "task", Title: "Item", Status: status,
		Priority: "medium",
	}
	e.itemRepo.items[item.ID] = item
	return item
}

func (e *globalTestEnv) get(t *testing.T, query string, authed bool) *httptest.ResponseRecorder {
	t.Helper()
	return e.getPath(t, "/api/v1/items", query, authed)
}

func (e *globalTestEnv) getPath(t *testing.T, path, query string, authed bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path+query, nil)
	if authed {
		req = req.WithContext(model.ContextWithAuthInfo(context.Background(), e.info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

type globalItemsBody struct {
	Data []map[string]interface{} `json:"data"`
	Meta struct {
		HasMore bool `json:"has_more"`
	} `json:"meta"`
	Error struct {
		Message  string `json:"message"`
		ErrorKey string `json:"error_key"`
	} `json:"error"`
}

func decodeGlobalItems(t *testing.T, w *httptest.ResponseRecorder) globalItemsBody {
	t.Helper()
	var body globalItemsBody
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	return body
}

func TestGlobalItems_ListsAcrossNamespacesWithLabels(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addItem(e.adevt, 1, "open")
	e.addItem(e.tf, 2, "open")

	w := e.get(t, "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 2 {
		t.Fatalf("rows = %d, want 2", len(body.Data))
	}
	byKey := map[string]map[string]interface{}{}
	for _, row := range body.Data {
		byKey[row["project_key"].(string)] = row
	}
	for _, p := range []model.ScopedProject{e.adevt, e.tf} {
		row := byKey[p.ProjectKey]
		if row == nil {
			t.Fatalf("no row for %s", p.ProjectKey)
		}
		for field, want := range map[string]string{
			"namespace_slug": p.NamespaceSlug, "namespace_name": p.NamespaceName,
			"namespace_icon": p.NamespaceIcon, "namespace_color": p.NamespaceColor,
			"project_name": p.ProjectName,
		} {
			if row[field] != want {
				t.Errorf("%s %s = %v, want %q", p.ProjectKey, field, row[field], want)
			}
		}
	}
	if url, _ := byKey["TF"]["url"].(string); !strings.Contains(url, "/team/projects/TF/items/") {
		t.Errorf("url = %q, want it to contain /team/projects/TF/items/", url)
	}
	ids := e.itemRepo.lastFilter.ProjectIDs
	if len(ids) != 2 || ids[0] != e.adevt.ProjectID || ids[1] != e.tf.ProjectID {
		t.Errorf("lastFilter.ProjectIDs = %v, want both projects", ids)
	}
}

func TestGlobalItems_NamespaceParamNarrows(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.get(t, "?namespace=team", true); w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	ids := e.itemRepo.lastFilter.ProjectIDs
	if len(ids) != 1 || ids[0] != e.tf.ProjectID {
		t.Errorf("lastFilter.ProjectIDs = %v, want [%v]", ids, e.tf.ProjectID)
	}
}

func TestGlobalItems_EmptyScopeSkipsQuery(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.scope.scopeRows = nil

	w := e.get(t, "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if body.Data == nil || len(body.Data) != 0 {
		t.Errorf("data = %v, want []", body.Data)
	}
	if body.Meta.HasMore {
		t.Error("has_more = true, want false")
	}
	if e.itemRepo.lastFilter != nil {
		t.Error("repo List was called for an empty scope")
	}
}

func TestGlobalItems_StatusCategoryParsed(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.get(t, "?status_category=todo,done", true); w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	got := e.itemRepo.lastFilter.StatusCategories
	if len(got) != 2 || got[0] != "todo" || got[1] != "done" {
		t.Errorf("StatusCategories = %v, want [todo done]", got)
	}
}

func TestGlobalItems_InvalidStatusCategory400(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.get(t, "?status_category=open", true); w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
}

func TestGlobalItems_StatusByNameRejected(t *testing.T) {
	e := newGlobalTestEnv(t)
	w := e.get(t, "?status=open", true)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "status_category") {
		t.Errorf("body = %s, want a message naming status_category", w.Body.String())
	}
}

func TestGlobalItems_ParentDisplayIDRejected(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.get(t, "?parent=TF-1", true); w.Code != http.StatusBadRequest {
		t.Fatalf("parent=TF-1 status = %d, want 400: %s", w.Code, w.Body.String())
	}
	if w := e.get(t, "?parent=none", true); w.Code != http.StatusOK {
		t.Fatalf("parent=none status = %d, want 200: %s", w.Code, w.Body.String())
	}
}

func TestGlobalItems_InvalidCursor400(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.get(t, "?cursor=nope", true); w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
}

func TestGlobalItems_AmbiguousProjectRef400(t *testing.T) {
	e := newGlobalTestEnv(t)
	dup := e.tf
	dup.ProjectID = uuid.New()
	dup.NamespaceID = uuid.New()
	dup.NamespaceSlug = "other"
	e.scope.scopeRows = append(e.scope.scopeRows, dup)

	w := e.get(t, "?project=TF", true)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
	if key := decodeGlobalItems(t, w).Error.ErrorKey; key != "project_ref_ambiguous" {
		t.Errorf("error_key = %q, want project_ref_ambiguous: %s", key, w.Body.String())
	}
}

func TestGlobalItems_StatusCategoryInRows(t *testing.T) {
	e := newGlobalTestEnv(t)
	item := e.addItem(e.adevt, 1, "doing")
	e.itemRepo.categories = map[uuid.UUID]string{item.ID: "in_progress"}

	w := e.get(t, "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 1 || body.Data[0]["status_category"] != "in_progress" {
		t.Errorf("data = %v, want one row with status_category in_progress", body.Data)
	}
}

func TestGlobalItems_AssigneeMeResolved(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.get(t, "?assignees=me", true); w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	ids := e.itemRepo.lastFilter.AssigneeIDs
	if len(ids) != 1 || ids[0] != e.info.UserID {
		t.Errorf("AssigneeIDs = %v, want [%v]", ids, e.info.UserID)
	}
}

func TestGlobalItems_Unauthenticated401(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.get(t, "", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

// addMilestone stores a milestone in the given project's milestone repo.
func (e *globalTestEnv) addMilestone(p model.ScopedProject, name, status string) *model.Milestone {
	ms := &model.Milestone{ID: uuid.New(), ProjectID: p.ProjectID, Name: name, Status: status}
	e.msRepo.milestones[ms.ID] = ms
	return ms
}

func (e *globalTestEnv) getMilestones(t *testing.T, query string) *httptest.ResponseRecorder {
	t.Helper()
	return e.getPath(t, "/api/v1/milestones", query, true)
}

func TestGlobalMilestones_LabelsAndScope(t *testing.T) {
	e := newGlobalTestEnv(t)
	a := e.addMilestone(e.adevt, "v1", model.MilestoneStatusOpen)
	b := e.addMilestone(e.tf, "v2", model.MilestoneStatusOpen)

	w := e.getMilestones(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 2 {
		t.Fatalf("data = %d rows, want 2", len(body.Data))
	}
	if e.msRepo.acrossCalls != 1 || len(e.msRepo.acrossIDs) != 2 {
		t.Fatalf("repo calls = %d, ids = %v, want 1 call with both projects", e.msRepo.acrossCalls, e.msRepo.acrossIDs)
	}
	for _, row := range body.Data {
		switch row["id"] {
		case a.ID.String():
			assertLabels(t, row, "personal", "Personal", "user", "blue", "ADEVT", "Adev Tasks")
		case b.ID.String():
			assertLabels(t, row, "team", "Team", "building2", "green", "TF", "Task Force")
		default:
			t.Errorf("unexpected row %v", row)
		}
		if _, ok := row["open_count"]; !ok {
			t.Errorf("row %v lacks the existing milestone fields", row)
		}
	}
}

func assertLabels(t *testing.T, row map[string]interface{}, slug, name, icon, color, key, projectName string) {
	t.Helper()
	want := map[string]string{
		"namespace_slug": slug, "namespace_name": name, "namespace_icon": icon,
		"namespace_color": color, "project_key": key, "project_name": projectName,
	}
	for field, v := range want {
		if row[field] != v {
			t.Errorf("%s = %v, want %q", field, row[field], v)
		}
	}
}

func TestGlobalMilestones_StatusFilter(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addMilestone(e.adevt, "open one", model.MilestoneStatusOpen)
	closed := e.addMilestone(e.adevt, "closed one", model.MilestoneStatusClosed)

	w := e.getMilestones(t, "?status=closed")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if e.msRepo.acrossPage.Status != "closed" {
		t.Errorf("repo status = %q, want closed", e.msRepo.acrossPage.Status)
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 1 || body.Data[0]["id"] != closed.ID.String() {
		t.Errorf("data = %v, want only the closed milestone", body.Data)
	}
}

func TestGlobalMilestones_InvalidParams400(t *testing.T) {
	for _, query := range []string{"?status=bogus", "?cursor=not-a-uuid", "?limit=abc", "?limit=0"} {
		e := newGlobalTestEnv(t)
		w := e.getMilestones(t, query)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", query, w.Code)
		}
		if e.msRepo.acrossCalls != 0 {
			t.Errorf("%s: repo was called", query)
		}
	}
}

func TestGlobalMilestones_InvalidStatus400(t *testing.T) {
	e := newGlobalTestEnv(t)
	w := e.getMilestones(t, "?status=bogus")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	if body := decodeGlobalItems(t, w); body.Error.Message == "" {
		t.Errorf("body %s carries no error message", w.Body.String())
	}
}

func TestGlobalMilestones_CursorAndLimitReachRepo(t *testing.T) {
	e := newGlobalTestEnv(t)
	cursor := uuid.New()
	w := e.getMilestones(t, "?cursor="+cursor.String()+"&limit=7")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if e.msRepo.acrossPage.Cursor == nil || *e.msRepo.acrossPage.Cursor != cursor || e.msRepo.acrossPage.Limit != 7 {
		t.Errorf("page = %+v, want cursor %s and limit 7", e.msRepo.acrossPage, cursor)
	}
}

func TestGlobalMilestones_EmptyScope(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.scope.scopeRows = nil

	w := e.getMilestones(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); !strings.Contains(got, `"data":[]`) {
		t.Errorf("body = %s, want an empty data array", got)
	}
	if e.msRepo.acrossCalls != 0 {
		t.Errorf("repo called %d times, want 0", e.msRepo.acrossCalls)
	}
}

func TestGlobalMilestones_NamespaceNarrows(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addMilestone(e.adevt, "v1", model.MilestoneStatusOpen)
	e.addMilestone(e.tf, "v2", model.MilestoneStatusOpen)

	w := e.getMilestones(t, "?namespace=team")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if len(e.msRepo.acrossIDs) != 1 || e.msRepo.acrossIDs[0] != e.tf.ProjectID {
		t.Errorf("repo ids = %v, want only the team project", e.msRepo.acrossIDs)
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 1 || body.Data[0]["namespace_slug"] != "team" {
		t.Errorf("data = %v, want the team milestone only", body.Data)
	}
}

func TestGlobalMilestones_Unauthenticated401(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.getPath(t, "/api/v1/milestones", "", false); w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", w.Code)
	}
}

func TestGlobalItems_StatusCategoryTrailingCommaDropped(t *testing.T) {
	e := newGlobalTestEnv(t)
	w := e.get(t, "?status_category=todo,", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	got := e.itemRepo.lastFilter.StatusCategories
	if len(got) != 1 || got[0] != "todo" {
		t.Errorf("StatusCategories = %v, want [todo]", got)
	}
}
