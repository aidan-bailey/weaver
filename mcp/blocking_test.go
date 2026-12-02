package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// blockingTestServer serves project TF: a list of two items (TF-1 blocked by
// two open items, TF-2 free), GET and PATCH on TF-3, and records the list query.
type blockingTestServer struct {
	*httptest.Server
	listQuery string
}

func newBlockingTestServer(t *testing.T) *blockingTestServer {
	t.Helper()
	srv := &blockingTestServer{}
	item := map[string]any{
		"id": "0198f1a0-3333-7000-8000-000000000003", "project_key": "TF", "item_number": 3,
		"display_id": "TF-3", "type": "task", "title": "Blocked task", "status": "in_progress",
		"priority": "medium", "blocker_summary": map[string]any{"open": 1},
	}
	srv.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/default/projects/TF/items" && r.Method == http.MethodGet:
			srv.listQuery = r.URL.RawQuery
			writeData(t, w, []map[string]any{
				{"display_id": "TF-1", "project_key": "TF", "item_number": 1, "type": "task", "title": "Waiting", "status": "open", "priority": "low", "blocker_summary": map[string]any{"open": 2}},
				{"display_id": "TF-2", "project_key": "TF", "item_number": 2, "type": "task", "title": "Free", "status": "open", "priority": "low", "blocker_summary": map[string]any{"open": 0}},
			})
		case r.URL.Path == "/api/v1/default/projects/TF/items/3" && r.Method == http.MethodGet:
			writeData(t, w, item)
		case r.URL.Path == "/api/v1/default/projects/TF/items/3" && r.Method == http.MethodPatch:
			patched := map[string]any{"warnings": []map[string]any{{"code": "blocked_item_started", "blockers": []string{"P-3"}, "hidden_blockers": 1}}}
			for k, v := range item {
				patched[k] = v
			}
			writeData(t, w, patched)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestListWorkItems_DependencyParam(t *testing.T) {
	srv := newBlockingTestServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{"project": "TF", "dependency": "ready"}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	if !strings.Contains(srv.listQuery, "dependency=ready") {
		t.Fatalf("query %q missing dependency=ready", srv.listQuery)
	}
}

func TestListWorkItems_MarksBlocked(t *testing.T) {
	srv := newBlockingTestServer(t)
	useServerURL(t, srv.URL)

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{"project": "TF"}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	for _, line := range strings.Split(resultText(t, result), "\n") {
		switch {
		case strings.Contains(line, "TF-1") && !strings.Contains(line, "[blocked]"):
			t.Errorf("blocked item not marked: %q", line)
		case strings.Contains(line, "TF-2") && strings.Contains(line, "[blocked]"):
			t.Errorf("free item marked blocked: %q", line)
		}
	}
}

func TestUpdateWorkItem_PrintsBlockedWarning(t *testing.T) {
	srv := newBlockingTestServer(t)
	useServerURL(t, srv.URL)

	result, err := handleUpdateWorkItem(context.Background(), toolRequest(map[string]any{"display_id": "TF-3", "status": "in_progress"}))
	if err != nil || result.IsError {
		t.Fatalf("handleUpdateWorkItem: %v %s", err, resultText(t, result))
	}
	if want := "Warning: this item has open blockers: P-3 (+1 you can't see)"; !strings.Contains(resultText(t, result), want) {
		t.Fatalf("output missing %q:\n%s", want, resultText(t, result))
	}
}

func TestGetWorkItem_ShowsBlockedCount(t *testing.T) {
	srv := newBlockingTestServer(t)
	useServerURL(t, srv.URL)

	result, err := handleGetWorkItem(context.Background(), toolRequest(map[string]any{"display_id": "TF-3"}))
	if err != nil || result.IsError {
		t.Fatalf("handleGetWorkItem: %v %s", err, resultText(t, result))
	}
	if want := "Blocked by 1 open item"; !strings.Contains(resultText(t, result), want) {
		t.Fatalf("output missing %q:\n%s", want, resultText(t, result))
	}
}
