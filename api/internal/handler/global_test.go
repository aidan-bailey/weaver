package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// globalTestEnv is the global handler over in-memory repos with two projects in
// different namespaces: personal/ADEVT and team/TF.
type globalTestEnv struct {
	router       chi.Router
	handler      *GlobalHandler
	sessions     *ashSessions
	info         *model.AuthInfo
	itemRepo     *mockWorkItemRepo
	relationRepo *mockRelationRepo
	memberRepo   *mockProjectMemberRepo
	msRepo       *mockMilestoneRepo
	catalog      *srFakeCatalog
	nsMember     *srFakeNSMembers
	scope        *mockProjectRepo
	slaRepo      *mockSLARepo
	adevt        model.ScopedProject
	tf           model.ScopedProject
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
	relationRepo := newMockRelationRepo()
	itemSvc := service.NewWorkItemService(
		service.WithWorkItemRepos(itemRepo, newMockWorkItemEventRepo(), newMockCommentRepo(), relationRepo,
			newMockAttachmentRepo(), newMockTimeEntryRepo(), newMockWatcherRepo()),
		service.WithProjectContext(projectRepo, memberRepo, workflowRepo, typeWorkflowRepo, newMockQueueRepo(), msRepo, newMockAdminUserRepo()),
	)

	slaRepo := newMockSLARepo()
	slaSvc := service.NewSLAService(slaRepo, projectRepo, memberRepo, workflowRepo)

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

	personal := &model.Namespace{ID: adevt.NamespaceID, Slug: "personal", DisplayName: "Personal"}
	team := &model.Namespace{ID: tf.NamespaceID, Slug: "team", DisplayName: "Team"}
	catalog := newSRFakeCatalog()
	catalog.namespaces = map[uuid.UUID]*model.Namespace{personal.ID: personal, team.ID: team}
	catalog.links = map[uuid.UUID][]uuid.UUID{}
	nsMembers := &srFakeNSMembers{roles: map[[2]uuid.UUID]string{}}
	repoSvc := service.NewSourceRepoService(service.SourceRepoDeps{
		Repos:      catalog,
		Namespaces: &srFakeNamespaces{bySlug: map[string]*model.Namespace{"personal": personal, "team": team}},
		NSMembers:  nsMembers,
	})

	sessions := &ashSessions{rows: map[uuid.UUID]*model.LoomSession{}}
	agentSvc := service.NewAgentSessionService(service.AgentSessionDeps{Sessions: sessions, Loom: &ashLoom{}})

	h := NewGlobalHandler(projectSvc, itemSvc, milestoneSvc, repoSvc, agentSvc, slaSvc, "https://weaver.test")
	r := chi.NewRouter()
	r.Get("/api/v1/items", h.Items)
	r.Get("/api/v1/milestones", h.Milestones)
	r.Get("/api/v1/repositories", h.Repositories)
	r.Get("/api/v1/agent-sessions", h.AgentSessions)
	r.Get("/api/v1/agent-sessions/accounts", h.AgentAccounts)

	return &globalTestEnv{
		router:       r,
		handler:      h,
		sessions:     sessions,
		info:         &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser},
		itemRepo:     itemRepo,
		relationRepo: relationRepo,
		memberRepo:   memberRepo,
		msRepo:       msRepo,
		catalog:      catalog,
		nsMember:     nsMembers,
		scope:        projectRepo,
		slaRepo:      slaRepo,
		adevt:        adevt,
		tf:           tf,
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

// addSLATarget gives the project a 24x7 one-hour target for medium-priority
// tasks in the given status.
func (e *globalTestEnv) addSLATarget(p model.ScopedProject, status string) {
	id := uuid.New()
	e.slaRepo.targets[id] = &model.SLAStatusTarget{
		ID: id, ProjectID: p.ProjectID, WorkItemType: "task", WorkflowID: uuid.New(),
		StatusName: status, Priority: "medium", TargetSeconds: 3600, CalendarMode: model.CalendarMode24x7,
	}
}

// startSLAClock records that the item entered its status ten minutes ago.
func (e *globalTestEnv) startSLAClock(item *model.WorkItem) {
	enteredAt := time.Now().Add(-10 * time.Minute)
	e.slaRepo.elapsed[slaElapsedKey(item.ID, item.Status)] = &model.SLAElapsed{
		WorkItemID: item.ID, StatusName: item.Status, LastEnteredAt: &enteredAt,
	}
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
		Cursor  string `json:"cursor"`
		HasMore bool   `json:"has_more"`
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

func TestGlobalItems_SLAOnRows(t *testing.T) {
	e := newGlobalTestEnv(t)
	withTarget := e.addItem(e.adevt, 1, "open")
	e.addItem(e.tf, 2, "open") // TF has no target
	e.addSLATarget(e.adevt, "open")
	e.startSLAClock(withTarget)
	for _, item := range e.itemRepo.items {
		e.startSLAClock(item) // elapsed alone must not produce an sla
	}

	w := e.get(t, "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 2 {
		t.Fatalf("rows = %d, want 2", len(body.Data))
	}
	for _, row := range body.Data {
		sla, has := row["sla"].(map[string]interface{})
		switch row["project_key"] {
		case "ADEVT":
			if !has {
				t.Fatalf("ADEVT row has no sla: %v", row)
			}
			if sla["target_seconds"] != float64(3600) {
				t.Errorf("ADEVT sla.target_seconds = %v, want 3600", sla["target_seconds"])
			}
		case "TF":
			if has {
				t.Errorf("TF row has sla %v, want none", sla)
			}
		}
	}
}

func TestGlobalItems_SLALookupFailureStillOK(t *testing.T) {
	e := newGlobalTestEnv(t)
	item := e.addItem(e.adevt, 1, "open")
	e.addSLATarget(e.adevt, "open")
	e.startSLAClock(item)
	e.slaRepo.listTargetsErr = errors.New("db down")

	w := e.get(t, "", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 1 {
		t.Fatalf("rows = %d, want 1", len(body.Data))
	}
	if sla, has := body.Data[0]["sla"]; has {
		t.Errorf("row has sla %v, want none", sla)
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

func TestGlobalItems_SearchQualifiersFilter(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.get(t, "?q=is:blocked+has:parent+-has:sub-items+crash", true); w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	f := e.itemRepo.lastFilter
	if f.Dependency != model.DependencyBlocked || f.Search != "crash" ||
		f.HasParent == nil || !*f.HasParent || f.HasSubItems == nil || *f.HasSubItems {
		t.Errorf("filter = %+v, want blocked, has parent, no sub-items, search %q", f, "crash")
	}
}

func TestGlobalItems_HasProblemsFilter(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.handler.items.SetItemFindings(&findingStoreFake{})
	e.handler.items.SetItemCheckCache(service.NewFeatureFlagCache(model.SettingFeatureItemChecks, time.Hour, findingFlags(true)))
	if w := e.get(t, "?has_problems=true", true); w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if f := e.itemRepo.lastFilter; f == nil || !f.HasProblems {
		t.Errorf("filter = %+v, want HasProblems", f)
	}
	if w := e.get(t, "?has_problems=maybe", true); w.Code != http.StatusBadRequest {
		t.Errorf("has_problems=maybe: status = %d, want 400", w.Code)
	}
}

func TestGlobalItems_ParentQualifierRejectedWithKey(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.itemRepo.lastFilter = nil

	w := e.get(t, "?q=parent:TF-1", true)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
	if key := decodeGlobalItems(t, w).Error.ErrorKey; key != "parent_needs_project" {
		t.Errorf("error_key = %q, want parent_needs_project: %s", key, w.Body.String())
	}
	if e.itemRepo.lastFilter != nil {
		t.Error("repo List was called for a rejected request")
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

func TestGlobalMilestones_PagingMeta(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addMilestone(e.adevt, "v1", model.MilestoneStatusOpen)

	// more rows follow: has_more is set and the cursor is the last row's ID
	e.msRepo.acrossHasMore = true
	body := decodeGlobalItems(t, e.getMilestones(t, ""))
	if len(body.Data) != 1 {
		t.Fatalf("data = %v, want one row", body.Data)
	}
	if !body.Meta.HasMore || body.Meta.Cursor != body.Data[0]["id"] {
		t.Errorf("meta = %+v, want has_more with cursor %v", body.Meta, body.Data[0]["id"])
	}

	// the last page: no more rows and an empty cursor
	e.msRepo.acrossHasMore = false
	body = decodeGlobalItems(t, e.getMilestones(t, ""))
	if body.Meta.HasMore || body.Meta.Cursor != "" {
		t.Errorf("meta = %+v, want has_more false and an empty cursor", body.Meta)
	}
}

// --- Repositories ---

func (e *globalTestEnv) getRepositories(t *testing.T, query string) *httptest.ResponseRecorder {
	t.Helper()
	return e.getPath(t, "/api/v1/repositories", query, true)
}

// addRepo stores a catalog repository in the project's namespace and links it
// to each of projects.
func (e *globalTestEnv) addRepo(ns model.ScopedProject, name string, projects ...model.ScopedProject) *model.SourceRepo {
	token := "enc(secret)"
	r := &model.SourceRepo{
		ID: uuid.New(), NamespaceID: ns.NamespaceID, Name: name, URL: "https://github.com/acme/" + name,
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK, TokenEnc: &token,
	}
	e.catalog.repos[r.ID] = r
	for _, p := range projects {
		e.catalog.links[r.ID] = append(e.catalog.links[r.ID], p.ProjectID)
	}
	return r
}

// makeMember gives the caller a namespace_members row in ns.
func (e *globalTestEnv) makeMember(ns model.ScopedProject) {
	e.nsMember.roles[[2]uuid.UUID{ns.NamespaceID, e.info.UserID}] = model.NamespaceRoleMember
}

func TestGlobalRepositories_CatalogOfMemberNamespace(t *testing.T) {
	e := newGlobalTestEnv(t)
	// the caller belongs to team but has no project there
	e.scope.scopeRows = []model.ScopedProject{e.adevt}
	e.makeMember(e.tf)
	r := e.addRepo(e.tf, "api")

	w := e.getRepositories(t, "?namespace=team")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 1 || body.Data[0]["id"] != r.ID.String() {
		t.Fatalf("data = %v, want team's catalog row", body.Data)
	}
	row := body.Data[0]
	if row["namespace_slug"] != "team" || row["namespace_name"] != "Team" {
		t.Errorf("row %v lacks the team labels", row)
	}
	if projects, ok := row["projects"].([]interface{}); !ok || len(projects) != 0 {
		t.Errorf("projects = %v, want an empty array", row["projects"])
	}
	if len(e.catalog.acrossCatalogIDs) != 1 || e.catalog.acrossCatalogIDs[0] != e.tf.NamespaceID {
		t.Errorf("catalog namespaces = %v, want only team", e.catalog.acrossCatalogIDs)
	}
}

func TestGlobalRepositories_LinkedRepoOfNonMemberNamespace(t *testing.T) {
	e := newGlobalTestEnv(t)
	// the caller is no namespace member anywhere, but sees both projects
	r := e.addRepo(e.tf, "api", e.tf)

	w := e.getRepositories(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 1 || body.Data[0]["id"] != r.ID.String() {
		t.Fatalf("data = %v, want the linked repository", body.Data)
	}
	projects, _ := body.Data[0]["projects"].([]interface{})
	if len(projects) != 1 {
		t.Fatalf("projects = %v, want the linking project", body.Data[0]["projects"])
	}
	p, _ := projects[0].(map[string]interface{})
	if p["namespace_slug"] != "team" || p["project_key"] != "TF" || p["project_name"] != "Task Force" {
		t.Errorf("project = %v, want team/TF Task Force", p)
	}
	if len(e.catalog.acrossCatalogIDs) != 0 {
		t.Errorf("catalog namespaces = %v, want none for a non-member", e.catalog.acrossCatalogIDs)
	}
}

// A repository linked from namespaces "a" and "a-b" lists "a" first: the sort
// compares slug then key, not the "slug/key" concatenation, where "-" sorts
// before "/".
func TestGlobalRepositories_LinkedProjectsSortBySlugThenKey(t *testing.T) {
	e := newGlobalTestEnv(t)
	a := model.ScopedProject{ProjectID: uuid.New(), ProjectKey: "X", ProjectName: "X", NamespaceID: uuid.New(), NamespaceSlug: "a"}
	ab := model.ScopedProject{ProjectID: uuid.New(), ProjectKey: "Y", ProjectName: "Y", NamespaceID: uuid.New(), NamespaceSlug: "a-b"}
	e.scope.scopeRows = []model.ScopedProject{ab, a}
	e.addRepo(e.tf, "api", ab, a)

	w := e.getRepositories(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 1 {
		t.Fatalf("data = %v, want one repository", body.Data)
	}
	projects, _ := body.Data[0]["projects"].([]interface{})
	if len(projects) != 2 {
		t.Fatalf("projects = %v, want both linking projects", body.Data[0]["projects"])
	}
	first, _ := projects[0].(map[string]interface{})
	if first["namespace_slug"] != "a" {
		t.Errorf("first project = %v, want namespace a before a-b", first)
	}
}

func TestGlobalRepositories_NonMemberCatalogNotListed(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.makeMember(e.adevt)
	e.addRepo(e.adevt, "mine")
	e.addRepo(e.tf, "theirs") // team's catalog, no link to a scoped project

	body := decodeGlobalItems(t, e.getRepositories(t, ""))
	if len(body.Data) != 1 || body.Data[0]["name"] != "mine" {
		t.Fatalf("data = %v, want only personal's repository", body.Data)
	}
}

func TestGlobalRepositories_ProjectFilterSkipsCatalog(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.makeMember(e.adevt)
	e.makeMember(e.tf)
	e.addRepo(e.adevt, "unlinked")
	linked := e.addRepo(e.adevt, "linked", e.adevt)

	body := decodeGlobalItems(t, e.getRepositories(t, "?project=personal/ADEVT"))
	if len(body.Data) != 1 || body.Data[0]["id"] != linked.ID.String() {
		t.Fatalf("data = %v, want only the repository linked to ADEVT", body.Data)
	}
	if len(e.catalog.acrossCatalogIDs) != 0 {
		t.Errorf("catalog namespaces = %v, want none when project is given", e.catalog.acrossCatalogIDs)
	}
}

func TestGlobalRepositories_AdminSeesEveryCatalog(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.info.GlobalRole = model.RoleAdmin
	e.scope.scopeRows = nil
	e.addRepo(e.adevt, "a")
	e.addRepo(e.tf, "b")

	body := decodeGlobalItems(t, e.getRepositories(t, ""))
	if len(body.Data) != 2 {
		t.Fatalf("data = %v, want both catalogs for an admin", body.Data)
	}
}

func TestGlobalRepositories_NoTokenInResponse(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addRepo(e.tf, "api", e.tf)

	w := e.getRepositories(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	for _, leak := range []string{`"token":`, `"token_enc":`, "enc(secret)", "TokenEnc"} {
		if strings.Contains(w.Body.String(), leak) {
			t.Errorf("response contains %q: %s", leak, w.Body.String())
		}
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 1 || body.Data[0]["has_token"] != true {
		t.Errorf("data = %v, want one row with has_token true", body.Data)
	}
}

func TestGlobalRepositories_EmptyScopeNoMembership(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.scope.scopeRows = nil
	e.addRepo(e.tf, "api")

	w := e.getRepositories(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if got := w.Body.String(); !strings.Contains(got, `"data":[]`) {
		t.Errorf("body = %s, want an empty data array", got)
	}
	if e.catalog.acrossCalls != 0 {
		t.Errorf("repo called %d times, want 0", e.catalog.acrossCalls)
	}
}

func TestGlobalRepositories_InvalidParams400(t *testing.T) {
	e := newGlobalTestEnv(t)
	for _, query := range []string{"?cursor=nope", "?limit=0", "?limit=abc"} {
		if w := e.getRepositories(t, query); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", query, w.Code)
		}
	}
}

func TestGlobalRepositories_UnknownNamespaceIsEmpty(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.makeMember(e.tf)
	e.addRepo(e.tf, "api")

	w := e.getRepositories(t, "?namespace=nope")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"data":[]`) {
		t.Fatalf("status = %d, body %s, want 200 and an empty list", w.Code, w.Body.String())
	}
}

func TestGlobalRepositories_PagingMeta(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addRepo(e.tf, "api", e.tf)

	e.catalog.acrossHasMore = true
	body := decodeGlobalItems(t, e.getRepositories(t, ""))
	if !body.Meta.HasMore || len(body.Data) != 1 || body.Meta.Cursor != body.Data[0]["id"] {
		t.Errorf("meta = %+v, data = %v, want has_more with the last row's ID as cursor", body.Meta, body.Data)
	}

	e.catalog.acrossHasMore = false
	body = decodeGlobalItems(t, e.getRepositories(t, ""))
	if body.Meta.HasMore || body.Meta.Cursor != "" {
		t.Errorf("meta = %+v, want has_more false and an empty cursor", body.Meta)
	}
}

func TestGlobalRepositories_Unauthenticated401(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.getPath(t, "/api/v1/repositories", "", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

// --- Agent sessions ---

func (e *globalTestEnv) getAgentSessions(t *testing.T, query string) *httptest.ResponseRecorder {
	t.Helper()
	return e.getPath(t, "/api/v1/agent-sessions", query, true)
}

// addActiveSession queues an active session on item number in project p for
// the fake repository to return.
func (e *globalTestEnv) addActiveSession(p model.ScopedProject, number int) *model.ActiveLoomSession {
	row := model.ActiveLoomSession{
		LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), LoomWorkspace: "weaver", Status: "Running"},
		ProjectID:   p.ProjectID, ItemNumber: number, ItemTitle: "Fix login redirect",
	}
	e.sessions.acrossRows = append(e.sessions.acrossRows, row)
	return &e.sessions.acrossRows[len(e.sessions.acrossRows)-1]
}

func TestGlobalAgentSessions_Usage(t *testing.T) {
	e := newGlobalTestEnv(t)
	a := e.addActiveSession(e.adevt, 23)
	a.Usage = &model.LoomSessionUsage{Account: "default", USD: 4.5}
	label := "Asks you"
	a.StatusLabel = &label
	e.addActiveSession(e.tf, 7)

	w := e.getAgentSessions(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 2 {
		t.Fatalf("data = %d rows, want 2", len(body.Data))
	}
	for _, row := range body.Data {
		usage, ok := row["usage"]
		if !ok {
			t.Fatalf("row %v has no usage key", row)
		}
		wantLabel := any(nil)
		if row["id"] == a.ID.String() {
			wantLabel = "Asks you"
		}
		if v, ok := row["status_label"]; !ok || v != wantLabel {
			t.Errorf("status_label = %v (present %v), want %v", v, ok, wantLabel)
		}
		if row["id"] == a.ID.String() {
			u, _ := usage.(map[string]any)
			if u["usd"] != 4.5 || u["account"] != "default" {
				t.Errorf("usage = %v, want usd 4.5 on account default", usage)
			}
		} else if usage != nil {
			t.Errorf("usage = %v, want null for a session with no figures", usage)
		}
	}
}

func TestGlobalAgentSessions_LabelsAndDisplayID(t *testing.T) {
	e := newGlobalTestEnv(t)
	repo := "acme/weaver"
	a := e.addActiveSession(e.adevt, 23)
	a.RepoFullName = &repo
	b := e.addActiveSession(e.tf, 7)

	w := e.getAgentSessions(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 2 {
		t.Fatalf("data = %d rows, want 2", len(body.Data))
	}
	if e.sessions.acrossCalls != 1 || len(e.sessions.acrossIDs) != 2 {
		t.Fatalf("repo calls = %d, ids = %v, want 1 call with both projects", e.sessions.acrossCalls, e.sessions.acrossIDs)
	}
	for _, row := range body.Data {
		switch row["id"] {
		case a.ID.String():
			assertLabels(t, row, "personal", "Personal", "user", "blue", "ADEVT", "Adev Tasks")
			if row["display_id"] != "ADEVT-23" || row["repository_name"] != "acme/weaver" {
				t.Errorf("row %v, want display_id ADEVT-23 and the repository name", row)
			}
		case b.ID.String():
			assertLabels(t, row, "team", "Team", "building2", "green", "TF", "Task Force")
			if row["display_id"] != "TF-7" {
				t.Errorf("display_id = %v, want TF-7", row["display_id"])
			}
		default:
			t.Errorf("unexpected row %v", row)
		}
		if row["item_title"] != "Fix login redirect" || row["status"] != "Running" {
			t.Errorf("row %v lacks the existing agent session fields", row)
		}
	}
}

// addLatestSession queues a session on item number in project p for LatestAcross to return.
func (e *globalTestEnv) addLatestSession(p model.ScopedProject, number int) *model.ActiveLoomSession {
	row := model.ActiveLoomSession{
		LoomSession: model.LoomSession{ID: uuid.New(), WorkItemID: uuid.New(), LoomWorkspace: "weaver", Status: "Running"},
		ProjectID:   p.ProjectID, ItemNumber: number, ItemTitle: "Fix login redirect",
	}
	e.sessions.latestRows = append(e.sessions.latestRows, row)
	return &e.sessions.latestRows[len(e.sessions.latestRows)-1]
}

func TestGlobalAgentSessions_IncludeEnded(t *testing.T) {
	e := newGlobalTestEnv(t)
	ended := e.addLatestSession(e.adevt, 23)
	endedAt := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	mergedAt := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	branch, commit := "agent/23", "abc123"
	ended.EndedAt, ended.MergedAt, ended.Branch, ended.MergeCommit = &endedAt, &mergedAt, &branch, &commit
	last := e.addLatestSession(e.tf, 7)
	e.sessions.latestHasMore = true
	cursor := uuid.New()

	w := e.getAgentSessions(t, "?include_ended=true&limit=2&cursor="+cursor.String())
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if e.sessions.latestCalls != 1 || e.sessions.acrossCalls != 0 {
		t.Fatalf("latest calls %d, active calls %d, want 1 and 0", e.sessions.latestCalls, e.sessions.acrossCalls)
	}
	if len(e.sessions.latestIDs) != 2 || e.sessions.latestCursor == nil || *e.sessions.latestCursor != cursor || e.sessions.latestLimit != 2 {
		t.Errorf("repo got ids %v cursor %v limit %d, want both projects, the cursor and 2",
			e.sessions.latestIDs, e.sessions.latestCursor, e.sessions.latestLimit)
	}
	body := decodeGlobalItems(t, w)
	if len(body.Data) != 2 {
		t.Fatalf("data = %d rows, want 2", len(body.Data))
	}
	row := body.Data[0]
	if row["id"] != ended.ID.String() || row["ended_at"] != "2026-12-02T09:00:00Z" || row["merged_at"] != "2026-12-02T08:00:00Z" ||
		row["branch"] != "agent/23" || row["merge_commit"] != "abc123" || row["display_id"] != "ADEVT-23" {
		t.Errorf("ended row = %v, want the ended session with its merged state and labels", row)
	}
	if !body.Meta.HasMore || body.Meta.Cursor != last.ID.String() {
		t.Errorf("meta = %+v, want has_more with the last row's ID as cursor", body.Meta)
	}

	e.sessions.latestHasMore = false
	body = decodeGlobalItems(t, e.getAgentSessions(t, "?include_ended=true"))
	if body.Meta.HasMore || body.Meta.Cursor != "" {
		t.Errorf("meta = %+v, want no cursor on the last page", body.Meta)
	}
}

// TestGlobalAgentSessions_WithoutIncludeEndedUnchanged: anything but
// include_ended=true answers from the active list, as before the opt-in.
func TestGlobalAgentSessions_WithoutIncludeEndedUnchanged(t *testing.T) {
	for _, q := range []string{"", "?include_ended=false", "?include_ended=1"} {
		e := newGlobalTestEnv(t)
		a := e.addActiveSession(e.adevt, 23)
		e.addLatestSession(e.adevt, 99)
		e.sessions.acrossHasMore = true

		w := e.getAgentSessions(t, q)
		if w.Code != http.StatusOK {
			t.Fatalf("%q: status = %d, body %s", q, w.Code, w.Body.String())
		}
		if e.sessions.acrossCalls != 1 || e.sessions.latestCalls != 0 {
			t.Errorf("%q: active calls %d, latest calls %d, want 1 and 0", q, e.sessions.acrossCalls, e.sessions.latestCalls)
		}
		body := decodeGlobalItems(t, w)
		if len(body.Data) != 1 || body.Data[0]["id"] != a.ID.String() {
			t.Errorf("%q: data = %v, want the active row only", q, body.Data)
		}
		if !body.Meta.HasMore || body.Meta.Cursor != a.ID.String() {
			t.Errorf("%q: meta = %+v, want has_more with the row's ID as cursor", q, body.Meta)
		}
	}
}

func TestGlobalAgentSessions_IncludeEndedLoomDisabledEmpty(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addLatestSession(e.adevt, 23)
	e.handler.agents = service.NewAgentSessionService(service.AgentSessionDeps{Sessions: e.sessions})

	w := e.getAgentSessions(t, "?include_ended=true")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); !strings.Contains(got, `"data":[]`) {
		t.Errorf("body = %s, want an empty data array", got)
	}
	if e.sessions.latestCalls != 0 {
		t.Errorf("repo called %d times with loom disabled, want 0", e.sessions.latestCalls)
	}
}

func TestGlobalAgentSessions_LoomDisabledEmpty(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addActiveSession(e.adevt, 23)
	e.handler.agents = service.NewAgentSessionService(service.AgentSessionDeps{Sessions: e.sessions})

	w := e.getAgentSessions(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); !strings.Contains(got, `"data":[]`) {
		t.Errorf("body = %s, want an empty data array", got)
	}
	if e.sessions.acrossCalls != 0 {
		t.Errorf("repo called %d times with loom disabled, want 0", e.sessions.acrossCalls)
	}
}

func TestGlobalAgentSessions_EmptyScope(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.scope.scopeRows = nil

	w := e.getAgentSessions(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if got := strings.TrimSpace(w.Body.String()); !strings.Contains(got, `"data":[]`) {
		t.Errorf("body = %s, want an empty data array", got)
	}
	if e.sessions.acrossCalls != 0 {
		t.Errorf("repo called %d times, want 0", e.sessions.acrossCalls)
	}
}

func TestGlobalAgentSessions_NamespaceNarrows(t *testing.T) {
	e := newGlobalTestEnv(t)
	w := e.getAgentSessions(t, "?namespace=team")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if len(e.sessions.acrossIDs) != 1 || e.sessions.acrossIDs[0] != e.tf.ProjectID {
		t.Errorf("repo ids = %v, want only team's project", e.sessions.acrossIDs)
	}
}

func TestGlobalAgentSessions_CursorAndLimitReachRepo(t *testing.T) {
	e := newGlobalTestEnv(t)
	cursor := uuid.New()
	w := e.getAgentSessions(t, "?cursor="+cursor.String()+"&limit=7")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if e.sessions.acrossCursor == nil || *e.sessions.acrossCursor != cursor || e.sessions.acrossLimit != 7 {
		t.Errorf("cursor %v limit %d, want %s and 7", e.sessions.acrossCursor, e.sessions.acrossLimit, cursor)
	}

	e.getAgentSessions(t, "?limit=100000")
	if e.sessions.acrossLimit != model.MaxAgentSessionPageLimit {
		t.Errorf("limit = %d, want it clamped to %d", e.sessions.acrossLimit, model.MaxAgentSessionPageLimit)
	}
}

func TestGlobalAgentSessions_PagingMeta(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.addActiveSession(e.adevt, 1)
	last := e.addActiveSession(e.adevt, 2)
	e.sessions.acrossHasMore = true

	body := decodeGlobalItems(t, e.getAgentSessions(t, ""))
	if !body.Meta.HasMore || body.Meta.Cursor != last.ID.String() {
		t.Errorf("meta = %+v, want has_more with the last session's ID as cursor", body.Meta)
	}

	e.sessions.acrossHasMore = false
	body = decodeGlobalItems(t, e.getAgentSessions(t, ""))
	if body.Meta.HasMore || body.Meta.Cursor != "" {
		t.Errorf("meta = %+v, want no cursor on the last page", body.Meta)
	}
}

func TestGlobalAgentSessions_InvalidParams400(t *testing.T) {
	e := newGlobalTestEnv(t)
	for _, q := range []string{"?cursor=nope", "?limit=0", "?limit=abc"} {
		if w := e.getAgentSessions(t, q); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", q, w.Code)
		}
	}
	if e.sessions.acrossCalls != 0 {
		t.Errorf("repo called %d times, want 0", e.sessions.acrossCalls)
	}
}

func TestGlobalAgentSessions_Unauthenticated401(t *testing.T) {
	e := newGlobalTestEnv(t)
	if w := e.getPath(t, "/api/v1/agent-sessions", "", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

// relate relates two items, recording both ends for the relation lookup.
func (e *globalTestEnv) relate(source, target *model.WorkItem, relType string) *model.WorkItemRelation {
	if e.relationRepo.ends == nil {
		e.relationRepo.ends = map[uuid.UUID]model.RelationItem{}
	}
	for _, item := range []*model.WorkItem{source, target} {
		var p model.ScopedProject
		for _, sp := range []model.ScopedProject{e.adevt, e.tf} {
			if sp.ProjectID == item.ProjectID {
				p = sp
			}
		}
		e.relationRepo.ends[item.ID] = model.RelationItem{
			ID: item.ID, ProjectID: p.ProjectID, ProjectKey: p.ProjectKey, NamespaceSlug: p.NamespaceSlug,
			ItemNumber: item.ItemNumber, Type: item.Type, Title: item.Title, Status: item.Status,
			StatusCategory: model.CategoryTodo,
		}
	}
	rel := &model.WorkItemRelation{ID: uuid.New(), SourceID: source.ID, TargetID: target.ID, RelationType: relType}
	e.relationRepo.relations[rel.ID] = rel
	return rel
}

func decodeRawKeys(t *testing.T, w *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	return raw
}

func TestGlobalItems_IncludeRelations(t *testing.T) {
	e := newGlobalTestEnv(t)
	a := e.addItem(e.adevt, 1, "open")
	b := e.addItem(e.tf, 2, "open")
	rel := e.relate(a, b, model.RelationBlocks)

	w := e.get(t, "?include=relations", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Relations []map[string]interface{} `json:"relations"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Relations) != 1 || body.Relations[0]["id"] != rel.ID.String() ||
		body.Relations[0]["source_id"] != a.ID.String() || body.Relations[0]["target_id"] != b.ID.String() ||
		body.Relations[0]["relation_type"] != "blocks" {
		t.Errorf("relations = %v, want the one blocks edge", body.Relations)
	}
	raw := decodeRawKeys(t, w)
	if got := string(raw["related_items"]); got != "[]" {
		t.Errorf("related_items = %s, want []", got)
	}

	plain := decodeRawKeys(t, e.get(t, "", true))
	for _, k := range []string{"relations", "related_items"} {
		if _, ok := plain[k]; ok {
			t.Errorf("response has %q without include", k)
		}
	}
}

func TestGlobalItems_IncludeRelations_EndOutsideNarrowedScope(t *testing.T) {
	e := newGlobalTestEnv(t)
	a := e.addItem(e.adevt, 1, "open")
	b := e.addItem(e.tf, 1, "open")
	e.relate(a, b, model.RelationRelatesTo)
	_ = e.memberRepo.Add(context.Background(), &model.ProjectMember{
		ID: uuid.New(), ProjectID: e.tf.ProjectID, UserID: e.info.UserID, Role: model.ProjectRoleMember,
	})

	w := e.get(t, "?namespace=personal&include=relations", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Data         []map[string]interface{} `json:"data"`
		Relations    []map[string]interface{} `json:"relations"`
		RelatedItems []map[string]interface{} `json:"related_items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 {
		t.Fatalf("rows = %d, want only the personal item", len(body.Data))
	}
	if len(body.Relations) != 1 {
		t.Fatalf("relations = %v, want one edge", body.Relations)
	}
	if len(body.RelatedItems) != 1 {
		t.Fatalf("related_items = %v, want the TF item", body.RelatedItems)
	}
	got := body.RelatedItems[0]
	for k, want := range map[string]interface{}{
		"id": b.ID.String(), "display_id": "TF-1", "project_key": "TF", "namespace_slug": "team",
	} {
		if got[k] != want {
			t.Errorf("related_items[0][%q] = %v, want %v", k, got[k], want)
		}
	}
}

func TestGlobalItems_IncludeRelations_EndInUnjoinedProjectLeftOut(t *testing.T) {
	e := newGlobalTestEnv(t)
	a := e.addItem(e.adevt, 1, "open")
	b := e.addItem(e.tf, 1, "open")
	e.relate(a, b, model.RelationRelatesTo)

	// Narrowed to personal, with no membership in TF: the end is unreadable.
	w := e.get(t, "?namespace=personal&include=relations", true)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	raw := decodeRawKeys(t, w)
	for _, k := range []string{"relations", "related_items"} {
		if got := string(raw[k]); got != "[]" {
			t.Errorf("%s = %s, want []", k, got)
		}
	}
}

func TestGlobalItems_InvalidInclude400(t *testing.T) {
	e := newGlobalTestEnv(t)
	w := e.get(t, "?include=children", true)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
	if got := decodeGlobalItems(t, w).Error.Message; got != "invalid include parameter: use relations" {
		t.Errorf("message = %q", got)
	}
}

// --- Agent account usage ---

// ghWorkspaces answers every lookup with ws and records the project IDs asked.
type ghWorkspaces struct {
	ws  string
	ids []uuid.UUID
}

func (f *ghWorkspaces) LoomWorkspaceForProjects(_ context.Context, ids []uuid.UUID) (string, error) {
	f.ids = ids
	return f.ws, nil
}

// withAccountUsage rebuilds the env's agent service over a loom reporting one
// account's usage, and a workspace lookup returning "weaver".
func (e *globalTestEnv) withAccountUsage() *ghWorkspaces {
	ws := &ghWorkspaces{ws: "weaver"}
	e.handler.agents = service.NewAgentSessionService(service.AgentSessionDeps{
		Sessions: e.sessions,
		Loom: &ashLoom{launch: loom.LaunchDefaults{
			Usage:            []loom.AccountUsage{{Account: "default", Plan: "max", FiveHour: &loom.UsageWindow{Pct: 42}}},
			UsageStaleAfterS: 240,
		}},
		Workspaces: ws,
	})
	return ws
}

func (e *globalTestEnv) getAgentAccounts(t *testing.T, query string) *httptest.ResponseRecorder {
	t.Helper()
	return e.getPath(t, "/api/v1/agent-sessions/accounts", query, true)
}

func TestGlobalAgentAccounts_ReturnsUsage(t *testing.T) {
	e := newGlobalTestEnv(t)
	ws := e.withAccountUsage()

	w := e.getAgentAccounts(t, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	var body struct {
		Data struct {
			Accounts []struct {
				Account  string `json:"account"`
				Plan     string `json:"plan"`
				FiveHour struct {
					Pct float64 `json:"pct"`
				} `json:"five_hour"`
			} `json:"accounts"`
			UsageStaleAfterS int `json:"usage_stale_after_s"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	if len(body.Data.Accounts) != 1 || body.Data.Accounts[0].Account != "default" || body.Data.Accounts[0].FiveHour.Pct != 42 {
		t.Errorf("accounts = %+v, want the default account at 42%%", body.Data.Accounts)
	}
	if body.Data.UsageStaleAfterS != 240 {
		t.Errorf("usage_stale_after_s = %d, want 240", body.Data.UsageStaleAfterS)
	}
	if len(ws.ids) != 2 {
		t.Errorf("workspace lookup ids = %v, want both projects", ws.ids)
	}
}

func TestGlobalAgentAccounts_ProjectNarrows(t *testing.T) {
	e := newGlobalTestEnv(t)
	ws := e.withAccountUsage()

	w := e.getAgentAccounts(t, "?project=TF")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if len(ws.ids) != 1 || ws.ids[0] != e.tf.ProjectID {
		t.Errorf("workspace lookup ids = %v, want only TF (%s)", ws.ids, e.tf.ProjectID)
	}
}

func TestGlobalAgentAccounts_NoWriteRole403(t *testing.T) {
	e := newGlobalTestEnv(t)
	ws := e.withAccountUsage()
	for i := range e.scope.scopeRows {
		e.scope.scopeRows[i].Role = model.ProjectRoleViewer
	}

	w := e.getAgentAccounts(t, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body %s", w.Code, w.Body.String())
	}
	if ws.ids != nil {
		t.Errorf("workspace lookup ran for ids %v, want no lookup", ws.ids)
	}
}

func TestGlobalAgentAccounts_NoLoomWorkspace403(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.withAccountUsage().ws = ""

	if w := e.getAgentAccounts(t, ""); w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403, body %s", w.Code, w.Body.String())
	}
}

func TestGlobalAgentAccounts_Unauthenticated401(t *testing.T) {
	e := newGlobalTestEnv(t)
	e.withAccountUsage()

	if w := e.getPath(t, "/api/v1/agent-sessions/accounts", "", false); w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401, body %s", w.Code, w.Body.String())
	}
}

func TestParseLimit(t *testing.T) {
	const maxLimit = 50
	cases := []struct {
		name    string
		query   string
		want    int
		wantMsg string
	}{
		{"missing leaves the caller's default", "", 0, ""},
		{"empty leaves the caller's default", "limit=", 0, ""},
		{"one", "limit=1", 1, ""},
		{"inside the range", "limit=20", 20, ""},
		{"at the maximum", "limit=50", 50, ""},
		{"above the maximum is clamped", "limit=51", maxLimit, ""},
		{"far above the maximum is clamped", "limit=100000", maxLimit, ""},
		{"zero", "limit=0", 0, "invalid limit parameter"},
		{"negative", "limit=-5", 0, "invalid limit parameter"},
		{"not a number", "limit=abc", 0, "invalid limit parameter"},
		{"a fraction", "limit=2.5", 0, "invalid limit parameter"},
		{"beyond int range", "limit=99999999999999999999", 0, "invalid limit parameter"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			q, err := url.ParseQuery(c.query)
			if err != nil {
				t.Fatal(err)
			}
			got, msg := parseLimit(q, maxLimit)
			if got != c.want || msg != c.wantMsg {
				t.Errorf("parseLimit(%q) = %d, %q; want %d, %q", c.query, got, msg, c.want, c.wantMsg)
			}
		})
	}
}

// withSessionAgent rebuilds the env's agent service over a session agent
// (the implementer, as the agent session tests use it) and returns it, with
// the lookups counted.
func (e *globalTestEnv) withSessionAgent() (model.AssistantAgent, *ashAgentRefs) {
	agent := ashSessionAgent("implementer", "Implementer")
	agents := service.NewAssistantAgentService(service.AssistantAgentDeps{Repo: &aahRepo{rows: []model.AssistantAgent{agent}}}).In(assistant.PlaceSession)
	refs := &ashAgentRefs{AgentSessionAgents: agents}
	e.handler.agents = service.NewAgentSessionService(service.AgentSessionDeps{Sessions: e.sessions, Loom: &ashLoom{}, Agents: refs})
	return agent, refs
}

// Every row of the global list carries agent: the key, name and icon of the
// session agent it runs as, or null; the active and the include_ended lists
// both name it, with one lookup each.
func TestGlobalAgentSessions_NamesTheAgent(t *testing.T) {
	e := newGlobalTestEnv(t)
	agent, refs := e.withSessionAgent()

	with := e.addActiveSession(e.adevt, 23)
	with.AgentID = &agent.ID
	plain := e.addActiveSession(e.tf, 7)
	endedWith := e.addLatestSession(e.adevt, 24)
	endedWith.AgentID = &agent.ID
	endedPlain := e.addLatestSession(e.tf, 8)

	check := func(query string, withID, plainID uuid.UUID) {
		t.Helper()
		before := refs.calls
		w := e.getAgentSessions(t, query)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
		}
		got := map[string]any{}
		for _, row := range decodeGlobalItems(t, w).Data {
			got[row["id"].(string)] = row["agent"]
			if _, ok := row["agent"]; !ok {
				t.Fatalf("row %v has no agent key", row)
			}
		}
		if want := (map[string]any{"key": "implementer", "name": "Implementer", "icon": "hammer"}); !reflect.DeepEqual(got[withID.String()], want) {
			t.Errorf("agent of the session with one = %v, want %v", got[withID.String()], want)
		}
		if got[plainID.String()] != nil {
			t.Errorf("agent of the plain session = %v, want null", got[plainID.String()])
		}
		if refs.calls != before+1 {
			t.Errorf("Refs calls = %d, want one per response", refs.calls-before)
		}
	}
	check("", with.ID, plain.ID)
	check("?include_ended=true", endedWith.ID, endedPlain.ID)
}
