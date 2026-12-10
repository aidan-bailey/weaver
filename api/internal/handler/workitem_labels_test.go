package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// itemLabelEnv is the work item handler wired to a label store, with project
// TEST in namespace "personal" and one repository, weaver, assigned to it. Every
// request goes through a chi router.
type itemLabelEnv struct {
	*workItemTestEnv
	store   *fakeLabelStore
	pub     *labelPublisher
	catalog *srFakeCatalog
	assign  *srFakeAssignments
	links   *srFakeLinks
	router  chi.Router

	ns     uuid.UUID
	weaver uuid.UUID // the repository named weaver
}

func newItemLabelEnv(t *testing.T) *itemLabelEnv {
	t.Helper()
	store := newFakeLabelStore()
	itemRepo := newMockWorkItemRepo()
	itemRepo.labels = store
	base := newWorkItemTestEnv(t, itemRepo)
	e := &itemLabelEnv{
		workItemTestEnv: base, store: store, pub: &labelPublisher{},
		catalog: newSRFakeCatalog(), ns: uuid.New(),
	}
	e.assign = newSRFakeAssignments(e.catalog)
	e.links = newSRFakeLinks(e.catalog, e.assign)

	project, err := base.projectRepo.GetByKey(context.Background(), "TEST")
	if err != nil {
		t.Fatal(err)
	}
	project.NamespaceID = &e.ns
	store.nsSlugs[e.ns] = "personal"
	store.projects[base.projectID] = fakeLabelProject{NamespaceID: &e.ns, Key: "TEST"}
	e.weaver = e.addRepo("weaver")
	store.catalog, store.assignments, store.links = e.catalog, e.assign, e.links
	store.projectOf = func(item uuid.UUID) (uuid.UUID, bool) {
		if it, ok := itemRepo.items[item]; ok {
			return it.ProjectID, true
		}
		return uuid.Nil, false
	}

	svc := base.handler.items
	service.WithSourceRepos(e.links, e.catalog, e.assign)(svc)
	service.WithLabels(store)(svc)
	service.WithPublisher(e.pub)(svc)
	svc.SetEmbedCache(service.NewFeatureFlagCache("semantic_search", time.Minute, labelFlagOn{}))

	h := base.handler
	r := chi.NewRouter()
	r.Route("/api/v1/{namespace}/projects/{projectKey}/items", func(r chi.Router) {
		r.Post("/", h.Create)
		r.Route("/{itemNumber}", func(r chi.Router) {
			r.Get("/", h.Get)
			r.Patch("/", h.Update)
			r.Post("/"+PathLabels, h.ChangeLabels)
		})
	})
	e.router = r
	return e
}

// addRepo puts a repository in the namespace and assigns it to project TEST.
func (e *itemLabelEnv) addRepo(name string) uuid.UUID {
	id := uuid.New()
	e.catalog.Create(context.Background(), &model.SourceRepo{ID: id, NamespaceID: e.ns, Name: name, URL: "https://example.test/" + id.String()})
	e.assign.Assign(context.Background(), e.projectID, id)
	e.store.repos[id] = fakeLabelRepo{NamespaceID: e.ns, Name: name}
	e.store.assigned[[2]uuid.UUID{e.projectID, id}] = true
	return id
}

func (e *itemLabelEnv) project(name string) uuid.UUID {
	p := e.projectID
	return e.store.put(model.Label{Scope: model.LabelScopeProject, ProjectID: &p, Name: name, Color: "#dc2626", Description: name + " label"})
}

func (e *itemLabelEnv) namespace(name string) uuid.UUID {
	ns := e.ns
	return e.store.put(model.Label{Scope: model.LabelScopeNamespace, NamespaceID: &ns, Name: name, Color: "#2563eb"})
}

func (e *itemLabelEnv) global(name string) uuid.UUID {
	return e.store.put(model.Label{Scope: model.LabelScopeGlobal, Name: name, Color: "#16a34a"})
}

func (e *itemLabelEnv) repoLabel(repo uuid.UUID, name string) uuid.UUID {
	return e.store.put(model.Label{Scope: model.LabelScopeRepository, RepositoryID: &repo, Name: name, Color: "#9333ea"})
}

func (e *itemLabelEnv) do(info *model.AuthInfo, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/personal/projects/TEST/items"+path, bytes.NewBufferString(body))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

// jsonList renders values as a JSON array.
func jsonList(v ...string) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// itemView is the part of an item response these tests read.
type itemView struct {
	ID           string   `json:"id"`
	ItemNumber   int      `json:"item_number"`
	Labels       []string `json:"labels"`
	LabelDetails []struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		Color          string `json:"color"`
		Scope          string `json:"scope"`
		RepositoryName string `json:"repository_name"`
	} `json:"label_details"`
}

func decodeItem(t *testing.T, w *httptest.ResponseRecorder, want int) itemView {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body)
	}
	var resp struct {
		Data itemView `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("bad json %q: %v", w.Body, err)
	}
	return resp.Data
}

// create makes an item through the API and returns its view.
func (e *itemLabelEnv) create(t *testing.T, body string) itemView {
	t.Helper()
	return decodeItem(t, e.do(e.info, http.MethodPost, "/", body), http.StatusCreated)
}

// createWith makes an item that carries the labels, naming each by id.
func (e *itemLabelEnv) createWith(t *testing.T, repoIDs []uuid.UUID, labels ...uuid.UUID) itemView {
	t.Helper()
	ids := make([]string, len(labels))
	for i, l := range labels {
		ids[i] = l.String()
	}
	repos := make([]string, len(repoIDs))
	for i, r := range repoIDs {
		repos[i] = r.String()
	}
	return e.create(t, fmt.Sprintf(`{"type":"task","title":"Item","labels":%s,"repository_ids":%s}`, jsonList(ids...), jsonList(repos...)))
}

func (e *itemLabelEnv) patch(info *model.AuthInfo, n int, body string) *httptest.ResponseRecorder {
	return e.do(info, http.MethodPatch, fmt.Sprintf("/%d", n), body)
}

func (e *itemLabelEnv) change(info *model.AuthInfo, n int, add, remove []string) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"add":%s,"remove":%s}`, jsonList(add...), jsonList(remove...))
	return e.do(info, http.MethodPost, fmt.Sprintf("/%d/%s", n, PathLabels), body)
}

func (e *itemLabelEnv) get(t *testing.T, n int) itemView {
	t.Helper()
	return decodeItem(t, e.do(e.info, http.MethodGet, fmt.Sprintf("/%d", n), ""), http.StatusOK)
}

// events returns the events of an item with the type, oldest first.
func (e *itemLabelEnv) events(t *testing.T, item itemView, eventType string) []model.WorkItemEvent {
	t.Helper()
	id := uuid.MustParse(item.ID)
	var out []model.WorkItemEvent
	for _, ev := range e.eventRepo.events[id] {
		if ev.EventType == eventType {
			out = append(out, ev)
		}
	}
	return out
}

// watcherLabelChanges returns the watcher notifications about the labels field.
func (e *itemLabelEnv) watcherLabelChanges() []model.WatcherEvent {
	e.pub.mu.Lock()
	defer e.pub.mu.Unlock()
	var out []model.WatcherEvent
	for _, m := range e.pub.msgs {
		if evt, ok := m.Data.(model.WatcherEvent); ok && m.Subject == "notification.watcher" && evt.FieldName == "labels" {
			out = append(out, evt)
		}
	}
	return out
}

func (e *itemLabelEnv) reindexCount() int {
	e.pub.mu.Lock()
	defer e.pub.mu.Unlock()
	n := 0
	for _, m := range e.pub.msgs {
		if m.Subject == "embed.index" {
			n++
		}
	}
	return n
}

func requireLabels(t *testing.T, got []string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if got == nil {
		got = []string{}
	}
	if !slices.Equal(got, want) {
		t.Errorf("labels = %v, want %v", got, want)
	}
}

func (e *itemLabelEnv) otherUser(role string) *model.AuthInfo {
	u := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser}
	if role != "" {
		e.memberRepo.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.projectID, UserID: u.UserID, Role: role})
	}
	return u
}

func TestCreateWorkItem_Labels_ByNameAndID(t *testing.T) {
	e := newItemLabelEnv(t)
	e.project("bug")
	api := e.repoLabel(e.weaver, "api")

	body := fmt.Sprintf(`{"type":"task","title":"Both","labels":["BUG",%q],"repository_ids":[%q]}`, api, e.weaver)
	item := e.create(t, body)

	requireLabels(t, item.Labels, "bug", "weaver/api")
	if len(item.LabelDetails) != 2 {
		t.Fatalf("label_details = %+v", item.LabelDetails)
	}
	bug, repo := item.LabelDetails[0], item.LabelDetails[1]
	if bug.Name != "bug" || bug.Color != "#dc2626" || bug.Scope != model.LabelScopeProject || bug.ID == "" {
		t.Errorf("bug detail = %+v", bug)
	}
	if repo.ID != api.String() || repo.Color != "#9333ea" || repo.RepositoryName != "weaver" {
		t.Errorf("repository detail = %+v", repo)
	}
	if got := e.events(t, item, model.WorkItemEventLabeled); len(got) != 0 {
		t.Errorf("creating an item recorded %d labeled events, want none", len(got))
	}
	if len(e.store.changes) != 1 || e.store.changes[0].By == nil || *e.store.changes[0].By != e.info.UserID || len(e.store.changes[0].Add) != 2 {
		t.Errorf("label changes = %+v, want one add of two by the creator", e.store.changes)
	}
	requireLabels(t, e.get(t, item.ItemNumber).Labels, "bug", "weaver/api")
}

func TestCreateWorkItem_Labels_RepositoryLabelNeedsItsRepository(t *testing.T) {
	e := newItemLabelEnv(t)
	api := e.repoLabel(e.weaver, "api")

	w := e.do(e.info, http.MethodPost, "/", `{"type":"task","title":"No repo","labels":["weaver/api"]}`)
	if key, _ := labelError(t, w, http.StatusBadRequest); key != "label_not_found" {
		t.Errorf("error_key = %q, want label_not_found", key)
	}
	w = e.do(e.info, http.MethodPost, "/", fmt.Sprintf(`{"type":"task","title":"No repo","labels":[%q]}`, api))
	if key, params := labelError(t, w, http.StatusBadRequest); key != "label_not_applicable" || params["label"] != api.String() {
		t.Errorf("by id: error_key %q params %v, want label_not_applicable", key, params)
	}
	if n := len(e.itemRepo.items); n != 0 {
		t.Errorf("%d items were created by the failed requests", n)
	}

	body := fmt.Sprintf(`{"type":"task","title":"With repo","labels":["weaver/api"],"repository_ids":[%q]}`, e.weaver)
	requireLabels(t, e.create(t, body).Labels, "weaver/api")
}

// The item exists once its insert succeeds, so a failed label attach must not
// turn the create into a 500 the client retries into a duplicate: the rest of
// create still runs and the response shows the item without its labels.
func TestCreateWorkItem_Labels_AttachFailureStillCreates(t *testing.T) {
	e := newItemLabelEnv(t)
	bug := e.project("bug")
	e.store.fail = map[string]error{"ChangeItemLabels": fmt.Errorf("db down")}

	item := e.createWith(t, []uuid.UUID{e.weaver}, bug)
	requireLabels(t, item.Labels)
	if len(item.LabelDetails) != 0 {
		t.Errorf("label_details = %+v, want none", item.LabelDetails)
	}
	if got := e.events(t, item, "created"); len(got) != 1 {
		t.Errorf("%d created events, want 1", len(got))
	}
	if got := e.events(t, item, model.WorkItemEventRepositoryLinked); len(got) != 1 {
		t.Errorf("%d repository_linked events, want 1: links after the attach still ran", len(got))
	}
	if n := e.reindexCount(); n != 1 {
		t.Errorf("%d embed.index events, want 1", n)
	}
	if n := len(e.itemRepo.items); n != 1 {
		t.Errorf("%d items, want 1", n)
	}
}

func TestCreateWorkItem_Labels_NoneIsFine(t *testing.T) {
	e := newItemLabelEnv(t)
	e.project("bug")
	item := e.create(t, `{"type":"task","title":"Plain","labels":["", "  "]}`)
	requireLabels(t, item.Labels)
	if len(e.store.changes) != 0 {
		t.Errorf("label changes = %+v, want none", e.store.changes)
	}
	// Absent and null labels are the same.
	requireLabels(t, e.create(t, `{"type":"task","title":"Null","labels":null}`).Labels)
	requireLabels(t, e.create(t, `{"type":"task","title":"Absent"}`).Labels)
}

func TestUpdateWorkItem_Labels_ReplacesSet(t *testing.T) {
	e := newItemLabelEnv(t)
	bug, blocked, security := e.project("bug"), e.namespace("Blocked"), e.global("security")
	item := e.createWith(t, nil, bug, blocked)
	requireLabels(t, item.Labels, "Blocked", "bug")

	w := e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":["bug",%q]}`, security))
	requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "bug", "security")

	unlabeled := e.events(t, item, model.WorkItemEventUnlabeled)
	labeled := e.events(t, item, model.WorkItemEventLabeled)
	if len(unlabeled) != 1 || len(labeled) != 1 {
		t.Fatalf("events: %d unlabeled, %d labeled, want one each", len(unlabeled), len(labeled))
	}
	if got := e.events(t, item, "labels_updated"); len(got) != 0 {
		t.Errorf("recorded %d labels_updated events, want none", len(got))
	}
	for _, c := range []struct {
		ev    model.WorkItemEvent
		id    uuid.UUID
		name  string
		color string
		scope string
	}{
		{unlabeled[0], blocked, "Blocked", "#2563eb", model.LabelScopeNamespace},
		{labeled[0], security, "security", "#16a34a", model.LabelScopeGlobal},
	} {
		md := c.ev.Metadata
		if md["label_id"] != c.id.String() || md["label_name"] != c.name || md["label_color"] != c.color || md["label_scope"] != c.scope {
			t.Errorf("%s metadata = %v", c.ev.EventType, md)
		}
		if _, ok := md["repository_id"]; ok {
			t.Errorf("%s metadata of a non-repository label has a repository: %v", c.ev.EventType, md)
		}
		if c.ev.Visibility != model.VisibilityInternal || c.ev.ActorID == nil || *c.ev.ActorID != e.info.UserID {
			t.Errorf("%s visibility %q actor %v", c.ev.EventType, c.ev.Visibility, c.ev.ActorID)
		}
	}
	changes := e.watcherLabelChanges()
	if len(changes) != 1 || changes[0].OldValue != "Blocked, bug" || changes[0].NewValue != "bug, security" {
		t.Errorf("watcher notifications = %+v, want one from \"Blocked, bug\" to \"bug, security\"", changes)
	}
	if e.reindexCount() != 2 { // the create and the update
		t.Errorf("re-indexed %d times, want 2", e.reindexCount())
	}
}

func TestUpdateWorkItem_Labels_RepositoryLabelEventNamesItsRepository(t *testing.T) {
	e := newItemLabelEnv(t)
	api := e.repoLabel(e.weaver, "api")
	item := e.createWith(t, []uuid.UUID{e.weaver})

	requireLabels(t, decodeItem(t, e.patch(e.info, item.ItemNumber, `{"labels":["weaver/api"]}`), http.StatusOK).Labels, "weaver/api")
	labeled := e.events(t, item, model.WorkItemEventLabeled)
	if len(labeled) != 1 {
		t.Fatalf("%d labeled events, want 1", len(labeled))
	}
	md := labeled[0].Metadata
	if md["label_id"] != api.String() || md["label_name"] != "api" || md["label_scope"] != model.LabelScopeRepository ||
		md["repository_id"] != e.weaver.String() || md["repository_name"] != "weaver" {
		t.Errorf("metadata = %v", md)
	}
}

func TestUpdateWorkItem_Labels_RoundTrip(t *testing.T) {
	e := newItemLabelEnv(t)
	bug, security, api := e.project("bug"), e.global("security"), e.repoLabel(e.weaver, "api")
	item := e.createWith(t, []uuid.UUID{e.weaver}, bug, security, api)
	got := e.get(t, item.ItemNumber)
	requireLabels(t, got.Labels, "bug", "security", "weaver/api")

	w := e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":%s}`, jsonList(got.Labels...)))
	requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "bug", "security", "weaver/api")
	ids := make([]string, len(got.LabelDetails))
	for i, d := range got.LabelDetails {
		ids[i] = d.ID
	}
	w = e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":%s}`, jsonList(ids...)))
	requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "bug", "security", "weaver/api")

	for _, typ := range []string{model.WorkItemEventLabeled, model.WorkItemEventUnlabeled, "labels_updated"} {
		if evs := e.events(t, item, typ); len(evs) != 0 {
			t.Errorf("%d %s events after a round trip, want none", len(evs), typ)
		}
	}
	if len(e.store.changes) != 1 {
		t.Errorf("%d label writes, want only the create's", len(e.store.changes))
	}
	if len(e.watcherLabelChanges()) != 0 {
		t.Errorf("watchers were told about labels that did not change")
	}
}

func TestUpdateWorkItem_Labels_UnknownName(t *testing.T) {
	e := newItemLabelEnv(t)
	bug := e.project("bug")
	item := e.createWith(t, nil, bug)

	w := e.patch(e.info, item.ItemNumber, `{"title":"Renamed","labels":["ghost","bug","typo"]}`)
	key, params := labelError(t, w, http.StatusBadRequest)
	if key != "label_not_found" || params["names"] != "ghost, typo" {
		t.Errorf("error_key %q params %v, want label_not_found with names \"ghost, typo\"", key, params)
	}
	got := e.get(t, item.ItemNumber)
	requireLabels(t, got.Labels, "bug")
	if len(e.store.changes) != 1 {
		t.Errorf("%d label writes, want only the create's", len(e.store.changes))
	}
	if evs := e.eventRepo.events[uuid.MustParse(item.ID)]; len(evs) != 1 || evs[0].EventType != "created" {
		t.Errorf("a rejected update recorded events: %+v", evs)
	}
}

func TestUpdateWorkItem_Labels_Ambiguous(t *testing.T) {
	e := newItemLabelEnv(t)
	loom := e.addRepo("loom")
	wTests, lTests := e.repoLabel(e.weaver, "tests"), e.repoLabel(loom, "tests")
	item := e.createWith(t, []uuid.UUID{e.weaver, loom})

	w := e.patch(e.info, item.ItemNumber, `{"labels":["tests"]}`)
	key, params := labelError(t, w, http.StatusBadRequest)
	if key != "label_ambiguous" || params["name"] != "tests" {
		t.Fatalf("error_key %q params %v", key, params)
	}
	cands, _ := params["candidates"].(string)
	for _, want := range []string{"weaver/tests (" + wTests.String() + ")", "loom/tests (" + lTests.String() + ")"} {
		if !strings.Contains(cands, want) {
			t.Errorf("candidates %q lack %q", cands, want)
		}
	}
	// The qualified name and the id both settle it.
	requireLabels(t, decodeItem(t, e.patch(e.info, item.ItemNumber, `{"labels":["loom/tests"]}`), http.StatusOK).Labels, "loom/tests")
	requireLabels(t, decodeItem(t, e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":[%q]}`, wTests)), http.StatusOK).Labels, "weaver/tests")
}

func TestUpdateWorkItem_Labels_NotApplicable(t *testing.T) {
	e := newItemLabelEnv(t)
	item := e.createWith(t, nil)
	elsewhere := uuid.New()
	other := e.store.put(model.Label{Scope: model.LabelScopeProject, ProjectID: &elsewhere, Name: "theirs", Color: "#64748b"})

	w := e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":[%q]}`, other))
	key, params := labelError(t, w, http.StatusBadRequest)
	if key != "label_not_applicable" || params["label"] != other.String() {
		t.Errorf("error_key %q params %v, want label_not_applicable for %s", key, params, other)
	}
	// A label that does not exist is no different.
	missing := uuid.NewString()
	if key, _ := labelError(t, e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":[%q]}`, missing)), http.StatusBadRequest); key != "label_not_applicable" {
		t.Errorf("unknown id: error_key %q", key)
	}
	// By name, a label of a repository the item is not linked to is unknown.
	e.repoLabel(e.weaver, "api")
	if key, _ := labelError(t, e.patch(e.info, item.ItemNumber, `{"labels":["weaver/api"]}`), http.StatusBadRequest); key != "label_not_found" {
		t.Errorf("unlinked repository by name: error_key %q", key)
	}
}

func TestUpdateWorkItem_Labels_NullClears(t *testing.T) {
	e := newItemLabelEnv(t)
	bug, security := e.project("bug"), e.global("security")
	item := e.createWith(t, nil, bug, security)

	for _, body := range []string{`{"labels":null}`, `{"labels":[]}`} {
		t.Run(body, func(t *testing.T) {
			requireLabels(t, e.get(t, item.ItemNumber).Labels, "bug", "security")
			requireLabels(t, decodeItem(t, e.patch(e.info, item.ItemNumber, body), http.StatusOK).Labels)
			requireLabels(t, e.get(t, item.ItemNumber).Labels)
			e.store.attach(uuid.MustParse(item.ID), e.projectID, bug)
			e.store.attach(uuid.MustParse(item.ID), e.projectID, security)
		})
	}
	if got := e.events(t, item, model.WorkItemEventUnlabeled); len(got) != 4 {
		t.Errorf("%d unlabeled events, want 4 (two per clear)", len(got))
	}
}

func TestUpdateWorkItem_Labels_Limit(t *testing.T) {
	e := newItemLabelEnv(t)
	names := make([]string, model.MaxWorkItemLabels+1)
	for i := range names {
		names[i] = fmt.Sprintf("label-%02d", i)
		e.project(names[i])
	}
	item := e.createWith(t, nil)

	w := e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":%s}`, jsonList(names...)))
	key, params := labelError(t, w, http.StatusBadRequest)
	if key != "label_limit_exceeded" || params["max"] != "50" {
		t.Errorf("error_key %q params %v, want label_limit_exceeded with max 50", key, params)
	}
	requireLabels(t, e.get(t, item.ItemNumber).Labels)

	w = e.do(e.info, http.MethodPost, "/", fmt.Sprintf(`{"type":"task","title":"Too many","labels":%s}`, jsonList(names...)))
	if key, _ := labelError(t, w, http.StatusBadRequest); key != "label_limit_exceeded" {
		t.Errorf("create: error_key %q", key)
	}

	// Fifty, and the same label spelled three ways, are fine.
	got := decodeItem(t, e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":%s}`, jsonList(append(names[:50:50], "LABEL-00", "label-00")...))), http.StatusOK)
	if len(got.Labels) != model.MaxWorkItemLabels {
		t.Errorf("%d labels, want %d", len(got.Labels), model.MaxWorkItemLabels)
	}
}

func TestChangeItemLabels_AddRemove(t *testing.T) {
	e := newItemLabelEnv(t)
	bug, security := e.project("bug"), e.global("security")
	item := e.createWith(t, nil, bug)

	got := decodeItem(t, e.change(e.info, item.ItemNumber, []string{"security"}, []string{"bug"}), http.StatusOK)
	requireLabels(t, got.Labels, "security")
	if n := len(e.events(t, item, model.WorkItemEventLabeled)); n != 1 {
		t.Errorf("%d labeled events, want 1", n)
	}
	unlabeled := e.events(t, item, model.WorkItemEventUnlabeled)
	if len(unlabeled) != 1 || unlabeled[0].Metadata["label_id"] != bug.String() {
		t.Errorf("unlabeled events = %+v", unlabeled)
	}
	if ch := e.watcherLabelChanges(); len(ch) != 1 || ch[0].OldValue != "bug" || ch[0].NewValue != "security" {
		t.Errorf("watcher notifications = %+v", ch)
	}
	if e.reindexCount() != 2 { // the create and the change
		t.Errorf("re-indexed %d times, want 2", e.reindexCount())
	}
	writes := len(e.store.changes)

	// Adding what is there and removing what is not changes nothing.
	got = decodeItem(t, e.change(e.info, item.ItemNumber, []string{"SECURITY", security.String()}, []string{"bug"}), http.StatusOK)
	requireLabels(t, got.Labels, "security")
	if n := len(e.events(t, item, model.WorkItemEventLabeled)); n != 1 {
		t.Errorf("%d labeled events after a no-op, want 1", n)
	}
	if n := len(e.events(t, item, model.WorkItemEventUnlabeled)); n != 1 {
		t.Errorf("%d unlabeled events after a no-op, want 1", n)
	}
	if len(e.store.changes) != writes || len(e.watcherLabelChanges()) != 1 {
		t.Errorf("a no-op wrote labels or told watchers")
	}

	// Either list, or both, may be left out.
	w := e.do(e.info, http.MethodPost, fmt.Sprintf("/%d/%s", item.ItemNumber, PathLabels), `{"add":["bug"]}`)
	requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "bug", "security")
	w = e.do(e.info, http.MethodPost, fmt.Sprintf("/%d/%s", item.ItemNumber, PathLabels), `{"remove":["bug"]}`)
	requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "security")
	w = e.do(e.info, http.MethodPost, fmt.Sprintf("/%d/%s", item.ItemNumber, PathLabels), `{}`)
	requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "security")
}

func TestChangeItemLabels_Errors(t *testing.T) {
	e := newItemLabelEnv(t)
	e.project("bug")
	item := e.createWith(t, nil)
	path := fmt.Sprintf("/%d/%s", item.ItemNumber, PathLabels)

	if key, params := labelError(t, e.change(e.info, item.ItemNumber, []string{"ghost"}, nil), http.StatusBadRequest); key != "label_not_found" || params["names"] != "ghost" {
		t.Errorf("unknown add: %q %v", key, params)
	}
	if key, _ := labelError(t, e.change(e.info, item.ItemNumber, nil, []string{"ghost"}), http.StatusBadRequest); key != "label_not_found" {
		t.Errorf("unknown remove: %q", key)
	}
	if w := e.do(e.info, http.MethodPost, path, `{"add":`); w.Code != http.StatusBadRequest {
		t.Errorf("bad body: %d", w.Code)
	}
	if w := e.do(e.info, http.MethodPost, path, `{"add":"bug"}`); w.Code != http.StatusBadRequest {
		t.Errorf("add as a string: %d", w.Code)
	}
	if w := e.do(nil, http.MethodPost, path, `{}`); w.Code != http.StatusUnauthorized {
		t.Errorf("no auth: %d", w.Code)
	}
	if w := e.do(e.info, http.MethodPost, "/999/"+PathLabels, `{}`); w.Code != http.StatusNotFound {
		t.Errorf("unknown item: %d", w.Code)
	}
	if w := e.do(e.info, http.MethodPost, "/x/"+PathLabels, `{}`); w.Code != http.StatusBadRequest {
		t.Errorf("bad item number: %d", w.Code)
	}
	e.store.fail = map[string]error{"ChangeItemLabels": fmt.Errorf("db down")}
	if w := e.change(e.info, item.ItemNumber, []string{"bug"}, nil); w.Code != http.StatusInternalServerError {
		t.Errorf("store failure: %d", w.Code)
	}
}

func TestChangeItemLabels_LimitCountsAfterRemoval(t *testing.T) {
	e := newItemLabelEnv(t)
	names := make([]string, model.MaxWorkItemLabels+1)
	ids := make([]uuid.UUID, len(names))
	for i := range names {
		names[i] = fmt.Sprintf("label-%02d", i)
		ids[i] = e.project(names[i])
	}
	item := e.createWith(t, nil, ids[:50]...)
	if got := e.get(t, item.ItemNumber); len(got.Labels) != 50 {
		t.Fatalf("seeded %d labels, want 50", len(got.Labels))
	}

	w := e.change(e.info, item.ItemNumber, []string{names[50]}, []string{names[0]})
	if got := decodeItem(t, w, http.StatusOK); len(got.Labels) != 50 {
		t.Errorf("%d labels after swapping one, want 50", len(got.Labels))
	}
	key, params := labelError(t, e.change(e.info, item.ItemNumber, []string{names[0]}, nil), http.StatusBadRequest)
	if key != "label_limit_exceeded" || params["max"] != "50" {
		t.Errorf("error_key %q params %v", key, params)
	}
	if got := e.get(t, item.ItemNumber); len(got.Labels) != 50 {
		t.Errorf("a refused add changed the set to %d labels", len(got.Labels))
	}
}

func TestChangeItemLabels_Permissions(t *testing.T) {
	e := newItemLabelEnv(t)
	bug := e.project("bug")
	item := e.createWith(t, nil)

	viewer, member, outsider := e.otherUser(model.ProjectRoleViewer), e.otherUser(model.ProjectRoleMember), e.otherUser("")
	if w := e.change(viewer, item.ItemNumber, []string{"bug"}, nil); w.Code != http.StatusForbidden {
		t.Errorf("viewer: %d, want 403", w.Code)
	}
	if w := e.change(outsider, item.ItemNumber, []string{"bug"}, nil); w.Code != http.StatusNotFound {
		t.Errorf("outsider: %d, want 404", w.Code)
	}
	requireLabels(t, e.get(t, item.ItemNumber).Labels)

	requireLabels(t, decodeItem(t, e.change(member, item.ItemNumber, []string{"bug"}, nil), http.StatusOK).Labels, "bug")
	if last := e.store.changes[len(e.store.changes)-1]; last.By == nil || *last.By != member.UserID {
		t.Errorf("attachment recorded for %v, want the member", last.By)
	}

	system := &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyID: uuid.New(), KeyName: "ci"}
	requireLabels(t, decodeItem(t, e.change(system, item.ItemNumber, nil, []string{"bug"}), http.StatusOK).Labels)
	unlabeled := e.events(t, item, model.WorkItemEventUnlabeled)
	if len(unlabeled) != 1 || unlabeled[0].ActorID != nil || unlabeled[0].ActorType != model.ActorTypeSystemKey || unlabeled[0].Metadata["label_id"] != bug.String() {
		t.Errorf("system key event = %+v", unlabeled)
	}
	requireLabels(t, decodeItem(t, e.change(system, item.ItemNumber, []string{"bug"}, nil), http.StatusOK).Labels, "bug")
	if last := e.store.changes[len(e.store.changes)-1]; last.By != nil {
		t.Errorf("a system key's attachment recorded for %v, want nobody", last.By)
	}
}

func TestChangeItemLabels_HidesLabelsOfDeletedRepository(t *testing.T) {
	e := newItemLabelEnv(t)
	api := e.repoLabel(e.weaver, "api")
	bug := e.project("bug")
	item := e.createWith(t, []uuid.UUID{e.weaver}, bug, api)
	requireLabels(t, e.get(t, item.ItemNumber).Labels, "bug", "weaver/api")

	repo := e.store.repos[e.weaver]
	repo.Deleted = true
	e.store.repos[e.weaver] = repo
	requireLabels(t, e.get(t, item.ItemNumber).Labels, "bug")
}

func TestWorkItemService_RecordLabelsStripped(t *testing.T) {
	e := newItemLabelEnv(t)
	a, b := e.createWith(t, nil), e.createWith(t, nil)
	idA, idB := uuid.MustParse(a.ID), uuid.MustParse(b.ID)
	repo := e.weaver
	label := model.ItemLabel{ID: uuid.New(), Name: "api", Color: "#9333ea", Scope: model.LabelScopeRepository, RepositoryID: &repo, RepositoryName: "weaver"}
	other := model.ItemLabel{ID: uuid.New(), Name: "bug", Color: "#dc2626", Scope: model.LabelScopeProject}
	reindexed := e.reindexCount()

	e.handler.items.RecordLabelsStripped(context.Background(), e.info, []model.StrippedLabel{
		{WorkItemID: idA, ProjectID: e.projectID, Label: label},
		{WorkItemID: idA, ProjectID: e.projectID, Label: other},
		{WorkItemID: idB, ProjectID: e.projectID, Label: label},
	})

	evs := e.events(t, a, model.WorkItemEventUnlabeled)
	if len(evs) != 2 {
		t.Fatalf("%d unlabeled events on the first item, want 2", len(evs))
	}
	md := evs[0].Metadata
	if md["label_id"] != label.ID.String() || md["label_name"] != "api" || md["label_color"] != "#9333ea" ||
		md["label_scope"] != model.LabelScopeRepository || md["repository_id"] != repo.String() || md["repository_name"] != "weaver" {
		t.Errorf("metadata = %v", md)
	}
	if evs[0].Visibility != model.VisibilityInternal {
		t.Errorf("visibility = %q", evs[0].Visibility)
	}
	if n := len(e.events(t, b, model.WorkItemEventUnlabeled)); n != 1 {
		t.Errorf("%d unlabeled events on the second item, want 1", n)
	}
	if got := e.reindexCount() - reindexed; got != 2 {
		t.Errorf("re-indexed %d items, want one re-index per item (2)", got)
	}

	// Nothing stripped, nothing recorded.
	before := len(e.eventRepo.events[idA])
	e.handler.items.RecordLabelsStripped(context.Background(), e.info, nil)
	if len(e.eventRepo.events[idA]) != before || e.reindexCount()-reindexed != 2 {
		t.Errorf("an empty strip recorded something")
	}
}

func TestWorkItemLabels_NotConfigured(t *testing.T) {
	// A service built without WithLabels has no label reach: no labels is
	// fine, and any name is unknown.
	h, info, _ := workItemTestSetup(t)
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewBufferString(body))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("projectKey", "TEST")
		req = req.WithContext(model.ContextWithAuthInfo(context.WithValue(req.Context(), chi.RouteCtxKey, rctx), info))
		w := httptest.NewRecorder()
		h.Create(w, req)
		return w
	}
	if w := post(`{"type":"task","title":"Plain","labels":[]}`); w.Code != http.StatusCreated {
		t.Errorf("no labels: %d %s", w.Code, w.Body)
	}
	if key, _ := labelError(t, post(`{"type":"task","title":"Named","labels":["bug"]}`), http.StatusBadRequest); key != "label_not_found" {
		t.Errorf("error_key = %q", key)
	}
}

// staleLabelEnv has an item that carries weaver/api although the item is not
// linked to weaver, so the label no longer reaches it.
func staleLabelEnv(t *testing.T) (*itemLabelEnv, itemView, uuid.UUID) {
	t.Helper()
	e := newItemLabelEnv(t)
	api := e.repoLabel(e.weaver, "api")
	item := e.createWith(t, nil)
	e.store.attach(uuid.MustParse(item.ID), e.projectID, api)
	requireLabels(t, e.get(t, item.ItemNumber).Labels, "weaver/api")
	return e, item, api
}

func TestChangeItemLabels_RemoveLabelThatNoLongerReaches(t *testing.T) {
	for _, entry := range []string{"weaver/api", "WEAVER/API", ""} {
		t.Run("by "+map[bool]string{true: "id", false: "name " + entry}[entry == ""], func(t *testing.T) {
			e, item, api := staleLabelEnv(t)
			if entry == "" {
				entry = api.String()
			}
			w := e.change(e.info, item.ItemNumber, nil, []string{entry})
			requireLabels(t, decodeItem(t, w, http.StatusOK).Labels)
			requireLabels(t, e.get(t, item.ItemNumber).Labels)
			evs := e.events(t, item, model.WorkItemEventUnlabeled)
			if len(evs) != 1 || evs[0].Metadata["label_id"] != api.String() || evs[0].Metadata["repository_name"] != "weaver" {
				t.Errorf("unlabeled events = %+v", evs)
			}
		})
	}
}

func TestUpdateWorkItem_Labels_RoundTripKeepsLabelThatNoLongerReaches(t *testing.T) {
	e, item, api := staleLabelEnv(t)
	bug := e.project("bug")
	got := e.get(t, item.ItemNumber)

	for _, body := range []string{fmt.Sprintf(`{"labels":%s}`, jsonList(got.Labels...)), fmt.Sprintf(`{"labels":[%q]}`, api)} {
		w := e.patch(e.info, item.ItemNumber, body)
		requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "weaver/api")
	}
	for _, typ := range []string{model.WorkItemEventLabeled, model.WorkItemEventUnlabeled} {
		if evs := e.events(t, item, typ); len(evs) != 0 {
			t.Errorf("%d %s events after a round trip, want none", len(evs), typ)
		}
	}
	if len(e.store.changes) != 0 {
		t.Errorf("%d label writes after round trips, want none", len(e.store.changes))
	}

	// Keeping it while adding another works too; dropping it removes it.
	w := e.patch(e.info, item.ItemNumber, `{"labels":["weaver/api","bug"]}`)
	requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "bug", "weaver/api")
	w = e.patch(e.info, item.ItemNumber, fmt.Sprintf(`{"labels":[%q]}`, bug))
	requireLabels(t, decodeItem(t, w, http.StatusOK).Labels, "bug")
}

func TestChangeItemLabels_AddLabelThatDoesNotReach(t *testing.T) {
	e := newItemLabelEnv(t)
	api := e.repoLabel(e.weaver, "api") // weaver is not linked to the item
	item := e.createWith(t, nil)

	if key, _ := labelError(t, e.change(e.info, item.ItemNumber, []string{"weaver/api"}, nil), http.StatusBadRequest); key != "label_not_found" {
		t.Errorf("by name: error_key %q", key)
	}
	if key, _ := labelError(t, e.change(e.info, item.ItemNumber, []string{api.String()}, nil), http.StatusBadRequest); key != "label_not_applicable" {
		t.Errorf("by id: error_key %q", key)
	}
	requireLabels(t, e.get(t, item.ItemNumber).Labels)
}
