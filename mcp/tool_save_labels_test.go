package main

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
)

const testRepoID = "0193f0c2-7a1e-7c3d-9b5a-2f4e6d8c1a0b"

// fakeLabel is a label as labelResponse (api/internal/handler/label.go)
// encodes it.
func fakeLabel(id, name, scope string, itemCount int) map[string]any {
	return map[string]any{
		"id": id, "name": name, "color": "#22c55e", "description": "", "scope": scope,
		"item_count": itemCount, "can_manage": true,
		"created_at": "2026-12-14T00:00:00Z", "updated_at": "2026-12-14T00:00:00Z",
	}
}

// serveRepository registers the cross-namespace repository list
// (globalRepositoryResponse, api/internal/handler/global.go) with one
// repository, weaver, in namespace acme.
func serveRepository(api *fakeAPI) {
	api.data("GET /api/v1/repositories", []map[string]any{{"id": testRepoID, "name": "weaver", "namespace_slug": "acme"}})
}

// answerLabel makes route answer with the label it was sent, as id, in scope.
func answerLabel(t *testing.T, api *fakeAPI, route, id, scope string, status int) {
	api.on(route, func(w http.ResponseWriter, r *http.Request) {
		l := fakeLabel(id, "", scope, 0)
		b := bodyOf(t, apiCall{Method: r.Method, Path: r.URL.Path, Body: readBody(r)})
		for k, v := range b {
			l[k] = v
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		writeAPIData(w, l, nil)
	})
}

func readBody(r *http.Request) string {
	var sb strings.Builder
	buf := make([]byte, 512)
	for {
		n, err := r.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			return sb.String()
		}
	}
}

func TestSaveLabels_CreatesAtEachScope(t *testing.T) {
	cases := []struct {
		scope string
		entry map[string]any
		route string
		name  string
	}{
		{"global", map[string]any{}, "POST /api/v1/admin/labels", "global"},
		{"namespace", map[string]any{"namespace": "acme"}, "POST /api/v1/namespaces/acme/labels", "namespace acme"},
		{"project", map[string]any{"project": "TF"}, "POST /api/v1/default/projects/TF/labels", "project TF"},
		{"repository", map[string]any{"repository": "weaver"}, "POST /api/v1/namespaces/acme/repositories/" + testRepoID + "/labels", "repository weaver"},
	}
	for _, tc := range cases {
		t.Run(tc.scope, func(t *testing.T) {
			api := newFakeAPI(t)
			api.projects("default/TF")
			serveRepository(api)
			answerLabel(t, api, tc.route, "l1", tc.scope, http.StatusCreated)
			entry := map[string]any{"name": "size/XS", "color": "#22c55e", "description": "One file"}
			for k, v := range tc.entry {
				entry[k] = v
			}

			text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{entry}})
			line := fmt.Sprintf("- created %s label size/XS (id l1)", tc.name)
			if isErr || !strings.Contains(text, "Done: 1 of 1") || !strings.Contains(text, line) {
				t.Errorf("want %q, got %v:\n%s", line, isErr, text)
			}
			posts := api.sent("POST ")
			if len(posts) != 1 || posts[0].Method+" "+posts[0].Path != tc.route {
				t.Fatalf("posts = %v, want only %s", posts, tc.route)
			}
			want := map[string]any{"name": "size/XS", "color": "#22c55e", "description": "One file"}
			if got := bodyOf(t, posts[0]); !reflect.DeepEqual(got, want) {
				t.Errorf("body = %v, want %v", got, want)
			}
		})
	}
}

func TestSaveLabels_EditSendsOnlyGivenFields(t *testing.T) {
	cases := []struct {
		name  string
		entry map[string]any
		body  string
		line  string
	}{
		{"color", map[string]any{"label": "bug", "project": "TF", "color": "#112233"}, `{"color":"#112233"}`,
			"- updated project TF label bug (id l2): color #22c55e → #112233"},
		{"cleared description", map[string]any{"label": "bug", "project": "TF", "description": ""}, `{"description":""}`,
			"- updated project TF label bug (id l2): description cleared"},
		{"trimmed name and colour", map[string]any{"label": "bug", "project": "TF", "name": " defect ", "color": " #112233\n"},
			`{"color":"#112233","name":"defect"}`, "- updated project TF label bug (id l2): name bug → defect, color #22c55e → #112233"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t)
			api.projects("default/TF")
			api.data("GET /api/v1/default/projects/TF/labels", []map[string]any{fakeLabel("l2", "bug", "project", 3)})
			answerLabel(t, api, "PATCH /api/v1/labels/l2", "l2", "project", http.StatusOK)

			text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{tc.entry}})
			if isErr || !strings.Contains(text, tc.line) {
				t.Errorf("want %q, got %v:\n%s", tc.line, isErr, text)
			}
			patches := api.sent("PATCH ")
			if len(patches) != 1 || patches[0].Path != "/api/v1/labels/l2" || strings.TrimSpace(patches[0].Body) != tc.body {
				t.Errorf("patches = %v, want one to /api/v1/labels/l2 with %s", patches, tc.body)
			}
		})
	}
}

func TestSaveLabels_EditMatchesOnlyTheScopesOwnLabels(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.data("GET /api/v1/default/projects/TF/labels", []map[string]any{fakeLabel("g1", "bug", "global", 3)})

	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{map[string]any{"label": "bug", "project": "TF", "color": "#112233"}}})
	if !isErr || !strings.Contains(text, `no label "bug" of project TF: it is a global label here, so give no scope instead`) {
		t.Errorf("want an error naming the missing project label and whose it is, got %v:\n%s", isErr, text)
	}
	if patches := api.sent("PATCH "); len(patches) != 0 {
		t.Errorf("an inherited label must not be edited, sent %v", patches)
	}
}

func TestSaveLabels_EditByNameIgnoresCase(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/admin/labels", []map[string]any{fakeLabel("g1", "size/XS", "global", 0)})
	answerLabel(t, api, "PATCH /api/v1/labels/g1", "g1", "global", http.StatusOK)

	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{map[string]any{"label": "SIZE/xs", "color": "#000000"}}})
	if isErr || len(api.sent("PATCH /api/v1/labels/g1")) != 1 {
		t.Errorf("want a PATCH of g1, got %v %v:\n%s", isErr, api.requests(), text)
	}
}

func TestSaveLabels_EditFindsALabelCreatedEarlierInTheCall(t *testing.T) {
	api := newFakeAPI(t)
	var mu sync.Mutex
	created := false
	api.on("GET /api/v1/admin/labels", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		list := []map[string]any{fakeLabel("g1", "bug", "global", 0)}
		if created {
			list = append(list, fakeLabel("g9", "size/XS", "global", 0))
		}
		writeAPIData(w, list, nil)
	})
	api.on("POST /api/v1/admin/labels", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		created = true
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		writeAPIData(w, fakeLabel("g9", "size/XS", "global", 0), nil)
	})
	answerLabel(t, api, "PATCH /api/v1/labels/g1", "g1", "global", http.StatusOK)
	answerLabel(t, api, "PATCH /api/v1/labels/g9", "g9", "global", http.StatusOK)

	// The first entry lists (and caches) the global labels before the create,
	// so the third finds size/XS only by listing again.
	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{
		map[string]any{"label": "bug", "color": "#ff0000"},
		map[string]any{"name": "size/XS", "color": "#22c55e"},
		map[string]any{"label": "size/XS", "color": "#84cc16"},
	}})
	if isErr || !strings.Contains(text, "Done: 3 of 3") || len(api.sent("PATCH /api/v1/labels/g9")) != 1 {
		t.Errorf("want all three done and size/XS patched, got %v %v:\n%s", isErr, api.requests(), text)
	}
}

// Every write forgets the cached list, so only a list cached by a call that
// wrote nothing shows the refetch on a miss: the label appears on the server
// after the first call cached the list, and the second call finds it by
// listing exactly once more.
func TestSaveLabels_EditRefetchesOnAMissInTheCachedList(t *testing.T) {
	api := newFakeAPI(t)
	var mu sync.Mutex
	appeared := false
	api.on("GET /api/v1/admin/labels", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		list := []map[string]any{fakeLabel("g1", "bug", "global", 0)}
		if appeared {
			list = append(list, fakeLabel("g9", "size/XS", "global", 0))
		}
		writeAPIData(w, list, nil)
	})
	answerLabel(t, api, "PATCH /api/v1/labels/g9", "g9", "global", http.StatusOK)
	edit := map[string]any{"labels": []any{map[string]any{"label": "size/XS", "color": "#84cc16"}}}
	listings := func() int { return len(api.sent("GET /api/v1/admin/labels")) }

	text, isErr := runTool(t, handleSaveLabels, edit)
	if !isErr || !strings.Contains(text, `no label "size/XS"`) {
		t.Fatalf("first call: want a miss, got %v:\n%s", isErr, text)
	}
	before := listings()

	mu.Lock()
	appeared = true
	mu.Unlock()
	text, isErr = runTool(t, handleSaveLabels, edit)
	if isErr || len(api.sent("PATCH /api/v1/labels/g9")) != 1 {
		t.Errorf("second call: want a PATCH of g9, got %v %v:\n%s", isErr, api.requests(), text)
	}
	if got := listings() - before; got != 1 {
		t.Errorf("second call listed the labels %d times, want 1 (a cached miss, then one refetch)", got)
	}
}

func TestSaveLabels_RepositoryByIDUsesItsNamespace(t *testing.T) {
	api := newFakeAPI(t)
	serveRepository(api)
	route := "POST /api/v1/namespaces/acme/repositories/" + testRepoID + "/labels"
	answerLabel(t, api, route, "r1", "repository", http.StatusCreated)

	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{map[string]any{"repository": testRepoID, "name": "flaky", "color": "#000000"}}})
	if isErr || len(api.sent(route)) != 1 {
		t.Errorf("want %s, got %v %v:\n%s", route, isErr, api.requests(), text)
	}
}

func TestSaveLabels_RefusesBadBatchesBeforeAnyRequest(t *testing.T) {
	api := newFakeAPI(t)
	many := make([]any, maxTargets+1)
	for i := range many {
		many[i] = map[string]any{"name": fmt.Sprintf("l%d", i), "color": "#000000"}
	}
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"labels": []any{}}, "nothing to do"},
		{map[string]any{"labels": many}, "the limit is 200"},
		{map[string]any{"labels": []any{map[string]any{"namespace": "acme", "project": "TF", "name": "x", "color": "#000000"}}},
			"labels[0]: give at most one of namespace, project, repository"},
		{map[string]any{"labels": []any{map[string]any{"name": "x"}}}, "labels[0]: a new label needs name and color"},
		{map[string]any{"labels": []any{map[string]any{"label": "bug"}}}, "labels[0]: nothing to change; give name, color or description"},
		{map[string]any{"labels": []any{map[string]any{"label": "bug", "name": " "}}}, "labels[0]: name is empty; leave it out to keep the label's"},
		{map[string]any{"labels": []any{map[string]any{"label": "bug", "name": "defect", "color": ""}}}, "labels[0]: color is empty; leave it out to keep the label's"},
		{map[string]any{"labels": []any{map[string]any{"project_key": "TF", "name": "x", "color": "#000000"}}}, "labels[0]: unknown field project_key"},
		{map[string]any{"labels": []any{map[string]any{"project": nil, "name": "x", "color": "#000000"}}}, "labels[0]: project is not a string"},
	}
	for i, tc := range cases {
		text, isErr := runTool(t, handleSaveLabels, tc.args)
		if !isErr || !strings.Contains(text, tc.want) {
			t.Errorf("case %d: want an error containing %q, got %v: %s", i, tc.want, isErr, text)
		}
	}
	if reqs := api.requests(); len(reqs) != 0 {
		t.Errorf("a refused batch must make no request, made %v", reqs)
	}
}

func TestSaveLabels_OneFailureDoesNotStopTheRest(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	api.fails("POST /api/v1/admin/labels", http.StatusForbidden, "admin access required")
	answerLabel(t, api, "POST /api/v1/default/projects/TF/labels", "l3", "project", http.StatusCreated)

	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{
		map[string]any{"name": "size/XS", "color": "#22c55e"},
		map[string]any{"project": "TF", "name": "bug", "color": "#ff0000"},
	}})
	if isErr || !strings.Contains(text, "Done: 1 of 2") ||
		!strings.Contains(text, "- FAILED global label size/XS: global labels need a system admin: ") ||
		!strings.Contains(text, "- created project TF label bug (id l3)") {
		t.Errorf("got %v:\n%s", isErr, text)
	}
}

func TestSaveLabels_ForbiddenSaysWhoMay(t *testing.T) {
	cases := []struct {
		entry map[string]any
		route string
		who   string
	}{
		{map[string]any{}, "POST /api/v1/admin/labels", "global labels need a system admin"},
		{map[string]any{"namespace": "acme"}, "POST /api/v1/namespaces/acme/labels", "labels of namespace acme need its owner or admin"},
		{map[string]any{"project": "TF"}, "POST /api/v1/default/projects/TF/labels", "labels of project TF need its owner or admin"},
		{map[string]any{"repository": "weaver"}, "POST /api/v1/namespaces/acme/repositories/" + testRepoID + "/labels",
			"labels of repository weaver need an owner or admin of its namespace"},
	}
	for _, tc := range cases {
		t.Run(tc.who, func(t *testing.T) {
			api := newFakeAPI(t)
			api.projects("default/TF")
			serveRepository(api)
			api.fails(tc.route, http.StatusForbidden, "forbidden")
			entry := map[string]any{"name": "x", "color": "#000000"}
			for k, v := range tc.entry {
				entry[k] = v
			}
			text, _ := runTool(t, handleSaveLabels, map[string]any{"labels": []any{entry}})
			if !strings.Contains(text, tc.who) {
				t.Errorf("want %q in:\n%s", tc.who, text)
			}
		})
	}
}

func TestSaveLabels_EditAfterRenameAndCreateReachesTheNewLabel(t *testing.T) {
	api := newFakeAPI(t)
	var mu sync.Mutex
	renamed, created := false, false
	api.on("GET /api/v1/admin/labels", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		first := fakeLabel("g1", "bug", "global", 0)
		if renamed {
			first = fakeLabel("g1", "defect", "global", 0)
		}
		list := []map[string]any{first}
		if created {
			list = append(list, fakeLabel("g2", "bug", "global", 0))
		}
		writeAPIData(w, list, nil)
	})
	api.on("PATCH /api/v1/labels/g1", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		renamed = true
		mu.Unlock()
		writeAPIData(w, fakeLabel("g1", "defect", "global", 0), nil)
	})
	api.on("POST /api/v1/admin/labels", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		created = true
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		writeAPIData(w, fakeLabel("g2", "bug", "global", 0), nil)
	})
	answerLabel(t, api, "PATCH /api/v1/labels/g2", "g2", "global", http.StatusOK)

	// Entry 1 renames bug to defect, entry 2 makes a new bug, entry 3 edits
	// bug: it must reach the new label, not the renamed one a cached list holds.
	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{
		map[string]any{"label": "bug", "name": "defect"},
		map[string]any{"name": "bug", "color": "#0000ff"},
		map[string]any{"label": "bug", "color": "#ff0000"},
	}})
	if isErr || !strings.Contains(text, "Done: 3 of 3") {
		t.Fatalf("got %v:\n%s", isErr, text)
	}
	if g1, g2 := len(api.sent("PATCH /api/v1/labels/g1")), len(api.sent("PATCH /api/v1/labels/g2")); g1 != 1 || g2 != 1 {
		t.Errorf("want g1 patched once (the rename) and g2 once (the edit), got g1 %d, g2 %d: %v", g1, g2, api.requests())
	}
}

func TestSaveLabels_InheritedLabelOfAnotherScopeNamesIt(t *testing.T) {
	api := newFakeAPI(t)
	serveRepository(api)
	api.data("GET /api/v1/namespaces/acme/repositories/"+testRepoID+"/labels", []map[string]any{fakeLabel("n1", "Bug", "namespace", 3)})

	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{map[string]any{"label": "bug", "repository": "weaver", "color": "#112233"}}})
	want := `no label "bug" of repository weaver: it is a namespace label here, so name its namespace instead`
	if !isErr || !strings.Contains(text, want) {
		t.Errorf("want %q, got %v:\n%s", want, isErr, text)
	}
}

func TestSaveLabels_UppercaseIDsMatch(t *testing.T) {
	const labelID = "0193f0c2-7a1e-7c3d-9b5a-aaaaaaaaaaaa"
	api := newFakeAPI(t)
	serveRepository(api)
	api.data("GET /api/v1/namespaces/acme/repositories/"+testRepoID+"/labels", []map[string]any{fakeLabel(labelID, "flaky", "repository", 0)})
	answerLabel(t, api, "PATCH /api/v1/labels/"+labelID, labelID, "repository", http.StatusOK)

	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{
		map[string]any{"label": strings.ToUpper(labelID), "repository": strings.ToUpper(testRepoID), "color": "#112233"},
	}})
	if isErr || len(api.sent("PATCH /api/v1/labels/"+labelID)) != 1 {
		t.Errorf("want a PATCH of %s, got %v %v:\n%s", labelID, isErr, api.requests(), text)
	}
}

func TestSaveLabels_RepositoryWithoutANamespaceIsRefused(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/repositories", []map[string]any{{"id": testRepoID, "name": "weaver"}})

	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{map[string]any{"repository": "weaver", "name": "flaky", "color": "#000000"}}})
	if !isErr || !strings.Contains(text, "the repository list gave no namespace for repository weaver") {
		t.Errorf("want the missing namespace named, got %v:\n%s", isErr, text)
	}
	if posts := api.sent("POST "); len(posts) != 0 {
		t.Errorf("no label may be created in the default namespace's route, sent %v", posts)
	}
}

func TestSaveLabels_AmbiguousRepositoryNamesTheNamespaces(t *testing.T) {
	const otherID = "0193f0c2-7a1e-7c3d-9b5a-bbbbbbbbbbbb"
	api := newFakeAPI(t)
	api.data("GET /api/v1/repositories", []map[string]any{
		{"id": testRepoID, "name": "weaver", "full_name": "owner/weaver", "namespace_slug": "acme"},
		{"id": otherID, "name": "weaver", "full_name": "owner/weaver", "namespace_slug": "globex"},
	})

	text, isErr := runTool(t, handleSaveLabels, map[string]any{"labels": []any{map[string]any{"repository": "owner/weaver", "name": "flaky", "color": "#000000"}}})
	want := fmt.Sprintf("owner/weaver in namespace acme (id %s), owner/weaver in namespace globex (id %s). Use the id", testRepoID, otherID)
	if !isErr || !strings.Contains(text, want) {
		t.Errorf("want %q, got %v:\n%s", want, isErr, text)
	}
}

// The label API answers 404, not 403, to a caller outside the namespace.
func TestSaveLabels_NotFoundOnAScopesRouteSaysWhatItMayMean(t *testing.T) {
	cases := []struct {
		entry map[string]any
		route string
		want  string
	}{
		{map[string]any{"namespace": "acme", "name": "x", "color": "#000000"}, "POST /api/v1/namespaces/acme/labels",
			"you may not belong to namespace acme: "},
		{map[string]any{"repository": "weaver", "name": "x", "color": "#000000"}, "POST /api/v1/namespaces/acme/repositories/" + testRepoID + "/labels",
			"you may not belong to namespace acme, which holds repository weaver: "},
		{map[string]any{"repository": "weaver", "label": "x", "color": "#000000"}, "GET /api/v1/namespaces/acme/repositories/" + testRepoID + "/labels",
			"you may not belong to namespace acme, which holds repository weaver: listing labels: "},
	}
	for _, tc := range cases {
		t.Run(tc.route, func(t *testing.T) {
			api := newFakeAPI(t)
			serveRepository(api)
			api.fails(tc.route, http.StatusNotFound, "not found")
			text, _ := runTool(t, handleSaveLabels, map[string]any{"labels": []any{tc.entry}})
			if !strings.Contains(text, tc.want) || !strings.Contains(text, "HTTP 404") {
				t.Errorf("want %q and the 404 in:\n%s", tc.want, text)
			}
		})
	}
}
