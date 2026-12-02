package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// newSplitHandlerEnv is newSRItemHandlerEnv with a second assigned repository
// ("acme/web") and the item linked to both.
func newSplitHandlerEnv(t *testing.T) (*srItemHandlerEnv, *model.SourceRepo) {
	t.Helper()
	ctx := context.Background()
	e := newSRItemHandlerEnv(t)
	web := &model.SourceRepo{ID: uuid.New(), NamespaceID: e.repo.NamespaceID, Name: "acme/web", URL: "https://github.com/acme/web",
		Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncOK}
	e.catalog.Create(ctx, web)
	e.assignments.Assign(ctx, e.project.ID, web.ID)
	for _, id := range []uuid.UUID{e.repo.ID, web.ID} {
		if _, _, err := e.h.items.LinkItemRepo(ctx, e.info, "TEST", e.itemNumber, id); err != nil {
			t.Fatal(err)
		}
	}
	return e, web
}

// serveSplit routes one request through a chi router wired like main.go.
func serveSplit(h *WorkItemHandler, itemNumber int, body string, info *model.AuthInfo) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if info != nil {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Post("/{namespace}/projects/{projectKey}/items/{itemNumber}/"+PathSplit, h.Split)
	r.Get("/{namespace}/projects/{projectKey}/items/{itemNumber}/"+PathRelations, h.ListRelations)
	w := httptest.NewRecorder()
	target := fmt.Sprintf("/default/projects/TEST/items/%d/%s", itemNumber, PathSplit)
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, target, bytes.NewBufferString(body)))
	return w
}

func splitBody(entries ...string) string {
	b, _ := json.Marshal(map[string]any{"items": func() []map[string]string {
		out := []map[string]string{}
		for i := 0; i+1 < len(entries); i += 2 {
			m := map[string]string{"source_repository_id": entries[i]}
			if entries[i+1] != "" {
				m["title"] = entries[i+1]
			}
			out = append(out, m)
		}
		return out
	}()})
	return string(b)
}

func TestSplitHandler_Success(t *testing.T) {
	e, web := newSplitHandlerEnv(t)
	w := serveSplit(e.h, e.itemNumber, splitBody(e.repo.ID.String(), "API part", web.ID.String(), ""), e.info)
	if w.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	var data struct {
		Items []struct {
			ItemNumber   int    `json:"item_number"`
			DisplayID    string `json:"display_id"`
			Title        string `json:"title"`
			Repositories []struct {
				ID string `json:"id"`
			} `json:"repositories"`
		} `json:"items"`
	}
	srData(t, w, &data)
	if len(data.Items) != 2 {
		t.Fatalf("items %+v", data.Items)
	}
	if data.Items[0].Title != "API part" || data.Items[1].Title != "Item (acme/web)" {
		t.Errorf("titles %q, %q", data.Items[0].Title, data.Items[1].Title)
	}
	for i, want := range []uuid.UUID{e.repo.ID, web.ID} {
		if r := data.Items[i].Repositories; len(r) != 1 || r[0].ID != want.String() {
			t.Errorf("item %d repositories %+v", i, r)
		}
	}

	rw := httptest.NewRecorder()
	e.h.ListRelations(rw, srRequest(http.MethodGet, "/", "", e.info, e.params("")))
	var rels []struct {
		SourceDisplayID string `json:"source_display_id"`
		TargetDisplayID string `json:"target_display_id"`
		RelationType    string `json:"relation_type"`
	}
	srData(t, rw, &rels)
	// The handler package's relation mock leaves display IDs empty, so this
	// checks the two blocks rows; TestSplit_Success (service) pins their
	// source and target.
	blocks := 0
	for _, r := range rels {
		if r.RelationType == model.RelationBlocks {
			blocks++
		}
	}
	if blocks != 2 {
		t.Errorf("got %d blocks relations on the original, want 2 (%+v)", blocks, rels)
	}

	lw := httptest.NewRecorder()
	e.h.ListRepositories(lw, srRequest(http.MethodGet, "/", "", e.info, e.params("")))
	var links []map[string]any
	srData(t, lw, &links)
	if len(links) != 0 {
		t.Errorf("original keeps links %v", links)
	}
}

func TestSplitHandler_Errors(t *testing.T) {
	e, web := newSplitHandlerEnv(t)
	single, err := e.h.items.Create(context.Background(), e.info, "TEST", service.CreateWorkItemInput{Type: "task", Title: "Single", RepositoryIDs: []uuid.UUID{e.repo.ID}})
	if err != nil {
		t.Fatal(err)
	}
	stranger := &model.AuthInfo{UserID: uuid.New(), Email: "x@test.com", GlobalRole: model.RoleUser}
	cases := []struct {
		name   string
		item   int
		body   string
		info   *model.AuthInfo
		status int
		key    string
	}{
		{"malformed body", e.itemNumber, `{"items":`, e.info, http.StatusBadRequest, ""},
		{"invalid id", e.itemNumber, splitBody("nope", "", web.ID.String(), ""), e.info, http.StatusBadRequest, ""},
		{"one repository", single.ItemNumber, splitBody(e.repo.ID.String(), ""), e.info, http.StatusUnprocessableEntity, "work_item_split_needs_repos"},
		{"mismatched set", e.itemNumber, splitBody(e.repo.ID.String(), ""), e.info, http.StatusBadRequest, "work_item_split_repos_mismatch"},
		{"not a member", e.itemNumber, splitBody(e.repo.ID.String(), "", web.ID.String(), ""), stranger, http.StatusNotFound, ""},
		{"unauthenticated", e.itemNumber, splitBody(e.repo.ID.String(), "", web.ID.String(), ""), nil, http.StatusUnauthorized, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := serveSplit(e.h, tc.item, tc.body, tc.info)
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if tc.key != "" {
				if key := ashErrorKey(t, w); key != tc.key {
					t.Fatalf("error key %q, want %q", key, tc.key)
				}
			}
		})
	}
}
