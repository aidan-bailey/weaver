package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// reachNamespaces is the namespace lookup the label service needs.
type reachNamespaces struct{ *srFakeNamespaces }

func (r reachNamespaces) GetByID(_ context.Context, id uuid.UUID) (*model.Namespace, error) {
	for _, ns := range r.bySlug {
		if ns.ID == id {
			return ns, nil
		}
	}
	return nil, model.ErrNotFound
}

// reachEnv adds the repository and label handlers to the item-label world, so
// a test drives each operation that changes what reaches an item through the
// route a client uses. Project TEST (in namespace "personal") has the
// repository weaver assigned.
type reachEnv struct {
	*itemLabelEnv
	reach   chi.Router
	nsAdmin *model.AuthInfo
	otherNS uuid.UUID // the namespace other, which has no projects
}

func newReachEnv(t *testing.T) *reachEnv {
	t.Helper()
	e := &reachEnv{itemLabelEnv: newItemLabelEnv(t)}
	ns := &model.Namespace{ID: e.ns, Slug: "personal"}
	namespaces := reachNamespaces{&srFakeNamespaces{bySlug: map[string]*model.Namespace{"personal": ns}}}
	e.nsAdmin = &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	nsMembers := &srFakeNSMembers{roles: map[[2]uuid.UUID]string{{e.ns, e.nsAdmin.UserID}: model.NamespaceRoleAdmin}}

	repos := service.NewSourceRepoService(service.SourceRepoDeps{
		Repos: e.catalog, Assignments: e.assign, Namespaces: namespaces, NSMembers: nsMembers,
		Projects: e.projectRepo, Members: e.memberRepo, Encryptor: srFakeEncryptor{},
	})
	repos.SetPublisher(e.pub)
	repos.SetEmbedCache(service.NewFeatureFlagCache("semantic_search", time.Minute, labelFlagOn{}))
	repos.SetLabelOps(e.store, e.handler.items)
	sr := NewSourceRepoHandler(repos)

	labels := NewLabelHandler(service.NewLabelService(service.LabelDeps{
		Store: e.store, Namespaces: namespaces, NamespaceMembers: nsMembers,
		Projects: e.projectRepo, ProjectMembers: e.memberRepo, Repos: e.catalog, RepoLinks: e.links,
	}))

	h := e.handler
	r := chi.NewRouter()
	r.Route("/api/v1/namespaces/{slug}/repositories/{repoId}", func(r chi.Router) {
		r.Delete("/", sr.DeleteNamespace)
		r.Route("/"+PathLabels, labels.ScopeRoutes(model.LabelScopeRepository))
	})
	r.Route("/api/v1/{namespace}/projects/{projectKey}", func(r chi.Router) {
		r.Route("/repositories", func(r chi.Router) {
			r.Get("/", sr.ListProject)
			r.Post("/", sr.AssignProject)
			r.Delete("/{repoId}", sr.UnassignProject)
		})
		r.Route("/items/{itemNumber}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Post("/repositories", h.LinkRepository)
			r.Delete("/repositories/{repoId}", h.UnlinkRepository)
		})
	})
	r.Post("/api/v1/namespaces/{slug}/projects/{projectKey}/migrate", e.migrateHandler(namespaces, ns).MigrateProject)
	e.reach = r
	return e
}

// moveNamespaces, moveMembers, moveProjects and moveProjectMembers are the
// repositories NamespaceService.MigrateProject reads, with only that part
// implemented.
type moveNamespaces struct {
	service.NamespaceRepository
	bySlug map[string]*model.Namespace
}

func (m moveNamespaces) GetBySlug(_ context.Context, slug string) (*model.Namespace, error) {
	if ns, ok := m.bySlug[slug]; ok {
		return ns, nil
	}
	return nil, model.ErrNotFound
}

type moveProjects struct {
	service.NamespaceProjectRepository
	e *reachEnv
}

func (m moveProjects) GetByKeyAndNamespace(ctx context.Context, namespaceID uuid.UUID, key string) (*model.Project, error) {
	if p, ok := m.e.store.projects[m.e.projectID]; ok && p.NamespaceID != nil && *p.NamespaceID == namespaceID && key == p.Key {
		return m.e.projectRepo.GetByKey(ctx, key)
	}
	return nil, model.ErrNotFound
}

// targetNamespace is the namespace "other" the moves go to.
const targetNamespace = "other"

// migrateHandler wires a NamespaceService whose project mover is the label
// store, as main does, and whose repositories know personal and other.
func (e *reachEnv) migrateHandler(namespaces reachNamespaces, personal *model.Namespace) *NamespaceHandler {
	e.otherNS = uuid.New()
	e.store.nsSlugs[e.otherNS] = targetNamespace
	namespaces.bySlug[targetNamespace] = &model.Namespace{ID: e.otherNS, Slug: targetNamespace}
	svc := service.NewNamespaceService(moveNamespaces{bySlug: namespaces.bySlug}, nil, moveProjects{e: e}, nil, nil, nil, nil, nil)
	svc.SetProjectMover(e.store, e.handler.items)
	return NewNamespaceHandler(svc, "")
}

func (e *reachEnv) send(info *model.AuthInfo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, bytes.NewBufferString(body))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.reach.ServeHTTP(w, req)
	return w
}

const reachProject = "/personal/projects/TEST"

func (e *reachEnv) assignRepo(repo uuid.UUID) *httptest.ResponseRecorder {
	return e.send(e.info, http.MethodPost, reachProject+"/repositories", fmt.Sprintf(`{"repository_id":%q}`, repo))
}

func (e *reachEnv) unassignRepo(repo uuid.UUID) *httptest.ResponseRecorder {
	return e.send(e.info, http.MethodDelete, reachProject+"/repositories/"+repo.String(), "")
}

func (e *reachEnv) unlinkRepo(info *model.AuthInfo, item int, repo uuid.UUID) *httptest.ResponseRecorder {
	return e.send(info, http.MethodDelete, fmt.Sprintf("%s/items/%d/repositories/%s", reachProject, item, repo), "")
}

func (e *reachEnv) linkRepo(item int, repo uuid.UUID) *httptest.ResponseRecorder {
	return e.send(e.info, http.MethodPost, fmt.Sprintf("%s/items/%d/repositories", reachProject, item), fmt.Sprintf(`{"repository_id":%q}`, repo))
}

func (e *reachEnv) deleteRepo(repo uuid.UUID) *httptest.ResponseRecorder {
	return e.send(e.nsAdmin, http.MethodDelete, "/namespaces/personal/repositories/"+repo.String(), "")
}

func (e *reachEnv) itemNow(t *testing.T, n int) itemView {
	t.Helper()
	return decodeItem(t, e.send(e.info, http.MethodGet, fmt.Sprintf("%s/items/%d", reachProject, n), ""), http.StatusOK)
}

// unassignedRepo puts a repository in the namespace without assigning it.
func (e *reachEnv) unassignedRepo(name string) uuid.UUID {
	id := uuid.New()
	e.catalog.Create(context.Background(), &model.SourceRepo{ID: id, NamespaceID: e.ns, Name: name, URL: "https://example.test/" + id.String()})
	e.store.repos[id] = fakeLabelRepo{NamespaceID: e.ns, Name: name}
	return id
}

// twoItemsWithAPI makes items 1 and 2, both linked to weaver and carrying its
// api label; item 1 also carries the project label bug.
func (e *reachEnv) twoItemsWithAPI(t *testing.T) (api, bug uuid.UUID) {
	t.Helper()
	api, bug = e.repoLabel(e.weaver, "api"), e.project("bug")
	e.createWith(t, []uuid.UUID{e.weaver}, api, bug)
	e.createWith(t, []uuid.UUID{e.weaver}, api)
	return api, bug
}

func TestAssignProjectRepo_LabelClash(t *testing.T) {
	e := newReachEnv(t)
	loom := e.unassignedRepo("loom")
	e.repoLabel(loom, "Docs")
	api := e.repoLabel(loom, "api")
	projectDocs := e.project("docs")
	e.project("API")

	w := e.assignRepo(loom)
	key, params := labelError(t, w, http.StatusConflict)
	if key != "repo_label_clash" || params["names"] != "api, Docs" {
		t.Errorf("error_key %q params %v, want repo_label_clash naming api, Docs", key, params)
	}
	list := e.send(e.info, http.MethodGet, reachProject+"/repositories", "")
	if list.Code != http.StatusOK || bytes.Contains(list.Body.Bytes(), []byte(loom.String())) {
		t.Errorf("the project's repositories after a clash: %d %s", list.Code, list.Body)
	}
	if e.store.assigned[[2]uuid.UUID{e.projectID, loom}] {
		t.Errorf("a clashing assign wrote the assignment")
	}

	e.store.rename(projectDocs, "documentation")
	e.store.remove(api)
	if w := e.assignRepo(loom); w.Code != http.StatusCreated {
		t.Fatalf("assign after renaming the clash: %d %s", w.Code, w.Body)
	}
}

func TestAssignProjectRepo_NoClashIsIdempotent(t *testing.T) {
	e := newReachEnv(t)
	loom := e.unassignedRepo("loom")
	e.repoLabel(loom, "docs")
	e.project("bug")

	for i, want := range []int{http.StatusCreated, http.StatusOK} {
		if w := e.assignRepo(loom); w.Code != want {
			t.Fatalf("assign #%d: %d, want %d: %s", i+1, w.Code, want, w.Body)
		}
	}
}

// The service compares namespaces before AssignRepo takes the lock; a move
// that commits in between must still stop the assignment.
func TestAssignProjectRepo_ProjectMovedBeforeLock(t *testing.T) {
	e := newReachEnv(t)
	loom := e.unassignedRepo("loom")
	e.store.beforeLock = func() {
		if _, _, err := e.store.MoveProject(context.Background(), e.projectID, e.otherNS); err != nil {
			t.Fatalf("moving the project: %v", err)
		}
	}
	if key, _ := labelError(t, e.assignRepo(loom), http.StatusBadRequest); key != "repo_not_in_namespace" {
		t.Errorf("error_key = %q, want repo_not_in_namespace", key)
	}
	if e.store.assigned[[2]uuid.UUID{e.projectID, loom}] {
		t.Error("the repository was assigned to a project of another namespace")
	}
}

func TestUnassignProjectRepo_StripsLabels(t *testing.T) {
	e := newReachEnv(t)
	api, bug := e.twoItemsWithAPI(t)
	reindexed := e.reindexCount()

	if w := e.unassignRepo(e.weaver); w.Code != http.StatusNoContent {
		t.Fatalf("unassign: %d %s", w.Code, w.Body)
	}

	requireLabels(t, e.itemNow(t, 1).Labels, "bug")
	requireLabels(t, e.itemNow(t, 2).Labels)
	for n := 1; n <= 2; n++ {
		item := e.itemNow(t, n)
		events := e.events(t, item, model.WorkItemEventUnlabeled)
		if len(events) != 1 {
			t.Fatalf("item %d: %d unlabeled events, want 1", n, len(events))
		}
		md := events[0].Metadata
		if md["label_id"] != api.String() || md["label_name"] != "api" || md["repository_name"] != "weaver" ||
			md["repository_id"] != e.weaver.String() || md["label_scope"] != model.LabelScopeRepository {
			t.Errorf("item %d event metadata = %v", n, md)
		}
		if events[0].ActorID == nil || *events[0].ActorID != e.info.UserID {
			t.Errorf("item %d event actor = %v, want the caller", n, events[0].ActorID)
		}
	}
	if got := e.carriedBy(t, 1); len(got) != 1 || got[0] != bug {
		t.Errorf("item 1 carries %v, want only bug", got)
	}
	if n := len(e.links.links); n != 2 {
		t.Errorf("%d item-to-repository links remain, want both", n)
	}
	if got := e.reindexCount() - reindexed; got != 2 {
		t.Errorf("%d items re-indexed, want 2", got)
	}
	if n := len(e.watcherLabelChanges()); n != 0 {
		t.Errorf("watchers were told about %d label changes, want none", n)
	}

	if w := e.unassignRepo(e.weaver); w.Code != http.StatusNotFound {
		t.Errorf("second unassign: %d, want 404", w.Code)
	}
}

// carriedBy returns the ids of the labels item n carries.
func (e *reachEnv) carriedBy(t *testing.T, n int) []uuid.UUID {
	t.Helper()
	return e.store.carried(uuid.MustParse(e.itemNow(t, n).ID))
}

func TestUnassignProjectRepo_LeavesOtherProjectsAlone(t *testing.T) {
	e := newReachEnv(t)
	api := e.repoLabel(e.weaver, "api")
	other := e.createWith(t, []uuid.UUID{e.weaver}, api)
	// An item of another project that carries the label stays as it is.
	foreign, otherProject := uuid.New(), uuid.New()
	e.store.attach(foreign, otherProject, api)
	e.store.assigned[[2]uuid.UUID{otherProject, e.weaver}] = true

	if w := e.unassignRepo(e.weaver); w.Code != http.StatusNoContent {
		t.Fatalf("unassign: %d %s", w.Code, w.Body)
	}
	requireLabels(t, e.itemNow(t, other.ItemNumber).Labels)
	if got := e.store.carried(foreign); len(got) != 1 || got[0] != api {
		t.Errorf("the other project's item carries %v, want api", got)
	}
}

func TestUnlinkItemRepo_StripsLabels(t *testing.T) {
	e := newReachEnv(t)
	api, bug := e.twoItemsWithAPI(t)
	reindexed := e.reindexCount()

	if w := e.unlinkRepo(e.info, 1, e.weaver); w.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", w.Code, w.Body)
	}

	item1, item2 := e.itemNow(t, 1), e.itemNow(t, 2)
	requireLabels(t, item1.Labels, "bug")
	requireLabels(t, item2.Labels, "weaver/api")
	if got := e.carriedBy(t, 1); len(got) != 1 || got[0] != bug {
		t.Errorf("item 1 carries %v, want only bug", got)
	}
	events := e.events(t, item1, model.WorkItemEventUnlabeled)
	if len(events) != 1 {
		t.Fatalf("%d unlabeled events, want 1", len(events))
	}
	md := events[0].Metadata
	if md["label_id"] != api.String() || md["repository_name"] != "weaver" || md["repository_id"] != e.weaver.String() {
		t.Errorf("event metadata = %v", md)
	}
	if events[0].ActorID == nil || *events[0].ActorID != e.info.UserID {
		t.Errorf("event actor = %v, want the caller", events[0].ActorID)
	}
	if n := len(e.events(t, item1, model.WorkItemEventRepositoryUnlinked)); n != 1 {
		t.Errorf("%d repository_unlinked events, want 1", n)
	}
	if n := len(e.events(t, item2, model.WorkItemEventUnlabeled)); n != 0 {
		t.Errorf("the other item has %d unlabeled events", n)
	}
	if got := e.reindexCount() - reindexed; got != 1 {
		t.Errorf("%d items re-indexed, want 1", got)
	}
	if n := len(e.watcherLabelChanges()); n != 0 {
		t.Errorf("watchers were told about %d label changes, want none", n)
	}

	if w := e.unlinkRepo(e.info, 1, e.weaver); w.Code != http.StatusNotFound {
		t.Errorf("second unlink: %d, want 404", w.Code)
	}
}

func TestUnlinkItemRepo_WithoutLabelsRecordsOnlyTheUnlink(t *testing.T) {
	e := newReachEnv(t)
	item := e.createWith(t, []uuid.UUID{e.weaver})
	if w := e.unlinkRepo(e.info, item.ItemNumber, e.weaver); w.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", w.Code, w.Body)
	}
	if n := len(e.events(t, item, model.WorkItemEventUnlabeled)); n != 0 {
		t.Errorf("%d unlabeled events, want none", n)
	}
	if n := len(e.events(t, item, model.WorkItemEventRepositoryUnlinked)); n != 1 {
		t.Errorf("%d repository_unlinked events, want 1", n)
	}
}

func TestRelinkItemRepo_DoesNotRestore(t *testing.T) {
	e := newReachEnv(t)
	e.twoItemsWithAPI(t)

	if w := e.unlinkRepo(e.info, 1, e.weaver); w.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d", w.Code)
	}
	if w := e.linkRepo(1, e.weaver); w.Code != http.StatusCreated {
		t.Fatalf("link again: %d %s", w.Code, w.Body)
	}
	item := e.itemNow(t, 1)
	requireLabels(t, item.Labels, "bug")
	if n := len(e.events(t, item, model.WorkItemEventLabeled)); n != 0 {
		t.Errorf("relinking recorded %d labeled events", n)
	}

	// The same after an unassign and an assign.
	if w := e.unassignRepo(e.weaver); w.Code != http.StatusNoContent {
		t.Fatalf("unassign: %d", w.Code)
	}
	if w := e.assignRepo(e.weaver); w.Code != http.StatusCreated {
		t.Fatalf("assign again: %d %s", w.Code, w.Body)
	}
	requireLabels(t, e.itemNow(t, 2).Labels)
}

func TestDeleteNamespaceRepo_DeletesLabels(t *testing.T) {
	e := newReachEnv(t)
	api, bug := e.twoItemsWithAPI(t)
	listPath := "/namespaces/personal/repositories/" + e.weaver.String() + "/" + PathLabels
	if w := e.send(e.nsAdmin, http.MethodGet, listPath, ""); w.Code != http.StatusOK {
		t.Fatalf("listing the repository's labels before: %d %s", w.Code, w.Body)
	}
	reindexed := e.reindexCount()

	if w := e.deleteRepo(e.weaver); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}

	if w := e.send(e.nsAdmin, http.MethodGet, listPath, ""); w.Code != http.StatusNotFound {
		t.Errorf("listing the repository's labels after: %d, want 404", w.Code)
	}
	if _, ok := e.store.labels[api]; ok {
		t.Errorf("the repository's label still exists")
	}
	requireLabels(t, e.itemNow(t, 1).Labels, "bug")
	requireLabels(t, e.itemNow(t, 2).Labels)
	if got := e.carriedBy(t, 1); len(got) != 1 || got[0] != bug {
		t.Errorf("item 1 carries %v, want only bug", got)
	}
	for n := 1; n <= 2; n++ {
		if got := e.events(t, e.itemNow(t, n), model.WorkItemEventUnlabeled); len(got) != 0 {
			t.Errorf("item %d has %d unlabeled events, want none: the label is gone", n, len(got))
		}
	}
	if got := e.reindexCount() - reindexed; got != 2 {
		t.Errorf("%d items re-indexed, want 2", got)
	}

	if w := e.deleteRepo(e.weaver); w.Code != http.StatusNotFound {
		t.Errorf("second delete: %d, want 404", w.Code)
	}
}

func TestRepoReach_StoreFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		method string
		call   func(e *reachEnv) *httptest.ResponseRecorder
	}{
		{"AssignRepo", func(e *reachEnv) *httptest.ResponseRecorder { return e.assignRepo(e.unassignedRepo("loom")) }},
		{"UnassignRepo", func(e *reachEnv) *httptest.ResponseRecorder { return e.unassignRepo(e.weaver) }},
		{"UnlinkRepo", func(e *reachEnv) *httptest.ResponseRecorder { return e.unlinkRepo(e.info, 1, e.weaver) }},
		{"DeleteRepo", func(e *reachEnv) *httptest.ResponseRecorder { return e.deleteRepo(e.weaver) }},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			e := newReachEnv(t)
			e.twoItemsWithAPI(t)
			e.store.fail = map[string]error{tc.method: boom}
			if w := tc.call(e); w.Code != http.StatusInternalServerError {
				t.Errorf("status %d, want 500: %s", w.Code, w.Body)
			}
			for n := 1; n <= 2; n++ {
				if got := e.events(t, e.itemNow(t, n), model.WorkItemEventUnlabeled); len(got) != 0 {
					t.Errorf("a failed %s recorded %d unlabeled events", tc.method, len(got))
				}
			}
		})
	}
}

// moveProject moves project TEST to the namespace other, as an instance admin.
func (e *reachEnv) moveProject() *httptest.ResponseRecorder {
	admin := &model.AuthInfo{UserID: e.info.UserID, GlobalRole: model.RoleAdmin}
	return e.send(admin, http.MethodPost, "/namespaces/personal/projects/TEST/migrate", fmt.Sprintf(`{"target_namespace":%q}`, targetNamespace))
}

func (e *reachEnv) otherLabel(name string) uuid.UUID {
	ns := e.otherNS
	return e.store.put(model.Label{Scope: model.LabelScopeNamespace, NamespaceID: &ns, Name: name, Color: "#2563eb"})
}

func TestMigrateProject_LabelClash(t *testing.T) {
	e := newReachEnv(t)
	api, bug := e.twoItemsWithAPI(t)
	e.project("Urgent")
	e.project("docs")
	e.otherLabel("urgent")
	e.otherLabel("Docs")
	e.otherLabel("unrelated")

	key, params := labelError(t, e.moveProject(), http.StatusConflict)
	if key != "project_label_clash" || params["names"] != "docs, Urgent" || params["namespace"] != targetNamespace {
		t.Errorf("error_key %q params %v, want project_label_clash naming docs, Urgent in %s", key, params, targetNamespace)
	}
	if p := e.store.projects[e.projectID]; *p.NamespaceID != e.ns {
		t.Errorf("a blocked move changed the project's namespace")
	}
	if !e.store.assigned[[2]uuid.UUID{e.projectID, e.weaver}] || len(e.assign.pairs) != 1 {
		t.Errorf("a blocked move cleared the repository assignments")
	}
	requireLabels(t, e.itemNow(t, 1).Labels, "bug", "weaver/api")
	if got := e.carriedBy(t, 1); len(got) != 2 || !slices.Contains(got, api) || !slices.Contains(got, bug) {
		t.Errorf("item 1 carries %v after a blocked move, want api and bug", got)
	}
	if got := e.events(t, e.itemNow(t, 1), model.WorkItemEventUnlabeled); len(got) != 0 {
		t.Errorf("a blocked move wrote %d unlabeled events", len(got))
	}
}

func TestMigrateProject_KeepsNamespaceLabelsAsProjectLabels(t *testing.T) {
	e := newReachEnv(t)
	blocked, triage := e.namespace("blocked"), e.namespace("triage")
	targetTriage := e.otherLabel("Triage")
	item := e.createWith(t, nil, blocked, triage)
	before := e.itemNow(t, item.ItemNumber)
	if len(before.LabelDetails) != 2 || before.LabelDetails[0].Scope != model.LabelScopeNamespace {
		t.Fatalf("setup: label details %+v, want two namespace labels", before.LabelDetails)
	}

	if w := e.moveProject(); w.Code != http.StatusNoContent {
		t.Fatalf("migrate: %d %s", w.Code, w.Body)
	}

	after := e.itemNow(t, item.ItemNumber)
	requireLabels(t, after.Labels, "blocked", "Triage")
	for _, d := range after.LabelDetails {
		switch d.Name {
		case "blocked":
			if d.Scope != model.LabelScopeProject || d.Color != "#2563eb" || d.ID == blocked.String() {
				t.Errorf("blocked after the move = %+v, want a new project label with the old colour", d)
			}
		case "Triage":
			if d.Scope != model.LabelScopeNamespace || d.ID != targetTriage.String() {
				t.Errorf("Triage after the move = %+v, want the target namespace's label", d)
			}
		}
	}
	if _, ok := e.store.labels[blocked]; !ok {
		t.Errorf("the old namespace's label was deleted")
	}
	if n := len(e.events(t, after, model.WorkItemEventUnlabeled)) + len(e.events(t, after, model.WorkItemEventLabeled)); n != 0 {
		t.Errorf("converting labels wrote %d label events, want none", n)
	}
}

func TestMigrateProject_StripsRepoLabelsWithEvents(t *testing.T) {
	e := newReachEnv(t)
	api, bug := e.twoItemsWithAPI(t)
	reindexed := e.reindexCount()

	if w := e.moveProject(); w.Code != http.StatusNoContent {
		t.Fatalf("migrate: %d %s", w.Code, w.Body)
	}

	requireLabels(t, e.itemNow(t, 1).Labels, "bug")
	requireLabels(t, e.itemNow(t, 2).Labels)
	if got := e.carriedBy(t, 1); len(got) != 1 || got[0] != bug {
		t.Errorf("item 1 carries %v, want only bug", got)
	}
	for n := 1; n <= 2; n++ {
		events := e.events(t, e.itemNow(t, n), model.WorkItemEventUnlabeled)
		if len(events) != 1 {
			t.Fatalf("item %d: %d unlabeled events, want 1", n, len(events))
		}
		md := events[0].Metadata
		if md["label_id"] != api.String() || md["label_name"] != "api" || md["repository_name"] != "weaver" {
			t.Errorf("item %d event metadata = %v", n, md)
		}
	}
	if len(e.assign.pairs) != 0 || e.store.assigned[[2]uuid.UUID{e.projectID, e.weaver}] {
		t.Errorf("the project still has repository assignments")
	}
	if n := len(e.links.links); n != 2 {
		t.Errorf("%d item-to-repository links remain, want both", n)
	}
	if got := e.reindexCount() - reindexed; got != 2 {
		t.Errorf("%d items re-indexed, want 2", got)
	}
	if n := len(e.watcherLabelChanges()); n != 0 {
		t.Errorf("watchers were told about %d label changes, want none", n)
	}
}

func TestMigrateProject_StoreFailure(t *testing.T) {
	e := newReachEnv(t)
	e.twoItemsWithAPI(t)
	e.store.fail = map[string]error{"MoveProject": errors.New("boom")}
	if w := e.moveProject(); w.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500: %s", w.Code, w.Body)
	}
	for n := 1; n <= 2; n++ {
		if got := e.events(t, e.itemNow(t, n), model.WorkItemEventUnlabeled); len(got) != 0 {
			t.Errorf("a failed move recorded %d unlabeled events", len(got))
		}
	}
}
