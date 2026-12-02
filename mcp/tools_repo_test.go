package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var repoBranch = "main"

var reposFixture = []SourceRepo{{
	ID:            "0198f1a0-3333-7000-8000-000000000003",
	Name:          "acme/api",
	URL:           "https://github.com/acme/api",
	Provider:      "github",
	DefaultBranch: &repoBranch,
	SyncStatus:    "ok",
}}

var webFullName = "acme/web-app"

// itemLinksFixture is TF-141's linked repositories: one without a full name,
// one with.
var itemLinksFixture = []SourceRepo{
	reposFixture[0],
	{ID: "0198f1a0-4444-7000-8000-000000000004", Name: "web", FullName: &webFullName, URL: "https://github.com/acme/web-app", Provider: "github", SyncStatus: "ok"},
}

// repoServer serves project TF's repositories, TF-141's links and TF's item
// list, recording what the tools send.
type repoServer struct {
	*httptest.Server
	linked    []string
	unlinked  []string
	listQuery string
	splitBody string
}

func newRepoServer(t *testing.T) *repoServer {
	t.Helper()
	rs := &repoServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/default/projects/TF/repositories", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		writeData(t, w, reposFixture)
	})
	links := "/api/v1/default/projects/TF/items/141/repositories"
	mux.HandleFunc(links, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			writeData(t, w, itemLinksFixture)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			RepositoryID string `json:"repository_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode link body: %v", err)
		}
		rs.linked = append(rs.linked, body.RepositoryID)
		writeData(t, w, reposFixture[0])
	})
	mux.HandleFunc(links+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		rs.unlinked = append(rs.unlinked, strings.TrimPrefix(r.URL.Path, links+"/"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/v1/default/projects/TF/items/141/split", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		body, _ := io.ReadAll(r.Body)
		rs.splitBody = string(body)
		w.WriteHeader(http.StatusCreated)
		writeData(t, w, map[string]any{"items": []map[string]any{
			{"display_id": "TF-142", "item_number": 142, "title": "Fix login (acme/api)"},
			{"display_id": "TF-143", "item_number": 143, "title": "Web part"},
		}})
	})
	mux.HandleFunc("/api/v1/default/projects/TF/items", func(w http.ResponseWriter, r *http.Request) {
		rs.listQuery = r.URL.RawQuery
		writeData(t, w, []any{})
	})
	rs.Server = httptest.NewServer(mux)
	t.Cleanup(rs.Close)
	return rs
}

func TestListProjectRepositoriesShowsIDs(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListProjectRepositories(context.Background(), toolRequest(map[string]any{"project": "TF"}))
	if err != nil {
		t.Fatalf("handleListProjectRepositories: %v", err)
	}
	text := resultText(t, result)
	for _, want := range []string{reposFixture[0].ID, "acme/api", "https://github.com/acme/api", "main"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestLinkRepositorySendsTheID(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleLinkRepository(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-141", "repository_id": reposFixture[0].ID,
	}))
	if err != nil {
		t.Fatalf("handleLinkRepository: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.linked) != 1 || srv.linked[0] != reposFixture[0].ID {
		t.Fatalf("linked %v", srv.linked)
	}
}

func TestUnlinkRepositoryByID(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleUnlinkRepository(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-141", "repository_id": reposFixture[0].ID,
	}))
	if err != nil {
		t.Fatalf("handleUnlinkRepository: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.unlinked) != 1 || srv.unlinked[0] != reposFixture[0].ID {
		t.Fatalf("unlinked %v", srv.unlinked)
	}
}

func TestListWorkItemsPassesRepositories(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{
		"project": "TF", "repositories": []any{reposFixture[0].ID, "none"},
	}))
	if err != nil {
		t.Fatalf("handleListWorkItems: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if !strings.Contains(srv.listQuery, "repositories="+reposFixture[0].ID+"%2Cnone") {
		t.Fatalf("query = %q", srv.listQuery)
	}
}

func TestCreateWorkItemParamsCarryRepositoryIDs(t *testing.T) {
	with, _ := json.Marshal(CreateWorkItemParams{Title: "x", RepositoryIDs: []string{"r1"}})
	if !strings.Contains(string(with), `"repository_ids":["r1"]`) {
		t.Fatalf("body = %s", with)
	}
	without, _ := json.Marshal(CreateWorkItemParams{Title: "x"})
	if strings.Contains(string(without), "repository_ids") {
		t.Fatalf("empty repository_ids must be omitted: %s", without)
	}
}

func TestSplitWorkItemSendsEveryLinkedRepo(t *testing.T) {
	srv := newRepoServer(t)
	useServerURL(t, srv.URL)

	result, err := handleSplitWorkItem(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-141", "titles": map[string]any{"acme/web-app": "Web part"},
	}))
	if err != nil {
		t.Fatalf("handleSplitWorkItem: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	var body struct {
		Items []map[string]string `json:"items"`
	}
	if err := json.Unmarshal([]byte(srv.splitBody), &body); err != nil {
		t.Fatalf("decode split body %q: %v", srv.splitBody, err)
	}
	if len(body.Items) != 2 ||
		body.Items[0]["source_repository_id"] != itemLinksFixture[0].ID || body.Items[0]["title"] != "" ||
		body.Items[1]["source_repository_id"] != itemLinksFixture[1].ID || body.Items[1]["title"] != "Web part" {
		t.Fatalf("split body %s", srv.splitBody)
	}
	if strings.Contains(srv.splitBody, `"title":""`) {
		t.Errorf("a missing title must be omitted: %s", srv.splitBody)
	}
	text := resultText(t, result)
	for _, want := range []string{"TF-142", "TF-143", "acme/api", "acme/web-app", "Web part"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}
