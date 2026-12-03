package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// relationsFixture is the TF-438 repro: two epics claim the same child, so the
// relation type alone does not identify which link to remove.
var relationsFixture = []Relation{
	{
		ID:              "0198f1a0-1111-7000-8000-000000000001",
		SourceDisplayID: "TF-423",
		SourceTitle:     "Old epic",
		TargetDisplayID: "TF-141",
		TargetTitle:     "Child",
		RelationType:    "parent_of",
	},
	{
		ID:              "0198f1a0-2222-7000-8000-000000000002",
		SourceDisplayID: "TF-493",
		SourceTitle:     "New epic",
		TargetDisplayID: "TF-141",
		TargetTitle:     "Child",
		RelationType:    "parent_of",
	},
}

// relationServer serves the relation endpoints for one work item and records the
// path of every DELETE it receives.
type relationServer struct {
	*httptest.Server
	deleted []string
	listed  int
}

func newRelationServer(t *testing.T, projectKey string, itemNumber int, relations []Relation) *relationServer {
	t.Helper()
	rs := &relationServer{}
	prefix := "/api/v1/default/projects/" + projectKey + "/items/" + strconv.Itoa(itemNumber) + "/relations"
	mux := http.NewServeMux()
	mux.HandleFunc(prefix, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		rs.listed++
		writeData(t, w, relations)
	})
	mux.HandleFunc(prefix+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		rs.deleted = append(rs.deleted, strings.TrimPrefix(r.URL.Path, prefix+"/"))
		writeData(t, w, map[string]string{})
	})
	rs.Server = httptest.NewServer(mux)
	t.Cleanup(rs.Close)
	return rs
}

func writeData(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write([]byte(`{"data":` + string(data) + `}`)); err != nil {
		t.Fatalf("write payload: %v", err)
	}
}

// useServer points the tools at srv and pins the namespace so getClientForDisplayID
// resolves without a search round trip.
func useServer(t *testing.T, srv *relationServer) {
	t.Helper()
	useServerURL(t, srv.URL)
}

// useServerURL is useServer for any test server.
func useServerURL(t *testing.T, serverURL string) {
	t.Helper()
	t.Setenv("WEAVER_URL", serverURL)
	t.Setenv("WEAVER_API_KEY", "wvk_test")
	previous := activeNamespace
	activeNamespace = "default"
	t.Cleanup(func() { activeNamespace = previous })
}

func toolRequest(args map[string]any) mcp.CallToolRequest {
	var req mcp.CallToolRequest
	req.Params.Arguments = args
	return req
}

func resultText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	var sb strings.Builder
	for _, c := range result.Content {
		text, ok := c.(mcp.TextContent)
		if !ok {
			t.Fatalf("unexpected content type %T", c)
		}
		sb.WriteString(text.Text)
	}
	return sb.String()
}

func TestListRelationsShowsRelationIDs(t *testing.T) {
	srv := newRelationServer(t, "TF", 141, relationsFixture)
	useServer(t, srv)

	result, err := handleListRelations(context.Background(), toolRequest(map[string]any{"display_id": "TF-141"}))
	if err != nil {
		t.Fatalf("handleListRelations: %v", err)
	}
	text := resultText(t, result)
	for _, r := range relationsFixture {
		if !strings.Contains(text, r.ID) {
			t.Errorf("relation %s missing its id in output:\n%s", r.SourceDisplayID, text)
		}
	}
}

func TestDeleteRelationByID(t *testing.T) {
	srv := newRelationServer(t, "TF", 141, relationsFixture)
	useServer(t, srv)

	result, err := handleDeleteRelation(context.Background(), toolRequest(map[string]any{
		"display_id":  "TF-141",
		"relation_id": relationsFixture[0].ID,
	}))
	if err != nil {
		t.Fatalf("handleDeleteRelation: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.deleted) != 1 || srv.deleted[0] != relationsFixture[0].ID {
		t.Fatalf("deleted %v, want [%s]", srv.deleted, relationsFixture[0].ID)
	}
	if srv.listed != 0 {
		t.Errorf("listed relations %d times, want 0 when an id is given", srv.listed)
	}
}

func TestDeleteRelationByTriple(t *testing.T) {
	srv := newRelationServer(t, "TF", 423, relationsFixture)
	useServer(t, srv)

	result, err := handleDeleteRelation(context.Background(), toolRequest(map[string]any{
		"display_id":        "TF-423",
		"relation_type":     "parent_of",
		"target_display_id": "TF-141",
	}))
	if err != nil {
		t.Fatalf("handleDeleteRelation: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.deleted) != 1 || srv.deleted[0] != relationsFixture[0].ID {
		t.Fatalf("deleted %v, want the TF-423 link [%s]", srv.deleted, relationsFixture[0].ID)
	}
}

func TestDeleteRelationTripleIgnoresReverseDirection(t *testing.T) {
	srv := newRelationServer(t, "TF", 141, relationsFixture)
	useServer(t, srv)

	// TF-141 is the target of both parent_of links, never the source.
	result, err := handleDeleteRelation(context.Background(), toolRequest(map[string]any{
		"display_id":        "TF-141",
		"relation_type":     "parent_of",
		"target_display_id": "TF-423",
	}))
	if err != nil {
		t.Fatalf("handleDeleteRelation: %v", err)
	}
	if !result.IsError {
		t.Fatalf("expected an error result, got: %s", resultText(t, result))
	}
	text := resultText(t, result)
	if !strings.Contains(text, relationsFixture[0].ID) {
		t.Errorf("error should list the relations that do exist, got:\n%s", text)
	}
	if len(srv.deleted) != 0 {
		t.Fatalf("deleted %v, want nothing", srv.deleted)
	}
}

func TestDeleteRelationTripleUnrelatedTarget(t *testing.T) {
	srv := newRelationServer(t, "TF", 423, relationsFixture)
	useServer(t, srv)

	result, err := handleDeleteRelation(context.Background(), toolRequest(map[string]any{
		"display_id":        "TF-423",
		"relation_type":     "parent_of",
		"target_display_id": "TF-999",
	}))
	if err != nil {
		t.Fatalf("handleDeleteRelation: %v", err)
	}
	if !result.IsError {
		t.Fatalf("expected an error result, got: %s", resultText(t, result))
	}
	if !strings.Contains(resultText(t, result), "no relation between TF-423 and TF-999") {
		t.Errorf("unexpected error text:\n%s", resultText(t, result))
	}
	if len(srv.deleted) != 0 {
		t.Fatalf("deleted %v, want nothing", srv.deleted)
	}
}

func TestDeleteRelationNeedsAnIdentifier(t *testing.T) {
	srv := newRelationServer(t, "TF", 141, relationsFixture)
	useServer(t, srv)

	result, err := handleDeleteRelation(context.Background(), toolRequest(map[string]any{
		"display_id":    "TF-141",
		"relation_type": "parent_of",
	}))
	if err != nil {
		t.Fatalf("handleDeleteRelation: %v", err)
	}
	if !result.IsError {
		t.Fatalf("expected an error result, got: %s", resultText(t, result))
	}
	if srv.listed != 0 || len(srv.deleted) != 0 {
		t.Fatalf("expected no API calls, listed=%d deleted=%v", srv.listed, srv.deleted)
	}
}

type subItemTestServer struct {
	*httptest.Server
	listCalls    int
	createBodies []map[string]any
	reorderBody  []string
	deletedIDs   []string
	listQuery    string
}

func newSubItemTestServer(t *testing.T, projectKey string, itemNumber int, items []SubItemDetail, completed, total int) *subItemTestServer {
	t.Helper()
	ts := &subItemTestServer{}
	base := "/api/v1/default/projects/" + projectKey + "/items/" + strconv.Itoa(itemNumber) + "/sub-items"
	mux := http.NewServeMux()
	mux.HandleFunc(base, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			ts.listCalls++
			payload, err := json.Marshal(map[string]any{
				"data": items,
				"meta": map[string]int{
					"total":     total,
					"completed": completed,
				},
			})
			if err != nil {
				t.Fatalf("marshal sub-items: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(payload)
		case http.MethodPost:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode POST body: %v", err)
			}
			ts.createBodies = append(ts.createBodies, body)
			created := SubItemDetail{
				ID:             "0198f1a0-9999-7000-8000-000000000009",
				ProjectID:      "0198f1a0-0000-7000-8000-000000000001",
				ProjectKey:     projectKey,
				ItemNumber:     99,
				DisplayID:      projectKey + "-99",
				Type:           "task",
				Title:          "Sub-item",
				Status:         "open",
				StatusCategory: "todo",
				Priority:       "medium",
			}
			if title, ok := body["title"].(string); ok && title != "" {
				created.Title = title
			}
			if childID, ok := body["child_display_id"].(string); ok && childID != "" {
				created.DisplayID = childID
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusCreated)
			}
			writeData(t, w, created)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc(base+"/reorder", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var body struct {
			OrderedIDs []string `json:"ordered_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode reorder body: %v", err)
		}
		ts.reorderBody = body.OrderedIDs
		writeData(t, w, map[string]bool{"ok": true})
	})
	mux.HandleFunc(base+"/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		ts.deletedIDs = append(ts.deletedIDs, strings.TrimPrefix(r.URL.Path, base+"/"))
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/v1/default/projects/"+projectKey+"/items", func(w http.ResponseWriter, r *http.Request) {
		ts.listQuery = r.URL.RawQuery
		writeData(t, w, []any{})
	})
	ts.Server = httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func TestListSubItemsTool(t *testing.T) {
	items := []SubItemDetail{
		{
			ID:             "0198f1a0-2222-7000-8000-000000000002",
			ProjectKey:     "TF",
			ItemNumber:     2,
			DisplayID:      "TF-2",
			Type:           "task",
			Title:          "First sub",
			Status:         "done",
			StatusCategory: "done",
			Priority:       "high",
			Position:       0,
		},
		{
			ID:             "0198f1a0-3333-7000-8000-000000000003",
			ProjectKey:     "TF",
			ItemNumber:     3,
			DisplayID:      "TF-3",
			Type:           "bug",
			Title:          "Second sub",
			Status:         "open",
			StatusCategory: "todo",
			Priority:       "low",
			Position:       1,
		},
	}
	srv := newSubItemTestServer(t, "TF", 1, items, 1, 2)
	useServerURL(t, srv.URL)

	result, err := handleListSubItems(context.Background(), toolRequest(map[string]any{
		"display_id": "TF-1",
	}))
	if err != nil {
		t.Fatalf("handleListSubItems: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if srv.listCalls != 1 {
		t.Fatalf("expected 1 GET call, got %d", srv.listCalls)
	}
	text := resultText(t, result)
	for _, want := range []string{"TF-2", "TF-3", "First sub", "Second sub", "done", "open", "high", "low", "1/2"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestCreateSubItemTool(t *testing.T) {
	srv := newSubItemTestServer(t, "TF", 1, nil, 0, 0)
	useServerURL(t, srv.URL)

	result, err := handleCreateSubItem(context.Background(), toolRequest(map[string]any{
		"display_id":  "TF-1",
		"title":       "New child",
		"type":        "task",
		"project_key": "BE",
		"priority":    "high",
	}))
	if err != nil {
		t.Fatalf("handleCreateSubItem: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.createBodies) != 1 {
		t.Fatalf("expected 1 POST call, got %d", len(srv.createBodies))
	}
	body := srv.createBodies[0]
	if body["title"] != "New child" || body["type"] != "task" || body["project_key"] != "BE" || body["priority"] != "high" {
		t.Fatalf("unexpected POST body: %#v", body)
	}
}

func TestLinkSubItemTool(t *testing.T) {
	srv := newSubItemTestServer(t, "TF", 1, nil, 0, 0)
	useServerURL(t, srv.URL)

	result, err := handleLinkSubItem(context.Background(), toolRequest(map[string]any{
		"display_id":       "TF-1",
		"child_display_id": "TF-5",
		"replace_parent":   true,
	}))
	if err != nil {
		t.Fatalf("handleLinkSubItem: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.createBodies) != 1 {
		t.Fatalf("expected 1 POST call, got %d", len(srv.createBodies))
	}
	body := srv.createBodies[0]
	if body["child_display_id"] != "TF-5" || body["replace_parent"] != true {
		t.Fatalf("unexpected POST body: %#v", body)
	}
}

func TestUnlinkSubItemTool(t *testing.T) {
	items := []SubItemDetail{
		{
			ID:         "0198f1a0-5555-7000-8000-000000000005",
			ProjectKey: "TF",
			ItemNumber: 5,
			DisplayID:  "TF-5",
			Title:      "Child five",
		},
	}
	srv := newSubItemTestServer(t, "TF", 1, items, 0, 1)
	useServerURL(t, srv.URL)

	result, err := handleUnlinkSubItem(context.Background(), toolRequest(map[string]any{
		"display_id":       "TF-1",
		"child_display_id": "TF-5",
	}))
	if err != nil {
		t.Fatalf("handleUnlinkSubItem: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if srv.listCalls != 1 {
		t.Fatalf("expected 1 GET call to resolve child_display_id, got %d", srv.listCalls)
	}
	if len(srv.deletedIDs) != 1 || srv.deletedIDs[0] != "0198f1a0-5555-7000-8000-000000000005" {
		t.Fatalf("deleted %v, want [0198f1a0-5555-7000-8000-000000000005]", srv.deletedIDs)
	}
}

func TestReorderSubItemsTool(t *testing.T) {
	items := []SubItemDetail{
		{
			ID:         "0198f1a0-2222-7000-8000-000000000002",
			ProjectKey: "TF",
			ItemNumber: 2,
			DisplayID:  "TF-2",
		},
		{
			ID:         "0198f1a0-3333-7000-8000-000000000003",
			ProjectKey: "TF",
			ItemNumber: 3,
			DisplayID:  "TF-3",
		},
	}
	srv := newSubItemTestServer(t, "TF", 1, items, 0, 2)
	useServerURL(t, srv.URL)

	result, err := handleReorderSubItems(context.Background(), toolRequest(map[string]any{
		"display_id":          "TF-1",
		"ordered_display_ids": []any{"TF-3", "TF-2"},
	}))
	if err != nil {
		t.Fatalf("handleReorderSubItems: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	if len(srv.reorderBody) != 2 ||
		srv.reorderBody[0] != "0198f1a0-3333-7000-8000-000000000003" ||
		srv.reorderBody[1] != "0198f1a0-2222-7000-8000-000000000002" {
		t.Fatalf("ordered_ids = %v", srv.reorderBody)
	}
}

func TestListWorkItemsTool_HierarchyFilters(t *testing.T) {
	srv := newSubItemTestServer(t, "TF", 1, nil, 0, 0)
	useServerURL(t, srv.URL)

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{
		"project":       "TF",
		"parent":        "TF-1",
		"has_parent":    true,
		"has_sub_items": false,
	}))
	if err != nil {
		t.Fatalf("handleListWorkItems: %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	for _, want := range []string{"parent=TF-1", "has_parent=true", "has_sub_items=false"} {
		if !strings.Contains(srv.listQuery, want) {
			t.Errorf("query %q missing %q", srv.listQuery, want)
		}
	}

	// Explicit null values must be treated as unset, not false.
	srv.listQuery = ""
	result, err = handleListWorkItems(context.Background(), toolRequest(map[string]any{
		"project":       "TF",
		"has_parent":    nil,
		"has_sub_items": nil,
	}))
	if err != nil {
		t.Fatalf("handleListWorkItems(null): %v", err)
	}
	if result.IsError {
		t.Fatalf("unexpected error result: %s", resultText(t, result))
	}
	for _, forbidden := range []string{"has_parent=", "has_sub_items="} {
		if strings.Contains(srv.listQuery, forbidden) {
			t.Errorf("null boolean should be omitted, got query %q", srv.listQuery)
		}
	}

	// Verify parent and sub-item summary formatting in list_work_items output.
	formatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/user/namespaces":
			writeData(t, w, []map[string]any{{"slug": "default", "is_default": true}})
		case "/api/v1/default/projects":
			writeData(t, w, []map[string]any{{"key": "TF", "name": "Test"}})
		case "/api/v1/default/projects/TF/items":
			writeData(t, w, []WorkItem{{
				ID:         "0198f1a0-2222-7000-8000-000000000002",
				ProjectKey: "TF",
				ItemNumber: 2,
				DisplayID:  "TF-2",
				Type:       "task",
				Title:      "Child with kids",
				Status:     "in_progress",
				Priority:   "medium",
				Parent: &ParentSummary{
					ID:         "0198f1a0-1111-7000-8000-000000000001",
					ProjectKey: "TF",
					ItemNumber: 1,
					DisplayID:  "TF-1",
					Title:      "Parent",
				},
				SubItemSummary: &SubItemSummary{Total: 3, Completed: 1},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(formatSrv.Close)
	useServerURL(t, formatSrv.URL)

	res, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{"project": "TF"}))
	if err != nil {
		t.Fatalf("handleListWorkItems(format): %v", err)
	}
	text := resultText(t, res)
	for _, want := range []string{"parent: TF-1", "sub-items: 1/3"} {
		if !strings.Contains(text, want) {
			t.Errorf("list output missing %q:\n%s", want, text)
		}
	}
}

func TestFormatWorkItemWithClient_Hierarchy(t *testing.T) {
	item := &WorkItem{
		ID:         "0198f1a0-2222-7000-8000-000000000002",
		ProjectKey: "TF",
		ItemNumber: 2,
		DisplayID:  "TF-2",
		Type:       "task",
		Title:      "Child task",
		Status:     "in_progress",
		Priority:   "high",
		Parent: &ParentSummary{
			ID:             "0198f1a0-1111-7000-8000-000000000001",
			ProjectKey:     "TF",
			ItemNumber:     1,
			DisplayID:      "TF-1",
			Title:          "Parent epic",
			Status:         "open",
			StatusCategory: "todo",
		},
		SubItemSummary: &SubItemSummary{
			Total:     3,
			Completed: 1,
		},
		CreatedAt: "2026-12-01T00:00:00Z",
		UpdatedAt: "2026-12-01T00:00:00Z",
	}

	out := formatWorkItemWithClient(item, nil)
	for _, want := range []string{"Parent**: TF-1 (Parent epic) [open]", "Sub-items**: 1/3 completed"} {
		if !strings.Contains(out, want) {
			t.Errorf("formatted output missing %q:\n%s", want, out)
		}
	}
}

func TestRelationToolsDirectToSubItemTools(t *testing.T) {
	createSchema, _ := json.Marshal(createRelationTool())
	if strings.Contains(string(createSchema), "parent_of") || strings.Contains(string(createSchema), "child_of") {
		t.Errorf("create_relation still mentions parent_of/child_of: %s", createSchema)
	}
	if !strings.Contains(string(createSchema), "link_sub_item") {
		t.Errorf("create_relation should direct callers to link_sub_item: %s", createSchema)
	}

	deleteSchema, _ := json.Marshal(deleteRelationTool())
	if strings.Contains(string(deleteSchema), "parent_of") || strings.Contains(string(deleteSchema), "child_of") {
		t.Errorf("delete_relation still mentions parent_of/child_of: %s", deleteSchema)
	}
	if !strings.Contains(string(deleteSchema), "unlink_sub_item") {
		t.Errorf("delete_relation should direct callers to unlink_sub_item: %s", deleteSchema)
	}
}

func TestSubItemToolsRejectUnknownChild(t *testing.T) {
	items := []SubItemDetail{
		{ID: "0198f1a0-2222-7000-8000-000000000002", DisplayID: "TF-2"},
	}
	srv := newSubItemTestServer(t, "TF", 1, items, 0, 1)
	useServerURL(t, srv.URL)

	res, err := handleUnlinkSubItem(context.Background(), toolRequest(map[string]any{
		"display_id":       "TF-1",
		"child_display_id": "TF-999",
	}))
	if err != nil {
		t.Fatalf("handleUnlinkSubItem: %v", err)
	}
	if !res.IsError || !strings.Contains(resultText(t, res), "TF-999 is not a sub-item of TF-1") {
		t.Fatalf("expected error for unknown child, got %v: %s", res.IsError, resultText(t, res))
	}
	if len(srv.deletedIDs) != 0 {
		t.Fatalf("expected no DELETE calls, got %v", srv.deletedIDs)
	}

	res, err = handleReorderSubItems(context.Background(), toolRequest(map[string]any{
		"display_id":          "TF-1",
		"ordered_display_ids": []any{"TF-2", "TF-999"},
	}))
	if err != nil {
		t.Fatalf("handleReorderSubItems: %v", err)
	}
	if !res.IsError || !strings.Contains(resultText(t, res), "TF-999 is not a sub-item of TF-1") {
		t.Fatalf("expected error for unknown child in reorder, got %v: %s", res.IsError, resultText(t, res))
	}
	if srv.reorderBody != nil {
		t.Fatalf("expected no PATCH calls, got %v", srv.reorderBody)
	}
}

// globalItemsServer serves the global and per-project work item lists and
// records the path and query of every list request it receives.
type globalItemsServer struct {
	*httptest.Server
	requests []string
}

func newGlobalItemsServer(t *testing.T) *globalItemsServer {
	t.Helper()
	srv := &globalItemsServer{}
	srv.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srv.requests = append(srv.requests, r.URL.RequestURI())
		switch r.URL.Path {
		case "/api/v1/items":
			writeData(t, w, []map[string]any{{
				"display_id": "TF-1", "project_key": "TF", "item_number": 1, "type": "task",
				"title": "Cross-project item", "status": "open", "priority": "low",
				"namespace_slug": "team", "namespace_name": "Team", "project_name": "Test", "status_category": "todo",
			}})
		case "/api/v1/default/projects/TF/items", "/api/v1/personal/projects/TF/items":
			writeData(t, w, []map[string]any{})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func useGlobalItemsServer(t *testing.T, namespace string) *globalItemsServer {
	t.Helper()
	srv := newGlobalItemsServer(t)
	useServerURL(t, srv.URL)
	activeNamespace = namespace // useServerURL restores the previous value on cleanup
	return srv
}

func TestListWorkItems_NoProjectCallsGlobalEndpoint(t *testing.T) {
	srv := useGlobalItemsServer(t, "default")

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{"limit": 5}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	if len(srv.requests) != 1 || !strings.HasPrefix(srv.requests[0], "/api/v1/items") {
		t.Fatalf("requests = %v, want one GET /api/v1/items", srv.requests)
	}
	if strings.Contains(srv.requests[0], "namespace=") {
		t.Errorf("request %q must not narrow to the default namespace", srv.requests[0])
	}
	text := resultText(t, result)
	for _, want := range []string{"team", "TF-1"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}
}

func TestListWorkItems_NoProjectPassesActiveNamespace(t *testing.T) {
	srv := useGlobalItemsServer(t, "personal")

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	if len(srv.requests) != 1 || !strings.HasPrefix(srv.requests[0], "/api/v1/items?") ||
		!strings.Contains(srv.requests[0], "namespace=personal") {
		t.Fatalf("requests = %v, want GET /api/v1/items with namespace=personal", srv.requests)
	}
}

func TestListWorkItems_NoProjectUsesConfiguredNamespace(t *testing.T) {
	srv := useGlobalItemsServer(t, "")
	t.Setenv("WEAVER_NAMESPACE", "personal")

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	if len(srv.requests) != 1 || !strings.HasPrefix(srv.requests[0], "/api/v1/items?") ||
		!strings.Contains(srv.requests[0], "namespace=personal") {
		t.Fatalf("requests = %v, want GET /api/v1/items with namespace=personal from WEAVER_NAMESPACE", srv.requests)
	}
}

func TestListWorkItems_SetNamespaceOverridesConfiguredNamespace(t *testing.T) {
	srv := useGlobalItemsServer(t, "default")
	t.Setenv("WEAVER_NAMESPACE", "personal")

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	if len(srv.requests) != 1 || strings.Contains(srv.requests[0], "namespace=") {
		t.Fatalf("requests = %v, want the global view when set_namespace chose default", srv.requests)
	}
}

func TestListWorkItems_NoProjectStatusAndParentRejected(t *testing.T) {
	for name, args := range map[string]map[string]any{
		"status": {"status": []string{"open"}},
		"parent": {"parent": "TF-1"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := useGlobalItemsServer(t, "default")

			result, err := handleListWorkItems(context.Background(), toolRequest(args))
			if err != nil {
				t.Fatalf("handleListWorkItems: %v", err)
			}
			if !result.IsError || !strings.Contains(resultText(t, result), "status_category") {
				t.Fatalf("want an error result naming status_category, got error=%v %q", result.IsError, resultText(t, result))
			}
			if len(srv.requests) != 0 {
				t.Errorf("no request should be sent, got %v", srv.requests)
			}
		})
	}
}

func TestListWorkItems_StatusCategoryPassed(t *testing.T) {
	srv := useGlobalItemsServer(t, "default")

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{
		"status_category": []string{"in_progress", "todo"},
		"assignee":        "me",
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	if len(srv.requests) != 1 {
		t.Fatalf("requests = %v", srv.requests)
	}
	u, err := url.Parse(srv.requests[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("status_category"); got != "in_progress,todo" {
		t.Errorf("status_category = %q, want in_progress,todo", got)
	}
	if got := u.Query().Get("assignees"); got != "me" {
		t.Errorf("assignees = %q, want me", got)
	}
}

func TestListWorkItems_WithProjectUnchanged(t *testing.T) {
	srv := useGlobalItemsServer(t, "personal")

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{
		"project":  "TF",
		"status":   []string{"open"},
		"priority": []string{"high"},
	}))
	if err != nil || result.IsError {
		t.Fatalf("handleListWorkItems: %v %s", err, resultText(t, result))
	}
	if len(srv.requests) != 1 {
		t.Fatalf("requests = %v", srv.requests)
	}
	u, err := url.Parse(srv.requests[0])
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/api/v1/personal/projects/TF/items" {
		t.Errorf("path = %q, want /api/v1/personal/projects/TF/items", u.Path)
	}
	if q := u.Query(); q.Get("status") != "open" || q.Get("priority") != "high" || q.Has("namespace") || q.Has("status_category") {
		t.Errorf("query = %q", u.RawQuery)
	}
}

func TestListWorkItems_StatusCategoryNeedsNoProject(t *testing.T) {
	srv := useGlobalItemsServer(t, "default")

	result, err := handleListWorkItems(context.Background(), toolRequest(map[string]any{
		"project": "TF", "status_category": []string{"done"},
	}))
	if err != nil {
		t.Fatalf("handleListWorkItems: %v", err)
	}
	if !result.IsError || !strings.Contains(resultText(t, result), "status_category") {
		t.Fatalf("want an error result naming status_category, got %q", resultText(t, result))
	}
	if len(srv.requests) != 0 {
		t.Errorf("no request should be sent, got %v", srv.requests)
	}
}
