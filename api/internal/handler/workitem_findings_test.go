package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// findingStoreFake is the findings store of the handler tests: it answers
// from a list of findings and records how it was called.
type findingStoreFake struct {
	findings []model.ItemFinding
	counts   map[uuid.UUID]int

	listIncludeDismissed []bool
	dismissed, restored  []uuid.UUID
}

func (f *findingStoreFake) ListForItem(_ context.Context, _ uuid.UUID, includeDismissed bool) ([]model.ItemFinding, error) {
	f.listIncludeDismissed = append(f.listIncludeDismissed, includeDismissed)
	return f.findings, nil
}

func (f *findingStoreFake) GetForItem(_ context.Context, _, findingID uuid.UUID) (*model.ItemFinding, error) {
	for i := range f.findings {
		if f.findings[i].ID == findingID {
			return &f.findings[i], nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *findingStoreFake) CountOpen(context.Context, []uuid.UUID) (map[uuid.UUID]int, error) {
	return f.counts, nil
}

func (f *findingStoreFake) Dismiss(_ context.Context, id uuid.UUID, _ *uuid.UUID, _ time.Time) (bool, error) {
	f.dismissed = append(f.dismissed, id)
	return true, nil
}

func (f *findingStoreFake) Restore(_ context.Context, id uuid.UUID) (model.FindingRestoreResult, error) {
	f.restored = append(f.restored, id)
	return model.FindingRestored, nil
}

// findingFlags is a settings store with every flag on or every flag off.
type findingFlags bool

func (findingFlags) Upsert(context.Context, *model.SystemSetting) error { return nil }
func (f findingFlags) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	if !f {
		return nil, model.ErrNotFound
	}
	return &model.SystemSetting{Key: key, Value: json.RawMessage("true")}, nil
}
func (findingFlags) List(context.Context) ([]model.SystemSetting, error) { return nil, nil }
func (findingFlags) Delete(context.Context, string) error                { return nil }

// findingsEnv is a work item handler with the item routes wired as main.go
// wires them, a findings store, and an item in TEST.
type findingsEnv struct {
	*workItemTestEnv
	router chi.Router
	store  *findingStoreFake
	item   *model.WorkItem
}

func newFindingsEnv(t *testing.T, on bool) *findingsEnv {
	t.Helper()
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	store := &findingStoreFake{}
	env.handler.items.SetItemFindings(store)
	env.handler.items.SetItemCheckCache(service.NewFeatureFlagCache(model.SettingFeatureItemChecks, time.Hour, findingFlags(on)))

	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(model.ContextWithAuthInfo(req.Context(), env.info)))
		})
	})
	r.Route("/api/v1/default/projects/{projectKey}/items/{itemNumber}", func(r chi.Router) {
		// As in cmd/server/main.go, the item routes sit behind the group that
		// turns a customer away.
		r.Use(middleware.ExcludeCustomer(env.projectRepo, env.memberRepo))
		r.Get("/", env.handler.Get)
		r.Route("/"+PathFindings, func(r chi.Router) {
			r.Get("/", env.handler.ListFindings)
			r.Post("/{findingId}/dismiss", env.handler.DismissFinding)
			r.Post("/{findingId}/restore", env.handler.RestoreFinding)
		})
	})

	e := &findingsEnv{workItemTestEnv: env, router: r, store: store}
	e.item = env.addItem(t, env.projectID, "subject")
	store.findings = []model.ItemFinding{{
		ID: uuid.New(), Kind: model.FindingConflict, Confidence: model.FindingConfidenceHigh,
		Explanation: "they disagree", Statement: "this wants a", OtherStatement: "that wants b",
		Other: model.ItemFindingOther{
			ID: uuid.New(), DisplayID: "TEST-2", ProjectKey: "TEST", ItemNumber: 2,
			Title: "the other", Status: "open", StatusCategory: model.CategoryTodo,
		},
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC),
	}}
	return e
}

func (e *findingsEnv) send(method, projectKey string, itemNumber int, suffix string) *httptest.ResponseRecorder {
	path := "/api/v1/default/projects/" + projectKey + "/items/" + strconv.Itoa(itemNumber) + suffix
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func (e *findingsEnv) findingPath(id, action string) string {
	return "/" + PathFindings + "/" + id + "/" + action
}

func jsonKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestFindings_List(t *testing.T) {
	e := newFindingsEnv(t, true)
	f := e.store.findings[0]
	w := e.send(http.MethodGet, "TEST", e.item.ItemNumber, "/"+PathFindings+"/")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data) != 1 {
		t.Fatalf("data = %v, want one finding", body.Data)
	}
	got := body.Data[0]
	wantKeys := []string{"confidence", "created_at", "dismissed_at", "dismissed_by", "explanation", "id", "kind",
		"other", "other_statement", "statement", "updated_at"}
	if keys := jsonKeys(got); !equalStrings(keys, wantKeys) {
		t.Fatalf("keys = %v, want %v", keys, wantKeys)
	}
	if got["id"] != f.ID.String() || got["kind"] != "conflict" || got["confidence"] != "high" ||
		got["explanation"] != "they disagree" || got["statement"] != "this wants a" || got["other_statement"] != "that wants b" {
		t.Fatalf("finding = %v", got)
	}
	if got["dismissed_at"] != nil || got["dismissed_by"] != nil {
		t.Fatalf("dismissed_at = %v, dismissed_by = %v, want null for an open finding", got["dismissed_at"], got["dismissed_by"])
	}
	if got["created_at"] != "2026-12-01T10:00:00Z" || got["updated_at"] != "2026-12-02T10:00:00Z" {
		t.Fatalf("times = %v, %v, want RFC 3339 UTC", got["created_at"], got["updated_at"])
	}
	other, _ := got["other"].(map[string]any)
	wantOther := map[string]any{"display_id": "TEST-2", "project_key": "TEST", "item_number": float64(2),
		"title": "the other", "status": "open", "status_category": "todo"}
	if len(other) != len(wantOther) {
		t.Fatalf("other = %v, want exactly %v", other, wantOther)
	}
	for k, v := range wantOther {
		if other[k] != v {
			t.Fatalf("other[%s] = %v, want %v", k, other[k], v)
		}
	}
}

func TestFindings_List_DismissedFinding(t *testing.T) {
	e := newFindingsEnv(t, true)
	at := time.Date(2026, 12, 3, 9, 30, 0, 0, time.FixedZone("x", 3600))
	by := uuid.New()
	e.store.findings[0].DismissedAt, e.store.findings[0].DismissedBy = &at, &by
	w := e.send(http.MethodGet, "TEST", e.item.ItemNumber, "/"+PathFindings+"/?include_dismissed=true")
	var body struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Data) != 1 {
		t.Fatalf("body %s, err %v", w.Body, err)
	}
	if body.Data[0]["dismissed_at"] != "2026-12-03T08:30:00Z" || body.Data[0]["dismissed_by"] != by.String() {
		t.Fatalf("dismissed_at = %v, dismissed_by = %v", body.Data[0]["dismissed_at"], body.Data[0]["dismissed_by"])
	}
}

func TestFindings_List_IncludeDismissed(t *testing.T) {
	cases := []struct {
		query string
		want  bool
	}{{"?include_dismissed=true", true}, {"", false}, {"?include_dismissed=1", false}, {"?include_dismissed=false", false}}
	for _, c := range cases {
		t.Run(c.query, func(t *testing.T) {
			e := newFindingsEnv(t, true)
			w := e.send(http.MethodGet, "TEST", e.item.ItemNumber, "/"+PathFindings+"/"+c.query)
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", w.Code, w.Body)
			}
			if len(e.store.listIncludeDismissed) != 1 || e.store.listIncludeDismissed[0] != c.want {
				t.Fatalf("store was asked with %v, want [%v]", e.store.listIncludeDismissed, c.want)
			}
		})
	}
}

func TestFindings_List_FeatureOff(t *testing.T) {
	e := newFindingsEnv(t, false)
	w := e.send(http.MethodGet, "TEST", e.item.ItemNumber, "/"+PathFindings+"/")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if got := w.Body.String(); got != "{\"data\":[]}\n" && got != "{\"data\":[]}" {
		t.Fatalf("body = %q, want {\"data\":[]}", got)
	}
}

func TestFindings_List_UnknownProjectNotFound(t *testing.T) {
	e := newFindingsEnv(t, true)
	if w := e.send(http.MethodGet, "NOPE", 1, "/"+PathFindings+"/"); w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestFindings_List_BadItemNumber(t *testing.T) {
	e := newFindingsEnv(t, true)
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/TEST/items/abc/"+PathFindings+"/", nil))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
}

func TestFindings_Dismiss(t *testing.T) {
	e := newFindingsEnv(t, true)
	f := e.store.findings[0]
	w := e.send(http.MethodPost, "TEST", e.item.ItemNumber, e.findingPath(f.ID.String(), "dismiss"))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if len(e.store.dismissed) != 1 || e.store.dismissed[0] != f.ID {
		t.Fatalf("dismissed = %v, want [%s]", e.store.dismissed, f.ID)
	}
}

func TestFindings_Restore(t *testing.T) {
	e := newFindingsEnv(t, true)
	f := e.store.findings[0]
	w := e.send(http.MethodPost, "TEST", e.item.ItemNumber, e.findingPath(f.ID.String(), "restore"))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status = %d, body %s", w.Code, w.Body)
	}
	if len(e.store.restored) != 1 || e.store.restored[0] != f.ID {
		t.Fatalf("restored = %v, want [%s]", e.store.restored, f.ID)
	}
}

func TestFindings_Dismiss_BadID(t *testing.T) {
	e := newFindingsEnv(t, true)
	for _, action := range []string{"dismiss", "restore"} {
		w := e.send(http.MethodPost, "TEST", e.item.ItemNumber, e.findingPath("nope", action))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", action, w.Code)
		}
	}
}

func TestFindings_Dismiss_Unknown(t *testing.T) {
	e := newFindingsEnv(t, true)
	for _, action := range []string{"dismiss", "restore"} {
		w := e.send(http.MethodPost, "TEST", e.item.ItemNumber, e.findingPath(uuid.NewString(), action))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404", action, w.Code)
		}
	}
	if len(e.store.dismissed)+len(e.store.restored) != 0 {
		t.Fatal("the store changed a finding the item does not show")
	}
}

func TestFindings_Dismiss_Viewer(t *testing.T) {
	e := newFindingsEnv(t, true)
	p := e.addProject(t, "VIEW", model.ProjectRoleViewer, nil)
	item := e.addItem(t, p.ID, "viewed")
	f := e.store.findings[0]
	for _, action := range []string{"dismiss", "restore"} {
		w := e.send(http.MethodPost, "VIEW", item.ItemNumber, e.findingPath(f.ID.String(), action))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s: status = %d, want 403", action, w.Code)
		}
	}
	if len(e.store.dismissed)+len(e.store.restored) != 0 {
		t.Fatal("a viewer changed a finding")
	}
}

// A user who is not a member of the project learns nothing of its items: the
// list, dismiss and restore all answer 404, and nothing changes.
func TestFindings_NonMember(t *testing.T) {
	e := newFindingsEnv(t, true)
	p := e.addProject(t, "OUT", "", nil)
	item := e.addItem(t, p.ID, "not yours")
	f := e.store.findings[0]

	if w := e.send(http.MethodGet, "OUT", item.ItemNumber, "/"+PathFindings+"/"); w.Code != http.StatusNotFound {
		t.Fatalf("list: status = %d, want 404, body %s", w.Code, w.Body)
	}
	for _, action := range []string{"dismiss", "restore"} {
		w := e.send(http.MethodPost, "OUT", item.ItemNumber, e.findingPath(f.ID.String(), action))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404, body %s", action, w.Code, w.Body)
		}
	}
	if len(e.store.listIncludeDismissed) != 0 || len(e.store.dismissed)+len(e.store.restored) != 0 {
		t.Fatalf("the store was reached by a non-member: lists %v, dismissed %v, restored %v",
			e.store.listIncludeDismissed, e.store.dismissed, e.store.restored)
	}
}

// A customer of the project is turned away by the middleware before the
// handler runs, on the list as on a change.
func TestFindings_Customer(t *testing.T) {
	e := newFindingsEnv(t, true)
	p := e.addProject(t, "CUST", model.ProjectRoleCustomer, nil)
	item := e.addItem(t, p.ID, "customer's")
	f := e.store.findings[0]

	if w := e.send(http.MethodGet, "CUST", item.ItemNumber, "/"+PathFindings+"/"); w.Code != http.StatusNotFound {
		t.Fatalf("list: status = %d, want 404, body %s", w.Code, w.Body)
	}
	for _, action := range []string{"dismiss", "restore"} {
		w := e.send(http.MethodPost, "CUST", item.ItemNumber, e.findingPath(f.ID.String(), action))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: status = %d, want 404, body %s", action, w.Code, w.Body)
		}
	}
	if len(e.store.listIncludeDismissed) != 0 || len(e.store.dismissed)+len(e.store.restored) != 0 {
		t.Fatal("the store was reached by a customer")
	}
}

func TestFindings_Dismiss_FeatureOff(t *testing.T) {
	e := newFindingsEnv(t, false)
	w := e.send(http.MethodPost, "TEST", e.item.ItemNumber, e.findingPath(e.store.findings[0].ID.String(), "dismiss"))
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
}

func TestWorkItemGet_OpenFindingsCount(t *testing.T) {
	for _, c := range []struct {
		name string
		on   bool
		want float64
	}{{"on", true, 2}, {"off", false, 0}} {
		t.Run(c.name, func(t *testing.T) {
			e := newFindingsEnv(t, c.on)
			e.store.counts = map[uuid.UUID]int{e.item.ID: 2}
			w := e.send(http.MethodGet, "TEST", e.item.ItemNumber, "/")
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s", w.Code, w.Body)
			}
			var body struct {
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			got, present := body.Data["open_findings_count"]
			if !present || got != c.want {
				t.Fatalf("open_findings_count = %v (present %v), want %v present", got, present, c.want)
			}
		})
	}
}
