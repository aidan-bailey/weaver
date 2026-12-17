package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// itemJSON is a work item as the API returns it.
func itemJSON(key string, n int, extra map[string]any) map[string]any {
	m := map[string]any{
		"id": fmt.Sprintf("uuid-%s-%d", key, n), "project_key": key, "item_number": n,
		"display_id": fmt.Sprintf("%s-%d", key, n), "type": "task", "title": fmt.Sprintf("Item %d", n),
		"status": "open", "priority": "medium", "labels": []string{}, "visibility": "internal",
		"created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-02T00:00:00Z",
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

// serveItems answers GET and PATCH for every item of default/TF and the
// project's member list.
func serveItems(api *fakeAPI) {
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{
		{"user_id": "u1", "display_name": "Ann Lee", "email": "ann@x.io", "role": "member"},
	})
	itemOf := func(r *http.Request) int {
		var n int
		fmt.Sscanf(strings.TrimPrefix(r.URL.Path, "/api/v1/default/projects/TF/items/"), "%d", &n)
		return n
	}
	api.onPrefix("GET", "/api/v1/default/projects/TF/items/", func(w http.ResponseWriter, r *http.Request) {
		writeAPIData(w, itemJSON("TF", itemOf(r), nil), nil)
	})
	api.onPrefix("PATCH", "/api/v1/default/projects/TF/items/", func(w http.ResponseWriter, r *http.Request) {
		writeAPIData(w, itemJSON("TF", itemOf(r), nil), nil)
	})
}

func TestGetItems_OneCallReturnsTheWholeItem(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{
		{"user_id": "u1", "display_name": "Ann Lee", "email": "ann@x.io", "role": "member"},
	})
	api.data("GET /api/v1/default/projects/TF/milestones", []map[string]any{{"id": "m1", "name": "v1"}})
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, map[string]any{
		"assignee_id": "u1", "reporter_name": "Bo", "milestone_id": "m1", "description": "The body.",
		"estimated_seconds": 5400,
	}))
	api.data("GET /api/v1/default/projects/TF/items/7/comments", []map[string]any{
		{"id": "c1", "author_id": "u1", "body": "First comment", "visibility": "internal", "created_at": "2026-12-03T00:00:00Z"},
	})
	api.data("GET /api/v1/default/projects/TF/items/7/relations", []map[string]any{
		{"id": "r1", "source_display_id": "TF-7", "target_display_id": "TF-9", "relation_type": "blocks", "source_title": "Item 7", "target_title": "Item 9"},
	})
	api.on("GET /api/v1/default/projects/TF/items/7/sub-items", func(w http.ResponseWriter, _ *http.Request) {
		writeAPIData(w, []map[string]any{{"id": "s1", "display_id": "TF-8", "type": "task", "title": "Child", "status": "open", "priority": "low", "assignee_display_name": "Ann Lee"}},
			map[string]any{"total": 1, "completed": 0})
	})
	api.data("GET /api/v1/default/projects/TF/items/7/repositories", []map[string]any{
		{"id": "repo1", "name": "weaver", "full_name": "acme/weaver", "default_branch": "main"},
	})

	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"## TF-7: Item 7", "**Assignee**: Ann Lee", "**Reporter**: Bo", "**Milestone**: v1", "**Estimate**: 1h 30m",
		"The body.", "**Ann Lee**", "comment id c1", "First comment", "TF-7 blocks TF-9", "TF-8 [task] Child", "acme/weaver (default branch main)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "u1") {
		t.Errorf("result prints a user ID where it has the name:\n%s", text)
	}
}

func TestGetItems_ShowsComplexityLevel(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{})
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, map[string]any{"complexity": "xhigh"}))
	api.data("GET /api/v1/default/projects/TF/items/8", itemJSON("TF", 8, nil))
	for _, n := range []string{"7", "8"} {
		api.data("GET /api/v1/default/projects/TF/items/"+n+"/time-entries", map[string]any{"entries": []map[string]any{}, "total_logged_seconds": 0})
	}

	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7", "TF-8"}, "include": []string{"time"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "- **Complexity**: xhigh") {
		t.Errorf("result lacks the complexity level:\n%s", text)
	}
	if n := strings.Count(text, "**Complexity**"); n != 1 {
		t.Errorf("%d Complexity lines, want 1 (the item without one prints none):\n%s", n, text)
	}
}

func TestGetItems_IncludeSelectsSections(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	api.data("GET /api/v1/default/projects/TF/items/7/time-entries", map[string]any{
		"entries":              []map[string]any{{"id": "t1", "user_id": "u1", "started_at": "2026-12-03T00:00:00Z", "duration_seconds": 1800}},
		"total_logged_seconds": 1800,
	})
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}, "include": []string{"time"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if !strings.Contains(text, "30m by Ann Lee") || strings.Contains(text, "### Comments") {
		t.Errorf("want only the time section:\n%s", text)
	}
	if text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}, "include": []string{"everything"}}); !isErr {
		t.Errorf("an unknown include must be refused: %s", text)
	}
}

func TestGetItems_ManyItemsStayUnderTheLimitAndNameWhatIsLeftOut(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{})
	long := strings.Repeat("A line of description text.\n", 400) // about 11 KB
	api.onPrefix("GET", "/api/v1/default/projects/TF/items/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/default/projects/TF/items/")
		if strings.HasSuffix(rest, "/comments") {
			var comments []map[string]any
			for i := 0; i < 30; i++ {
				comments = append(comments, map[string]any{"id": fmt.Sprintf("c%d", i), "body": strings.Repeat("comment text ", 40), "visibility": "internal", "created_at": "2026-12-03T00:00:00Z"})
			}
			writeAPIData(w, comments, nil)
			return
		}
		var n int
		fmt.Sscanf(rest, "%d", &n)
		writeAPIData(w, itemJSON("TF", n, map[string]any{"description": long}), nil)
	})

	refs := make([]string, 12)
	for i := range refs {
		refs[i] = fmt.Sprintf("TF-%d", i+1)
	}
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": refs, "include": []string{"comments"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if !strings.Contains(text, "Left out") || !strings.Contains(text, "get_items") {
		t.Errorf("result must say what it left out and how to get it:\n%s", text[len(text)-600:])
	}
	for _, ref := range refs {
		if !strings.Contains(text, ref) {
			t.Errorf("%s is neither shown nor named as left out", ref)
		}
	}
}

func TestGetItems_CommentsSkipReachesOlderComments(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	api.data("GET /api/v1/default/projects/TF/items/7/comments", []map[string]any{
		{"id": "c1", "body": "oldest", "created_at": "2026-12-01T00:00:00Z"},
		{"id": "c2", "body": "middle", "created_at": "2026-12-02T00:00:00Z"},
		{"id": "c3", "body": "newest", "created_at": "2026-12-03T00:00:00Z"},
	})
	text, _ := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}, "include": []string{"comments"}, "comments_skip": 2})
	if !strings.Contains(text, "oldest") || strings.Contains(text, "middle") || strings.Contains(text, "newest") {
		t.Errorf("comments_skip 2 must leave only the oldest:\n%s", text)
	}
}

func TestGetItems_OneBadItemDoesNotFailTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	api.fails("GET /api/v1/default/projects/TF/items/404", http.StatusNotFound, "work item not found")
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-1", "TF-404"}, "include": []string{"history"}})
	_ = text
	if isErr {
		t.Fatalf("one readable item: not an error result: %s", text)
	}
	text, isErr = runTool(t, handleGetItems, map[string]any{"items": []string{"TF-404"}, "include": []string{"time"}})
	if !isErr || !strings.Contains(text, "work item not found") {
		t.Errorf("nothing readable: want an error result with the API's message, got %v: %s", isErr, text)
	}
}

func TestUpdateItems_OneCallSetsTheParentOf177Items(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	refs := make([]string, 177)
	for i := range refs {
		refs[i] = fmt.Sprintf("TF-%d", i+100)
	}
	text, isErr := runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{{"items": refs, "parent": "TF-1"}},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	patches := api.sent("PATCH /api/v1/default/projects/TF/items/")
	if len(patches) != 177 {
		t.Fatalf("made %d PATCH requests, want 177", len(patches))
	}
	if got := bodyOf(t, patches[0])["parent_id"]; got != "uuid-TF-1" {
		t.Errorf("parent_id = %v, want the parent's UUID", got)
	}
	// The parent is read once, not once per child.
	if n := len(api.sent("GET /api/v1/default/projects/TF/items/1")); n != 1 {
		t.Errorf("the parent was read %d times, want 1", n)
	}
	if n := strings.Count(text, "\n- TF-"); n != 177 || !strings.Contains(text, "Done: 177 of 177") {
		t.Errorf("want 177 result lines, got %d:\n%s", n, text[:300])
	}
}

func TestUpdateItems_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	api.fails("PATCH /api/v1/default/projects/TF/items/2", http.StatusBadRequest, "invalid status transition")
	text, isErr := runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{{"items": []string{"TF-1", "TF-2", "TF-3"}, "status": "done"}},
	})
	if isErr {
		t.Fatalf("two of three succeeded: not an error result: %s", text)
	}
	if !strings.Contains(text, "Done: 2 of 3") || !strings.Contains(text, "FAILED TF-2: invalid status transition") {
		t.Errorf("want the failure reported beside the successes:\n%s", text)
	}
	if n := len(api.sent("PATCH ")); n != 3 {
		t.Errorf("made %d PATCH requests, want 3", n)
	}

	text, isErr = runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{{"items": []string{"TF-2"}, "status": "done"}},
	})
	if !isErr {
		t.Errorf("nothing succeeded: want an error result: %s", text)
	}
}

func TestUpdateItems_ResolvesNamesAndClears(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	api.data("GET /api/v1/users", []map[string]any{{"id": "u1", "email": "ann@x.io", "display_name": "Ann Lee"}})
	api.data("GET /api/v1/default/projects/TF/milestones", []map[string]any{{"id": "m1", "name": "v1"}})
	text, isErr := runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{
			{"items": []string{"TF-1"}, "assignee": "ann@x.io", "milestone": "v1", "estimate_minutes": 90, "description": ""},
			{"items": []string{"TF-2"}, "assignee": "none", "milestone": "none", "due_date": "none", "estimate_minutes": 0, "parent": "none"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	first := bodyOf(t, api.sent("PATCH /api/v1/default/projects/TF/items/1")[0])
	if first["assignee_id"] != "u1" || first["milestone_id"] != "m1" || first["estimated_seconds"] != float64(5400) || first["description"] != "" {
		t.Errorf("names not resolved to IDs: %v", first)
	}
	second := bodyOf(t, api.sent("PATCH /api/v1/default/projects/TF/items/2")[0])
	for _, field := range []string{"assignee_id", "milestone_id", "due_date", "estimated_seconds", "parent_id"} {
		if v, ok := second[field]; !ok || v != nil {
			t.Errorf("%s must be sent as null to clear it, got %v (present %v)", field, v, ok)
		}
	}
}

func TestUpdateItems_SetsAndClearsComplexity(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	text, isErr := runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{
			{"items": []string{"TF-1"}, "complexity": "medium"},
			{"items": []string{"TF-2"}, "complexity": "none"},
		},
	})
	if isErr {
		t.Fatalf("error result (an update with only complexity is not empty): %s", text)
	}
	first := bodyOf(t, api.sent("PATCH /api/v1/default/projects/TF/items/1")[0])
	if len(first) != 1 || first["complexity"] != "medium" {
		t.Errorf("PATCH body = %v, want only complexity medium", first)
	}
	second := bodyOf(t, api.sent("PATCH /api/v1/default/projects/TF/items/2")[0])
	if v, ok := second["complexity"]; len(second) != 1 || !ok || v != nil {
		t.Errorf("PATCH body = %v, want only complexity null", second)
	}
	for _, want := range []string{"TF-1: complexity → medium", "TF-2: complexity cleared"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestUpdateItems_TrimsPriorityAndComplexity(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	text, isErr := runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{
			{"items": []string{"TF-1"}, "priority": " high ", "complexity": " xhigh\n"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	body := bodyOf(t, api.sent("PATCH /api/v1/default/projects/TF/items/1")[0])
	if len(body) != 2 || body["priority"] != "high" || body["complexity"] != "xhigh" {
		t.Errorf("PATCH body = %v, want priority high and complexity xhigh, trimmed", body)
	}
	if want := "TF-1: priority → high, complexity → xhigh"; !strings.Contains(text, want) {
		t.Errorf("result lacks %q:\n%s", want, text)
	}
}

// writeValidationError answers like the API's writeErrorKeyed
// (api/internal/handler/response.go): a message with its error_key and params.
func writeValidationError(w http.ResponseWriter, status int, key, message string, params map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{
		"code": "VALIDATION_ERROR", "error_key": key, "message": message, "params": params,
	}})
}

// add_labels and remove_labels go to the API's atomic label endpoint, one
// POST per item with no read of the item first; labels (replace them all)
// stays a PATCH of the item.
func TestUpdateItems_LabelsAddAndRemove(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.onPrefix("POST", "/api/v1/default/projects/TF/items/", func(w http.ResponseWriter, r *http.Request) {
		var n int
		fmt.Sscanf(strings.TrimPrefix(r.URL.Path, "/api/v1/default/projects/TF/items/"), "%d", &n)
		writeAPIData(w, itemJSON("TF", n, map[string]any{"labels": []string{"a", "weaver/api"}}), nil)
	})
	api.data("PATCH /api/v1/default/projects/TF/items/3", itemJSON("TF", 3, nil))
	text, isErr := runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{
			{"items": []string{"TF-1", "TF-2"}, "add_labels": []string{"a", "weaver/api"}, "remove_labels": []string{"b"}},
			{"items": []string{"TF-3"}, "labels": []string{"a"}},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, n := range []int{1, 2} {
		posts := callsTo(api, fmt.Sprintf("POST /api/v1/default/projects/TF/items/%d/labels", n))
		if len(posts) != 1 {
			t.Fatalf("TF-%d: made %d label requests, want 1; requests: %v", n, len(posts), api.requests())
		}
		body := bodyOf(t, posts[0])
		if fmt.Sprint(body["add"]) != "[a weaver/api]" || fmt.Sprint(body["remove"]) != "[b]" {
			t.Errorf("TF-%d: body = %v, want add [a weaver/api] and remove [b]", n, body)
		}
	}
	if got := fmt.Sprint(bodyOf(t, callsTo(api, "PATCH /api/v1/default/projects/TF/items/3")[0])["labels"]); got != "[a]" {
		t.Errorf("labels replace: PATCH labels = %s, want [a]", got)
	}
	for _, r := range api.requests() {
		if strings.HasPrefix(r, "GET /api/v1/default/projects/TF/items") || strings.HasPrefix(r, "PATCH /api/v1/default/projects/TF/items/1") {
			t.Errorf("add_labels must not read or PATCH the item: %s", r)
		}
	}
	if !strings.Contains(text, "- TF-1: added labels a, weaver/api, removed labels b") || !strings.Contains(text, "Done: 3 of 3") {
		t.Errorf("want one line per item naming the change:\n%s", text)
	}
}

// An API refusal of one item's labels (an unknown name, an ambiguous one, the
// 50-label limit) is reported for that item with the API's message, and the
// batch goes on.
func TestUpdateItems_LabelRefusalForOneItemDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.onPrefix("POST", "/api/v1/default/projects/TF/items/", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/default/projects/TF/items/2/labels":
			writeValidationError(w, http.StatusBadRequest, "label_not_found", "no label named nope applies to this item", map[string]string{"names": "nope"})
		case "/api/v1/default/projects/TF/items/3/labels":
			writeValidationError(w, http.StatusBadRequest, "label_limit_exceeded", "a work item can have at most 50 labels", map[string]string{"max": "50"})
		default:
			writeAPIData(w, itemJSON("TF", 1, nil), nil)
		}
	})
	text, isErr := runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{{"items": []string{"TF-1", "TF-2", "TF-3", "TF-4"}, "add_labels": []string{"nope"}}},
	})
	if isErr {
		t.Fatalf("two of four succeeded: not an error result: %s", text)
	}
	for _, want := range []string{
		"Done: 2 of 4",
		"FAILED TF-2: no label named nope applies to this item (HTTP 400, error_key label_not_found, names=nope)",
		"FAILED TF-3: a work item can have at most 50 labels (HTTP 400, error_key label_limit_exceeded, max=50)",
		"- TF-4: added labels nope",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if n := len(api.sent("POST ")); n != 4 {
		t.Errorf("made %d label requests, want 4", n)
	}
}

func TestUpdateItems_RepositoriesSubItemOrderAndInbox(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	api.data("GET /api/v1/default/projects/TF/repositories", []map[string]any{
		{"id": "repo1", "name": "weaver", "full_name": "acme/weaver"}, {"id": "repo2", "name": "loom"},
	})
	api.data("POST /api/v1/default/projects/TF/items/1/repositories", map[string]any{"id": "repo1", "name": "weaver"})
	api.data("DELETE /api/v1/default/projects/TF/items/1/repositories/repo2", nil)
	api.data("GET /api/v1/default/projects/TF/items/1/sub-items", []map[string]any{
		{"id": "s2", "display_id": "TF-2"}, {"id": "s3", "display_id": "TF-3"},
	})
	api.data("PATCH /api/v1/default/projects/TF/items/1/sub-items/reorder", nil)
	api.data("POST /api/v1/user/inbox", nil)
	api.data("GET /api/v1/user/inbox", map[string]any{"items": []map[string]any{{"id": "inbox-9", "work_item_id": "uuid-TF-9", "display_id": "TF-9"}}})
	api.data("DELETE /api/v1/user/inbox/inbox-9", nil)

	text, isErr := runTool(t, handleUpdateItems, map[string]any{
		"updates": []map[string]any{
			{"items": []string{"TF-1"}, "add_repositories": []string{"acme/weaver"}, "remove_repositories": []string{"loom"},
				"sub_item_order": []string{"TF-3", "TF-2"}, "inbox": "add"},
			{"items": []string{"TF-9"}, "inbox": "remove"},
		},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if got := bodyOf(t, api.sent("POST /api/v1/default/projects/TF/items/1/repositories")[0])["repository_id"]; got != "repo1" {
		t.Errorf("linked repository %v, want repo1", got)
	}
	if got := fmt.Sprint(bodyOf(t, api.sent("PATCH /api/v1/default/projects/TF/items/1/sub-items/reorder")[0])["ordered_ids"]); got != "[s3 s2]" {
		t.Errorf("ordered_ids = %s, want [s3 s2]", got)
	}
	if got := bodyOf(t, api.sent("POST /api/v1/user/inbox")[0])["work_item_id"]; got != "uuid-TF-1" {
		t.Errorf("inbox add sent %v, want the item's UUID", got)
	}
	if len(api.sent("DELETE /api/v1/user/inbox/inbox-9")) != 1 {
		t.Errorf("inbox remove did not delete the entry; requests: %v", api.requests())
	}
}

func TestUpdateItems_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	refs := make([]string, maxTargets+1)
	for i := range refs {
		refs[i] = fmt.Sprintf("TF-%d", i+1)
	}
	cases := []map[string]any{
		{"updates": []map[string]any{{"items": refs, "status": "done"}}},
		{"updates": []map[string]any{{"items": []string{"TF-1"}}}},
		{"updates": []map[string]any{{"items": []string{}, "status": "done"}}},
		{"updates": []map[string]any{{"items": []string{"TF-1"}, "labels": []string{"a"}, "add_labels": []string{"b"}}}},
		{"updates": []map[string]any{}},
	}
	for i, args := range cases {
		if text, isErr := runTool(t, handleUpdateItems, args); !isErr {
			t.Errorf("case %d: want an error result, got: %s", i, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("a refused batch must make no request, made %v", reqs)
	}
}

// findingJSON is an item-check finding as GET …/items/{n}/findings returns it
// (findingResponse in api/internal/handler/workitem_findings.go).
func findingJSON(kind, confidence, explanation, statement, otherStatement, otherID, otherTitle string) map[string]any {
	return map[string]any{
		"id": "f-" + kind, "kind": kind, "confidence": confidence, "explanation": explanation,
		"statement": statement, "other_statement": otherStatement,
		"other": map[string]any{
			"display_id": otherID, "project_key": "TF", "item_number": 9, "title": otherTitle,
			"status": "open", "status_category": "todo",
		},
		"dismissed_at": nil, "dismissed_by": nil,
		"created_at": "2026-12-05T00:00:00Z", "updated_at": "2026-12-05T00:00:00Z",
	}
}

// serveDefaultSections answers the default include's sections for item 7,
// except its findings.
func serveDefaultSections(api *fakeAPI) {
	api.data("GET /api/v1/default/projects/TF/items/7/comments", []map[string]any{})
	api.data("GET /api/v1/default/projects/TF/items/7/relations", []map[string]any{})
	api.on("GET /api/v1/default/projects/TF/items/7/sub-items", func(w http.ResponseWriter, _ *http.Request) {
		writeAPIData(w, []map[string]any{}, map[string]any{"total": 0, "completed": 0})
	})
	api.data("GET /api/v1/default/projects/TF/items/7/repositories", []map[string]any{})
}

func TestFormatProblems(t *testing.T) {
	got := formatProblems("TF-7", []Finding{
		findFinding(findingJSON("conflict", "high", "The two items set opposite deadlines.", `Ship on Friday`, `Ship on Monday`, "TF-9", "Rotate staging passwords")),
		findFinding(findingJSON("self_stale", "medium", "The comments moved the deadline.", `Ship on Friday`, `We agreed on Monday`, "TF-7", "Its own title")),
	})
	want := `Found by Weaver's automatic item check, which can be wrong: read the other item before relying on a finding.

- conflict with TF-9 (Rotate staging passwords): The two items set opposite deadlines.
  TF-7: "Ship on Friday"
  TF-9: "Ship on Monday"
- self_stale, less certain: The comments moved the deadline.
  Description: "Ship on Friday"
  Comments: "We agreed on Monday"
`
	if got != want {
		t.Errorf("formatProblems =\n%s\nwant\n%s", got, want)
	}
}

func TestFormatProblems_KindsAndConfidence(t *testing.T) {
	for kind, lead := range map[string]string{
		"duplicate": "duplicate of TF-9 (Other)", "overlap": "overlap with TF-9 (Other)",
		"conflict": "conflict with TF-9 (Other)", "stale": "stale since TF-9 (Other)",
	} {
		high := formatProblems("TF-7", []Finding{findFinding(findingJSON(kind, "high", "Why.", "a", "b", "TF-9", "Other"))})
		if !strings.Contains(high, "\n- "+lead+": Why.\n") {
			t.Errorf("%s high: want %q:\n%s", kind, lead+": Why.", high)
		}
		medium := formatProblems("TF-7", []Finding{findFinding(findingJSON(kind, "medium", "Why.", "a", "b", "TF-9", "Other"))})
		if !strings.Contains(medium, "\n- "+lead+", less certain: Why.\n") {
			t.Errorf("%s medium: want %q:\n%s", kind, lead+", less certain: Why.", medium)
		}
	}
}

func TestFormatProblems_OneLinePerStatement(t *testing.T) {
	got := formatProblems("TF-7", []Finding{
		findFinding(findingJSON("conflict", "high", "It says\nthis and\r\nthat.", "Ship on\nFriday\r\nplease", "Ship on\n\nMonday", "TF-9", "Other")),
	})
	for _, want := range []string{
		"conflict with TF-9 (Other): It says this and that.\n",
		"  TF-7: \"Ship on Friday please\"\n",
		"  TF-9: \"Ship on Monday\"\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("want %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\r") {
		t.Errorf("output holds a carriage return:\n%q", got)
	}
}

func TestGetItems_ProblemsSectionWhenTheItemHasFindings(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	serveDefaultSections(api)
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, map[string]any{"open_findings_count": 1}))
	api.data("GET /api/v1/default/projects/TF/items/7/findings", []map[string]any{
		findingJSON("duplicate", "high", "Same ask in other words.", "Add login", "Build sign-in", "TF-9", "Sign-in page"),
	})
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{"### Problems", "- duplicate of TF-9 (Sign-in page): Same ask in other words.", `TF-7: "Add login"`} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestGetItems_NoProblemsCallWhenCountIsZero(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	serveDefaultSections(api)
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, map[string]any{"open_findings_count": 0}))
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if strings.Contains(text, "### Problems") {
		t.Errorf("an item with no findings must have no Problems section:\n%s", text)
	}
	if got := api.sent("GET /api/v1/default/projects/TF/items/7/findings"); len(got) != 0 {
		t.Errorf("no findings request wanted, got %v", got)
	}
}

func TestGetItems_NoProblemsSectionWhenTheFindingsListIsEmpty(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	serveDefaultSections(api)
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, map[string]any{"open_findings_count": 2}))
	api.data("GET /api/v1/default/projects/TF/items/7/findings", []map[string]any{})
	text, _ := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}})
	if strings.Contains(text, "### Problems") {
		t.Errorf("an empty findings list must print no section:\n%s", text)
	}
}

func TestGetItems_ProblemsReadErrorIsShown(t *testing.T) {
	api := newFakeAPI(t)
	serveItems(api)
	serveDefaultSections(api)
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, map[string]any{"open_findings_count": 1, "description": "The body."}))
	api.fails("GET /api/v1/default/projects/TF/items/7/findings", http.StatusInternalServerError, "boom")
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}})
	if isErr {
		t.Fatalf("one failed section is not an error result: %s", text)
	}
	if !strings.Contains(text, "### Problems\n\nCould not be read:") || !strings.Contains(text, "The body.") || !strings.Contains(text, "### Relations") {
		t.Errorf("want the Problems error and the rest of the item:\n%s", text)
	}
}

func TestGetItems_ProblemsStayUnderTheLimit(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{})
	long := strings.Repeat("x", 500)
	var findings []map[string]any
	for i := 0; i < 5; i++ {
		findings = append(findings, findingJSON("conflict", "high", long, long, long, fmt.Sprintf("TF-%d", 100+i), "Other"))
	}
	api.onPrefix("GET", "/api/v1/default/projects/TF/items/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/default/projects/TF/items/")
		switch {
		case strings.HasSuffix(rest, "/findings"):
			writeAPIData(w, findings, nil)
		case strings.HasSuffix(rest, "/sub-items"):
			writeAPIData(w, []map[string]any{}, map[string]any{"total": 0, "completed": 0})
		case strings.Contains(rest, "/"):
			writeAPIData(w, []map[string]any{}, nil)
		default:
			var n int
			fmt.Sscanf(rest, "%d", &n)
			writeAPIData(w, itemJSON("TF", n, map[string]any{"open_findings_count": 5}), nil)
		}
	})
	refs := make([]string, 12)
	for i := range refs {
		refs[i] = fmt.Sprintf("TF-%d", i+1)
	}
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": refs})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if !strings.Contains(text, "Left out") || !strings.Contains(text, "get_items") {
		t.Errorf("result must say what it left out and how to get it:\n%s", text[len(text)-600:])
	}
	trailer := text[strings.LastIndex(text, "Left out"):]
	for _, ref := range refs {
		head := "## " + ref + ":"
		i := strings.Index(text, head)
		if i < 0 {
			if !strings.Contains(trailer, ref) {
				t.Errorf("%s is neither shown nor named as left out", ref)
			}
			continue
		}
		block := text[i:]
		if j := strings.Index(block[len(head):], "\n## "); j >= 0 {
			block = block[:len(head)+j]
		}
		shown := strings.Contains(block, "### Problems")
		if shown && strings.Count(block, "- conflict with") != 5 {
			t.Errorf("%s: a cut Problems section: %d of 5 findings", ref, strings.Count(block, "- conflict with"))
		}
		if !shown && !strings.Contains(trailer, ref) {
			t.Errorf("%s shows no Problems section and the trailer does not name it", ref)
		}
	}
}

// findFinding decodes a fake reply the way ListFindings does.
func findFinding(m map[string]any) Finding {
	raw, _ := json.Marshal(m)
	var f Finding
	if err := json.Unmarshal(raw, &f); err != nil {
		panic(err)
	}
	return f
}

func TestGetItems_CommentLineShowsTheAgent(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{
		{"user_id": "u1", "display_name": "Ada", "email": "ada@x.io", "role": "member"},
	})
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, nil))
	api.data("GET /api/v1/default/projects/TF/items/7/comments", []map[string]any{
		{"id": "c1", "author_id": "u1", "body": "From the agent", "visibility": "public", "created_at": "2026-12-03T00:00:00Z",
			"via_agent": map[string]any{"key": "designer", "name": "Designer"}},
		{"id": "c2", "author_id": "u1", "body": "From the user", "visibility": "public", "created_at": "2026-12-04T00:00:00Z"},
		{"id": "c3", "author_id": "u1", "body": "Nameless agent", "visibility": "public", "created_at": "2026-12-05T00:00:00Z",
			"via_agent": map[string]any{"key": "x", "name": ""}},
		{"id": "c4", "author_id": "u1", "body": "Blank-named agent", "visibility": "public", "created_at": "2026-12-06T00:00:00Z",
			"via_agent": map[string]any{"key": "y", "name": "  "}},
	})
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}, "include": []string{"comments"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"**Ada** · via Designer · 2026-12-03T00:00:00Z · comment id c1\n",
		"**Ada** · 2026-12-04T00:00:00Z · comment id c2\n",
		"**Ada** · 2026-12-05T00:00:00Z · comment id c3\n",
		"**Ada** · 2026-12-06T00:00:00Z · comment id c4\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Count(text, "via ") != 1 {
		t.Errorf("only the agent's comment carries a mark:\n%s", text)
	}
}

func TestGetItems_HistoryLineShowsTheAgent(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{})
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, nil))
	actor := map[string]any{"id": "u1", "display_name": "Ada"}
	event := func(id string, metadata map[string]any) map[string]any {
		return map[string]any{
			"id": id, "event_type": "priority_changed", "actor": actor, "field_name": "priority",
			"old_value": "medium", "new_value": "high", "metadata": metadata, "created_at": "T-" + id,
		}
	}
	api.data("GET /api/v1/default/projects/TF/items/7/events", []map[string]any{
		event("a", map[string]any{"via_agent_key": "designer", "via_agent_name": "Designer"}),
		event("b", map[string]any{}),
		event("c", map[string]any{"via_agent_name": 7}),
		event("d", map[string]any{"via_agent_name": ""}),
		event("e", nil),
		event("f", map[string]any{"via_agent_name": "  "}),
	})
	text, isErr := runTool(t, handleGetItems, map[string]any{"items": []string{"TF-7"}, "include": []string{"history"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	for _, want := range []string{
		"- T-a priority_changed by Ada via Designer (priority: medium → high)\n",
		"- T-b priority_changed by Ada (priority: medium → high)\n",
		"- T-c priority_changed by Ada (priority: medium → high)\n",
		"- T-d priority_changed by Ada (priority: medium → high)\n",
		"- T-e priority_changed by Ada (priority: medium → high)\n",
		"- T-f priority_changed by Ada (priority: medium → high)\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestFormatProblems_ListsAtMostMaxProblemFindingsAndCountsTheRest(t *testing.T) {
	findings := func(n int) []Finding {
		out := make([]Finding, n)
		for i := range out {
			out[i] = findFinding(findingJSON("duplicate", "high", fmt.Sprintf("Why %d.", i+1), "a", "b", fmt.Sprintf("TF-%d", i+100), "Other"))
		}
		return out
	}
	t.Run("25 print 20, in order, then the rest counted", func(t *testing.T) {
		got := formatProblems("TF-7", findings(25))
		if n := strings.Count(got, "\n- duplicate of "); n != 20 {
			t.Errorf("listed %d findings, want 20:\n%s", n, got)
		}
		for _, want := range []string{": Why 1.\n", ": Why 20.\n", "\n…and 5 more open findings.\n"} {
			if !strings.Contains(got, want) {
				t.Errorf("result lacks %q:\n%s", want, got)
			}
		}
		if strings.Contains(got, "Why 21.") {
			t.Errorf("a finding past the 20th is listed:\n%s", got)
		}
		if !strings.HasSuffix(got, "…and 5 more open findings.\n") {
			t.Errorf("the count is not the last line:\n%s", got)
		}
	})
	t.Run("20 print all and no count", func(t *testing.T) {
		got := formatProblems("TF-7", findings(20))
		if strings.Contains(got, "more open finding") || strings.Count(got, "\n- duplicate of ") != 20 {
			t.Errorf("want all 20 and no count:\n%s", got)
		}
	})
	t.Run("21 leave one, said in the singular", func(t *testing.T) {
		got := formatProblems("TF-7", findings(21))
		if !strings.HasSuffix(got, "…and 1 more open finding.\n") {
			t.Errorf("want the singular count last:\n%s", got)
		}
	})
}
