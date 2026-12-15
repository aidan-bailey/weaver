package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

// callsTo returns the calls made to exactly "METHOD /path".
func callsTo(api *fakeAPI, route string) []apiCall {
	var out []apiCall
	for _, c := range api.sent(route) {
		if c.Method+" "+c.Path == route {
			out = append(out, c)
		}
	}
	return out
}

// serveCreates answers item creates in default/TF, numbering new items from
// 101 and echoing the title and priority. A title in fail is refused.
func serveCreates(api *fakeAPI, fail ...string) {
	var mu sync.Mutex
	next := 100
	api.on("POST /api/v1/default/projects/TF/items", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		title, _ := body["title"].(string)
		if slices.Contains(fail, title) {
			writeAPIError(w, http.StatusBadRequest, "title rejected")
			return
		}
		mu.Lock()
		next++
		n := next
		mu.Unlock()
		extra := map[string]any{"title": title, "url": fmt.Sprintf("https://weaver.test/TF-%d", n)}
		if p, ok := body["priority"].(string); ok && p != "" {
			extra["priority"] = p
		}
		writeAPIData(w, itemJSON("TF", n, extra), nil)
	})
}

func TestCreateItems_ParentAndChildrenJoinedByRefInOrder(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	serveCreates(api)
	api.data("POST /api/v1/default/projects/TF/items/103/relations", map[string]any{"id": "r1"})

	text, isErr := runTool(t, handleCreateItems, map[string]any{"items": []map[string]any{
		{"project": "TF", "title": "Epic", "type": "epic", "priority": "high", "ref": "epic"},
		{"project": "TF", "title": "Child A", "parent": "$epic", "ref": "a"},
		{"project": "TF", "title": "Child B", "parent": "$epic", "relations": []map[string]any{{"type": "blocked_by", "target": "$a"}}},
	}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	creates := callsTo(api, "POST /api/v1/default/projects/TF/items")
	if len(creates) != 3 {
		t.Fatalf("made %d creates, want 3; requests: %v", len(creates), api.requests())
	}
	epic, a, b := bodyOf(t, creates[0]), bodyOf(t, creates[1]), bodyOf(t, creates[2])
	if epic["title"] != "Epic" || epic["type"] != "epic" || epic["parent_id"] != nil {
		t.Errorf("first create = %v, want the epic with no parent", epic)
	}
	for _, child := range []map[string]any{a, b} {
		if child["parent_id"] != "uuid-TF-101" || child["type"] != "task" || child["priority"] != "high" {
			t.Errorf("child %v: want parent_id uuid-TF-101, type task and the parent's priority", child)
		}
	}
	if a["title"] != "Child A" || b["title"] != "Child B" {
		t.Errorf("children created out of order: %v, %v", a["title"], b["title"])
	}
	rel := bodyOf(t, callsTo(api, "POST /api/v1/default/projects/TF/items/103/relations")[0])
	if rel["target_display_id"] != "TF-102" || rel["relation_type"] != "blocked_by" {
		t.Errorf("relation = %v, want blocked_by TF-102 ($a)", rel)
	}
	for _, want := range []string{
		"Done: 3 of 3", `- TF-101: created "Epic" https://weaver.test/TF-101`,
		`- TF-103: created "Child B" https://weaver.test/TF-103, blocked_by TF-102`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestCreateItems_SkipsChildrenWhenTheParentFails(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	serveCreates(api, "Epic")

	text, isErr := runTool(t, handleCreateItems, map[string]any{"items": []map[string]any{
		{"project": "TF", "title": "Epic", "ref": "epic"},
		{"project": "TF", "title": "Child", "parent": "$epic", "ref": "child"},
		{"project": "TF", "title": "Grandchild", "parent": "$child"},
		{"project": "TF", "title": "Loose"},
	}})
	if isErr {
		t.Fatalf("one item was created: not an error result: %s", text)
	}
	for _, want := range []string{
		"Done: 1 of 4; 3 failed or skipped. Nothing was rolled back.",
		`- FAILED items[0] "Epic": title rejected`,
		`- SKIPPED items[1] "Child": its parent $epic was not created`,
		`- SKIPPED items[2] "Grandchild": its parent $child was not created`,
		`- TF-101: created "Loose"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if n := len(callsTo(api, "POST /api/v1/default/projects/TF/items")); n != 2 {
		t.Errorf("made %d creates, want 2 (the epic and the loose item)", n)
	}

	text, isErr = runTool(t, handleCreateItems, map[string]any{"items": []map[string]any{{"project": "TF", "title": "Epic"}}})
	if !isErr {
		t.Errorf("nothing was created: want an error result: %s", text)
	}
}

func TestCreateItems_ResolvesNamesToIDs(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	serveCreates(api)
	api.data("GET /api/v1/users", []map[string]any{{"id": "u1", "email": "ann@x.io", "display_name": "Ann Lee"}})
	api.data("GET /api/v1/default/projects/TF/milestones", []map[string]any{{"id": "m1", "name": "v1"}})
	api.data("GET /api/v1/default/projects/TF/queues", []map[string]any{{"id": "q1", "name": "Support"}})
	api.data("GET /api/v1/default/projects/TF/repositories", []map[string]any{{"id": "repo1", "name": "weaver", "full_name": "acme/weaver"}})
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, map[string]any{"priority": "low"}))

	text, isErr := runTool(t, handleCreateItems, map[string]any{"items": []map[string]any{
		{"project": "TF", "title": "One", "assignee": "ann@x.io", "milestone": "v1", "queue": "support",
			"repositories": []string{"acme/weaver"}, "status": "in_progress", "due_date": "2026-12-31",
			"labels": []string{"a"}, "description": "Body", "parent": "TF-7"},
		{"project": "TF", "title": "Two", "parent": "TF-7", "priority": "critical", "assignee": "none"},
	}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	creates := callsTo(api, "POST /api/v1/default/projects/TF/items")
	one, two := bodyOf(t, creates[0]), bodyOf(t, creates[1])
	want := map[string]any{
		"assignee_id": "u1", "milestone_id": "m1", "queue_id": "q1", "status": "in_progress", "due_date": "2026-12-31",
		"description": "Body", "parent_id": "uuid-TF-7", "type": "task", "priority": "low",
	}
	for k, v := range want {
		if one[k] != v {
			t.Errorf("%s = %v, want %v", k, one[k], v)
		}
	}
	if fmt.Sprint(one["repository_ids"]) != "[repo1]" || fmt.Sprint(one["labels"]) != "[a]" {
		t.Errorf("repository_ids = %v, labels = %v", one["repository_ids"], one["labels"])
	}
	if two["priority"] != "critical" || two["parent_id"] != "uuid-TF-7" || two["assignee_id"] != nil {
		t.Errorf("second create = %v, want its own priority, the parent and no assignee", two)
	}
	if n := len(callsTo(api, "GET /api/v1/default/projects/TF/items/7")); n != 1 {
		t.Errorf("the parent was read %d times, want once", n)
	}
}

// complexity is sent as the level given. A sub-item that names none sends no
// complexity key, whatever its parent has.
func TestCreateItems_Complexity(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	serveCreates(api)
	api.data("GET /api/v1/default/projects/TF/items/7", itemJSON("TF", 7, map[string]any{"complexity": "xhigh"}))

	text, isErr := runTool(t, handleCreateItems, map[string]any{"items": []map[string]any{
		{"project": "TF", "title": "Hard", "complexity": "high"},
		{"project": "TF", "title": "Child", "parent": "TF-7"},
	}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	creates := callsTo(api, "POST /api/v1/default/projects/TF/items")
	if got := bodyOf(t, creates[0])["complexity"]; got != "high" {
		t.Errorf("complexity = %v, want high", got)
	}
	if body := bodyOf(t, creates[1]); body["complexity"] != nil {
		t.Errorf("a sub-item that names no complexity sent %v: %v", body["complexity"], body)
	} else if _, present := body["complexity"]; present {
		t.Errorf("a sub-item that names no complexity sent the key: %v", body)
	}
}

// An unknown label is the API's 400 for that element, with its message; the
// other items are created.
func TestCreateItems_UnknownLabelIsReportedForItsItem(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.on("POST /api/v1/default/projects/TF/items", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if fmt.Sprint(body["labels"]) == "[nope]" {
			writeValidationError(w, http.StatusBadRequest, "label_not_found", "no label named nope applies to this item", map[string]string{"names": "nope"})
			return
		}
		writeAPIData(w, itemJSON("TF", 101, map[string]any{"title": body["title"]}), nil)
	})
	text, isErr := runTool(t, handleCreateItems, map[string]any{"items": []map[string]any{
		{"project": "TF", "title": "Bad", "labels": []string{"nope"}},
		{"project": "TF", "title": "Good", "labels": []string{"bug"}},
	}})
	if isErr {
		t.Fatalf("one item was created: not an error result: %s", text)
	}
	for _, want := range []string{
		`- FAILED items[0] "Bad": no label named nope applies to this item (HTTP 400, error_key label_not_found, names=nope)`,
		`- TF-101: created "Good"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestCreateItems_AFailedRelationKeepsTheItem(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF", "other/OPS")
	serveCreates(api)
	api.fails("POST /api/v1/default/projects/TF/items/101/relations", http.StatusConflict, "this link already exists")

	text, isErr := runTool(t, handleCreateItems, map[string]any{"items": []map[string]any{
		{"project": "TF", "title": "One", "relations": []map[string]any{
			{"type": "relates_to", "target": "TF-5"}, {"type": "blocks", "target": "other/OPS-1"},
		}},
		{"project": "TF", "title": "Two"},
	}})
	if isErr {
		t.Fatalf("one item fully done: not an error result: %s", text)
	}
	for _, want := range []string{
		"Done: 1 of 2",
		`- FAILED TF-101: after created "One" https://weaver.test/TF-101: relates_to TF-5: this link already exists`,
		"OPS-1 is in namespace other",
		`- TF-102: created "Two"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	rels := callsTo(api, "POST /api/v1/default/projects/TF/items/101/relations")
	if len(rels) != 1 || bodyOf(t, rels[0])["target_display_id"] != "TF-5" {
		t.Errorf("want one relation request, to TF-5; got %v", rels)
	}
}

func TestCreateItems_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	many := make([]map[string]any, maxTargets)
	for i := range many {
		many[i] = map[string]any{"project": "TF", "title": fmt.Sprintf("T%d", i)}
	}
	many[0]["relations"] = []map[string]any{{"type": "blocks", "target": "TF-1"}}
	cases := map[string][]map[string]any{
		"empty":            {},
		"no title":         {{"project": "TF"}},
		"no project":       {{"title": "T"}},
		"unknown label":    {{"project": "TF", "title": "T", "parent": "$nope"}},
		"later label":      {{"project": "TF", "title": "T", "parent": "$b"}, {"project": "TF", "title": "U", "ref": "b"}},
		"own label":        {{"project": "TF", "title": "T", "ref": "a", "relations": []map[string]any{{"type": "blocks", "target": "$a"}}}},
		"ref twice":        {{"project": "TF", "title": "T", "ref": "a"}, {"project": "TF", "title": "U", "ref": "a"}},
		"bad type":         {{"project": "TF", "title": "T", "relations": []map[string]any{{"type": "parent_of", "target": "TF-1"}}}},
		"no target":        {{"project": "TF", "title": "T", "relations": []map[string]any{{"type": "blocks"}}}},
		"over 200 targets": many,
	}
	for name, items := range cases {
		if text, isErr := runTool(t, handleCreateItems, map[string]any{"items": items}); !isErr {
			t.Errorf("%s: want an error result, got: %s", name, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("a refused batch must make no request, made %v", reqs)
	}
}

func TestItemWriteTools_DefinitionsAreValidJSON(t *testing.T) {
	defs := map[string]func(string) mcp.Tool{
		"create_items": createItemsTool, "add_comments": addCommentsTool, "relate_items": relateItemsTool,
		"split_item": splitItemTool, "log_time": logTimeTool,
	}
	total := 0
	for name, define := range defs {
		raw, err := json.Marshal(define(setFull))
		if err != nil {
			t.Fatalf("%s: the definition is not valid JSON: %v", name, err)
		}
		var tool struct {
			Name        string         `json:"name"`
			InputSchema map[string]any `json:"inputSchema"`
		}
		if err := json.Unmarshal(raw, &tool); err != nil || tool.Name != name || tool.InputSchema["type"] != "object" {
			t.Errorf("%s: got name %q, schema %v (%v)", name, tool.Name, tool.InputSchema, err)
		}
		total += len(raw)
		t.Logf("%s: %d bytes", name, len(raw))
	}
	t.Logf("total: %d bytes", total)
}
