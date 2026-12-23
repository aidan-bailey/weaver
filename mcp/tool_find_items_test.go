package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// findItemsQuery returns the query of the one request made to path exactly.
func findItemsQuery(t *testing.T, api *fakeAPI, path string) url.Values {
	t.Helper()
	var found []apiCall
	for _, c := range api.sent("GET " + path) {
		if c.Path == path {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one request to %s, got %d; requests: %v", path, len(found), api.requests())
	}
	q, err := url.ParseQuery(found[0].Query)
	if err != nil {
		t.Fatalf("parsing query %q: %v", found[0].Query, err)
	}
	return q
}

// findItemsPage answers a list route with rows and paging meta.
func findItemsPage(rows []map[string]any, total int, cursor string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		meta := map[string]any{"total": total, "has_more": cursor != ""}
		if cursor != "" {
			meta["cursor"] = cursor
		}
		writeAPIData(w, rows, meta)
	}
}

func TestFindItems_ProjectFiltersResolveNamesAndRowsPrintNames(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{
		{"user_id": "u1", "display_name": "Ann Lee", "email": "ann@x.io", "role": "member"},
	})
	api.data("GET /api/v1/users", []map[string]any{{"id": "u1", "email": "ann@x.io", "display_name": "Ann Lee"}})
	api.data("GET /api/v1/default/projects/TF/workflows/statuses", []map[string]any{
		{"name": "open", "display_name": "Open", "category": "todo"},
		{"name": "in_progress", "display_name": "In Progress", "category": "in_progress"},
	})
	api.data("GET /api/v1/default/projects/TF/milestones", []map[string]any{{"id": "m1", "name": "v1"}})
	api.data("GET /api/v1/default/projects/TF/queues", []map[string]any{{"id": "q1", "name": "Support"}})
	api.data("GET /api/v1/default/projects/TF/repositories", []map[string]any{{"id": "repo1", "name": "weaver", "full_name": "acme/weaver"}})
	api.data("GET /api/v1/default/projects/TF/items/1", itemJSON("TF", 1, nil))
	api.on("GET /api/v1/default/projects/TF/items", findItemsPage([]map[string]any{
		itemJSON("TF", 7, map[string]any{
			"assignee_id": "u1", "milestone_id": "m1", "labels": []string{"ui"},
			"parent":           map[string]any{"id": "uuid-TF-1", "project_key": "TF", "item_number": 1, "display_id": "TF-1", "title": "Epic"},
			"sub_item_summary": map[string]any{"total": 4, "completed": 1, "blocked": 1},
			"blocker_summary":  map[string]any{"open": 2},
			"repositories":     []map[string]any{{"id": "repo1", "name": "weaver"}},
			"due_date":         "2026-12-20",
		}),
		itemJSON("TF", 8, nil),
	}, 120, "uuid-TF-8"))

	text, isErr := runTool(t, handleFindItems, map[string]any{
		"project": "TF", "status": []string{"in progress"}, "assignee": "ann@x.io", "milestone": []string{"v1"},
		"repositories": []string{"acme/weaver"}, "label": []string{"ui", "api"}, "queue": []string{"support"},
		"parent": "TF-1", "has_parent": true, "has_sub_items": false, "has_problems": true, "dependency": "blocked", "text": "login",
		"sort": "priority", "order": "asc", "limit": 2, "cursor": "c-1", "type": []string{"bug", "task"}, "priority": []string{"high"},
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	q := findItemsQuery(t, api, "/api/v1/default/projects/TF/items")
	for k, want := range map[string]string{
		"status": "in_progress", "assignees": "u1", "milestones": "m1", "repositories": "repo1", "labels_all": "ui,api",
		"queue": "q1", "parent": "uuid-TF-1", "has_parent": "true", "has_sub_items": "false", "has_problems": "true", "dependency": "blocked",
		"q": "login", "sort": "priority", "order": "asc", "limit": "2", "cursor": "c-1", "type": "bug,task", "priority": "high",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}
	if q.Has("label") {
		t.Errorf("label sent as the deprecated ?label=: %v", q)
	}
	for _, want := range []string{
		"2 of 120 matching", "- TF-7 [task] Item 7 · open · medium · Ann Lee · milestone v1 · labels ui · parent TF-1 · sub-items 1/4 done (1 blocked) · BLOCKED by 2 · repos weaver · due 2026-12-20",
		"- TF-8 [task] Item 8 · open · medium · unassigned", "Total: 120.", `cursor "uuid-TF-8"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, " u1") || strings.Contains(text, "m1") {
		t.Errorf("result prints an ID where it has a name:\n%s", text)
	}
}

func TestFindItems_ComplexityFilterAndSort(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{})
	api.on("GET /api/v1/default/projects/TF/items", findItemsPage([]map[string]any{
		itemJSON("TF", 1, map[string]any{"complexity": "high"}),
		itemJSON("TF", 2, nil),
	}, 2, ""))
	text, isErr := runTool(t, handleFindItems, map[string]any{
		"project": "TF", "complexity": []string{"low", "none"}, "sort": "complexity",
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	q := findItemsQuery(t, api, "/api/v1/default/projects/TF/items")
	if q.Get("complexity") != "low,none" || q.Get("sort") != "complexity" {
		t.Errorf("query = %v, want complexity=low,none and sort=complexity", q)
	}
	if !strings.Contains(text, "- TF-1 [task] Item 1 · open · medium · high · unassigned") {
		t.Errorf("the item with a complexity lacks it after its priority:\n%s", text)
	}
	if !strings.Contains(text, "- TF-2 [task] Item 2 · open · medium · unassigned") {
		t.Errorf("the item without a complexity shows one:\n%s", text)
	}
}

func TestFindItems_UnknownComplexityIsRefusedBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	text, isErr := runTool(t, handleFindItems, map[string]any{"complexity": []string{"3"}})
	if !isErr || !strings.Contains(text, "complexity") {
		t.Errorf("want an error naming complexity, got %v: %s", isErr, text)
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("requests were made: %v", reqs)
	}
}

func TestFindItems_WithoutProjectUsesTheGlobalRouteAndQualifiesAmbiguousKeys(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF", "acme/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{{"user_id": "u1", "display_name": "Ann Lee"}})
	api.data("GET /api/v1/acme/projects/TF/members", []map[string]any{{"user_id": "u2", "display_name": "Bo Chan"}})
	api.data("GET /api/v1/repositories", []map[string]any{{"id": "repo1", "name": "weaver"}})
	api.on("GET /api/v1/items", findItemsPage([]map[string]any{
		itemJSON("TF", 3, map[string]any{"namespace_slug": "acme", "assignee_id": "u2"}),
		itemJSON("TF", 4, map[string]any{"namespace_slug": "default", "assignee_id": "u1"}),
	}, 2, ""))

	text, isErr := runTool(t, handleFindItems, map[string]any{
		"namespace": "d", "status_category": []string{"todo", "in_progress"}, "assignee": "me", "repositories": []string{"weaver"}, "has_problems": true,
	})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	q := findItemsQuery(t, api, "/api/v1/items")
	for k, want := range map[string]string{"namespace": "default", "status_category": "todo,in_progress", "assignees": "me", "repositories": "repo1", "has_problems": "true", "limit": "50"} {
		if got := q.Get(k); got != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}
	for _, want := range []string{"- acme/TF-3 [task] Item 3 · open · medium · Bo Chan", "- default/TF-4 [task] Item 4 · open · medium · Ann Lee", "Total: 2."} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "cursor") {
		t.Errorf("no more pages: no cursor wanted:\n%s", text)
	}
}

func TestFindItems_ProjectWithStatusCategoryNarrowsTheGlobalRoute(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	api.on("GET /api/v1/items", findItemsPage([]map[string]any{}, 0, ""))
	text, isErr := runTool(t, handleFindItems, map[string]any{"project": "TF", "status_category": []string{"done"}, "parent": "none"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	q := findItemsQuery(t, api, "/api/v1/items")
	if q.Get("project") != "acme/TF" || q.Get("status_category") != "done" || q.Get("parent") != "none" {
		t.Errorf("want project acme/TF, status_category done, parent none; got %v", q)
	}
	if !strings.Contains(text, "No work items match.") {
		t.Errorf("want the empty message:\n%s", text)
	}
}

// label means "carries all of these" on the global route too, sent as
// labels_all (the API's ?label= is its deprecated alias; both together is a 400).
func TestFindItems_LabelIsSentAsLabelsAllAcrossProjects(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{})
	api.on("GET /api/v1/items", findItemsPage([]map[string]any{
		itemJSON("TF", 5, map[string]any{"namespace_slug": "default", "labels": []string{"bug", "weaver/api"}}),
	}, 1, ""))
	text, isErr := runTool(t, handleFindItems, map[string]any{"label": []string{"bug", "weaver/api"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	q := findItemsQuery(t, api, "/api/v1/items")
	if q.Get("labels_all") != "bug,weaver/api" || q.Has("label") {
		t.Errorf("want labels_all=bug,weaver/api and no label; got %v", q)
	}
	if !strings.Contains(text, "labels bug, weaver/api") {
		t.Errorf("want the row's labels:\n%s", text)
	}
}

func TestFindItems_RefusesBadCombinationsBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"status": []string{"open"}}, "give project"},
		{map[string]any{"milestone": []string{"v1"}}, "give project"},
		{map[string]any{"queue": []string{"Support"}}, "give project"},
		{map[string]any{"project": "TF", "queue": []string{"a", "b"}}, "one queue"},
		{map[string]any{"project": "TF", "status": []string{"open"}, "status_category": []string{"todo"}}, "not both"},
		{map[string]any{"status_category": []string{"later"}}, "unknown status_category"},
		{map[string]any{"sort": "rank"}, "unknown sort"},
		{map[string]any{"detail": "everything"}, "unknown detail"},
		{map[string]any{"include_completed": true}, "inbox"},
		{map[string]any{"kinds": []string{"comment"}}, "kinds goes with query"},
		{map[string]any{"query": "login", "status": []string{"open"}}, "use text"},
		{map[string]any{"query": strings.Repeat("a", 201)}, "too long"},
		{map[string]any{"query": "x", "kinds": []string{"ticket"}}, "unknown kind"},
		{map[string]any{"query": "x", "kinds": []string{"github_issue"}}, "unknown kind"},
		{map[string]any{"inbox": true, "project": "TF"}, "inbox combines only with text"},
		{map[string]any{"inbox": true, "cursor": "c"}, "inbox combines only with text"},
		{map[string]any{"query": "login", "has_problems": true}, "use text"},
		{map[string]any{"inbox": true, "has_problems": true}, "inbox combines only with text"},
		{map[string]any{"limit": -1}, "limit"},
	}
	for i, tc := range cases {
		text, isErr := runTool(t, handleFindItems, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("case %d %v: want an error with %q, got %v: %s", i, tc.args, tc.want, isErr, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("refused calls must make no request, made %v", reqs)
	}
}

func TestFindItems_UnknownStatusNamesTheProjectsStatuses(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/workflows/statuses", []map[string]any{
		{"name": "open", "display_name": "Open", "category": "todo"}, {"name": "done", "display_name": "Done", "category": "done"},
	})
	text, isErr := runTool(t, handleFindItems, map[string]any{"project": "TF", "status": []string{"shipped"}})
	if !isErr || !strings.Contains(text, `no status "shipped". There are: open, done`) {
		t.Errorf("want the statuses that would work, got %v: %s", isErr, text)
	}
}

func TestFindItems_APIErrorIsAnErrorResult(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.fails("GET /api/v1/default/projects/TF/items", http.StatusBadRequest, "invalid cursor parameter")
	text, isErr := runTool(t, handleFindItems, map[string]any{"project": "TF", "cursor": "nope"})
	if !isErr || !strings.Contains(text, "invalid cursor parameter") {
		t.Errorf("want the API's message as an error, got %v: %s", isErr, text)
	}
}

func TestFindItems_InboxListsInInboxOrderWithItsTotal(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/user/inbox", map[string]any{
		"items": []map[string]any{
			{"id": "in-1", "display_id": "TF-9", "project_key": "TF", "project_name": "TF project", "title": "Fix login", "type": "bug",
				"status": "open", "priority": "high", "assignee_display_name": "Ann Lee", "due_date": "2026-12-24", "description": "Body text"},
			{"id": "in-2", "display_id": "TF-2", "project_key": "TF", "project_name": "Unknown", "title": "Other", "type": "task", "status": "done", "priority": "low"},
		},
		"total": 2, "has_more": false,
	})
	text, isErr := runTool(t, handleFindItems, map[string]any{"inbox": true, "text": "x", "include_completed": true, "detail": "full"})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	q := findItemsQuery(t, api, "/api/v1/user/inbox")
	if q.Get("search") != "x" || q.Get("include_completed") != "true" || q.Get("limit") != "50" {
		t.Errorf("inbox query = %v", q)
	}
	for _, want := range []string{
		"Your inbox: 2 items (completed items included)", "1. TF-9 [bug] Fix login · open · high · Ann Lee · due 2026-12-24", "  Body text",
		"2. TF-2 [task] Other · done · low · unassigned",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "in-1") {
		t.Errorf("result prints the inbox entry ID:\n%s", text)
	}
}

func TestFindItems_QuerySearchesByMeaningInTheResolvedProject(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF")
	api.on("GET /api/v1/search", func(w http.ResponseWriter, _ *http.Request) {
		writeAPIData(w, map[string]any{
			"fts": map[string]any{"results": []map[string]any{
				{"entity_type": "comment", "entity_id": "c1", "project_key": "TF", "item_number": 5, "snippet": "Repro steps"},
			}},
			"semantic": map[string]any{"available": true, "status": "complete", "results": []map[string]any{
				{"entity_type": "work_item", "entity_id": "w1", "project_key": "TF", "item_number": 5, "status": "open", "score": 0.81, "snippet": "Login fails"},
			}},
		}, nil)
	})
	text, isErr := runTool(t, handleFindItems, map[string]any{"query": "login broken", "project": "TF", "kinds": []string{"work_item", "comment"}})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	q := findItemsQuery(t, api, "/api/v1/search")
	for k, want := range map[string]string{"q": "login broken", "project": "TF", "namespace": "acme", "entity_type": "work_item,comment", "limit": "10"} {
		if got := q.Get(k); got != want {
			t.Errorf("search %s = %q, want %q", k, got, want)
		}
	}
	for _, want := range []string{`Semantic matches for "login broken" (1):`, "1. TF-5 · open · score 0.81", "Keyword matches the semantic search missed (1):", "1. comment on TF-5"} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text)
		}
	}
}

func TestFindItemsTool_QueryOnlyInRunnerSets(t *testing.T) {
	for _, set := range toolSets {
		tool := findItemsTool(set)
		if !json.Valid(tool.RawInputSchema) {
			t.Fatalf("%s: schema is not valid JSON", set)
		}
		var schema struct {
			Properties map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(tool.RawInputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		_, hasQuery := schema.Properties["query"]
		_, hasKinds := schema.Properties["kinds"]
		if want := slices.Contains(runnerSets, set); hasQuery != want || hasKinds != want {
			t.Errorf("%s: query %v, kinds %v; want both %v", set, hasQuery, hasKinds, want)
		}
		if _, ok := schema.Properties["inbox"]; !ok {
			t.Errorf("%s: inbox missing", set)
		}
	}
}

func TestFindItems_FullDetailStaysUnderTheLimitAndNamesCutDescriptions(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/members", []map[string]any{})
	long := strings.Repeat("A line of description text.\n", 120) // about 3.4 KB
	rows := make([]map[string]any, 100)
	for i := range rows {
		rows[i] = itemJSON("TF", i+1, map[string]any{"description": long})
	}
	api.on("GET /api/v1/default/projects/TF/items", findItemsPage(rows, 340, "uuid-TF-100"))

	text, isErr := runTool(t, handleFindItems, map[string]any{"project": "TF", "detail": "full", "limit": 500})
	if isErr {
		t.Fatalf("error result: %s", text)
	}
	if q := findItemsQuery(t, api, "/api/v1/default/projects/TF/items"); q.Get("limit") != "100" {
		t.Errorf("limit = %q, want it capped at 100", q.Get("limit"))
	}
	if len(text) > maxResultChars {
		t.Fatalf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	for i := 1; i <= 100; i++ {
		ref := fmt.Sprintf("TF-%d", i)
		if !strings.Contains(text, ref+" ") && !strings.Contains(text, ref+",") && !strings.Contains(text, ref+".") {
			t.Errorf("TF-%d is neither shown nor named", i)
		}
	}
	for _, want := range []string{"description cut short", "get_items reads them whole", `cursor "uuid-TF-100"`, "Total: 340."} {
		if !strings.Contains(text, want) {
			t.Errorf("result lacks %q:\n%s", want, text[len(text)-800:])
		}
	}
}

// A namespace given without a project narrows the search by itself; the
// description says so, since a model otherwise believes a project is needed.
func TestFindItemsTool_NamespaceDescriptionSaysItNarrowsWithoutProject(t *testing.T) {
	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(findItemsTool(setFull).RawInputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Properties["namespace"].Description; !strings.Contains(got, "without project") {
		t.Errorf("namespace description = %q, want it to say \"without project\"", got)
	}
}
