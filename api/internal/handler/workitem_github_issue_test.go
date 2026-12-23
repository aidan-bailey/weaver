package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

const (
	ghiHandlerTitle = "SECRET-TITLE login returns 500"
	ghiHandlerToken = "enc-token-do-not-leak"
)

// ghiLinkStore is the copied issues and the links to them.
type ghiLinkStore struct {
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	project     *model.Project
	issues      []model.GitHubIssue
	links       map[[2]uuid.UUID]model.WorkItemGitHubIssue // {workItemID, issueID}
}

func (f *ghiLinkStore) GetByRepoAndNumber(_ context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error) {
	for _, i := range f.issues {
		if i.SourceRepositoryID == repoID && i.Number == number {
			return &i, nil
		}
	}
	return nil, model.ErrNotFound
}

func (f *ghiLinkStore) Link(_ context.Context, itemID, issueID, userID uuid.UUID) (bool, error) {
	key := [2]uuid.UUID{itemID, issueID}
	if _, ok := f.links[key]; ok {
		return false, nil
	}
	f.links[key] = model.WorkItemGitHubIssue{LinkedBy: &userID, LinkedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	return true, nil
}

func (f *ghiLinkStore) LinkMany(ctx context.Context, itemID uuid.UUID, issueIDs []uuid.UUID, userID uuid.UUID) error {
	for _, id := range issueIDs {
		if _, err := f.Link(ctx, itemID, id, userID); err != nil {
			return err
		}
	}
	return nil
}

func (f *ghiLinkStore) Unlink(_ context.Context, itemID, issueID uuid.UUID) error {
	key := [2]uuid.UUID{itemID, issueID}
	if _, ok := f.links[key]; !ok {
		return model.ErrNotFound
	}
	delete(f.links, key)
	return nil
}

func (f *ghiLinkStore) ListByWorkItem(_ context.Context, itemID, projectID uuid.UUID) ([]model.WorkItemGitHubIssue, error) {
	var out []model.WorkItemGitHubIssue
	for _, issue := range f.issues { // in number order, as the query's ORDER BY
		l, ok := f.links[[2]uuid.UUID{itemID, issue.ID}]
		if !ok {
			continue
		}
		repo := f.catalog.repos[issue.SourceRepositoryID]
		l.Issue, l.RepoName, l.RepoFullName = issue, repo.Name, repo.FullName
		l.Assigned = f.assignments.pairs[[2]uuid.UUID{projectID, repo.ID}]
		if !l.Assigned {
			l.Issue = model.GitHubIssue{ID: issue.ID, SourceRepositoryID: repo.ID, Number: issue.Number}
		}
		out = append(out, l)
	}
	return out, nil
}

type ghiHandlerEnv struct {
	*workItemTestEnv
	router      http.Handler
	store       *ghiLinkStore
	assignments *srFakeAssignments
	repo        *model.SourceRepo
	itemNumber  int
}

// newGHIHandlerEnv wires source repositories and issue links into the work
// item handler, with one repository assigned to project TEST, issue #7 copied
// in it and one item.
func newGHIHandlerEnv(t *testing.T) *ghiHandlerEnv {
	t.Helper()
	e := &ghiHandlerEnv{workItemTestEnv: newWorkItemTestEnv(t, newMockWorkItemRepo())}
	catalog := newSRFakeCatalog()
	e.assignments = newSRFakeAssignments(catalog)
	project, err := e.projectRepo.GetByKey(context.Background(), "TEST")
	if err != nil {
		t.Fatal(err)
	}
	nsID := uuid.New()
	project.NamespaceID = &nsID
	fullName, token := "acme/api", ghiHandlerToken
	e.repo = &model.SourceRepo{ID: uuid.New(), NamespaceID: nsID, Name: "api", FullName: &fullName, TokenEnc: &token,
		URL: "https://github.com/acme/api", Provider: model.SourceRepoProviderGitHub}
	catalog.Create(context.Background(), e.repo)
	e.assignments.Assign(context.Background(), project.ID, e.repo.ID)

	reason := "reopened"
	e.store = &ghiLinkStore{catalog: catalog, assignments: e.assignments, project: project,
		links: map[[2]uuid.UUID]model.WorkItemGitHubIssue{},
		issues: []model.GitHubIssue{{
			ID: uuid.New(), SourceRepositoryID: e.repo.ID, Number: 7, Title: ghiHandlerTitle, Body: "SECRET-BODY",
			State: model.GitHubIssueStateOpen, StateReason: &reason, HTMLURL: "https://github.com/acme/api/issues/7",
			Labels:          []model.GitHubLabel{{Name: "bug", Color: "ff0000"}},
			GitHubUpdatedAt: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC),
		}}}
	service.WithSourceRepos(newSRFakeLinks(catalog, e.assignments), catalog, e.assignments)(e.handler.items)
	service.WithGitHubIssues(e.store, e.store)(e.handler.items)

	r := chi.NewRouter()
	r.Route("/api/v1/{namespace}/projects/{projectKey}/"+PathItems, func(r chi.Router) {
		r.Post("/", e.handler.Create)
		r.Route("/{itemNumber}/"+PathIssues, func(r chi.Router) {
			r.Get("/", e.handler.ListGitHubIssues)
			r.Post("/", e.handler.LinkGitHubIssue)
			r.Delete("/{repoId}/{number}", e.handler.UnlinkGitHubIssue)
		})
	})
	e.router = r

	item, err := e.handler.items.Create(context.Background(), e.info, "TEST", service.CreateWorkItemInput{Type: "task", Title: "Item"})
	if err != nil {
		t.Fatal(err)
	}
	e.itemNumber = item.ItemNumber
	return e
}

func (e *ghiHandlerEnv) do(method, path, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1/acme/projects/TEST/items"+path, strings.NewReader(body))
	if info != nil {
		req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

// issues is the path of the item's links, with an optional suffix.
func (e *ghiHandlerEnv) issues(suffix string) string {
	return "/" + strconv.Itoa(e.itemNumber) + "/" + PathIssues + suffix
}

func (e *ghiHandlerEnv) ref() string {
	return `{"repository_id":"` + e.repo.ID.String() + `","number":7}`
}

func (e *ghiHandlerEnv) member(role string) *model.AuthInfo {
	info := &model.AuthInfo{UserID: uuid.New(), Email: "u@test.com", GlobalRole: model.RoleUser}
	if role != "" {
		_ = e.memberRepo.Add(context.Background(), &model.ProjectMember{ID: uuid.New(), ProjectID: e.projectID, UserID: info.UserID, Role: role})
	}
	return info
}

var ghiLinkKeys = []string{"assigned", "html_url", "id", "labels", "linked_at", "linked_by", "number",
	"repository", "state", "state_reason", "title", "updated_at"}

func requireLinkKeys(t *testing.T, link map[string]any) {
	t.Helper()
	keys := make([]string, 0, len(link))
	for k := range link {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, ghiLinkKeys) {
		t.Fatalf("keys = %v, want %v", keys, ghiLinkKeys)
	}
}

func TestItemIssues_LinkListUnlink(t *testing.T) {
	e := newGHIHandlerEnv(t)

	for i, want := range []int{http.StatusCreated, http.StatusOK} {
		w := e.do(http.MethodPost, e.issues(""), e.ref(), e.info)
		if w.Code != want {
			t.Fatalf("link #%d: %d, want %d: %s", i+1, w.Code, want, w.Body.String())
		}
		var link map[string]any
		srData(t, w, &link)
		requireLinkKeys(t, link)
		repo, _ := link["repository"].(map[string]any)
		if len(repo) != 3 || repo["id"] != e.repo.ID.String() || repo["name"] != "api" || repo["full_name"] != "acme/api" {
			t.Fatalf("repository = %v", link["repository"])
		}
		labels, _ := link["labels"].([]any)
		if link["id"] != e.store.issues[0].ID.String() || link["number"] != float64(7) || link["title"] != ghiHandlerTitle ||
			link["state"] != "open" || link["state_reason"] != "reopened" || len(labels) != 1 ||
			link["html_url"] != "https://github.com/acme/api/issues/7" || link["updated_at"] != "2026-03-04T05:06:07Z" ||
			link["assigned"] != true || link["linked_by"] != e.info.UserID.String() || link["linked_at"] != "2026-01-02T03:04:05Z" {
			t.Fatalf("link = %v", link)
		}
	}

	w := e.do(http.MethodGet, e.issues(""), "", e.info)
	var links []map[string]any
	srData(t, w, &links)
	if w.Code != http.StatusOK || len(links) != 1 {
		t.Fatalf("list: %d %v", w.Code, links)
	}
	requireLinkKeys(t, links[0])

	address := "/" + e.repo.ID.String() + "/7"
	if w = e.do(http.MethodDelete, e.issues(address), "", e.info); w.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", w.Code, w.Body.String())
	}
	w = e.do(http.MethodGet, e.issues(""), "", e.info)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"data":[]}` {
		t.Fatalf("list after unlink: %d %s", w.Code, w.Body.String())
	}
	if w = e.do(http.MethodDelete, e.issues(address), "", e.info); w.Code != http.StatusNotFound {
		t.Fatalf("second unlink: %d", w.Code)
	}
}

func TestItemIssues_UnassignedIsBlank(t *testing.T) {
	e := newGHIHandlerEnv(t)
	if w := e.do(http.MethodPost, e.issues(""), e.ref(), e.info); w.Code != http.StatusCreated {
		t.Fatalf("link: %d %s", w.Code, w.Body.String())
	}
	e.assignments.Unassign(context.Background(), e.projectID, e.repo.ID)

	w := e.do(http.MethodGet, e.issues(""), "", e.info)
	var links []map[string]any
	srData(t, w, &links)
	if w.Code != http.StatusOK || len(links) != 1 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	link := links[0]
	requireLinkKeys(t, link)
	for _, key := range []string{"title", "state", "state_reason", "html_url", "updated_at"} {
		if link[key] != nil {
			t.Errorf("%s = %v, want null", key, link[key])
		}
	}
	if labels, ok := link["labels"].([]any); !ok || len(labels) != 0 {
		t.Errorf("labels = %v, want []", link["labels"])
	}
	if link["assigned"] != false || link["number"] != float64(7) {
		t.Errorf("link = %v", link)
	}
	if strings.Contains(w.Body.String(), ghiHandlerTitle) {
		t.Errorf("the title left an unassigned repository: %s", w.Body.String())
	}
}

func TestItemIssues_LinkValidation(t *testing.T) {
	e := newGHIHandlerEnv(t)
	repo := e.repo.ID.String()
	cases := []struct {
		name, body string
		status     int
		key        string
	}{
		{"empty", `{}`, http.StatusBadRequest, ""},
		{"not JSON", `nope`, http.StatusBadRequest, ""},
		{"repository id", `{"repository_id":"x","number":7}`, http.StatusBadRequest, ""},
		{"number zero", `{"repository_id":"` + repo + `","number":0}`, http.StatusBadRequest, ""},
		{"number above int32", `{"repository_id":"` + repo + `","number":2147483648}`, http.StatusBadRequest, ""},
		{"number as text", `{"repository_id":"` + repo + `","number":"7"}`, http.StatusBadRequest, ""},
		{"not assigned", `{"repository_id":"` + uuid.NewString() + `","number":7}`, http.StatusBadRequest, "issue_repo_not_in_project"},
		{"unknown issue", `{"repository_id":"` + repo + `","number":999}`, http.StatusNotFound, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do(http.MethodPost, e.issues(""), tc.body, e.info)
			if w.Code != tc.status || (tc.key != "" && !strings.Contains(w.Body.String(), tc.key)) {
				t.Fatalf("status %d body %s", w.Code, w.Body.String())
			}
		})
	}
	if len(e.store.links) != 0 {
		t.Fatalf("%d links made by refused requests", len(e.store.links))
	}
	if w := e.do(http.MethodPost, e.issues(""), e.ref(), nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
}

func TestItemIssues_DeleteBadAddress(t *testing.T) {
	e := newGHIHandlerEnv(t)
	repo := e.repo.ID.String()
	for _, address := range []string{"/x/7", "/" + repo + "/0", "/" + repo + "/abc", "/" + repo + "/2147483648"} {
		if w := e.do(http.MethodDelete, e.issues(address), "", e.info); w.Code != http.StatusBadRequest {
			t.Errorf("DELETE %s: %d %s", address, w.Code, w.Body.String())
		}
	}
}

func TestItemIssues_Roles(t *testing.T) {
	e := newGHIHandlerEnv(t)
	if w := e.do(http.MethodPost, e.issues(""), e.ref(), e.info); w.Code != http.StatusCreated {
		t.Fatalf("link: %d %s", w.Code, w.Body.String())
	}
	systemKey := &model.AuthInfo{UserID: e.info.UserID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeSystem}
	cases := []struct {
		name        string
		info        *model.AuthInfo
		read, write int
	}{
		{"customer", e.member(model.ProjectRoleCustomer), http.StatusNotFound, http.StatusNotFound},
		{"non-member", e.member(""), http.StatusNotFound, http.StatusNotFound},
		{"system key", systemKey, http.StatusNotFound, http.StatusNotFound},
		{"viewer", e.member(model.ProjectRoleViewer), http.StatusOK, http.StatusForbidden},
	}
	address := e.issues("/" + e.repo.ID.String() + "/7")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if w := e.do(http.MethodGet, e.issues(""), "", tc.info); w.Code != tc.read {
				t.Errorf("GET: %d %s", w.Code, w.Body.String())
			}
			if w := e.do(http.MethodPost, e.issues(""), e.ref(), tc.info); w.Code != tc.write {
				t.Errorf("POST: %d %s", w.Code, w.Body.String())
			}
			if w := e.do(http.MethodDelete, address, "", tc.info); w.Code != tc.write {
				t.Errorf("DELETE: %d %s", w.Code, w.Body.String())
			}
		})
	}
	if len(e.store.links) != 1 {
		t.Fatalf("links = %d, want 1", len(e.store.links))
	}
}

func TestItemIssues_NeverCarriesToken(t *testing.T) {
	e := newGHIHandlerEnv(t)
	for _, w := range []*httptest.ResponseRecorder{
		e.do(http.MethodPost, e.issues(""), e.ref(), e.info),
		e.do(http.MethodGet, e.issues(""), "", e.info),
	} {
		if strings.Contains(w.Body.String(), ghiHandlerToken) || strings.Contains(w.Body.String(), "SECRET-BODY") {
			t.Fatalf("response carries the token or the body: %s", w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"full_name":"acme/api"`) {
			t.Fatalf("response has no repository: %s", w.Body.String())
		}
	}
}

func TestCreateItem_WithGitHubIssues(t *testing.T) {
	e := newGHIHandlerEnv(t)
	body := `{"type":"task","title":"With issue","github_issues":[` + e.ref() + `]}`
	w := e.do(http.MethodPost, "/", body, e.info)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var item map[string]any
	srData(t, w, &item)
	number := strconv.Itoa(int(item["item_number"].(float64)))
	w = e.do(http.MethodGet, "/"+number+"/"+PathIssues, "", e.info)
	var links []map[string]any
	srData(t, w, &links)
	if len(links) != 1 {
		t.Fatalf("links = %s", w.Body.String())
	}

	before := len(e.itemRepo.items)
	systemKey := &model.AuthInfo{UserID: e.info.UserID, GlobalRole: model.RoleUser, KeyType: model.KeyTypeSystem}
	repo := e.repo.ID.String()
	cases := []struct {
		name, refs string
		info       *model.AuthInfo
		status     int
	}{
		{"repository id", `{"repository_id":"x","number":7}`, e.info, http.StatusBadRequest},
		{"number zero", `{"repository_id":"` + repo + `","number":0}`, e.info, http.StatusBadRequest},
		{"number above int32", `{"repository_id":"` + repo + `","number":2147483648}`, e.info, http.StatusBadRequest},
		{"unknown issue", `{"repository_id":"` + repo + `","number":999}`, e.info, http.StatusBadRequest},
		{"system key", e.ref(), systemKey, http.StatusForbidden},
	}
	for _, tc := range cases {
		w = e.do(http.MethodPost, "/", `{"type":"task","title":"Bad","github_issues":[`+tc.refs+`]}`, tc.info)
		if w.Code != tc.status {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body.String())
		}
	}
	if after := len(e.itemRepo.items); after != before {
		t.Errorf("refused creates made %d items", after-before)
	}
}
