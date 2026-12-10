package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// labelsFixture is what reaches project TF: a global label and a repository's.
var labelsFixture = []ItemLabel{
	{ID: "0198f1a0-aaaa-7000-8000-00000000000a", Name: "bug", Color: "#d73a4a", Description: "Something isn't working", Scope: "global"},
	{ID: "0198f1a0-bbbb-7000-8000-00000000000b", Name: "api", Color: "#0075ca", Description: "Go API under api/", Scope: "repository", RepositoryID: "0198f1a0-3333-7000-8000-000000000003", RepositoryName: "weaver"},
}

// labelServer serves project TF's labels, TF-141's labels and the label change
// and update endpoints, recording what the tools send.
type labelServer struct {
	*httptest.Server
	paths      []string
	changeBody string
	listQuery  string
}

func newLabelServer(t *testing.T) *labelServer {
	t.Helper()
	ls := &labelServer{}
	base := "/api/v1/default/projects/TF"
	mux := http.NewServeMux()
	mux.HandleFunc(base+"/labels", func(w http.ResponseWriter, r *http.Request) {
		ls.paths = append(ls.paths, r.Method+" "+r.URL.Path)
		writeData(t, w, labelsFixture)
	})
	mux.HandleFunc(base+"/items/141/labels", func(w http.ResponseWriter, r *http.Request) {
		ls.paths = append(ls.paths, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodGet {
			writeData(t, w, labelsFixture[:1])
			return
		}
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Errorf("decode change body: %v", err)
		}
		ls.changeBody = string(raw)
		writeData(t, w, map[string]any{
			"display_id": "TF-141", "project_key": "TF", "item_number": 141, "type": "task",
			"title": "Fix login", "status": "open", "priority": "medium",
			"labels":        []string{"bug", "weaver/api"},
			"label_details": labelsFixture,
		})
	})
	mux.HandleFunc(base+"/items/142/labels", func(w http.ResponseWriter, r *http.Request) {
		writeData(t, w, map[string]any{
			"display_id": "TF-142", "project_key": "TF", "item_number": 142,
			"labels": []string{}, "label_details": []ItemLabel{},
		})
	})
	mux.HandleFunc(base+"/items/143", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPatch:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"VALIDATION_ERROR","error_key":"label_not_found","message":"no label named ghost applies to this item"}}`))
		default:
			writeData(t, w, map[string]any{
				"display_id": "TF-143", "project_key": "TF", "item_number": 143, "type": "task",
				"title": "Labelled", "status": "open", "priority": "medium",
				"labels":        []string{"bug", "weaver/api"},
				"label_details": labelsFixture,
			})
		}
	})
	mux.HandleFunc(base+"/items", func(w http.ResponseWriter, r *http.Request) {
		ls.listQuery = r.URL.RawQuery
		writeData(t, w, []any{})
	})
	ls.Server = httptest.NewServer(mux)
	t.Cleanup(ls.Close)
	return ls
}

func TestListLabelsForProject(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListLabels(context.Background(), toolRequest(map[string]any{"project": "TF"}))
	if err != nil || result.IsError {
		t.Fatalf("handleListLabels: %v %s", err, resultText(t, result))
	}
	if len(srv.paths) != 1 || srv.paths[0] != "GET /api/v1/default/projects/TF/labels" {
		t.Fatalf("paths hit: %v", srv.paths)
	}
	text := resultText(t, result)
	for _, want := range []string{
		"Labels available on TF (2):",
		"- **bug** [global] Something isn't working [id: 0198f1a0-aaaa-7000-8000-00000000000a]",
		"- **weaver/api** [repository] Go API under api/ [id: 0198f1a0-bbbb-7000-8000-00000000000b]",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestListLabelsForItem(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListLabels(context.Background(), toolRequest(map[string]any{"display_id": "TF-141"}))
	if err != nil || result.IsError {
		t.Fatalf("handleListLabels: %v %s", err, resultText(t, result))
	}
	if len(srv.paths) != 1 || srv.paths[0] != "GET /api/v1/default/projects/TF/items/141/labels" {
		t.Fatalf("paths hit: %v", srv.paths)
	}
	text := resultText(t, result)
	for _, want := range []string{"Labels available on TF-141 (1):", "- **bug** [global] Something isn't working [id: 0198f1a0-aaaa-7000-8000-00000000000a]"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestListLabelsNeedsOneTarget(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	for name, args := range map[string]map[string]any{
		"neither": {},
		"both":    {"project": "TF", "display_id": "TF-141"},
	} {
		result, err := handleListLabels(context.Background(), toolRequest(args))
		if err != nil {
			t.Fatalf("%s: handleListLabels: %v", name, err)
		}
		if !result.IsError {
			t.Errorf("%s: want an error result, got %q", name, resultText(t, result))
		}
	}
	if len(srv.paths) != 0 {
		t.Errorf("the API was called: %v", srv.paths)
	}
}

func TestAddLabelsSendsNames(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	result, err := handleAddLabels(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-141", "labels": []any{"bug", "weaver/api"},
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleAddLabels: %v %s", err, resultText(t, result))
	}
	if srv.changeBody != `{"add":["bug","weaver/api"]}` {
		t.Errorf("POST body = %s", srv.changeBody)
	}
	if got, want := resultText(t, result), "Labels on TF-141: bug, weaver/api"; got != want {
		t.Errorf("result = %q, want %q", got, want)
	}
}

func TestRemoveLabelsSendsNames(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	result, err := handleRemoveLabels(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-141", "labels": []any{"bug"},
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleRemoveLabels: %v %s", err, resultText(t, result))
	}
	if srv.changeBody != `{"remove":["bug"]}` {
		t.Errorf("POST body = %s", srv.changeBody)
	}
}

func TestAddLabelsShowsNoneWhenEmpty(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	result, err := handleRemoveLabels(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-142", "labels": []any{"bug"},
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleRemoveLabels: %v %s", err, resultText(t, result))
	}
	if got, want := resultText(t, result), "Labels on TF-142: none"; got != want {
		t.Errorf("result = %q, want %q", got, want)
	}
}

func TestAddLabelsNeedsLabels(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	for _, args := range []map[string]any{
		{"display_id": "TF-141"},
		{"display_id": "TF-141", "labels": []any{}},
	} {
		result, err := handleAddLabels(context.Background(), toolRequest(args))
		if err != nil || !result.IsError {
			t.Errorf("args %v: want an error result, got %v %q", args, err, resultText(t, result))
		}
	}
	if srv.changeBody != "" {
		t.Errorf("the API was called with %s", srv.changeBody)
	}
}

func TestListWorkItemsSendsLabelFilters(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{
		"project":     "TF",
		"labels_all":  []any{"bug", "weaver/api"},
		"labels_any":  []any{"a", "b"},
		"labels_none": []any{"wontfix"},
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	for _, want := range []string{"labels_all=bug%2Cweaver%2Fapi", "labels_any=a%2Cb", "labels_none=wontfix"} {
		if !strings.Contains(srv.listQuery, want) {
			t.Errorf("query %q missing %q", srv.listQuery, want)
		}
	}
	if strings.Contains(srv.listQuery, "label=") {
		t.Errorf("query %q sends the old label param", srv.listQuery)
	}
}

// An old client that sends a name that is not a label must see which name was
// wrong, not a generic failure.
func TestUpdateWorkItemSurfacesLabelError(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	result, err := handleUpdateWorkItem(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-143", "labels": []any{"ghost"},
	}))
	if err != nil {
		t.Fatalf("handleUpdateWorkItem: %v", err)
	}
	if !result.IsError {
		t.Fatalf("want an error result, got %q", resultText(t, result))
	}
	// The API's keyed error reaches the agent whole: its message and its key.
	text := resultText(t, result)
	for _, want := range []string{"no label named ghost applies to this item", "error_key label_not_found", "HTTP 400"} {
		if !strings.Contains(text, want) {
			t.Errorf("error text lacks %q:\n%s", want, text)
		}
	}
}

func TestGetWorkItemShowsLabelDescriptions(t *testing.T) {
	srv := newLabelServer(t)
	useServerURL(t, srv.URL)

	result, err := handleGetWorkItem(context.Background(), toolRequest(map[string]any{"display_id": "TF-143"}))
	if err != nil || result.IsError {
		t.Fatalf("handleGetWorkItem: %v %s", err, resultText(t, result))
	}
	want := "- **Labels**: bug (Something isn't working), weaver/api (Go API under api/)"
	if text := resultText(t, result); !strings.Contains(text, want) {
		t.Errorf("output missing %q:\n%s", want, text)
	}
}

func TestFormatLabelsOmitsEmptyDescriptions(t *testing.T) {
	got := formatItemLabels([]ItemLabel{{Name: "bug"}, {Name: "api", RepositoryName: "weaver", Scope: "repository", Description: "Go"}})
	if want := "bug, weaver/api (Go)"; got != want {
		t.Errorf("formatItemLabels = %q, want %q", got, want)
	}
}

func TestFormatWorkItemFallsBackToLabelNames(t *testing.T) {
	text := formatWorkItemWithClient(&WorkItem{DisplayID: "TF-1", Labels: []string{"bug", "weaver/api"}}, nil)
	if want := "- **Labels**: bug, weaver/api"; !strings.Contains(text, want) {
		t.Errorf("output missing %q:\n%s", want, text)
	}
}

func TestNewServer_HasLabelTools(t *testing.T) {
	s := newServer(func(string) string { return "" })
	for _, name := range []string{"list_labels", "add_labels", "remove_labels"} {
		if s.GetTool(name) == nil {
			t.Errorf("server misses %s", name)
		}
	}
}
