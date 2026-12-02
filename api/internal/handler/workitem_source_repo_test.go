package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

type srItemHandlerEnv struct {
	h           *WorkItemHandler
	info        *model.AuthInfo
	repo        *model.SourceRepo
	itemNumber  int
	catalog     *srFakeCatalog
	assignments *srFakeAssignments
	project     *model.Project
}

// newSRItemHandlerEnv wires source repositories into the work item handler's
// service, puts project TEST in a namespace, assigns one repository to it and
// creates one item.
func newSRItemHandlerEnv(t *testing.T) *srItemHandlerEnv {
	t.Helper()
	h, info, _, _, projectRepo := workItemTestSetupParts(t)
	catalog := newSRFakeCatalog()
	assignments := newSRFakeAssignments(catalog)
	service.WithSourceRepos(newSRFakeLinks(catalog, assignments), catalog, assignments)(h.items)

	project, err := projectRepo.GetByKey(context.Background(), "TEST")
	if err != nil {
		t.Fatal(err)
	}
	nsID := uuid.New()
	project.NamespaceID = &nsID

	e := &srItemHandlerEnv{h: h, info: info, catalog: catalog, assignments: assignments, project: project}
	e.repo = &model.SourceRepo{ID: uuid.New(), NamespaceID: nsID, Name: "acme/api", URL: "https://github.com/acme/api",
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	catalog.Create(context.Background(), e.repo)
	assignments.Assign(context.Background(), project.ID, e.repo.ID)

	item, err := h.items.Create(context.Background(), info, "TEST", service.CreateWorkItemInput{Type: "task", Title: "Item"})
	if err != nil {
		t.Fatal(err)
	}
	e.itemNumber = item.ItemNumber
	return e
}

func (e *srItemHandlerEnv) params(repoID string) map[string]string {
	p := map[string]string{"projectKey": "TEST", "itemNumber": strconv.Itoa(e.itemNumber)}
	if repoID != "" {
		p["repoId"] = repoID
	}
	return p
}

func TestWorkItemRepositories_LinkListUnlink(t *testing.T) {
	e := newSRItemHandlerEnv(t)
	body := `{"repository_id":"` + e.repo.ID.String() + `"}`

	for i, want := range []int{http.StatusCreated, http.StatusOK} {
		w := httptest.NewRecorder()
		e.h.LinkRepository(w, srRequest(http.MethodPost, "/", body, e.info, e.params("")))
		if w.Code != want {
			t.Fatalf("link #%d: %d, want %d: %s", i+1, w.Code, want, w.Body.String())
		}
	}

	w := httptest.NewRecorder()
	e.h.ListRepositories(w, srRequest(http.MethodGet, "/", "", e.info, e.params("")))
	var links []map[string]any
	srData(t, w, &links)
	if w.Code != http.StatusOK || len(links) != 1 || links[0]["assigned"] != true || links[0]["linked_by"] != e.info.UserID.String() {
		t.Fatalf("list: %d %v", w.Code, links)
	}

	w = httptest.NewRecorder()
	e.h.UnlinkRepository(w, srRequest(http.MethodDelete, "/", "", e.info, e.params(e.repo.ID.String())))
	if w.Code != http.StatusNoContent {
		t.Fatalf("unlink: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	e.h.UnlinkRepository(w, srRequest(http.MethodDelete, "/", "", e.info, e.params(e.repo.ID.String())))
	if w.Code != http.StatusNotFound {
		t.Fatalf("second unlink: %d", w.Code)
	}
}

func TestWorkItemRepositories_LinkErrors(t *testing.T) {
	e := newSRItemHandlerEnv(t)
	cases := []struct {
		name, body string
		info       *model.AuthInfo
		status     int
		key        string
	}{
		{"unassigned repo", `{"repository_id":"` + uuid.NewString() + `"}`, e.info, http.StatusBadRequest, "repo_not_assigned_to_project"},
		{"invalid id", `{"repository_id":"x"}`, e.info, http.StatusBadRequest, ""},
		{"unauthenticated", `{"repository_id":"` + e.repo.ID.String() + `"}`, nil, http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			e.h.LinkRepository(w, srRequest(http.MethodPost, "/", tc.body, tc.info, e.params("")))
			if w.Code != tc.status || (tc.key != "" && !strings.Contains(w.Body.String(), tc.key)) {
				t.Fatalf("status %d body %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestCreateWorkItem_Handler_WithRepositoryIDs(t *testing.T) {
	e := newSRItemHandlerEnv(t)
	body := `{"type":"task","title":"With repo","repository_ids":["` + e.repo.ID.String() + `"]}`
	w := httptest.NewRecorder()
	e.h.Create(w, srRequest(http.MethodPost, "/", body, e.info, map[string]string{"projectKey": "TEST"}))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	var item map[string]any
	srData(t, w, &item)

	w = httptest.NewRecorder()
	e.h.ListRepositories(w, srRequest(http.MethodGet, "/", "", e.info,
		map[string]string{"projectKey": "TEST", "itemNumber": strconv.Itoa(int(item["item_number"].(float64)))}))
	var links []map[string]any
	srData(t, w, &links)
	if len(links) != 1 {
		t.Fatalf("links = %v", links)
	}

	for name, body := range map[string]string{
		"malformed id":    `{"type":"task","title":"Bad","repository_ids":["nope"]}`,
		"unassigned repo": `{"type":"task","title":"Bad","repository_ids":["` + uuid.NewString() + `"]}`,
	} {
		w = httptest.NewRecorder()
		e.h.Create(w, srRequest(http.MethodPost, "/", body, e.info, map[string]string{"projectKey": "TEST"}))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
}

func TestListWorkItems_Handler_RepositoriesParam(t *testing.T) {
	itemRepo := newMockWorkItemRepo()
	h, info, projectKey := workItemTestSetupWithItemRepo(t, itemRepo)
	repoID := uuid.New()

	w := httptest.NewRecorder()
	h.List(w, srRequest(http.MethodGet, "/?repositories="+repoID.String()+",none", "", info, map[string]string{"projectKey": projectKey}))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if itemRepo.lastFilter == nil || !itemRepo.lastFilter.SourceRepoNone ||
		len(itemRepo.lastFilter.SourceRepoIDs) != 1 || itemRepo.lastFilter.SourceRepoIDs[0] != repoID {
		t.Fatalf("filter = %+v", itemRepo.lastFilter)
	}

	w = httptest.NewRecorder()
	h.List(w, srRequest(http.MethodGet, "/?repositories=bogus", "", info, map[string]string{"projectKey": projectKey}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid param: %d", w.Code)
	}
}

func TestListWorkItems_Handler_IncludesRepositories(t *testing.T) {
	e := newSRItemHandlerEnv(t)

	w := httptest.NewRecorder()
	e.h.LinkRepository(w, srRequest(http.MethodPost, "/", `{"repository_id":"`+e.repo.ID.String()+`"}`, e.info, e.params("")))
	if w.Code != http.StatusCreated {
		t.Fatalf("link: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.h.List(w, srRequest(http.MethodGet, "/", "", e.info, map[string]string{"projectKey": "TEST"}))
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data []struct {
			ID           uuid.UUID                   `json:"id"`
			Repositories []model.WorkItemRepoSummary `json:"repositories"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Data) != 1 || len(resp.Data[0].Repositories) != 1 || resp.Data[0].Repositories[0].Name != e.repo.Name {
		t.Fatalf("expected linked repository in list response, got %+v", resp.Data)
	}
}
